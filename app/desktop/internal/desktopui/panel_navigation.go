package desktopui

import (
	"strings"
)

// OpenFromPanel navigates the main window to a route requested by the quick
// panel, tray menu, or a clicked system notification.
func (s *Desktop) OpenFromPanel(action string) {
	switch {
	case action == "settings:workspace":
		s.d.switchWorkspace("settings")
	case action == "settings":
		s.d.openSettingsSection("quickPanel")
	case action == "settings:drop":
		s.d.openSettingsSection("drop")
	case action == "settings:notifications":
		s.d.openSettingsSection("notifications")
	case action == "devices":
		s.d.openPendingDevice("")
	case strings.HasPrefix(action, "devices:"):
		s.d.openPendingDevice(strings.TrimPrefix(action, "devices:"))
	case action == "main":
		s.d.setWorkspace("history")
	}
}

func (s *Desktop) SetDropOpener(open func()) {
	s.d.nativeSettings.OpenDrop = open
}

// SetQuickPanelOpener delegates opening the independent panel window to the host.
func (s *Desktop) SetQuickPanelOpener(open func(theme string)) {
	s.d.nativeSettings.OpenPanel = func() { open(s.d.theme) }
}

// OpenQuickPanel uses the same target capture path for tray and global activation.
func (s *Desktop) OpenQuickPanel() {
	if s.d.nativeSettings.OpenPanel != nil {
		s.d.nativeSettings.OpenPanel()
	}
}
