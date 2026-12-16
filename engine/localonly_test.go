package engine

import (
	"reflect"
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
	for _, req := range []api.CommitRequest{
		{RequestID: "empty-backends", BackendIDs: []api.PluginID{}},
		{RequestID: "unknown-backends", BackendIDs: []api.PluginID{"test.b", "test.a"}},
		{RequestID: "duplicate-backends", BackendIDs: []api.PluginID{"test.a", "test.a"}},
		{RequestID: "empty-devices", DeviceIDs: []api.DeviceID{}},
		{RequestID: "unknown-device", DeviceIDs: []api.DeviceID{"missing"}},
		{RequestID: "duplicate-devices", DeviceIDs: []api.DeviceID{"same", "same"}},
		{RequestID: "local-backend", LocalOnly: true, BackendIDs: []api.PluginID{"test.a"}},
		{RequestID: "local-device", LocalOnly: true, DeviceIDs: []api.DeviceID{"missing"}},
	} {
		req.LeaseID = h.LeaseID
		if _, err := e.CommitContent(bg, req); code(err) != api.CodeInvalidArgument {
			t.Fatalf("%s: %v", req.RequestID, err)
		}
		if _, err := e.GetSubmission(bg, req.RequestID); code(err) != api.CodeNotFound {
			t.Fatalf("%s retained a result: %v", req.RequestID, err)
		}
	}
	if page, err := e.ListHistory(bg, api.ListHistoryRequest{Limit: 1}); err != nil || len(page.Items) != 0 {
		t.Fatalf("invalid selections left history: %d, %v", len(page.Items), err)
	}
	if ops, err := e.ListOperations(bg); err != nil || len(ops) != 0 {
		t.Fatalf("invalid selections left operations: %d, %v", len(ops), err)
	}
	req := api.CommitRequest{RequestID: "lo", LeaseID: h.LeaseID}
	res, err := e.CommitContent(bg, req)
	requireDisposition(t, res, err, api.SyncNoBackend)
	if res.HistoryID == "" {
		t.Fatal("missing local history")
	}
	if got, err := e.GetSubmission(bg, req.RequestID); err != nil || !reflect.DeepEqual(got, res) {
		t.Fatalf("retained result: %+v, %v", got, err)
	}
	if replay, err := e.CommitContent(bg, req); err != nil || !reflect.DeepEqual(replay, res) {
		t.Fatalf("replay: %+v, %v", replay, err)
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
