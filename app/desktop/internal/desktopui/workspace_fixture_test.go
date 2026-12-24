package desktopui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/announcements"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/audit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cloud"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/delivery"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/devices"
	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/marketplace"
	panelapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/update"
	win "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	feed "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	"github.com/uniclipboard/unic/app/desktop/internal/previewhost"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/localdata"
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
	desktop := fixtureDesktopWithAudit(t.Context(), client, true)
	t.Cleanup(desktop.d.live.Events.Close)
	desktop.SetInitialWorkspace(page, data.Layout, data.Selected)
	desktop.SetPreferredLanguages([]string{"zh-CN"})
	desktop.SetAnnouncementFetcher(func(context.Context, string, string, string) ([]announcements.Announcement, error) {
		return nil, nil
	})
	fixtureSponsors(desktop.d.live).Fetch = func(context.Context) ([]feed.Sponsor, error) {
		return demoSponsors(), nil
	}
	desktop.SetTextClipboard(func(text string) error {
		return client.SetClipboard(t.Context(), api.SetClipboard{Text: &text})
	})
	desktop.d.about.version, desktop.d.about.buildNumber = "2.0.0", "1"
	desktop.SetRemoteAnnouncements(nil)

	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		desktop.Prewarm()
		if desktop.d.live.loaded && !desktop.d.live.detailBusy {
			if page == "devices" && len(data.Status.Peers) > 0 {
				desktop.d.peers.Select(data.Status.Peers[0].ID)
				desktop.d.peers.ResetNavigation()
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
		loadFixtureDetail(t.Context(), fixtureSession(desktop.d.live).Client, desktop.d.live.items[row.id], 0, row)
	}
	// These cases inspect preloaded content presentation. Individual tests
	// supply the enrichment or bitmap they want to measure.
	desktop.d.live.Events.Close()
	desktop.d.live.Details.Reset()
	return desktop
}

func newFixtureQuick(t *testing.T, theme, mode string) *quickPanelState {
	t.Helper()
	panel, _ := newFixtureQuickWithClipboard(t, theme, mode)
	return panel
}

func newFixtureQuickWithClipboard(t *testing.T, theme, mode string) (*quickPanelState, *stubQuickPanelClipboard) {
	t.Helper()
	panel := &quickPanelState{queue: fixtureQueue(), theme: theme, visible: true, hovered: -1, keyboard: true}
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
				ID: row.id, Title: row.title, Text: row.text, Kind: qpKindLabel(row.kind),
				Source: row.source, Age: row.age, Tags: slices.Clone(row.tags), Favorite: row.favorite, Lost: row.lost,
			})
		}
	}
	client := api.NewClientWithHandler(demoapi.New(data, mode))
	quick := fixtureLiveQuick(t.Context(), client, p.theme, nil)
	p.live, p.queue = quick.live, quick.queue
	p.live.history.isQuickPanel = true
	t.Cleanup(p.live.history.live.Events.Close)
	clipboard := &stubQuickPanelClipboard{restore: client.UseHistory}
	p.live.system = quickpanel.New(quickpanel.Options{
		Context: p.live.history.live.Context, Client: client, Clipboard: clipboard,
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
		return fixtureQuickReady(p) || mode == "disconnected" && p.live.history.live.readError != ""
	})
	return clipboard
}

// Quick Panel publishes rows first. The device catalogue arrives separately.
func fixtureQuickReady(p *quickPanelState) bool {
	d := p.live.history
	return d.live.loaded && len(d.devices) > 0
}

// Drive the same edit transition as a paste at the end of the search box.
func editFixtureSearch(d *historyView, text string) {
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
	t.Fatalf("fixture Quick Panel did not settle: rows=%d visible=%t busy=%t", len(p.rows), p.visible, p.queue.Busy())
}

