package plugin

// HostRequirements belongs to distribution metadata, outside the RPC handshake.
type HostRequirements struct {
	MinServiceVersion string `toml:"min_service_version" json:"min_service_version,omitempty"`
	MinDesktopVersion string `toml:"min_desktop_version" json:"min_desktop_version,omitempty"`
}
