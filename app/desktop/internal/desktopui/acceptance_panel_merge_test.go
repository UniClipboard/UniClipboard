package desktopui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	win "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	panelui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/panelhost"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/diagnostics"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// The test records every platform and clipboard handoff. No OS clipboard
// operation or event-loop dispatcher is installed in this software window.
type mergeTargets struct {
	pasteErr error
	pasted   []uintptr
}

func (*mergeTargets) Capture() (quickpanel.Target, error)   { return quickpanel.Target{}, nil }
func (*mergeTargets) Check(quickpanel.Target) error         { return nil }
func (*mergeTargets) Activate(quickpanel.Target) error      { return nil }
func (*mergeTargets) Ready(quickpanel.Target) (bool, error) { return true, nil }
func (*mergeTargets) OwnsForeground() bool                  { return true }
func (p *mergeTargets) Paste(target quickpanel.Target) error {
	p.pasted = append(p.pasted, target.ID)
	return p.pasteErr
}

type mergeClipboard struct {
	mu           sync.Mutex
	applied      []string
	appliedLocal []bool
}

func (c *mergeClipboard) Matches(string) bool { return true }
func (c *mergeClipboard) Apply(_ context.Context, _ *api.Client, id string, _ bool) (string, error) {
	return c.record(id, false)
}
func (c *mergeClipboard) ApplyLocalOnly(_ context.Context, _ *api.Client, id string, _ bool) (string, error) {
	return c.record(id, true)
}
func (c *mergeClipboard) record(id string, local bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.applied = append(c.applied, id)
	c.appliedLocal = append(c.appliedLocal, local)
	return "m-" + id, nil
}

type mergeHost struct {
	*panelhost.Host
	session window.Panel
	board   *mergeClipboard
	system  panelmodel.System
}

func (h *mergeHost) NewSession() window.Panel {
	h.session = h.Host.NewSession()
	return h.session
}

func (h *mergeHost) Controller(ctx context.Context, visible func(bool), changed func(), telemetry func(diagnostics.QuickPanelSample)) panelmodel.System {
	s := h.session.Events.(*win.Session)
	h.system = quickpanel.New(quickpanel.Options{Context: ctx, Client: s.Client, Platform: h.Host, Clipboard: h.board, Dispatch: s.Post,
		Visible: visible, Changed: changed, Telemetry: telemetry})
	return h.system
}

