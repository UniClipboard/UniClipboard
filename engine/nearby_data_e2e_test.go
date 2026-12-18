package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/landirect"
)

// From the repository root, use a private multicast LAN and a fresh output directory.
// python3 -B engine/testdata/nearby-data-faults.py "$out"
// go test -c -overlay="$out/overlay.json" -o "$out/peers" ./engine/nearby_e2e_test.go ./engine/nearby_files_e2e_test.go ./engine/nearby_data_e2e_test.go
// UNIC_LAN_E2E=1 "$out/peers" -test.v -test.parallel=2 -test.timeout=265s -test.artifacts -test.outputdir="$out" -test.run '^TestNearbyDataFaultsEndToEnd$'
func TestNearbyDataFaultsEndToEnd(t *testing.T) {
	runNearbyDataCases(t, nearbyDataCases())
}

// The authenticated sender returns one inconsistent page. A final valid
// transfer on the same binding distinguishes rejection from a broken link.
func TestNearbyManifestEndToEnd(t *testing.T) {
	runNearbyDataCases(t, []nearbyDataCase{
		{name: "manifest-path"}, {name: "manifest-parent"}, {name: "manifest-count"},
		{name: "manifest-total"}, {name: "manifest-cursor"}, {name: "forward", success: true},
	})
}

// A short write on an admitted transfer must leave no receipt or visible root.
// The following transfer must still work without a new authorization.
func TestNearbyDiskWriteEndToEnd(t *testing.T) {
	runNearbyDataCases(t, []nearbyDataCase{{name: "disk-write"}, {name: "forward", success: true}})
}

func runNearbyDataCases(t *testing.T, cases []nearbyDataCase) {
	fixture, ok := any(new(landirect.Endpoint)).(interface {
		SetNearbyDataFaultForTest(string, any)
	})
	if !ok {
		t.Skip("build with the nearby-data-faults.py overlay")
	}
	if os.Getenv("UNIC_NEARBY_ROLE") != "" {
		t.Fatal("data fault counters require both isolated roles in this process")
	}
	defer fixture.SetNearbyDataFaultForTest("", nil)
	testNearbyPair(t, func(t *testing.T, opts *engine.Options) nearbyExercise {
		inbox := configureNearbyInbox(t, opts)
		return func(ctx context.Context, e *engine.Engine, peer, role, initiator string, exchange func(string, string) string) {
			var evidence strings.Builder
			defer func() {
				if os.WriteFile(filepath.Join(t.ArtifactDir(), "data-faults.txt"), []byte(evidence.String()), 0o600) != nil {
					t.Error("write data fault evidence")
				}
			}()
			for _, sender := range []string{"mac", "ios"} {
				for _, c := range cases {
					step := sender + "-" + c.name
					outgoing := role == sender
					before := nearbyDataSnapshot(ctx, t, e, inbox)
					probe := &nearbyDataProbe{fault: c, counts: make(map[string]int64), ranges: make(map[int64]int64)}
					if outgoing {
						fixture.SetNearbyDataFaultForTest(c.name, probe)
					}
					exchange("ready-"+step, "1")
					if outgoing {
						c.send(ctx, t, e, step, peer)
					}
					exchange("terminal-"+step, "1")
					// Both endpoints observe delayed retries and duplicate effects.
					select {
					case <-ctx.Done():
						t.Fatal("duplicate observation interrupted")
					case <-time.After(time.Second):
					}
					after := nearbyDataSnapshot(ctx, t, e, inbox)
					fmt.Fprintf(&evidence, "initiator=%s role=%s case=%s window_ms=1000 ", initiator, role, step)
					if outgoing {
						probe.check(t, step, &evidence)
					}
					c.checkSide(t, step, peer, inbox, outgoing, before, after, &evidence)
					exchange("observed-"+step, "1")
				}
			}
		}
	})
}

type nearbyDataCase struct {
	name            string
	percent, faults int64
	success         bool
}

func nearbyDataCases() []nearbyDataCase {
	cases := []nearbyDataCase{
		{name: "forward", success: true}, {name: "reverse", success: true},
		{name: "unreachable"}, {name: "server-pin"}, {name: "client-pin"}, {name: "expired"},
		{name: "token"}, {name: "transfer-id"}, {name: "reverse-token"}, {name: "reverse-id"},
	}
	for _, percent := range []int64{10, 50, 99} {
		for _, faults := range []int64{1, 2} {
			cases = append(cases, nearbyDataCase{
				name: fmt.Sprintf("cut-%d-times-%d", percent, faults), percent: percent, faults: faults, success: faults == 1,
			})
		}
	}
	return cases
}

