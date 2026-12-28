package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// MaxSettingsBackupBytes bounds native backup reads and parser input.
const MaxSettingsBackupBytes = model.MaxSettingsBackupBytes
const settingsBackupFormat = "unic-portable-preferences"
const settingsBackupVersion = 2

// The explicit field list is intentionally independent of Config's full shape.
// Adding a private config field cannot silently expand the backup surface.
type portableSettings struct {
	portableSettingsCommon
	CrossNetworkFileMaxBytes config.Size `json:"sync.cross_network_file_max_bytes"`
	LanDirectEnabled         bool        `json:"sync.lan_direct.enabled"`
	StorageMaxBytes          config.Size `json:"storage.max_bytes"`
}

type portableSettingsCommon struct {
	Language          string `json:"desktop.language"`
	ColorMode         string `json:"desktop.color_mode"`
	TrayIcon          string `json:"desktop.tray_icon"`
	UpdateChannel     string `json:"desktop.update_channel"`
	SystemWindowFrame bool   `json:"desktop.system_window_frame"`
	Mode              string `json:"desktop.mode"`
	StartInBackground bool   `json:"desktop.start_in_background"`
	LoggingLevel      string `json:"logging.level"`
	TelemetryEnabled  bool   `json:"telemetry.enabled"`
	LogsEnabled       bool   `json:"telemetry.logs.enabled"`
	LogsLevel         string `json:"telemetry.logs.level"`
	MetricsEnabled    bool   `json:"telemetry.metrics.enabled"`
	TracesEnabled     bool   `json:"telemetry.traces.enabled"`
	AnalyticsEnabled  bool   `json:"telemetry.analytics.enabled"`
	SyncEnabled       bool   `json:"sync.enabled"`
	SyncAutomatic     bool   `json:"sync.automatic"`
	SyncOnRestore     bool   `json:"sync.on_restore"`
	SyncFiles         bool   `json:"sync.files"`
	SyncDirectories   bool   `json:"sync.directories.automatic"`
	HistoryCleanup    bool   `json:"history.auto_cleanup"`
	RetentionDays     int    `json:"history.retention_days"`
	MaxItems          int    `json:"history.max_items"`
}

type portableSettingsV1 struct {
	portableSettingsCommon
	HistoryBytes  config.Size `json:"history.max_bytes"`
	CacheBytes    config.Size `json:"file_cache.max_bytes"`
	MaxFileBytes  config.Size `json:"limits.max_file_bytes"`
	MaxTotalBytes config.Size `json:"limits.max_total_bytes"`
}

type BackupDocument struct {
	Format      string          `json:"format"`
	Version     int             `json:"version"`
	Preferences json.RawMessage `json:"preferences"`
}

type BackupChange = model.BackupChange
type BackupPreview struct {
	prefs    portableSettings
	revision string
	Changes  []BackupChange
}

func portableSettingsFrom(c config.Config) portableSettings {
	return portableSettings{
		Language: c.Desktop.Language, ColorMode: c.Desktop.ColorMode, TrayIcon: c.Desktop.TrayIcon, UpdateChannel: c.Desktop.UpdateChannel,
		SystemWindowFrame: c.Desktop.SystemWindowFrame, Mode: c.Desktop.Mode, StartInBackground: c.Desktop.StartInBackground,
		LoggingLevel: c.Logging.Level, TelemetryEnabled: c.Telemetry.Enabled, LogsEnabled: c.Telemetry.Logs.Enabled, LogsLevel: c.Telemetry.Logs.Level,
		MetricsEnabled: c.Telemetry.Metrics.Enabled, TracesEnabled: c.Telemetry.Traces.Enabled, AnalyticsEnabled: c.Telemetry.Analytics.Enabled,
		SyncEnabled: c.Sync.Enabled, SyncAutomatic: c.Sync.Automatic, SyncOnRestore: c.Sync.OnRestore, SyncFiles: c.Sync.Files, SyncDirectories: c.Sync.Directories.Automatic,
		HistoryCleanup: c.History.AutoCleanup, RetentionDays: c.History.RetentionDays, MaxItems: c.History.MaxItems,
		CrossNetworkFileMaxBytes: c.Sync.CrossNetworkFileMaxBytes,
		LanDirectEnabled:         c.Sync.LanDirect.Enabled,
		StorageMaxBytes:          c.Storage.MaxBytes,
	}
}

