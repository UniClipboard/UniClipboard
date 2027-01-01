package store

import (
	"slices"
	"testing"
)

func TestSearchRemoteOriginsMatchListAfterRevocation(t *testing.T) {
	db, _ := openTemp(t)
	if _, err := db.AddDevice("dev-gone", key(7), "Gone"); err != nil {
		t.Fatal(err)
	}
	remote := item("remote-1", 100)
	remote.OriginKind = "remote_device"
	remote.DeviceID = "dev-gone"
	external := item("channel-1", 200)
	external.OriginKind = "external"
	external.PluginID = "test.channel"
	for _, record := range []HistoryItem{remote, external, item("local-1", 300)} {
		record.SearchReady = true
		record.SearchDocs = []SearchDocument{{Text: "needle", Folded: "needle", Kind: "text"}}
		if _, _, err := db.InsertHistory(record); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.RevokeDevice("dev-gone", 1); err != nil {
		t.Fatal(err)
	}
	if live, err := db.Devices(); err != nil || len(live) != 0 {
		t.Fatalf("expected no paired devices, got %d, err %v", len(live), err)
	}

	listed, _, _, err := db.ListHistory(HistoryQuery{
		Filter: HistoryFilter{OriginKinds: []string{"remote_device", "external"}},
		Limit:  10,
	})
	if err != nil {
		t.Fatal(err)
	}
	hits, _, _, _, err := db.SearchHistory(t.Context(), SearchRead{
		Filter: SearchFilter{
			Terms:   []string{"needle"},
			Sources: []SearchSource{{Kind: "remote_device"}, {Kind: "external"}},
		},
		Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	var listIDs, hitIDs []string
	for _, record := range listed {
		listIDs = append(listIDs, record.ID)
	}
	for _, hit := range hits {
		hitIDs = append(hitIDs, hit.Item.ID)
	}
	slices.Sort(listIDs)
	slices.Sort(hitIDs)
	if !slices.Equal(listIDs, []string{external.ID, remote.ID}) || !slices.Equal(hitIDs, listIDs) {
		t.Fatalf("list IDs %v, search IDs %v, want only channel and revoked device", listIDs, hitIDs)
	}
}
