package desktophost

type RoleStatus struct {
	PanelPID             int            `json:"panel_pid,omitempty"`
	Ready                bool           `json:"ready"`
	SetupRequired        bool           `json:"setup_required"`
	Paused               bool           `json:"paused,omitempty"`
	Visible              bool           `json:"visible"`
	Focused              bool           `json:"focused,omitempty"`
	ServicePID           int            `json:"service_pid"`
	Shortcut             ShortcutStatus `json:"shortcut"`
	LoginEnabled         bool           `json:"login_enabled"`
	LoginError           string         `json:"login_error"`
	Updates              UpdateStatus   `json:"updates"`
	ClipboardUnavailable bool           `json:"clipboard_unavailable,omitempty"`
}

type UpdateStatus struct {
	Supported          bool   `json:"supported"`
	Owner              string `json:"owner"`
	AutoCheckUpdate    bool   `json:"auto_check_update"`
	AutoDownloadUpdate bool   `json:"auto_download_update"`
	AvailableVersion   string `json:"available_version,omitempty"`
}

type UpdatePrefsRequest struct {
	AutoCheckUpdate    *bool `json:"auto_check_update,omitempty"`
	AutoDownloadUpdate *bool `json:"auto_download_update,omitempty"`
}

type ShortcutConflict struct {
	ActionID string `json:"action_id"`
	Binding  string `json:"binding"`
}

type ShortcutStatus struct {
	Requested string             `json:"requested"`
	Effective string             `json:"effective"`
	Error     string             `json:"error"`
	Conflicts []ShortcutConflict `json:"conflicts,omitempty"`
}
