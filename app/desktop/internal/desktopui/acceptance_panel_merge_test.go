package desktopui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/panelhost"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

type mergeTargets struct {
	stubQuickPanelPlatform
	pasted []uintptr
}

func (p *mergeTargets) Paste(target quickpanel.Target) error {
	p.pasted = append(p.pasted, target.ID)
	return p.pasteErr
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
	platform := &mergeTargets{}
	platform.ownsForeground = true
	platform.pasteErr = quickpanel.ErrInput
	board := &stubQuickPanelClipboard{}
	native := panelhost.New(ctx, panelClient, board, config.Default, platform)
	host := NewProcessPanel(native, nil)
	open := func(target uintptr) (*quickPanelState, *ui.Tester) {
		native.Prepare(quickpanel.Target{ID: target, Name: "Editor"}, "")
		q := host.newOpenState(false)
		host.state = q
		pending := q.live.mergeDone
		q.live.system = quickpanel.New(quickpanel.Options{
			Context: ctx, Client: panelClient, Platform: native, Clipboard: board, Dispatch: func(fn func()) { pending <- fn },
			Visible: func(v bool) { q.visible = v }, Changed: func() {},
		})
		q.live.system.Open()
		view := ui.NewTesterWith(q.panel, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
		waitLiveService(ctx, t, "merge rows in this opening", func() bool {
			view.Frame()
			visible := ids
			if target == 2 {
				visible = ids[1:]
			}
			for _, id := range visible {
				if !slices.ContainsFunc(q.rows, func(row qpEntry) bool { return row.id == id }) {
					return false
				}
			}
			return true
		})
		return q, view
	}
	defer func() {
		if host.state != nil {
			host.release(host.state, false)
		}
	}()
	apply := func(q *quickPanelState) {
		q.mergeAndApply(true, false)
		waitLiveService(ctx, t, "local-only merge and target handoff", func() bool {
			q.live.poll(q)
			return !q.visible && !q.live.system.IsBusy()
		})
	}
	q, view := open(1)
	for _, id := range ids {
		row, ok := q.entryByID(id)
		if !ok {
			t.Fatal("missing recovery row")
		}
		q.toggleMultiSelect(row)
	}
	editFixtureSearch(q.live.history, "second")
	q.applySearch()
	waitLiveService(ctx, t, "first selection is outside the active filter", func() bool {
		view.Frame()
		return len(q.rows) == 1 && q.rows[0].id == ids[1]
	})
	q.setMergeSeparator("comma")
	q.mergeAndApply(true, false)
	waitLiveService(ctx, t, "missing merge reply", func() bool {
		q.live.poll(q)
		return !q.queue.Busy()
	})
	if posts.Load() != 1 || !q.visible || q.live.system.IsBusy() || len(platform.pasted) > 0 || len(rows()) != len(before)+1 {
		t.Fatal("unconfirmed merge was not left open for deliberate reconciliation")
	}
	apply(q)
	if q.live.system.HiddenFailureMessage() == "" || !slices.Equal(platform.pasted, []uintptr{1}) {
		t.Fatal("post-hide failure was not observed")
	}
	view.Close()
	host.release(q, false)
	if target, _ := native.Capture(); target.ID != 0 {
		t.Fatal("standby retained the previous target")
	}
	platform.pasteErr = nil
	again, secondView := open(2)
	defer secondView.Close()
	waitLiveService(ctx, t, "restored preview for a filtered-out selection", func() bool {
		secondView.Frame()
		return !slices.ContainsFunc(again.rows, func(e qpEntry) bool { return e.id == ids[0] }) &&
			again.mergedPreviewText() == "recovery first, recovery second"
	})
	width, height := again.satelliteSize()
	satellite := ui.NewTester(again.satellite, float32(width), float32(height))
	defer satellite.Close()
	satellite.Frame()
	if !satellite.HasText("recovery first") || !satellite.HasText("recovery second") {
		t.Fatal("restored satellite omitted an input")
	}
	captureLiveFrame(t, satellite, "panel-merge-queue")
	captureLiveFrame(t, secondView, "panel-merge-retry")
	if !again.visible || again.live.system.IsBusy() || !slices.Equal(platform.pasted, []uintptr{1}) || !slices.Equal(again.queue.IDs(), ids) || again.mergeSeparator().id != "comma" {
		t.Fatal("opening retried automatically or lost the ordered selection")
	}
	apply(again)
	after := rows()
	board.mu.Lock()
	defer board.mu.Unlock()
	if posts.Load() != 1 || lookups.Load() != 2 || !valid.Load() || len(after) != len(before)+1 || len(board.applied) != 2 ||
		board.applied[0] == "" || board.applied[1] != board.applied[0] || slices.Contains(before, board.applied[0]) || !slices.Contains(after, board.applied[0]) ||
		!slices.Equal(board.appliedLocal, []bool{true, true}) || !slices.Equal(platform.pasted, []uintptr{1, 2}) || again.live.system.HiddenFailureMessage() != "" {
		t.Fatal("expected one ordered local commit and an explicit retry of that row on the new target")
	}
}
