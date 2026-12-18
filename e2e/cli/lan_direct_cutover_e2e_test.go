package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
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

	a.run(t, "new-file-and-directory-send-after-cutover", func(t *testing.T) {
		for i, path := range []string{source, standalone} {
			started := time.Now()
			status, exit := lanFixtureSend(t, a, target, "-f", path)
			if exit != 0 || status.State != engineapi.TargetSent || status.TransportRoute != engineapi.RouteLANDirect || status.ReceiptStage != engineapi.ReceiptStageRemoteReceived {
				t.Fatalf("send exit=%d state=%s route=%s receipt=%s", exit, status.State, status.TransportRoute, status.ReceiptStage)
			}
			t.Logf("assisted_index=%d receipt_us=%d", i, time.Since(started).Microseconds())
			assertTailcatDisconnected(t, a, b)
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
	a.run(t, "restart-without-introduction", func(t *testing.T) {
		t.Setenv("UNIC_E2E_SYNC_DIAL_TIMEOUT", "1")
		a.stop(t)
		a.startConfig(t, senderConfig)
		a.eventually(t, func() bool { return bindingConnection(t, a, engineapi.Disconnected) })
		if count := lanCandidateCount(t, a); count != 0 {
			t.Fatalf("restarted sender loaded %d LAN candidates", count)
		}
		before, err := os.ReadDir(inbox)
		if err != nil {
			t.Fatal("read isolated receiver inbox")
		}
		status, exit := lanFixtureSend(t, a, target, "-f", source)
		if exit != 4 || status.State != engineapi.TargetFailed || status.Error == nil || status.Error.Code != engineapi.CodeLANUnreachable || status.ReceiptStage != "" {
			t.Fatal("expected lan_unreachable without a receipt after restart")
		}
		after, err := os.ReadDir(inbox)
		if err != nil || len(before) != len(after) {
			t.Fatal("post-restart send changed the receiver inbox")
		}
		assertLANFileCommitCount(t, b, 2)
		assertTailcatDisconnected(t, a, b)
		t.Log("restarted sender had zero introductions, returned lan_unreachable, and made no additional receiver commit")
	})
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

// TestLANDirectLegacyPeer accepts a unic_e2e daemon built before the endpoint
// introduction capability. This keeps the released adapter in the process run.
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
	if lanCandidateCount(t, current) != 0 || !bindingConnection(t, current, engineapi.Connected) ||
		!bindingConnection(t, old, engineapi.Connected) {
		t.Fatal("expected connected peers without an introduced LAN candidate")
	}
	status, exit := lanFixtureSend(t, sender, id, "-f", source)
	if exit != 0 || status.State != engineapi.TargetSent || status.TransportRoute != engineapi.RouteLANDirect || status.ReceiptStage != engineapi.ReceiptStageRemoteReceived {
		t.Fatal("expected LAN Direct receipt over the legacy control session")
	}
	got, err := os.ReadFile(filepath.Join(inbox, "legacy.bin"))
	if err != nil || !bytes.Equal(got, content) {
		t.Fatal("received file differs from the fixture")
	}
	assertLANFileCommitCount(t, receiver, 1)
	if lanCandidateCount(t, current) != 0 {
		t.Fatal("legacy transfer unexpectedly acquired a LAN candidate")
	}
	t.Logf("fixture SHA-256: %x", sha256.Sum256(content))
	t.Logf("legacy_sender=%t exact_tailcat_control=true candidates=0 commits=1 receipt=remote_received", legacySends)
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
	if json.Unmarshal(h.get(t, "/v1/status"), &status) != nil || len(status.Peers) != 1 || len(status.Peers[0].Bindings) != 1 {
		t.Fatal("expected one trusted peer with one binding")
	}
	return status.Peers[0]
}

func bindingConnection(t *testing.T, h *observabilityRun, want engineapi.Connection) bool {
	t.Helper()
	peer := lanFixturePeer(t, h)
	binding := peer.Bindings[0]
	return peer.Connected == (want == engineapi.Connected) && binding.InstanceID == string(engineapi.BackendTailcat) && binding.Connection == want
}

func lanCandidateCount(t *testing.T, h *observabilityRun) int {
	t.Helper()
	var state struct {
		Count *int `json:"count"`
	}
	if json.Unmarshal(h.get(t, "/test/sync/lan-candidates"), &state) != nil || state.Count == nil {
		t.Fatal("expected a LAN candidate count from the diagnostic service")
	}
	return *state.Count
}

func cutTailcat(t *testing.T, nodes ...*observabilityRun) {
	t.Helper()
	for _, h := range nodes {
		h.eventually(t, func() bool { return bindingConnection(t, h, engineapi.Connected) && lanCandidateCount(t, h) == 1 })
		syncControl(t, h, "dial-timeout")
	}
	for _, h := range nodes {
		syncControl(t, h, "disconnect")
	}
	for _, h := range nodes {
		h.eventually(t, func() bool { return bindingConnection(t, h, engineapi.Disconnected) })
	}
	t.Log("both services exchanged LAN endpoints, then both Tailcat bindings disconnected with both dial faults active")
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
