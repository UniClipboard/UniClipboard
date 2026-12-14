package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/luaplugin"
	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// LuaSpec declares one host-supplied Lua plugin.
type LuaSpec struct {
	ID             string
	Version        string
	APIVersion     int
	Capabilities   []string
	ProcessorStage string
	Source         string
	Config         plugin.Config
	Disabled       bool
	Events         []string
	OnError        string
}

// InstanceSpec is one configured plugin instance in processing order.
type InstanceSpec struct {
	ID                 ids.Plugin
	Plugin             plugin.Plugin
	Process            *ProcessSpec
	Config             plugin.Config
	Disabled           bool
	ImageFilesAsImages bool
	Events             []string
	Builtin            bool
	OnError            string
}

// ProcessSpec describes an out-of-process Go plugin executable.
type ProcessSpec struct {
	Path    string
	SHA256  string
	Args    []string
	Env     []string
	Dir     string
	Spec    plugin.Spec
	Options pluginproc.Options
}

// SupportsLiveStart reports whether an external process can be added or stopped
// live without rebuilding the processing chain or peer session registry.
func SupportsLiveStart(spec plugin.Spec) bool {
	if len(spec.Capabilities) == 0 {
		return false
	}
	if len(spec.Capabilities) == 1 && spec.Capabilities[0] == plugin.CapSyncBackend {
		return spec.ExternalChannels && spec.TransportKind == plugin.TransportObjectStore
	}
	for _, c := range spec.Capabilities {
		if c != plugin.CapAction && c != plugin.CapEnricher {
			return false
		}
	}
	return true
}

// CanStartLive reports whether an InstanceSpec qualifies for live start/replacement.
func (in InstanceSpec) CanStartLive() bool {
	return in.Process != nil && in.Plugin == nil && !in.Builtin && !in.Disabled && SupportsLiveStart(in.Process.Spec)
}

// InvalidPlugin formats a plugin validation error without leaking secrets.
func InvalidPlugin(id, why string) *fault.Error {
	return fault.New(fault.InvalidArgument, fmt.Sprintf("plugin %q: %s", id, why))
}

// LuaInstances builds plugin instances from Lua specs.
func LuaInstances(specs []LuaSpec) ([]InstanceSpec, *fault.Error) {
	var out []InstanceSpec
	for _, s := range specs {
		if slices.Contains(s.Capabilities, plugin.CapSyncBackend) {
			return nil, InvalidPlugin(s.ID, "Lua cannot be a sync backend")
		}
		p, err := luaplugin.New(luaplugin.Spec{
			ID: s.ID, Version: s.Version, APIVersion: s.APIVersion,
			Capabilities: s.Capabilities, ProcessorStage: s.ProcessorStage, Source: s.Source,
		})
		if err != nil {
			code := fault.InvalidArgument
			if errors.Is(err, luaplugin.ErrResource) {
				code = fault.ResourceExhausted
			}
			return nil, fault.New(code, "Lua plugin "+s.ID+" could not be loaded")
		}
		out = append(out, InstanceSpec{
			Plugin: p, Config: s.Config, Disabled: s.Disabled, Events: s.Events, OnError: s.OnError,
		})
	}
	return out, nil
}

// ValidateSpec validates a plugin spec and its declared capabilities.
func ValidateSpec(s plugin.Spec, p plugin.Plugin, events []string, builtin, imageFilesAsImages, hasProcess bool, tailcatID string) ([]Action, *fault.Error) {
	switch {
	case !ValidID(s.ID):
		return nil, InvalidPlugin(s.ID, "invalid ID")
	case s.ID == tailcatID && !builtin:
		return nil, InvalidPlugin(s.ID, "builtin.tailcat is reserved")
	case s.ID == "builtin.preview" && !builtin:
		return nil, InvalidPlugin(s.ID, "builtin.preview is reserved")
	case s.ID == "builtin.security" && !builtin:
		return nil, InvalidPlugin(s.ID, "builtin.security is reserved")
	case s.APIVersion != 1:
		return nil, InvalidPlugin(s.ID, "unsupported API version")
	case s.Version == "" || len(s.Version) > 64:
		return nil, InvalidPlugin(s.ID, "invalid version")
	}
	if imageFilesAsImages && (!hasProcess || !s.ExternalChannels || !slices.Contains(s.Capabilities, plugin.CapSyncBackend)) {
		return nil, InvalidPlugin(s.ID, "image file projection requires an external Go sync backend")
	}
	actions, err := Prepare(s, p, events)
	if err != nil {
		return nil, InvalidPlugin(s.ID, err.Error())
	}
	return actions, nil
}

// OpenBackendDir acquires an exclusive private directory for a backend instance.
func OpenBackendDir(dataDir string, id ids.Plugin) (string, *lifecycle.Lock, *fault.Error) {
	if !ValidID(string(id)) {
		return "", nil, InvalidPlugin(string(id), "invalid ID")
	}
	dir, lock, err := lifecycle.OpenInstanceDir(dataDir, string(id))
	if errors.Is(err, lifecycle.ErrLocked) {
		return "", nil, fault.New(fault.InUse, "the backend instance is used by another process")
	}
	if err != nil {
		return "", nil, fault.New(fault.Unavailable, "cannot prepare the backend directory")
	}
	return dir, lock, nil
}

// BackendInstanceBinding hashes JSON configuration for durable backend binding.
func BackendInstanceBinding(id, implementation string, cfg plugin.Config) (store.BackendInstance, *fault.Error) {
	config, err := json.Marshal(cfg)
	if err != nil {
		return store.BackendInstance{}, InvalidPlugin(id, "configuration must contain JSON values")
	}
	digest := sha256.Sum256(config)
	return store.BackendInstance{ID: id, Implementation: implementation, ConfigHash: hex.EncodeToString(digest[:])}, nil
}

// LegacyParts filters out v2 original-image representations for plugins that do not opt in.
func LegacyParts(parts []content.PartDescriptor) []content.PartDescriptor {
	return slices.DeleteFunc(parts, func(p content.PartDescriptor) bool {
		return p.Kind == content.PartRepresentation && clip.IsOriginalImage(p.MIME)
	})
}

// HostNotifier implements plugin.Host with bounded UTF-8 length and 1/sec rate limiting.
type HostNotifier struct {
	ID     ids.Plugin
	Notify func(ids.Plugin, string)
	mu     sync.Mutex
	last   time.Time
}

func (h *HostNotifier) NotifyUser(_ context.Context, message string) {
	if h.Notify == nil {
		return
	}
	h.mu.Lock()
	now := time.Now()
	ok := now.Sub(h.last) >= time.Second
	if ok {
		h.last = now
	}
	h.mu.Unlock()
	if !ok {
		return
	}
	if len(message) > 256 {
		message = strings.ToValidUTF8(message[:256], "")
	}
	h.Notify(h.ID, message)
}

// HostAdapter wraps HostNotifier to implement plugin.Host.
type HostAdapter struct{ *HostNotifier }

func (a HostAdapter) Notify(ctx context.Context, message string) { a.NotifyUser(ctx, message) }
