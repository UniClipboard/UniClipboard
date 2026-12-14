package policy

import (
	"context"
	"reflect"
	"strings"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

// NormalizePolicies checks backend policies against the assembled backends and
// returns settings with the complete effective map.
func NormalizePolicies(s Settings, backends []ids.Plugin) (Settings, *fault.Error) {
	out := make(map[ids.Plugin]BackendSyncPolicy, len(backends))
	for _, id := range backends {
		out[id] = DefaultBackendPolicy()
	}
	for id, p := range s.BackendPolicies {
		if _, ok := out[id]; !ok {
			return s, fault.New(fault.InvalidArgument, "backend_policies: unknown sync backend")
		}
		out[id] = p
	}
	s.BackendPolicies = out
	return s, nil
}

// PrepareStartup validates and normalizes initial settings, resource limits, and host capabilities.
func PrepareStartup(s Settings, backendIDs []ids.Plugin, res ResourcePolicy, host lifecycle.HostCapabilities) (Settings, ResourcePolicy, lifecycle.HostCapabilities, *fault.Error) {
	if reflect.DeepEqual(s, Settings{}) {
		s = DefaultSettings()
	}
	if err := s.Validate(); err != nil {
		return s, res, host, fault.As(err)
	}
	if s.Storage.MaxBytes == 0 {
		s.Storage.MaxBytes = DefaultStorageMaxBytes
	}
	pol, perr := NormalizePolicies(s, backendIDs)
	if perr != nil {
		return s, res, host, perr
	}
	res, rerr := res.WithDefaults()
	if rerr != nil {
		return s, res, host, rerr
	}
	if res.MaxStoredBytes < pol.Limits.MaxTotalBytes {
		return s, res, host, fault.New(fault.InvalidArgument, "MaxStoredBytes must hold limits.max_total_bytes")
	}
	h, herr := lifecycle.NormalizeHost(host)
	if herr != nil {
		return s, res, host, herr
	}
	return pol, res, h, nil
}

// SettingsLocked returns a secret-free copy that shares nothing with live settings.
func (s *Store) SettingsLocked(revision uint64) SettingsState {
	v := s.Settings.Clone()
	v.Sync.Relay.HasAccessKey = v.Sync.Relay.AccessKey != ""
	v.Sync.Relay.AccessKey = ""
	return SettingsState{Revision: revision, Value: v}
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
		keep := true
		for _, d := range drop {
			keep = keep && x != d
		}
		if keep {
			out = append(out, x)
		}
	}
	return out
}

