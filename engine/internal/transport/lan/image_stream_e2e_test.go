package lan

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// The transport fixture starts after identity verification. The peer reads
// the actual smux frames, including the legacy close-on-unknown behavior.
func TestLANImageStreamCompatibility(t *testing.T) {
	for _, mode := range []string{"legacy", "silent", "cancelled", "missing-v1", "v1-only", "bad-version", "unsolicited", "lost-reply"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
			defer cancel()
			left, right := net.Pipe()
			defer func() { _ = left.Close() }()
			defer func() { _ = right.Close() }()
			out := &duplex{ctx: ctx, current: func() bool { return true }}
			in := &duplex{ctx: ctx, current: func() bool { return true }}
			if err := out.bind(left, false); err != nil {
				t.Fatal(err)
			}
			if err := in.bind(right, true); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = out.mux.Close() }()
			defer func() { _ = in.mux.Close() }()
			payload := &fixtureSource{data: []byte("private-marker")}
			id := fixtureID("private-transfer")
			m := rpc.Clip{WireID: id, Origin: "fixture", Hash: fixtureID("hash"),
				Parts: []rpc.ClipPart{{Kind: "representation", MIME: clip.HEIC, Size: rpc.U64(len(payload.data))}}}
			attempt, abort := context.WithCancel(ctx)
			defer abort()
			result := make(chan error, 1)
			go func() {
				_, err := out.send(attempt, rpc.Send{DispatchID: id, Clip: m}, payload, nil)
				result <- err
			}()
			stream, err := in.mux.AcceptStream()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = stream.Close() }()
			_ = stream.SetDeadline(time.Now().Add(3 * time.Second))
			w := wire.NewConn(stream)
			kind, raw, err := w.ReadLANControl()
			var probe map[string]json.RawMessage
			if err != nil || kind != "lan_clip_caps" || json.Unmarshal(raw, &probe) != nil || len(probe) != 3 ||
				string(probe["v"]) != "1" || string(probe["caps"]) != `["original_images","original_images_v2"]` {
				t.Fatal("expected only a generic capability probe")
			}
			switch mode {
			case "legacy":
				_ = stream.Close()
			case "silent", "cancelled":
				if mode == "cancelled" {
					abort()
				}
				_ = stream.SetReadDeadline(time.Now().Add(controlTimeout + 2*time.Second))
				if _, _, err := w.ReadRaw(); !errors.Is(err, io.EOF) {
					t.Fatal("expected stream closure without an offer", err)
				}
			default:
				reply := map[string]any{"t": "lan_clip_caps_ack", "v": 1, "caps": []string{wire.CapOriginalImages, wire.CapOriginalImagesV2}}
				switch mode {
				case "missing-v1":
					reply["caps"] = []string{wire.CapOriginalImagesV2}
				case "v1-only":
					reply["caps"] = []string{wire.CapOriginalImages}
				case "bad-version":
					reply["v"] = 2
				case "unsolicited":
					reply["t"] = "clip_ready"
				}
				if err := w.WriteJSON(reply); err != nil {
					t.Fatal(err)
				}
				if mode == "lost-reply" {
					if typ, _, err := w.ReadRaw(); err != nil || typ != "clip" {
						t.Fatal("missing negotiated header", err)
					}
					_ = stream.Close()
				} else if _, _, err := w.ReadRaw(); !errors.Is(err, io.EOF) {
					t.Fatal("unexpected data or timeout after refusal", err)
				}
			}
			select {
			case err := <-result:
				if err == nil || errors.Is(err, ErrImageUnsupported) != (mode != "lost-reply" && mode != "cancelled") {
					t.Fatal("wrong fallback classification", err)
				}
			case <-ctx.Done():
				t.Fatal("sender did not settle")
			}
			if payload.reads.Load() != 0 {
				t.Fatal("body read before clip_ready")
			}
			// A legacy peer can still use the original clipboard stream on this socket.
			go func() { _, err := payload.send(ctx, out, "text"); result <- err }()
			text, err := in.mux.AcceptStream()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = text.Close() }()
			_ = text.SetDeadline(time.Now().Add(2 * time.Second))
			if typ, _, err := wire.NewConn(text).ReadRaw(); err != nil || typ != "clip" {
				t.Fatal("legacy clip framing changed", err)
			}
			_ = text.Close()
			select {
			case err := <-result:
				if err == nil {
					t.Fatal("closed text stream was acknowledged")
				}
			case <-ctx.Done():
				t.Fatal("text stream did not close")
			}
		})
	}
}

// Exercise the real receiver: a capability reply on one smux stream must
// never admit an original header on the next stream, even for the same peer.
func TestLANImageStreamAdmission(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	left, right := net.Pipe()
	defer func() { _ = left.Close() }()
	defer func() { _ = right.Close() }()
	out := &duplex{ctx: ctx, current: func() bool { return true }}
	in := &duplex{ctx: ctx, peer: "sender", current: func() bool { return true }, receiver: &fixturePeer{remote: "sender"}}
	if err := out.bind(left, false); err != nil {
		t.Fatal(err)
	}
	if err := in.bind(right, true); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.mux.Close() }()
	go func() { defer in.running.Done(); in.serve() }()
	defer func() { cancel(); in.running.Wait() }()
	for _, tc := range []struct {
		name, mime string
		caps       []string
		want       string
	}{
		{"v1-jpeg", clip.JPEG, []string{wire.CapOriginalImages}, "clip_ready"},
		{"bare-jpeg", clip.JPEG, nil, "clip_ack"},
		{"v1-heic", clip.HEIC, []string{wire.CapOriginalImages}, "clip_ack"},
		{"bare-webp", clip.WebP, nil, "clip_ack"},
		{"v2-heic", clip.HEIC, []string{wire.CapOriginalImages, wire.CapOriginalImagesV2}, "clip_ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream, err := out.mux.OpenStream()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = stream.Close() }()
			_ = stream.SetDeadline(time.Now().Add(2 * time.Second))
			w := wire.NewConn(stream)
			if tc.caps != nil {
				if err := w.WriteJSON(imageCaps{T: imageHello, V: wire.Version, Caps: tc.caps}); err != nil {
					t.Fatal(err)
				}
				if kind, _, err := w.ReadLANControl(); err != nil || kind != imageAck {
					t.Fatal("no capability reply", err)
				}
			}
			id := fixtureID(tc.name)
			msg := wire.Clip{T: "clip", ID: id, Origin: "sender", Hash: fixtureID("image")}
			if err := w.WriteFramedHeader(msg, []wire.OutPart{{Kind: "image", Name: tc.mime, Size: 4}}); err != nil {
				t.Fatal(err)
			}
			kind, raw, err := w.ReadLANControl()
			var ack wire.ClipAck
			if err != nil || kind != tc.want || json.Unmarshal(raw, &ack) != nil || ack.ID != id ||
				tc.want == "clip_ack" && ack.Status != wire.ClipAckDiscarded {
				t.Fatalf("unexpected grant %s for %s: %v", kind, tc.name, err)
			}
		})
	}
}
