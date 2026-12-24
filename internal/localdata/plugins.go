package localdata

import "github.com/uniclipboard/unic/plugin"

// SyncBackendInfo identifies a running configured transport without addresses.
type SyncBackendInfo struct {
	State            string `json:"state"`
	ID               string `json:"id"`
	ImplementationID string `json:"implementation_id"`
	TransportKind    string `json:"transport_kind"`
	Pairing          bool   `json:"pairing"`
	ExternalChannels bool   `json:"external_channels"`
}

type PluginActionInfo struct {
	ID          string   `json:"id"`
	Key         string   `json:"key"`
	Title       string   `json:"title"`
	Accepts     []string `json:"accepts,omitempty"`
	Placements  []string `json:"placements,omitempty"`
	PostActions []string `json:"post_actions,omitempty"`
	TimeoutMS   int64    `json:"timeout_ms,omitempty"`
}

// PluginText is one language's display text declared by the plugin manifest.
type PluginText struct {
	Name    string `json:"name,omitempty"`
	Summary string `json:"summary,omitempty"`
}

type PluginInfo struct {
	plugin.HostRequirements
	Incompatible     string                       `json:"incompatible,omitempty"`
	Management       []plugin.ManagementOperation `json:"management,omitempty"`
	ImplementationID string                       `json:"implementation_id"`
	Name             string                       `json:"name,omitempty"`
	Icon             string                       `json:"icon,omitempty"`
	IconPNG          []byte                       `json:"icon_png,omitempty"`
	Summary          string                       `json:"summary,omitempty"`
	I18N             map[string]PluginText        `json:"i18n,omitempty"`
	Capabilities     []string                     `json:"capabilities"`
	ProcessorStage   string                       `json:"processor_stage,omitempty"`
	TransportKind    string                       `json:"transport_kind,omitempty"`
	ExternalChannels bool                         `json:"external_channels,omitempty"`
	ID               string                       `json:"id"`
	Version          string                       `json:"version"`
	Kind             string                       `json:"kind"`
	Source           string                       `json:"source"`
	Repository       string                       `json:"repository,omitempty"`
	Commit           string                       `json:"commit,omitempty"`
	HasPrevious      bool                         `json:"has_previous,omitempty"`
	PreviousVersion  string                       `json:"previous_version,omitempty"`
	Events           []string                     `json:"events,omitempty"`
	Actions          []PluginActionInfo           `json:"actions,omitempty"`
	Configured       bool                         `json:"configured_enabled"`
	RunningVersion   string                       `json:"running_version,omitempty"`
	LiveStart        bool                         `json:"live_start,omitempty"`
	HasSettings      bool                         `json:"has_settings"`
	NeedsSettings    bool                         `json:"needs_settings,omitempty"`
	Restart          bool                         `json:"restart_required"`
}

// MarketplaceAsset describes one verified platform asset before installation.
type MarketplaceAsset struct {
	MinimumOS        string   `json:"minimum_os,omitempty"`
	RuntimeLibraries []string `json:"runtime_libraries,omitempty"`
}

type MarketplaceEntry struct {
	Assets             map[string]MarketplaceAsset `json:"assets,omitempty"`
	LatestIncompatible string                      `json:"latest_incompatible,omitempty"`
	plugin.HostRequirements
	Platforms          []string                   `json:"platforms,omitempty"`
	Incompatible       string                     `json:"incompatible,omitempty"`
	LatestVersion      string                     `json:"latest_version,omitempty"`
	LatestRequirements *plugin.HostRequirements   `json:"latest_requirements,omitempty"`
	ID                 string                     `json:"id"`
	Name               string                     `json:"name"`
	Icon               string                     `json:"icon,omitempty"`
	IconPNG            []byte                     `json:"icon_png,omitempty"`
	Author             string                     `json:"author"`
	Official           bool                       `json:"official,omitempty"`
	Category           string                     `json:"category"`
	Version            string                     `json:"version"`
	Summary            string                     `json:"summary"`
	Description        string                     `json:"description,omitempty"`
	Highlights         []string                   `json:"highlights,omitempty"`
	HowTo              []string                   `json:"how_to,omitempty"`
	Privacy            string                     `json:"privacy,omitempty"`
	ZeroConfig         bool                       `json:"zero_config,omitempty"`
	Repository         string                     `json:"repository"`
	Ref                string                     `json:"ref,omitempty"`
	Path               string                     `json:"path,omitempty"`
	BuildFallback      bool                       `json:"build_fallback,omitempty"`
	Capabilities       []string                   `json:"capabilities,omitempty"`
	I18N               map[string]MarketplaceText `json:"i18n,omitempty"`
}

// MarketplaceText overrides display-only catalog fields for one language.
// Empty fields use the catalog's default text.
type MarketplaceText struct {
	Name        string   `json:"name,omitempty"`
	Author      string   `json:"author,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	Description string   `json:"description,omitempty"`
	Highlights  []string `json:"highlights,omitempty"`
	HowTo       []string `json:"how_to,omitempty"`
	Privacy     string   `json:"privacy,omitempty"`
}

type PluginMarketplace struct {
	ServiceVersion string             `json:"service_version,omitempty"`
	DesktopVersion string             `json:"desktop_version,omitempty"`
	Version        int                `json:"version"`
	Source         string             `json:"source"`
	UpdatedAt      string             `json:"updated_at,omitempty"`
	Warning        string             `json:"warning,omitempty"`
	Plugins        []MarketplaceEntry `json:"plugins"`
}
