package usecase

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

// Clone returns a deep copy, so that callers cannot alter engine state.
func (s State) Clone() State { return s.clone() }

// clone returns a deep copy, so that callers cannot alter engine state.
func (s State) clone() State {
	c := s
	c.Capabilities = s.Capabilities.clone()
	c.Settings.Value = s.Settings.Value.clone()
	c.Devices = make([]Device, len(s.Devices))
	for i, d := range s.Devices {
		d.Bindings = append([]DeviceBinding(nil), d.Bindings...)
		if d.Info != nil {
			info := *d.Info
			d.Info = &info
		}
		c.Devices[i] = d
	}
	if s.ActiveApply != nil {
		a := *s.ActiveApply
		c.ActiveApply = &a
	}
	c.Received = make([]ReceivedContent, len(s.Received))
	for i, r := range s.Received {
		r.Content = r.Content.Clone()
		c.Received[i] = r
	}
	c.Operations = make([]Operation, len(s.Operations))
	for i, o := range s.Operations {
		c.Operations[i] = o.clone()
	}
	return c
}

func (o Operation) clone() Operation {
	if o.Pairing != nil {
		p := *o.Pairing
		o.Pairing = &p
	}
	if o.Error != nil {
		e := *o.Error
		o.Error = &e
	}
	if o.Targets != nil {
		ts := make([]delivery.TargetStatus, len(o.Targets))
		for i, t := range o.Targets {
			if t.Progress != nil {
				p := *t.Progress
				t.Progress = &p
			}
			if t.Error != nil {
				e := *t.Error
				t.Error = &e
			}
			ts[i] = t
		}
		o.Targets = ts
	}
	if o.Receive != nil {
		r := *o.Receive
		o.Receive = &r
	}
	return o
}

func (h HostCapabilities) clone() HostCapabilities {
	h.ReadFormats = append([]string{}, h.ReadFormats...)
	h.WriteFormats = append([]string{}, h.WriteFormats...)
	return h
}

func (c Capabilities) clone() Capabilities {
	c.Host = c.Host.clone()
	c.Effective = c.Effective.clone()
	c.CoreFormats = append([]string{}, c.CoreFormats...)
	c.Restrictions = append([]string(nil), c.Restrictions...)
	return c
}

