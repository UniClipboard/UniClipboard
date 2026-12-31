package panel

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestQuickPanelDebouncePreservesRows(t *testing.T) {
	l := newStaticLiveState()
	l.Browse.Loaded = true
	p := &View{queue: fixtureQueue(),
		theme: "light",

		visible:  true,
		hovered:  -1,
		keyboard: true,
		live:     &quickLive{binding: l},
		rows: []qpEntry{
			{id: "q1", title: "docker compose up --build", kind: panelmodel.Code, source: "本机", age: "18:20"},
			{id: "q2", title: "Desktop Alpha release notes", kind: panelmodel.Text, source: "本机", age: "18:10"},
		},
	}
	p.now = time.Now()
	editFixtureSearch(l, "docker")
	p.queryDue = p.now.Add(300 * time.Millisecond)

	if len(p.rows) == 0 {
		t.Fatal("fixture quick panel rows unexpectedly empty")
	}
	firstTitle := p.rows[0].title

	tt := ui.NewTesterWith(p.Draw, 600, 440, ui.TesterOptions{Now: p.now})
	if tt.HasText("正在搜索…") {
		t.Fatalf("quick panel must not wipe existing rows with 正在搜索… during 300ms debounce: %v", tt.Texts())
	}
	if !tt.HasText(firstTitle) {
		t.Fatalf("expected existing quick panel row %q preserved during debounce, got %v", firstTitle, tt.Texts())
	}

	// Only when rows are empty during pending debounce/load should 正在搜索… appear.
	p.rows = nil
	p.update()
	tt.Frame()
	if !tt.HasText("正在搜索…") {
		t.Fatalf("expected 正在搜索… when quick panel has zero rows during pending search, got %v", tt.Texts())
	}

	// Verify qpMarkedSpans uses live query while staleQuery is true.
	entryWithOldSpans := qpEntry{
		title:      "docker compose up",
		highlights: []engineapi.HistorySearchRange{{Start: 7, End: 14}}, // old span for "compose"
	}
	spans := qpMarkedSpans(entryWithOldSpans, "docker", false, true, s.RGB(20, 20, 20), s.RGB(100, 100, 100))
	if len(spans) != 2 || spans[0].Text != "docker" || s.Resolve(spans[0].Style).Background() == (s.Color{}) || spans[1].Text != " compose up" || s.Resolve(spans[1].Style).Background() != (s.Color{}) {
		t.Fatalf("expected coalesced live query 'docker' highlight instead of stale 'compose' span, got %+v", spans)
	}
}

func TestQuickPanelPendingSearch(t *testing.T) {
	for _, tc := range []struct {
		theme, locale string
		bottomUp      bool
	}{{"dark", "zh-CN", true}, {"light", "de", false}} {
		t.Run(tc.locale, func(t *testing.T) {
			l := newStaticLiveState()
			setFixtureLanguage(l, tc.locale)
			editFixtureSearch(l, "222")
			l.Browse.Loaded = true
			l.Browse.ForegroundLoading = true
			l.Browse.LoadingSince = time.Now().Add(-time.Second)
			p := &View{queue: fixtureQueue(), theme: tc.theme, bottomUp: tc.bottomUp,
				visible: true, hovered: -1, keyboard: true, live: &quickLive{binding: l}}
			tt := ui.NewTester(p.Draw, 380, 366)
			defer tt.Close()
			tt.SetScale(2)
			tt.Frame()
			if dir := os.Getenv("UNIC_SMOOTH_SEARCH_EVIDENCE"); dir != "" {
				proof.SavePNG(t, filepath.Join(dir, "pending-"+tc.locale+".png"), tt.Image())
			}
			label := p.tr("正在搜索…")
			count := fmt.Sprintf(p.tr("%d 条"), 0)
			if tt.HasExactText(count) {
				t.Errorf("pending search showed a final count: %v", tt.Texts())
			}
			if r, ok := tt.Find(label); !ok || r.X+r.W/2 < 180 || r.X+r.W/2 > 210 || r.Y+r.H/2 < 160 || r.Y+r.H/2 > 206 {
				t.Errorf("expected centered search status, got %+v, %v", r, tt.Texts())
			}
			clearButton, ok := tt.Find(p.tr("清空"))
			l.Browse.ForegroundLoading = false
			p.update()
			tt.Frame()
			if !tt.HasExactText(count) || tt.HasExactText(label) {
				t.Errorf("unexpected completed search: %v", tt.Texts())
			}
			if after, found := tt.Find(p.tr("清空")); !ok || !found || after != clearButton {
				t.Errorf("clear button moved from %+v to %+v", clearButton, after)
			}
		})
	}
}

