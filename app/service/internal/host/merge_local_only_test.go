package host

import (
	"context"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestSubmitLocalOnlyRejectsTargetsAndHistoryAndSeparatesNilVsEmptyDigest(t *testing.T) {
	a := newHost(t, false)
	ctx := context.Background()

	snap := clip.Snapshot{Parts: []clip.Part{{Format: engine.MimeText, Data: []byte("merged text")}}}

	// LocalOnly + non-empty DeviceIDs must be rejected before admission.
	if _, err := a.n.Submit(ctx, api.SubmitInput{
		RequestID: "local-with-devs",
		LocalOnly: true,
		DeviceIDs: []string{"peer-1"},
		Snapshot:  snap,
	}); api.ReasonOf(err) != "invalid_argument" {
		t.Fatalf("LocalOnly + non-empty DeviceIDs: err=%v, want invalid_argument", err)
	}

	// LocalOnly + empty []string{} DeviceIDs must also be rejected.
	if _, err := a.n.Submit(ctx, api.SubmitInput{
		RequestID: "local-with-empty-devs",
		LocalOnly: true,
		DeviceIDs: []string{},
		Snapshot:  snap,
	}); api.ReasonOf(err) != "invalid_argument" {
		t.Fatalf("LocalOnly + empty DeviceIDs: err=%v, want invalid_argument", err)
	}

	// LocalOnly + HistoryID must be rejected (cannot resend existing history).
	if _, err := a.n.Submit(ctx, api.SubmitInput{
		RequestID: "local-with-history",
		LocalOnly: true,
		HistoryID: "h-existing",
	}); api.ReasonOf(err) != "invalid_argument" {
		t.Fatalf("LocalOnly + HistoryID: err=%v, want invalid_argument", err)
	}

	// submitDigest must distinguish nil DeviceIDs from empty []string{}.
	dNil := submitDigest(api.SubmitInput{RequestID: "r1", Snapshot: snap})
	dEmpty := submitDigest(api.SubmitInput{RequestID: "r1", DeviceIDs: []string{}, Snapshot: snap})
	if dNil == dEmpty {
		t.Fatal("submitDigest must distinguish nil DeviceIDs from empty []string{}")
	}
}

func TestLocalOnlyMergeSubmitAndPanelApplySkipsSyncAndCue(t *testing.T) {
	ctx := context.Background()

	// Enable sync + restore sync + cue to prove local-only merge bypasses all three.
	cfg := config.Default()
	cfg.Sync.Enabled = true
	cfg.Sync.OnRestore = true
	cueOn := true
	cfg.Desktop.Cue.Enabled = &cueOn
	cfg.Desktop.Cue.AllowLocalCopy = &cueOn
	dir := t.TempDir()
	n, err := Open(ctx, Options{
		Dir:      dir,
		Settings: config.Static(cfg),
		Plugins:  []engineapi.PluginInstance{{Plugin: &testCueURLPlugin{}}},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = n.Close(context.Background()) })
	if err := n.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	before, err := n.ListHistory(ctx, api.HistoryQuery{Limit: 20})
	if err != nil {
		t.Fatalf("ListHistory before: %v", err)
	}

	res, err := n.Submit(ctx, api.SubmitInput{
		RequestID:   "merge-e2e-1",
		LocalOnly:   true,
		SuppressCue: true,
		Snapshot: clip.Snapshot{
			Parts: []clip.Part{{Format: engine.MimeText, Data: []byte("https://example.com\nhttps://unic.app")}},
		},
	})
	if err != nil {
		t.Fatalf("Submit local-only merge: %v", err)
	}
	if res.HistoryID == "" {
		t.Fatal("expected non-empty HistoryID")
	}
	if res.SyncDisposition != engineapi.SyncNotRequested {
		t.Fatalf("SyncDisposition = %q, want %q", res.SyncDisposition, engineapi.SyncNotRequested)
	}

	// Apply with LocalOnly=true, Plain=true must be rejected before creating any plain-text Action history.
	if _, err := n.PanelApplyBegin(ctx, api.PanelApplyBeginRequest{
		Profile:   dir,
		RequestID: "panel-merge-apply-bad-plain",
		HistoryID: string(res.HistoryID),
		Plain:     true,
		LocalOnly: true,
	}); api.ReasonOf(err) != "invalid_argument" {
		t.Fatalf("PanelApplyBegin(LocalOnly=true, Plain=true): err=%v, want invalid_argument", err)
	}

	// Apply with Plain=false, LocalOnly=true via panel-apply: must not create a 2nd history or trigger restore-sync.
	grant, err := n.PanelApplyBegin(ctx, api.PanelApplyBeginRequest{
		Profile:   dir,
		RequestID: "panel-merge-apply-1",
		HistoryID: string(res.HistoryID),
		Plain:     false,
		LocalOnly: true,
	})
	if err != nil {
		t.Fatalf("PanelApplyBegin: %v", err)
	}
	reply, err := n.PanelApplyComplete(ctx, api.PanelApplyCompleteRequest{
		Profile:   dir,
		ServiceID: grant.ServiceID,
		RequestID: "panel-merge-apply-1",
		Token:     grant.Token,
		Outcome:   string(engineapi.ApplyOutcomeApplied),
		ReadBack:  &grant.Snapshot,
	})
	if err != nil {
		t.Fatalf("PanelApplyComplete: %v", err)
	}
	if !reply.Applied {
		t.Fatal("expected Applied=true")
	}
	if reply.Restore != nil {
		t.Fatalf("expected Restore=nil for LocalOnly panel-apply, got %+v", reply.Restore)
	}

	// Verify only 1 new history item was created, 0 operations dispatched, and 0 Cue slots.
	after, err := n.ListHistory(ctx, api.HistoryQuery{Limit: 20})
	if err != nil {
		t.Fatalf("ListHistory after: %v", err)
	}
	if got := len(after.Items) - len(before.Items); got != 1 {
		t.Fatalf("new history count = %d, want 1", got)
	}
	ops, err := n.Operations(ctx, api.OperationsFilter{})
	if err != nil {
		t.Fatalf("Operations: %v", err)
	}
	if len(ops) != 0 {
		t.Fatalf("expected 0 sync operations, got %d", len(ops))
	}
	cueState, err := n.Cue(ctx)
	if err != nil {
		t.Fatalf("Cue: %v", err)
	}
	if cueState.Slot != nil {
		t.Fatalf("expected no Action Cue slot, got %+v", cueState.Slot)
	}

	// Positive control: normal PanelApplyBegin(LocalOnly=false, Plain=false) runs the restore path
	// and returns a non-nil Restore result, proving the test host exercises restore-sync when not LocalOnly.
	normalGrant, err := n.PanelApplyBegin(ctx, api.PanelApplyBeginRequest{
		Profile:   dir,
		RequestID: "panel-normal-apply-1",
		HistoryID: string(res.HistoryID),
		Plain:     false,
		LocalOnly: false,
	})
	if err != nil {
		t.Fatalf("PanelApplyBegin normal: %v", err)
	}
	normalReply, err := n.PanelApplyComplete(ctx, api.PanelApplyCompleteRequest{
		Profile:   dir,
		ServiceID: normalGrant.ServiceID,
		RequestID: "panel-normal-apply-1",
		Token:     normalGrant.Token,
		Outcome:   string(engineapi.ApplyOutcomeApplied),
		ReadBack:  &normalGrant.Snapshot,
	})
	if err != nil {
		t.Fatalf("PanelApplyComplete normal: %v", err)
	}
	if normalReply.Restore == nil {
		t.Fatal("positive control: expected non-nil Restore for non-LocalOnly panel-apply")
	}

	// Positive control: Submit without SuppressCue on a URL triggers an Action Cue slot.
	if _, err := n.Submit(ctx, api.SubmitInput{
		RequestID:   "cue-control-1",
		LocalOnly:   true,
		SuppressCue: false,
		Snapshot: clip.Snapshot{
			Parts: []clip.Part{{Format: engine.MimeText, Data: []byte("https://unic.app")}},
		},
	}); err != nil {
		t.Fatalf("Submit cue control: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	var cueControl api.CueState
	for time.Now().Before(deadline) {
		cueControl, err = n.Cue(ctx)
		if err != nil {
			t.Fatalf("Cue control: %v", err)
		}
		if cueControl.Slot != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cueControl.Slot == nil {
		t.Fatal("positive control: expected Action Cue slot when SuppressCue=false on URL")
	}
}
