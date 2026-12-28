package desktopui

import (
	"context"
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
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/update"
	win "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	feed "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/app/desktop/internal/previewhost"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/localdata"
)

func newFixtureDesktop(t *testing.T, page, theme string) *viewState {
	return localizedFixtureDesktop(t, page, theme, "zh-CN")
}

// Seed the service before the first page. History reconciliation can
// replace the window's settings with the service snapshot at any time.
func localizedFixtureDesktop(t *testing.T, page, theme, locale string) *viewState {
	data := fixtures.Desktop(theme)
	data.Config.Desktop.Language = locale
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
	desktop.d.version, desktop.d.buildNumber = "2.0.0", "1"
	desktop.SetRemoteAnnouncements(nil)

	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		desktop.Prewarm()
		if desktop.d.live.Browse.Loaded && !desktop.d.live.Browse.DetailBusy {
			if page == "devices" && len(data.Status.Peers) > 0 {
				desktop.d.peers.Select(data.Status.Peers[0].ID)
				desktop.d.peers.ResetNavigation()
			}
			desktop.d.history.CloseDetails()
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
	for i := range desktop.d.live.Browse.Rows {
		row := &desktop.d.live.Browse.Rows[i]
		loadFixtureDetail(t.Context(), fixtureSession(desktop.d.live).Client, desktop.d.live.Browse.Items[row.ID], 0, row)
	}
	// These cases inspect preloaded content presentation. Individual tests
	// supply the enrichment or bitmap they want to measure.
	desktop.d.live.Events.Close()
	desktop.d.live.Browse.Details.Reset()
	return desktop
}

// Drive the same edit transition as a paste at the end of the search box.
func editFixtureSearch(d *browse.View, text string) {
	d.Search.Buffer = text
	end := len([]rune(text))
	d.Search.Change(d, end, end)
}

func setFixtureLanguage(d *viewBinding, locale string) {
	d.Browse.Language = locale
	d.Settings.View().Config.Desktop.Language = locale
}
func demoSponsors() []feed.Sponsor {
	return []feed.Sponsor{
		{ID: "demo-gold", Name: "Ada Lovelace", Tier: "gold", URL: sponsorChannelURL},
		{ID: "demo-2", Name: "Linus Torvalds", Note: "Keep shipping!", Tier: "regular", URL: githubRepositoryURL},
		{ID: "demo-3", Name: "云端用户", Note: "跨设备同步很好用", Tier: "regular"},
	}
}

// Measure layout and hover after the visible entries have loaded.
func waitFixtureHistoryPreviews(t *testing.T, view *ui.Tester, d *viewState) {
	t.Helper()
	proof.WaitView(t, view, func() bool {
		live := d.live
		if len(live.Browse.Details.Viewport()) == 0 || live.Browse.Details.Pending() != 0 {
			return false
		}
		for _, id := range live.Browse.Details.Viewport() {
			if !d.live.Browse.DetailCached(id) {
				return false
			}
		}
		return true
	})
	view.Frame()
}

func settleFixtureHistory(t *testing.T, view *ui.Tester, d *viewState) {
	t.Helper()
	proof.WaitView(t, view, func() bool {
		l := d.live
		return l.Browse.Loaded && !l.Busy && !l.Browse.Loading && l.Browse.DisplayedKey == d.live.Browse.QueryKey()
	})
}

func loadFixtureDetail(ctx context.Context, client *api.Client, it api.HistoryItem, edge int, row *browse.Entry) {
	var media browse.Media
	v := historyapp.LoadDetail(ctx, client, it, edge, fixtureDecoder(&media))
	media.Bind(v.Detail, browse.Media{}, false)
	browse.ProjectDetail(row, v.Detail, media)
}

func loadSearchEntry(ctx context.Context, client *api.Client, it api.HistoryItem, edge int) browse.Entry {
	row := browse.ProjectHistory(it)
	loadFixtureDetail(ctx, client, it, edge, &row)
	return row
}

func seedFixtureDetail(l *viewBinding, e browse.Entry) {
	if l.Browse.Details.(*historyapp.Details).Content == nil {
		l.Browse.Details.(*historyapp.Details).Content = map[string]historyapp.Detail{}
	}
	v := historyapp.Detail{ID: e.ID, Text: e.Text, Folder: e.Folder, PreviewRevision: e.PreviewRevision}
	if e.Picture != nil {
		v.Picture = &history.Picture{Edge: e.Picture.Edge, Width: e.Picture.Width, Height: e.Picture.Height}
	}
	l.Browse.Details.(*historyapp.Details).Content[e.ID] = v
	l.Browse.InstallMedia(e.ID, browse.Media{Picture: e.Picture, Rich: e.Rich})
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

func fixtureSession(l *viewBinding) *win.Session { return l.Events.(*win.Session) }
func fixtureCloud(l *viewBinding) *cloud.Session { return l.Cloud.SessionActions.(*cloud.Session) }
func fixtureSponsors(l *viewBinding) *about.Sponsors {
	return l.Sponsors.SponsorsActions.(*about.Sponsors)
}
func fixtureUpdates(l *viewBinding) *update.Workspace {
	return l.Updates.WorkspaceActions.(*update.Workspace)
}
func fixtureErrorMessage(err error) string {
	l := opening.Binding{Reason: api.ReasonOf}
	return l.ErrorMessage(err)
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
	l := &viewBinding{Binding: opening.New(session.Browser), Workspace: &session.Workspace}
	l.actions, l.syncBackends, l.restartApp = o.actions, o.syncBackends, o.restartApp
	v := l.Browse
	v.Layout = "list"
	v.Loaded, v.Loading, v.Connected, v.RequestedKey, v.Items, v.Catalogue = o.loaded, o.loading, o.connected, o.key, o.items, o.catalogue
	app.Observer = window.Observer{Wake: l.Owner.Post}
	if o.details != nil {
		l.Browse.Details = o.details
	}
	return l
}

func fixtureView(d *viewState) *viewState {
	if d.live == nil {
		d.live = fixtureBinding(&fixtureOptions{})
	}
	d.bindHistory()
	d.bindSettingsSessions()
	d.bindPlugins()
	d.bindDevices()
	return d
}

func fixtureAudit(l *viewBinding) *audit.Session       { return l.audit.(*audit.Session) }
func fixtureDelivery(l *viewBinding) *delivery.Session { return l.Delivery.(*delivery.Session) }

func fixtureDecoder(media *browse.Media) history.Decoder {
	decoder := media.Decoder()
	decoder.Originals = previewhost.Originals
	return decoder
}

func (d *viewBinding) deviceByID(id string) *browse.Source {
	for i := range d.Browse.Sources {
		if d.Browse.Sources[i].ID == id {
			return &d.Browse.Sources[i]
		}
	}
	return nil
}

func fixturePicture(l *viewBinding, id string) *browse.Image {
	for _, row := range l.Browse.Rows {
		if row.ID == id {
			return row.Picture
		}
	}
	return nil
}

// Existing tests replace the application reader under an already configured
// surface. Move only its displayed values. Keep the replacement's requests,
// deadlines, events and media bound to the new application session.
func (d *viewState) attachFixture(l *viewBinding) {
	if d.live != nil && d.live != l {
		prev, next := d.live.Browse, l.Browse
		next.Language, next.PreferredLanguages = prev.Language, prev.PreferredLanguages
		next.Layout, next.Scope, next.Search = prev.Layout, prev.Scope, prev.Search
		next.CopyText, next.OpenURL = prev.CopyText, prev.OpenURL
		next.Rows, next.Selected = prev.Rows, prev.Selected
		next.Tags, next.Sources = prev.Tags, prev.Sources
	}
	d.live = l
	d.bindHistory()
}

func fixtureCandidates(view *browse.View, text string) []browse.Candidate {
	editor := browse.Editor{Buffer: text, Initialized: true, Start: len([]rune(text)), End: len([]rune(text))}
	editor.Refresh(view)
	return editor.Options
}

// Read actual controls even when the popover is layered above the toolbar.
func historyFilterVisible(tt *ui.Tester) bool {
	_, ok := tt.AccessByRole(ui.RoleButton, "文本")
	return ok
}

func historySearchExpanded(tt *ui.Tester) bool {
	_, ok := tt.AccessByRole(ui.RoleButton, "收起搜索")
	return ok
}

func historyDrawerVisible(tt *ui.Tester) bool {
	_, region := tt.AccessByRole(ui.RoleRegion, "历史详情")
	_, hasClose := tt.AccessByRole(ui.RoleButton, "关闭详情")
	return region || hasClose
}
