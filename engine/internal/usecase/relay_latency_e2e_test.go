package usecase

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/relayserver"
)

const (
	phase2LatencyGap         = 4250 * time.Millisecond
	phase2LatencyPace        = 125 * time.Millisecond // per 32 KiB written
	phase2LatencyRelayCreate = 980 * time.Millisecond
	phase2LatencyRelayPut    = 1150 * time.Millisecond
	phase2LatencySlowCommit  = 20538 * time.Millisecond
	phase2LatencySlowDelete  = 1200 * time.Millisecond
)

func phase2LatencyScenario(scenario string) bool {
	return strings.HasPrefix(scenario, "phase2_latency_")
}

func phase2LatencyPNG() []byte {
	const side = 800
	pixels := phase2File(side*side*4, "phase2-latency-source-png")
	img := image.NRGBA{Pix: pixels, Stride: side * 4, Rect: image.Rect(0, 0, side, side)}
	var out bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&out, &img); err != nil {
		panic(err)
	}
	return out.Bytes()
}

type phase2LatencyRead struct {
	At    int64
	Bytes int
}

type phase2ChunkProgress struct {
	At, BytesReceived int64
	Index             int
}

// Record peer socket reads before session framing, including partial chunk bodies.
func (c *labConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	probe := phaseActive.Load()
	if n > 0 && probe != nil && phase2LatencyScenario(probe.scenario) {
		probe.mu.Lock()
		probe.continuation.LatencyRead = append(probe.continuation.LatencyRead, phase2LatencyRead{time.Now().UnixNano(), n})
		probe.mu.Unlock()
	}
	return n, err
}

func latencyWait(done <-chan struct{}, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-done:
		return false
	case <-timer.C:
		return true
	}
}

func phase2LatencyBodyReady(c *labConn, probe *phaseProbe) bool {
	if probe.scenario == "phase2_latency_gap_p2p" {
		return phase2PauseBody(c, probe, phase2LatencyGap)
	}
	if strings.HasPrefix(probe.scenario, "phase2_latency_recover_") || probe.scenario == "phase2_latency_stalled_hybrid" {
		return phase2PauseBody(c, probe, 0)
	}
	return true
}

type routeLatencyHTTP struct {
	Stage        string
	Index        int
	StartedAt    int64
	FinishedAt   int64
	AppliedDelay time.Duration
	Bytes        int64
	Canceled     bool
}

type routeLatencyRelay struct {
	*phase2RelayFixture
	timingMu sync.Mutex
	timing   []routeLatencyHTTP
}

func (f *routeLatencyRelay) timings() []routeLatencyHTTP {
	f.timingMu.Lock()
	defer f.timingMu.Unlock()
	return slices.Clone(f.timing)
}

func (f *routeLatencyRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !f.armed.Load() {
		f.phase2RelayFixture.ServeHTTP(w, r)
		return
	}
	stage, index, delay := f.stage(r.Method, r.URL.Path)
	if stage == "" {
		f.phase2RelayFixture.ServeHTTP(w, r)
		return
	}
	sample := routeLatencyHTTP{Stage: stage, Index: index, StartedAt: time.Now().UnixNano(), AppliedDelay: delay}
	if stage == "put" {
		sample.Bytes = r.ContentLength
	}
	f.timingMu.Lock()
	pos := len(f.timing)
	f.timing = append(f.timing, sample)
	f.timingMu.Unlock()
	if delay == 0 || latencyWait(r.Context().Done(), delay) {
		f.phase2RelayFixture.ServeHTTP(w, r)
	}
	sample.Canceled = r.Context().Err() != nil
	sample.FinishedAt = time.Now().UnixNano()
	f.timingMu.Lock()
	f.timing[pos] = sample
	f.timingMu.Unlock()
}

