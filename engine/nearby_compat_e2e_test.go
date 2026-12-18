package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localcontent"
)

// Build ./engine twice with go test -c. Overlay only the shared test files
// on phase 5. Run the candidate as mac and phase 5 as ios in separate
// processes with the same fresh UNIC_NEARBY_FIXTURE and UNIC_LAN_E2E=1.
// These are fixture roles. Both pairing initiators use the original socket.
func TestNearbyFileCompatibilityEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_NEARBY_ROLE") == "" {
		t.Skip("requires a separate phase 5 peer")
	}
	t.Setenv("UNIC_NEARBY_STOP_LISTENERS", "1")
	testNearbyPair(t, setupNearbyCompatibility)
}

func setupNearbyCompatibility(t *testing.T, opts *engine.Options) nearbyExercise {
	inbox := configureNearbyInbox(t, opts)
	opts.HostCapabilities.ReadFiles, opts.HostCapabilities.WriteFiles = true, true
	var read, destinations atomic.Int64
	resolve := opts.ResolveFileRef
	opts.ResolveFileRef = func(ref string) api.FileSource {
		src := resolve(ref)
		if file, ok := src.(localcontent.PathSource); ok {
			return nearbyPolicySource{file, &read}
		}
		return src
	}
	destination := opts.LANDirectDestination
	opts.LANDirectDestination = func() (api.LANDirectDestination, error) {
		destinations.Add(1)
		return destination()
	}
	return func(ctx context.Context, e *engine.Engine, peer, role, initiator string, exchange func(string, string) string) {
		if backends, err := e.ListSyncBackends(ctx); err != nil || len(backends) != 0 {
			t.Fatal("expected only the approved independent LAN binding")
		}
		var want nearbyPolicyCounts
		check := func(step string) {
			t.Helper()
			got := nearbyPolicySnapshot(ctx, t, e, inbox, peer)
			if got != want || read.Load() != 0 || destinations.Load() != 0 {
				t.Fatalf("case=%s counts=%+v want=%+v file_source_bytes=%d inbox_requests=%d",
					step, got, want, read.Load(), destinations.Load())
			}
		}
		check("initial")
		ordinary := func(phase string) {
			for _, sender := range []string{"mac", "ios"} {
				for _, kind := range []string{"text", "ordinary"} {
					step := phase + "-" + sender + "-" + kind
					exchange("ready-"+step, "1")
					if role == sender {
						if kind == "ordinary" {
							sendNearbyFixture(ctx, t, e, peer, step, kind)
						} else {
							sendCompatText(ctx, t, e, peer, step)
						}
						want.sends++
					} else {
						want.commits++
						want.receipts++
					}
					want.history++
					exchange("sent-"+step, "1")
					check(step)
					if role != sender {
						checkCompatContent(ctx, t, e, peer, step, kind)
					}
					exchange("checked-"+step, "1")
				}
			}
			t.Logf("initiator=%s role=%s phase=%s ordinary_sends=2 verified_receives=2", initiator, role, phase)
		}
		ordinary("before")
		exchange("probe", "1")
		requireUnsupportedFile(ctx, t, e, peer, &read, role == "mac")
		if role == "mac" {
			want.sends++
		}
		want.history++
		exchange("terminal", "1")
		// Observe both roles through the refusal window and all later sends.
		until := time.Now().Add(time.Second)
		for {
			check("unsupported")
			if !time.Now().Before(until) {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal("interrupted refusal observation")
			case <-time.After(100 * time.Millisecond):
			}
		}
		t.Logf("initiator=%s role=%s window_ms=1000 file_source_bytes=0 inbox_requests=0 new_receives=0", initiator, role)
		exchange("observed", "1")
		ordinary("after")
	}
}

func sendCompatText(ctx context.Context, t *testing.T, e *engine.Engine, peer, step string) {
	t.Helper()
	data := []byte(fmt.Sprintf("%x", sha256.Sum256([]byte(step))))
	h, err := e.ImportContent(ctx, api.ContentInput{Representations: []api.RepresentationInput{{
		MIME: engine.MimeText, Size: int64(len(data)), Reader: bytes.NewReader(data),
	}}})
	if err != nil {
		t.Fatal("import ordinary text")
	}
	defer func() { _ = e.ReleaseContent(context.Background(), h.LeaseID) }()
	result, err := e.CommitContent(ctx, api.CommitRequest{
		RequestID: api.RequestID(step), LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{api.DeviceID(peer)},
	})
	if err != nil || result.SyncError != nil || result.SyncDisposition != api.SyncQueued || result.OperationID == "" {
		t.Fatal("queue ordinary text")
	}
	nearbyPolicyCase{want: "ordinary"}.waitTarget(ctx, t, e, peer, result.HistoryID, result.OperationID)
}