func (c nearbyDataCase) size() int64 {
	if c.faults > 0 {
		// Every cut falls inside a chunk after at least one verified chunk.
		return 45_000_000
	}
	return landirect.ChunkSize + 1
}

func (c nearbyDataCase) cut() int64 { return c.size() * c.percent / 100 }

func (c nearbyDataCase) verified() int64 {
	if c.success {
		return c.size()
	}
	return c.cut() / landirect.ChunkSize * landirect.ChunkSize
}

func (c nearbyDataCase) source(step string) io.Reader {
	return io.LimitReader(rand.NewChaCha8(sha256.Sum256([]byte(step))), c.size())
}

func (c nearbyDataCase) send(ctx context.Context, t *testing.T, e *engine.Engine, step, peer string) {
	t.Helper()
	h, err := e.ImportContent(ctx, api.ContentInput{Files: []api.FileInput{{
		Name: step, Size: c.size(), Reader: c.source(step),
	}}})
	if err != nil {
		t.Fatalf("case=%s import failed (%T)", step, err)
	}
	defer func() { _ = e.ReleaseContent(context.Background(), h.LeaseID) }()
	r, err := e.CommitContent(ctx, api.CommitRequest{
		RequestID: api.RequestID(step), LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{api.DeviceID(peer)},
	})
	if err != nil || r.SyncError != nil || r.SyncDisposition != api.SyncQueued || r.OperationID == "" || r.HistoryID == "" {
		t.Fatalf("case=%s expected a queued explicit send", step)
	}
	for {
		op, err := e.GetOperation(ctx, r.OperationID)
		if err != nil || op.HistoryID != r.HistoryID {
			t.Fatalf("case=%s lost original send", step)
		}
		if op.Done() {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("case=%s send timeout", step)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

type nearbyDataState struct {
	ops            map[api.OperationID]engine.Operation
	history, roots int
}

func nearbyDataSnapshot(ctx context.Context, t *testing.T, e *engine.Engine, inbox string) nearbyDataState {
	t.Helper()
	page, err := e.ListHistory(ctx, api.ListHistoryRequest{Limit: 100})
	if err != nil || page.NextCursor != "" {
		t.Fatal("read complete data transfer history")
	}
	ops, err := e.ListOperations(ctx)
	if err != nil {
		t.Fatal("read data transfer operations")
	}
	s := nearbyDataState{ops: make(map[api.OperationID]engine.Operation), history: len(page.Items)}
	for _, op := range ops {
		if op.Kind != api.OperationPairing {
			s.ops[op.ID] = op
		}
	}
	entries, err := os.ReadDir(inbox)
	if err != nil {
		t.Fatal("read data transfer inbox")
	}
	for _, entry := range entries {
		// A failed pull may retain a private resume directory.
		if nearbyOwnedStage(inbox, entry) {
			continue
		}
		s.roots++
	}
	return s
}

func (c nearbyDataCase) checkSide(t *testing.T, step, peer, inbox string, outgoing bool, before, after nearbyDataState, evidence *strings.Builder) {
	t.Helper()
	for id := range before.ops {
		delete(after.ops, id)
	}
	history, roots := after.history-before.history, after.roots-before.roots
	wantHistory, wantRoots := 0, 0
	if outgoing || c.success {
		wantHistory = 1
	}
	if !outgoing && c.success {
		wantRoots = 1
	}
	fmt.Fprintf(evidence, "operations=%d history=%d roots=%d ", len(after.ops), history, roots)
	if len(after.ops) != 1 || history != wantHistory || roots != wantRoots {
		t.Errorf("case=%s outgoing=%t operations=%d history=%d roots=%d", step, outgoing, len(after.ops), history, roots)
	}
	failure := api.CodeLANUnreachable
	if c.name == "disk-write" {
		failure = api.CodeResourceExhausted
	}
	for _, op := range after.ops {
		if outgoing {
			if !op.Done() || op.Kind != api.OperationSend || len(op.Targets) != 1 || op.RequestID != api.RequestID(step) {
				t.Errorf("case=%s expected one terminal send and one target", step)
				continue
			}
			dst := op.Targets[0]
			var code api.Code
			if dst.Error != nil {
				code = dst.Error.Code
			}
			fmt.Fprintf(evidence, "send=%s receipt=%s code=%s ", op.Outcome, dst.ReceiptStage, code)
			ok := op.Outcome == api.OutcomeSuccess && dst.State == api.TargetSent && dst.Error == nil && dst.ReceiptStage == api.ReceiptStageRemoteReceived
			if !c.success {
				ok = op.Outcome == api.OutcomeFailed && dst.State == api.TargetFailed && dst.Error != nil && dst.Error.Code == failure && dst.ReceiptStage == ""
			}
			if !ok || dst.TargetID != peer || dst.TargetKind != api.TargetDevice || dst.BackendID != api.LANInstance || dst.TransportRoute != api.RouteLANDirect {
				t.Errorf("case=%s unexpected target outcome=%s state=%s receipt=%s code=%s", step, op.Outcome, dst.State, dst.ReceiptStage, code)
			}
			continue
		}
		r := op.Receive
		if !op.Done() || op.Kind != api.OperationReceive || r == nil {
			t.Errorf("case=%s expected one terminal receive", step)
			continue
		}
		var code api.Code
		if op.Error != nil {
			code = op.Error.Code
		}
		fmt.Fprintf(evidence, "receive=%s received=%d code=%s ", r.State, r.Progress.BytesReceived, code)
		ok := r.State == api.ReceiveCommitted && op.Error == nil
		if !c.success {
			ok = r.State == api.ReceiveFailed && op.Error != nil && op.Error.Code == failure
		}
		if !ok || string(r.PeerID) != peer || r.BackendID != api.LANInstance || r.TransportRoute != api.RouteLANDirect || r.FileCount != 1 ||
			r.Progress.TotalBytes != c.size() || r.Progress.BytesReceived != c.verified() {
			t.Errorf("case=%s unexpected receive state=%s bytes=%d code=%s", step, r.State, r.Progress.BytesReceived, code)
		}
	}
	if wantRoots == 1 {
		got, want := sha256.New(), sha256.New()
		f, err := os.Open(filepath.Join(inbox, step))
		if err != nil {
			t.Fatalf("case=%s missing published file", step)
		}
		n, err := io.Copy(got, f)
		closeErr := f.Close()
		size, sourceErr := io.Copy(want, c.source(step))
		match := err == nil && sourceErr == nil && closeErr == nil && n == c.size() && size == n && bytes.Equal(got.Sum(nil), want.Sum(nil))
		fmt.Fprintf(evidence, "sha256_match=%t", match)
		if !match {
			t.Errorf("case=%s content or size mismatch", step)
		}
	}
	fmt.Fprintln(evidence)
}

// The overlay reports both sides of one transfer. Never export credentials,
// addresses or transfer IDs. Count payload bytes at the receiver, excluding
// HTTP/2 framing and bytes buffered by TCP after the connection is closed.
type nearbyDataProbe struct {
	fault         nearbyDataCase
	mu            sync.Mutex
	counts        map[string]int64
	ranges        map[int64]int64
	id            string
	ready, closed chan struct{}
}

func (p *nearbyDataProbe) Transfer(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.id == "" {
		p.id = id
	}
	if id == "" || id != p.id {
		p.counts["identity_changes"]++
	}
}

func (p *nearbyDataProbe) Count(key string, n int64) int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.counts[key] += n
	total := p.counts[key]
	if key == "verified" && p.counts["pulls"] == 1 {
		p.counts["first_verified"] += n
	}
	if key == "pulls" {
		p.ready, p.closed = nil, nil
		if total <= p.fault.faults {
			p.ready, p.closed = make(chan struct{}), make(chan struct{})
		}
	}
	if p.ready != nil && (key == "verified" || key == "reused") && total == p.fault.cut()/landirect.ChunkSize*landirect.ChunkSize {
		close(p.ready)
		p.ready = nil
	}
	return total
}

// Only order the interrupted wave. Earlier chunks finish their real BLAKE3
// checks. Later requests have to use the broken connection set.
func (p *nearbyDataProbe) BeforeChunk(ctx context.Context, index int64) {
	p.mu.Lock()
	var wait chan struct{}
	cut := p.fault.cut() / landirect.ChunkSize
	switch {
	case index == cut:
		wait = p.ready
	case index > cut:
		wait = p.closed
	}
	p.mu.Unlock()
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			p.Count("gate_timeouts", 1)
		}
	}
}

