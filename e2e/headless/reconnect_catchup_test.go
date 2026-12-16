package headless

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestProductionReconnectCatchup(t *testing.T) {
	if os.Getenv("UNIC_HEADLESS_E2E") == "" {
		t.Skip("set UNIC_HEADLESS_E2E=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	fixture, identities, root, source := newExternalFixture(ctx, t)
	var checks []string
	var audit bytes.Buffer
	var diagnostics []byte
	t.Cleanup(func() {
		current, err := sourceHashes(root)
		if err != nil || !reflect.DeepEqual(source, current) {
			t.Error("source changed during reconnect acceptance")
		}
		artifact := writeHeadlessEvidence(t, "reconnect-catchup", identities, checks)
		if audit.Len() > 0 {
			need(t, os.WriteFile(filepath.Join(artifact, "receiver-audit.jsonl"), audit.Bytes(), 0o600))
		}
		if len(diagnostics) > 0 {
			need(t, os.WriteFile(filepath.Join(artifact, "receiver-catchup-log.jsonl"), diagnostics, 0o600))
		}
	})
	a, b := fixture.node(t), fixture.node(t)
	for _, node := range []*externalNode{a, b} {
		path := filepath.Join(node.home, "config.toml")
		cfg, err := os.ReadFile(path)
		need(t, err)
		need(t, os.WriteFile(path, append(cfg, "\n[audit]\nenabled = true\n"...), 0o600))
		node.start(t)
		node.config(t, "sync.relay.enabled", "false")
		node.config(t, "sync.lan_direct.enabled", "false")
		node.config(t, "logging.level", `"debug"`)
	}
	pairExternalNodes(t, a, b)
	boardB, adapterB := startCatchupBoard(t, b, "sender", "")
	stopCatchupDaemon(t, a)
	waitCatchupOffline(t, b)

	const earlier = "synthetic-earlier-copy"
	const latest = "synthetic-latest-copy"
	const local = "synthetic-recipient-local-copy"
	for _, value := range []string{earlier, latest} {
		need(t, os.WriteFile(boardB, []byte(value), 0o600))
		until(t, "sender committed its offline copy", func() bool {
			return slices.Contains(catchupHistory(t, b, "local_system"), value)
		})
	}
	adapterB.stop()
	b.restart(t)
	a.start(t)
	boardA, adapterA := startCatchupBoard(t, a, "recipient", local)
	defer adapterA.stop()
	waitCatchupConnected(t, a, true)
	until(t, "recipient committed latest offline copy", func() bool {
		return slices.Contains(catchupHistory(t, a, "remote_device"), latest)
	})
	if got := catchupHistory(t, a, "remote_device"); !slices.Equal(got, []string{latest}) {
		t.Fatal("recipient did not import exactly the latest offline copy")
	}
	checks = append(checks, "paired daemon received only the latest offline copy after the sender restarted, with Relay and LAN Direct disabled")
	until(t, "catch-up receive and manual-only disposition in local audit", func() bool {
		audit.Reset()
		if err := a.local.ExportAudit(ctx, "jsonl", engineapi.AuditListQuery{}, &audit); err != nil {
			return false
		}
		return bytes.Contains(audit.Bytes(), []byte(`"trigger":"reconnect_catchup"`)) &&
			bytes.Contains(audit.Bytes(), []byte(`"reason_code":"clipboard_baseline_unavailable"`))
	})
	if bytes.Contains(audit.Bytes(), []byte(earlier)) || bytes.Contains(audit.Bytes(), []byte(latest)) || bytes.Contains(audit.Bytes(), []byte(local)) {
		t.Fatal("audit contained clipboard text")
	}
	content, err := os.ReadFile(boardA)
	need(t, err)
	if string(content) != local {
		t.Fatal("catch-up overwrote the recipient clipboard without a prior observation")
	}
	checks = append(checks, "recipient preserved its local clipboard and recorded the manual-only disposition without revealing clipboard text")
	stopCatchupDaemon(t, b)
	waitCatchupOffline(t, a)
	b.start(t)
	waitCatchupConnected(t, a, true)
	until(t, "next reconnect observes already-received candidate", func() bool {
		diagnostics = catchupLogs(t, a)
		return bytes.Contains(diagnostics, []byte(`"result":"already_received"`))
	})
	if got := catchupHistory(t, a, "remote_device"); !slices.Equal(got, []string{latest}) {
		t.Fatal("repeated reconnect duplicated received history")
	}
	checks = append(checks, "repeated reconnect classified the candidate as already received and kept one history item")

	// An eligible candidate cannot cross a current send prohibition. Deleting
	// it after removing the prohibition cannot revive the older history item.
	stopCatchupDaemon(t, a)
	waitCatchupOffline(t, b)
	secondBoard, secondAdapter := startCatchupBoard(t, b, "sender-second", "")
	defer secondAdapter.stop()
	const unavailable = "synthetic-candidate-to-delete"
	need(t, os.WriteFile(secondBoard, []byte(unavailable), 0o600))
	until(t, "sender committed the next eligible copy", func() bool {
		return slices.Contains(catchupHistory(t, b, "local_system"), unavailable)
	})
	b.config(t, "sync.automatic", "false")
	checkNoCandidate := func() {
		t.Helper()
		before := bytes.Count(catchupLogs(t, a), []byte(`"result":"no_candidate"`))
		a.start(t)
		waitCatchupConnected(t, a, true)
		until(t, "peer offered no eligible candidate", func() bool {
			diagnostics = catchupLogs(t, a)
			return bytes.Count(diagnostics, []byte(`"result":"no_candidate"`)) > before
		})
		if got := catchupHistory(t, a, "remote_device"); !slices.Equal(got, []string{latest}) {
			t.Fatal("reconnect transferred content despite the missing or blocked candidate")
		}
	}
	checkNoCandidate()
	checks = append(checks, "sender with automatic sync disabled offered no candidate")
	stopCatchupDaemon(t, a)
	b.config(t, "sync.automatic", "true")
	page, err := b.local.QueryHistory(ctx, api.HistoryQuery{Limit: 1, Origins: []string{"local_system"}})
	need(t, err)
	if len(page.Items) != 1 {
		t.Fatal("the eligible candidate is missing on the sender")
	}
	need(t, b.local.DeleteHistory(ctx, page.Items[0].ID, page.Items[0].Revision))
	b.restart(t)
	checkNoCandidate()
	checks = append(checks, "deleted candidate did not fall back to earlier history")
}

func catchupLogs(t *testing.T, node *externalNode) []byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(node.home, "logs", "segment-*.jsonl"))
	need(t, err)
	var out []byte
	for _, path := range paths {
		logs, err := os.ReadFile(path)
		need(t, err)
		for line := range bytes.SplitSeq(logs, []byte{'\n'}) {
			if bytes.Contains(line, []byte(`"msg":"sync.reconnect_catchup"`)) {
				out = append(out, line...)
				out = append(out, '\n')
			}
		}
	}
	return out
}

