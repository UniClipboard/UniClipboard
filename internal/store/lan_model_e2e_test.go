package store

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/uniclipboard/unic/internal/identity"
)

// Use real SQLite profiles. No peer plugin, discovery or network is needed
// for the durable portion of an already verified handshake.
func TestLANBindingLifecycle(t *testing.T) {
	s, path := openTemp(t)
	pk := key(1)
	id := identity.DeviceID(pk)
	d, err := s.AddDevice(id, pk, "reported")
	if err != nil {
		t.Fatal(err)
	}
	tail, err := s.AddBinding("existing", id, "io.tailcat", []byte("context"))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ApproveDevice(id, d.Revision, map[string]int64{tail.ID: tail.Revision}); err != nil {
		t.Fatal(err)
	}
	d, err = s.Device(id)
	if err != nil {
		t.Fatal(err)
	}
	tail, err = s.Binding(tail.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err = s.InstanceBinding(id, LANInstance); !errors.Is(err, ErrBindingNotFound) {
		t.Fatal("implicit LAN binding")
	}
	if _, err = s.StageLANBinding("bad", id, key(2), d.Revision, 64); !errors.Is(err, ErrIdentityConflict) {
		t.Fatal("substituted key")
	}
	if _, err = s.StageLANBinding("bad", id, pk, d.Revision-1, 64); !errors.Is(err, ErrDeviceConflict) {
		t.Fatal("stale snapshot")
	}
	if _, err = s.AddBinding("bad", id, LANInstance, []byte{}); !errors.Is(err, ErrBindingConflict) {
		t.Fatal("plugin claimed LAN")
	}
	results := make(chan error, 2)
	for _, bid := range []string{"first", "second"} {
		go func() { _, e := s.StageLANBinding(bid, id, pk, d.Revision, 64); results <- e }()
	}
	for range 2 {
		if e := <-results; e != nil {
			t.Fatal(e)
		}
	}
	b, err := s.InstanceBinding(id, LANInstance)
	if err != nil || b.State != BindingPending || len(b.RemoteContext)+len(b.Endpoint) != 0 || b.Ticket {
		t.Fatal("unexpected pending state")
	}
	if _, err = s.AuthorizeBinding(b.ID, b.Revision); !errors.Is(err, ErrBindingConflict) {
		t.Fatal("single authorization bypass")
	}
	if err = s.ApproveDevice(id, d.Revision, map[string]int64{b.ID: b.Revision}); !errors.Is(err, ErrBindingConflict) {
		t.Fatal("bulk authorization bypass")
	}
	if err = s.SetBindingEndpoint(b.ID, []byte("hint"), true); err == nil {
		t.Fatal("persisted hint")
	}
	ds, bs, err := s.DevicesWithBindings()
	if err != nil || len(ds) != 1 || !reflect.DeepEqual(ds[0], d) || len(bs[id]) != 2 {
		t.Fatal("changed trust or duplicate binding")
	}
	if got, e := s.Binding(tail.ID); e != nil || !reflect.DeepEqual(got, tail) {
		t.Fatal("changed unrelated authorization")
	}
	if err = s.RevokeDevice(id, d.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = s.StageLANBinding("late", id, pk, d.Revision, 64); !errors.Is(err, ErrDeviceConflict) {
		t.Fatal("late proof accepted")
	}
	if got, e := s.Device(id); e != nil || got.Trust != TrustRevoked {
		t.Fatal("revived tombstone")
	}
}

func TestLANFreshProfileTransaction(t *testing.T) {
	s, _ := openTemp(t)
	pk := key(3)
	id := identity.DeviceID(pk)
	b, err := s.StageLANBinding("one", id, pk, 0, 1)
	if err != nil || b.InstanceID != LANInstance || b.State != BindingPending || !b.Policy.Valid() {
		t.Fatal("missing pending LAN policy", err)
	}
	d, err := s.Device(id)
	if err != nil || d.Trust != TrustPending || !bytes.Equal(d.PublicKey, pk) {
		t.Fatal("invalid pending device")
	}
	other := identity.DeviceID(key(4))
	if _, err = s.StageLANBinding("two", other, key(4), 0, 1); !errors.Is(err, ErrPendingLimit) {
		t.Fatal("limit bypass")
	}
	if _, err = s.StageLANBinding("one", other, key(4), 0, 2); err == nil {
		t.Fatal("binding collision accepted")
	}
	if _, err = s.Device(other); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatal("partial device insert")
	}
}
