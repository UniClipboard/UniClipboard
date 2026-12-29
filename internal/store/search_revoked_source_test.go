package store

import (
	"context"
	"testing"
)

// The mobile remote filter sends remote_device and external as plain origin
// kinds. A revoked device's history must still match them, because the
// unfiltered remote list is built from origin kinds, not from live devices.
func TestSearchRemoteOriginKindsMatchRevokedDeviceHistory(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.AddDevice("dev-gone", key(7), "Gone"); err != nil {
		t.Fatal(err)
	}
	it := item("remote-1", 100)
	it.OriginKind = "remote_device"
	it.DeviceID = "dev-gone"
	it.SearchReady = true
	it.SearchDocs = []SearchDocument{{Text: "needle", Folded: "needle", Kind: "text"}}
	if _, _, err := s.InsertHistory(it); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeDevice("dev-gone", 1); err != nil {
		t.Fatal(err)
	}
	live, err := s.Devices()
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 0 {
		t.Fatalf("revoked device still listed: %+v", live)
	}

	hits, _, _, _, err := s.SearchHistory(context.Background(), SearchRead{
		Filter: SearchFilter{
			Terms:   []string{"needle"},
			Sources: []SearchSource{{Kind: "remote_device"}, {Kind: "external"}},
		},
		Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Item.ID != "remote-1" {
		t.Fatalf("remote_device search hits = %+v, want remote-1", hits)
	}
}