func TestCapturePanelSmoothSearchEvidence(t *testing.T) {
	dir := os.Getenv("UNIC_SMOOTH_SEARCH_EVIDENCE")
	if dir == "" {
		t.Skip("set UNIC_SMOOTH_SEARCH_EVIDENCE to generate visual evidence")
	}

	// Shot 06: Quick Panel 300ms Debounce Stale-While-Revalidate (Rows preserved + Live Highlight + 2px Hairline)
	{
		l := newStaticLiveState()
		l.Browse.Loaded = true
		p := &View{queue: fixtureQueue(),
			theme: "light", visible: true, hovered: -1, keyboard: true,
			live: &quickLive{binding: l},
			rows: []qpEntry{
				{id: "q1", title: "docker compose up -d --build && go test -race ./app/desktop/...", kind: panelmodel.Code, source: "MacBook Pro", age: "18:24", favorite: true},
				{id: "q2", title: "Desktop Alpha build 4 release checklist & docker verification", kind: panelmodel.Text, source: "MacBook Pro", age: "18:10"},
				{id: "q3", title: "BoardUI_Release_Spec.png", kind: panelmodel.Image, source: "MacBook Pro", age: "17:52"},
				{id: "q4", title: "https://github.com/UniClipboard/uniclipboard/blob/main/docs/contracts/history-search-contract.md", kind: panelmodel.Link, source: "iPhone", age: "17:15"},
				{id: "q5", title: "release-alpha-4-artifacts.pdf", kind: panelmodel.File, source: "Linux", age: "昨天"},
			},
		}
		editFixtureSearch(l, "docker")
		p.now = time.Now()
		p.queryDue = p.now.Add(2 * time.Second)
		tt := ui.NewTesterWith(p.Draw, 600, 420, ui.TesterOptions{Now: p.now})
		tt.SetScale(2)
		for {
			tt.Advance(40 * time.Millisecond)
			p.queryDue = p.panelNow().Add(300 * time.Millisecond)
			p.update()
			phase := float32(p.panelNow().UnixNano()%(1050*time.Millisecond).Nanoseconds()) / float32((1050 * time.Millisecond).Nanoseconds())
			if phase >= 0.42 && phase <= 0.58 {
				break
			}
		}
		proof.SavePNG(t, filepath.Join(dir, "06-quick-panel-debounce-stale-keep.png"), tt.Image())
	}

	// ---------------- 3. Quick Panel Debounce Animation Frames (24 fps) ----------------
	{
		framesDir := filepath.Join(dir, "frames_qp")
		frameIdx := 0
		const dt = 42 * time.Millisecond

		l := newStaticLiveState()
		l.Browse.Loaded = true

		allRows := []qpEntry{
			{id: "q1", title: "Desktop Alpha build 4 release checklist", kind: panelmodel.Text, source: "MacBook Pro", age: "18:24", favorite: true},
			{id: "q2", title: "docker compose up -d --build && go test -race ./app/desktop/...", kind: panelmodel.Code, source: "Linux", age: "18:10"},
			{id: "q3", title: "BoardUI_Release_Spec.png", kind: panelmodel.Image, source: "MacBook Pro", age: "17:52"},
			{id: "q4", title: "https://github.com/UniClipboard/uniclipboard/blob/main/docs/contracts/history-search-contract.md", kind: panelmodel.Link, source: "iPhone", age: "17:15"},
			{id: "q5", title: "docker-release-checksums.txt", kind: panelmodel.File, source: "Linux", age: "昨天"},
		}
		p := &View{queue: fixtureQueue(),
			theme: "light", visible: true, hovered: -1, keyboard: true,
			live: &quickLive{binding: l},
			rows: allRows,
		}
		tt := ui.NewTesterWith(p.Draw, 600, 420, ui.TesterOptions{})

		record := func(n int) {
			for range n {
				tt.Advance(dt)
				proof.SavePNG(t, filepath.Join(framesDir, fmt.Sprintf("f%04d.png", frameIdx)), tt.Image())
				frameIdx++
			}
		}

		// Initial open
		record(16)
		// Typing "d" -> "do" -> "doc" -> "dock" -> "docker" across 300ms debounce (rows STAY visible!)
		for _, q := range []string{"d", "do", "doc", "dock", "docker"} {
			editFixtureSearch(l, q)
			p.queryChanged()
			record(10)
		}
		// Slow query completes after hairline sweep
		l.Browse.ForegroundLoading = true
		l.Browse.LoadingSince = time.Now().Add(-200 * time.Millisecond)
		p.queryDue = time.Time{}
		p.update()
		record(18)
		l.Browse.ForegroundLoading = false
		l.Browse.LoadingSince = time.Time{}
		p.rows = []qpEntry{allRows[1], allRows[4]}
		p.update()
		record(28)
	}
}
