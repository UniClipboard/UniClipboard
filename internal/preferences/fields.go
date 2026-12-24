package preferences

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Size is a byte count written as an integer or as a string like "512MB".
type Size int64

func (s *Size) UnmarshalTOML(v any) error {
	switch v := v.(type) {
	case int64:
		*s = Size(v)
		return nil
	case string:
		n, err := ParseSize(v)
		*s = Size(n)
		return err
	}
	return errors.New(`must be a number of bytes or a string like "512MB"`)
}

// ParseSize parses "123", "64KB", "512MB", "2GiB" (units are powers of 1024).
func ParseSize(str string) (int64, error) {
	t := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(str), " ", ""))
	mult := int64(1)
	for _, u := range []struct {
		suf string
		m   int64
	}{{"KIB", 1 << 10}, {"MIB", 1 << 20}, {"GIB", 1 << 30}, {"KB", 1 << 10}, {"MB", 1 << 20}, {"GB", 1 << 30}, {"B", 1}} {
		if prefix, ok := strings.CutSuffix(t, u.suf); ok {
			mult, t = u.m, prefix
			break
		}
	}
	n, err := strconv.ParseInt(t, 10, 64)
	if err != nil || n < 0 || n > (1<<62)/mult {
		return 0, fmt.Errorf("invalid size %q", str)
	}
	return n * mult, nil
}

// ExternalAPI configures the optional HTTP clipboard listener.
// Listening and ListenError are runtime-only status fields populated by the
// service on ConfigState and never written to config.toml.
type ExternalAPI struct {
	Enabled     bool   `toml:"enabled" json:"enabled"`
	Listen      string `toml:"listen" json:"listen"`
	AllowRead   bool   `toml:"allow_read" json:"allow_read"`
	AllowWrite  bool   `toml:"allow_write" json:"allow_write"`
	Listening   bool   `toml:"-" json:"listening,omitempty"`
	ListenError string `toml:"-" json:"listen_error,omitempty"`
}

// History configures live cleanup.
type History struct {
	AutoCleanup   bool     `toml:"auto_cleanup" json:"auto_cleanup"`
	RetentionDays int      `toml:"retention_days" json:"retention_days"`
	MaxItems      int      `toml:"max_items" json:"max_items"`
	ExcludedTags  []string `toml:"excluded_tags" json:"excluded_tags"`
}

// Storage sets the application storage budget and user-managed receive directory.
type Storage struct {
	MaxBytes Size   `toml:"max_bytes" json:"max_bytes"`
	Inbox    string `toml:"inbox" json:"inbox"`
}

type DirectorySync struct {
	Automatic bool `toml:"automatic" json:"automatic"`
}

type LanDirect struct {
	Enabled bool `toml:"enabled" json:"enabled"`
}

// TransportPolicy restricts outbound data-plane transport routes when Enabled is true.
// P2P, Cloud, and LanDirect may be combined freely; at least one must be true when Enabled is true.
type TransportPolicy struct {
	Enabled   bool `toml:"enabled" json:"enabled"`
	P2P       bool `toml:"p2p" json:"p2p"`
	Cloud     bool `toml:"cloud" json:"cloud"`
	LanDirect bool `toml:"lan_direct" json:"lan_direct"`
}

// BackendSync is one backend's standard sync policy. Omitted booleans mean
// true; AutoFileMaxBytes 0 means no extra threshold for automatic sends.
type BackendSync struct {
	Text             *bool `toml:"text" json:"text,omitempty"`
	Images           *bool `toml:"images" json:"images,omitempty"`
	Files            *bool `toml:"files" json:"files,omitempty"`
	AutoFileMaxBytes Size  `toml:"auto_file_max_bytes,omitzero" json:"auto_file_max_bytes,omitempty"`
}

// OfficialPluginMirrorURL is the default plugin download source.
const OfficialPluginMirrorURL = "https://plugins.uniclipboard.app"
