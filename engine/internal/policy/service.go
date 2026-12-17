package policy

import (
	"cmp"
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/clip"
)

// NormalizePolicies checks backend policies against the assembled backends and
// returns settings with the complete effective map.
func NormalizePolicies(s Settings, backends []api.PluginID) (Settings, *fault.Error) {
	out := make(map[api.PluginID]api.BackendSyncPolicy, len(backends))
	for _, id := range backends {
		out[id] = DefaultBackendPolicy()
	}
	for id, p := range s.BackendPolicies {
		if _, ok := out[id]; !ok {
			return s, fault.New(api.CodeInvalidArgument, "backend_policies: unknown sync backend")
		}
		out[id] = p
	}
	s.BackendPolicies = out
	return s, nil
}

// PrepareStartup validates and normalizes initial settings, resource limits, and host capabilities.
func PrepareStartup(s Settings, backendIDs []api.PluginID, res api.ResourcePolicy, host api.HostCapabilities) (Settings, api.ResourcePolicy, api.HostCapabilities, *fault.Error) {
	if reflect.DeepEqual(s, Settings{}) {
		s = DefaultSettings()
	}
	if err := s.Validate(); err != nil {
		return s, res, host, fault.As(err)
	}
	s.Storage.MaxBytes = cmp.Or(s.Storage.MaxBytes, DefaultStorageMaxBytes)
	pol, perr := NormalizePolicies(s, backendIDs)
	if perr != nil {
		return s, res, host, perr
	}
	res, rerr := withDefaults(res)
	if rerr != nil {
		return s, res, host, rerr
	}
	if res.MaxStoredBytes < pol.Limits.MaxTotalBytes {
		return s, res, host, fault.New(api.CodeInvalidArgument, "MaxStoredBytes must hold limits.max_total_bytes")
	}
	h, herr := lifecycle.NormalizeHost(host)
	if herr != nil {
		return s, res, host, herr
	}
	return pol, res, h, nil
}

// SettingsLocked returns a secret-free copy that shares nothing with live settings.
func (s *Store) SettingsLocked() Settings {
	v := s.Settings.Clone()
	v.Sync.Relay.HasAccessKey = v.Sync.Relay.AccessKey != ""
	v.Sync.Relay.AccessKey = ""
	return v
}

func intersectStrings(a, b []string) []string {
	in := make(map[string]bool, len(b))
	for _, x := range b {
		in[x] = true
	}
	out := []string{}
	for _, x := range a {
		if in[x] {
			out = append(out, x)
		}
	}
	return out
}

func withoutStrings(in []string, drop ...string) []string {
	out := []string{}
	for _, x := range in {
		if !slices.Contains(drop, x) {
			out = append(out, x)
		}
	}
	return out
}

// CapsLocked computes effective capabilities from host declaration, lifecycle,
// runtime state, and backend policies. Caller holds Runtime.Lock.
func (s *Store) CapsLocked(phase api.Lifecycle, mode api.RuntimeState, backendIDs []api.PluginID, coreFormats, textFormats, imageFormats []string) api.Capabilities {
	h := lifecycle.CloneHost(s.Host)
	eff := api.HostCapabilities{
		ReadFormats:  intersectStrings(h.ReadFormats, coreFormats),
		WriteFormats: intersectStrings(h.WriteFormats, coreFormats),
		ReadFiles:    h.ReadFiles,
		WriteFiles:   h.WriteFiles,
		Observe:      h.Observe,
		Apply:        h.Apply,
	}
	var why []string
	blocked := false
	if phase != api.LifecycleRunning {
		why, blocked = append(why, "not_running"), true
	}
	if mode == api.RuntimeSuspended {
		why, blocked = append(why, "suspended"), true
	}
	if !s.Settings.Sync.Enabled {
		why, blocked = append(why, "sync_disabled"), true
	}
	allowed := s.CapturePolicyLocked(backendIDs)
	if !allowed.Text {
		why = append(why, "text_disabled")
		eff.ReadFormats = withoutStrings(eff.ReadFormats, textFormats...)
		eff.WriteFormats = withoutStrings(eff.WriteFormats, textFormats...)
	}
	if !allowed.Images {
		why = append(why, "images_disabled")
		eff.ReadFormats = withoutStrings(eff.ReadFormats, imageFormats...)
		eff.WriteFormats = withoutStrings(eff.WriteFormats, imageFormats...)
	}
	if !allowed.Files {
		why = append(why, "files_disabled")
		eff.ReadFiles, eff.WriteFiles = false, false
	}
	if blocked {
		eff.ReadFormats, eff.WriteFormats, eff.ReadFiles, eff.WriteFiles = []string{}, []string{}, false, false
		if eff.Observe == api.AbilityAvailable {
			eff.Observe = api.AbilityUnavailable
		}
		if eff.Apply == api.AbilityAvailable {
			eff.Apply = api.AbilityUnavailable
		}
	}
	if len(h.DerivePNGFrom) > 0 && eff.Apply == api.AbilityAvailable && slices.Contains(eff.WriteFormats, clip.PNG) {
		eff.DerivePNGFrom = withoutStrings(intersectStrings(h.DerivePNGFrom, imageFormats), eff.WriteFormats...)
	}
	return api.Capabilities{
		Host:         h,
		CoreFormats:  append([]string{}, coreFormats...),
		Effective:    eff,
		Restrictions: why,
	}
}

