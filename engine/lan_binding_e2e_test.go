package engine

import (
	"testing"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/store"
)

func TestLANBindingUpgradeEndToEnd(t *testing.T) {
	a, b := pairedPair(t, nil)
	d, ok := listedDevice(a, b)
	if !ok || len(d.Bindings) != 1 || d.Bindings[0].InstanceID != string(api.BackendTailcat) {
		t.Fatal("missing initial Tailcat authorization")
	}
	updateSettings(t, a.e, func(s *Settings) { s.Sync.LanDirect.Enabled = false })
	if err := a.e.Close(bg); err != nil {
		t.Fatal(err)
	}
	opts, _ := newOpts(t, a.dir)
	e, err := New(bg, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	if err = e.Start(bg); err != nil {
		t.Fatal(err)
	}
	updateSettings(t, e, func(s *Settings) { s.Sync.LanDirect.Enabled = true })
	ds, err := e.ListDevices(bg)
	if err != nil || len(ds) != 1 || ds[0].Trust != d.Trust || len(ds[0].Bindings) != 1 {
		t.Fatal("upgrade changed approvals", err)
	}
	old := d.Bindings[0]
	got := ds[0].Bindings[0]
	if got.ID != old.ID || got.State != old.State || got.Policy != old.Policy || got.Revision != old.Revision || got.SyncEnabled != old.SyncEnabled {
		t.Fatal("Tailcat policy changed")
	}
	peer, err := e.st.Device(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := e.st.StageLANBinding("pending", d.ID, peer.PublicKey, peer.Revision, 64)
	if err != nil {
		t.Fatal(err)
	}
	req := api.BindingRequest{ID: pending.ID, ExpectedRevision: pending.Revision}
	if _, err = e.AuthorizeBinding(bg, req); err == nil {
		t.Fatal("legacy grant")
	}
	if _, err = e.ApproveDevice(bg, api.ApproveDeviceRequest{ID: d.ID, ExpectedFingerprint: d.Fingerprint, ExpectedRevision: peer.Revision, Bindings: []api.BindingRequest{req}}); err == nil {
		t.Fatal("legacy bulk grant")
	}
	lan, err := e.st.InstanceBinding(d.ID, store.LANInstance)
	if err != nil || lan.State != store.BindingPending || len(received(e)) != 0 {
		t.Fatal("unexpected authorization or delivery")
	}
	writeReceiveE2EReceipt(t, "lan-binding.json", map[string]any{"devices": len(ds), "existing_policy_preserved": true, "implicit_grants": 0, "blocked_legacy_operations": 2, "pending": 1})
}
