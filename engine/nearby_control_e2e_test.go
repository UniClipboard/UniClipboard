package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/localcontent"
	"github.com/uniclipboard/unic/internal/wire"
)

// Failure boundaries: proof, pre-offer, partial pull, publication without
// history, committed result without completion, and loss of the lookup.
// Keep the approval, queue, data, history and restart paths intact.
// Build with the test-only nearby-control.py overlay. Use one process.
func TestNearbyControlEndToEnd(t *testing.T) {
	fixture, ok := any(new(lan.Transport)).(interface {
		ControlFaultForTest(func(string, *wire.LANControl) bool)
	})
	if !ok {
		t.Skip("build with nearby-control.py")
	}
	if os.Getenv("UNIC_NEARBY_ROLE") != "" {
		t.Fatal("control faults require a shared test process")
	}
	for _, mode := range []string{
		"frame-limit", "frame-over", "malformed", "wrong-role", "duplicate-offer",
		"receipt", "preoffer", "preoffer-twice", "challenge", "expired", "disk-full",
		"wrong-id", "wrong-resume", "pull", "pull-twice", "history-error", "query-lost",
		"no-lookup", "restart-sender", "restart-receiver", "restart-both", "checkpoint",
	} {
		t.Run(mode, func(t *testing.T) {
			defer fixture.ControlFaultForTest(nil)
			testNearbyPair(t, func(t *testing.T, opts *engine.Options) nearbyExercise {
				dir := configureNearbyInbox(t, opts)
				if mode == "history-error" {
					destination := opts.LANDirectDestination
					opts.LANDirectDestination = func() (api.LANDirectDestination, error) {
						d, err := destination()
						d.Adopt = func(string, bool) (api.PersistentFileSource, error) { return nil, errors.New("adoption refused") }
						return d, err
					}
				}
				return func(ctx context.Context, e *engine.Engine, peer, role, initiator string, exchange func(string, string) string) {
					outgoing := role == initiator
					var history api.HistoryID
					obs := &controlObservation{mode: mode}
					if outgoing {
						fixture.ControlFaultForTest(obs.intercept)
					}
					exchange("armed", "1")
					n := int64(65)
					if mode == "wrong-resume" || mode == "pull" || mode == "pull-twice" || mode == "checkpoint" {
						n = 32<<20 + 1
					}
					if outgoing {
						r := commitControlFixture(ctx, t, e, peer, mode, t.TempDir(), n)
						history = r.HistoryID
						var want api.Code
						switch mode {
						case "challenge":
							want = api.CodePermissionDenied
						case "preoffer-twice":
							want = api.CodeLANUnreachable
						case "disk-full":
							want = api.CodeResourceExhausted
						case "frame-over", "malformed", "wrong-role", "expired", "wrong-resume", "wrong-id", "query-lost", "no-lookup", "restart-sender", "restart-receiver", "restart-both", "checkpoint", "pull-twice", "history-error":
							want = api.CodeTimeout
						}
						checkControlOutcome(ctx, t, e, r.OperationID, peer, want)
					}
					exchange("first-done", "1")
					restart := mode == "restart-sender" || mode == "restart-receiver" || mode == "restart-both" || mode == "checkpoint"
					if restart {
						if !outgoing && mode == "checkpoint" {
							corruptNearbyCheckpoint(t, dir)
						}
						if mode == "restart-both" || mode == "checkpoint" || (outgoing && mode == "restart-sender") || (!outgoing && mode == "restart-receiver") {
							if e.Close(ctx) != nil {
								t.Fatal("shutdown committed profile")
							}
							exchange("down", "1")
							var err error
							e, err = engine.New(ctx, *opts)
							if err != nil || e.Start(ctx) != nil {
								t.Fatal("reopen same profile")
							}
							defer func() {
								if e.Close(context.Background()) != nil {
									t.Error("close reopened profile")
								}
							}()
						} else {
							exchange("down", "1")
						}
						waitControlPeer(ctx, t, e, peer)
						exchange("up", "1")
					}
					if restart || mode == "query-lost" || mode == "history-error" || mode == "no-lookup" {
						select {
						case <-time.After(time.Second):
						case <-ctx.Done():
							t.Fatal("idle observation interrupted")
						}
						if outgoing {
							obs.beforeManualRetry(t)
							r, err := e.SendHistory(ctx, api.SendHistoryRequest{RequestID: "retry", HistoryID: history, DeviceIDs: []api.DeviceID{api.DeviceID(peer)}})
							if err != nil || r.HistoryID != history || r.OperationID == "" {
								t.Fatal("retry from original history")
							}
							var want api.Code
							if mode == "history-error" || mode == "no-lookup" {
								want = api.CodeTimeout
							}
							checkControlOutcome(ctx, t, e, r.OperationID, peer, want)
						}
						exchange("retry-done", "1")
					}
					if outgoing {
						obs.verify(t)
					} else {
						checkControlReceive(ctx, t, e, dir, mode, n)
						if mode == "pull-twice" {
							checkControlSweep(ctx, t, e, *opts, dir)
						}
					}
					if mode == "challenge" || mode == "expired" || mode == "wrong-id" || mode == "wrong-role" || mode == "malformed" || mode == "frame-over" {
						exchange("ordinary-ready", "1")
						if outgoing {
							sendNearbyFixture(ctx, t, e, peer, "after-rejection", "text")
						}
					}
				}
			})
		})
	}
}

