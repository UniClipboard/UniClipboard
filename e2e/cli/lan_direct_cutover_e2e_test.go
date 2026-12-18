package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// TestLANDirectCutover starts new file transfers after both Tailcat sessions
// are gone. It then restarts the sender with Tailcat still blocked.
func TestLANDirectCutover(t *testing.T) {
	requireLANProcessFixture(t)
	a, b := newObservabilityRun(t), newObservabilityRun(t)
	a.artifactName, b.artifactName = "lan-cutover-sender", "lan-cutover-receiver"
	inbox := filepath.Join(b.dir, "inbox")
	source := filepath.Join(a.dir, "project")
	for _, dir := range []string{inbox, filepath.Join(source, "empty")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal("create isolated fixture directory")
		}
	}
	chunked := bytes.Repeat([]byte{0x5a}, 5*1024*1024+3)
	small := []byte("LAN Direct cutover fixture\n")
	for name, content := range map[string][]byte{"chunked.bin": chunked, "small.txt": small} {
		if err := os.WriteFile(filepath.Join(source, name), content, 0o600); err != nil {
			t.Fatal("write isolated fixture file")
		}
	}
	standalone := filepath.Join(a.dir, "standalone.bin")
	if err := os.WriteFile(standalone, chunked, 0o600); err != nil {
		t.Fatal("write standalone fixture file")
	}
	senderConfig := "[audit]\nenabled=true\n[telemetry]\nenabled=false\n[sync]\ncross_network_file_max_bytes=64\n"
	a.startConfig(t, senderConfig)
	b.startConfig(t, fmt.Sprintf("[audit]\nenabled=true\n[telemetry]\nenabled=false\n[storage]\ninbox=%q\n", inbox))
	t.Cleanup(func() { a.stop(t); b.stop(t) })
	pairSyncServices(t, a, b)
	target := lanFixturePeer(t, a).ID
	cutTailcat(t, a, b)
	pairLANServices(t, a.sock, b.sock)

	assertPublished := func(t *testing.T) {
		t.Helper()
		entries, err := os.ReadDir(inbox)
		if err != nil || len(entries) != 2 {
			t.Fatal("unexpected publication count")
		}
		gotEntries, err := os.ReadDir(filepath.Join(inbox, "project"))
		if err != nil || len(gotEntries) != 3 || gotEntries[0].Name() != "chunked.bin" || gotEntries[1].Name() != "empty" || !gotEntries[1].IsDir() || gotEntries[2].Name() != "small.txt" {
			t.Fatal("received directory tree differs")
		}
		empty, err := os.ReadDir(filepath.Join(inbox, "project", "empty"))
		if err != nil || len(empty) != 0 {
			t.Fatal("received empty directory differs")
		}
		for path, want := range map[string][]byte{
			"project/chunked.bin": chunked,
			"project/small.txt":   small,
			"standalone.bin":      chunked,
		} {
			got, err := os.ReadFile(filepath.Join(inbox, path))
			if err != nil || sha256.Sum256(got) != sha256.Sum256(want) {
				t.Fatal("received file hash differs")
			}
		}
	}
	a.run(t, "new-file-and-directory-send-after-cutover", func(t *testing.T) {
		for i, path := range []string{source, standalone} {
			started := time.Now()
			status, exit := lanFixtureSend(t, a, target, "-f", path)
			if exit != 0 || status.State != engineapi.TargetSent || status.TransportRoute != engineapi.RouteLANDirect || status.ReceiptStage != engineapi.ReceiptStageRemoteReceived {
				t.Fatalf("send exit=%d state=%s route=%s receipt=%s", exit, status.State, status.TransportRoute, status.ReceiptStage)
			}
			t.Logf("independent_index=%d receipt_us=%d", i, time.Since(started).Microseconds())
			assertTailcatDisconnected(t, a, b)
		}
		assertPublished(t)
		assertLANFileCommitCount(t, b, 2)
		t.Logf("fixture SHA-256: chunked.bin=%x small.txt=%x standalone.bin=%x", sha256.Sum256(chunked), sha256.Sum256(small), sha256.Sum256(chunked))
		t.Log("two remote_received receipts on lan_direct, two receiver commits, matching directory tree and file hashes")
	})
	a.run(t, "receiver-rejects-file-sync-disabled", func(t *testing.T) {
		b.cli(t, "config", "set", "sync.files", "false")
		status, exit := lanFixtureSend(t, a, target, "-f", standalone)
		if exit != 4 || status.State != engineapi.TargetFailed || status.Error == nil || status.Error.Code != engineapi.CodeSyncDisabled || status.ReceiptStage != "" {
			t.Fatal("expected sync_disabled without a receipt when the receiver disables files")
		}
		assertLANFileCommitCount(t, b, 2)
		requireLANFixtureAuditStep(t, b, "origin=remote&impact=blocked", func(s engineapi.AuditStep) bool {
			return s.Type == "receive.rejected" && s.ReasonCode == "file_policy" &&
				s.Meta != nil && s.Meta.Route == string(engineapi.RouteLANDirect)
		})
		b.cli(t, "config", "set", "sync.files", "true")
		assertTailcatDisconnected(t, a, b)
	})
	a.run(t, "restart-and-disable-receiver", func(t *testing.T) {
		t.Setenv("UNIC_E2E_SYNC_DIAL_TIMEOUT", "1")
		a.stop(t)
		a.startConfig(t, senderConfig)
		a.eventually(t, func() bool { return bindingConnection(t, a, engineapi.Disconnected) })
		a.eventually(t, func() bool { return lanConnected(t, a, target) })
		b.cli(t, "config", "set", "sync.lan_direct.enabled", "false")
		a.eventually(t, func() bool { return !lanConnected(t, a, target) })
		before, err := os.ReadDir(inbox)
		if err != nil {
			t.Fatal("read isolated receiver inbox")
		}
		status, exit := lanFixtureSend(t, a, target, "-f", source)
		if exit != 4 || status.State != engineapi.TargetFailed || status.Error == nil || status.Error.Code != engineapi.CodeLANUnreachable || status.ReceiptStage != "" {
			t.Fatal("expected lan_unreachable without a receipt after receiver disable")
		}
		after, err := os.ReadDir(inbox)
		if err != nil || len(before) != len(after) {
			t.Fatal("post-restart send changed the receiver inbox")
		}
		assertLANFileCommitCount(t, b, 2)
		assertTailcatDisconnected(t, a, b)
		t.Log("restarted sender recognized the approved peer, reported lan_unreachable on receiver shutdown and made no additional commit")
	})
	if prior := os.Getenv("UNIC_LAN_ROLLBACK_UNICD"); prior != "" {
		b.run(t, "same-profile-rollback", func(t *testing.T) {
			before := lanFixturePeer(t, b)
			original := lanClipboardHistory(t, b)
			if len(before.Bindings) != 2 {
				t.Fatal("expected independent LAN and cross-network grants")
			}
			b.stop(t)
			b.startWithExistingConfig(t, exec.Command(prior))
			after := lanFixturePeer(t, b)
			if before.ID != after.ID || len(after.Bindings) != 2 {
				t.Fatal("rollback changed trusted devices or binding count")
			}
			for _, grant := range before.Bindings {
				if !slices.ContainsFunc(after.Bindings, func(g engineapi.DeviceBinding) bool {
					return grant.ID == g.ID && grant.InstanceID == g.InstanceID && grant.State == g.State && grant.SyncEnabled == g.SyncEnabled && grant.Revision == g.Revision
				}) {
					t.Fatal("rollback changed an existing binding")
				}
			}
			if lanConnected(t, b, before.ID) {
				t.Fatal("rollback reopened a disabled path")
			}
			assertPublished(t)
			// Operations are process-local. The same history IDs must survive a restart.
			restored := lanClipboardHistory(t, b)
			if len(restored) != 2 || !slices.EqualFunc(original, restored, func(x, y api.HistoryItem) bool { return x.ID == y.ID && y.Origin == "remote_device" }) {
				t.Fatal("rollback replaced a history row")
			}
			assertLANReceiveOperations(t, b, 0)
			t.Log("same profile, unchanged grants, disabled LAN, two original commits and matching file hashes")
		})
	}

}