// normalizeHost validates and canonicalizes a host's declaration.
func normalizeHost(h HostCapabilities) (HostCapabilities, *fault.Error) {
	ab := func(a Ability) (Ability, bool) {
		switch a {
		case "":
			return AbilityUnsupported, true
		case AbilityAvailable, AbilityPermissionRequired, AbilityUnavailable, AbilityUnsupported:
			return a, true
		}
		return a, false
	}
	var ok1, ok2 bool
	if h.Observe, ok1 = ab(h.Observe); !ok1 {
		return h, fault.New(fault.InvalidArgument, "unknown observe ability")
	}
	if h.Apply, ok2 = ab(h.Apply); !ok2 {
		return h, fault.New(fault.InvalidArgument, "unknown apply ability")
	}
	norm := func(in []string) ([]string, bool) {
		seen := map[string]bool{}
		out := []string{}
		for _, f := range in {
			f = strings.ToLower(strings.TrimSpace(f))
			if f == "" || len(f) > 127 || !strings.Contains(f, "/") || strings.ContainsAny(f, " \t\r\n") {
				return nil, false
			}
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
		sort.Strings(out)
		return out, true
	}
	var ok bool
	if h.ReadFormats, ok = norm(h.ReadFormats); !ok {
		return h, fault.New(fault.InvalidArgument, "invalid MIME type in ReadFormats")
	}
	if h.WriteFormats, ok = norm(h.WriteFormats); !ok {
		return h, fault.New(fault.InvalidArgument, "invalid MIME type in WriteFormats")
	}
	return h, nil
}

func intersect(a, b []string) []string {
	in := map[string]bool{}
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

func without(in []string, drop ...string) []string {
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

// capsLocked computes what the engine will really do. e.mu must be held.
func (e *Node) capsLocked() Capabilities {
	h := e.host.clone()
	eff := HostCapabilities{
		ReadFormats: intersect(h.ReadFormats, content.CoreFormats), WriteFormats: intersect(h.WriteFormats, content.CoreFormats),
		ReadFiles: h.ReadFiles, WriteFiles: h.WriteFiles, Observe: h.Observe, Apply: h.Apply,
	}
	var why []string
	sy := e.settings.Sync
	blocked := false
	if e.lifetime.Phase() != LifecycleRunning {
		why, blocked = append(why, "not_running"), true
	}
	if e.lifetime.Mode() == RuntimeSuspended {
		why, blocked = append(why, "suspended"), true
	}
	if !sy.Enabled {
		why, blocked = append(why, "sync_disabled"), true
	}
	allowed := e.capturePolicyLocked()
	if !allowed.Text {
		why = append(why, "text_disabled")
		eff.ReadFormats, eff.WriteFormats = without(eff.ReadFormats, content.MimeText, content.MimeHTML), without(eff.WriteFormats, content.MimeText, content.MimeHTML)
	}
	if !allowed.Images {
		why = append(why, "images_disabled")
		eff.ReadFormats = without(eff.ReadFormats, content.MimePNG, content.MimeTIFF, content.MimeJPEG, content.MimeWebP, content.MimeGIF, content.MimeHEIC, content.MimeHEIF)
		eff.WriteFormats = without(eff.WriteFormats, content.MimePNG, content.MimeTIFF, content.MimeJPEG, content.MimeWebP, content.MimeGIF, content.MimeHEIC, content.MimeHEIF)
	}
	if !allowed.Files {
		why = append(why, "files_disabled")
		eff.ReadFiles, eff.WriteFiles = false, false
	}
	if blocked {
		eff.ReadFormats, eff.WriteFormats, eff.ReadFiles, eff.WriteFiles = []string{}, []string{}, false, false
		if eff.Observe == AbilityAvailable {
			eff.Observe = AbilityUnavailable
		}
		if eff.Apply == AbilityAvailable {
			eff.Apply = AbilityUnavailable
		}
	}
	return Capabilities{Host: h, CoreFormats: append([]string{}, content.CoreFormats...), Effective: eff, Restrictions: why}
}

func (e *Node) selfNameLocked() string {
	if n := strings.TrimSpace(e.settings.DeviceName); n != "" {
		return n
	}
	return e.defName
}

// stateLocked assembles the snapshot. e.mu must be held, which makes the
// revision and the content one consistent point.
func (e *Node) stateLocked() (State, *fault.Error) {
	devices, err := e.deviceList()
	if err != nil {
		return State{}, err
	}
	now := time.Now()
	hrev, herr := e.st.HistoryRevision()
	if herr != nil {
		return State{}, fault.Retryable(fault.New(fault.Unavailable, "the history database failed"))
	}
	st := State{HistoryRevision: hrev,
		InstanceID: e.instance, Revision: e.events.Revision(), Lifecycle: e.lifetime.Phase(), Runtime: e.lifetime.Mode(),
		Self:         Self{ID: ids.Device(e.ident.DeviceID()), Name: e.selfNameLocked()},
		Settings:     e.settingsLocked(),
		Capabilities: e.capsLocked(),
		Devices:      devices,
		Operations:   e.operationsLocked(now),
		Received:     e.receivedLocked(now),
	}
	if c := e.offers.CodeLocked(now); c.Code != "" {
		st.PairingCode = PairingCodeState{Active: true, ExpiresAtMs: c.Expires.UnixMilli()}
	}
	st.ActiveApply = activeApply(e.clipboardLifecycle.Current())
	return st.clone(), nil
}

// GetState returns a consistent snapshot without secrets (no pairing code, no
// address, no clipboard content).
func (e *Node) GetState(ctx context.Context) (State, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return State{}, gerr
	}
	defer release()
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	st, err := e.stateLocked()
	if err != nil {
		return State{}, err
	}
	return st, nil
}

// GetCapabilities returns the declared, supported and effective abilities.
func (e *Node) GetCapabilities(ctx context.Context) (Capabilities, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return Capabilities{}, gerr
	}
	defer release()
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	return e.capsLocked(), nil
}

// UpdateHostCapabilities replaces the host's declaration, for example after
// the user grants a permission. It changes no trust and starts no clipboard
// access.
func (e *Node) UpdateHostCapabilities(ctx context.Context, caps HostCapabilities) error {
	defer e.emitCancelledApply(ctx)
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	h, herr := normalizeHost(caps)
	if herr != nil {
		return herr
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	e.host = h
	if h.Apply != AbilityAvailable {
		e.invalidateApplyLocked(false)
	}
	e.commitLocked(EventCapabilities)
	return nil
}

// UpdateSettings replaces the settings as a whole after validating all of
// them; on any error nothing changes. A name change reaches other devices on
// their next connection, a limit change applies to transfers that start
// afterwards.
func (e *Node) UpdateSettings(ctx context.Context, req UpdateSettingsRequest) (SettingsState, error) {
	defer e.emitCancelledApply(ctx)
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return SettingsState{}, gerr
	}
	defer release()
	if verr := req.Value.validateAndNormalize(); verr != nil {
		return SettingsState{}, verr
	}
	if req.Value.Storage.MaxBytes == 0 {
		req.Value.Storage.MaxBytes = DefaultStorageMaxBytes
	}
	if req.Value.Limits.MaxTotalBytes > e.res.MaxStoredBytes {
		return SettingsState{}, fault.New(fault.InvalidArgument, "limits.max_total_bytes exceeds the resource policy")
	}
	req.Value.DeviceName = strings.TrimSpace(req.Value.DeviceName)
	req.Value.RendezvousURL = strings.TrimRight(req.Value.RendezvousURL, "/")
	changed := false
	storageChanged := false
	defer func() {
		if changed && e.cs.Cache != nil {
			e.cleanupHistory()
			if storageChanged {
				e.cs.ReserveWithReclaim(0, e.evictHistory)
			}
			e.cs.Cache.Reap()
		}
	}()
	defer func() {
		e.syncPeerStates() // after unlocking: publish peer policies
		e.reconcileLAN(false)
		if e.relay != nil {
			e.relay.reconcile()
		}
	}()
	e.hist.Writer.Lock()
	defer e.hist.Writer.Unlock()
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if err := e.lifetime.CheckSettingsRevision(req.ExpectedRevision); err != nil {
		return SettingsState{}, err
	}
	value, perr := normalizePolicies(req.Value, e.backendIDs())
	if perr != nil {
		return SettingsState{}, perr
	}
	value.Sync.Relay.HasAccessKey = false // output-only: never affects equality or stored state
	if reflect.DeepEqual(value, e.settings) {
		return e.settingsLocked(), nil
	}
	toggled := value.Sync.Enabled != e.settings.Sync.Enabled
	lanDisabled := !value.Sync.LanDirect.Enabled || !value.Sync.Enabled
	storageChanged = value.Storage != e.settings.Storage
	e.cs.SetLimit(value.Storage.MaxBytes)
	e.lifetime.AdvanceSettingsRevision()
	e.settings = value
	changed = true
	if toggled {
		e.lifetime.ResetTransfers(e.settings.Sync.Enabled) // turning sync off cancels transfers in flight
	}
	for _, b := range e.peerProcs {
		if b.lan != nil && (lanDisabled || !e.policyLocked(b.id).Files) {
			b.lan.bridge.Stop(!lanDisabled)
		}
	}
	if !req.Value.Sync.Enabled {
		e.invalidateApplyLocked(true)
	}
	e.commitLocked(EventSettings, EventCapabilities)
	return e.settingsLocked(), nil
}

// settingsLocked returns a secret-free copy that shares nothing with the live settings.
func (e *Node) settingsLocked() SettingsState {
	v := e.settings.clone()
	v.Sync.Relay.HasAccessKey = v.Sync.Relay.AccessKey != ""
	v.Sync.Relay.AccessKey = ""
	return SettingsState{Revision: e.lifetime.SettingsRevision(), Value: v}
}

func (e *Node) backendIDs() []ids.Plugin {
	out := make([]ids.Plugin, len(e.syncBackends))
	for i, b := range e.syncBackends {
		out[i] = b.ID()
	}
	return out
}

// normalizePolicies checks the backend policies against the assembled
// backends and returns settings with the complete effective map.
func normalizePolicies(s Settings, backends []ids.Plugin) (Settings, *fault.Error) {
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

// policyLocked is the effective policy of a backend. e.mu held.
func (e *Node) policyLocked(id ids.Plugin) BackendSyncPolicy {
	return e.settings.backendPolicy(id)
}

func (s Settings) backendPolicy(id ids.Plugin) BackendSyncPolicy {
	p, ok := s.BackendPolicies[id]
	if !ok {
		p = DefaultBackendPolicy()
	}
	p.Files = p.Files && s.Sync.Files
	return p
}

func (e *Node) policyOf(id ids.Plugin) BackendSyncPolicy {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	return e.policyLocked(id)
}

// Capture and local history remain available without a sync backend.
func (e *Node) capturePolicyLocked() BackendSyncPolicy {
	if len(e.syncBackends) == 0 {
		return DefaultBackendPolicy()
	}
	var out BackendSyncPolicy
	for _, b := range e.syncBackends {
		p := e.policyLocked(b.ID())
		out.Text = out.Text || p.Text
		out.Images = out.Images || p.Images
		out.Files = out.Files || p.Files
	}
	return out
}
