package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type wireFrameRecord struct {
	typ          string
	raw          []byte
	afterVerdict bool
}

type deviceInfoTestTransport struct {
	*fakeNet
	stripDeviceInfoCap       atomic.Bool
	stripOriginalImagesCap   bool
	stripOriginalImagesV2Cap bool
	blocked                  atomic.Bool

	mu                    sync.Mutex
	conns                 map[net.Conn]struct{}
	inbound               []wireFrameRecord
	injectQueue           [][]byte
	injectAfterDevQueue   [][]byte
	deviceInfoReplacement []byte
}

func newDeviceInfoTestTransport(t *testing.T) *deviceInfoTestTransport {
	return &deviceInfoTestTransport{fakeNet: newFakeNet(t), conns: make(map[net.Conn]struct{})}
}

func (*deviceInfoTestTransport) Path(net.Conn, bool) string { return rpc.LinkPathDirect }

func (tr *deviceInfoTestTransport) SetBlocked(blocked bool) {
	tr.blocked.Store(blocked)
	if !blocked {
		return
	}
	tr.mu.Lock()
	for conn := range tr.conns {
		_ = conn.Close()
	}
	clear(tr.conns)
	tr.mu.Unlock()
}

func (tr *deviceInfoTestTransport) track(conn net.Conn) {
	tr.mu.Lock()
	tr.conns[conn] = struct{}{}
	tr.mu.Unlock()
}

func frameControlJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return frameControlRaw(b)
}

func frameControlRaw(payload []byte) []byte {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
	return append(hdr[:], payload...)
}

func (tr *deviceInfoTestTransport) queueInboundFrame(v any) {
	tr.mu.Lock()
	tr.injectQueue = append(tr.injectQueue, frameControlJSON(v))
	tr.mu.Unlock()
}

func (tr *deviceInfoTestTransport) queueInboundRaw(payload []byte) {
	tr.mu.Lock()
	tr.injectQueue = append(tr.injectQueue, frameControlRaw(payload))
	tr.mu.Unlock()
}

func (tr *deviceInfoTestTransport) queueAfterDeviceInfoFrame(v any) {
	tr.mu.Lock()
	tr.injectAfterDevQueue = append(tr.injectAfterDevQueue, frameControlJSON(v))
	tr.mu.Unlock()
}

func (tr *deviceInfoTestTransport) setDeviceInfoReplacement(payloads ...string) {
	var frames []byte
	for _, payload := range payloads {
		frames = append(frames, frameControlRaw([]byte(payload))...)
	}
	tr.mu.Lock()
	tr.deviceInfoReplacement = frames
	tr.mu.Unlock()
}

func (tr *deviceInfoTestTransport) replacementFor(typ string) []byte {
	if typ != "device_info" {
		return nil
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.deviceInfoReplacement
}

func (tr *deviceInfoTestTransport) drainQueuedFrames() [][]byte {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.injectQueue) == 0 {
		return nil
	}
	out := tr.injectQueue
	tr.injectQueue = nil
	return out
}

func (tr *deviceInfoTestTransport) drainAfterDeviceInfoFrames() [][]byte {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.injectAfterDevQueue) == 0 {
		return nil
	}
	out := tr.injectAfterDevQueue
	tr.injectAfterDevQueue = nil
	return out
}

func (tr *deviceInfoTestTransport) recordInbound(typ string, raw []byte, afterVerdict bool) {
	tr.mu.Lock()
	tr.inbound = append(tr.inbound, wireFrameRecord{
		typ:          typ,
		raw:          bytes.Clone(raw),
		afterVerdict: afterVerdict,
	})
	tr.mu.Unlock()
}

func (tr *deviceInfoTestTransport) seenDeviceInfoBeforeVerdict() bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for _, f := range tr.inbound {
		if f.typ == "device_info" && !f.afterVerdict {
			return true
		}
	}
	return false
}

func (tr *deviceInfoTestTransport) Listen(ctx context.Context) (net.Listener, error) {
	ln, err := tr.fakeNet.Listen(ctx)
	if err != nil {
		return nil, err
	}
	return &deviceInfoListener{Listener: ln, tr: tr}, nil
}

func (tr *deviceInfoTestTransport) Dial(ctx context.Context, addr string) (net.Conn, error) {
	if tr.blocked.Load() {
		return nil, net.ErrClosed
	}
	c, err := tr.fakeNet.Dial(ctx, addr)
	if err != nil {
		return nil, err
	}
	tr.track(c)
	return &deviceInfoConn{Conn: c, tr: tr}, nil
}

type deviceInfoListener struct {
	net.Listener
	tr *deviceInfoTestTransport
}

func (l *deviceInfoListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.tr.blocked.Load() {
			_ = c.Close()
			continue
		}
		l.tr.track(c)
		return &deviceInfoConn{Conn: c, tr: l.tr}, nil
	}
}

// deviceInfoConn inspects and optionally mutates/injects control frames on
// clean frame boundaries before body-carrying frames enter passthrough mode.
type deviceInfoConn struct {
	net.Conn
	tr           *deviceInfoTestTransport
	mu           sync.Mutex
	readBuf      []byte
	afterVerdict bool
	passthrough  bool
}

