package session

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

func parseClipAck(raw []byte) (wire.ClipAck, bool) {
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

func authorizeClip(ctx context.Context, msg rpc.Send, src plugin.SendSource) (rpc.SendGrant, error) {
	return src.Authorize(ctx, rpc.Authorize{
		DispatchID: msg.DispatchID, ContentHandle: msg.ContentHandle,
		ConnectionID: msg.ConnectionID, SessionToken: msg.SessionToken,
	})
}

func clipSendProgress(ctx context.Context, src plugin.SendSource, grantID string, size int64) func(int64, int) {
	lastBytes := int64(-1)
	var lastReport time.Time
	return func(bytesSent int64, partIndex int) {
		if bytesSent <= lastBytes || bytesSent > size {
			return
		}
		now := time.Now()
		if lastBytes >= 0 && bytesSent < size && bytesSent-lastBytes < progressMinBytes && now.Sub(lastReport) < progressMinInterval {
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
	parts   []wire.OutPart
	readers []io.Closer
	err     error
}

func (p *wireSendParts) close() {
	for _, r := range p.readers {
		_ = r.Close()
	}
	p.readers = nil
}

// openWireParts gives both transports the same part layout and TIFF packing.
// The returned readers must close even when only some parts were acquired.
func openWireParts(ctx context.Context, c rpc.Clip, src plugin.SendSource, grantID string) (*wireSendParts, error) {
	out := &wireSendParts{parts: make([]wire.OutPart, len(c.Parts))}
	for i, p := range c.Parts {
		rc, err := src.OpenPart(ctx, grantID, i)
		if err != nil {
			return out, err
		}
		out.readers = append(out.readers, rc)
		part := wire.OutPart{Size: int64(p.Size), R: &srcReader{r: rc, fail: &out.err}}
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
			case out.err != nil:
				return out, out.err
			case ctx.Err() != nil:
				return out, rpc.NewError(rpc.CodeCancelled)
			case packErr != nil:
				return out, rpc.NewError(rpc.CodeUnavailable)
			}
			part.R, part.PackedSize = packed, packedSize
		}
		out.parts[i] = part
	}
	return out, nil
}

func wireClipHeader(c rpc.Clip) wire.Clip {
	return wire.Clip{
		T: "clip", ID: c.WireID, Origin: c.Origin, TS: int64(c.AtMs), Hash: c.Hash,
		SendSeq: uint64(c.SendSeq), SendIntent: c.SendIntent,
		ReconnectCandidate: c.ReconnectCandidate,
		SourceApplication:  c.SourceApplication.Clone(), TraceParent: wire.SanitizeTraceParent(c.TraceParent),
	}
}

func rpcClip(m *wire.Clip) rpc.Clip {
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

func wireRecvParts(w *wire.Conn, m *wire.Clip, observation *bodyObservation) *recvParts {
	parts := &recvParts{w: w, m: m, observation: observation}
	if m.Framed {
		parts.framed = wire.NewFramedClipReader(w, len(m.Parts))
	}
	return parts
}