func (p portableSettings) apply(c config.Config) config.Config {
	c.Desktop.Language = p.Language
	c.Desktop.ColorMode = p.ColorMode
	c.Desktop.TrayIcon = p.TrayIcon
	c.Desktop.UpdateChannel = p.UpdateChannel
	c.Desktop.SystemWindowFrame = p.SystemWindowFrame
	c.Desktop.Mode = p.Mode
	c.Desktop.StartInBackground = p.StartInBackground
	c.Logging.Level = p.LoggingLevel
	c.Telemetry.Enabled = p.TelemetryEnabled
	c.Telemetry.Logs.Enabled = p.LogsEnabled
	c.Telemetry.Logs.Level = p.LogsLevel
	c.Telemetry.Metrics.Enabled = p.MetricsEnabled
	c.Telemetry.Traces.Enabled = p.TracesEnabled
	c.Telemetry.Analytics.Enabled = p.AnalyticsEnabled
	c.Sync.Enabled = p.SyncEnabled
	c.Sync.Automatic = p.SyncAutomatic
	c.Sync.OnRestore = p.SyncOnRestore
	c.Sync.Files = p.SyncFiles
	c.Sync.Directories.Automatic = p.SyncDirectories
	c.History.AutoCleanup = p.HistoryCleanup
	c.History.RetentionDays = p.RetentionDays
	c.History.MaxItems = p.MaxItems
	c.Sync.CrossNetworkFileMaxBytes = p.CrossNetworkFileMaxBytes
	c.Sync.LanDirect.Enabled = p.LanDirectEnabled
	c.Storage.MaxBytes = p.StorageMaxBytes
	return c
}

func EncodeBackup(c config.Config) ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, errors.New("settings are invalid")
	}
	preferences, err := json.Marshal(portableSettingsFrom(c))
	if err != nil {
		return nil, errors.New("cannot encode portable settings")
	}
	data, err := json.MarshalIndent(BackupDocument{Format: settingsBackupFormat, Version: settingsBackupVersion, Preferences: preferences}, "", "  ")
	if err != nil || len(data) >= MaxSettingsBackupBytes {
		return nil, errors.New("cannot encode portable settings")
	}
	return append(data, '\n'), nil
}

func decodeBackupJSON(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return errors.New("invalid settings backup")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("settings backup has trailing content")
	}
	return nil
}

func decodeBackupPreferences(data []byte, prefs any) error {
	if err := decodeBackupJSON(data, prefs); err != nil {
		return err
	}
	// Require every portable field. Missing values must never silently reset a
	// preference to Go's zero value. Unknown fields were rejected above.
	var incoming map[string]json.RawMessage
	if err := json.Unmarshal(data, &incoming); err != nil {
		return errors.New("invalid settings backup")
	}
	fields, err := json.Marshal(prefs)
	if err != nil {
		return errors.New("cannot inspect portable settings")
	}
	var expected map[string]json.RawMessage
	if err := json.Unmarshal(fields, &expected); err != nil {
		return errors.New("cannot inspect portable settings")
	}
	if len(incoming) != len(expected) {
		return errors.New("settings backup is incomplete")
	}
	for key := range expected {
		if value, ok := incoming[key]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return errors.New("settings backup is incomplete")
		}
	}
	return nil
}