func (c *deviceInfoConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.readBuf) == 0 {
		if c.passthrough {
			c.mu.Unlock()
			n, err := c.Conn.Read(p)
			c.mu.Lock()
			return n, err
		}
		var hdr [4]byte
		if _, err := io.ReadFull(c.Conn, hdr[:]); err != nil {
			return 0, err
		}
		n := binary.BigEndian.Uint32(hdr[:])
		if n > wire.MaxControl {
			c.readBuf = append(c.readBuf, hdr[:]...)
			c.passthrough = true
			break
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(c.Conn, payload); err != nil {
			return 0, err
		}
		var envelope struct {
			T string `json:"t"`
		}
		_ = json.Unmarshal(payload, &envelope)
		c.tr.recordInbound(envelope.T, payload, c.afterVerdict)

		if envelope.T == "hello" && (c.tr.stripDeviceInfoCap.Load() || c.tr.stripOriginalImagesCap || c.tr.stripOriginalImagesV2Cap) {
			var h wire.Hello
			if json.Unmarshal(payload, &h) == nil {
				h.Caps = slices.DeleteFunc(h.Caps, func(cap string) bool {
					return cap == wire.CapDeviceInfo && c.tr.stripDeviceInfoCap.Load() ||
						cap == wire.CapOriginalImages && c.tr.stripOriginalImagesCap ||
						cap == "original_images_v2" && c.tr.stripOriginalImagesV2Cap
				})
				if rewritten, err := json.Marshal(h); err == nil {
					payload = rewritten
					binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
				}
			}
		}

		if replacement := c.tr.replacementFor(envelope.T); len(replacement) != 0 {
			c.readBuf = append(c.readBuf, replacement...)
		} else {
			c.readBuf = append(c.readBuf, hdr[:]...)
			c.readBuf = append(c.readBuf, payload...)
		}
		if envelope.T == "verdict" {
			var v wire.Verdict
			if json.Unmarshal(payload, &v) == nil && v.OK {
				c.afterVerdict = true
			}
		}
		if envelope.T == "clip" || envelope.T == "relay_chunk_data" {
			c.passthrough = true
		} else if c.afterVerdict {
			for _, extra := range c.tr.drainQueuedFrames() {
				c.readBuf = append(c.readBuf, extra...)
			}
			if envelope.T == "device_info" {
				for _, extra := range c.tr.drainAfterDeviceInfoFrames() {
					c.readBuf = append(c.readBuf, extra...)
				}
			}
		}
	}
	n := copy(p, c.readBuf)
	c.readBuf = c.readBuf[n:]
	return n, nil
}

