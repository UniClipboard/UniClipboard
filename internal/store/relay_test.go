package store

import "testing"

func TestRelaySharedCapabilityFollowsProfileRevision(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.AddDevice("peer", key(1), ""); err != nil {
		t.Fatal(err)
	}
	profile := RelayRoute{
		DeviceID: "peer", RelayOrigin: "https://relay.example.test", MailboxID: "mailbox",
		DeliveryToken: "synthetic", UpdatedMs: 100, Shared: true,
	}
	if err := s.UpsertRelayRoute(profile); err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		t.Helper()
		got, err := s.RelayRoute(profile.DeviceID)
		if err != nil || got.Shared != want {
			t.Fatalf("shared = %t, want %t, error %v", got.Shared, want, err)
		}
	}
	check(true)

	// Older clients update the route using the existing schema only.
	if _, err := s.db.Exec("UPDATE device_relay_routes SET updated_ms = ? WHERE device_id = ?", 101, profile.DeviceID); err != nil {
		t.Fatal(err)
	}
	check(false)
	profile.UpdatedMs = 102
	if err := s.UpsertRelayRoute(profile); err != nil {
		t.Fatal(err)
	}
	check(true)

	profile.Shared = false
	profile.UpdatedMs = 103
	if err := s.UpsertRelayRoute(profile); err != nil {
		t.Fatal(err)
	}
	check(false)

	profile.Shared = true
	profile.UpdatedMs = 104
	if err := s.UpsertRelayRoute(profile); err != nil {
		t.Fatal(err)
	}
	check(true)
	if deleted, err := s.DeleteRelayRoute(profile.DeviceID); err != nil || !deleted {
		t.Fatalf("route deleted = %t, error %v", deleted, err)
	}
	if value, err := s.Meta(relaySharedKeyPrefix + profile.DeviceID); err != nil || value != nil {
		t.Fatalf("route deletion retained a capability: err %v", err)
	}
}