func commitControlFixture(ctx context.Context, t *testing.T, e *engine.Engine, peer, mode, dir string, n int64) engine.SubmissionResult {
	t.Helper()
	path := filepath.Join(dir, "source")
	if err := os.WriteFile(path, nearbyPayload(mode, int(n)), 0o600); err != nil {
		t.Fatal("create control fixture")
	}
	handle, err := e.ImportContent(ctx, api.ContentInput{Files: []api.FileInput{{Name: "file", Size: n, Source: localcontent.PathSource{Path: path}}}})
	if err != nil {
		t.Fatal("import control fixture")
	}
	r, err := e.CommitContent(ctx, api.CommitRequest{RequestID: "first", LeaseID: handle.LeaseID, DeviceIDs: []api.DeviceID{api.DeviceID(peer)}})
	_ = e.ReleaseContent(ctx, handle.LeaseID)
	if err != nil || r.OperationID == "" || r.HistoryID == "" {
		t.Fatal("submit control fixture")
	}
	return r
}

type controlObservation struct {
	original                                              wire.LANControl
	padded                                                bool
	mu                                                    sync.Mutex
	mode                                                  string
	transfer                                              string
	fingerprint, token                                    [32]byte
	opened, offers, accepted, queries, completions, pulls int
	heads, gets, batches, firstChunk, resumes             int
	manual, changed, reused                               bool
}

func (o *controlObservation) intercept(phase string, f *wire.LANControl) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if f != nil {
		if o.transfer == "" {
			o.transfer = f.TransferID
		}
		if f.TransferID != o.transfer {
			o.changed = true
		}
	}
	switch phase {
	case "frame-limit":
		o.padded = o.mode == "frame-limit" || o.mode == "frame-over"
		return o.padded
	case "frame-over":
		return o.mode == "frame-over"
	case "resume":
		o.resumes++
		return o.mode == "wrong-resume"
	case "batch":
		o.batches++
	case "GET":
		if o.offers > 1 {
			o.gets++
		}
	case "HEAD":
		if o.offers > 1 {
			o.heads++
		}
	case "first-chunk":
		if o.offers > 1 {
			o.firstChunk++
		}
	case "opened":
		o.opened++
		return o.mode == "preoffer-twice" || o.mode == "preoffer" && o.opened == 1
	case "challenge":
		return o.mode == "challenge"
	case wire.LANOffer:
		o.offers++
		fp, token := sha256.Sum256([]byte(f.SenderCertFP)), sha256.Sum256([]byte(f.SessionToken))
		if o.offers > 1 && (fp == o.fingerprint || token == o.token) {
			o.reused = true
		}
		o.fingerprint, o.token = fp, token
		switch o.mode {
		case "duplicate-offer":
			o.original = *f
		case "malformed":
			f.EntryCount = 0
		case "wrong-role":
			*f = wire.LANControl{T: wire.LANComplete, V: wire.Version, TransferID: f.TransferID, Status: "received"}
		}
		if o.mode == "expired" {
			f.ExpiresAtMS = time.Now().Add(-time.Minute).UnixMilli()
		}
		if o.mode == "disk-full" {
			// Exercise the real free-space check without filling the host disk.
			f.TotalBytes = 1 << 60
		}
	case wire.LANAccept:
		if f.Accept {
			o.accepted++
		}
		if o.mode == "wrong-id" && f.Accept {
			f.TransferID = wire.NewID()
		}
	case "pull":
		if o.pulls < o.offers {
			o.pulls++
			return o.mode == "pull-twice" || (o.mode == "pull" || o.mode == "wrong-resume" || o.mode == "checkpoint") && o.pulls == 1
		}
	case wire.LANComplete:
		o.completions++
		switch o.mode {
		case "receipt", "duplicate-offer":
			return o.completions == 1
		case "query-lost", "no-lookup", "restart-sender", "restart-receiver", "restart-both":
			return !o.manual
		}
	case wire.LANResultQuery:
		if o.mode == "duplicate-offer" {
			// Replay the exact committed offer on the freshly authenticated stream.
			*f = o.original
			o.offers++
			return false
		}
		o.queries++
		if o.mode == "checkpoint" && !o.manual {
			return true
		}
	case "lookup":
		return o.mode == "no-lookup"
	}
	return false
}