func startCatchupBoard(t *testing.T, node *externalNode, name, baseline string) (string, *process) {
	t.Helper()
	board := filepath.Join(node.fixture.root, "board-"+name)
	need(t, os.Mkdir(board, 0o700))
	text := filepath.Join(board, "text")
	if baseline != "" {
		need(t, os.WriteFile(text, []byte(baseline), 0o600))
	}
	exe, err := os.Executable()
	need(t, err)
	adapter := node.fixture.start(t, exe, []string{"-test.run=^TestAdapterProcess$"}, append(slices.Clone(node.env), "UNIC_ADAPTER_FIXTURE=1", "UNIC_BOARD="+board))
	until(t, "clipboard adapter has completed baseline", func() bool {
		_, err := node.local.Clipboard(node.fixture.ctx)
		return err == nil
	})
	return text, adapter
}

func stopCatchupDaemon(t *testing.T, node *externalNode) {
	t.Helper()
	ctx := node.fixture.ctx
	state, err := node.local.Service(ctx)
	need(t, err)
	need(t, node.local.StopService(ctx, state.ID))
	select {
	case <-node.daemon.done:
	case <-time.After(12 * time.Second):
		t.Fatal("daemon did not finish its graceful shutdown")
	}
}

func waitCatchupOffline(t *testing.T, node *externalNode) {
	t.Helper()
	// Tailcat's TCP stack exits with the stopped daemon, so the surviving
	// daemon may never see a TCP close. Probe to retire any stale session.
	_, err := node.local.RefreshDevices(node.fixture.ctx, "")
	need(t, err)
	waitCatchupConnected(t, node, false)
}

func waitCatchupConnected(t *testing.T, node *externalNode, connected bool) {
	t.Helper()
	until(t, "paired-device connection state", func() bool {
		status, err := node.local.Status(node.fixture.ctx)
		return err == nil && len(status.Peers) == 1 && status.Peers[0].Connected == connected
	})
}

func catchupHistory(t *testing.T, node *externalNode, origin string) []string {
	t.Helper()
	ctx := node.fixture.ctx
	page, err := node.local.QueryHistory(ctx, api.HistoryQuery{Limit: 20, Origins: []string{origin}})
	need(t, err)
	var out []string
	for _, item := range page.Items {
		var body bytes.Buffer
		need(t, node.local.CopyHistoryContent(ctx, item.ID, 0, &body))
		out = append(out, body.String())
	}
	return out
}
