package desktopui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/announcements"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const quickPanelReference = fixtures.QuickReference

func newFixtureDesktop(t *testing.T, page, theme string) *viewState {
	data := fixtures.Desktop(theme)
	if page != "devices" {
		data.Status.Pending = nil
	}
	return openFixtureDesktop(t, page, data).d
}

func openFixtureDesktop(t *testing.T, page string, data fixtures.Data) *Desktop {
	t.Helper()
	client := api.NewClientWithHandler(demoapi.New(data, ""))
	desktop := NewDesktopWithAudit(t.Context(), client, true)
	t.Cleanup(desktop.d.live.cancel)
	desktop.SetInitialWorkspace(page, data.Layout, data.Selected)
	desktop.SetPreferredLanguages([]string{"zh-CN"})
	desktop.SetAnnouncementFetcher(func(context.Context, string, string, string) ([]announcements.Announcement, error) {
		return nil, nil
	})
	desktop.SetSponsorFetcher(func(context.Context) ([]Sponsor, error) {
		return demoSponsors(), nil
	})
	desktop.SetTextClipboard(func(text string) error {
		return client.SetClipboard(t.Context(), api.SetClipboard{Text: &text})
	})
	desktop.d.about.version, desktop.d.about.buildNumber = "2.0.0", "1"
	desktop.SetRemoteAnnouncements(nil)
	desktop.d.announcement.fetchLocale = data.Config.Desktop.Language
	desktop.d.announcement.fetchChannel = "stable"
	desktop.d.announcement.lastFetch = time.Now()

	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		desktop.Prewarm()
		if desktop.d.live.loaded && !desktop.d.live.detailBusy {
			if page == "devices" && len(data.Status.Peers) > 0 {
				desktop.d.deviceList.Value = data.Status.Peers[0].ID
			}
			desktop.d.detailOpen, desktop.d.inspector = false, false
			return desktop
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("fixture Desktop did not load through the local API")
	return nil
}

func newFixtureHistory(t *testing.T, layout, selected string, entries []fixtures.EntrySeed) *Desktop {
	t.Helper()
	data := fixtures.Desktop("light")
	data.Layout, data.Selected, data.Entries = layout, selected, entries
	desktop := openFixtureDesktop(t, "history", data)
	for i := range desktop.d.entries {
		row := &desktop.d.entries[i]
		loadFixtureDetail(t.Context(), desktop.d.live.client, desktop.d.live.items[row.id], 0, row)
	}
	// These cases inspect preloaded content presentation. Individual tests
	// supply the enrichment or bitmap they want to measure.
	desktop.d.live.cancel()
	desktop.d.live.details.Reset()
	return desktop
}

func newFixtureQuick(t *testing.T, theme, mode string) *quickPanelState {
	t.Helper()
	panel, _ := newFixtureQuickWithClipboard(t, theme, mode)
	return panel
}

func newFixtureQuickWithClipboard(t *testing.T, theme, mode string) (*quickPanelState, *stubQuickPanelClipboard) {
	t.Helper()
	panel := &quickPanelState{theme: theme, visible: true, hovered: -1, keyboard: true}
	return panel, openFixtureQuick(t, panel, mode, fixtures.Desktop(theme))
}

func fixtureClipboardResult(clipboard *stubQuickPanelClipboard) (string, bool) {
	clipboard.mu.Lock()
	defer clipboard.mu.Unlock()
	if len(clipboard.applied) != 0 {
		return clipboard.applied[len(clipboard.applied)-1], clipboard.appliedPlain[len(clipboard.appliedPlain)-1]
	}
	return "", false
}

func bindFixtureQuick(t *testing.T, p *quickPanelState, imagePNG ...[]byte) *stubQuickPanelClipboard {
	t.Helper()
	data := fixtures.Desktop(p.theme)
	if len(imagePNG) > 0 {
		data.ImagePNG = imagePNG[0]
	}
	return openFixtureQuick(t, p, "history", data)
}

func openFixtureQuick(t *testing.T, p *quickPanelState, mode string, data fixtures.Data) *stubQuickPanelClipboard {
	t.Helper()
	if len(p.entries) > 0 {
		data.QuickEntries = make([]fixtures.QuickEntrySeed, 0, len(p.entries))
		for _, row := range p.entries {
			data.QuickEntries = append(data.QuickEntries, fixtures.QuickEntrySeed{
				ID: row.id, Title: row.title, Text: row.text, Kind: row.kind,
				Source: row.source, Age: row.age, Tags: slices.Clone(row.tags), Favorite: row.favorite, Lost: row.lost,
			})
		}
	}
	client := api.NewClientWithHandler(demoapi.New(data, mode))
	quick := newLiveQuick(t.Context(), client, p.theme, nil)
	p.live = quick.live
	p.live.d.isQuickPanel = true
	t.Cleanup(p.live.d.live.cancel)
	clipboard := &stubQuickPanelClipboard{restore: client.UseHistory}
	p.live.system = quickpanel.New(quickpanel.Options{
		Context: p.live.d.live.ctx, Client: client, Clipboard: clipboard,
		Platform: &stubQuickPanelPlatform{target: quickpanel.Target{ID: 123, PID: 123, Born: 1}, ownsForeground: true},
		Dispatch: func(apply func()) {
			select {
			case p.live.mergeDone <- apply:
			case <-t.Context().Done():
			}
		},
		Visible: func(visible bool) { p.visible = visible },
	})
	p.live.system.Open()
	waitFixtureQuick(t, p, func() bool {
		return fixtureQuickReady(p) || mode == "disconnected" && p.live.d.live.readError != ""
	})
	return clipboard
}

// Quick Panel publishes rows first. The device catalogue arrives separately.
func fixtureQuickReady(p *quickPanelState) bool {
	d := p.live.d
	return d.live.loaded && len(d.devices) > 0
}

// Drive the same edit transition as a paste at the end of the search box.
func editFixtureSearch(d *viewState, text string) {
	d.search.buffer = text
	end := len([]rune(text))
	d.search.change(d, end, end)
}

func waitFixtureQuick(t *testing.T, p *quickPanelState, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		p.live.poll(p)
		if ready() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("fixture Quick Panel did not settle: rows=%d visible=%t busy=%t", len(p.rows), p.visible, p.mergeBusy)
}

func setFixtureLanguage(d *viewState, locale string) {
	d.language = locale
	d.live.config.Current().Config.Desktop.Language = locale
}
func demoSponsors() []Sponsor {
	return []Sponsor{
		{ID: "demo-gold", Name: "Ada Lovelace", Tier: "gold", URL: sponsorChannelURL},
		{ID: "demo-2", Name: "Linus Torvalds", Note: "Keep shipping!", Tier: "regular", URL: githubRepositoryURL},
		{ID: "demo-3", Name: "云端用户", Note: "跨设备同步很好用", Tier: "regular"},
	}
}

func waitFixtureView(t *testing.T, view *ui.Tester, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		view.Frame()
		if ready() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("fixture view did not settle: %v", view.Texts())
}

// Measure hover against the completed viewport rather than the loading frame.
func waitFixtureHistoryPreviews(t *testing.T, view *ui.Tester, d *viewState) {
	t.Helper()
	waitFixtureView(t, view, func() bool {
		live := d.live
		if len(live.details.Window) == 0 || len(live.details.Reads) != 0 {
			return false
		}
		for _, id := range live.details.Window {
			if !d.detailCached(id) {
				return false
			}
		}
		return true
	})
	view.Frame()
}

func settleFixtureHistory(t *testing.T, view *ui.Tester, d *viewState) {
	t.Helper()
	waitFixtureView(t, view, func() bool {
		l := d.live
		return l.loaded && !l.busy && !l.loading && l.displayedKey == d.liveQueryKey()
	})
}

func loadFixtureDetail(ctx context.Context, client *api.Client, it api.HistoryItem, edge int, row *entry) {
	var media detailMedia
	v := history.LoadDetail(ctx, client, it, edge, media.decoder())
	media.bind(v, detailMedia{}, false)
	projectDetail(row, v, media)
}

func loadSearchEntry(ctx context.Context, client *api.Client, it api.HistoryItem, edge int) entry {
	row := projectHistory(it)
	loadFixtureDetail(ctx, client, it, edge, &row)
	return row
}

func seedFixtureDetail(l *liveState, e entry) {
	if l.details.Content == nil {
		l.details.Content = map[string]history.Detail{}
	}
	if l.media == nil {
		l.media = map[string]detailMedia{}
	}
	v := history.Detail{ID: e.id, Text: e.text, Folder: e.folder, PreviewRevision: e.previewRevision}
	if e.picture != nil {
		v.Picture = &history.Picture{Edge: e.picture.edge, Width: e.picture.width, Height: e.picture.height}
	}
	l.details.Content[e.id] = v
	l.media[e.id] = detailMedia{picture: e.picture, rich: e.rich}
}