func portablePreferences(doc BackupDocument, current config.Config) (portableSettings, error) {
	if doc.Format != settingsBackupFormat {
		return portableSettings{}, errors.New("unsupported settings backup")
	}
	switch doc.Version {
	case settingsBackupVersion:
		var prefs portableSettings
		err := decodeBackupPreferences(doc.Preferences, &prefs)
		return prefs, err
	case 1:
		var old portableSettingsV1
		if err := decodeBackupPreferences(doc.Preferences, &old); err != nil {
			return portableSettings{}, err
		}
		if old.HistoryBytes <= 0 || old.HistoryBytes > 8<<30 || old.CacheBytes <= 0 || old.CacheBytes > 8<<30 ||
			old.MaxFileBytes < 0 || old.MaxFileBytes > 4<<30 || old.MaxTotalBytes <= 0 || old.MaxTotalBytes > 4<<30 {
			return portableSettings{}, errors.New("settings backup values are invalid")
		}
		return portableSettings{
			portableSettingsCommon:   old.portableSettingsCommon,
			CrossNetworkFileMaxBytes: config.LegacyCrossNetworkFileLimit(old.MaxFileBytes, old.MaxTotalBytes),
			LanDirectEnabled:         current.Sync.LanDirect.Enabled,
			StorageMaxBytes:          config.LegacyStorageBudget(old.HistoryBytes, old.CacheBytes),
		}, nil
	default:
		return portableSettings{}, errors.New("unsupported settings backup")
	}
}

func PreviewBackup(data []byte, current config.State) (*BackupPreview, error) {
	if len(data) == 0 || len(data) > MaxSettingsBackupBytes || current.Revision == "" || current.Error != "" {
		return nil, errors.New("settings backup or current configuration is unavailable")
	}
	var doc BackupDocument
	if err := decodeBackupJSON(data, &doc); err != nil {
		return nil, err
	}
	prefs, err := portablePreferences(doc, current.Config)
	if err != nil {
		return nil, err
	}
	merged := prefs.apply(current.Config)
	if err := merged.Validate(); err != nil {
		return nil, errors.New("settings backup values are invalid")
	}
	previous, _ := json.Marshal(portableSettingsFrom(current.Config))
	var old map[string]json.RawMessage
	if err := json.Unmarshal(previous, &old); err != nil {
		return nil, errors.New("cannot inspect current settings")
	}
	result := &BackupPreview{prefs: prefs, revision: current.Revision}
	// Canonical typed serialization makes textual whitespace irrelevant.
	currentValues, err := json.Marshal(prefs)
	if err != nil {
		return nil, errors.New("cannot inspect portable settings")
	}
	var canonical map[string]json.RawMessage
	if err := json.Unmarshal(currentValues, &canonical); err != nil {
		return nil, errors.New("cannot inspect portable settings")
	}
	for key, value := range canonical {
		if !bytes.Equal(old[key], value) {
			result.Changes = append(result.Changes, BackupChange{Key: key, Before: string(old[key]), After: string(value)})
		}
	}
	sort.Slice(result.Changes, func(i, j int) bool { return result.Changes[i].Key < result.Changes[j].Key })
	return result, nil
}

// ConfirmBackup binds the user's review to the original revision. Only the
// allowlisted values are retained in the preview and reapplied on acceptance.
func (s *Session) ConfirmBackup(preview *BackupPreview) (model.Edit, error) {
	if s.saved.Revision != preview.revision || s.needsRead || s.pending != nil {
		return nil, conflict()
	}
	if err := preview.prefs.apply(s.saved.Config).Validate(); err != nil {
		return nil, errors.New("settings backup values are invalid")
	}
	prefs := preview.prefs
	return edit{apply: func(c *config.Config) { *c = prefs.apply(*c) }}.At(preview.revision), nil
}

func (p *BackupPreview) Preferences() portableSettings { return p.prefs }

// Backup binds the picker and review to the same service revision.
func (s *Session) Backup() model.Backup {
	current := *s.Current()
	return model.Backup{
		Export: func() ([]byte, error) { return EncodeBackup(current.Config) },
		Preview: func(data []byte) (*model.BackupPreview, error) {
			p, err := PreviewBackup(data, current)
			if err != nil {
				return nil, err
			}
			return &model.BackupPreview{Changes: p.Changes,
				Confirm: func() (model.Edit, error) { return s.ConfirmBackup(p) }}, nil
		},
	}
}