func (o *controlObservation) beforeManualRetry(t *testing.T) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.offers != 1 || o.queries != 1 || o.mode != "checkpoint" && o.batches != 1 {
		t.Errorf("before retry offers=%d queries=%d", o.offers, o.queries)
	}
	o.manual = true
}

func (o *controlObservation) verify(t *testing.T) {
	o.mu.Lock()
	defer o.mu.Unlock()
	wantOffers, wantQueries := 1, 0
	switch o.mode {
	case "preoffer":
		if o.opened != 2 {
			t.Error("missing second authentication")
		}
	case "preoffer-twice":
		wantOffers = 0
		if o.opened != 2 {
			t.Error("preoffer retry bound")
		}
	case "challenge":
		wantOffers = 0
	case "frame-limit":
		if !o.padded || o.accepted != 1 || o.completions != 1 || o.batches != 1 {
			t.Error("maximum legal offer did not deliver exactly once")
		}
	case "duplicate-offer":
		wantOffers = 2
		if o.accepted != 1 || o.completions != 2 || o.batches != 1 {
			t.Error("committed replay did not return only the retained result")
		}
	case "frame-over", "wrong-role", "malformed":
		wantQueries = 1
		if o.accepted != 0 || o.batches != 0 || o.pulls != 0 || o.completions != 0 || o.resumes != 0 || o.mode == "frame-over" && !o.padded {
			t.Error("invalid first frame admitted a transfer")
		}
	case "disk-full":
		if o.accepted != 0 || o.batches != 0 || o.pulls != 0 {
			t.Error("disk refusal admitted a body")
		}
	case "pull":
		wantOffers, wantQueries = 2, 1
	case "pull-twice", "checkpoint":
		wantOffers, wantQueries = 2, 2
	case "query-lost", "no-lookup", "restart-sender", "restart-receiver", "restart-both", "history-error":
		wantQueries = 2
	default:
		wantQueries = 1
	}
	t.Logf("resume_replies=%d digest_checks=%d resumed_chunk_gets=%d resumed_first_chunk=%d batches=%d", o.resumes, o.heads, o.gets, o.firstChunk, o.batches)
	switch o.mode {
	case "checkpoint":
		// Four chunks were verified before the restart. The corrupted
		// first chunk must be downloaded along with the five remaining.
		if o.resumes != 1 || o.heads != 3 || o.gets != 6 || o.firstChunk != 1 {
			t.Error("invalid checkpoint reuse")
		}
	case "pull":
		if o.resumes != 1 || o.heads != 4 || o.gets != 5 || o.firstChunk != 0 {
			t.Error("invalid automatic resume")
		}
	case "wrong-resume":
		if o.resumes != 1 || o.gets != 0 {
			t.Error("accepted a mismatched resume reply")
		}
	case "receipt", "query-lost", "no-lookup", "restart-sender", "restart-receiver", "restart-both", "history-error":
		if o.batches != 1 || o.resumes != 0 {
			t.Error("repeated the published body")
		}
	}
	t.Logf("mode=%s opened=%d offers=%d accepts=%d pulls=%d queries=%d completions=%d changed_id=%t reused_credential=%t", o.mode, o.opened, o.offers, o.accepted, o.pulls, o.queries, o.completions, o.changed, o.reused)
	if o.offers != wantOffers || o.queries != wantQueries || o.reused || o.changed {
		t.Error("incorrect control recovery or identity")
	}
}

func waitControlPeer(ctx context.Context, t *testing.T, e *engine.Engine, peer string) {
	t.Helper()
	for {
		d, err := e.GetDevice(ctx, peer)
		if err != nil {
			t.Fatal("read restored device")
		}
		for _, b := range d.Bindings {
			if b.InstanceID == api.LANInstance && b.Connection == api.Connected {
				return
			}
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("wait for original authorization")
		}
	}
}

