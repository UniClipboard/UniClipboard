package config

import (
	"errors"

	"github.com/BurntSushi/toml"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/wire"
)

// configDocument accepts published TOML keys on read. Only Config is encoded.
type configDocument struct {
	Config
	Inbox  string `toml:"inbox"`
	Limits struct {
		MaxFileBytes  Size `toml:"max_file_bytes"`
		MaxTotalBytes Size `toml:"max_total_bytes"`
	} `toml:"limits"`
	FileCache struct {
		MaxBytes Size `toml:"max_bytes"`
	} `toml:"file_cache"`
	History struct {
		History
		MaxBytes Size `toml:"max_bytes"`
	} `toml:"history"`
}

// LegacyCrossNetworkFileLimit maps positive old file limits to the smallest
// applicable new limit. Old zero meant no extra restriction.
func LegacyCrossNetworkFileLimit(values ...Size) Size {
	limit := Size(wire.DefaultCrossNetworkFileMaxBytes)
	for _, value := range values {
		if value > 0 {
			limit = min(limit, value)
		}
	}
	return limit
}

// LegacyStorageBudget gives a configured history budget priority. The old
// cache budget applies only if it meets the new minimum.
func LegacyStorageBudget(history, cache Size) Size {
	if history > 0 {
		return min(max(history, engine.MinStorageMaxBytes), engine.HardStorageMaxBytes)
	}
	if cache >= engine.MinStorageMaxBytes {
		return min(cache, engine.HardStorageMaxBytes)
	}
	return engine.DefaultStorageMaxBytes
}

func (raw configDocument) normalize(md toml.MetaData) (Config, []string, error) {
	c := raw.Config
	c.History = raw.History.History
	tailcat := string(engineapi.BackendTailcat)
	backend := c.Plugins.Instances[tailcat]
	var warnings []string
	for _, old := range []struct {
		path    []string
		message string
	}{
		{[]string{"limits", "max_file_bytes"}, "limits.max_file_bytes -> sync.cross_network_file_max_bytes"},
		{[]string{"limits", "max_total_bytes"}, "limits.max_total_bytes -> sync.cross_network_file_max_bytes"},
		{[]string{"plugins", "instances", tailcat, "sync", "auto_file_max_bytes"}, `plugins.instances."builtin.tailcat".sync.auto_file_max_bytes -> sync.cross_network_file_max_bytes`},
		{[]string{"history", "max_bytes"}, "history.max_bytes -> storage.max_bytes"},
		{[]string{"file_cache", "max_bytes"}, "file_cache.max_bytes -> storage.max_bytes"},
		{[]string{"inbox"}, "inbox -> storage.inbox"},
	} {
		if md.IsDefined(old.path...) {
			warnings = append(warnings, old.message)
		}
	}
	if raw.Limits.MaxFileBytes < 0 || raw.Limits.MaxTotalBytes < 0 || backend.Sync.AutoFileMaxBytes < 0 {
		return Config{}, nil, errors.New("deprecated file size limits must be nonnegative")
	}
	if raw.History.MaxBytes < 0 || raw.History.MaxBytes > engine.HardStorageMaxBytes ||
		raw.FileCache.MaxBytes < 0 || raw.FileCache.MaxBytes > engine.HardStorageMaxBytes {
		return Config{}, nil, errors.New("deprecated storage budgets must be between 0 and 8GiB")
	}
	if !md.IsDefined("sync", "cross_network_file_max_bytes") {
		c.Sync.CrossNetworkFileMaxBytes = LegacyCrossNetworkFileLimit(raw.Limits.MaxFileBytes, raw.Limits.MaxTotalBytes, backend.Sync.AutoFileMaxBytes)
	}
	if md.IsDefined("plugins", "instances", tailcat, "sync", "auto_file_max_bytes") {
		backend.Sync.AutoFileMaxBytes = 0
		c.Plugins.Instances[tailcat] = backend
	}
	if !md.IsDefined("storage", "max_bytes") {
		c.Storage.MaxBytes = LegacyStorageBudget(raw.History.MaxBytes, raw.FileCache.MaxBytes)
	}
	if c.Storage.MaxBytes == 0 {
		c.Storage.MaxBytes = engine.DefaultStorageMaxBytes
	}
	if !md.IsDefined("storage", "inbox") {
		c.Storage.Inbox = raw.Inbox
	}
	if c.Sync.Relay.MaxBytes > wire.HardRelayMaxBytes {
		c.Sync.Relay.MaxBytes = wire.HardRelayMaxBytes
		warnings = append(warnings, "sync.relay.max_bytes -> maximum 100 MiB")
	}
	return c, warnings, nil
}
