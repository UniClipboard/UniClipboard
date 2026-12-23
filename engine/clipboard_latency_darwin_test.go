//go:build darwin && unic_e2e

package engine_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	randv2 "math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	localapi "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/nativeboard"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relayserver"
)

type clipboardLatencySample struct {
	Kind             string  `json:"kind"`
	Bytes            int     `json:"bytes"`
	SHA256           string  `json:"sha256"`
	PhaseMS          int     `json:"host_phase_ms"`
	CopyToRequestMS  float64 `json:"copy_to_request_ms"`
	TransferMS       float64 `json:"transfer_ms"`
	CommitToWriteMS  float64 `json:"commit_to_write_ms"`
	EndToEndMS       float64 `json:"end_to_end_ms"`
	CopyToReadbackMS float64 `json:"copy_to_readback_ms"`
}

type clipboardRelayTiming struct {
	http.RoundTripper
	creates chan time.Time
}

func (tr clipboardRelayTiming) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transfers") {
		select {
		case tr.creates <- time.Now():
		case <-r.Context().Done():
		}
	}
	return tr.RoundTripper.RoundTrip(r)
}

func clipboardRelayPair(t *testing.T, timings ...clipboardRelayTiming) (*engine.Engine, *engine.Engine) {
	t.Helper()
	const limit = 25 << 20
	srv := relayserver.New(relayserver.Config{MaxTransferBytes: limit})
	server := httptest.NewServer(srv)
	t.Cleanup(func() { srv.Close(); server.Close() })
	caps := clipboardintegration.DesktopWriteCapabilities()
	caps.ReadFormats, caps.ReadFiles, caps.Observe = caps.WriteFormats, true, api.AbilityAvailable
	src := engine.Options{HostCapabilities: caps, InboxDir: t.TempDir()}
	dst := engine.Options{HostCapabilities: caps, InboxDir: t.TempDir()}
	peers := [...]*engine.Options{&src, &dst}
	for i, timing := range timings {
		engine.ConfigureRelayForTest(peers[i], func(c *relayclient.Config) {
			c.HTTPClient = &http.Client{Transport: timing, Timeout: 30 * time.Second}
		})
	}
	ta, tb := newToggleTransport(), newToggleTransport()
	a := startRelayTestEngineWithPlugin(t, "Sender", server.URL, true, limit, tailcat.NewOn(ta), src)
	b := startRelayTestEngineWithPlugin(t, "Receiver", server.URL, true, limit, tailcat.NewOn(tb), dst)
	aid, bid := pairAndConnect(t, a, b)
	waitFleetRoute(t, a, bid, true, true)
	waitFleetRoute(t, b, aid, true, true)
	ta.SetBlocked(true)
	tb.SetBlocked(true)
	waitFleetRoute(t, a, bid, true, false)
	waitFleetRoute(t, b, aid, true, false)
	for _, peer := range []*engine.Engine{a, b} {
		if err := updateRelayEngineSettings(t, peer, func(s *engine.Settings) {
			s.Sync.TransportPolicy = api.TransportPolicy{Enabled: true, Cloud: true}
		}); err != nil {
			t.Fatal("cannot select Relay only")
		}
	}
	return a, b
}

type clipboardLatencyHost struct {
	clipboardintegration.Local
	*nativeboard.Board
	done     <-chan struct{}
	external *nativeboard.Board
	changes  chan api.ObservationResult
	writes   chan clipboardLatencyWrite
	applied  chan struct{}
}

type clipboardLatencyWrite struct {
	at     time.Time
	copyID string
}

func (h *clipboardLatencyHost) ObserveClipboard(ctx context.Context, o api.Observation) (api.ObservationResult, error) {
	result, err := h.Local.ObserveClipboard(ctx, o)
	if o.Mode == api.ObserveChange {
		if err != nil {
			result = api.ObservationResult{}
		}
		select {
		case h.changes <- result:
		case <-ctx.Done():
		}
	}
	return result, err
}

