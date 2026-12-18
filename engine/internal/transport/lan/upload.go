package lan

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

type upload struct {
	transfer
	frames chan wire.LANControl
	report func(int64)
	grant  Binding
}

// SendFiles runs synchronously in the device queue. Keep the slot through
// control teardown so a later job cannot race the previous transfer.
func (t *Transport) SendFiles(lifetime context.Context, peer string, grant Binding, id string, catalog *Catalog, report func(int64)) Failure {
	if reason := t.peers.FilePolicy(peer, false); reason != "" {
		return reason
	}
	ctx, task := t.newTransfer(lifetime, link{peer: peer}, id)
	if ctx == nil {
		return SyncDisabled
	}
	defer task.finish()
	t.mu.Lock()
	if t.files.outgoing[id] != nil || !t.slots.acquireUpload() {
		t.mu.Unlock()
		return Busy
	}
	u := &upload{transfer: task, frames: make(chan wire.LANControl, 5), report: report, grant: grant}
	t.files.outgoing[id] = u
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.files.outgoing, id)
		t.slots.outgoing.Add(-1)
		t.mu.Unlock()
	}()
	return u.run(ctx, catalog)
}

func (u *upload) run(ctx context.Context, catalog *Catalog) Failure {
	if ctx.Err() != nil {
		return Interrupted
	}
	t := u.transport
	p := link{peer: u.peer}
	if t.sessions != nil {
		c, release, reason := t.openFile(ctx, u.peer, u.grant)
		if reason != "" {
			return reason
		}
		defer release()
		p.local = c
	} else {
		p.local, _ = t.Dial(ctx, u.peer)
		if p.local == nil {
			p.session, _ = t.LANDirectSession(p.peer)
		} else {
			defer p.local.release()
		}
	}
	if reason := t.allowed(p, false); reason != "" {
		return reason
	}
	t.mu.Lock()
	u.link = p
	t.mu.Unlock()
	// The parent remains usable for a receipt query after loss of this link.
	transferCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	u.watch(transferCtx, cancel)
	if p.local != nil {
		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			defer p.local.close()
			t.readFrames(p.local, u.id)
		}()
		defer func() { p.local.close(); <-readDone }()
	}

	reason := u.offer(transferCtx, catalog)
	if p.local == nil || ctx.Err() != nil {
		return reason
	}
	if reason == Unreachable || reason == Interrupted && p.local.ctx.Err() != nil {
		p.local.close()
		if u.confirm(ctx) {
			return ""
		}
		return Unreachable
	}
	return reason
}

