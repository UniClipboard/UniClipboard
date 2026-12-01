package benchstartup

const DirectoryEnv = "UNIC_BENCH_STARTUP_DIR"

type Stage string

const (
	TrayEntered    Stage = "tray-entered"
	TrayReady      Stage = "tray-ready"
	ServiceStart   Stage = "service-start"
	ServiceReady   Stage = "service-ready"
	GUIRequested   Stage = "gui-requested"
	HistoryStart   Stage = "history-start"
	QueryStart     Stage = "query-start"
	QueryReady     Stage = "query-ready"
	MetadataReady  Stage = "metadata-ready"
	HistoryApplied Stage = "history-applied"
)

type Event struct {
	PID      int   `json:"pid"`
	UnixNano int64 `json:"unix_nano"`
}
