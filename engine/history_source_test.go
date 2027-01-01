package engine

import (
	"slices"
	"testing"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/store"
)

func TestSearchHistoryRemoteDevice(t *testing.T) {
	n := newContentNode(t, nil)
	allowPeer(n.e, "phone")
	allowPeer(n.e, "tablet")
	start(t, n)

	// All origins contain the same keyword. Only the persisted origin and
	// device ID should distinguish them, even after the peer is unpaired.
	for _, item := range []store.HistoryItem{
		{ID: "local", OriginKind: "local_system"},
		{ID: "handoff", OriginKind: "apple_handoff"},
		{ID: "imported", OriginKind: "migration"},
		{ID: "channel", OriginKind: "external", PluginID: "test.channel"},
		{ID: "first", OriginKind: "remote_device", DeviceID: "phone"},
		{ID: "second", OriginKind: "remote_device", DeviceID: "tablet"},
	} {
		item.Kind = "text"
		item.SearchReady = true
		item.SearchDocs = []store.SearchDocument{{Text: "needle", Folded: "needle"}}
		if _, _, err := n.e.st.InsertHistory(item); err != nil {
			t.Fatal(err)
		}
	}

	unpair := func(id string) {
		t.Helper()
		d, err := n.e.GetDevice(bg, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := n.e.UnpairDevice(bg, api.UnpairDeviceRequest{ID: id, ExpectedRevision: d.Revision}); err != nil {
			t.Fatal(err)
		}
	}
	unpair("phone")
	if ds, err := n.e.ListDevices(bg); err != nil || len(ds) != 1 || ds[0].ID != "tablet" {
		t.Fatalf("expected only the tablet to remain paired: %v", err)
	}

	remote := api.HistorySearchSource{Kind: "remote_device"}
	external := api.HistorySearchSource{Kind: "external"}
	phone := api.HistorySearchSource{Kind: "device", DeviceID: "phone"}
	check := func(t *testing.T) {
		var queries []api.HistorySearchQuery
		var counts []uint64
		for _, tc := range []struct {
			sources []api.HistorySearchSource
			want    []api.HistoryID
		}{
			{[]api.HistorySearchSource{{Kind: "apple_handoff"}}, []api.HistoryID{"handoff"}},
			{[]api.HistorySearchSource{{Kind: "local"}}, []api.HistoryID{"local"}},
			{[]api.HistorySearchSource{remote}, []api.HistoryID{"second", "first"}},
			{[]api.HistorySearchSource{remote, external}, []api.HistoryID{"second", "first", "channel"}},
			{[]api.HistorySearchSource{phone}, []api.HistoryID{"first"}},
			{[]api.HistorySearchSource{remote, phone}, []api.HistoryID{"second", "first"}},
		} {
			q := api.HistorySearchQuery{TextTerms: []string{"needle"}, Sources: tc.sources}
			if got := searchHitIDs(t, n.e, q); !slices.Equal(got, tc.want) {
				t.Errorf("sources %v: got %v, want %v", tc.sources, got, tc.want)
			}
			queries = append(queries, q)
			counts = append(counts, uint64(len(tc.want)))
		}
		got, err := n.e.CountHistorySearches(bg, api.HistorySearchCountsRequest{Queries: queries})
		if err != nil || !slices.Equal(got.Counts, counts) {
			t.Errorf("counts = %v, %v, want %v", got.Counts, err, counts)
		}
	}
	t.Run("paired and revoked", check)
	unpair("tablet")
	if ds, err := n.e.ListDevices(bg); err != nil || len(ds) != 0 {
		t.Fatalf("expected an empty device list: %v", err)
	}
	t.Run("no current devices", check)
}

func TestSearchHistoryRejectsInvalidDeviceSources(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	for _, source := range []api.HistorySearchSource{
		{Kind: "remote_device", DeviceID: "phone"},
		{Kind: "device"},
		{Kind: "remote"},
		{},
	} {
		q := api.HistorySearchQuery{Sources: []api.HistorySearchSource{source}}
		if _, err := n.e.SearchHistory(bg, api.HistorySearchRequest{Query: q}); code(err) != api.CodeInvalidArgument {
			t.Errorf("search with %v: got %v, want invalid_argument", source, err)
		}
		req := api.HistorySearchCountsRequest{Queries: []api.HistorySearchQuery{{}, q}}
		if _, err := n.e.CountHistorySearches(bg, req); code(err) != api.CodeInvalidArgument {
			t.Errorf("counts with %v: got %v, want invalid_argument", source, err)
		}
	}
}