// UpdateHostHooks connects host capability updates to clipboard invalidation and events.
type UpdateHostHooks struct {
	EmitCancelledApply    func(context.Context)
	InvalidateApplyLocked func(bool)
	CommitCapabilities    func()
}

// UpdateHostCapabilities validates and applies a new host capability declaration.
func (s *Store) UpdateHostCapabilities(ctx context.Context, rt *lifecycle.Lifetime, caps api.HostCapabilities, hooks UpdateHostHooks) error {
	defer hooks.EmitCancelledApply(ctx)
	release, gerr := rt.Admit(ctx, lifecycle.AdmitConfigMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	h, herr := lifecycle.NormalizeHost(caps)
	if herr != nil {
		return herr
	}
	rt.Lock()
	defer rt.Unlock()
	if phase := rt.Phase(); phase != api.LifecycleCreated && phase != api.LifecycleRunning {
		return fault.New(api.CodeInvalidState, "the engine is not in a state that allows this")
	}
	s.Host = h
	if h.Apply != api.AbilityAvailable {
		hooks.InvalidateApplyLocked(false)
	}
	hooks.CommitCapabilities()
	return nil
}

// UpdateSettingsHooks connects settings updates to sibling owners without cycles.
type UpdateSettingsHooks struct {
	EmitCancelledApply    func(context.Context)
	LockHistoryWriter     func()
	UnlockHistoryWriter   func()
	BackendIDsLocked      func() []api.PluginID
	SetStorageLimit       func(int64)
	StopLANOnPolicyLocked func(lanDisabled bool)
	InvalidateApplyLocked func(syncOff bool)
	CommitSettingsLocked  func()
	AfterStorageChanged   func(storageChanged bool)
	AfterPublish          func()
}

// UpdateSettings atomically validates, normalizes, and applies new settings.
func (s *Store) UpdateSettings(ctx context.Context, rt *lifecycle.Lifetime, expected uint64, requested Settings, hooks UpdateSettingsHooks) (Settings, uint64, error) {
	defer hooks.EmitCancelledApply(ctx)
	release, gerr := rt.Admit(ctx, lifecycle.AdmitConfigMutate)
	if gerr != nil {
		return Settings{}, 0, gerr
	}
	defer release()
	if verr := requested.ValidateAndNormalize(); verr != nil {
		return Settings{}, 0, verr
	}
	requested.Storage.MaxBytes = cmp.Or(requested.Storage.MaxBytes, DefaultStorageMaxBytes)
	if requested.Limits.MaxTotalBytes > s.Resources.MaxStoredBytes {
		return Settings{}, 0, fault.New(api.CodeInvalidArgument, "limits.max_total_bytes exceeds the resource policy")
	}
	requested.DeviceName = strings.TrimSpace(requested.DeviceName)
	requested.RendezvousURL = strings.TrimRight(requested.RendezvousURL, "/")
	changed := false
	storageChanged := false
	defer func() {
		hooks.AfterPublish()
		if changed {
			hooks.AfterStorageChanged(storageChanged)
		}
	}()
	hooks.LockHistoryWriter()
	defer hooks.UnlockHistoryWriter()
	rt.Lock()
	defer rt.Unlock()
	if phase := rt.Phase(); phase != api.LifecycleCreated && phase != api.LifecycleRunning {
		return Settings{}, 0, fault.New(api.CodeInvalidState, "the engine is not in a state that allows this")
	}
	if err := rt.CheckSettingsRevision(expected); err != nil {
		return Settings{}, 0, err
	}
	value, perr := NormalizePolicies(requested, hooks.BackendIDsLocked())
	if perr != nil {
		return Settings{}, 0, perr
	}
	value.Sync.Relay.HasAccessKey = false
	if reflect.DeepEqual(value, s.Settings) {
		return s.SettingsLocked(), rt.SettingsRevision(), nil
	}
	toggled := value.Sync.Enabled != s.Settings.Sync.Enabled
	lanDisabled := !LanListenerEnabled(value.Sync) || !value.Sync.Enabled
	storageChanged = value.Storage != s.Settings.Storage
	hooks.SetStorageLimit(value.Storage.MaxBytes)
	rt.AdvanceSettingsRevision()
	s.Settings = value
	changed = true
	if toggled {
		rt.ResetTransfers(s.Settings.Sync.Enabled)
	}
	hooks.StopLANOnPolicyLocked(lanDisabled)
	if !requested.Sync.Enabled {
		hooks.InvalidateApplyLocked(true)
	}
	hooks.CommitSettingsLocked()
	return s.SettingsLocked(), rt.SettingsRevision(), nil
}