func (f *routeLatencyRelay) stage(method, path string) (string, int, time.Duration) {
	switch {
	case method == http.MethodPost && strings.HasSuffix(path, "/transfers"):
		if f.scenario == "phase2_latency_recover_timeout" {
			return "create", -1, 0
		}
		return "create", -1, phase2LatencyRelayCreate
	case method == http.MethodPut && strings.HasPrefix(path, "/_s3/"):
		index, _ := strconv.Atoi(filepath.Base(path))
		return "put", index, phase2LatencyRelayPut
	case method == http.MethodPost && strings.HasSuffix(path, "/commit"):
		index, _ := strconv.Atoi(filepath.Base(filepath.Dir(path)))
		if strings.HasPrefix(f.scenario, "phase2_latency_recover_") || f.scenario == "phase2_latency_paced_hybrid_slow" && index == 2 {
			return "commit", index, phase2LatencySlowCommit
		}
		return "commit", index, 0
	case method == http.MethodGet && strings.HasPrefix(path, "/_s3/"):
		index, _ := strconv.Atoi(filepath.Base(path))
		return "get", index, 0
	case method == http.MethodPost && strings.HasSuffix(path, "/ack"):
		return "ack", -1, 0
	case method == http.MethodDelete && strings.Contains(path, "/transfers/"):
		if f.scenario == "phase2_latency_recover_slow_commit" {
			return "delete", -1, phase2LatencySlowDelete
		}
		return "delete", -1, 0
	default:
		return "", -1, 0
	}
}

type routeLatencyCase struct {
	name      string
	relay     bool
	wantRoute delivery.TransportRoute
}

type routeLatencyReceipt struct {
	Scenario                                       string
	RelayEnabled                                   bool
	ExpectedSHA256, ReceiverSHA256                 string
	PayloadBytes, HistoryDelta                     int
	SenderPID, ReceiverPID                         int
	StartAt, CommitObservedAt, SenderDoneAt        int64
	ReceiverMS, SenderMS                           float64
	Route                                          delivery.TransportRoute
	Receipt                                        delivery.ReceiptStage
	Target                                         delivery.TargetState
	TargetError                                    fault.Code
	SenderWire, ReceiverWire                       *phase2Wire
	Relay                                          phase2RelayTrace
	HTTP                                           []routeLatencyHTTP
	SocketBytesBeforeRelay, SocketReadsBeforeRelay int
	LastSocketReadBeforeRelayMS                    float64
	SessionRetained                                bool
	Failure                                        string
}

// TestPhase2RouteLatencyE2E compares delivery of one PNG with and without Relay.
// The reference Relay fixture injects slow HTTP phases for the recovery cases.
func TestPhase2RouteLatencyE2E(t *testing.T) {
	dest := os.Getenv("UNIC_0042_LATENCY_RESULTS")
	if dest == "" {
		t.Skip("set UNIC_0042_LATENCY_RESULTS to a fresh NDJSON path")
	}
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	labMust(t, err)
	defer func() { labMust(t, file.Close()) }()
	payload := phase2LatencyPNG()
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	enc := json.NewEncoder(file)
	cases := []routeLatencyCase{
		{"healthy_p2p", false, delivery.RouteP2P},
		{"healthy_hybrid", true, delivery.RouteP2P},
		{"gap_p2p", false, delivery.RouteP2P},
		{"recover_slow_commit", true, delivery.RouteP2P},
		{"recover_timeout", true, delivery.RouteP2P},
		{"stalled_hybrid", true, delivery.RouteRelay},
		{"paced_p2p", false, delivery.RouteP2P},
		{"paced_hybrid_slow", true, delivery.RouteP2P},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runPhase2LatencyCase(t, enc, tc, digest, len(payload))
		})
	}
}

