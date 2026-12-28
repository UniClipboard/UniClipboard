package desktophost

import "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"

type RoleStatus struct {
	PanelPID             int                       `json:"panel_pid,omitempty"`
	Ready                bool                      `json:"ready"`
	SetupRequired        bool                      `json:"setup_required"`
	Paused               bool                      `json:"paused,omitempty"`
	Visible              bool                      `json:"visible"`
	Focused              bool                      `json:"focused,omitempty"`
	ServicePID           int                       `json:"service_pid"`
	Shortcut             ShortcutStatus            `json:"shortcut"`
	LoginEnabled         bool                      `json:"login_enabled"`
	LoginError           string                    `json:"login_error"`
	Updates              desktopmodel.UpdateStatus `json:"updates"`
	ClipboardUnavailable bool                      `json:"clipboard_unavailable,omitempty"`
}

type ShortcutStatus struct {
	Requested string                          `json:"requested"`
	Effective string                          `json:"effective"`
	Error     string                          `json:"error"`
	Conflicts []desktopmodel.ShortcutConflict `json:"conflicts,omitempty"`
}
