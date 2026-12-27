package lan

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

// Transport.mu bounds one incoming and four outgoing transfers, including recovery.
type transfers struct {
	outgoing  map[string]*upload
	incoming  *Download
	rejecting bool
}

type transfer struct {
	link
	transport *Transport
	id        string
	cancel    context.CancelFunc
}

func (t *Transport) newTransfer(lifetime context.Context, p link, id string) (context.Context, transfer) {
	ctx, cancel := t.admit(lifetime)
	return ctx, transfer{link: p, transport: t, id: id, cancel: cancel}
}

func (f *transfer) finish() {
	f.cancel()
	f.transport.workers.Done()
}

func (f *transfer) send(ctx context.Context, msg wire.LANControl) error {
	_, err := f.transport.send(ctx, f.link, f.id, msg)
	return err
}

// Session readers must not wait for a file operation or an answer write.
func (t *Transport) handle(p link, msg wire.LANControl) {
	if msg.T == wire.LANOffer {
		t.offer(p, msg)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if in := t.files.incoming; in != nil && in.id == msg.TransferID && in.link == p {
		if msg.T == wire.LANCancel {
			in.Cancel()
		}
		return
	}
	if out := t.files.outgoing[msg.TransferID]; out != nil && out.link == p {
		select {
		case out.frames <- msg:
		default:
		}
	}
}

func (t *Transport) offer(p link, msg wire.LANControl) {
	now := time.Now()
	if msg.ExpiresAtMS < now.Add(-clockSkew).UnixMilli() || msg.ExpiresAtMS > now.Add(offerTimeout+clockSkew).UnixMilli() {
		p.local.close()
		return
	}
	ctx, task := t.newTransfer(context.Background(), p, msg.TransferID)
	if ctx == nil {
		p.local.close()
		return
	}
	t.mu.Lock()
	if out := t.files.outgoing[task.id]; out != nil && out.link == p || t.files.incoming != nil {
		busy := t.files.rejecting
		t.files.rejecting = true
		t.mu.Unlock()
		if busy {
			task.finish()
			p.local.close()
		} else {
			go t.rejectBusy(task)
		}
		return
	}
	in := &Download{transfer: task, offer: msg, done: make(chan struct{})}
	t.files.incoming = in
	t.mu.Unlock()
	go func() {
		defer in.finish()
		defer p.local.close()
		context.AfterFunc(in.local.ctx, in.cancel)
		in.receive(ctx)
		t.mu.Lock()
		t.files.incoming = nil
		close(in.done)
		t.mu.Unlock()
	}()
}

// Reject at most one concurrent offer. Keep the reader free for cancellation.
func (t *Transport) rejectBusy(f transfer) {
	defer f.finish()
	defer f.local.close()
	if t.canReportFile(f.link) {
		_ = f.send(context.Background(), t.fileResult(f.link, f.id, Busy))
	}
	t.mu.Lock()
	t.files.rejecting = false
	t.mu.Unlock()
}

func (f *transfers) pending(peer, id string) <-chan struct{} {
	if in := f.incoming; in != nil && in.peer == peer && in.id == id {
		return in.done
	}
	return nil
}

func complete() wire.LANControl {
	return wire.LANControl{T: wire.LANComplete, Status: "received"}
}

func declined(reason Failure) wire.LANControl {
	return wire.LANControl{T: wire.LANAccept, Reason: string(reason)}
}

func (t *Transport) inbox(p link, id string) Inbox {
	return t.File(p.peer, id, p.local.Binding())
}

func (t *Transport) canReportFile(p link) bool {
	return t.allowed(p, true) == ""
}

func (t *Transport) fileResult(p link, id string, missing Failure) wire.LANControl {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.files.pending(p.peer, id) == nil {
		if committed, err := t.inbox(p, id).Committed(); err == nil && committed {
			return complete()
		}
	}
	return declined(missing)
}

func (t *Transport) replyFile(ctx context.Context, p link, id string) bool {
	ctx, cancel := context.WithTimeout(ctx, landirect.DialTimeout)
	defer cancel()
	t.mu.Lock()
	active := t.files.pending(p.peer, id)
	t.mu.Unlock()
	if active != nil {
		select {
		case <-active:
		case <-ctx.Done():
			return false
		}
	}
	frame := declined(Rejected)
	if t.canReportFile(p) {
		inbox := t.inbox(p, id)
		committed, err := inbox.Committed()
		switch {
		case err != nil:
			return false
		case committed:
			frame = complete()
		case inbox.Resumable():
			return p.local.writeFrame(ctx, resumeReply{T: fileResume, V: fileVersion, ID: id}) == nil
		}
	}
	_, _ = t.send(ctx, p, id, frame)
	return false
}