func runPhase2LatencyCase(t *testing.T, enc *json.Encoder, tc routeLatencyCase, sha string, payloadBytes int) {
	t.Helper()
	scenario := "phase2_latency_" + tc.name
	row := routeLatencyReceipt{Scenario: tc.name, RelayEnabled: tc.relay, ExpectedSHA256: sha, PayloadBytes: payloadBytes}
	t.Cleanup(func() {
		if t.Failed() {
			row.Failure = "see test log"
		}
		labMust(t, enc.Encode(row))
	})
	root, err := filepath.EvalSymlinks(t.TempDir())
	labMust(t, err)
	derp, region := startPhase2DERP(t)
	ref := relayserver.New(relayserver.Config{})
	fixture := &routeLatencyRelay{
		phase2RelayFixture: &phase2RelayFixture{ref: ref, scenario: scenario, startupPoll: make(map[string]int)},
	}
	httpServer := httptest.NewServer(fixture)
	t.Cleanup(httpServer.Close)
	t.Cleanup(ref.Close)
	env := []string{"UNIC_0042_PHASE2_NODE=1"}
	if !tc.relay {
		env = append(env, "UNIC_0042_NO_RELAY=1")
	}
	if tc.name == "recover_timeout" {
		env = append(env, "UNIC_0042_PHASE2_TIMEOUT=1")
	}
	a, aKey := labStart(t, filepath.Join(root, "node-a"), httpServer.URL, region, env...)
	b, bKey := labStart(t, filepath.Join(root, "node-b"), httpServer.URL, region, "UNIC_0042_PHASE2_NODE=1")
	row.SenderPID, row.ReceiverPID = a.pid, b.pid
	defer func() {
		fixture.armed.Store(false)
		row.HTTP, row.Relay = fixture.timings(), fixture.snapshot()
	}()
	pairPhase2Nodes(t, derp, a, b, aKey, bKey)
	var senderConn, receiverConn string
	labUntil(t, 12*time.Second, "authorized session and Relay profiles", func() bool {
		x, y := a.ask(t, labCommand{Action: "ready", Peer: b.ID}), b.ask(t, labCommand{Action: "ready", Peer: a.ID})
		senderConn, receiverConn = x.Connection, y.Connection
		mailboxes := 1
		if tc.relay {
			mailboxes = 2
		}
		return x.Ready && y.Ready && x.RelayReady == tc.relay && y.RelayReady == tc.relay && senderConn != "" && receiverConn != "" && fixture.ready(mailboxes)
	})
	history := b.ask(t, labCommand{Action: "snapshot"}).History
	a.ask(t, labCommand{Action: "arm", Scenario: scenario})
	b.ask(t, labCommand{Action: "arm", Scenario: scenario})
	fixture.armed.Store(true)
	a.ask(t, labCommand{Action: "send", Scenario: scenario})
	if strings.HasPrefix(tc.name, "recover_") {
		// Release the original socket after the slow Relay phase begins, or
		// after the control request really reaches its HTTP timeout.
		labUntil(t, 15*time.Second, "slow or timed-out Relay commit before P2P recovery", func() bool {
			return slices.ContainsFunc(fixture.timings(), func(sample routeLatencyHTTP) bool {
				return sample.Stage == "commit" && (tc.name != "recover_timeout" || sample.Canceled)
			})
		})
		a.ask(t, labCommand{Action: "unblock"})
	}
	var sent labReply
	labUntil(t, 45*time.Second, "verified receipt and receiver history commit", func() bool {
		recv := b.ask(t, labCommand{Action: "snapshot"})
		row.ReceiverWire, row.ReceiverSHA256, row.HistoryDelta = recv.Continuation, recv.Hash, recv.History-history
		if row.HistoryDelta != 0 && row.CommitObservedAt == 0 {
			row.CommitObservedAt = time.Now().UnixNano()
			if tc.name == "stalled_hybrid" {
				// The first body remains blocked until the receiver has committed.
				a.ask(t, labCommand{Action: "unblock"})
			}
		}
		if !sent.Ready {
			sent = a.ask(t, labCommand{Action: "poll_end"})
		}
		return sent.Ready && (row.CommitObservedAt != 0 || sent.Target != delivery.TargetSent)
	})
	row.StartAt, row.SenderDoneAt, row.Route, row.Receipt = sent.Start, sent.End, sent.Route, sent.Receipt
	row.Target, row.TargetError = sent.Target, sent.Code
	row.SenderMS = latencyMilliseconds(sent.End - sent.Start)
	if row.CommitObservedAt != 0 {
		row.ReceiverMS = latencyMilliseconds(row.CommitObservedAt - sent.Start)
	}
	if row.Target != delivery.TargetSent {
		t.Fatalf("send finished with %s, code %s, route %s", row.Target, row.TargetError, row.Route)
	}
	labUntil(t, 4*time.Second, "delivery staging cleanup", func() bool {
		x, y := a.ask(t, labCommand{Action: "snapshot"}), b.ask(t, labCommand{Action: "snapshot"})
		row.SenderWire, row.ReceiverWire = x.Continuation, y.Continuation
		row.HistoryDelta, row.ReceiverSHA256 = y.History-history, y.Hash
		if strings.HasPrefix(tc.name, "recover_") && fixture.snapshot().Deletes != 1 {
			return false
		}
		return x.SendWorkers == 0 && x.Temp == 0 && y.Temp == 0 && y.Assemblies == 0 && ref.ActiveTransferCount() == 0 && ref.StoredObjectCount() == 0 &&
			!slices.ContainsFunc(fixture.timings(), func(sample routeLatencyHTTP) bool { return sample.FinishedAt == 0 })
	})
	x, y := a.ask(t, labCommand{Action: "ready", Peer: b.ID}), b.ask(t, labCommand{Action: "ready", Peer: a.ID})
	row.SessionRetained = x.Ready && y.Ready && x.Connection == senderConn && y.Connection == receiverConn
	row.HTTP, row.Relay = fixture.timings(), fixture.snapshot()
	if row.SenderWire != nil && row.ReceiverWire != nil && len(row.SenderWire.ChunkFrameTimes) > 0 {
		row.countReadsBeforeRelay()
	}
	if err := row.check(tc); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %s: receiver %.1f ms, sender %.1f ms, reads before Relay %d bytes", tc.name, row.Route, row.ReceiverMS, row.SenderMS, row.SocketBytesBeforeRelay)
}

