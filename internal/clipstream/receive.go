package clipstream

import (
	"context"
	"io"
	"time"

	"github.com/uniclipboard/unic/internal/wire"
)

// Body observation is local to one serial body stream.
type BodyObservation struct {
	OnBytes     func(int64)
	first, last time.Time
	Bytes       int64
}

func (o *BodyObservation) add(start time.Time, n int) {
	if o.first.IsZero() {
		o.first = start
	}
	o.last = time.Now()
	o.Bytes += int64(n)
	if n > 0 && o.OnBytes != nil {
		o.OnBytes(o.Bytes)
	}
}
func (o *BodyObservation) Duration() time.Duration {
	if o.first.IsZero() {
		return 0
	}
	return o.last.Sub(o.first)
}

type measuredReader struct {
	r io.Reader
	o *BodyObservation
}

func (r measuredReader) Read(p []byte) (int, error) {
	start := time.Now()
	n, err := r.r.Read(p)
	r.o.add(start, n)
	return n, err
}

// recvParts serves the bodies of an admitted clip to the Engine in order.
type recvParts struct {
	observation *BodyObservation
	w           *wire.Conn
	m           *wire.Clip
	framed      *wire.FramedClipReader
	next        int
	cur         *recvBody
}

type recvBody struct {
	r      *io.LimitedReader
	reader io.ReadCloser
	left   int64
	closed bool
}

func (b *recvBody) Read(p []byte) (int, error) {
	if b.closed {
		return 0, io.ErrClosedPipe
	}
	n, err := b.reader.Read(p)
	b.left -= int64(n)
	if err == io.EOF && b.left > 0 {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (b *recvBody) Close() error {
	if b.closed {
		return nil
	}
	b.closed = true
	return b.reader.Close()
}

func (p *recvParts) Next(ctx context.Context) (int, io.ReadCloser, error) {
	if err := p.finishCur(); err != nil {
		return 0, nil, err
	}
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}
	if p.next >= len(p.m.Parts) {
		return 0, nil, io.EOF
	}
	i := p.next
	p.next++
	meta := p.m.Parts[i]
	var reader io.Reader
	if p.framed != nil {
		reader = p.framed.NextPart()
	} else {
		reader = p.w.Body(meta.BodySize())
	}
	if p.observation != nil {
		reader = measuredReader{r: reader, o: p.observation}
	}
	raw := &io.LimitedReader{R: reader, N: meta.BodySize()}
	body, err := wire.DecodeBody(meta, raw)
	if err != nil {
		return 0, nil, err
	}
	p.cur = &recvBody{r: raw, reader: body, left: meta.Size}
	return i, p.cur, nil
}

// finishCur discards what the Engine left unread of the current body.
func (p *recvParts) finishCur() error {
	if p.cur == nil {
		return nil
	}
	c := p.cur
	p.cur = nil
	_ = c.Close()
	if p.framed != nil {
		return p.framed.DiscardPart()
	}
	if c.r.N > 0 {
		_, err := io.CopyN(io.Discard, c.r, c.r.N)
		return err
	}
	return nil
}

// drain reads and drops every part the Engine did not take.
func (p *recvParts) Drain() error {
	if p.framed != nil {
		if p.cur != nil {
			_ = p.cur.Close()
			p.cur = nil
		}
		return p.framed.DiscardRemaining()
	}
	if err := p.finishCur(); err != nil {
		return err
	}
	for ; p.next < len(p.m.Parts); p.next++ {
		n := p.m.Parts[p.next].BodySize()
		if _, err := io.CopyN(io.Discard, measuredReader{r: p.w.Body(n), o: p.observation}, n); err != nil {
			return err
		}
	}
	return nil
}

func (p *recvParts) CancelledAndSynced() bool {
	return p.framed != nil && p.framed.Cancelled() && p.framed.Synced()
}

func (o *BodyObservation) Reader(r io.Reader) io.Reader { return measuredReader{r: r, o: o} }
