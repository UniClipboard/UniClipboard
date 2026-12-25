package panel

import (
	"context"
	"slices"
	"testing"
	"time"

	panelapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/panel"
	win "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
	"github.com/uniclipboard/unic/app/desktop/internal/previewhost"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

const quickPanelReference = fixtures.QuickReference

func newFixtureQuick(t *testing.T, theme, mode string) *View {
	t.Helper()
	panel, _ := newFixtureQuickWithClipboard(t, theme, mode)
	return panel
}

// Set the language before the first page projects localized dates and sources.
// A later change to the controls alone would leave those rows in the seed locale.
func localizedHistoryPanel(t *testing.T, theme, locale string) *View {
	t.Helper()
	p := &View{theme: theme, visible: true, hovered: -1, keyboard: true}
	data := fixtures.Desktop(theme)
	data.Config.Desktop.Language = locale
	openFixtureQuick(t, p, "history", data)
	return p
}

func newFixtureQuickWithClipboard(t *testing.T, theme, mode string) (*View, *stubQuickPanelClipboard) {
	t.Helper()
	panel := &View{queue: fixtureQueue(), theme: theme, visible: true, hovered: -1, keyboard: true}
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

func bindFixtureQuick(t *testing.T, p *View, imagePNG ...[]byte) *stubQuickPanelClipboard {
	t.Helper()
	data := fixtures.Desktop(p.theme)
	if len(imagePNG) > 0 {
		data.ImagePNG = imagePNG[0]
	}
	return openFixtureQuick(t, p, "history", data)
}

func openFixtureQuick(t *testing.T, p *View, mode string, data fixtures.Data) *stubQuickPanelClipboard {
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
	p.live.binding.Browse.Multiple = true
	t.Cleanup(p.live.binding.Events.Close)
	clipboard := &stubQuickPanelClipboard{restore: client.UseHistory}
	p.live.system = quickpanel.New(quickpanel.Options{
		Context: p.live.binding.Context, Client: client, Clipboard: clipboard,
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
		return fixtureQuickReady(p) || mode == "disconnected" && p.live.binding.Browse.Problem != ""
	})
	return clipboard
}

// Quick Panel publishes rows first. The device catalogue arrives separately.
func fixtureQuickReady(p *View) bool {
	d := p.live.binding
	return d.Browse.Loaded && len(d.Browse.Sources) > 0
}

func waitFixtureQuick(t *testing.T, p *View, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		p.Poll()
		if ready() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("fixture Quick Panel did not settle: rows=%d visible=%t busy=%t", len(p.rows), p.visible, p.queue.Busy())
}

func fixtureLiveQuick(ctx context.Context, client *api.Client, theme string, root func(string)) *View {
	session := win.NewPanel(ctx, client, config.State{}, previewhost.Originals)
	p := NewView(opening.New(session.Browser), session.Queue, theme, root)
	p.Start()
	return p
}

func fixtureQueue() panelmodel.Queue { return panelapp.New(nil) }

func editFixtureSearch(d *opening.Binding, text string) {
	d.Browse.Search.Buffer = text
	end := len([]rune(text))
	d.Browse.Search.Change(d.Browse, end, end)
}

func setFixtureLanguage(d *opening.Binding, locale string) {
	d.Browse.Language = locale
	d.Settings.View().Config.Desktop.Language = locale
}

func fixtureSession(l *opening.Binding) *win.Session { return l.Events.(*win.Session) }

func deviceByID(d *opening.Binding, id string) *browse.Source {
	for i := range d.Browse.Sources {
		if d.Browse.Sources[i].ID == id {
			return &d.Browse.Sources[i]
		}
	}
	return nil
}
func newStaticLiveState() *opening.Binding {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	session := win.NewPanel(ctx, api.NewClient("/nonexistent-test-sock"), config.State{}, previewhost.Originals)
	l := opening.New(session.Browser)
	l.Browse.Loading = true
	l.Browse.Language = "zh-CN"
	return l
}
