// Package diagnostics defines diagnostic preferences and read-only status values.
package diagnostics

type Logging struct {
	Level string `toml:"level" json:"level"`
}
type Logs struct {
	Enabled bool   `toml:"enabled" json:"enabled"`
	Level   string `toml:"level" json:"level"`
}
type Metrics struct {
	Enabled bool `toml:"enabled" json:"enabled"`
}
type Traces struct {
	Enabled bool `toml:"enabled" json:"enabled"`
}
type Analytics struct {
	Enabled bool `toml:"enabled" json:"enabled"`
}
type Telemetry struct {
	Enabled   bool      `toml:"enabled" json:"enabled"`
	Endpoint  string    `toml:"endpoint" json:"endpoint"`
	Logs      Logs      `toml:"logs" json:"logs"`
	Metrics   Metrics   `toml:"metrics" json:"metrics"`
	Analytics Analytics `toml:"analytics" json:"analytics"`
	Traces    Traces    `toml:"traces" json:"traces"`
}

type LevelState struct {
	Configured string `json:"configured_level"`
	Effective  string `json:"effective_level"`
	Source     string `json:"source"`
	Expires    *int64 `json:"expires_at_ms"`
	Dropped    uint64 `json:"dropped_records"`
}
type LogLevelState struct {
	Local         LevelState `json:"local"`
	Remote        LevelState `json:"remote"`
	Enabled       bool       `json:"telemetry_enabled"`
	RemoteEnabled bool       `json:"remote_logs_enabled"`
}
type SignalState struct {
	Requested bool    `json:"requested_enabled"`
	State     string  `json:"state"`
	Error     *string `json:"last_error_code"`
	Dropped   uint64  `json:"dropped_records"`
	Failures  uint64  `json:"export_failures"`
}
type AnalyticsState struct {
	SignalState
	Pending int64 `json:"pending_records"`
}
type TelemetryState struct {
	Configured bool           `json:"configured_enabled"`
	Effective  bool           `json:"effective_enabled"`
	Restart    []string       `json:"restart_required"`
	Credential bool           `json:"credential_configured"`
	Logs       SignalState    `json:"logs"`
	Metrics    SignalState    `json:"metrics"`
	Analytics  AnalyticsState `json:"analytics"`
	Traces     SignalState    `json:"traces"`
}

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