func checkCompatContent(ctx context.Context, t *testing.T, e *engine.Engine, peer, step, kind string) {
	t.Helper()
	c := nearbyPolicyCase{action: "send", want: "ordinary"}
	want := []byte(fmt.Sprintf("%x", sha256.Sum256([]byte(step))))
	if kind == "ordinary" {
		c.size = 64
		want = nearbyPayload(step, 64)
	}
	c.checkReceive(ctx, t, e, "", peer)
	rows, err := e.ListReceived(ctx)
	if err != nil || len(rows) == 0 {
		t.Fatal("read ordinary receipt")
	}
	h, err := e.RetainHistoryContent(ctx, rows[0].HistoryID)
	if err != nil || len(h.Content.Parts) != 1 {
		t.Fatal("retain ordinary content")
	}
	defer func() { _ = e.ReleaseContent(context.Background(), h.LeaseID) }()
	part := h.Content.Parts[0]
	if kind == "text" && part.MIME != engine.MimeText || kind == "ordinary" && part.Kind != api.PartFile {
		t.Fatal("ordinary representation changed")
	}
	r, err := e.ReadContent(ctx, h.LeaseID, part.ID)
	if err != nil {
		t.Fatal("open ordinary content")
	}
	got, err := io.ReadAll(io.LimitReader(r, int64(len(want)+1)))
	if r.Close() != nil || err != nil || !bytes.Equal(got, want) {
		t.Fatal("ordinary content mismatch")
	}
}

func requireUnsupportedFile(ctx context.Context, t *testing.T, e *engine.Engine, peer string, read *atomic.Int64, candidate bool) {
	t.Helper()
	// Both members fit individually. Only the combined 65 bytes exceed 64.
	c := nearbyPolicyCase{name: "compat-over", size: 65}
	h, err := e.ImportContent(ctx, c.input(t, read))
	if err != nil {
		t.Fatal("import persistent batch")
	}
	defer func() { _ = e.ReleaseContent(context.Background(), h.LeaseID) }()
	r, err := e.CommitContent(ctx, api.CommitRequest{
		RequestID: api.RequestID(c.name), LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{api.DeviceID(peer)},
	})
	if err != nil || r.Phase != api.SubmissionCommitted || r.HistoryID == "" {
		t.Fatal("missing local file history")
	}
	if !candidate {
		if r.SyncDisposition != api.SyncFailed || r.SyncError == nil || r.SyncError.Code != api.CodeUnsupported || r.OperationID != "" {
			t.Fatalf("phase 5 expected unsupported before queueing, disposition=%s queued=%t", r.SyncDisposition, r.OperationID != "")
		}
		t.Log("file_target=none code=unsupported receipt=none")
		return
	}
	if r.SyncDisposition != api.SyncQueued || r.SyncError != nil || r.OperationID == "" {
		t.Fatal("expected a queued independent file probe, not a dispatch rejection")
	}
	for {
		op, err := e.GetOperation(ctx, r.OperationID)
		if err != nil || op.Kind != api.OperationSend || op.HistoryID != r.HistoryID {
			t.Fatal("missing original file operation")
		}
		if op.Done() {
			if op.Outcome != api.OutcomeFailed || len(op.Targets) != 1 {
				t.Fatalf("file outcome=%s targets=%d", op.Outcome, len(op.Targets))
			}
			dst := op.Targets[0]
			if dst.TargetKind != api.TargetDevice || dst.TargetID != peer || dst.BackendID != api.LANInstance ||
				dst.TransportRoute != api.RouteLANDirect || dst.State != api.TargetFailed || dst.ReceiptStage != "" ||
				dst.Error == nil || dst.Progress != nil && dst.Progress.BytesSent != 0 {
				t.Fatal("expected a failed independent target without progress or receipt")
			}
			if dst.Error.Code != api.CodeUnsupported {
				t.Fatalf("file rejection code=%s", dst.Error.Code)
			}
			t.Log("file_target=engine:lan route=lan_direct code=unsupported receipt=none")
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("file probe timeout")
		case <-time.After(20 * time.Millisecond):
		}
	}
}
