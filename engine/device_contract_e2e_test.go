package engine

import (
	"testing"

	"github.com/uniclipboard/unic/engine/api"
)

// Failure inventory: a returned binding or compatibility pointer mutates the
// live device, another list, or the retained snapshot used by a subscription.
func TestDeviceContractSnapshotsE2E(t *testing.T) {
	info := api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSAndroid}
	a, b := pairedPair(t, func(opts *Options) { opts.LocalDeviceInfo = info })
	eventually(t, "trusted device information", func() bool {
		d, ok := listedDevice(a, b)
		return ok && d.Info != nil && *d.Info == info
	})
	id := string(selfID(b.e))
	sub, err := a.e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Close() }()
	var list []api.Device
	list, err = a.e.ListDevices(bg)
	if err != nil || len(list) != 1 {
		t.Fatalf("devices: %d, %v", len(list), err)
	}
	peers, err := a.e.ListPeers(bg)
	if err != nil || len(peers) != 1 || peers[0].Device == nil {
		t.Fatalf("peers: %d, %v", len(peers), err)
	}
	mutate := func(d api.Device) {
		t.Helper()
		if len(d.Bindings) != 1 || d.SyncCompatibility == nil || d.Info == nil || *d.Info != info {
			t.Fatal("missing trusted device details")
		}
		d.Bindings[0].State = "changed"
		d.SyncCompatibility.Status = "changed"
		d.Info.Kind = "changed"
	}
	mutate(list[0])
	mutate(*peers[0].Device)
	snapshot := sub.Snapshot()
	if len(snapshot.Devices) != 1 {
		t.Fatal("missing subscription device")
	}
	mutate(snapshot.Devices[0])
	current, err := a.e.GetDevice(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []api.Device{current, sub.Snapshot().Devices[0]} {
		if d.ID != id || len(d.Bindings) != 1 || d.Bindings[0].State != api.BindingAuthorized ||
			d.SyncCompatibility == nil || d.SyncCompatibility.Status == "changed" || d.Info == nil || *d.Info != info {
			t.Fatal("caller mutation escaped a device snapshot")
		}
	}
}
