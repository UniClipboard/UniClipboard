package runtime

import (
	"context"
	"sort"
	"strings"

	"github.com/uniclipboard/unic/engine/internal/fault"
)

// Lifecycle is where an instance is in its life.
type Lifecycle string

const (
	LifecycleCreated  Lifecycle = Created
	LifecycleStarting Lifecycle = Starting
	LifecycleRunning  Lifecycle = Running
	LifecycleStopping Lifecycle = Stopping
	LifecycleStopped  Lifecycle = Stopped
	LifecycleClosed   Lifecycle = Closed
)

// RuntimeState tells the engine whether the host lets it use the network.
type RuntimeState string

const (
	RuntimeActive    RuntimeState = Active
	RuntimeSuspended RuntimeState = Suspended
)

// Ability is the availability of a host function.
type Ability string

const (
	AbilityAvailable          Ability = "available"
	AbilityPermissionRequired Ability = "permission_required"
	AbilityUnavailable        Ability = "unavailable"
	AbilityUnsupported        Ability = "unsupported"
)

// HostCapabilities is what the host can do right now. By default nothing.
type HostCapabilities struct {
	ReadFormats  []string `json:"read_formats"`
	WriteFormats []string `json:"write_formats"`
	ReadFiles    bool     `json:"read_files"`
	WriteFiles   bool     `json:"write_files"`
	Observe      Ability  `json:"observe"`
	Apply        Ability  `json:"apply"`
}

// Clone returns a deep copy of h.
func (h HostCapabilities) Clone() HostCapabilities {
	h.ReadFormats = append([]string{}, h.ReadFormats...)
	h.WriteFormats = append([]string{}, h.WriteFormats...)
	return h
}

// Capabilities is what the engine will actually do: the host's declaration,
// the formats the core supports, and their intersection.
type Capabilities struct {
	Host         HostCapabilities `json:"host"`
	CoreFormats  []string         `json:"core_formats"`
	Effective    HostCapabilities `json:"effective"`
	Restrictions []string         `json:"restrictions,omitempty"`
}

// Clone returns a deep copy of c.
func (c Capabilities) Clone() Capabilities {
	c.Host = c.Host.Clone()
	c.Effective = c.Effective.Clone()
	c.CoreFormats = append([]string{}, c.CoreFormats...)
	c.Restrictions = append([]string(nil), c.Restrictions...)
	return c
}

// NormalizeHost validates and canonicalizes a host's declaration.
func NormalizeHost(h HostCapabilities) (HostCapabilities, *fault.Error) {
	ab := func(a Ability) (Ability, bool) {
		switch a {
		case "":
			return AbilityUnsupported, true
		case AbilityAvailable, AbilityPermissionRequired, AbilityUnavailable, AbilityUnsupported:
			return a, true
		}
		return a, false
	}
	var ok bool
	if h.Observe, ok = ab(h.Observe); !ok {
		return h, fault.New(fault.InvalidArgument, "unknown observe ability")
	}
	if h.Apply, ok = ab(h.Apply); !ok {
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
	if h.ReadFormats, ok = norm(h.ReadFormats); !ok {
		return h, fault.New(fault.InvalidArgument, "invalid MIME type in ReadFormats")
	}
	if h.WriteFormats, ok = norm(h.WriteFormats); !ok {
		return h, fault.New(fault.InvalidArgument, "invalid MIME type in WriteFormats")
	}
	return h, nil
}

// DeriveContext creates a child context of engineCtx that also cancels when
// lifetime ends.
func DeriveContext(engineCtx, lifetime context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(engineCtx)
	if lifetime == nil || lifetime.Done() == nil {
		return ctx, cancel
	}
	unlink := context.AfterFunc(lifetime, cancel)
	if lifetime.Err() != nil {
		cancel()
	}
	return ctx, func() {
		unlink()
		cancel()
	}
}