func requireLANFixtureAuditStep(t *testing.T, h *observabilityRun, query string, match func(engineapi.AuditStep) bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var traces engineapi.AuditListResult
		if json.Unmarshal(h.get(t, "/v1/audit/traces?"+query), &traces) != nil {
			t.Fatal("read LAN audit summaries")
		}
		for _, trace := range traces.Traces {
			var detail engineapi.AuditTraceDetail
			if json.Unmarshal(h.get(t, "/v1/audit/traces/"+trace.TraceID), &detail) != nil {
				t.Fatal("read LAN audit steps")
			}
			if slices.ContainsFunc(detail.Steps, match) {
				return
			}
		}
		if !time.Now().Before(deadline) {
			t.Fatal("expected LAN audit evidence was not recorded")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestLANDirectLegacyPeer uses a released unic_e2e daemon. Neither version
// of the retired bridge can authorize a new LAN transfer.
func TestLANDirectLegacyPeer(t *testing.T) {
	testLANDirectLegacy(t, false)
}

// TestLANDirectLegacySender reverses both the content sender and ticket issuer.
func TestLANDirectLegacySender(t *testing.T) {
	testLANDirectLegacy(t, true)
}

func testLANDirectLegacy(t *testing.T, legacySends bool) {
	t.Helper()
	requireLANProcessFixture(t)
	legacy := os.Getenv("UNIC_LAN_LEGACY_UNICD")
	if legacy == "" {
		t.Skip("set UNIC_LAN_LEGACY_UNICD to a pre-introduction unic_e2e daemon")
	}
	sender, receiver := newObservabilityRun(t), newObservabilityRun(t)
	current, old := sender, receiver
	sender.artifactName, receiver.artifactName = "lan-legacy-sender", "lan-legacy-receiver"
	if legacySends {
		current, old = receiver, sender
		sender.artifactName, receiver.artifactName = "lan-reverse-sender", "lan-reverse-receiver"
	}
	old.executable = legacy
	// Keep the CLI's no-source receipt, but let the legacy daemon create its
	// own database. The current initializer creates a newer schema.
	legacyHome, err := os.MkdirTemp(old.dir, "legacy-home-")
	if err != nil {
		t.Fatal("create isolated legacy home")
	}
	const receipt = "cli-migration.json"
	if err := os.Rename(filepath.Join(old.home, receipt), filepath.Join(legacyHome, receipt)); err != nil {
		t.Fatal("move the isolated CLI initialization receipt")
	}
	old.home = legacyHome
	inbox := filepath.Join(receiver.dir, "inbox")
	if err := os.Mkdir(inbox, 0o700); err != nil {
		t.Fatal("create isolated legacy receiver inbox")
	}
	content := bytes.Repeat([]byte{0x52}, 1024)
	source := filepath.Join(sender.dir, "legacy.bin")
	if err := os.WriteFile(source, content, 0o600); err != nil {
		t.Fatal("write isolated legacy fixture")
	}
	// Only the current daemon understands the audit opt-in setting.
	start := func(h *observabilityRun, config string) {
		t.Helper()
		if h == current {
			config = "[audit]\nenabled=true\n" + config
		}
		h.startConfig(t, "[telemetry]\nenabled=false\n"+config)
	}
	start(sender, "[sync]\ncross_network_file_max_bytes=64\n")
	start(receiver, fmt.Sprintf("[storage]\ninbox=%q\n", inbox))
	t.Cleanup(func() { sender.stop(t); receiver.stop(t) })
	pairSyncServices(t, sender, receiver)
	id := lanFixturePeer(t, sender).ID
	if !bindingConnection(t, current, engineapi.Connected) || !bindingConnection(t, old, engineapi.Connected) {
		t.Fatal("missing compatibility session")
	}
	status, exit := lanFixtureSend(t, sender, id, "-f", source)
	code := engineapi.CodePermissionDenied
	if legacySends {
		code = engineapi.CodeUnsupported
	}
	if exit != 4 {
		t.Fatalf("expected over-limit refusal, exit=%d", exit)
	}
	assertLANFailedFileTarget(t, status, code)
	assertLANFileUnpublished(t, inbox, "legacy.bin")
	assertLANFileCommitCount(t, receiver, 0)
	status, exit = lanFixtureSend(t, sender, id, "ordinary compatibility message")
	if exit != 0 || status.State != engineapi.TargetSent || status.TransportRoute != engineapi.RouteP2P || status.ReceiptStage != engineapi.ReceiptStageRemoteReceived {
		t.Fatal("ordinary delivery failed after refusing the oversized transfer")
	}
	t.Logf("legacy_sender=%t over_limit=%s published=0 ordinary=remote_received", legacySends, code)
}

func requireLANProcessFixture(t *testing.T) {
	t.Helper()
	if os.Getenv("UNIC_E2E") == "" || os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("set UNIC_E2E=1 and UNIC_LAN_E2E=1 on a host with a private LAN interface")
	}
}

func lanFixturePeer(t *testing.T, h *observabilityRun) api.PeerStatus {
	t.Helper()
	var status api.Status
	if json.Unmarshal(h.get(t, "/v1/status"), &status) != nil || len(status.Peers) != 1 || len(status.Peers[0].Bindings) == 0 {
		t.Fatal("expected one trusted peer with bindings")
	}
	return status.Peers[0]
}

func bindingConnection(t *testing.T, h *observabilityRun, want engineapi.Connection) bool {
	t.Helper()
	peer := lanFixturePeer(t, h)
	return slices.ContainsFunc(peer.Bindings, func(b engineapi.DeviceBinding) bool {
		return b.InstanceID == string(engineapi.BackendTailcat) && b.Connection == want
	})
}

func lanConnected(t *testing.T, h *observabilityRun, id string) bool {
	t.Helper()
	var status api.Status
	if json.Unmarshal(h.get(t, "/v1/status"), &status) != nil {
		t.Fatal("read LAN binding")
	}
	for _, p := range status.Peers {
		if p.ID == id {
			return slices.ContainsFunc(p.Bindings, func(b engineapi.DeviceBinding) bool {
				return b.InstanceID == engineapi.LANInstance && b.Connection == engineapi.Connected
			})
		}
	}
	return false
}

// Pair through the two local services. Never select a stranger on the link,
// log discovery data, or grant a pending cross-network path.
func pairLANServices(t interface{ Fatalf(string, ...any) }, left, right string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	clients := [2]*api.Client{api.NewClient(left), api.NewClient(right)}
	var windows, ids [2]string
	call := func(i int, action, handle string) engineapi.NearbyState {
		s, err := clients[i].Nearby(ctx, engineapi.NearbyRequest{Action: action, Window: windows[i], Handle: handle})
		if err != nil || s.Status == "failed" || s.Status == "denied" || s.Status == "expired" {
			t.Fatalf("nearby %s failed on side %d, status=%s", action, i, s.Status)
		}
		return s
	}
	wait := func(stage string, ready func() bool) {
		for !ready() {
			select {
			case <-ctx.Done():
				t.Fatalf("LAN pairing timed out at %s", stage)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	for i, c := range clients {
		st, err := c.Status(ctx)
		if err != nil || st.ID == "" {
			t.Fatalf("missing service identity on side %d", i)
		}
		ids[i] = st.ID
		windows[i] = call(i, "open", "").Window
	}
	var h string
	wait("discovery", func() bool {
		a, b := call(0, "status", ""), call(1, "status", "")
		if a.Label == "" || b.Label == "" {
			return false
		}
		if a.Label == b.Label {
			t.Fatalf("ambiguous nearby labels")
		}
		for _, p := range a.Peers {
			if p.Label == b.Label {
				if h != "" {
					t.Fatalf("multiple matching peers")
				}
				h = p.Handle
			}
		}
		return h != ""
	})
	call(0, "select", h)
	var approvals [2]api.Approval
	for i, c := range clients {
		wait("review", func() bool {
			state := call(i, "status", "")
			if state.Status == "connected" {
				t.Fatalf("connected before approval")
			}
			if state.Status != "review" {
				return false
			}
			if state.PeerID != ids[1-i] {
				t.Fatalf("unexpected nearby identity")
			}
			pending, err := c.Pending(ctx)
			if err != nil {
				t.Fatalf("read pending LAN requests")
			}
			for _, p := range pending {
				if p.ID != state.PeerID || p.LANRequestID == "" {
					continue
				}
				if len(p.Bindings) != 1 || p.Fingerprint == "" || !slices.ContainsFunc(p.Paths, func(b engineapi.DeviceBinding) bool {
					return b.InstanceID == engineapi.LANInstance && b.ID == p.Bindings[0].ID
				}) {
					t.Fatalf("invalid LAN approval scope")
				}
				approvals[i] = api.Approval{LANRequestID: p.LANRequestID, LANAction: "allow", Fingerprint: p.Fingerprint, Revision: p.Revision, Bindings: p.Bindings}
				return true
			}
			return false
		})
	}
	if approvals[0].Fingerprint != approvals[1].Fingerprint {
		t.Fatalf("LAN pairing codes differ")
	}
	for i, c := range clients {
		if _, err := c.Approve(ctx, ids[1-i], approvals[i]); err != nil {
			t.Fatalf("LAN approval failed on side %d", i)
		}
	}
	wait("readiness", func() bool {
		return call(0, "status", "").Status == "connected" && call(1, "status", "").Status == "connected"
	})
	for i := range clients {
		call(i, "close", "")
	}
}

func cutTailcat(t *testing.T, nodes ...*observabilityRun) {
	t.Helper()
	for _, h := range nodes {
		h.eventually(t, func() bool { return bindingConnection(t, h, engineapi.Connected) })
		syncControl(t, h, "dial-timeout")
	}
	for _, h := range nodes {
		syncControl(t, h, "disconnect")
	}
	for _, h := range nodes {
		h.eventually(t, func() bool { return bindingConnection(t, h, engineapi.Disconnected) })
	}
	t.Log("both Tailcat bindings disconnected with both dial faults active")
}

func assertTailcatDisconnected(t *testing.T, nodes ...*observabilityRun) {
	t.Helper()
	for _, h := range nodes {
		if !bindingConnection(t, h, engineapi.Disconnected) {
			t.Fatal("Tailcat reconnected during the LAN send")
		}
	}
}

func lanFixtureSend(t *testing.T, a *observabilityRun, id string, content ...string) (engine.TargetStatus, int) {
	t.Helper()
	op, exit := lanFixtureSendOperation(t, a, []string{id}, content...)
	if len(op.Targets) != 1 || op.Targets[0].TargetID != id {
		t.Fatal("expected one completed send target")
	}
	return op.Targets[0], exit
}

func lanFixtureSendOperation(t *testing.T, a *observabilityRun, ids []string, content ...string) (engine.Operation, int) {
	t.Helper()
	args := []string{"send", "--connect-timeout", "0", "--json"}
	for _, id := range ids {
		args = append(args, "--to", id)
	}
	args = append(args, content...)
	out, exit := a.unicResult(t, args...)
	var report struct {
		Submission engine.SubmissionResult `json:"submission"`
		Send       struct {
			Operation engine.Operation `json:"operation"`
		} `json:"send"`
	}
	start := strings.IndexByte(out, '{')
	if start < 0 || json.NewDecoder(strings.NewReader(out[start:])).Decode(&report) != nil {
		t.Fatalf("missing CLI send report (exit %d)", exit)
	}
	op := report.Send.Operation
	if report.Submission.Phase != engineapi.SubmissionCommitted || !op.Done() {
		t.Fatal("expected a local commit and a completed send operation")
	}
	return op, exit
}

func assertLANFileCommitCount(t *testing.T, h *observabilityRun, want int) {
	t.Helper()
	var history api.HistoryPage
	if json.Unmarshal(h.get(t, "/v1/history"), &history) != nil || len(history.Items) != want {
		t.Fatalf("receiver has %d history rows, want %d", len(history.Items), want)
	}
	for _, item := range history.Items {
		if item.Origin != "remote_device" {
			t.Fatal("receiver history contains an unexpected origin")
		}
	}
	assertLANReceiveOperations(t, h, want)
}
func assertLANReceiveOperations(t *testing.T, h *observabilityRun, want int) {
	t.Helper()
	var operations []engine.Operation
	if json.Unmarshal(h.get(t, "/v1/operations"), &operations) != nil {
		t.Fatal("read receiver operations")
	}
	count := 0
	for _, op := range operations {
		if op.Receive != nil && op.Receive.State == engineapi.ReceiveCommitted {
			if op.Receive.TransportRoute != engineapi.RouteLANDirect {
				t.Fatal("receiver committed a file outside LAN Direct")
			}
			count++
		}
	}
	if count != want {
		t.Fatalf("receiver committed %d operations, want %d", count, want)
	}
}
