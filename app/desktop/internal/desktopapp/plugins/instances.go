package plugins

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	api "github.com/uniclipboard/unic/internal/localapi"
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

func Status(item api.PluginInfo, backends []api.SyncBackendInfo) State {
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

func CanPair(item api.PluginInfo, backends []api.SyncBackendInfo) bool {
	return item.ExternalChannels && item.Configured && !item.Restart && Status(item, backends) == Running
}

// Enabled chooses one mutation. Live-start instances use the running service.
// Other edits share the ordinary revision-aware settings writer.
func Enabled(client *api.Client, item api.PluginInfo, on bool) (*settings.Edit, func(context.Context) (api.PluginInfo, error)) {
	if on && item.Incompatible != "" {
		return nil, nil
	}
	id := item.ID
	if item.LiveStart && on != (item.RunningVersion != "") {
		return nil, func(ctx context.Context) (api.PluginInfo, error) {
			if on {
				return client.StartPlugin(ctx, id)
			}
			return client.StopPlugin(ctx, id)
		}
	}
	edit := settings.ExternalPluginEnabled(id, on)
	return &edit, nil
}

// Preserve the immutable list observed by the workspace until a fresh read.
func ApplyEnabled(items []api.PluginInfo, id string, on bool, live *api.PluginInfo) []api.PluginInfo {
	i := slices.IndexFunc(items, func(p api.PluginInfo) bool { return p.ID == id })
	if i < 0 {
		return items
	}
	next := slices.Clone(items)
	if live != nil {
		next[i] = *live
	} else {
		next[i].Configured = on
	}
	return next
}

func InstanceID(implID, draft string, existing []api.PluginInfo) string {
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