func TestOriginalImageLegacyPeerE2E(t *testing.T) {
	trA, trB := newDeviceInfoTestTransport(t), newDeviceInfoTestTransport(t)
	trA.stripOriginalImagesCap = true
	a := newDeviceInfoNode(t, t.TempDir(), trA, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSMacOS}, nil)
	b := newDeviceInfoNode(t, t.TempDir(), trB, api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
	start(t, a)
	start(t, b)
	pairTwo(t, a, b)
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewGray(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	handle, err := a.e.ImportContent(bg, api.ContentInput{Representations: []api.RepresentationInput{{
		MIME: MimeJPEG, Size: int64(encoded.Len()), Reader: &encoded,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.e.ReleaseContent(bg, handle.LeaseID) }()
	id := commitQueued(t, a.e, handle)
	op := waitSend(t, a.e, id)
	if len(op.Targets) != 1 || op.Targets[0].State != api.TargetFailed ||
		op.Targets[0].Error == nil || op.Targets[0].Error.Code != api.CodeUnsupported ||
		op.Targets[0].Error.Message != OriginalImageUpgradeMessage {
		t.Fatalf("expected explicit unsupported target, got %+v", op.Targets)
	}
	if items := received(b.e); len(items) != 0 {
		t.Fatal("legacy target received an original-image part without negotiation")
	}
	deliverTextAndWait(t, a.e, b.e, "legacy-compatible clipboard")
}

func TestOriginalImageV2LegacyPeerE2E(t *testing.T) {
	relay := relayserver.New(relayserver.Config{})
	server := httptest.NewServer(http.HandlerFunc(relay.ServeHTTP))
	t.Cleanup(server.Close)
	t.Cleanup(relay.Close)
	trA, trB := newDeviceInfoTestTransport(t), newDeviceInfoTestTransport(t)
	trA.stripOriginalImagesV2Cap = true
	a := newDeviceInfoRelayNode(t, t.TempDir(), trA, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSMacOS}, server.URL)
	b := newDeviceInfoRelayNode(t, t.TempDir(), trB, api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, server.URL)
	start(t, a)
	start(t, b)
	pairTwo(t, a, b)
	eventually(t, "legacy peer relay route ready", func() bool {
		devices, err := a.e.ListDevices(bg)
		return err == nil && len(devices) == 1 && len(devices[0].Bindings) == 1 && devices[0].Bindings[0].RelayRouteReady
	})
	encoded, err := os.ReadFile(filepath.Join("testdata", "original-image-v2", "animation.gif"))
	if err != nil {
		t.Fatal(err)
	}
	handle, err := a.e.ImportContent(bg, api.ContentInput{Representations: []api.RepresentationInput{{
		MIME: "image/gif", Size: int64(len(encoded)), Reader: bytes.NewReader(encoded),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.e.ReleaseContent(bg, handle.LeaseID) }()
	id := commitQueued(t, a.e, handle)
	op := waitSend(t, a.e, id)
	if len(op.Targets) != 1 || op.Targets[0].State != api.TargetFailed ||
		op.Targets[0].Error == nil || op.Targets[0].Error.Code != api.CodeUnsupported ||
		op.Targets[0].Error.Message != OriginalImageUpgradeMessage {
		t.Fatalf("expected v2 unsupported target, got %+v", op.Targets)
	}
	if items := received(b.e); len(items) != 0 {
		t.Fatal("legacy target received a v2 image without negotiation")
	}
	var jpegBytes bytes.Buffer
	if err := jpeg.Encode(&jpegBytes, image.NewGray(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	legacy, err := a.e.ImportContent(bg, api.ContentInput{Representations: []api.RepresentationInput{{
		MIME: MimeJPEG, Size: int64(jpegBytes.Len()), Reader: &jpegBytes,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.e.ReleaseContent(bg, legacy.LeaseID) }()
	legacyID := commitQueued(t, a.e, legacy)
	if sent := waitSend(t, a.e, legacyID); len(sent.Targets) != 1 || sent.Targets[0].State != api.TargetSent {
		t.Fatalf("v1 image was rejected by v2 gate: %+v", sent.Targets)
	}
	beforeOffline := len(received(b.e))

	trA.SetBlocked(true)
	trB.SetBlocked(true)
	eventually(t, "legacy peer direct session closed with relay route retained", func() bool {
		devices, err := a.e.ListDevices(bg)
		return err == nil && len(devices) == 1 && len(devices[0].Bindings) == 1 &&
			devices[0].Bindings[0].Connection != api.Connected && devices[0].Bindings[0].RelayRouteReady
	})
	offlineID := commitQueued(t, a.e, handle)
	offline := waitSend(t, a.e, offlineID)
	if len(offline.Targets) != 1 || offline.Targets[0].State != api.TargetFailed ||
		offline.Targets[0].Error == nil || offline.Targets[0].Error.Code != api.CodeUnsupported ||
		offline.Targets[0].Error.Message != OriginalImageUpgradeMessage {
		t.Fatalf("expected offline legacy route to reject v2 image, got %+v", offline.Targets)
	}
	if items := received(b.e); len(items) != beforeOffline {
		t.Fatalf("legacy target received an offline v2 image: %+v", items)
	}
	jpegID := commitQueued(t, a.e, legacy)
	jpegSend := waitSend(t, a.e, jpegID)
	if len(jpegSend.Targets) != 1 || jpegSend.Targets[0].State != api.TargetSent ||
		jpegSend.Targets[0].TransportRoute != api.RouteRelay {
		t.Fatalf("v1 JPEG was rejected on offline relay route: %+v", jpegSend.Targets)
	}
	receipt, err := json.MarshalIndent(map[string]any{
		"source_sha256":        fmt.Sprintf("%x", sha256.Sum256(encoded)),
		"offline_gif":          string(offline.Targets[0].Error.Code),
		"offline_jpeg_route":   string(jpegSend.Targets[0].TransportRoute),
		"offline_jpeg_state":   string(jpegSend.Targets[0].State),
		"relay_route_retained": true,
		"replay":               "TMPDIR=/private/tmp go test -count=1 -run '^TestOriginalImageV2LegacyPeerE2E$' ./engine -v -artifacts",
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "original-image-v2-legacy-relay.json"), receipt, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("legacy Relay receipt: %s", receipt)
}

type capturedDeviceInfoCallback struct {
	connID string
	token  string
	info   plugin.DeviceInfo
}

type deviceInfoTapPlugin struct {
	*tailcat.Plugin
	mu        sync.Mutex
	rawOnPeer func(connID, sessionToken string, info plugin.DeviceInfo)
	captured  []capturedDeviceInfoCallback
}

func (p *deviceInfoTapPlugin) SetDeviceInfoCallbacks(
	provide func() plugin.DeviceInfo,
	onPeerDeviceInfo func(connID, sessionToken string, info plugin.DeviceInfo),
) {
	p.mu.Lock()
	p.rawOnPeer = onPeerDeviceInfo
	p.mu.Unlock()
	p.Plugin.SetDeviceInfoCallbacks(provide, func(connID, sessionToken string, info plugin.DeviceInfo) {
		p.mu.Lock()
		p.captured = append(p.captured, capturedDeviceInfoCallback{
			connID: connID,
			token:  sessionToken,
			info:   info,
		})
		cb := p.rawOnPeer
		p.mu.Unlock()
		if cb != nil {
			cb(connID, sessionToken, info)
		}
	})
}

func (p *deviceInfoTapPlugin) lastCaptured() (capturedDeviceInfoCallback, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.captured) == 0 {
		return capturedDeviceInfoCallback{}, false
	}
	return p.captured[len(p.captured)-1], true
}

func (p *deviceInfoTapPlugin) invokeRaw(connID, token string, info plugin.DeviceInfo) {
	p.mu.Lock()
	cb := p.rawOnPeer
	p.mu.Unlock()
	if cb != nil {
		cb(connID, token, info)
	}
}

func newDeviceInfoNode(t *testing.T, dir string, tr *deviceInfoTestTransport, info api.DeviceInfo, wrap func(*tailcat.Plugin) plugin.Plugin) node {
	t.Helper()
	tc := tailcat.NewOn(tr)
	var p plugin.Plugin = tc
	if wrap != nil {
		p = wrap(tc)
	}
	settings := DefaultSettings()
	// This fixture observes negotiated Tailcat frames and capabilities.
	settings.Sync.LanDirect.Enabled = false
	e, err := New(bg, Options{
		DataDir:         dir,
		Audit:           &api.AuditOptions{Enabled: true},
		LocalDeviceInfo: info,
		Settings:        settings,
		Plugins:         []api.PluginInstance{{Plugin: p, Builtin: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(bg) })
	return node{e: e, dir: dir}
}

func newDeviceInfoRelayNode(t *testing.T, dir string, tr *deviceInfoTestTransport, info api.DeviceInfo, relayURL string) node {
	t.Helper()
	settings := DefaultSettings()
	settings.Sync.LanDirect.Enabled = false
	settings.Sync.Relay = api.RelaySyncSettings{Enabled: true, URL: relayURL, MaxBytes: 2 << 20}
	e, err := New(bg, Options{
		DataDir: dir, LocalDeviceInfo: info, Settings: settings,
		Plugins: []api.PluginInstance{{Plugin: tailcat.NewOn(tr), Builtin: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(bg) })
	return node{e: e, dir: dir}
}

func deliverTextAndWait(t *testing.T, from, to *Engine, text string) {
	t.Helper()
	before := len(received(to))
	eventually(t, "clipboard text delivered", func() bool {
		h := importText(t, from, text)
		commit, err := commitHandle(from, h)
		if err != nil || commit.Phase != api.SubmissionCommitted || commit.SyncDisposition != api.SyncQueued || commit.OperationID == "" {
			return false
		}
		id := commit.OperationID
		op := waitSend(t, from, id)
		if len(op.Targets) != 1 || op.Targets[0].State != api.TargetSent {
			return false
		}
		for i := 0; i < 20; i++ {
			recs := received(to)
			if len(recs) > before {
				for _, r := range recs[before:] {
					if string(r.PeerID) == string(selfID(from)) {
						return true
					}
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	})
}

func TestPeerDeviceInfoE2EApprovalIsolationPersistenceAndUnpair(t *testing.T) {
	trA := newDeviceInfoTestTransport(t)
	trB := newDeviceInfoTestTransport(t)
	dirA, dirB := t.TempDir(), t.TempDir()
	a := newDeviceInfoNode(t, dirA, trA, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSMacOS}, nil)
	b := newDeviceInfoNode(t, dirB, trB, api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
	start(t, a)
	start(t, b)

	tk, err := a.e.ExportPairingTicket(bg)
	if err != nil {
		t.Fatal(err)
	}
	op, err := b.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "join-0041", Ticket: tk.Ticket})
	if err != nil {
		t.Fatal(err)
	}
	waitOp(t, b.e, op, api.PhaseSucceeded)

	// Pending state on both sides must omit device_info and send no control frame before mutual approval.
	eventually(t, "pending visible on both sides", func() bool {
		da, okA := listedDevice(a, b)
		db, okB := listedDevice(b, a)
		return okA && okB && da.Trust == api.DeviceTrustPending && db.Trust == api.DeviceTrustPending
	})
	da, _ := listedDevice(a, b)
	db, _ := listedDevice(b, a)
	if da.Info != nil || db.Info != nil || da.SyncCompatibility != nil || db.SyncCompatibility != nil {
		t.Fatal("pending devices leaked device information")
	}
	if trA.seenDeviceInfoBeforeVerdict() || trB.seenDeviceInfoBeforeVerdict() {
		t.Fatal("device_info sent before mutual verdict")
	}

	subA, err := a.e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = subA.Close() }()

	revBeforeA := da.Revision
	bindRevBeforeA := da.Bindings[0].Revision

	approve(t, a, b)
	approve(t, b, a)

	eventually(t, "both sides exchange device_info", func() bool {
		da, okA := listedDevice(a, b)
		db, okB := listedDevice(b, a)
		return okA && okB && da.Info != nil && db.Info != nil &&
			*da.Info == (api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}) &&
			*db.Info == (api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSMacOS})
	})

	// Saving device_info must not bump device or binding revisions (only ApproveDevice incremented them by 1).
	da, _ = listedDevice(a, b)
	if compatibility := da.SyncCompatibility; compatibility == nil || compatibility.Status != "match" ||
		compatibility.LocalVersion != api.SyncCompatibilityVersion || compatibility.PeerVersion != api.SyncCompatibilityVersion ||
		compatibility.PeerVersionObservedMS == 0 || compatibility.PeerVersionCached {
		t.Fatalf("approved peer sync compatibility = %+v", compatibility)
	}
	if da.Revision != revBeforeA+1 || da.Bindings[0].Revision != bindRevBeforeA+1 {
		t.Fatalf("unexpected revision bump after device_info: dev %d->%d binding %d->%d",
			revBeforeA, da.Revision, bindRevBeforeA, da.Bindings[0].Revision)
	}

	// Verify EventDevices was emitted for the update.
	sawDeviceEvent := false
	deadline := time.After(2 * time.Second)
	for !sawDeviceEvent {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for EventDevices")
		default:
		}
		ctx, cancel := context.WithTimeout(bg, 2*time.Second)
		ev, err := subA.Next(ctx)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if ev.Kind == api.EventDevices {
			for _, obj := range ev.Objects {
				if obj.Type == "device" && obj.ID == da.ID {
					sawDeviceEvent = true
				}
			}
		}
	}

	// Offline + local restart persistence.
	_ = b.e.Close(bg)
	_ = a.e.Close(bg)

	// Keep the loopback endpoints so either restarted device can dial its stored peer.
	a2 := newDeviceInfoNode(t, dirA, trA, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSMacOS}, nil)
	a2.e.localSyncCompatibilityVersion = api.SyncCompatibilityVersion + 1
	start(t, a2)

	ds, err := a2.e.ListDevices(bg)
	if err != nil || len(ds) != 1 || ds[0].Info == nil {
		t.Fatalf("after restart offline peer lost device_info: %+v %v", ds, err)
	}
	if *ds[0].Info != (api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}) {
		t.Fatalf("persisted info = %+v", *ds[0].Info)
	}
	if compatibility := ds[0].SyncCompatibility; compatibility == nil || compatibility.Status != "update_peer" ||
		compatibility.LocalVersion != api.SyncCompatibilityVersion+1 || compatibility.PeerVersion != api.SyncCompatibilityVersion ||
		compatibility.PeerVersionObservedMS != da.SyncCompatibility.PeerVersionObservedMS || !compatibility.PeerVersionCached {
		t.Fatalf("offline peer sync compatibility after local upgrade = %+v", compatibility)
	}

	b2 := newDeviceInfoNode(t, dirB, trB, api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
	start(t, b2)
	eventually(t, "both sides report the version difference after reconnect", func() bool {
		peerA, okA := listedDevice(a2, b2)
		peerB, okB := listedDevice(b2, a2)
		return okA && okB && peerA.SyncCompatibility != nil && peerB.SyncCompatibility != nil &&
			peerA.SyncCompatibility.Status == "update_peer" && !peerA.SyncCompatibility.PeerVersionCached &&
			peerA.SyncCompatibility.PeerVersionObservedMS > da.SyncCompatibility.PeerVersionObservedMS &&
			peerB.SyncCompatibility.Status == "update_local" && !peerB.SyncCompatibility.PeerVersionCached
	})
	deliverTextAndWait(t, b2.e, a2.e, "sync-while-versions-differ")

	_ = b2.e.Close(bg)
	b3 := newDeviceInfoNode(t, dirB, trB, api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
	b3.e.localSyncCompatibilityVersion = api.SyncCompatibilityVersion + 1
	start(t, b3)
	eventually(t, "both peers match after the other device upgrades", func() bool {
		peerA, okA := listedDevice(a2, b3)
		peerB, okB := listedDevice(b3, a2)
		return okA && okB && peerA.SyncCompatibility != nil && peerB.SyncCompatibility != nil &&
			peerA.SyncCompatibility.Status == "match" && !peerA.SyncCompatibility.PeerVersionCached &&
			peerB.SyncCompatibility.Status == "match" && !peerB.SyncCompatibility.PeerVersionCached
	})
	deliverTextAndWait(t, b3.e, a2.e, "sync-after-both-upgrade")
	_ = b3.e.Close(bg)

	// Whole-device unpair removes device_info; re-pairing into pending must not leak old tombstone metadata.
	if err := a2.e.UnpairDevice(bg, api.UnpairDeviceRequest{ID: ds[0].ID, ExpectedRevision: ds[0].Revision}); err != nil {
		t.Fatal(err)
	}
	if dsAfter, err := a2.e.ListDevices(bg); err != nil || len(dsAfter) != 0 {
		t.Fatalf("after unpair: %+v %v", dsAfter, err)
	}

	// Restart B and re-join A -> pending on A must have Info == nil.
	rejoining := newDeviceInfoNode(t, dirB, newDeviceInfoTestTransport(t), api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
	start(t, rejoining)
	tk2, err := a2.e.ExportPairingTicket(bg)
	if err != nil {
		t.Fatal(err)
	}
	op2, err := rejoining.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "rejoin-0041", Ticket: tk2.Ticket})
	if err != nil {
		t.Fatal(err)
	}
	waitOp(t, rejoining.e, op2, api.PhaseSucceeded)
	eventually(t, "re-paired device pending without stale device_info", func() bool {
		d, ok := listedDevice(a2, rejoining)
		return ok && d.Trust == api.DeviceTrustPending && d.Info == nil && d.SyncCompatibility == nil
	})
}

func TestPeerDeviceInfoE2ELegacyUpgradeAndMalformedFrames(t *testing.T) {
	t.Run("legacy-peer-upgrade", func(t *testing.T) {
		trA := newDeviceInfoTestTransport(t)
		trB := newDeviceInfoTestTransport(t)
		// Simulate an older peer B that does not advertise CapDeviceInfo.
		trA.stripDeviceInfoCap.Store(true)
		dirA, dirB := t.TempDir(), t.TempDir()
		a := newDeviceInfoNode(t, dirA, trA, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSLinux}, nil)
		b := newDeviceInfoNode(t, dirB, trB, api.DeviceInfo{Kind: api.DeviceKindTablet, OS: api.DeviceOSiOS}, nil)
		start(t, a)
		start(t, b)
		pairTwo(t, a, b)

		// Even without CapDeviceInfo, pairing and clipboard sync work, and Info stays nil.
		deliverTextAndWait(t, b.e, a.e, "legacy-sync-ok")
		if d, ok := listedDevice(a, b); !ok || d.Info != nil || d.SyncCompatibility == nil ||
			d.SyncCompatibility.Status != "unknown" || d.SyncCompatibility.PeerVersionObservedMS != 0 {
			t.Fatalf("legacy peer reported device info or compatibility: %+v, %+v", d.Info, d.SyncCompatibility)
		}

		// Upgrade B (stop stripping CapDeviceInfo) and reconnect under the same DeviceID.
		_ = b.e.Close(bg)
		trA.stripDeviceInfoCap.Store(false)
		trB2 := newDeviceInfoTestTransport(t)
		b2 := newDeviceInfoNode(t, dirB, trB2, api.DeviceInfo{Kind: api.DeviceKindTablet, OS: api.DeviceOSiOS}, nil)
		start(t, b2)
		_ = a.e.NotifyNetworkChanged(bg)

		eventually(t, "upgraded peer populates device_info without re-pairing", func() bool {
			d, ok := listedDevice(a, b2)
			return ok && d.Info != nil && *d.Info == (api.DeviceInfo{Kind: api.DeviceKindTablet, OS: api.DeviceOSiOS})
		})
		deliverTextAndWait(t, b2.e, a.e, "upgraded-sync-ok")
	})

	t.Run("unnegotiated-capability-ignores-device-info", func(t *testing.T) {
		trA := newDeviceInfoTestTransport(t)
		trB := newDeviceInfoTestTransport(t)
		trA.stripDeviceInfoCap.Store(true)
		trA.queueInboundFrame(wire.DeviceInfo{T: "device_info", Kind: "phone", OS: "ios"})

		a := newDeviceInfoNode(t, t.TempDir(), trA, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSWindows}, nil)
		b := newDeviceInfoNode(t, t.TempDir(), trB, api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
		start(t, a)
		start(t, b)
		pairTwo(t, a, b)

		deliverTextAndWait(t, b.e, a.e, "unnegotiated-still-syncs")
		if d, ok := listedDevice(a, b); !ok || d.Info != nil {
			t.Fatalf("expected unnegotiated device_info frame to be ignored, got %+v", d.Info)
		}
	})

	t.Run("oversize-malformed-and-duplicate-frames-ignored", func(t *testing.T) {
		trA := newDeviceInfoTestTransport(t)
		trB := newDeviceInfoTestTransport(t)

		// Queue bad frames that arrive right after verdict and before/after B's single real frame:
		// 1. Oversize (>128 bytes)
		trA.queueInboundRaw([]byte(`{"t":"device_info","kind":"tablet","os":"ios","padding":"` + string(bytes.Repeat([]byte("x"), 100)) + `"}`))
		// 2. Non-string kind/os types (number, null, array, bool)
		trA.queueInboundRaw([]byte(`{"t":"device_info","kind":123,"os":"ios"}`))
		trA.queueInboundRaw([]byte(`{"t":"device_info","kind":null,"os":"ios"}`))
		trA.queueInboundRaw([]byte(`{"t":"device_info","kind":["tablet"],"os":"ios"}`))
		trA.queueInboundRaw([]byte(`{"t":"device_info","kind":"tablet","os":true}`))
		trA.queueInboundRaw([]byte(`{"t":"device_info","kind":`))
		for _, version := range []string{"null", "0", "-1", "1.5", "4294967296", `"9"`} {
			trA.queueInboundRaw([]byte(`{"t":"device_info","kind":"tablet","os":"ios","sync_compat_version":` + version + `}`))
		}
		// 3. Duplicate valid-looking frame injected right after B's own valid report
		trA.queueAfterDeviceInfoFrame(wire.DeviceInfo{T: "device_info", Kind: "tablet", OS: "windows"})

		a := newDeviceInfoNode(t, t.TempDir(), trA, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSLinux}, nil)
		b := newDeviceInfoNode(t, t.TempDir(), trB, api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
		start(t, a)
		start(t, b)
		pairTwo(t, a, b)

		// The bad frames are ignored, B's genuine frame is accepted once, and the duplicate is ignored.
		eventually(t, "valid frame accepted amidst bad and duplicate frames", func() bool {
			d, ok := listedDevice(a, b)
			return ok && d.Info != nil && *d.Info == (api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid})
		})
		deliverTextAndWait(t, b.e, a.e, "sync-survives-malformed-device-info")
		d, _ := listedDevice(a, b)
		if d.Info == nil || *d.Info != (api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}) {
			t.Fatalf("duplicate or malformed frame overwrote stored info: %+v", d.Info)
		}
	})

	t.Run("unknown-and-missing-fields-normalize", func(t *testing.T) {
		trA := newDeviceInfoTestTransport(t)
		trB := newDeviceInfoTestTransport(t)
		trA.setDeviceInfoReplacement(`{"t":"device_info","kind":"watch","os":"plan9","sync_compat_version":2}`)

		dirA, dirB := t.TempDir(), t.TempDir()
		a := newDeviceInfoNode(t, dirA, trA, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSMacOS}, nil)
		b := newDeviceInfoNode(t, dirB, trB, api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
		start(t, a)
		start(t, b)
		pairTwo(t, a, b)

		eventually(t, "unknown string values normalized to unknown", func() bool {
			d, ok := listedDevice(a, b)
			return ok && d.Info != nil && *d.Info == (api.DeviceInfo{Kind: api.DeviceKindUnknown, OS: api.DeviceOSUnknown}) &&
				d.SyncCompatibility != nil && d.SyncCompatibility.Status == "update_local" && !d.SyncCompatibility.PeerVersionCached
		})
		original, _ := listedDevice(a, b)
		_ = b.e.Close(bg)
		trA.setDeviceInfoReplacement(`{"t":"device_info","kind":"tablet","os":"ios","sync_compat_version":0}`)
		b2 := newDeviceInfoNode(t, dirB, newDeviceInfoTestTransport(t), api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
		start(t, b2)
		_ = a.e.NotifyNetworkChanged(bg)
		deliverTextAndWait(t, b2.e, a.e, "sync-without-valid-version-report")
		if d, ok := listedDevice(a, b2); !ok || d.SyncCompatibility == nil || d.SyncCompatibility.Status != "update_local" ||
			!d.SyncCompatibility.PeerVersionCached || d.SyncCompatibility.PeerVersionObservedMS != original.SyncCompatibility.PeerVersionObservedMS {
			t.Fatalf("live session with invalid report should project cached compatibility: %+v", d.SyncCompatibility)
		}

		// Reconnect on a new session with missing kind field -> replaces both fields together.
		_ = b2.e.Close(bg)
		trA.setDeviceInfoReplacement(
			`{"t":"device_info","os":`,
			`{"t":"device_info","os":"linux"}`,
		)
		b3 := newDeviceInfoNode(t, dirB, newDeviceInfoTestTransport(t), api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
		start(t, b3)
		_ = a.e.NotifyNetworkChanged(bg)

		eventually(t, "valid report without a version replaces the prior report and recommends a peer update", func() bool {
			d, ok := listedDevice(a, b3)
			return ok && d.Info != nil && *d.Info == (api.DeviceInfo{Kind: api.DeviceKindUnknown, OS: api.DeviceOSLinux}) &&
				d.SyncCompatibility != nil && d.SyncCompatibility.Status == "update_peer" && d.SyncCompatibility.PeerVersion == 0 &&
				!d.SyncCompatibility.PeerVersionCached &&
				d.SyncCompatibility.PeerVersionObservedMS > original.SyncCompatibility.PeerVersionObservedMS
		})
		deliverTextAndWait(t, b3.e, a.e, "sync-without-reported-version")
		legacy, err := a.e.GetDevice(bg, original.ID)
		if err != nil || legacy.SyncCompatibility == nil {
			t.Fatalf("read legacy peer compatibility: %+v, %v", legacy.SyncCompatibility, err)
		}
		if err := b3.e.Close(bg); err != nil {
			t.Fatal(err)
		}
		eventually(t, "offline legacy peer shows a cached reminder", func() bool {
			d, err := a.e.GetDevice(bg, legacy.ID)
			return err == nil && d.SyncCompatibility != nil && d.SyncCompatibility.Status == "update_peer" &&
				d.SyncCompatibility.PeerVersionCached && d.SyncCompatibility.PeerVersionObservedMS == legacy.SyncCompatibility.PeerVersionObservedMS
		})

		trA.setDeviceInfoReplacement()
		b4 := newDeviceInfoNode(t, dirB, newDeviceInfoTestTransport(t), api.DeviceInfo{Kind: api.DeviceKindTablet, OS: api.DeviceOSiOS}, nil)
		start(t, b4)
		_ = a.e.NotifyNetworkChanged(bg)
		eventually(t, "peer upgrade clears the reminder without re-pairing", func() bool {
			d, ok := listedDevice(a, b4)
			return ok && d.SyncCompatibility != nil && d.SyncCompatibility.Status == "match" &&
				d.SyncCompatibility.PeerVersion == api.SyncCompatibilityVersion && !d.SyncCompatibility.PeerVersionCached
		})
	})

	t.Run("unparsed-t-bad-frame-closes-and-recovers", func(t *testing.T) {
		trA := newDeviceInfoTestTransport(t)
		trB := newDeviceInfoTestTransport(t)
		dirA, dirB := t.TempDir(), t.TempDir()
		a := newDeviceInfoNode(t, dirA, trA, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSMacOS}, nil)
		b := newDeviceInfoNode(t, dirB, trB, api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
		start(t, a)
		start(t, b)
		pairTwo(t, a, b)

		eventually(t, "initial device_info saved", func() bool {
			d, ok := listedDevice(a, b)
			return ok && d.Info != nil && *d.Info == (api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid})
		})

		// Inject a malformed JSON wire frame whose "t" cannot be parsed on the next session;
		// ReadRaw rejects it per existing framing, closes that connection, and recovery preserves stored Info.
		_ = b.e.Close(bg)
		trA.queueInboundRaw([]byte(`{not-valid-json`))
		b2 := newDeviceInfoNode(t, dirB, newDeviceInfoTestTransport(t), api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
		start(t, b2)
		_ = a.e.NotifyNetworkChanged(bg)

		deliverTextAndWait(t, b2.e, a.e, "recovers-after-bad-framing")
		d, ok := listedDevice(a, b2)
		if !ok || d.Info == nil || *d.Info != (api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}) {
			t.Fatalf("stored info lost or altered after bad frame recovery: %+v", d.Info)
		}
	})
}

func TestPeerDeviceInfoE2ESupersededAndRevokedLateCallbacks(t *testing.T) {
	trA := newDeviceInfoTestTransport(t)
	trB := newDeviceInfoTestTransport(t)
	var tapA *deviceInfoTapPlugin
	dirA, dirB := t.TempDir(), t.TempDir()

	a := newDeviceInfoNode(t, dirA, trA, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSMacOS}, func(tc *tailcat.Plugin) plugin.Plugin {
		tapA = &deviceInfoTapPlugin{Plugin: tc}
		return tapA
	})
	b := newDeviceInfoNode(t, dirB, trB, api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}, nil)
	start(t, a)
	start(t, b)
	pairTwo(t, a, b)

	eventually(t, "initial device_info accepted", func() bool {
		d, ok := listedDevice(a, b)
		_, tapped := tapA.lastCaptured()
		return ok && tapped && d.Info != nil && *d.Info == (api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid})
	})
	bID := string(selfID(b.e))
	firstGrant, _ := tapA.lastCaptured()

	// 1. Late report from a disconnected/ended session must be ignored.
	_ = b.e.Close(bg)
	eventually(t, "peer disconnected", func() bool {
		d, err := a.e.GetDevice(bg, bID)
		return err == nil && len(d.Bindings) > 0 && d.Bindings[0].Connection != api.Connected
	})
	tapA.invokeRaw(firstGrant.connID, firstGrant.token, plugin.DeviceInfo{Kind: "tablet", OS: "windows"})
	if d, err := a.e.GetDevice(bg, bID); err != nil || d.Info == nil || *d.Info != (api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}) {
		t.Fatalf("late disconnected session report overwrote info: %+v %v", d.Info, err)
	}

	// 2. Reconnect B with updated info -> session s2 supersedes s1; late s1 callback cannot overwrite s2.
	b2 := newDeviceInfoNode(t, dirB, newDeviceInfoTestTransport(t), api.DeviceInfo{Kind: api.DeviceKindTablet, OS: api.DeviceOSiOS}, nil)
	start(t, b2)
	_ = a.e.NotifyNetworkChanged(bg)

	eventually(t, "s2 updates device_info to tablet/ios", func() bool {
		d, ok := listedDevice(a, b2)
		secondGrant, tapped := tapA.lastCaptured()
		return ok && tapped && secondGrant.connID != firstGrant.connID &&
			d.Info != nil && *d.Info == (api.DeviceInfo{Kind: api.DeviceKindTablet, OS: api.DeviceOSiOS})
	})
	secondGrant, _ := tapA.lastCaptured()

	tapA.invokeRaw(firstGrant.connID, firstGrant.token, plugin.DeviceInfo{Kind: "computer", OS: "linux"})
	if d, _ := listedDevice(a, b2); d.Info == nil || *d.Info != (api.DeviceInfo{Kind: api.DeviceKindTablet, OS: api.DeviceOSiOS}) {
		t.Fatalf("superseded s1 report overwrote s2 info: %+v", d.Info)
	}

	// 3. Unpair, then let the peer reconnect without approving it again.
	// A late report with s2's revoked grant must not restore its device info.
	d, _ := listedDevice(a, b2)
	if err := a.e.UnpairDevice(bg, api.UnpairDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := b2.e.NotifyNetworkChanged(bg); err != nil {
		t.Fatal(err)
	}
	eventually(t, "revoked peer reconnects as pending", func() bool {
		d, ok := listedDevice(a, b2)
		return ok && d.Trust == api.DeviceTrustPending && len(d.Bindings) == 1 && d.Bindings[0].State == api.BindingPending
	})
	tapA.invokeRaw(secondGrant.connID, secondGrant.token, plugin.DeviceInfo{Kind: "phone", OS: "android", SyncCompatVersion: 2})
	pending, err := a.e.GetDevice(bg, bID)
	if err != nil || pending.Trust != api.DeviceTrustPending || pending.Info != nil || pending.SyncCompatibility != nil ||
		len(pending.Bindings) != 1 || pending.Bindings[0].State != api.BindingPending {
		t.Fatalf("late revoked session report changed the pending device: %+v %v", pending, err)
	}
	stored, err := a.e.st.Device(bID)
	if err != nil || stored.DeviceKind != "" || stored.DeviceOS != "" || stored.PeerSyncCompatVersion != 0 || stored.PeerSyncVersionObservedMS != 0 {
		t.Fatalf("late revoked session report restored device info: kind=%q os=%q version=%d observed=%d err=%v",
			stored.DeviceKind, stored.DeviceOS, stored.PeerSyncCompatVersion, stored.PeerSyncVersionObservedMS, err)
	}
}
