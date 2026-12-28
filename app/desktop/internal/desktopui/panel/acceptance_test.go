package panel

import (
	"os"
	"testing"
)

func TestDesktopAcceptance(t *testing.T) {
	if os.Getenv("UNIC_DESKTOP_E2E") != "1" {
		t.Skip("run make desktop-e2e")
	}
	t.Run("quick-panel", scenarioQuickPanel)
	t.Run("quick-panel-screenshots", scenarioQuickPanelScreenshots)
}