func (p *nearbyDataProbe) Body(index int64, body io.ReadCloser, client io.Closer) io.Reader {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed == nil || index != p.fault.cut()/landirect.ChunkSize {
		return body
	}
	return &nearbyCutReader{body, client, p.fault.cut() % landirect.ChunkSize, p.closed, p}
}

type nearbyCutReader struct {
	body   io.ReadCloser
	client io.Closer
	left   int64
	closed chan struct{}
	probe  *nearbyDataProbe
}

func (r *nearbyCutReader) Read(buf []byte) (int, error) {
	if r.left == 0 {
		return r.body.Read(buf)
	}
	n, err := r.body.Read(buf[:min(int64(len(buf)), r.left)])
	r.left -= int64(n)
	if r.left == 0 {
		_ = r.client.Close()
		_ = r.body.Close()
		r.probe.Count("outages", 1)
		close(r.closed)
	}
	return n, err
}

func (p *nearbyDataProbe) ReadBytes(index, n int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// A GET always starts at the chunk boundary. Overlap with a previous
	// prefix is the actual retransmission, including an unverified tail.
	p.counts["read"] += n
	if p.counts["pulls"] == 1 {
		p.counts["first_read"] += n
	}
	p.counts["retransmitted"] += min(n, p.ranges[index])
	p.ranges[index] = max(n, p.ranges[index])
}

