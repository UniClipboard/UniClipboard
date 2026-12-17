// Package clipstream shares clipboard framing and admission between peer transports.
package clipstream

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	EventTimeout        = 5 * time.Second
	DefaultAckTimeout   = 30 * time.Second
	ProgressMinInterval = 200 * time.Millisecond
	progressMinBytes    = 256 << 10
	maxAckIDBytes       = 128
)

func ParseClipAck(raw []byte) (wire.ClipAck, bool) {
	var ack wire.ClipAck
	if json.Unmarshal(raw, &ack) != nil || ack.ID == "" || len(ack.ID) > maxAckIDBytes {
		return ack, false
	}
	switch ack.Status {
	case wire.ClipAckReceived, wire.ClipAckDiscarded, wire.ClipAckFailed:
	default:
		return ack, false
	}
	if ack.Status != wire.ClipAckDiscarded || ack.Reason != rpc.CodeLimitExceeded {
		ack.Reason = ""
	}
	return ack, true
}

func Authorize(ctx context.Context, msg rpc.Send, src plugin.SendSource) (rpc.SendGrant, error) {
	return src.Authorize(ctx, rpc.Authorize{
		DispatchID: msg.DispatchID, ContentHandle: msg.ContentHandle,
		ConnectionID: msg.ConnectionID, SessionToken: msg.SessionToken,
	})
}

func SendProgress(ctx context.Context, src plugin.SendSource, grantID string, size int64) func(int64, int) {
	lastBytes := int64(-1)
	var lastReport time.Time
	return func(bytesSent int64, partIndex int) {
		if bytesSent <= lastBytes || bytesSent > size {
			return
		}
		now := time.Now()
		if lastBytes >= 0 && bytesSent < size && bytesSent-lastBytes < progressMinBytes && now.Sub(lastReport) < ProgressMinInterval {
			return
		}
		lastBytes, lastReport = bytesSent, now
		_ = src.ReportProgress(ctx, rpc.SendProgress{
			GrantID: grantID, Stage: rpc.SendStageSending, BytesSent: rpc.U64(bytesSent),
			TotalBytes: rpc.U64(size), PartIndex: &partIndex,
		})
	}
}

type wireSendParts struct {
	Parts   []wire.OutPart
	readers []io.Closer
	Err     error
}

func (p *wireSendParts) Close() {
	for _, r := range p.readers {
		_ = r.Close()
	}
	p.readers = nil
}

// OpenParts gives both transports the same part layout and TIFF packing.
// Release partially opened sources here. The caller owns a successful result.
func OpenParts(ctx context.Context, c rpc.Clip, src plugin.SendSource, grantID string) (result *wireSendParts, err error) {
	out := &wireSendParts{Parts: make([]wire.OutPart, len(c.Parts))}
	defer func() {
		if err != nil {
			out.Close()
		}
	}()
	for i, p := range c.Parts {
		rc, err := src.OpenPart(ctx, grantID, i)
		if err != nil {
			return nil, err
		}
		out.readers = append(out.readers, rc)
		part := wire.OutPart{Size: int64(p.Size), R: &srcReader{r: rc, fail: &out.Err}}
		switch {
		case p.Kind == "file":
			part.Kind, part.Name = "file", p.Name
		case clip.IsOriginalImage(p.MIME):
			part.Kind, part.Name = "image", p.MIME
		default:
			part.Kind, part.Name = "fmt", p.MIME
		}
		if p.Kind == "representation" && p.MIME == clip.TIFF {
			packed, packedSize, packErr := wire.PackTIFF(ctx, "", part.R, part.Size)
			if packed != nil {
				out.readers = append(out.readers, packed)
			}
			switch {
			case out.Err != nil:
				return nil, out.Err
			case ctx.Err() != nil:
				return nil, rpc.NewError(rpc.CodeCancelled)
			case packErr != nil:
				return nil, rpc.NewError(rpc.CodeUnavailable)
			}
			part.R, part.PackedSize = packed, packedSize
		}
		out.Parts[i] = part
	}
	return out, nil
}

func Header(c rpc.Clip) wire.Clip {
	return wire.Clip{
		T: "clip", ID: c.WireID, Origin: c.Origin, TS: int64(c.AtMs), Hash: c.Hash,
		SendSeq: uint64(c.SendSeq), SendIntent: c.SendIntent,
		ReconnectCandidate: c.ReconnectCandidate,
		SourceApplication:  c.SourceApplication.Clone(), TraceParent: wire.SanitizeTraceParent(c.TraceParent),
	}
}

func RPCClip(m *wire.Clip) rpc.Clip {
	c := rpc.Clip{
		WireID: m.ID, Origin: m.Origin, AtMs: rpc.U64(max(m.TS, 0)), Hash: m.Hash,
		SendSeq: rpc.U64(m.SendSeq), SendIntent: m.SendIntent,
		ReconnectCandidate: m.ReconnectCandidate,
		SourceApplication:  m.SourceApplication.Clone(), TraceParent: wire.SanitizeTraceParent(m.TraceParent),
		Parts: make([]rpc.ClipPart, 0, len(m.Parts)),
	}
	for i, p := range m.Parts {
		part := rpc.ClipPart{Index: i, Size: rpc.U64(p.Size)}
		if p.Kind == "file" {
			part.Kind, part.Name = "file", p.Name
		} else {
			part.Kind, part.MIME = "representation", p.Name
		}
		c.Parts = append(c.Parts, part)
	}
	return c
}

func NewReceiveParts(w *wire.Conn, m *wire.Clip, observation *BodyObservation) *recvParts {
	parts := &recvParts{w: w, m: m, observation: observation}
	if m.Framed {
		parts.framed = wire.NewFramedClipReader(w, len(m.Parts))
	}
	return parts
}

// srcReader remembers the first error of a content source, so a failure of the
// content can be told from a failure of the connection.
type srcReader struct {
	r    io.Reader
	fail *error
}

func (s *srcReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && err != io.EOF && *s.fail == nil {
		*s.fail = err
	}
	return n, err
}

func Measure(parts []rpc.ClipPart) (int64, string) {
	var size int64
	kind := ""
	for _, p := range parts {
		size += int64(p.Size)
		k := "text"
		if p.Kind == "file" {
			k = "files"
		} else if len(p.MIME) >= 6 && p.MIME[:6] == "image/" {
			k = "image"
		}
		if kind == "" {
			kind = k
		} else if kind != k {
			kind = "mixed"
		}
	}
	if kind == "" {
		kind = "unknown"
	}
	return size, kind
}
