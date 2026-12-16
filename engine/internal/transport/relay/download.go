package relay

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

const (
	chunkPoll    = 400 * time.Millisecond
	assemblyIdle = 5 * time.Second
)

var (
	ErrYield = errors.New("waiting for relay upload")
	ErrGone  = errors.New("relay transfer no longer available")
)

type download struct {
	*Assembly
	*Mailbox
	started bool
	count   int
	last    time.Time
}

type nextChunk struct {
	index                     int
	inline                    []byte
	grant                     *relayclient.PresignedDownload
	ctx                       context.Context
	announced, recorded, peer bool
}

func (a *Assembly) Download(ctx context.Context, mb *Mailbox, progress func(int64, int)) (io.Reader, error) {
	a.mu.Lock()
	a.progress = progress
	a.mu.Unlock()
	d := download{Assembly: a, Mailbox: mb, last: time.Now()}
	for {
		if a.discarded() {
			return nil, ErrDiscarded
		}
		next := d.next(ctx)
		var err error
		switch {
		case d.count == a.Envelope.TotalChunks:
			return a.reader(), nil
		case next.inline != nil:
			err = d.install(0, next.inline, -1)
			relayclient.LogReceiveStep(ctx, mb.fleet.cfg.Log, "download_inline", "", err)
			if err != nil && ctx.Err() == nil && !a.discarded() {
				continue
			}
		case next.index >= 0:
			err = d.fetch(ctx, next)
		default:
			err = d.wait(ctx, next)
		}
		if err != nil {
			return nil, err
		}
	}
}

// Choose work under the same lock that publishes a verified peer write.
// A competing write may cancel this download as soon as the lock is released.
func (d *download) next(ctx context.Context) nextChunk {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.count != d.Assembly.count {
		d.count = d.Assembly.count
		d.last = time.Now()
	}
	n := nextChunk{index: -1, announced: d.announced, recorded: d.recorded, peer: d.peer}
	if d.count == d.Envelope.TotalChunks {
		return n
	}
	if len(d.inline) > 0 && !relaycrypto.HasBit(d.have, 0) {
		n.inline, d.inline = d.inline, nil
		return n
	}
	for i := range d.Envelope.TotalChunks {
		if !relaycrypto.HasBit(d.have, i) && relaycrypto.HasBit(d.available, i) {
			n.index, d.downloadIndex = i, i
			n.ctx, d.cancelDownload = context.WithCancel(ctx)
			n.grant, d.grant = d.grant, nil
			break
		}
	}
	return n
}

func (d *download) fetch(ctx context.Context, n nextChunk) error {
	if !d.started {
		relayclient.LogReceiveStep(ctx, d.fleet.cfg.Log, "download_chunk", "started", nil)
	}
	data, elapsed, err := d.transfer(ctx, n)
	if !d.started || err != nil {
		relayclient.LogReceiveStep(ctx, d.fleet.cfg.Log, "download_chunk", "", err)
		d.started = true
	}
	d.mu.Lock()
	d.cancelDownload()
	d.cancelDownload, d.downloadIndex = nil, -1
	if err == nil {
		d.mu.Unlock()
		if data != nil {
			err = d.install(n.index, data, elapsed)
		}
		return err
	}
	defer d.mu.Unlock()
	if ctx.Err() != nil || d.discarded() {
		return err
	}
	if d.peer {
		// A failed HTTP grant cannot spin during recovery. A poll or a new
		// announcement must advertise this chunk again.
		relaycrypto.ClearBit(d.available, n.index)
		return nil
	}
	if relaycrypto.HasBit(d.have, n.index) {
		return nil
	}
	return err
}

func (d *download) install(index int, data []byte, elapsed time.Duration) error {
	span := d.Client.Quality().Start()
	written, err := d.write(index, data, false, elapsed)
	if written || err != nil {
		span.End("decrypt", relayclient.Result(err), int64(len(data)))
	}
	return err
}

func (d *download) transfer(ctx context.Context, n nextChunk) ([]byte, time.Duration, error) {
	limit := int64(d.Envelope.ChunkSize) + relaycrypto.GCMTagSize
	if n.grant != nil {
		start := time.Now()
		span := d.Client.Quality().Start()
		data, err := d.Client.DownloadGrantedChunk(n.ctx, n.grant, limit)
		span.End("download", relayclient.Result(err), int64(len(data)))
		if err == nil {
			err = d.install(n.index, data, time.Since(start))
		}
		relayclient.LogReceiveStep(ctx, d.fleet.cfg.Log, "download_inline", "", err)
		if err == nil || n.ctx.Err() != nil || d.discarded() {
			return nil, 0, err
		}
	}
	start := time.Now()
	span := d.Client.Quality().Start()
	if n.grant != nil {
		span.End("retry", "succeeded", 0)
	}
	data, err := d.Client.DownloadChunk(n.ctx, d.fleet.cfg.Owner, d.ID, d.Envelope.TransferID, n.index, limit)
	span.End("download", relayclient.Result(err), int64(len(data)))
	return data, time.Since(start), err
}

// Yield only if every recorded byte is recoverable from the mailbox.
// A pure peer handoff must never cause an unsolicited mailbox query.
func (d *download) wait(ctx context.Context, n nextChunk) error {
	var delay time.Duration
	if !n.recorded && d.waiting() {
		delay = assemblyIdle - time.Since(d.last)
		if delay <= 0 {
			d.mu.Lock()
			defer d.mu.Unlock()
			if !d.recorded && d.count == d.Assembly.count {
				d.closed = true
				return ErrYield
			}
			return nil
		}
	}
	if n.announced {
		delay = chunkPoll
	}
	var tick <-chan time.Time
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		tick = timer.C
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-d.wake:
		return nil
	case <-tick:
		if n.announced {
			return d.poll(ctx, n.peer)
		}
		return nil
	}
}

func (d *download) poll(ctx context.Context, peer bool) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	sums, err := d.Client.ListTransfers(ctx, d.fleet.cfg.Owner, d.ID)
	if err != nil {
		return nil
	}
	for _, sum := range sums {
		env := sum.Envelope
		if env.TransferID != d.Envelope.TransferID || env.SenderID != d.Envelope.SenderID || env.Sig != d.Envelope.Sig {
			continue
		}
		if bitmap, err := relaycrypto.DecodeBitmap(sum.AvailableBitmap, env.TotalChunks); err == nil {
			d.Announce(bitmap, nil, false, true)
		}
		return nil
	}
	if peer {
		return nil
	}
	return ErrGone
}
