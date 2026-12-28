package lan

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// ErrImageUnsupported is returned only before a clipboard header or body
// was offered. An older peer closes the unknown stream and keeps its mux.
var ErrImageUnsupported = errors.New("LAN peer did not negotiate original images")

const (
	imageHello = "lan_clip_caps"
	imageAck   = "lan_clip_caps_ack"
)

type imageCaps struct {
	T    string   `json:"t"`
	V    int      `json:"v"`
	Caps []string `json:"caps"`
}

func (m imageCaps) supports(parts []rpc.ClipPart) bool {
	for _, part := range parts {
		if part.Kind != "representation" || !clip.IsOriginalImage(part.MIME) {
			continue
		}
		if !slices.Contains(m.Caps, wire.CapOriginalImages) ||
			clip.IsV2OriginalImage(part.MIME) && !slices.Contains(m.Caps, wire.CapOriginalImagesV2) {
			return false
		}
	}
	return true
}

func localImageCaps(kind string) imageCaps {
	return imageCaps{T: kind, V: wire.Version, Caps: []string{wire.CapOriginalImages, wire.CapOriginalImagesV2}}
}

// Each clip uses a fresh authenticated stream. No device-wide capability
// cache can survive a disconnect, a peer downgrade or a grant change.
func (c *Conn) negotiateImages(ctx context.Context, parts []rpc.ClipPart) error {
	if !slices.ContainsFunc(parts, func(p rpc.ClipPart) bool {
		return p.Kind == "representation" && clip.IsOriginalImage(p.MIME)
	}) {
		return nil
	}
	probe, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	// Only caller cancellation closes the stream during the read. The probe
	// deadline must leave the authorization check intact for fallback.
	stop := context.AfterFunc(ctx, c.close)
	defer stop()
	deadline, _ := probe.Deadline()
	_ = c.stream.SetReadDeadline(deadline)
	defer func() { _ = c.stream.SetReadDeadline(time.Time{}) }()
	if !c.Authorized() || c.writeFrame(probe, localImageCaps(imageHello)) != nil {
		return landirect.ErrUnreachable
	}
	_, raw, err := c.stream.Wire.ReadLANControl()
	callerDeadline, bounded := ctx.Deadline()
	if ctx.Err() != nil || bounded && !time.Now().Before(callerDeadline) || !c.Authorized() || c.owner.mux.IsClosed() {
		return landirect.ErrUnreachable
	}
	var reply imageCaps
	if err != nil || probe.Err() != nil || json.Unmarshal(raw, &reply) != nil || reply.T != imageAck || reply.V != wire.Version || !reply.supports(parts) {
		return ErrImageUnsupported
	}
	return nil
}

func (c *Conn) receiveImageOffer(raw []byte, receiver clipReceiver) {
	var hello imageCaps
	if len(raw) > wire.MaxLANControl || json.Unmarshal(raw, &hello) != nil || hello.T != imageHello ||
		hello.V != wire.Version || !slices.Contains(hello.Caps, wire.CapOriginalImages) {
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, controlTimeout)
	defer cancel()
	if c.writeFrame(ctx, localImageCaps(imageAck)) != nil {
		return
	}
	_ = c.stream.SetReadDeadline(time.Now().Add(offerTimeout))
	typ, header, err := c.stream.Wire.ReadRaw()
	if err != nil || typ != "clip" || !c.Authorized() {
		return
	}
	_ = c.stream.SetReadDeadline(time.Time{})
	c.receiveClip(header, receiver, hello)
}
