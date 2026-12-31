package store

import (
	"fmt"
	"slices"
	"testing"
)

func imageItem(id, source string, when int64) HistoryItem {
	it := item(id, when)
	it.Kind, it.OriginKind = "image", source
	it.ImageWidth, it.ImageHeight = 64, 48
	it.Parts[0].MIME = "image/png"
	it.SearchReady = true
	it.ContentKey = []byte(id)
	return it
}

func TestImageGroups(t *testing.T) {
	s, path := openTemp(t)
	add := func(it HistoryItem) int64 {
		t.Helper()
		seq, _, err := s.InsertHistory(it)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	old := item("old", 1)
	old.SearchReady = true
	add(old)
	a := imageItem("a", "remote_device", 100)
	a.DeviceID = "a"
	a.SearchDocs = []SearchDocument{{Kind: "filename", Text: "alpha", Folded: "alpha", Extension: "jpg"}}
	a.Tags = []string{"first"}
	anchor := add(a)
	b := imageItem("b", "local_system", 3098)
	b.Seq = add(b)
	b.LastSeenMs = 3099
	add(b)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	add(imageItem("c", "external", 3100))
	page := func(q HistoryQuery, want ...string) []HistoryItem {
		t.Helper()
		q.Limit = 10
		items, _, _, err := s.ListHistory(q)
		var ids []string
		for _, it := range items {
			ids = append(ids, it.ID)
		}
		if err != nil || !slices.Equal(ids, want) {
			t.Fatalf("list %v, want %v (%v)", ids, want, err)
		}
		return items
	}
	rows := page(HistoryQuery{}, "c", "b", "old")
	page(HistoryQuery{After: rows[1].Seq, AfterTime: rows[1].OrderMs}, "old")
	page(HistoryQuery{Upper: anchor}, "a", "old")
	page(HistoryQuery{Filter: HistoryFilter{Tags: []string{"first"}}}, "a")
	filters := []SearchFilter{{}, {Terms: []string{"alpha"}}, {Extensions: []string{"jpg"}}}
	counts, _, err := s.CountHistorySearches(t.Context(), filters, 3100)
	if err != nil || !slices.Equal(counts, []uint64{3, 1, 1}) {
		t.Fatalf("counts %v (%v)", counts, err)
	}
	hits, _, _, _, err := s.SearchHistory(t.Context(), SearchRead{Filter: filters[1], Limit: 5})
	if err != nil || len(hits) != 1 || hits[0].Item.ID != "a" {
		t.Fatalf("filtered search hits %d (%v)", len(hits), err)
	}
	if _, _, err := s.DeleteHistory("b", 0); err != nil {
		t.Fatal(err)
	}
	page(HistoryQuery{}, "c", "a", "old")
}

func TestImageGroupConditions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*HistoryItem, *HistoryItem)
		want   int
	}{
		{"inside", func(a, b *HistoryItem) { b.CreatedMs = 3000 }, 1},
		{"boundary", func(a, b *HistoryItem) { b.CreatedMs = 3001 }, 2},
		{"clock-reversal", func(a, b *HistoryItem) { b.CreatedMs = 0 }, 2},
		{"same-local", func(a, b *HistoryItem) { b.OriginKind = "explicit" }, 2},
		{"same-channel", func(a, b *HistoryItem) { a.OriginKind = "external"; a.ImageChannel = "x"; b.ImageChannel = "x" }, 2},
		{"other-channel", func(a, b *HistoryItem) { a.OriginKind = "external"; a.ImageChannel = "x"; b.ImageChannel = "y" }, 1},
		{"device", func(a, b *HistoryItem) {
			a.OriginKind = "remote_device"
			a.DeviceID = "x"
			b.OriginKind = a.OriginKind
			b.DeviceID = "y"
		}, 1},
		{"action", func(a, b *HistoryItem) { a.OriginKind = "action" }, 2},
		{"missing", func(a, b *HistoryItem) { a.ImageWidth = 0; b.ImageWidth = 0 }, 2},
		{"width", func(a, b *HistoryItem) { a.ImageWidth++ }, 2},
		{"height", func(a, b *HistoryItem) { a.ImageHeight++ }, 2},
		{"size", func(a, b *HistoryItem) { a.TotalBytes++ }, 2},
		{"expired", func(a, b *HistoryItem) { a.ExpiresMs = 2 }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := openTemp(t)
			a, b := imageItem("a", "local_system", 1), imageItem("b", "external", 2)
			tc.change(&a, &b)
			for _, it := range []HistoryItem{a, b} {
				if _, _, err := s.InsertHistory(it); err != nil {
					t.Fatal(err)
				}
			}
			items, _, _, err := s.ListHistory(HistoryQuery{Limit: 5})
			if err != nil || len(items) != tc.want {
				t.Fatalf("visible %d want %d (%v)", len(items), tc.want, err)
			}
		})
	}
}

func BenchmarkImageGroups(b *testing.B) {
	s, err := Open(b.TempDir() + "/history.db")
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for i := range 1000 {
		origin := "local_system"
		if i%2 != 0 {
			origin = "external"
		}
		it := imageItem(fmt.Sprint(i), origin, int64(i/2*4000+1))
		if _, _, err := s.InsertHistory(it); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("list", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			page, _, _, err := s.ListHistory(HistoryQuery{Limit: 50})
			if err != nil || len(page) < 50 {
				b.Fatal("missing page")
			}
		}
	})
	b.Run("count", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			n, _, err := s.CountHistorySearches(b.Context(), []SearchFilter{{}}, 2100000)
			if err != nil || len(n) != 1 || n[0] != 500 {
				b.Fatal("missing groups")
			}
		}
	})
}

func TestImageGroupRepeatChangesSource(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		t.Run(fmt.Sprint(grouped), func(t *testing.T) {
			s, _ := openTemp(t)
			defer func() { _ = s.Close() }()
			add := func(it HistoryItem) int64 {
				seq, _, err := s.InsertHistory(it)
				if err != nil {
					t.Fatal(err)
				}
				return seq
			}
			x := imageItem("x", "remote_device", 100)
			x.DeviceID = "peer"
			x.Seq = add(x)
			if grouped {
				add(imageItem("y", "local_system", 150))
			}
			x.OriginKind, x.DeviceID, x.LastSeenMs = "explicit", "", 200
			add(x)
			if !grouped {
				add(imageItem("y", "local_system", 300))
			}
			items, _, _, err := s.ListHistory(HistoryQuery{Limit: 5})
			if err != nil || len(items) != 2 {
				t.Fatalf("local originals visible: %d, %v", len(items), err)
			}
			var source string
			var first int64
			err = s.db.QueryRow("SELECT source,first_ms FROM history_images WHERE item_seq=?", x.Seq).Scan(&source, &first)
			if err != nil || source != "local" || first != 100 {
				t.Fatalf("source=%q first=%d err=%v", source, first, err)
			}
		})
	}
}
