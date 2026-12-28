// Package settings describes the values a desktop form can review and the
// actions it can request. The service document stays with its owner.
package settings

import (
	"github.com/uniclipboard/unic/internal/diagnostics"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
	"github.com/uniclipboard/unic/internal/preferences"
)

type Snapshot struct {
	Revision, Error, ApplyError string
	RestartRequired             []string
	ResolvedInbox               string
	Config                      Fields
}

// Fields is borrowed read-only. A form takes a value copy for its draft.
// There is no document path, service address, relay key or plugin payload.
type Fields struct {
	Desktop      preferences.Desktop
	DeviceName   string
	AuditEnabled bool
	Logging      diagnostics.Logging
	Telemetry    diagnostics.Telemetry
	History      preferences.History
	Storage      preferences.Storage
	ExternalAPI  preferences.ExternalAPI
	Sync         Sync
	Plugins      Plugins
}

type Sync struct {
	Enabled, Automatic, OnRestore, Files bool
	Directories                          preferences.DirectorySync
	LanDirect                            preferences.LanDirect
	TransportPolicy                      preferences.TransportPolicy
	CrossNetworkFileMaxBytes             preferences.Size
	Relay                                Relay
}

type Relay struct {
	DefaultURL                    string
	Enabled                       bool
	URL                           string
	AccessKeySet, EnvAccessKeySet bool
	OfficialMode                  *bool
	MaxBytes                      preferences.Size
}

// Review changes with the complete plugin section, including private fields
// that the controls never receive. An unrelated preference edit preserves it.
type Plugins struct {
	Review             uint64
	Instances          map[string]Instance
	Order              []string
	OnError, MirrorURL string
}

type Instance struct {
	Enabled                                  *bool
	Sync                                     preferences.BackendSync
	OnError                                  string
	Rules                                    []builtinclassify.Rule
	DisabledDefaultTags, EnabledOptionalTags []string
	Preview                                  *builtinpreview.Settings
	Security                                 *builtinsecurity.Settings
}

func (c Fields) PluginEnabled(id string) bool {
	on := c.Plugins.Instances[id].Enabled
	return on == nil || *on
}