// CapsLocked computes effective capabilities from host declaration, lifecycle,
// runtime state, and backend policies. Caller holds Runtime.Lock.
func (s *Store) CapsLocked(phase lifecycle.Lifecycle, mode lifecycle.RuntimeState, backendIDs []ids.Plugin, coreFormats, textFormats, imageFormats []string) lifecycle.Capabilities {
	h := s.Host.Clone()
	eff := lifecycle.HostCapabilities{
		ReadFormats:  intersectStrings(h.ReadFormats, coreFormats),
		WriteFormats: intersectStrings(h.WriteFormats, coreFormats),
		ReadFiles:    h.ReadFiles,
		WriteFiles:   h.WriteFiles,
		Observe:      h.Observe,
		Apply:        h.Apply,
	}
	var why []string
	blocked := false
	if phase != lifecycle.LifecycleRunning {
		why, blocked = append(why, "not_running"), true
	}
	if mode == lifecycle.RuntimeSuspended {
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
		if eff.Observe == lifecycle.AbilityAvailable {
			eff.Observe = lifecycle.AbilityUnavailable
		}
		if eff.Apply == lifecycle.AbilityAvailable {
			eff.Apply = lifecycle.AbilityUnavailable
		}
	}
	return lifecycle.Capabilities{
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
func (s *Store) UpdateHostCapabilities(ctx context.Context, rt *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState], caps lifecycle.HostCapabilities, hooks UpdateHostHooks) error {
	if hooks.EmitCancelledApply != nil {
		defer hooks.EmitCancelledApply(ctx)
	}
	release, gerr := rt.Admit(ctx, lifecycle.AdmitMutation)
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
	s.Host = h
	if h.Apply != lifecycle.AbilityAvailable && hooks.InvalidateApplyLocked != nil {
		hooks.InvalidateApplyLocked(false)
	}
	if hooks.CommitCapabilities != nil {
		hooks.CommitCapabilities()
	}
	return nil
}

// UpdateSettingsHooks connects settings updates to sibling owners without cycles.
type UpdateSettingsHooks struct {
	EmitCancelledApply    func(context.Context)
	LockHistoryWriter     func()
	UnlockHistoryWriter   func()
	BackendIDsLocked      func() []ids.Plugin
	SetStorageLimit       func(int64)
	StopLANOnPolicyLocked func(lanDisabled bool)
	InvalidateApplyLocked func(syncOff bool)
	CommitSettingsLocked  func()
	AfterStorageChanged   func(storageChanged bool)
	AfterPublish          func()
}

// UpdateSettings atomically validates, normalizes, and applies new settings.
func (s *Store) UpdateSettings(ctx context.Context, rt *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState], req UpdateSettingsRequest, hooks UpdateSettingsHooks) (SettingsState, error) {
	if hooks.EmitCancelledApply != nil {
		defer hooks.EmitCancelledApply(ctx)
	}
	release, gerr := rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return SettingsState{}, gerr
	}
	defer release()
	if verr := req.Value.ValidateAndNormalize(); verr != nil {
		return SettingsState{}, verr
	}
	if req.Value.Storage.MaxBytes == 0 {
		req.Value.Storage.MaxBytes = DefaultStorageMaxBytes
	}
	if req.Value.Limits.MaxTotalBytes > s.Resources.MaxStoredBytes {
		return SettingsState{}, fault.New(fault.InvalidArgument, "limits.max_total_bytes exceeds the resource policy")
	}
	req.Value.DeviceName = strings.TrimSpace(req.Value.DeviceName)
	req.Value.RendezvousURL = strings.TrimRight(req.Value.RendezvousURL, "/")
	changed := false
	storageChanged := false
	defer func() {
		if changed && hooks.AfterStorageChanged != nil {
			hooks.AfterStorageChanged(storageChanged)
		}
	}()
	defer func() {
		if hooks.AfterPublish != nil {
			hooks.AfterPublish()
		}
	}()
	if hooks.LockHistoryWriter != nil {
		hooks.LockHistoryWriter()
		defer hooks.UnlockHistoryWriter()
	}
	rt.Lock()
	defer rt.Unlock()
	if err := rt.CheckSettingsRevision(req.ExpectedRevision); err != nil {
		return SettingsState{}, err
	}
	value, perr := NormalizePolicies(req.Value, hooks.BackendIDsLocked())
	if perr != nil {
		return SettingsState{}, perr
	}
	value.Sync.Relay.HasAccessKey = false
	if reflect.DeepEqual(value, s.Settings) {
		return s.SettingsLocked(rt.SettingsRevision()), nil
	}
	toggled := value.Sync.Enabled != s.Settings.Sync.Enabled
	lanDisabled := !value.Sync.LanDirect.Enabled || !value.Sync.Enabled
	storageChanged = value.Storage != s.Settings.Storage
	if hooks.SetStorageLimit != nil {
		hooks.SetStorageLimit(value.Storage.MaxBytes)
	}
	rt.AdvanceSettingsRevision()
	s.Settings = value
	changed = true
	if toggled {
		rt.ResetTransfers(s.Settings.Sync.Enabled)
	}
	if hooks.StopLANOnPolicyLocked != nil {
		hooks.StopLANOnPolicyLocked(lanDisabled)
	}
	if !req.Value.Sync.Enabled && hooks.InvalidateApplyLocked != nil {
		hooks.InvalidateApplyLocked(true)
	}
	if hooks.CommitSettingsLocked != nil {
		hooks.CommitSettingsLocked()
	}
	return s.SettingsLocked(rt.SettingsRevision()), nil
}
