package engine

import (
	"testing"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/rendezvous/rvtest"
)

// Without a peer backend the engine is local-only: clips are committed, the
// sync result says there is no backend, and the network calls are unsupported.
func TestLocalOnlyWithoutPeerBackend(t *testing.T) {
	e, err := New(bg, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	if err := e.Start(bg); err != nil {
		t.Fatal(err)
	}
	h := importText(t, e, "local")
	res, err := e.CommitContent(bg, api.CommitRequest{RequestID: "lo", LeaseID: h.LeaseID})
	if err != nil {
		t.Fatal(err)
	}
	if res.SyncDisposition != api.SyncNoBackend {
		t.Fatalf("sync = %q, want no backend", res.SyncDisposition)
	}
	if _, err := e.CreatePairingCode(bg); code(err) != api.CodeUnsupported {
		t.Fatalf("pairing code: %v", err)
	}
	if err := e.NotifyNetworkChanged(bg); code(err) != api.CodeUnsupported {
		t.Fatalf("network changed: %v", err)
	}
}

// sync.enabled=false stops content from moving but leaves pairing available,
// so a device can still be added while sync is off.
func TestPairingStaysAvailableWhileSyncIsOff(t *testing.T) {
	rv := rvtest.New()
	t.Cleanup(rv.Close)
	a, b := newNode(t, rv), newNode(t, rv)
	start(t, a)
	start(t, b)
	updateSettings(t, a.e, func(s *Settings) { s.Sync.Enabled = false })
	c, err := a.e.CreatePairingCode(bg)
	if err != nil {
		t.Fatal(err)
	}
	op, err := b.e.JoinByCode(bg, api.JoinRequest{RequestID: "j", Code: c.Code})
	if err != nil {
		t.Fatal(err)
	}
	waitOp(t, b.e, op, api.PhaseSucceeded)
}
