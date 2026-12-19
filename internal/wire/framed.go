package wire

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	// CapClipFramed enables length-prefixed 64 KiB body framing with an explicit
	// cancel marker so either peer can abort a transfer mid-body without dropping
	// the P2P session.
	CapClipFramed = "clip_framed"

	ClipFrameHeaderSize        = 4 // uint32 chunk length or end/cancel marker
	ClipFrameChunkSize         = 64 << 10
	ClipFrameEnd        uint32 = 0
	ClipFrameCancel     uint32 = 0xFFFFFFFF
)

// ErrClipCancelled indicates the sender cleanly aborted a framed clip mid-body.
// The underlying wire stream remains synchronized at the next control message.
var ErrClipCancelled = errors.New("wire: clip cancelled by sender")

func (c *Conn) writeFrameMarker(marker uint32) error {
	var hdr [ClipFrameHeaderSize]byte
	binary.BigEndian.PutUint32(hdr[:], marker)
	_, err := c.w.Write(hdr[:])
	return err
}

func (c *Conn) sendFramedPart(ctx context.Context, r io.Reader, remaining int64, buf []byte, obs *BodyObservation) error {
	for remaining > 0 {
		if ctx.Err() != nil {
			if err := c.writeFrameMarker(ClipFrameCancel); err != nil {
				return err
			}
			return ErrClipCancelled
		}
		toRead := min(int64(ClipFrameChunkSize), remaining)
		n, rerr := r.Read(buf[ClipFrameHeaderSize : ClipFrameHeaderSize+toRead])
		if ctx.Err() != nil {
			if err := c.writeFrameMarker(ClipFrameCancel); err != nil {
				return err
			}
			return ErrClipCancelled
		}
		if n > 0 {
			binary.BigEndian.PutUint32(buf[:ClipFrameHeaderSize], uint32(n))
			writeStart := time.Now()
			written, werr := c.w.Write(buf[:ClipFrameHeaderSize+n])
			// A failed write can include part of the prefix and part of the payload.
			obs.recordWrite(writeStart, max(0, written-ClipFrameHeaderSize))
			if werr != nil {
				return werr
			}
			if written != ClipFrameHeaderSize+n {
				return io.ErrShortWrite
			}
			remaining -= int64(n)
		}
		if rerr == nil {
			continue
		}
		if errors.Is(rerr, io.EOF) && remaining == 0 {
			break
		}
		// Short reader or I/O error on source: abort cleanly on wire if possible.
		_ = c.writeFrameMarker(ClipFrameCancel)
		if errors.Is(rerr, io.EOF) {
			return io.ErrUnexpectedEOF
		}
		return rerr
	}
	return c.writeFrameMarker(ClipFrameEnd)
}

// SendClipFramed writes a Clip with Framed=true followed by 64 KiB framed part
// bodies. If ctx is cancelled mid-transfer, it writes ClipFrameCancel and
// returns ErrClipCancelled while keeping the wire stream synchronized.
func (c *Conn) SendClipFramed(ctx context.Context, m Clip, parts []OutPart, obs *BodyObservation) error {
	if err := c.WriteFramedHeader(m, parts); err != nil {
		return err
	}
	return c.WriteFramedBody(ctx, parts, obs)
}

// WriteFramedHeader permits a per-stream admission round trip before any body.
func (c *Conn) WriteFramedHeader(m Clip, parts []OutPart) error {
	m.Framed = true
	for _, p := range parts {
		m.Parts = append(m.Parts, PartMeta{Kind: p.Kind, Name: p.Name, Size: p.Size, PackedSize: p.PackedSize})
	}
	if err := m.Validate(); err != nil {
		return err
	}
	return c.WriteJSON(m)
}

// WriteFramedBody uses the same parts previously passed to WriteFramedHeader.
func (c *Conn) WriteFramedBody(ctx context.Context, parts []OutPart, obs *BodyObservation) error {
	buf := make([]byte, ClipFrameHeaderSize+ClipFrameChunkSize)
	for i, p := range parts {
		if obs != nil {
			obs.PartIndex = i
		}
		if err := c.sendFramedPart(ctx, p.R, (PartMeta{Size: p.Size, PackedSize: p.PackedSize}).BodySize(), buf, obs); err != nil {
			return err
		}
	}
	return nil
}

