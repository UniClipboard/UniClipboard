package audit

import (
	"os"
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

// TestDesktopAcceptance is called by the canonical Desktop runner.
func TestDesktopAcceptance(t *testing.T) {
	if os.Getenv("UNIC_DESKTOP_E2E") != "1" {
		t.Skip("run make desktop-e2e")
	}
	t.Run("audit-perf-view", scenarioAuditPerfView)
}

// The software renderer consumes supplied observations without constructing a
// Desktop or service. The window driver separately covers routes and visits.
type performanceView struct {
	*Page
	dark     bool
	language string
}

func performanceFixture(theme string) *performanceView {
	v := &performanceView{dark: theme == "dark", language: "zh-CN"}
	v.Page = &Page{host: Host{
		Translate:   func(s string) string { return i18n.Translate(v.language, s) },
		CanWrite:    func() bool { return true },
		BuiltinName: func(string) string { return "" },
	}}
	return v
}

func (v *performanceView) view() {
	k := desktopkit.Kit{Dark: v.dark}
	k.ScaledUiRoot(1, func() {
		ws := v.Workspace(k, frame.Layout{Scale: 1})
		k.SplitView(ws.Props, ws.Body).Key("workspace-shell")
		if ws.Overlay != nil {
			ws.Overlay()
		}
	})
}
