package desktopmodel

type UpdateStage uint8

const (
	UpdateChecking UpdateStage = iota
	UpdateCurrent
	UpdateFailed
	UpdateAvailable
	UpdateDownloading
	UpdateInstalling
	UpdateReady
	UpdateUnavailable
)

type UpdateAction string

const (
	UpdateRetry                    UpdateAction = "retry"
	UpdateDownload                 UpdateAction = "download"
	UpdateSkip                     UpdateAction = "skip"
	UpdateLater                    UpdateAction = "later"
	UpdateRestart                  UpdateAction = "restart"
	UpdateClose                    UpdateAction = "close"
	UpdateToggleAutomaticDownloads UpdateAction = "automatic-downloads"
)

type UpdateState struct {
	Stage              UpdateStage
	Received, Total    int64
	Version, Notes     string
	AutomaticDownloads bool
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