// Failure cases include an automatic retry, reuse of a previous target, a
// duplicate history row or a remote submission. The service runs in a private profile.
func checkPanelMergeRecovery(ctx context.Context, t *testing.T, client *api.Client) {
	t.Helper()
	ids := make([]string, 0, 2)
	for _, label := range []string{"first", "second"} {
		result, err := client.Submit(ctx, api.SubmitInput{
			RequestID: "recovery-" + label, LocalOnly: true, SuppressCue: true,
			Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: "text/plain", Data: []byte("recovery " + label)}}},
		})
		if err != nil || result.HistoryID == "" {
			t.Fatal("could not seed recovery rows", err)
		}
		ids = append(ids, string(result.HistoryID))
	}
	rows := func() []string {
		page, err := client.QueryHistory(ctx, api.HistoryQuery{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		var found []string
		for _, it := range page.Items {
			found = append(found, it.ID)
		}
		return found
	}
	before := rows()
	panelClient := api.NewClient(client.Path)
	var posts, lookups atomic.Int32
	var submitted atomic.Value
	var valid atomic.Bool
	panelClient.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return historySendTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/submissions" {
				posts.Add(1)
				in, err := historySendInput(r)
				if err != nil {
					_ = r.Body.Close()
					return nil, err
				}
				submitted.Store("/v1/submissions/" + in.RequestID)
				valid.Store(in.RequestID != "" && in.LocalOnly && in.SuppressCue && len(in.Snapshot.Parts) == 1 && string(in.Snapshot.Parts[0].Data) == "recovery first, recovery second")
				res, err := next.RoundTrip(r)
				if err != nil {
					return nil, err
				}
				_ = res.Body.Close()
				return nil, errors.New("committed merge reply lost")
			}
			if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/submissions/") {
				attempt := lookups.Add(1)
				if submitted.Load() != r.URL.Path {
					return nil, errors.New("merge lookup changed request ID")
				}
				if attempt == 1 {
					// The first reply still shows an in-flight commit. Ask unicd for the terminal result.
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{\"phase\":\"processing\"}"))}, nil
				}
			}
			return next.RoundTrip(r)
		})
	})
	platform := &mergeTargets{pasteErr: quickpanel.ErrInput}
	board := &mergeClipboard{}
	native := &mergeHost{Host: panelhost.New(ctx, panelClient, board, config.Default, platform), board: board}
	host := panelui.NewProcessPanel(native, nil)
	defer host.Close()
	open := func(target uintptr) (*panelui.View, *ui.Tester, func()) {
		native.Prepare(quickpanel.Target{ID: target, Name: "Editor"}, "")
		q, release := host.BeginView(false)
		view := ui.NewTesterWith(q.Draw, 380, 366, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
		waitLiveService(ctx, t, "merge rows in this opening", func() bool {
			view.Frame()
			_, first := view.AccessByRole(ui.RoleButton, "历史：recovery first")
			_, second := view.AccessByRole(ui.RoleButton, "历史：recovery second")
			return second && first == (target == 1)
		})
		return q, view, func() { view.Close(); release() }
	}
	apply := func(q *panelui.View, view *ui.Tester) {
		view.Key(0, ui.KeyEnter)
		waitLiveService(ctx, t, "local-only merge and target handoff", func() bool {
			q.Poll()
			return !q.Visible() && !native.system.IsBusy()
		})
	}
	q, view, release := open(1)
	if err := view.Click("历史：recovery first"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, ui.KeySpace)
	if err := view.Click("历史：recovery second"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(native.session.Queue.IDs(), ids) {
		t.Fatal("merge selection lost its original input order")
	}
	// The application receives row IDs in display order from the panel's
	// measured viewport. A search excerpt can start partway through a word.
	visibleRows := func() []string { return native.session.Details.Viewport() }
	view.Type("second")
	waitLiveService(ctx, t, "first selection is outside the active filter", func() bool {
		view.Advance(20 * time.Millisecond)
		_, first := view.AccessByRole(ui.RoleButton, "历史：recovery first")
		_, second := view.AccessByRole(ui.RoleButton, "历史：recovery second")
		return !first && second && slices.Equal(visibleRows(), ids[1:]) && native.session.History.ActiveID() == ids[1]
	})
	width, height := q.SatelliteSize()
	preview := ui.NewTester(q.DrawSatellite, float32(width), float32(height))
	if err := preview.Click("逗号"); err != nil {
		t.Fatal(err)
	}
	preview.Close()
	view.Key(0, ui.KeyEnter)
	waitLiveService(ctx, t, "missing merge reply", func() bool {
		q.Poll()
		return !native.session.Queue.Busy()
	})
	if posts.Load() != 1 || !q.Visible() || native.system.IsBusy() || len(platform.pasted) > 0 || len(rows()) != len(before)+1 {
		t.Fatal("unconfirmed merge was not left open for deliberate reconciliation")
	}
	apply(q, view)
	if native.system.HiddenFailureMessage() == "" || !slices.Equal(platform.pasted, []uintptr{1}) {
		t.Fatal("post-hide failure was not observed")
	}
	release()
	if target, _ := native.Capture(); target.ID != 0 {
		t.Fatal("standby retained the previous target")
	}
	board.mu.Lock()
	attempted := slices.Clone(board.applied)
	board.mu.Unlock()
	if len(attempted) != 1 || slices.Contains(before, attempted[0]) {
		t.Fatal("the first paste must target the newly committed record")
	}
	platform.pasteErr = nil
	again, secondView, releaseAgain := open(2)
	defer releaseAgain()
	width, height = again.SatelliteSize()
	satellite := ui.NewTester(again.DrawSatellite, float32(width), float32(height))
	defer satellite.Close()
	waitLiveService(ctx, t, "restored preview for a filtered-out selection", func() bool {
		secondView.Frame()
		satellite.Frame()
		_, first := secondView.AccessByRole(ui.RoleButton, "历史：recovery first")
		return !first && satellite.HasExactText("recovery first, recovery second")
	})
	// The committed result also matches "second". It is the newest row
	// and the original first input is still outside the filter.
	captureLiveFrame(t, satellite, "panel-merge-queue")
	captureLiveFrame(t, secondView, "panel-merge-retry")
	if !slices.Equal(visibleRows(), []string{attempted[0], ids[1]}) {
		t.Fatalf("restored search must show the merged row and the second input in order, got %d rows", len(visibleRows()))
	}
	if !satellite.HasText("recovery first") || !satellite.HasText("recovery second") {
		t.Fatal("restored satellite omitted an input")
	}
	if !again.Visible() || native.system.IsBusy() || !slices.Equal(platform.pasted, []uintptr{1}) || !slices.Equal(native.session.Queue.IDs(), ids) || native.session.Queue.Separator() != "comma" {
		t.Fatal("opening retried automatically or lost the ordered selection")
	}
	apply(again, secondView)
	after := rows()
	board.mu.Lock()
	defer board.mu.Unlock()
	if posts.Load() != 1 || lookups.Load() != 2 || !valid.Load() || len(after) != len(before)+1 || len(board.applied) != 2 ||
		board.applied[0] == "" || board.applied[1] != board.applied[0] || slices.Contains(before, board.applied[0]) || !slices.Contains(after, board.applied[0]) ||
		!slices.Equal(board.appliedLocal, []bool{true, true}) || !slices.Equal(platform.pasted, []uintptr{1, 2}) || native.system.HiddenFailureMessage() != "" {
		t.Fatal("expected one ordered local commit and an explicit retry of that row on the new target")
	}
}
