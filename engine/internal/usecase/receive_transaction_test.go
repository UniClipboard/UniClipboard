package usecase

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/uniclipboard/unic/engine/internal/delivery"
)

func TestReceiveSequenceFailureKeepsEarlierHistory(t *testing.T) {
	a, b := pairedPair(t, func(o *Options) {
		o.Settings = DefaultSettings()
		o.Settings.Sync.LanDirect.Enabled = false
		o.Settings.Sync.Relay.Enabled = false
		o.Settings.History.AutoCleanup = true
		o.Settings.History.MaxItems = 1
	})
	updateSettings(t, a.e, func(s *Settings) {
		s.Sync.LanDirect.Enabled = false
		s.Sync.Relay.Enabled = false
	})
	h := importText(t, b.e, "synthetic earlier local item")
	prior, err := b.e.CommitContent(bg, CommitRequest{RequestID: "earlier-review-item", LeaseID: h.LeaseID, LocalOnly: true})
	if err != nil || prior.HistoryID == "" {
		t.Fatalf("seed history: %v", err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(b.dir, "unic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("CREATE TRIGGER audit_abort_sequence BEFORE INSERT ON reconnect_receive_sequence BEGIN SELECT RAISE(ABORT, 'synthetic sequence write failure'); END"); err != nil {
		t.Fatal(err)
	}
	op := sendText(t, a, b, "synthetic arrival subject to sequence write failure")
	if got := received(b.e); len(got) != 0 {
		t.Fatalf("expected the injected sequence failure to block receipt publication, got %d", len(got))
	}
	if _, err := b.e.GetItem(bg, prior.HistoryID); err != nil {
		t.Errorf("failed receive permanently removed the previous history item: %v", err)
	}
	if len(op.Targets) != 1 {
		t.Fatalf("targets = %d", len(op.Targets))
	}
	if op.Targets[0].ReceiptStage == delivery.ReceiptStageRemoteReceived {
		t.Error("sender received remote_received even though the receiver rolled history back and published no receipt")
	}
}
