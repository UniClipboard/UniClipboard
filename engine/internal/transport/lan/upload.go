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

type Phase uint8

const (
	Sending Phase = iota
	Verified
	Received
	Failed
)

// Progress reports cumulative verified data. Only Received proves a
// durable remote receipt, including one recovered after a lost reply.
type Progress struct {
	Phase   Phase
	Bytes   int64
	Failure Failure
}

type upload struct {
	transfer
	frames chan wire.LANControl
	report func(Progress)
}

func (t *Transport) SendFiles(lifetime context.Context, peer string, catalog *Catalog, report func(Progress)) {
	if reason := t.peers.FilePolicy(peer, false); reason != "" {
		report(Progress{Phase: Failed, Failure: reason})
		return
	}
	ctx, task := t.newTransfer(lifetime, link{peer: peer}, wire.NewID())
	if ctx == nil {
		report(Progress{Phase: Failed, Failure: SyncDisabled})
		return
	}
	t.mu.Lock()
	if len(t.files.outgoing) >= maxOutgoing {
		t.mu.Unlock()
		task.finish()
		report(Progress{Phase: Failed, Failure: Busy})
		return
	}
	u := &upload{transfer: task, frames: make(chan wire.LANControl, 5), report: report}
	t.files.outgoing[u.id] = u
	t.mu.Unlock()
	go func() {
		defer u.finish()
		if reason := u.run(ctx, catalog); reason != "" {
			report(Progress{Phase: Failed, Failure: reason})
		} else {
			report(Progress{Phase: Received, Bytes: catalog.Total})
		}
		t.mu.Lock()
		delete(t.files.outgoing, u.id)
		t.mu.Unlock()
	}()
}

func (u *upload) run(ctx context.Context, catalog *Catalog) Failure {
	if ctx.Err() != nil {
		return Interrupted
	}
	t := u.transport
	local, _ := t.Dial(ctx, u.peer)
	p := link{peer: u.peer, local: local}
	if p.local == nil {
		p.session, _ = t.LANDirectSession(p.peer)
	}
	if reason := t.allowed(p, false); reason != "" {
		if p.local != nil {
			p.local.release()
		}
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
		defer p.local.close()
		t.workers.Go(func() { t.read(p.local) })
	}
	u.report(Progress{Phase: Sending})
	reason := u.offer(transferCtx, catalog)
	if p.local == nil || ctx.Err() != nil {
		return reason
	}
	if reason == Unreachable || reason == Interrupted && p.local.ctx.Err() != nil {
		p.local.close()
		if t.confirm(ctx, p.peer, u.id, nil) {
			return ""
		}
		return Unreachable
	}
	return reason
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
				u.report(Progress{Phase: Verified, Bytes: bytes})
			}
		},
		Activity: func() {
			active()
			lock.Lock()
			defer lock.Unlock()
			if last >= 0 {
				u.report(Progress{Phase: Verified, Bytes: last})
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
