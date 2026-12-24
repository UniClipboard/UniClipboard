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
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	api "github.com/uniclipboard/unic/internal/localapi"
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

func buildHistoryDriver(ctx context.Context, t *testing.T, root, private string, receipt map[string]any) string {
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
	return exe
}

// An approved peer is the only possible target. Hold sync paused and observe
// the original row through both the real service and the window-free driver.
func replayPausedSend(ctx context.Context, t *testing.T, root, private string, client *api.Client, historyID, peerID string, receipt map[string]any) {
	t.Helper()
	exe := buildHistoryDriver(ctx, t, root, private, receipt)
	ids := func() []string {
		page, err := client.QueryHistory(ctx, api.HistoryQuery{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		return ids
	}
	before := ids()
	data, err := json.Marshal(struct{ HistoryID, PeerID string }{historyID, peerID})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, client.Path, "delivery")
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("headless delivery: %v\n%s", err, out)
	}
	var result struct{ PausedSubmissions int }
	if json.Unmarshal(out, &result) != nil || result.PausedSubmissions != 1 || !slices.Contains(before, historyID) || !slices.Equal(before, ids()) {
		t.Fatal("headless delivery changed history or lost the paused submission")
	}
	receipt["headless_paused_submissions"] = result.PausedSubmissions
}
func replayHistorySearch(ctx context.Context, t *testing.T, root, private, home string, observations []historyObservation, receipt map[string]any) {
	t.Helper()
	exe := buildHistoryDriver(ctx, t, root, private, receipt)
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
		OwnerPages                                              int
		Pages                                                   []desktopmodel.HistoryPage
		Reads, ReplacementReads, IndependentReads, ContentReads int64
	}
	if err := json.Unmarshal(out, &result); err != nil || result.OwnerPages != 2 || len(result.Pages) != len(observations) || result.Reads != int64(len(observations)) || result.ReplacementReads != 2 || result.IndependentReads != 4 || result.ContentReads != 2 {
		t.Fatalf("incomplete standalone history replay: %v", err)
	}
	clicks := 0
	for i, page := range result.Pages {
		want := observations[i]
		var ids []string
		for _, row := range page.Rows {
			ids = append(ids, row.ID)
		}
		if !reflect.DeepEqual(page.Criteria, want.criteria) || !slices.Equal(ids, want.ids) || page.Selected != want.selected || page.HasMore || !page.Connected || (len(ids) > 0 && page.Selected == "") {
			t.Fatalf("application and main window diverged at edit %d (main %d, standalone %d)", i, len(want.ids), len(ids))
		}
		clicks += replayHistoryList(t, page)
	}
	receipt["history_driver_content_reads"] = result.ContentReads
	receipt["independent_window_reads"] = result.IndependentReads
	receipt["history_driver_result_reads"] = result.Reads
	receipt["history_driver_replacement_reads"] = result.ReplacementReads
	if clicks == 0 {
		t.Fatal("no offline list with a second selectable row")
	}
	receipt["offline_selections"] = clicks
	receipt["owner_pages"] = result.OwnerPages
	receipt["owner_conflict_reconciled"] = true
	receipt["offline_list_pages"] = len(result.Pages)
	receipt["renderer"] = true
}

// Record semantic actions at the view boundary. Keep the actual production
// list, pointer dispatch and scrolling. No service, file or clipboard is bound.
type replayActions struct {
	history.Browser
	history.Completions
	history.Edits
	selected []string
	queries  int
}

func (a *replayActions) Select(id string) { a.selected = append(a.selected, id) }
func (a *replayActions) Browse(desktopmodel.HistoryCriteria, history.Direction, func() history.Output) {
	a.queries++
}

func replayHistoryList(t *testing.T, page desktopmodel.HistoryPage) int {
	t.Helper()
	d := fixtureView(&viewState{layout: "list", language: "zh-CN", live: fixtureBinding(&fixtureOptions{})})
	defer d.live.Events.Close()
	for _, row := range page.Rows {
		d.entries = append(d.entries, projectHistoryRow(row))
	}
	d.selectEntry(page.Selected)
	h := d.live.History
	actions := &replayActions{Browser: h, Completions: h, Edits: h}
	d.live.History = actions
	k := desktopkit.Kit{}
	var want []string
	selected := page.Selected
	render := func(lang string) {
		d.language = lang
		view := ui.NewTester(func() {
			k.Apply()
			d.historyList(k, d.entries)
		}, 960, 640)
		defer view.Close()
		for _, width := range []float32{960, 720} {
			view.Resize(width, 640)
			view.Frame()
			view.Frame()
			if fixtureSession(d.live).Client != nil || d.selected != selected || (selected != "" && !d.list.Has(selected)) {
				t.Fatal("disconnected list lost the supplied selection")
			}
			for _, row := range d.entries {
				title, _ := d.historyRowText(row)
				if _, ok := view.AccessByRole(ui.RoleListItem, title); !ok {
					t.Fatal("software list omitted a supplied search row")
				}
			}
			if actions.queries != 0 || !slices.Equal(actions.selected, want) {
				t.Fatal("mount, language change or layout emitted a history action")
			}
		}
		if lang == "zh-CN" && len(d.entries) > 1 {
			for _, row := range d.entries {
				if row.id == selected {
					continue
				}
				title, _ := d.historyRowText(row)
				item, ok := view.AccessByRole(ui.RoleListItem, title)
				if !ok || item.Selected {
					continue
				}
				view.ClickAt(item.Bounds.Center())
				view.Frame()
				selected = row.id
				want = append(want, selected)
				if !slices.Equal(actions.selected, want) || actions.queries != 0 || d.selected != selected {
					t.Fatal("one list click must emit one selection and no result query")
				}
				break
			}
		}
	}
	render("zh-CN")
	render("en")
	return len(want)
}