func setFixtureLanguage(d *historyView, locale string) {
	d.language = locale
	d.live.Settings.View().Config.Desktop.Language = locale
}
func demoSponsors() []feed.Sponsor {
	return []feed.Sponsor{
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
		if len(live.Details.Viewport()) == 0 || live.Details.Pending() != 0 {
			return false
		}
		for _, id := range live.Details.Viewport() {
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
	v := historyapp.LoadDetail(ctx, client, it, edge, fixtureDecoder(&media))
	media.bind(v.Detail, detailMedia{}, false)
	projectDetail(row, v.Detail, media)
}

func loadSearchEntry(ctx context.Context, client *api.Client, it api.HistoryItem, edge int) entry {
	row := projectHistory(it)
	loadFixtureDetail(ctx, client, it, edge, &row)
	return row
}

func seedFixtureDetail(l *viewBinding, e entry) {
	if l.Details.(*historyapp.Details).Content == nil {
		l.Details.(*historyapp.Details).Content = map[string]historyapp.Detail{}
	}
	if l.media == nil {
		l.media = map[string]detailMedia{}
	}
	v := historyapp.Detail{ID: e.id, Text: e.text, Folder: e.folder, PreviewRevision: e.previewRevision}
	if e.picture != nil {
		v.Picture = &history.Picture{Edge: e.picture.edge, Width: e.picture.width, Height: e.picture.height}
	}
	l.Details.(*historyapp.Details).Content[e.id] = v
	l.media[e.id] = detailMedia{picture: e.picture, rich: e.rich}
}

// Fixture views supply an explicit offline reader unless the scenario binds
// a real service. They start no event stream or work queue of their own.

func fixtureDesktop(ctx context.Context, client *api.Client) *Desktop {
	return fixtureDesktopWithAudit(ctx, client, false)
}
func fixtureDesktopWithAudit(ctx context.Context, client *api.Client, enable bool) *Desktop {
	application := win.NewDesktop(ctx, client)
	application.Details.Originals = previewhost.Originals
	return NewDesktop(application.Bind(), enable)
}
func fixtureLiveQuick(ctx context.Context, client *api.Client, theme string, root func(string)) *quickPanelState {
	return bindQuick(win.NewPanel(ctx, client, config.State{}, previewhost.Originals), theme, root)
}
func fixtureSession(l *viewBinding) *win.Session { return l.Events.(*win.Session) }
func fixtureCloud(l *viewBinding) *cloud.Session { return l.Cloud.SessionActions.(*cloud.Session) }
func fixtureSponsors(l *viewBinding) *about.Sponsors {
	return l.Sponsors.SponsorsActions.(*about.Sponsors)
}
func fixtureUpdates(l *viewBinding) *update.Workspace {
	return l.Updates.WorkspaceActions.(*update.Workspace)
}
func fixtureErrorMessage(err error) string {
	var l viewBinding
	l.Reason = api.ReasonOf
	return l.errorMessage(err)
}

type fixtureOptions struct {
	ctx context.Context

	client                     *api.Client
	jobs                       chan func(context.Context) func()
	results                    chan func()
	config                     *settings.Session
	market                     marketplace.Session
	devices                    devices.Session
	cloud                      cloud.Session
	details                    *historyapp.Details
	loaded, loading, connected bool
	items                      map[string]localdata.HistoryItem
	key                        string
	catalogue                  map[string][]engineapi.HistorySearchCandidate
	actions                    []localdata.Action
	syncBackends               []localdata.SyncBackendInfo
	restartApp                 func(bool, func(error))
	media                      map[string]detailMedia
}

// Offline fixtures supply their own results. They never follow service events.
func fixtureBinding(o *fixtureOptions) *viewBinding {
	ctx := o.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	app := win.NewDesktop(ctx, o.client)
	if o.config != nil {
		app.Settings = o.config
		app.Settings.Client = o.client
	}
	app.Devices, app.Market, app.Cloud = o.devices, o.market, o.cloud
	app.Announcements = about.Announcements{}
	app.History = historyapp.Session{}
	app.Delivery = &delivery.Session{}
	app.Jobs, app.Results = o.jobs, o.results
	session := app.Bind()
	l := &viewBinding{Browser: session.Browser, Workspace: &session.Workspace,
		loaded: o.loaded, loading: o.loading, connected: o.connected, key: o.key, items: o.items,
		catalogue: o.catalogue, actions: o.actions, syncBackends: o.syncBackends,
		restartApp: o.restartApp, media: o.media,
	}
	app.Observer = window.Observer{Wake: l.wake}
	if o.details != nil {
		l.Details = o.details
	}
	return l
}

func fixtureQueue() panelmodel.Queue { return panelapp.New(nil) }

func fixtureView(d *viewState) *viewState {
	if d.live == nil {
		d.live = fixtureBinding(&fixtureOptions{})
	}
	d.bindSettingsSessions()
	d.bindPlugins()
	d.bindDevices()
	return d
}

func fixtureAudit(l *viewBinding) *audit.Session       { return l.audit.(*audit.Session) }
func fixtureDelivery(l *viewBinding) *delivery.Session { return l.Delivery.(*delivery.Session) }

func fixtureDecoder(media *detailMedia) history.Decoder {
	decoder := media.decoder()
	decoder.Originals = previewhost.Originals
	return decoder
}

func (d *historyView) deviceByID(id string) *device {
	for i := range d.devices {
		if d.devices[i].id == id {
			return &d.devices[i]
		}
	}
	return nil
}
