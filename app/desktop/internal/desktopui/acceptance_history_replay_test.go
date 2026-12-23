package desktopui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

// Failure inventory: the standalone process links a renderer, drops filters,
// reads a second time, loses the selected ID, or needs a service to paint.
type historyObservation struct {
	criteria desktopmodel.HistoryCriteria
	ids      []string
	selected string
}

func observeHistory(d *viewState) historyObservation {
	c := d.searchSnapshot().HistoryCriteria
	c.Types, c.Tags, c.Sources = slices.Clone(c.Types), slices.Clone(c.Tags), slices.Clone(c.Sources)
	obs := historyObservation{criteria: c, selected: d.selected}
	for _, row := range d.entries {
		obs.ids = append(obs.ids, row.id)
	}
	return obs
}

func replayHistorySearch(ctx context.Context, t *testing.T, root, private, home string, observations []historyObservation, receipt map[string]any) {
	t.Helper()
	exe := filepath.Join(private, "historydriver")
	build := exec.CommandContext(ctx, "go", "build", "-race", "-tags", "unic_split", "-o", exe, "./app/desktop/e2e/historydriver")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build history driver: %v\n%s", err, out)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	receipt["history_driver_sha256"] = fmt.Sprintf("%x", sha256.Sum256(binary))
	var edits []desktopmodel.HistoryCriteria
	for _, obs := range observations {
		edits = append(edits, obs.criteria)
	}
	data, err := json.Marshal(edits)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, filepath.Join(home, "unic.sock"))
	cmd.Stdin = bytes.NewReader(data)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("history driver: %v\n%s", err, stderr.String())
	}
	var result struct {
		Pages                                                   []desktopmodel.HistoryPage
		Reads, ReplacementReads, IndependentReads, ContentReads int64
	}
	if err := json.Unmarshal(out, &result); err != nil || len(result.Pages) != len(observations) || result.Reads != int64(len(observations)) || result.ReplacementReads != 2 || result.IndependentReads != 4 || result.ContentReads != 2 {
		t.Fatalf("incomplete standalone history replay: %v", err)
	}
	for i, page := range result.Pages {
		want := observations[i]
		var ids []string
		for _, row := range page.Rows {
			ids = append(ids, row.ID)
		}
		if !reflect.DeepEqual(page.Criteria, want.criteria) || !slices.Equal(ids, want.ids) || page.Selected != want.selected || page.HasMore || !page.Connected || (len(ids) > 0 && page.Selected == "") {
			t.Fatalf("application and main window diverged at edit %d (main %d, standalone %d)", i, len(want.ids), len(ids))
		}
		replayHistoryList(t, page)
	}
	receipt["history_driver_content_reads"] = result.ContentReads
	receipt["independent_window_reads"] = result.IndependentReads
	receipt["history_driver_result_reads"] = result.Reads
	receipt["history_driver_replacement_reads"] = result.ReplacementReads
	receipt["offline_list_pages"] = len(result.Pages)
	receipt["renderer"] = true
}

func replayHistoryList(t *testing.T, page desktopmodel.HistoryPage) {
	t.Helper()
	d := &viewState{layout: "list", language: "zh-CN", live: &liveState{}}
	for _, row := range page.Rows {
		d.entries = append(d.entries, projectHistoryRow(row))
	}
	d.selectEntry(page.Selected)
	k := desktopkit.Kit{}
	view := ui.NewTester(func() {
		k.Apply()
		d.historyList(k, d.entries)
	}, 960, 640)
	defer view.Close()
	for _, width := range []float32{960, 720} {
		view.Resize(width, 640)
		view.Frame()
		if d.live.client != nil || d.selected != page.Selected || (page.Selected != "" && !d.list.Has(page.Selected)) {
			t.Fatal("disconnected list lost the supplied selection")
		}
		for _, row := range d.entries {
			title, _ := d.historyRowText(row)
			if _, ok := view.AccessByRole(ui.RoleListItem, title); !ok {
				t.Fatal("software list omitted a supplied search row")
			}
		}
	}
}
