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
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	win "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
	panelui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/panel"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Failure inventory: the standalone process links a renderer, drops filters,
// reads a second time, loses the selected ID, or needs a service to paint.
type historyObservation struct {
	criteria desktopmodel.HistoryCriteria
	ids      []string
	selected string
}

func observeHistory(d *viewState) historyObservation {
	c := d.live.Browse.Filters().HistoryCriteria
	c.Types, c.Tags, c.Sources = slices.Clone(c.Types), slices.Clone(c.Tags), slices.Clone(c.Sources)
	obs := historyObservation{criteria: c, selected: d.live.Browse.Selected}
	for _, row := range d.live.Browse.Rows {
		obs.ids = append(obs.ids, row.ID)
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
	clicks, panelClicks := 0, 0
	var mainRedraws, panelRedraws []redrawCounts
	for i, page := range result.Pages {
		want := observations[i]
		var ids []string
		for _, row := range page.Rows {
			ids = append(ids, row.ID)
		}
		if !reflect.DeepEqual(page.Criteria, want.criteria) || !slices.Equal(ids, want.ids) || page.Selected != want.selected || page.HasMore || !page.Connected || (len(ids) > 0 && page.Selected == "") {
			t.Fatalf("application and main window diverged at edit %d (main %d, standalone %d)", i, len(want.ids), len(ids))
		}
		n, mainCounts := replayHistoryList(t, page)
		clicks += n
		mainRedraws = append(mainRedraws, mainCounts...)
		clicked, counts := replayPanelList(t, page)
		panelClicks += clicked
		panelRedraws = append(panelRedraws, counts...)
	}
	receipt["history_driver_content_reads"] = result.ContentReads
	receipt["independent_window_reads"] = result.IndependentReads
	receipt["history_driver_result_reads"] = result.Reads
	receipt["history_driver_replacement_reads"] = result.ReplacementReads
	if clicks == 0 || panelClicks == 0 {
		t.Fatal("no offline list with a second selectable row")
	}
	receipt["offline_selections"] = clicks
	receipt["offline_main_redraws"] = mainRedraws
	receipt["offline_panel_selections"] = panelClicks
	receipt["offline_panel_pages"] = len(result.Pages)
	receipt["offline_panel_redraws"] = panelRedraws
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

func (a *replayActions) Select(id string) {
	a.Browser.Select(id)
	a.selected = append(a.selected, id)
}
func (a *replayActions) Browse(desktopmodel.HistoryCriteria, history.Direction, func() history.Output) {
	a.queries++
}

func replayHistoryList(t *testing.T, page desktopmodel.HistoryPage) (int, []redrawCounts) {
	t.Helper()
	d := fixtureView(&viewState{})
	d.live.Browse.Language, d.live.Browse.Layout = "zh-CN", "list"
	defer d.live.Events.Close()
	for _, row := range page.Rows {
		d.live.Browse.Rows = append(d.live.Browse.Rows, browse.ProjectRow(row))
	}
	d.history.Select(page.Selected)
	h := d.live.Browse.History
	actions := &replayActions{Browser: h, Completions: h, Edits: h}
	d.live.Browse.History = actions
	k := desktopkit.Kit{}
	var counts []redrawCounts
	var want []string
	selected := page.Selected
	render := func(lang string) {
		d.live.Browse.Language = lang
		view := ui.NewTester(func() {
			k.Apply()
			d.history.List(k, d.live.Browse.Rows, 0)
		}, 960, 640)
		defer view.Close()
		before := redrawCounts{QueriesBefore: actions.queries, SelectionsBefore: len(actions.selected)}
		for _, width := range []float32{960, 720} {
			view.Resize(width, 640)
			view.Frame()
			view.Frame()
			if fixtureSession(d.live).Client != nil || d.live.Browse.Selected != selected || selected != "" && !d.live.Browse.Viewport().Single {
				t.Fatal("disconnected list lost the supplied selection")
			}
			for _, row := range d.live.Browse.Rows {
				title, _ := d.history.RowText(row)
				if node, ok := view.AccessByRole(ui.RoleListItem, title); !ok || node.Selected != (row.ID == selected) {
					t.Fatal("software list omitted a supplied search row")
				}
			}
			if actions.queries != 0 || !slices.Equal(actions.selected, want) {
				t.Fatal("mount, language change or layout emitted a history action")
			}
		}
		before.QueriesAfter, before.SelectionsAfter = actions.queries, len(actions.selected)
		counts = append(counts, before)
		if lang == "zh-CN" && len(d.live.Browse.Rows) > 1 {
			for _, row := range d.live.Browse.Rows {
				if row.ID == selected {
					continue
				}
				title, _ := d.history.RowText(row)
				item, ok := view.AccessByRole(ui.RoleListItem, title)
				if !ok || item.Selected {
					continue
				}
				view.ClickAt(item.Bounds.Center())
				view.Frame()
				selected = row.ID
				want = append(want, selected)
				if !slices.Equal(actions.selected, want) || actions.queries != 0 || d.live.Browse.Selected != selected {
					t.Fatal("one list click must emit one selection and no result query")
				}
				break
			}
		}
	}
	render("zh-CN")
	render("en")
	return len(want), counts
}

// Count calls at the model boundary. A panel tick can reconcile a selection.
// A plain frame or a resize must not produce another reconciliation.
type redrawCounts struct {
	QueriesBefore, QueriesAfter, SelectionsBefore, SelectionsAfter int
}

func replayPanelList(t *testing.T, page desktopmodel.HistoryPage) (int, []redrawCounts) {
	t.Helper()
	session := win.NewPanel(t.Context(), nil, config.State{}, history.Originals{})
	defer session.Events.Close()
	h := session.History
	h.Select(page.Selected)
	actions := &replayActions{Browser: h, Completions: h, Edits: h}
	session.History = actions
	// No observer or service is started for disconnected replay.
	d := opening.New(session.Browser)
	p := panelui.NewView(d, session.Queue, "light", nil)
	batch := make([]browse.Entry, len(page.Rows))
	for i, row := range page.Rows {
		batch[i] = browse.ProjectRow(row)
	}
	d.Browse.ApplyPage(page, batch)
	selected := page.Selected
	clicked := 0
	var counts []redrawCounts
	for _, lang := range []string{"zh-CN", "en"} {
		state := config.State{Revision: lang}
		state.Config.Desktop.Language = lang
		session.Events.(*win.Session).Settings.Observe(state)
		view := ui.NewTester(p.Draw, 380, 366)
		view.Frame()
		view.Frame()
		if len(d.Browse.Rows) != len(page.Rows) || h.ActiveID() != selected || (len(d.Browse.Rows) > 0 && (p.ActiveIndex() < 0 || p.ActiveIndex() >= len(d.Browse.Rows) || d.Browse.Rows[p.ActiveIndex()].ID != selected)) {
			t.Fatal("disconnected panel lost its rows or cursor")
		}
		for i, row := range d.Browse.Rows {
			if row.ID != page.Rows[i].ID {
				t.Fatal("panel changed the supplied history order")
			}

		}
		before := redrawCounts{QueriesBefore: actions.queries, SelectionsBefore: len(actions.selected)}
		view.Frame()
		view.Resize(410, 390)
		view.Frame()
		view.Frame()
		before.QueriesAfter, before.SelectionsAfter = actions.queries, len(actions.selected)
		if before.QueriesBefore != before.QueriesAfter || before.SelectionsBefore != before.SelectionsAfter || d.Browse.Details.Pending() != 0 {
			t.Fatalf("panel redraw repeated work: %+v", before)
		}
		counts = append(counts, before)
		// Match by position as well as label. Two rows can have the same title.
		var bounds []ui.Rect
		prefix := d.Browse.Tr("历史：")
		for _, item := range view.AccessAll() {
			if item.Role != ui.RoleButton || !strings.HasPrefix(item.Name, prefix) {
				continue
			}
			i := len(bounds)
			if i >= len(d.Browse.Rows) || item.Name != prefix+d.Browse.EntryTitle(d.Browse.Rows[i]) {
				t.Fatal("disconnected panel changed a row label or order")
			}
			bounds = append(bounds, item.Bounds)
		}
		if len(bounds) != len(d.Browse.Rows) {
			t.Fatalf("panel painted %d of %d rows", len(bounds), len(d.Browse.Rows))
		}
		if lang == "zh-CN" && len(d.Browse.Rows) > 1 {
			for i, row := range d.Browse.Rows {
				if i == p.ActiveIndex() {
					continue
				}
				if bounds[i].W <= 0 || bounds[i].H < 16 {
					continue
				}
				selected = row.ID
				view.ClickAt(bounds[i].Center())
				view.Frame()
				view.Frame()
				showing, pending, due := p.Preview()
				if h.ActiveID() != row.ID || p.ActiveIndex() != i || showing != "" || pending != selected || due.IsZero() {
					t.Fatal("panel click lost the cursor or skipped the preview delay")
				}
				clicked++
				break
			}
		}
		view.Close()
	}
	return clicked, counts
}
