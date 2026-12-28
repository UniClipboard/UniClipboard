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

// A duplex owns one authenticated socket and all streams opened on it.
// Revocation checks the same approval that admitted the session.
type duplex struct {
	proof    *landirect.PeerConn
	receiver clipReceiver
	peer     string
	binding  Binding
	current  func() bool
	ctx      context.Context
	cancel   context.CancelFunc
	mux      *smux.Session

	mu      sync.Mutex
	retired bool
	conns   map[*Conn]struct{}
	drained context.CancelFunc
	running sync.WaitGroup
}

func (d *duplex) bind(raw net.Conn, incoming bool) error {
	if d.ctx.Err() != nil || !d.current() {
		return landirect.ErrUnreachable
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
		return landirect.ErrUnreachable
	}
	d.mux = mux
	d.conns = make(map[*Conn]struct{})
	d.running.Add(1)
	return nil
}

func (d *duplex) serve() {
	closeMux := func() { _ = d.mux.Close() }
	stop := context.AfterFunc(d.ctx, closeMux)
	defer stop()
	defer closeMux()
	for {
		stream, err := d.mux.AcceptStream()
		if err != nil {
			return
		}
		c := d.attach(stream, true)
		if c == nil {
			continue
		}
		d.running.Go(func() {
			defer c.release()
			_ = c.stream.SetReadDeadline(time.Now().Add(offerTimeout))
			typ, header, err := c.stream.Wire.ReadRaw()
			if err != nil || !c.Authorized() {
				return
			}
			_ = c.stream.SetReadDeadline(time.Time{})
			switch typ {
			case fileHello:
				if t, ok := d.receiver.(*Transport); ok && d.proof != nil && t.verifyFile(d, c, header) {
					t.readFrames(c, "")
				}
			case imageHello:
				c.receiveImageOffer(header, d.receiver)
			case "clip":
				c.receiveClip(header, d.receiver, imageCaps{})
			case wire.LANClipResultQueryType:
				c.replyClip(d.receiver, header)
			}
		})
	}
}

func (d *duplex) send(ctx context.Context, msg rpc.Send, src plugin.SendSource, ready func()) (rpc.SendResult, error) {
	c := d.open(ctx)
	if c == nil {
		return rpc.SendResult{}, landirect.ErrUnreachable
	}
	defer d.running.Done()
	defer c.release()
	c.markClip(msg.Clip)
	sendCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(c.ctx, cancel)
	defer stop()
	if err := c.negotiateImages(sendCtx, msg.Clip.Parts); err != nil {
		return rpc.SendResult{}, err
	}
	if ready != nil {
		ready()
	}
	return c.stream.SendLANClip(sendCtx, msg, src)
}

func (d *duplex) open(ctx context.Context) *Conn {
	if ctx.Err() != nil || d.ctx.Err() != nil || !d.current() {
		return nil
	}
	// Register the sender before opening a stream. Stop detaches the
	// generation under the same lock before waiting for all workers.
	d.mu.Lock()
	if d.retired || d.ctx.Err() != nil {
		d.mu.Unlock()
		return nil
	}
	d.running.Add(1)
	d.mu.Unlock()

	stream, err := d.mux.OpenStream()
	if err != nil {
		d.running.Done()
		return nil
	}
	c := d.attach(stream, false)
	if c == nil {
		d.running.Done()
	}
	return c
}
