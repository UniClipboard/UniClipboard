package desktopui

import (
	"context"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"

	win "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
	panelui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/previewhost"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Whole-window acceptance supplies the same browser and queue as the native
// role. Only the test owns the service endpoint and the model observations.
type panelFixture struct {
	*panelui.View
	binding *opening.Binding
	session *win.Session
}

func fixtureLiveQuick(ctx context.Context, client *api.Client, theme string) panelFixture {
	s := win.NewPanel(ctx, client, config.State{}, previewhost.Originals)
	b := opening.New(s.Browser)
	p := panelui.NewView(b, s.Queue, theme, nil)
	p.Start()
	return panelFixture{View: p, binding: b, session: s.Events.(*win.Session)}
}

func newFixtureQuick(t *testing.T, theme string) panelFixture {
	t.Helper()
	client := api.NewClientWithHandler(demoapi.New(fixtures.Desktop(theme), "history"))
	p := fixtureLiveQuick(t.Context(), client, theme)
	t.Cleanup(p.binding.Events.Close)
	waitLiveService(t.Context(), t, "panel rows and device catalogue", func() bool {
		p.Poll()
		return p.binding.Browse.Loaded && len(p.binding.Browse.Sources) > 0
	})
	return p
}

func panelCommandKey() ui.Modifiers {
	if runtime.GOOS == "darwin" {
		return ui.Cmd
	}
	return ui.Ctrl
}

func (p panelFixture) openPreview(row int) {
	p.SelectRow(row)
	if id, _, _ := p.Preview(); id != "" {
		p.TogglePreview()
	}
	p.TogglePreview()
}

func (p panelFixture) displayedPreview() string {
	id, _, _ := p.Preview()
	return id
}