// FramedClipReader reads a Clip sent with Framed=true part by part and can
// discard unread frames while keeping the stream synchronized.
type FramedClipReader struct {
	c         *Conn
	partsLeft int
	partOpen  bool
	chunkLeft uint32
	cancelled bool
	done      bool
	failed    bool
}

// NewFramedClipReader initializes a framed reader for partCount parts.
func NewFramedClipReader(c *Conn, partCount int) *FramedClipReader {
	return &FramedClipReader{
		c:         c,
		partsLeft: partCount,
		done:      partCount == 0,
	}
}

// Cancelled reports whether the sender terminated the clip with ClipFrameCancel.
func (f *FramedClipReader) Cancelled() bool { return f.cancelled }

// Synced reports whether the stream is cleanly positioned at the next control
// message boundary (either all parts ended or ClipFrameCancel was consumed).
func (f *FramedClipReader) Synced() bool { return f.done && !f.failed }

// NextPart returns a reader for the next part's framed body.
func (f *FramedClipReader) NextPart() io.Reader {
	f.partOpen = true
	return &framedPartReader{f: f}
}

type framedPartReader struct {
	f *FramedClipReader
}

func (r *framedPartReader) Read(p []byte) (int, error) {
	f := r.f
	if f.cancelled {
		return 0, ErrClipCancelled
	}
	if !f.partOpen {
		return 0, io.EOF
	}
	for f.chunkLeft == 0 {
		var hdr [ClipFrameHeaderSize]byte
		if _, err := io.ReadFull(f.c.r, hdr[:]); err != nil {
			f.failed = true
			return 0, err
		}
		tag := binary.BigEndian.Uint32(hdr[:])
		switch {
		case tag == ClipFrameEnd:
			f.partOpen = false
			f.partsLeft--
			if f.partsLeft <= 0 {
				f.done = true
			}
			return 0, io.EOF
		case tag == ClipFrameCancel:
			f.partOpen = false
			f.partsLeft = 0
			f.cancelled = true
			f.done = true
			return 0, ErrClipCancelled
		case tag > ClipFrameChunkSize:
			f.failed = true
			return 0, fmt.Errorf("wire: invalid clip frame chunk size %d", tag)
		default:
			f.chunkLeft = tag
		}
	}
	if len(p) == 0 {
		return 0, nil
	}
	if uint32(len(p)) > f.chunkLeft {
		p = p[:f.chunkLeft]
	}
	n, err := f.c.r.Read(p)
	f.chunkLeft -= uint32(n)
	if err != nil {
		f.failed = true
	}
	return n, err
}

// DiscardPart drains any unread frames of the currently open part.
func (f *FramedClipReader) DiscardPart() error {
	if !f.partOpen || f.done || f.failed {
		return nil
	}
	for f.partOpen {
		if f.chunkLeft > 0 {
			if _, err := io.CopyN(io.Discard, f.c.r, int64(f.chunkLeft)); err != nil {
				f.failed = true
				return err
			}
			f.chunkLeft = 0
		}
		var hdr [ClipFrameHeaderSize]byte
		if _, err := io.ReadFull(f.c.r, hdr[:]); err != nil {
			f.failed = true
			return err
		}
		tag := binary.BigEndian.Uint32(hdr[:])
		switch {
		case tag == ClipFrameEnd:
			f.partOpen = false
			f.partsLeft--
			if f.partsLeft <= 0 {
				f.done = true
			}
		case tag == ClipFrameCancel:
			f.partOpen = false
			f.partsLeft = 0
			f.cancelled = true
			f.done = true
			return nil
		case tag > ClipFrameChunkSize:
			f.failed = true
			return fmt.Errorf("wire: invalid clip frame chunk size %d", tag)
		default:
			f.chunkLeft = tag
		}
	}
	return nil
}

// DiscardRemaining drains all remaining parts of the framed clip until either
// ClipFrameCancel or all parts' ClipFrameEnd markers have been consumed.
func (f *FramedClipReader) DiscardRemaining() error {
	if f.done {
		return nil
	}
	if f.failed {
		return errors.New("wire: framed clip stream out of sync")
	}
	if f.partOpen {
		if err := f.DiscardPart(); err != nil {
			return err
		}
	}
	for !f.done && f.partsLeft > 0 {
		f.partOpen = true
		if err := f.DiscardPart(); err != nil {
			return err
		}
	}
	return nil
}
