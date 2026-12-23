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
	frames     chan wire.LANControl
	report     func(int64)
	beforeData func(context.Context) bool
	grant      Binding
	offered    bool
	accepted   bool
	answered   bool
}

// SendFiles runs synchronously in the device queue. Keep the slot through
// control teardown so a later job cannot race the previous transfer.
func (t *Transport) SendFiles(lifetime context.Context, peer string, grant Binding, id string, catalog *Catalog, pendingManifest string, beforeData func(context.Context) bool, report func(int64)) Failure {
	if reason := t.FilePolicy(peer, false); reason != "" {
		return reason
	}
	ctx, task := t.newTransfer(lifetime, link{peer: peer}, id)
	if ctx == nil {
		return SyncDisabled
	}
	defer task.finish()
	t.mu.Lock()
	if t.files.outgoing[id] != nil || len(t.files.outgoing) >= maxOutgoing {
		t.mu.Unlock()
		return Busy
	}
	u := &upload{transfer: task, report: report, grant: grant, beforeData: beforeData}
	t.files.outgoing[id] = u
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.files.outgoing, id)
		t.mu.Unlock()
	}()
	if ctx.Err() != nil {
		return Interrupted
	}
	return u.transferFile(ctx, catalog, pendingManifest)
}

// A failed stream before transmission cannot have published anything.
// Once a write was attempted, only the receiver can resolve its outcome.
func (u *upload) transferFile(ctx context.Context, catalog *Catalog, pendingManifest string) Failure {
	if pendingManifest != "" {
		manifest, err := catalog.ManifestKey()
		if err != nil {
			return InvalidManifest
		}
		// History may hold a copy with a different modification time.
		// The original receipt still proves delivery. Only an identical
		// manifest can authorize sending another body.
		match := manifest == pendingManifest
		reason := u.lookup(ctx, catalog, match)
		if !match && reason != "" {
			return SourceChanged
		}
		return reason
	}
	for attempt := range 2 {
		if ctx.Err() != nil {
			return Interrupted
		}
		c, release, reason := u.transport.openFile(ctx, u.peer, u.grant)
		if reason == "" {
			reason = u.exchange(ctx, link{peer: u.peer, local: c}, catalog)
			release()
		}
		if ctx.Err() != nil && u.offered && !u.answered {
			return Interrupted
		}
		if u.answered || ctx.Err() != nil {
			return reason
		}
		if u.offered {
			// Never repeat a malformed or mismatched admission.
			return u.lookup(ctx, catalog, attempt == 0 && u.accepted)
		}
		if reason != Unreachable {
			return reason
		}
	}
	return Unreachable
}

// A second control loss can still recover a receipt, never a third offer.
// Bound lookup separately so its deadline cannot interrupt the resumed body.
func (u *upload) lookup(ctx context.Context, catalog *Catalog, allowResume bool) Failure {
	t := u.transport
	query, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	c, release, reason := t.openFile(query, u.peer, u.grant)
	if reason != "" {
		return Unconfirmed
	}
	defer release()
	p := link{peer: u.peer, local: c}
	if t.allowed(p, false) != "" {
		return Unconfirmed
	}
	committed, resumable := c.query(query, u.id, nil)
	cancel()
	if t.allowed(p, false) != "" || ctx.Err() != nil {
		return Unconfirmed
	}
	if committed {
		return ""
	}
	if !allowResume || !resumable {
		return Unconfirmed
	}
	u.offered = false
	reason = u.exchange(ctx, p, catalog)
	if u.answered {
		return reason
	}
	if !u.offered || ctx.Err() != nil {
		return Unconfirmed
	}
	return u.lookup(ctx, catalog, false)
}

func (u *upload) exchange(ctx context.Context, p link, catalog *Catalog) Failure {
	t := u.transport
	if reason := t.allowed(p, false); reason != "" {
		return reason
	}
	t.mu.Lock()
	// Retire all replies from the preceding stream with its link.
	u.link = p
	u.frames = make(chan wire.LANControl, 5)
	t.mu.Unlock()
	// The parent remains usable for a receipt query after loss of this link.
	transferCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	context.AfterFunc(p.local.ctx, cancel)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer p.local.close()
		t.readFrames(p.local, u.id)
	}()
	defer func() { p.local.close(); <-readDone }()
	return u.offer(transferCtx, catalog)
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
		SenderCertFP: u.transport.pin.fingerprint(ep), SessionToken: token, ExpiresAtMS: time.Now().Add(offerTimeout).UnixMilli()}
	if ctx.Err() != nil || !u.local.Authorized() {
		return Unreachable
	}
	u.offered, err = u.transport.send(ctx, u.link, u.id, frame)
	if err != nil {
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
				u.answered = true
				return Failure(frame.Reason)
			}
			switch {
			case frame.T == wire.LANAccept && !server.answer.Accept:
				// A rejected offer cannot publish anything. Only replace the
				// previous receipt after acceptance and before serving data.
				if u.beforeData != nil {
					if !u.beforeData(ctx) {
						return Interrupted
					}
					u.beforeData = nil
				}
				u.accepted = true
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
				u.answered = true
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
