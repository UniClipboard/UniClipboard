package lan

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/xtaci/smux"

	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// clipRuntime owns one independent listener generation. Until identity
// provisioning lands only the end-to-end fixture can install candidates.
type clipRuntime struct {
	connections
	receiver clipReceiver
	stopped  chan struct{}
	accepted chan *duplex
	running  sync.WaitGroup
}

type duplex struct {
	proof      *landirect.PeerConn
	rt         *clipRuntime
	generation *Listener
	peer       string
	credential candidate
	mux        *smux.Session
}

func startClips(peers trustSource, receiver clipReceiver) (*clipRuntime, error) {
	ep, err := landirect.NewClipEndpoint()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithDeadline(context.Background(), ep.Expires())
	gen := &Listener{endpoint: ep, ctx: ctx, cancel: cancel}
	r := &clipRuntime{
		receiver: receiver, stopped: make(chan struct{}),
		accepted: make(chan *duplex),
	}
	r.listener, r.trust = gen, peers
	r.candidates = make(map[string]candidate)
	r.conns = make(map[*Conn]struct{})
	// Expiry and explicit stop share one shutdown path. Detach before
	// waiting so no new session or sender can register after shutdown.
	context.AfterFunc(ctx, func() {
		r.mu.Lock()
		r.stopListener()
		clear(r.candidates)
		r.mu.Unlock()
		r.running.Wait()
		close(r.stopped)
	})
	ep.Serve(func(pin string) bool {
		_, _, ok := r.resolvePin(gen, pin)
		return ok
	}, func(raw net.Conn, pin string) {
		peer, c, ok := r.resolvePin(gen, pin)
		if !ok {
			return
		}
		d, err := r.bind(gen, raw, peer, c, true)
		if err != nil {
			return
		}
		defer r.running.Done()
		timer := time.NewTimer(controlTimeout)
		defer timer.Stop()
		select {
		case r.accepted <- d:
			d.serve()
		case <-timer.C:
			_ = d.mux.Close()
		case <-ctx.Done():
			_ = d.mux.Close()
		}
	})
	return r, nil
}

func (r *clipRuntime) stop() {
	r.mu.Lock()
	if r.listener != nil {
		r.listener.cancel()
	}
	r.mu.Unlock()
	<-r.stopped
}

// Only local stage names and bounded reason codes cross the setup boundary.
type setupFailure struct{ stage, reason string }

func (f *setupFailure) Error() string { return f.stage + ": " + f.reason }
func (f *setupFailure) Unwrap() error { return landirect.ErrUnreachable }

func (r *clipRuntime) connect(ctx context.Context, peer string) (*duplex, error) {
	gen, c, reason := r.route(peer)
	if gen == nil {
		return nil, &setupFailure{"route", reason}
	}
	raw, reason := gen.endpoint.Dial(ctx, c.Addrs, c.CertFP)
	if raw == nil {
		return nil, &setupFailure{"dial", reason}
	}
	d, err := r.bind(gen, raw, peer, c, false)
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	go func() { defer r.running.Done(); d.serve() }()
	return d, nil
}

func (r *clipRuntime) bind(gen *Listener, raw net.Conn, peer string, c candidate, incoming bool) (*duplex, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.listener != gen || gen.ctx.Err() != nil {
		return nil, &setupFailure{"bind", "no_listener"}
	}
	if !r.candidates[peer].sameCredential(c) {
		return nil, &setupFailure{"bind", "credential_changed"}
	}
	if reason := r.authorizationFailure(peer, c); reason != "" {
		return nil, &setupFailure{"bind", reason}
	}
	cfg := smux.DefaultConfig()
	cfg.Version = 2
	cfg.KeepAliveDisabled = true
	cfg.MaxStreamBuffer = 256 << 10
	cfg.MaxReceiveBuffer = 4 << 20
	open := smux.Client
	if incoming {
		open = smux.Server
	}
	mux, err := open(raw, cfg)
	if err != nil {
		return nil, &setupFailure{"bind", "mux_failed"}
	}
	r.running.Add(1)
	return &duplex{rt: r, generation: gen, peer: peer, credential: c, mux: mux}, nil
}

func (d *duplex) serve() {
	closeMux := func() { _ = d.mux.Close() }
	stop := context.AfterFunc(d.generation.ctx, closeMux)
	defer stop()
	defer closeMux()
	for {
		stream, err := d.mux.AcceptStream()
		if err != nil {
			return
		}
		c := d.rt.attach(d.generation, d.peer, d.credential, stream, true)
		if c == nil {
			continue
		}
		d.rt.running.Go(func() {
			defer c.release()
			_ = c.stream.SetReadDeadline(time.Now().Add(offerTimeout))
			typ, header, err := c.stream.Wire.ReadRaw()
			if err != nil || !c.Authorized() {
				return
			}
			_ = c.stream.SetReadDeadline(time.Time{})
			switch typ {
			case fileHello:
				if t, ok := d.rt.receiver.(*Transport); ok && d.proof != nil && t.verifyFile(d, c, header) {
					t.readFrames(c, "")
				}
			case "clip":
				c.receiveClip(header, d.rt.receiver)
			case wire.LANClipResultQueryType:
				c.replyClip(d.rt.receiver, header)
			}
		})
	}
}

func (d *duplex) send(ctx context.Context, msg rpc.Send, src plugin.SendSource) (rpc.SendResult, error) {
	c := d.open(ctx)
	if c == nil {
		return rpc.SendResult{}, landirect.ErrUnreachable
	}
	defer d.rt.running.Done()
	defer c.release()
	c.markClip(msg.Clip)
	sendCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(c.ctx, cancel)
	defer stop()
	return c.stream.SendLANClip(sendCtx, msg, src)
}

func (d *duplex) open(ctx context.Context) *Conn {
	if ctx.Err() != nil || !d.rt.authorized(d.peer, d.credential) {
		return nil
	}
	// Register the sender before opening a stream. Stop detaches the
	// generation under the same lock before waiting for all workers.
	d.rt.mu.Lock()
	if d.rt.listener != d.generation {
		d.rt.mu.Unlock()
		return nil
	}
	d.rt.running.Add(1)
	d.rt.mu.Unlock()

	stream, err := d.mux.OpenStream()
	if err != nil {
		d.rt.running.Done()
		return nil
	}
	c := d.rt.attach(d.generation, d.peer, d.credential, stream, false)
	if c == nil {
		d.rt.running.Done()
	}
	return c
}
