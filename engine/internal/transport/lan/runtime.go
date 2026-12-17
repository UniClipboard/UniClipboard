package lan

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/xtaci/smux"

	"github.com/uniclipboard/unic/internal/clipstream"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// clipRuntime owns one independent listener generation. Until identity
// provisioning lands only the end-to-end fixture can install candidates.
type clipRuntime struct {
	*Transport
	accepted chan *duplex
	running  sync.WaitGroup
}

type duplex struct {
	rt         *clipRuntime
	generation *Listener
	peer       string
	credential candidate
	mux        *smux.Session
}

func startClips(peers Peers, receiver Receiver) (*clipRuntime, error) {
	ep, err := landirect.NewClipEndpoint()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithDeadline(context.Background(), ep.Expires())
	gen := &Listener{endpoint: ep, ctx: ctx, cancel: cancel}
	r := &clipRuntime{
		Transport: &Transport{
			listener: gen, peers: peers, receiver: receiver,
			candidates: make(map[string]candidate), conns: make(map[*Conn]struct{}),
		},
		accepted: make(chan *duplex),
	}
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
	r.Stop(false)
	r.running.Wait()
}

func (r *clipRuntime) connect(ctx context.Context, peer string) (*duplex, error) {
	gen, c, _ := r.route(peer)
	if gen == nil {
		return nil, landirect.ErrUnreachable
	}
	raw, _ := gen.endpoint.Dial(ctx, c.Addrs, c.CertFP)
	if raw == nil {
		return nil, landirect.ErrUnreachable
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
	if r.listener != gen || !r.candidates[peer].sameCredential(c) || !r.authorized(peer, c) {
		return nil, landirect.ErrUnreachable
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
		return nil, err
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
			_ = c.raw.SetReadDeadline(time.Now().Add(offerTimeout))
			typ, header, err := c.wire.ReadRaw()
			if err != nil || typ != "clip" || !c.Authorized() {
				return
			}
			_ = c.raw.SetReadDeadline(time.Time{})
			d.rt.receiveClip(c, header, true)
		})
	}
}

func (d *duplex) send(ctx context.Context, msg rpc.Send, src plugin.SendSource) (rpc.SendResult, error) {
	if ctx.Err() != nil || !d.rt.authorized(d.peer, d.credential) {
		return rpc.SendResult{}, landirect.ErrUnreachable
	}
	// Register the sender before opening a stream. Stop detaches the
	// generation under the same lock before waiting for all workers.
	d.rt.mu.Lock()
	if d.rt.listener != d.generation {
		d.rt.mu.Unlock()
		return rpc.SendResult{}, landirect.ErrUnreachable
	}
	d.rt.running.Add(1)
	d.rt.mu.Unlock()
	defer d.rt.running.Done()
	stream, err := d.mux.OpenStream()
	if err != nil {
		return rpc.SendResult{}, landirect.ErrUnreachable
	}
	c := d.rt.attach(d.generation, d.peer, d.credential, stream, false)
	if c == nil {
		return rpc.SendResult{}, landirect.ErrUnreachable
	}
	defer c.release()
	c.markClip(msg.Clip)
	sendCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(c.ctx, cancel)
	defer stop()
	return clipstream.SendLANClip(sendCtx, c.raw, c.wire, msg, src, true)
}
