package engine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
)

// A ticket stays in process. No file marker contains pairing material.
func TestNearbyAlternateEndToEnd(t *testing.T) {
	runNearbyAlternate(t, nil)
}

func runNearbyAlternate(t *testing.T, setup nearbySetup) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires multicast")
	}
	dir := t.TempDir()
	routes := &nearbyRoutes{plugin: engine.NearbyTCPForTest(), ticket: make(chan string, 1)}
	for _, role := range []string{"mac", "ios"} {
		t.Run(role, func(t *testing.T) { t.Parallel(); runNearbySide(t, dir, role, "mac", routes, setup) })
	}
}

// A disconnected alternate would make a negative result meaningless. Bracket
// the failed batch and directory with actual file deliveries on the same TCP peer.
func TestNearbyFilesAlternateEndToEnd(t *testing.T) {
	runNearbyAlternate(t, func(t *testing.T, opts *engine.Options) nearbyExercise {
		healthy := setupNearbyFiles(t, opts)
		opts.HostCapabilities.ReadFiles, opts.HostCapabilities.WriteFiles = true, true
		dest, err := opts.LANDirectDestination()
		if err != nil {
			t.Fatal("inspect isolated inbox")
		}
		trace := filepath.Join(opts.DataDir, "plugin-data", "e2e.tcp", "fixture-trace.json")
		return func(ctx context.Context, e *engine.Engine, peer, role, initiator string, exchange func(string, string) string) {
			healthy(ctx, e, peer, role, initiator, exchange)
			checkNearbyTCP(t, trace, 0)
			if e.StopNearbyListenerForTest(peer) == nil {
				t.Fatal("missing live LAN primary")
			}
			exchange("listeners-off", "1")
			if role == initiator && e.DropNearbyForTest(peer, true) == nil {
				t.Fatal("failed to drop LAN primary")
			}
			exchange("primary-dropped", "1")
			waitForNearbyTCPOnly(ctx, t, e, peer)
			exchange("tcp-only", "1")
			nearbyTCPControl(ctx, t, e, peer, role, "before")
			exchange("calibrated", "1")
			checkNearbyTCP(t, trace, 1)
			before := nearbyDataSnapshot(ctx, t, e, dest.Directory)
			exchange("protected", "1")
			for _, kind := range []string{"batch", "tree"} {
				c := nearbyPolicyCase{name: "offline-" + role + "-" + kind, action: "send", size: 65, tree: kind == "tree", want: "unreachable"}
				c.submit(ctx, t, e, role, peer, 0, new(atomic.Int64))
			}
			exchange("terminal", "1")
			time.Sleep(time.Second)
			checkNearbyTCP(t, trace, 1)
			after := nearbyDataSnapshot(ctx, t, e, dest.Directory)
			if after.history != before.history+2 || after.roots != before.roots || len(after.ops) != len(before.ops)+2 {
				t.Fatal("expected only two local sends and no extra receives")
			}
			t.Log("offline_targets=2 lan_unreachable=2 new_receives=0 new_roots=0 observation_ms=1000")
			exchange("isolated", "1")
			nearbyTCPControl(ctx, t, e, peer, role, "after")
			checkNearbyTCP(t, trace, 2)
			t.Cleanup(func() { checkNearbyTCP(t, trace, 2) })
		}
	})
}

func waitForNearbyTCPOnly(ctx context.Context, t *testing.T, e *engine.Engine, peer string) {
	t.Helper()
	for {
		device, err := e.GetDevice(ctx, peer)
		if err != nil || len(device.Bindings) != 2 {
			t.Fatal("lost paired routes")
		}
		var offline, connected bool
		for _, b := range device.Bindings {
			if b.State != api.BindingAuthorized || !b.SyncEnabled {
				t.Fatal("lost authorized binding")
			}
			offline = offline || b.InstanceID == api.LANInstance && b.Connection == api.Disconnected
			connected = connected || b.InstanceID == "e2e.tcp" && b.Connection == api.Connected
		}
		if offline && connected {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("expected only TCP to stay connected")
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// Each side sends a different file. Local completion alone cannot establish delivery.
func nearbyTCPControl(ctx context.Context, t *testing.T, e *engine.Engine, peer, role, phase string) {
	t.Helper()
	h, err := e.ImportContent(ctx, api.ContentInput{Files: []api.FileInput{{
		Name: phase, Size: 64, Reader: bytes.NewReader(nearbyPayload(phase+role, 64)),
	}}})
	if err != nil {
		t.Fatal("import TCP control")
	}
	defer func() { _ = e.ReleaseContent(context.Background(), h.LeaseID) }()
	r, err := e.CommitContent(ctx, api.CommitRequest{
		RequestID: api.RequestID(phase), LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{api.DeviceID(peer)},
	})
	if err != nil || r.SyncDisposition != api.SyncQueued || r.OperationID == "" {
		t.Fatal("queue TCP control")
	}
	for {
		op, err := e.GetOperation(ctx, r.OperationID)
		if err != nil || op.HistoryID != r.HistoryID {
			t.Fatal("missing TCP control operation")
		}
		if op.Done() {
			if op.Outcome != api.OutcomeSuccess || len(op.Targets) != 1 || op.Targets[0].TargetID != peer ||
				op.Targets[0].State != api.TargetSent || op.Targets[0].TransportRoute != api.RouteP2P {
				t.Fatal("expected one TCP control target")
			}
			rows, err := e.ListReceived(ctx)
			if err != nil {
				t.Fatal("read TCP control receipt")
			}
			for _, row := range rows {
				parts := row.Content.Parts
				if string(row.PeerID) == peer && row.HistoryID != "" && row.HistoryID != r.HistoryID &&
					len(parts) == 1 && parts[0].Kind == api.PartFile && parts[0].Name == phase && parts[0].Size == 64 {
					return
				}
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("missing peer file on TCP")
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// The loopback process records authorization before writing any clip header.
// Count attempts and receipts separately from unrelated peer events.
func checkNearbyTCP(t *testing.T, path string, want int) {
	t.Helper()
	// Receive completion is logged just after the Engine exposes the receipt.
	// The plugin rewrites the bounded trace in place.
	deadline := time.Now().Add(time.Second)
	for {
		raw, err := os.ReadFile(path)
		var events []struct{ Stage, Error string }
		valid := err == nil && json.Unmarshal(raw, &events) == nil && len(events) > 0
		if len(events) >= 64 {
			t.Fatal("saturated TCP fixture trace")
		}
		counts := map[string]int{"authorize-send": 0, "receive-open": 0, "receive-complete": 0}
		for _, event := range events {
			if _, ok := counts[event.Stage]; ok {
				counts[event.Stage]++
				if event.Error != "" || counts[event.Stage] > want {
					t.Fatalf("unexpected TCP activity at %s expected_each=%d", event.Stage, want)
				}
			}
		}
		if valid && counts["authorize-send"] == want && counts["receive-open"] == want && counts["receive-complete"] == want {
			t.Logf("tcp=%v expected_each=%d", counts, want)
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("incomplete TCP trace counts=%v expected_each=%d", counts, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
