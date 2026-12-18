package engine_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
)

func TestLANDirectExplicitFilesEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("set UNIC_LAN_E2E=1 on a host with a private LAN interface")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	m := &nearbyMultiRun{t: t, ctx: ctx}
	t.Cleanup(m.save)
	a, b := m.start("sender"), m.start("receiver")
	m.pair(a, b)

	large := bytes.Repeat([]byte("01234567"), (5<<20)/8)
	small := []byte("small batch member")
	send := func(name string) nearbyMultiSend {
		return m.send(a, name, api.ContentInput{Files: []api.FileInput{
			{Name: "large.bin", Size: int64(len(large)), Reader: bytes.NewReader(large)},
			{Name: "small.bin", Size: int64(len(small)), Reader: bytes.NewReader(small)},
		}}, "", b)
	}
	m.finish(send("explicit-lan-file-batch"), nil, "")
	for name, want := range map[string][]byte{"large.bin": large, "small.bin": small} {
		got, err := os.ReadFile(filepath.Join(b.inbox, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("received file bytes differ")
		}
	}
	items, err := b.ListHistory(ctx, api.ListHistoryRequest{Limit: 10})
	m.check("read received batch", err)
	if len(items.Items) != 1 || len(items.Items[0].Parts) != 2 {
		t.Fatal("expected one two-part history item")
	}

	// File denial keeps the authenticated session up. Pausing all sync closes it.
	m.check("disable receiver files", updateRelayEngineSettings(t, b.Engine, func(s *engine.Settings) { s.Sync.Files = false }))
	m.finish(send("rejected-lan-file-batch"), b, api.CodeSyncDisabled)
	m.check("pause receiver", updateRelayEngineSettings(t, b.Engine, func(s *engine.Settings) {
		s.Sync.Files = true
		s.Sync.Enabled = false
	}))
	m.wait("LAN disconnect", func() bool { return m.binding(a, b) == api.Disconnected })
	m.finish(send("paused-lan-file-batch"), b, api.CodeLANUnreachable)
	got := nearbyPolicySnapshot(ctx, t, b.Engine, b.inbox, string(a.id))
	if got != (nearbyPolicyCounts{history: 1, commits: 1, roots: 2}) || b.adopted.Load() != 2 {
		t.Fatalf("unexpected receiver state after rejected batches: %+v", got)
	}
	engine.WriteLANFileReceiptForTest(t, map[string]any{
		"route": api.RouteLANDirect, "receipt": api.ReceiptStageRemoteReceived,
		"verified_bytes": len(large) + len(small), "history_entries": got.history,
		"files_rejection": api.CodeSyncDisabled, "paused_rejection": api.CodeLANUnreachable,
	})
}
