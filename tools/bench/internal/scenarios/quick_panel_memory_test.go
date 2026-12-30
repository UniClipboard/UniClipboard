package scenarios

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/report"
)

func TestQuickPanelSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "quick-panel-7.runtime.jsonl")
	const stale = `{"role":"quick-panel","pid":7,"utc_millis":1,"cache":{"live_bitmaps":0,"view_alive":false}}`
	const fresh = `{"role":"quick-panel","pid":7,"utc_millis":3,"cache":{"live_bitmaps":1,"view_alive":false}}`
	const later = `{"role":"quick-panel","pid":7,"utc_millis":4,"cache":{"live_bitmaps":0,"view_alive":false}}`
	for _, tc := range []struct {
		row   string
		valid bool
	}{
		{fresh, true},
		{strings.Replace(fresh, `"live_bitmaps":1,`, "", 1), false},
		{strings.Replace(fresh, `"pid":7`, `"pid":9`, 1), false},
		{strings.Replace(fresh, `"live_bitmaps":1`, `"live_bitmaps":-1`, 1), false},
	} {
		if err := os.WriteFile(path, []byte(strings.Join([]string{stale, tc.row, later, ""}, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		row, err := panelSnapshot(context.Background(), dir, 7, time.UnixMilli(2))
		if (err == nil) != tc.valid || tc.valid && *row.Cache.LiveBitmaps != 1 {
			t.Fatalf("row %s: %+v %v", tc.row, row, err)
		}
	}
}

func TestQuickPanelMetrics(t *testing.T) {
	var r panelReceipt
	for i := range 11 {
		hidden := uint64(36 << 20)
		if i >= 9 {
			hidden = 39 << 20
		}
		var row probeRuntimeRow
		if err := json.Unmarshal([]byte(`{"cache":{"view_alive":false,"live_bitmaps":0}}`), &row); err != nil {
			t.Fatal(err)
		}
		if i == 3 {
			*row.Cache.LiveBitmaps = 1
		}
		r.Cycles = append(r.Cycles, panelCycle{Hidden: row})
		r.Windows = append(r.Windows, panelWindow{HiddenBytes: []uint64{hidden, hidden, hidden, 1, 55 << 20}, OpenBytes: []uint64{1, 52 << 20, 52 << 20, 52 << 20, 55 << 20}})
	}
	r.ProductionPID = 1
	r.Reopens = append(r.Reopens, 150, 85)
	for range 23 {
		r.Reopens = append(r.Reopens, 55)
	}
	metrics, err := r.metrics()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"first_hidden_bytes": 36 << 20, "warm_hidden_bytes": 39 << 20, "hidden_growth_bytes": 3 << 20, "open_bytes": 52 << 20, "hidden_live_bitmaps": 1, "hotkey_to_visible_p95_ms": 85}
	for _, m := range metrics {
		if m.Value != want[m.Name] {
			t.Errorf("%s = %g", m.Name, m.Value)
		}
		delete(want, m.Name)
	}
	if len(want) > 0 {
		t.Fatalf("missing %v", want)
	}
	r.Reopens = r.Reopens[1:]
	if partial, err := r.metrics(); err == nil || len(partial) != 5 {
		t.Errorf("short timing run should fail and preserve memory observations, got %v, %v", partial, err)
	}
	r.Reopens = append(r.Reopens, 70)
	r.Cycles = r.Cycles[:10]
	if _, err := r.metrics(); err == nil {
		t.Error("accepted ten cycles without the initial open")
	}
}

func TestPanelPatternRequiresContent(t *testing.T) {
	background, blank, content := make([]byte, 600), make([]byte, 600), make([]byte, 600)
	for i := range blank {
		blank[i], content[i] = 220, 220
		if i%5 == 0 {
			content[i] = 30
		}
	}
	if _, err := makePanelPattern(blank, background); err == nil {
		t.Fatal("accepted empty reference")
	}
	if _, err := makePanelPattern(content, content); err == nil {
		t.Fatal("accepted visible content before the key")
	}
	p, err := makePanelPattern(content, background)
	if err != nil || !p.matches(content) || p.matches(blank) || p.matches(background) {
		t.Fatalf("frame match failed: %v", err)
	}
}

func TestPanelMemoryCatalog(t *testing.T) {
	for _, w := range Catalog() {
		if w.ID == report.QuickPanelMemory {
			if !w.Fixed() || w.Default || w.Arch != "amd64" || len(w.Platforms) != 1 || w.Platforms[0] != "windows" || w.Track != "both" {
				t.Fatalf("%+v", w)
			}
			return
		}
	}
	t.Fatal("missing Quick Panel gate")
}