func (h *clipboardLatencyHost) WriteWithCopyID(s clip.Snapshot, expected string) (string, error) {
	id, err := h.Board.WriteWithCopyID(s, expected)
	select {
	case h.writes <- clipboardLatencyWrite{time.Now(), id}:
	case <-h.done:
	}
	return id, err
}

func startClipboardLatencyHost(t *testing.T, e *engine.Engine) *clipboardLatencyHost {
	t.Helper()
	name := "org.uniclipboard.e2e.latency." + rand.Text()
	open := func() *nativeboard.Board {
		b, err := nativeboard.NamedForE2E(name)
		if err != nil {
			t.Fatal("cannot open private macOS pasteboard")
		}
		return b
	}
	board := open()
	t.Cleanup(func() {
		if err := board.ReleaseForE2E(); err != nil {
			t.Error("cannot release private pasteboard")
		}
	})
	h := &clipboardLatencyHost{
		Engine: e, Board: board, done: t.Context().Done(), external: open(),
		changes: make(chan api.ObservationResult, 8), writes: make(chan clipboardLatencyWrite, 8), applied: make(chan struct{}, 8),
	}
	host := clipboardintegration.New(h, h, 0, func(ev localapi.Event) {
		if ev.Kind == "received" {
			select {
			case h.applied <- struct{}{}:
			case <-h.done:
			}
		}
	})
	host.Initialize(t.Context())
	if !host.Ready() {
		t.Fatal("private pasteboard baseline failed")
	}
	done := make(chan struct{})
	go func() { defer close(done); host.Run(t.Context()) }()
	t.Cleanup(func() { <-done })
	return h
}

func clipboardLatencyFixture(t *testing.T, kind string, index int) (clip.Snapshot, []byte) {
	t.Helper()
	source := randv2.NewChaCha8([32]byte{byte(index)})
	switch kind {
	case "text":
		data := []byte(fmt.Sprintf("%0128d", index))
		return clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: data}}}, data
	case "image":
		img := image.NewGray(image.Rect(0, 0, 1024, 1020))
		_, _ = source.Read(img.Pix)
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		// Use a valid ancillary chunk before IEND for an exact 1 MiB PNG.
		padding := (1 << 20) - buf.Len()
		if padding < 12 {
			t.Fatal("PNG fixture exceeds its size budget")
		}
		chunk := make([]byte, padding)
		binary.BigEndian.PutUint32(chunk, uint32(padding-12))
		copy(chunk[4:], "paDd")
		binary.BigEndian.PutUint32(chunk[padding-4:], crc32.ChecksumIEEE(chunk[4:padding-4]))
		data := slices.Insert(buf.Bytes(), buf.Len()-12, chunk...)
		return clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: data}}}, data
	default:
		data := make([]byte, 5<<20)
		_, _ = source.Read(data)
		name := fmt.Sprintf("sample-%02d.bin", index)
		path := filepath.Join(t.TempDir(), name)
		if os.WriteFile(path, data, 0o600) != nil {
			t.Fatal("cannot prepare file fixture")
		}
		return clip.Snapshot{Files: []clip.File{{Name: name, Path: path, Size: int64(len(data))}}}, data
	}
}

func clipboardLatencyWait[T any](t *testing.T, ch <-chan T, stage string) T {
	t.Helper()
	select {
	case x := <-ch:
		return x
	case <-time.After(15 * time.Second):
		t.Fatalf("timeout waiting for %s", stage)
	}
	panic("unreachable")
}