// Age only a real, stopped profile's checkpoint. Startup must remove its
// staging tree and journal together and preserve unrelated inbox objects.
func checkControlSweep(ctx context.Context, t *testing.T, e *engine.Engine, opts engine.Options, dir string) {
	t.Helper()
	if e.Close(ctx) != nil {
		t.Fatal("close interrupted receiver")
	}
	journals, err := filepath.Glob(filepath.Join(opts.DataDir, "lan-resume", "*.json"))
	stages, stageErr := filepath.Glob(filepath.Join(dir, ".unic-lan-*.unicpart"))
	if err != nil || stageErr != nil || len(journals) != 1 || len(stages) != 1 {
		t.Fatal("expected one retained stage and checkpoint")
	}
	data, err := os.ReadFile(journals[0])
	var state map[string]json.RawMessage
	var expiry time.Time
	if err != nil || json.Unmarshal(data, &state) != nil || json.Unmarshal(state["expires_at"], &expiry) != nil ||
		time.Until(expiry) < 7*24*time.Hour-time.Minute || time.Until(expiry) > 7*24*time.Hour {
		t.Fatal("unexpected checkpoint retention period")
	}
	user := filepath.Join(dir, ".unic-lan-"+wire.NewID()+".unicpart")
	if os.Mkdir(user, 0o700) != nil || os.WriteFile(filepath.Join(user, "keep"), []byte{1}, 0o600) != nil {
		t.Fatal("create unrelated inbox object")
	}
	state["expires_at"] = json.RawMessage(`"2000-01-01T00:00:00Z"`)
	data, err = json.Marshal(state)
	if err != nil || os.WriteFile(journals[0], data, 0o600) != nil {
		t.Fatal("age checkpoint")
	}
	reopened, err := engine.New(ctx, opts)
	if err != nil || reopened.Close(ctx) != nil {
		t.Fatal("run startup sweep")
	}
	for _, name := range []string{stages[0], journals[0]} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Error("expired checkpoint or stage still present")
		}
	}
	if got, err := os.ReadFile(filepath.Join(user, "keep")); err != nil || !bytes.Equal(got, []byte{1}) {
		t.Error("sweep removed unrelated inbox object")
	}
	t.Log("retained_days=7 expired_journals=1 expired_stages=1 unrelated_preserved=1")
}

func corruptNearbyCheckpoint(t *testing.T, dir string) {
	paths, err := filepath.Glob(filepath.Join(dir, ".unic-lan-*.unicpart", "data", "file"))
	if err != nil || len(paths) != 1 {
		t.Fatal("expected one interrupted stage")
	}
	f, err := os.OpenFile(paths[0], os.O_WRONLY, 0)
	if err != nil {
		t.Fatal("open interrupt stage")
	}
	if _, err = f.WriteAt([]byte("bad"), 0); err != nil || f.Close() != nil {
		t.Fatal("corrupt a local checkpoint")
	}
}

func checkControlOutcome(ctx context.Context, t *testing.T, e *engine.Engine, id api.OperationID, peer string, want api.Code) {
	t.Helper()
	for {
		op, err := e.GetOperation(ctx, id)
		if err != nil {
			t.Fatal("read control operation")
		}
		if op.Done() {
			if len(op.Targets) != 1 {
				t.Fatal("control operation must have one target")
			}
			dst := op.Targets[0]
			var code api.Code
			if dst.Error != nil {
				code = dst.Error.Code
			}
			t.Logf("route=%s code=%s remote_receipt=%t", dst.TransportRoute, code, dst.ReceiptStage == api.ReceiptStageRemoteReceived)
			if dst.TargetID != peer || dst.BackendID != api.LANInstance || dst.TransportRoute != api.RouteLANDirect || code != want || (dst.ReceiptStage == api.ReceiptStageRemoteReceived) != (want == "") || (op.Outcome == api.OutcomeSuccess) != (want == "") {
				t.Errorf("unexpected control outcome, expected error code %q", want)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("control outcome timeout")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func checkControlReceive(ctx context.Context, t *testing.T, e *engine.Engine, dir, mode string, n int64) {
	t.Helper()
	page, err := e.ListHistory(ctx, api.ListHistoryRequest{Limit: 10})
	if err != nil {
		t.Fatal("read control history")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal("read control destination")
	}
	roots := 0
	for _, entry := range entries {
		if !nearbyOwnedStage(dir, entry) {
			roots++
		}
	}
	expected, commits := 1, 1
	switch mode {
	case "frame-over", "malformed", "wrong-role", "challenge", "expired", "disk-full", "wrong-resume", "wrong-id", "pull-twice", "preoffer-twice":
		expected, commits = 0, 0
	case "history-error":
		commits = 0
	}
	if roots != expected || len(page.Items) != commits {
		t.Errorf("published=%d committed=%d", roots, len(page.Items))
	}
	if expected == 1 {
		data, err := os.ReadFile(filepath.Join(dir, "file"))
		if err != nil || !bytes.Equal(data, nearbyPayload(mode, int(n))) {
			t.Error("control file content mismatch")
		}
	}
	t.Logf("mode=%s published=%d committed=%d size=%s", mode, roots, len(page.Items), fmt.Sprint(n))
}
