package panel

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

func TestQuickPanelSearchRetriesAfterSupersededRequestReleasesSlot(t *testing.T) {
	panel := newFixtureQuick(t, "light", "history")
	live := panel.live.binding
	view := ui.NewTester(panel.Draw, qpPanelWidth, qpPanelHeight)
	t.Cleanup(view.Close)
	proof.WaitView(t, view, func() bool { return !live.Browse.History.Busy() })

	// Model the unsatisfied first query, with its canceled worker still
	// holding the only search slot when the equivalent edit settles.
	editFixtureSearch(panel.live.binding, "github.com")
	live.Browse.RequestedKey = panel.live.binding.Browse.QueryKey()
	live.Browse.Loading = true
	held := live.Browse.History.(*historyapp.Session).BeginBrowse(t.Context())
	live.Browse.History.(*historyapp.Session).Schedule(time.Now().Add(30 * time.Second))

	editFixtureSearch(panel.live.binding, panel.search().Buffer+" ")
	panel.queryChanged()
	view.Advance(350 * time.Millisecond)
	if !panel.queryDue.IsZero() || len(panel.rows) != 0 {
		t.Fatal("expected the debounced search to wait for the occupied slot")
	}

	held.Finish()
	live.Owner.Post()
	proof.WaitView(t, view, func() bool {
		return len(panel.rows) == 1 && panel.rows[0].id == "link"
	})
}

func TestQuickPanelDeadlineReplacedAfterIdle(t *testing.T) {
	live := newStaticLiveState()
	live.Browse.Loaded = true
	held := live.Browse.History.(*historyapp.Session).BeginBrowse(t.Context())
	defer held.Finish()
	d := live
	panel := &View{queue: fixtureQueue(),
		live:    &quickLive{binding: d},
		visible: true,
		hovered: -1,
		rows:    []qpEntry{{id: "first", title: "Existing row"}},
	}
	d.Browse.Multiple = true
	var mounts int
	tt := ui.NewTester(func() {
		mounts++
		panel.bindPanel(nil)
		ui.TextInputBase(panel.queryText).OnChange(func() {
			editFixtureSearch(d, panel.queryText.Peek())
			panel.queryChanged()
		}).Label("search").AutoFocus()
	}, 300, 60)
	t.Cleanup(func() {
		if panel.panelMount != nil {
			tt.Close()
		}
	})
	tt.Advance(time.Second)

	windowTimers := tt.Timers()
	typedAt := panel.panelNow()
	tt.Type("d")
	firstDeadline := panel.queryDue
	if want := typedAt.Add(300 * time.Millisecond); !firstDeadline.Equal(want) {
		t.Fatalf("first deadline after idle = %v, want %v", firstDeadline, want)
	}
	if armed := panel.panelMount.deadline; !armed.Equal(firstDeadline) || tt.Timers() != windowTimers+1 {
		t.Fatalf("first query has %d timers, armed deadline %v, want %d timers and a debounce at %v", tt.Timers(), armed, windowTimers+1, firstDeadline)
	}

	tt.Advance(150 * time.Millisecond)
	tt.Type("o")
	secondDeadline := panel.queryDue
	if !secondDeadline.After(firstDeadline) || !panel.panelMount.deadline.Equal(secondDeadline) || tt.Timers() != windowTimers+1 {
		t.Fatalf("typing again did not replace the debounce deadline: %v, armed %v", secondDeadline, panel.panelMount.deadline)
	}
	tt.Advance(150 * time.Millisecond)
	if panel.panelNow().Before(firstDeadline) || !panel.panelNow().Before(secondDeadline) {
		t.Fatalf("expected to cross only the first deadline, got %v", panel.panelNow())
	}
	if panel.search().Buffer != "do" || len(panel.rows) != 1 {
		t.Fatalf("superseded deadline changed the pending query or rows: query %q, rows %d", panel.search().Buffer, len(panel.rows))
	}
	generation := live.Browse.History.(*historyapp.Session).Generation()
	tt.Advance(180 * time.Millisecond)
	if !panel.queryDue.IsZero() || len(panel.rows) != 0 || live.Browse.History.(*historyapp.Session).Generation() != generation+1 {
		t.Fatalf("latest debounce did not apply once: due %v, rows %d, search generation %d", panel.queryDue, len(panel.rows), live.Browse.History.(*historyapp.Session).Generation())
	}

	tt.Type("g")
	if panel.search().Buffer != "dog" || mounts != 1 || panel.panelMount.cancelTimer == nil {
		t.Fatalf("retained input lost editing state: query %q, mounts %d", panel.search().Buffer, mounts)
	}
	m := panel.panelMount
	tt.Close()
	if panel.panelMount != nil || m.cancelTimer != nil || m.posted || tt.Timers() != 0 {
		t.Fatal("closing the panel left a scheduled debounce")
	}
}