func (p *nearbyDataProbe) check(t *testing.T, step string, evidence *strings.Builder) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	c, got := p.fault, p.counts
	// Each offer creates one handler and two fresh endpoints. A new control
	// offer cannot reset the two-attempt data budget, even with the same ID.
	want := map[string]int64{
		"handlers": 1, "endpoints": 2, "identity_changes": 0, "gate_timeouts": 0,
		"forward_dials": 1, "reverse_dials": 0, "listeners_closed": 0,
		"pulls": 0, "outages": c.faults, "published": 0, "verified": c.verified(),
		"read": c.verified(), "reused": 0, "retransmitted": 0,
	}
	if c.success {
		want["published"], want["pulls"] = 1, 1
	}
	switch c.name {
	case "forward":
	case "reverse", "unreachable", "reverse-id", "reverse-token":
		want["reverse_dials"], want["listeners_closed"] = 1, 1
		if c.name == "unreachable" {
			want["listeners_closed"] = 2
		} else if !c.success && got["binding_rejected"] == 0 {
			t.Errorf("case=%s missing reverse binding refusal", step)
		}
	case "client-pin", "server-pin", "expired":
		want["reverse_dials"] = 1
		if got["tls_rejected"] == 0 {
			t.Errorf("case=%s missing TLS refusal", step)
		}
	case "disk-write":
		want["pulls"], want["partial_writes"], want["read"] = 1, 2, 2
	case "manifest-path", "manifest-parent", "manifest-count", "manifest-total", "manifest-cursor":
		want["pulls"], want["changed_pages"] = 1, 1
	case "token", "transfer-id":
		want["forward_dials"], want["pulls"] = 2, 2
		if c.name == "token" {
			want["http_401"] = 2
		} else {
			want["http_404"] = 2
		}
	default:
		want["forward_dials"], want["pulls"] = 2, 2
		want["reused"] = c.cut() / landirect.ChunkSize * landirect.ChunkSize
		want["first_verified"], want["first_read"] = want["reused"], c.cut()
		want["retransmitted"] = c.cut() % landirect.ChunkSize
		want["read"] += c.faults * want["retransmitted"]
	}
	want["reverse_accepts"] = want["reverse_dials"]
	want["ready_sockets"] = 4 * want["pulls"]
	if c.faults == 0 && !c.success && c.name != "disk-write" {
		want["source_accesses"] = 0
	}
	for key := range want {
		if _, ok := got[key]; !ok {
			got[key] = 0
		}
	}
	t.Logf("case=%s data=%v", step, got)
	fmt.Fprintf(evidence, "data=%v ", got)
	for key, n := range want {
		if got[key] != n {
			t.Errorf("case=%s %s=%d want=%d", step, key, got[key], n)
		}
	}
}