func measureClipboardLatency(t *testing.T, src, dst *clipboardLatencyHost, timing clipboardRelayTiming, kind string, index, offset int) clipboardLatencySample {
	t.Helper()
	snap, body := clipboardLatencyFixture(t, kind, index)
	// Shift input relative to the native polling clock between copies.
	time.Sleep(time.Duration(430+(index*137)%400) * time.Millisecond)
	// Subscribe per copy after the previous receipt has been dismissed.
	// Publication is inside the commit lock. A post-commit diagnostic can
	// arrive after the adapter has already written to the pasteboard.
	sub, err := dst.SubscribeEvents(t.Context())
	if err != nil {
		t.Fatal("cannot observe receive commit")
	}
	defer func() { _ = sub.Close() }()
	start := time.Now()
	if src.external.Write(snap) != nil {
		t.Fatal("private pasteboard copy failed")
	}
	change := clipboardLatencyWait(t, src.changes, "automatic capture")
	if change.Disposition != api.DispSubmitted || change.OperationID == "" {
		t.Fatalf("no automatic send: %s", change.Disposition)
	}
	request := clipboardLatencyWait(t, timing.creates, "Relay create")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var commit time.Time
	for commit.IsZero() {
		event, err := sub.Next(ctx)
		if err != nil {
			t.Fatal("missing receive commit")
		}
		if event.Kind == api.EventReceived && len(event.Objects) > 0 && event.Objects[0].Type == "received" {
			// Anchor the event to the request's monotonic clock. Mixing
			// wall and monotonic deltas would make the stage sum drift.
			commit = request.Add(time.UnixMilli(event.AtMs).Sub(request))
		}
	}
	write := clipboardLatencyWait(t, dst.writes, "native write")
	if !request.After(start) || !commit.After(request) || !write.at.After(commit) {
		t.Fatal("out-of-order clipboard timestamps")
	}
	clipboardLatencyWait(t, dst.applied, "verified apply")
	back, err := dst.external.Read()
	defer back.ReleaseOriginalImages()
	if err != nil || write.copyID == "" || back.CopyID != write.copyID {
		t.Fatal("private pasteboard generation mismatch")
	}
	if kind == "file" {
		if len(back.Files) != 1 || len(back.Parts) != 0 || filepath.Base(back.Files[0].Path) != snap.Files[0].Name || back.Files[0].Path == snap.Files[0].Path {
			t.Fatal("file reference mismatch")
		}
		got, err := os.ReadFile(back.Files[0].Path)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatal("file bytes mismatch")
		}
	} else if len(back.Files) != 0 || len(back.Parts) != 1 || back.Parts[0].Format != snap.Parts[0].Format || !bytes.Equal(back.Parts[0].Data, body) {
		t.Fatal("pasteboard representation mismatch")
	}
	readback := time.Since(start)
	waitUntil(t, 10*time.Second, "Relay storage confirmation", func() bool {
		op, err := src.GetOperation(t.Context(), change.OperationID)
		if err != nil || !op.Done() {
			return false
		}
		if len(op.Targets) != 1 || op.Targets[0].State != api.TargetSent || op.Targets[0].TransportRoute != api.RouteRelay || op.Targets[0].ReceiptStage != api.ReceiptStageRelayStored {
			t.Fatal("missing Relay-only storage receipt")
		}
		return true
	})
	ms := func(d time.Duration) float64 { return d.Seconds() * 1000 }
	return clipboardLatencySample{
		Kind: kind, Bytes: len(body), SHA256: fmt.Sprintf("%x", sha256.Sum256(body)), PhaseMS: offset,
		CopyToRequestMS: ms(request.Sub(start)), TransferMS: ms(commit.Sub(request)),
		CommitToWriteMS: ms(write.at.Sub(commit)), EndToEndMS: ms(write.at.Sub(start)),
		CopyToReadbackMS: ms(readback),
	}
}