func latencyMilliseconds(ns int64) float64 {
	return float64(ns) / float64(time.Millisecond)
}

func (r *routeLatencyReceipt) countReadsBeforeRelay() {
	var create, lastRead int64
	for _, sample := range r.HTTP {
		if sample.Stage == "create" {
			create = sample.StartedAt
			break
		}
	}
	for _, sample := range r.ReceiverWire.LatencyRead {
		if sample.At >= r.SenderWire.ChunkFrameTimes[0] && sample.At < create {
			r.SocketBytesBeforeRelay += sample.Bytes
			r.SocketReadsBeforeRelay++
			lastRead = max(lastRead, sample.At)
		}
	}
	if lastRead != 0 {
		r.LastSocketReadBeforeRelayMS = latencyMilliseconds(create - lastRead)
	}
}

func (r routeLatencyReceipt) check(tc routeLatencyCase) error {
	if r.Receipt != delivery.ReceiptStageRemoteReceived || r.Route != tc.wantRoute || r.HistoryDelta != 1 || r.ExpectedSHA256 != r.ReceiverSHA256 {
		return fmt.Errorf("one matching receiver commit and %s receipt required, got %s %s history=%d", tc.wantRoute, r.Receipt, r.Route, r.HistoryDelta)
	}
	if r.SenderWire == nil || r.ReceiverWire == nil {
		return fmt.Errorf("missing peer wire evidence")
	}
	if tc.wantRoute == delivery.RouteP2P && !r.SessionRetained {
		return fmt.Errorf("P2P did not deliver over the original authenticated session")
	}
	if tc.relay && (len(r.SenderWire.Offers) != 1 || r.SenderWire.Offers[0].Chunks != 3) {
		return fmt.Errorf("expected a three-chunk handoff offer on Relay-enabled delivery")
	}
	if tc.wantRoute == delivery.RouteRelay {
		return r.checkSustainedStall()
	}
	if tc.relay {
		if !slices.Equal(r.SenderWire.ChunkFrames, []int{0, 1, 2}) || r.SenderWire.ChunkBytes != r.SenderWire.Offers[0].Ciphertext {
			return fmt.Errorf("P2P did not send exactly one copy of the ciphertext in the three-chunk offer")
		}
	} else if r.SenderWire.FileBytes != int64(r.PayloadBytes) {
		return fmt.Errorf("plain P2P did not send exactly one copy of the PNG")
	}
	if strings.HasPrefix(tc.name, "recover_") {
		return r.checkRecovery(tc.name == "recover_timeout")
	}
	if len(r.HTTP) != 0 {
		return fmt.Errorf("P2P delivery made %d Relay transfer requests", len(r.HTTP))
	}
	if strings.HasPrefix(tc.name, "gap_") && r.SenderWire.BodyGapEndedAt-r.SenderWire.BodyGapStartedAt < int64(phase2LatencyGap) {
		return fmt.Errorf("the same temporary body pause did not run to completion")
	}
	if strings.HasPrefix(tc.name, "paced_") {
		return r.checkPacing(tc.relay)
	}
	return nil
}