func (u *upload) confirm(ctx context.Context) bool {
	t := u.transport
	if t.sessions == nil {
		return t.confirm(ctx, u.peer, u.id, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	c, release, failure := t.openFile(ctx, u.peer, u.grant)
	if failure != "" {
		return false
	}
	defer release()
	return c.confirm(ctx, u.id, nil)
}

func (u *upload) handler(token string, c *Catalog, wake chan<- struct{}) (http.Handler, error) {
	var lock sync.Mutex
	last := int64(-1)
	active := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	return landirect.NewHandler(u.id, token, landirect.Source{
		Entries: c.entries,
		Open: func(ctx context.Context, id uint32) (landirect.ReadAtCloser, error) {
			active()
			if u.transport.allowed(u.link, false) != "" {
				return nil, landirect.ErrUnavailable
			}
			return c.open(ctx, id)
		},
		Verify: func(ctx context.Context, id uint32) error {
			r, err := c.open(ctx, id)
			if err != nil {
				return err
			}
			return r.Close()
		},
		VerifiedProgress: func(bytes int64) {
			lock.Lock()
			defer lock.Unlock()
			if bytes > last && u.transport.allowed(u.link, false) == "" {
				last = bytes
				u.report(bytes)
			}
		},
		Activity: func() {
			active()
			lock.Lock()
			defer lock.Unlock()
			if last >= 0 {
				u.report(last)
			}
		},
	})
}

func (u *upload) offer(ctx context.Context, c *Catalog) Failure {
	ep, err := landirect.NewEndpoint()
	if err != nil {
		return Unreachable
	}
	defer func() { _ = ep.Close() }()
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return TokenUnavailable
	}
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	activity := make(chan struct{}, 1)
	handler, err := u.handler(token, c, activity)
	if err != nil {
		return InvalidManifest
	}
	frame := wire.LANControl{T: wire.LANOffer, RootName: c.root, IsDir: c.isDir, FileCount: c.Files, EntryCount: len(c.entries), TotalBytes: c.Total,
		ChunkSize: wire.LANChunkSize, SmallFileThreshold: wire.LANChunkSize, SenderAddrs: ep.Addrs(),
		SenderCertFP: ep.Fingerprint(), SessionToken: token, ExpiresAtMS: time.Now().Add(offerTimeout).UnixMilli()}
	if u.send(ctx, frame) != nil {
		return Unreachable
	}
	server := dataServer{endpoint: ep, handler: handler, transferID: u.id, token: token}
	defer server.close()
	return u.await(ctx, &server, activity)
}

// The same frame stream spans offer and data service. A peer may close
// immediately after a terminal frame, so drain queued evidence on cancellation.
func (u *upload) await(ctx context.Context, server *dataServer, activity <-chan struct{}) Failure {
	timer := time.NewTimer(offerTimeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return u.interrupt(ctx, server, Interrupted)
		case <-timer.C:
			return u.interrupt(ctx, server, Unreachable)
		case <-activity:
			timer.Reset(idleTimeout)
		case frame := <-u.frames:
			if server.terminal(frame) {
				return Failure(frame.Reason)
			}
			switch {
			case frame.T == wire.LANAccept && !server.answer.Accept:
				timer.Reset(idleTimeout)
				server.start(ctx, frame, false)
			case frame.T == wire.LANDialFallback && server.answer.Accept && server.reverseAttempts < dataAttempts:
				server.start(ctx, server.answer, true)
			}
		}
	}
}

func (u *upload) interrupt(ctx context.Context, s *dataServer, reason Failure) Failure {
	wireReason := reason
	if reason == Interrupted {
		wireReason = UserCancelled
		// Only this goroutine dequeues replies, including a receipt queued
		// immediately before the peer closed its control stream.
		for range len(u.frames) {
			if msg := <-u.frames; s.terminal(msg) {
				return Failure(msg.Reason)
			}
		}
	}
	if s.answer.Accept {
		_ = u.send(context.WithoutCancel(ctx), wire.LANControl{T: wire.LANCancel, Reason: string(wireReason)})
	}
	return reason
}

// Only one HTTP/2 server owns the endpoint. Drain it before a reverse dial
// or a reconnect. Its exit alone says nothing about the commit.
type dataServer struct {
	endpoint          *landirect.Endpoint
	handler           http.Handler
	transferID, token string
	answer            wire.LANControl
	reverseAttempts   int
	cancel            context.CancelFunc
	workers           sync.WaitGroup
}

// A rejection is only meaningful before the first acceptance.
func (s *dataServer) terminal(frame wire.LANControl) bool {
	return frame.T == wire.LANComplete || frame.T == wire.LANCancel || frame.T == wire.LANAccept && !s.answer.Accept && !frame.Accept
}

func (s *dataServer) start(ctx context.Context, answer wire.LANControl, reverse bool) {
	s.close()
	s.answer = answer
	if reverse {
		s.reverseAttempts++
	}
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.workers.Go(func() {
		if reverse {
			_ = s.endpoint.ReverseServe(ctx, answer.ReceiverAddrs, answer.ReceiverCertFP, s.transferID, s.token, s.handler)
			return
		}
		// A reconnect uses the same transfer credentials and endpoint.
		for range dataAttempts {
			if ctx.Err() != nil {
				return
			}
			_ = s.endpoint.Serve(ctx, answer.ReceiverCertFP, s.transferID, s.token, s.handler)
		}
	})
}

func (s *dataServer) close() {
	if s.cancel != nil {
		s.cancel()
		s.workers.Wait()
	}
}
