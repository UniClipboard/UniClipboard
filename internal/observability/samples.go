package observability

// QuickPanelSample holds a bounded, anonymous Quick Panel telemetry sample
// submitted over the local socket to unicd.
type QuickPanelSample struct {
	Event             string   `json:"event"`
	Trigger           string   `json:"trigger,omitempty"`
	Warmth            string   `json:"warmth,omitempty"`
	Action            string   `json:"action,omitempty"`
	Milestone         string   `json:"milestone,omitempty"`
	Stage             string   `json:"stage,omitempty"`
	Kind              string   `json:"kind,omitempty"`
	Result            string   `json:"result,omitempty"`
	Code              string   `json:"code,omitempty"`
	Reason            string   `json:"reason,omitempty"`
	Outcome           string   `json:"outcome,omitempty"`
	Mode              string   `json:"mode,omitempty"`
	ContentKind       string   `json:"content_kind,omitempty"`
	UsedSearch        *bool    `json:"used_search,omitempty"`
	UsedFilter        *bool    `json:"used_filter,omitempty"`
	DurationSeconds   *float64 `json:"duration_seconds,omitempty"`
	PlacementMode     string   `json:"placement_mode,omitempty"`
	PlacementFallback string   `json:"placement_fallback,omitempty"`
}

// ResourceSample holds a bounded, anonymous process resource measurement for
// one observation window.
type ResourceSample struct {
	ProcessRole           string  `json:"process_role"`
	AppState              string  `json:"app_state"`
	PowerSource           string  `json:"power_source,omitempty"`
	WindowSeconds         float64 `json:"window_seconds"`
	CPUSeconds            float64 `json:"cpu_seconds"`
	CPUProbeStatus        string  `json:"cpu_probe_status,omitempty"`
	SleepJumped           bool    `json:"sleep_jumped,omitempty"`
	MemoryFootprintBytes  uint64  `json:"memory_footprint_bytes,omitempty"`
	MemoryProbeStatus     string  `json:"memory_probe_status,omitempty"`
	GoHeapBytes           uint64  `json:"go_heap_bytes,omitempty"`
	Wakeups               uint64  `json:"wakeups,omitempty"`
	WakeupsProbeStatus    string  `json:"wakeups_probe_status,omitempty"`
	ContextSwitches       uint64  `json:"context_switches,omitempty"`
	ContextSwitchesStatus string  `json:"context_switches_probe_status,omitempty"`
}

// PowerSample holds mobile power-proxy and system-level readings.
type PowerSample struct {
	ProcessRole        string   `json:"process_role"`
	AppState           string   `json:"app_state"`
	PowerSource        string   `json:"power_source"`
	TxBytes            *int64   `json:"tx_bytes,omitempty"`
	RxBytes            *int64   `json:"rx_bytes,omitempty"`
	NetworkProbeStatus string   `json:"network_probe_status,omitempty"`
	ThermalLevel       string   `json:"thermal_level,omitempty"`
	ThermalSeconds     float64  `json:"thermal_seconds,omitempty"`
	ThermalProbeStatus string   `json:"thermal_probe_status,omitempty"`
	BgMode             string   `json:"bg_mode,omitempty"`
	ScreenState        string   `json:"screen_state,omitempty"`
	MulticastLock      *bool    `json:"multicast_lock,omitempty"`
	BgModeSeconds      float64  `json:"bg_mode_seconds,omitempty"`
	BatteryDrainRate   *float64 `json:"battery_drain_rate,omitempty"`
	LowPowerMode       *bool    `json:"low_power_mode,omitempty"`
	BatteryProbeStatus string   `json:"battery_probe_status,omitempty"`
}

// MetricKitReport holds sanitized 24-hour iOS MetricKit summaries from the main app.
type MetricKitReport struct {
	CPUSeconds                   *float64 `json:"cpu_seconds,omitempty"`
	WifiTxBytes                  *int64   `json:"wifi_tx_bytes,omitempty"`
	WifiRxBytes                  *int64   `json:"wifi_rx_bytes,omitempty"`
	CellularTxBytes              *int64   `json:"cellular_tx_bytes,omitempty"`
	CellularRxBytes              *int64   `json:"cellular_rx_bytes,omitempty"`
	PeakMemoryBytes              *uint64  `json:"peak_memory_bytes,omitempty"`
	ForegroundSeconds            *float64 `json:"foreground_seconds,omitempty"`
	BackgroundSeconds            *float64 `json:"background_seconds,omitempty"`
	ScrollHitchTimeRatioMsPerSec *float64 `json:"scroll_hitch_time_ratio_ms_per_sec,omitempty"`
	AppHangCount                 *int64   `json:"app_hang_count,omitempty"`
	AppHangP95Ms                 *float64 `json:"app_hang_p95_ms,omitempty"`
}
