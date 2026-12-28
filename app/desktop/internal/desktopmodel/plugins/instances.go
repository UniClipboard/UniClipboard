package plugins

import (
	"fmt"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/internal/localdata"
)

type State uint8

const (
	Disabled State = iota
	Incompatible
	NeedsSettings
	Running
	Restarting
	BackendUnavailable
	Suspended
	NeedsRestart
)

func Status(item localdata.PluginInfo, backends []localdata.SyncBackendInfo) State {
	if item.Incompatible != "" {
		return Incompatible
	}
	if item.NeedsSettings {
		return NeedsSettings
	}
	if slices.Contains(item.Capabilities, "sync_backend") {
		for _, backend := range backends {
			if backend.ID != item.ID {
				continue
			}
			switch backend.State {
			case "running":
				return Running
			case "restarting":
				return Restarting
			case "unavailable":
				return BackendUnavailable
			case "suspended":
				return Suspended
			}
		}
	}
	if item.Restart && (item.Configured || item.RunningVersion != "") {
		return NeedsRestart
	}
	if item.RunningVersion != "" {
		return Running
	}
	return Disabled
}

func CanPair(item localdata.PluginInfo, backends []localdata.SyncBackendInfo) bool {
	return item.ExternalChannels && item.Configured && !item.Restart && Status(item, backends) == Running
}

func InstanceID(implID, draft string, existing []localdata.PluginInfo) string {
	if id := strings.TrimSpace(draft); id != "" {
		return id
	}
	used := make(map[string]bool, len(existing))
	for _, it := range existing {
		used[it.ID] = true
	}
	for n := 2; n < 100; n++ {
		candidate := fmt.Sprintf("%s.%d", implID, n)
		if !used[candidate] {
			return candidate
		}
	}
	return implID + ".extra"
}