func (r routeLatencyReceipt) checkPacing(hybrid bool) error {
	if r.SenderMS < 900*float64(r.PayloadBytes)/(256<<10) {
		return fmt.Errorf("P2P finished before the configured body pacer could deliver the PNG")
	}
	if !hybrid {
		return nil
	}
	firstACK := r.ReceiverWire.FirstACKForwardedAt
	if firstACK-r.SenderWire.ChunkFrameTimes[0] <= int64(3*time.Second) {
		return fmt.Errorf("the first complete chunk ACK did not cross the original 3 s stall threshold")
	}
	var offset int64
	var progressFrames int
	for _, progress := range r.ReceiverWire.ChunkProgress {
		if progress.Index != 0 || progress.At >= firstACK {
			continue
		}
		if progress.BytesReceived <= offset || progress.BytesReceived >= int64(r.SenderWire.Offers[0].ChunkSize)+relaycrypto.GCMTagSize {
			return fmt.Errorf("first-chunk progress is not an increasing partial ciphertext offset")
		}
		offset = progress.BytesReceived
		progressFrames++
	}
	if progressFrames < 2 || offset < 512<<10 {
		return fmt.Errorf("expected authenticated partial-body progress before the first complete ACK")
	}
	return nil
}

func (r routeLatencyReceipt) checkRecovery(timeout bool) error {
	// The receiver may also acknowledge its completed assembly for cleanup.
	if len(r.Relay.Creates) != 1 || r.Relay.Deletes != 1 || len(r.Relay.CommitIndices) != 0 || len(r.Relay.GETIndices) != 0 || r.Relay.ACKs > 1 {
		return fmt.Errorf("expected the losing Relay transfer to cancel and delete its staged ciphertext: %+v", r.Relay)
	}
	gapEnd := r.SenderWire.BodyGapEndedAt
	if r.CommitObservedAt-gapEnd > int64(5*time.Second) || r.SenderWire.ChunkFrameTimes[1] < gapEnd {
		return fmt.Errorf("P2P did not schedule the remaining chunks promptly after the original socket recovered")
	}
	var timedPhase bool
	var putIndices []int
	var putBytes int64
	var deleteFinishedAt int64
	for _, sample := range r.HTTP {
		switch sample.Stage {
		case "put":
			if sample.Index < 1 || sample.Index > 2 || sample.Bytes <= 0 || slices.Contains(putIndices, sample.Index) {
				return fmt.Errorf("Relay duplicated a P2P in-flight chunk or retried the same PUT: %+v", sample)
			}
			putIndices = append(putIndices, sample.Index)
			putBytes += sample.Bytes
		case "commit":
			if sample.Canceled && sample.StartedAt < gapEnd && (sample.FinishedAt < gapEnd) == timeout {
				timedPhase = true
			}
		case "delete":
			if !sample.Canceled && sample.FinishedAt-sample.StartedAt >= int64(phase2LatencySlowDelete) {
				deleteFinishedAt = sample.FinishedAt
			}
		}
	}
	env := r.SenderWire.Offers[0]
	if !timedPhase || putBytes <= 0 || putBytes > env.Ciphertext-int64(env.ChunkSize)-relaycrypto.GCMTagSize {
		return fmt.Errorf("expected canceled Relay timing and at most the ciphertext outside the first P2P chunk")
	}
	if !timeout && r.SenderDoneAt >= deleteFinishedAt {
		return fmt.Errorf("the authenticated P2P terminal state waited for delayed Relay cleanup")
	}
	return nil
}

func (r routeLatencyReceipt) checkSustainedStall() error {
	indices := []int{0, 1, 2}
	puts := slices.Sorted(slices.Values(r.Relay.PUTIndices))
	commits := slices.Sorted(slices.Values(r.Relay.CommitIndices))
	gets := slices.Sorted(slices.Values(r.Relay.GETIndices))
	env := r.SenderWire.Offers[0]
	if len(r.Relay.Creates) != 1 || !slices.Equal(puts, indices) || !slices.Equal(commits, indices) || !slices.Equal(gets, indices) || r.Relay.ACKs != 1 ||
		r.Relay.PUTBytes != env.Ciphertext {
		return fmt.Errorf("Relay did not deliver exactly one full copy during the sustained P2P stall: %+v", r.Relay)
	}
	if r.SenderWire.BodyGapStartedAt == 0 || r.SenderWire.ChunkBytes > int64(env.ChunkSize)+relaycrypto.GCMTagSize ||
		r.SenderWire.BodyGapEndedAt > 0 && r.SenderWire.BodyGapEndedAt < r.CommitObservedAt {
		return fmt.Errorf("P2P resumed before the receiver completed the Relay delivery")
	}
	return nil
}