func TestClipboardLatencyE2E(t *testing.T) {
	path := os.Getenv("UNIC_CLIPBOARD_LATENCY_RESULTS")
	if path == "" {
		t.Skip("set UNIC_CLIPBOARD_LATENCY_RESULTS to a fresh JSON path")
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	var samples []clipboardLatencySample
	t.Cleanup(func() {
		if len(samples) != 30 {
			t.Errorf("measured %d/30 clipboard copies", len(samples))
		}
		if err := json.NewEncoder(out).Encode(map[string]any{"passed": !t.Failed(), "samples": samples}); err != nil {
			t.Error(err)
		}
		if err := out.Close(); err != nil {
			t.Error(err)
		}
	})
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	t.Cleanup(tr.CloseIdleConnections)
	timing := clipboardRelayTiming{tr, make(chan time.Time, 8)}
	a, b := clipboardRelayPair(t, timing)
	kinds := []string{"text", "image", "file"}
	// Stagger both hosts so their periodic fallback timers do not lock
	// the entire run to a single sender-to-receiver phase.
	for phase, offset := range []int{197, 47, 345, 121, 269} {
		if !t.Run(fmt.Sprintf("offset-%d", offset), func(t *testing.T) {
			src := startClipboardLatencyHost(t, a)
			time.Sleep(time.Duration(offset) * time.Millisecond)
			dst := startClipboardLatencyHost(t, b)
			for k := range 6 {
				kind := kinds[(phase+k)%len(kinds)]
				samples = append(samples, measureClipboardLatency(t, src, dst, timing, kind, 6*phase+k+1, offset))
			}
			time.Sleep(650 * time.Millisecond)
			if len(src.writes)+len(src.changes)+len(dst.writes)+len(dst.changes)+len(dst.applied)+len(timing.creates) != 0 {
				t.Fatal("unexpected clipboard echo or duplicate delivery")
			}
			ops, err := b.ListOperations(t.Context())
			if err != nil {
				t.Fatal("cannot verify receiver operations")
			}
			for _, op := range ops {
				if op.Kind == api.OperationSend {
					t.Fatal("receiver sent a copy back")
				}
			}
		}) {
			t.FailNow()
		}
	}
}

// A matching pasteboard alone cannot prove delivery. Read the new receipt
// independently and require it to be excluded from automatic write-back.
func clipboardRepeatReceipt(t *testing.T, h *clipboardLatencyHost, previous api.ReceiptID, want []byte) api.ReceiptID {
	t.Helper()
	ctx := t.Context()
	var receipt api.ReceivedContent
	waitUntil(t, 5*time.Second, "new matching receipt", func() bool {
		rs, err := h.ListReceived(ctx)
		if err != nil {
			t.Fatal("cannot list matching receipts")
		}
		if len(rs) == 0 || rs[0].ReceiptID == previous {
			return false
		}
		receipt = rs[0]
		return true
	})
	if !receipt.AutoApplySuperseded || receipt.SendIntent != "automatic" ||
		len(receipt.Content.Parts) != 1 || receipt.Content.Parts[0].MIME != clip.Text {
		t.Fatal("identical automatic delivery did not preserve the local copy")
	}
	handle, err := h.RetainContent(ctx, receipt.Content.ID)
	if err != nil {
		t.Fatal("cannot retain matching receipt")
	}
	defer func() { _ = h.ReleaseContent(ctx, handle.LeaseID) }()
	reader, err := h.ReadContent(ctx, handle.LeaseID, receipt.Content.Parts[0].ID)
	if err != nil {
		t.Fatal("cannot open matching receipt")
	}
	got, err := io.ReadAll(reader)
	if reader.Close() != nil || err != nil || !bytes.Equal(got, want) {
		t.Fatal("matching receipt text mismatch")
	}
	return receipt.ReceiptID
}

func TestClipboardRepeatE2E(t *testing.T) {
	path := os.Getenv("UNIC_CLIPBOARD_REPEAT_RESULTS")
	if path == "" {
		t.Skip("set UNIC_CLIPBOARD_REPEAT_RESULTS to a fresh JSON path")
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	const quiet = 650 * time.Millisecond
	var steps []string
	var elapsed time.Duration
	t.Cleanup(func() {
		if err := json.NewEncoder(out).Encode(map[string]any{
			"passed": !t.Failed(), "steps": steps, "repeat_ms": elapsed.Milliseconds(), "quiet_ms": quiet.Milliseconds(),
		}); err != nil {
			t.Error(err)
		}
		if err := out.Close(); err != nil {
			t.Error(err)
		}
	})
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	t.Cleanup(tr.CloseIdleConnections)
	// Unbuffered create notifications hold each POST until its capture is
	// confirmed. This also lets both peers copy before either receives.
	forward := clipboardRelayTiming{tr, make(chan time.Time)}
	reverse := clipboardRelayTiming{tr, make(chan time.Time)}
	left, right := clipboardRelayPair(t, forward, reverse)
	type peer struct {
		*clipboardLatencyHost
		timing     clipboardRelayTiming
		generation string
		receipt    api.ReceiptID
	}
	a := &peer{clipboardLatencyHost: startClipboardLatencyHost(t, left), timing: forward}
	b := &peer{clipboardLatencyHost: startClipboardLatencyHost(t, right), timing: reverse}
	copyText := func(src *peer, snap clip.Snapshot) {
		t.Helper()
		id, err := src.external.WriteWithCopyID(snap, src.generation)
		if err != nil || id == "" || id == src.generation {
			t.Fatal("independent copy did not advance the private pasteboard generation")
		}
		src.generation = id
	}
	capture := func(src *peer) {
		t.Helper()
		r := clipboardLatencyWait(t, src.changes, "independent automatic capture")
		if r.Disposition != api.DispSubmitted || r.OperationID == "" {
			t.Fatalf("independent copy did not send automatically: %s", r.Disposition)
		}
	}
	deliver := func(src, dst *peer, snap clip.Snapshot, same bool) {
		t.Helper()
		clipboardLatencyWait(t, src.timing.creates, "Relay create")
		if same {
			dst.receipt = clipboardRepeatReceipt(t, dst.clipboardLatencyHost, dst.receipt, snap.Parts[0].Data)
		} else {
			write := clipboardLatencyWait(t, dst.writes, "native write")
			clipboardLatencyWait(t, dst.applied, "verified apply")
			if write.copyID == "" || write.copyID == dst.generation {
				t.Fatal("native write did not advance the private pasteboard generation")
			}
			dst.generation = write.copyID
		}
		back, err := dst.external.Read()
		defer back.ReleaseOriginalImages()
		if err != nil || back.CopyID != dst.generation || len(back.Files) != 0 || len(back.Parts) != 1 ||
			back.Parts[0].Format != clip.Text || !bytes.Equal(back.Parts[0].Data, snap.Parts[0].Data) {
			t.Fatal("private pasteboard text or generation mismatch")
		}
	}
	checkQuiet := func(wantA, wantB int) {
		t.Helper()
		select {
		case <-forward.creates:
			t.Fatal("unexpected Relay request from A")
		case <-reverse.creates:
			t.Fatal("unexpected Relay request from B")
		case <-time.After(quiet):
		}
		for h, want := range map[*peer]int{a: wantA, b: wantB} {
			if len(h.writes)+len(h.changes)+len(h.applied) != 0 || h.external.ClipboardGeneration() != h.generation {
				t.Fatal("unexpected native write or automatic capture")
			}
			ops, err := h.ListOperations(t.Context())
			if err != nil {
				t.Fatal("cannot verify automatic sends")
			}
			sends := 0
			for _, op := range ops {
				if op.Kind == api.OperationSend {
					sends++
				}
			}
			if sends != want {
				t.Fatalf("got %d send operations, want %d", sends, want)
			}
		}
	}

	x, _ := clipboardLatencyFixture(t, "text", 1)
	y, _ := clipboardLatencyFixture(t, "text", 2)
	z, _ := clipboardLatencyFixture(t, "text", 3)
	start := time.Now()
	for _, step := range []struct {
		name     string
		src, dst *peer
		text     clip.Snapshot
		same     bool
	}{
		{"initial-write", a, b, x, false},
		{"repeat-received-text", b, a, x, true},
		{"different-text", b, a, y, false},
		{"return-to-first-text", b, a, x, false},
	} {
		t.Log(step.name)
		copyText(step.src, step.text)
		capture(step.src)
		deliver(step.src, step.dst, step.text, step.same)
		steps = append(steps, step.name)
	}
	elapsed = time.Since(start)
	if elapsed >= 3*time.Second {
		t.Fatalf("repeat sequence exceeded the echo window: %v", elapsed)
	}
	checkQuiet(1, 3)
	steps = append(steps, "repeat-quiet")

	copyText(a, z)
	copyText(b, z)
	capture(a)
	capture(b)
	deliver(a, b, z, true)
	deliver(b, a, z, true)
	checkQuiet(2, 4)
	steps = append(steps, "simultaneous-copies-quiet")
}
