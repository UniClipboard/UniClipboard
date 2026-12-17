package runtime

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

// CloneHost returns a deep copy of h.
func CloneHost(h api.HostCapabilities) api.HostCapabilities {
	h.DerivePNGFrom = slices.Clone(h.DerivePNGFrom)
	h.ReadFormats = append([]string{}, h.ReadFormats...)
	h.WriteFormats = append([]string{}, h.WriteFormats...)
	return h
}

// NormalizeHost validates and canonicalizes a host's declaration.
func NormalizeHost(h api.HostCapabilities) (api.HostCapabilities, *fault.Error) {
	ab := func(a api.Ability) (api.Ability, bool) {
		switch a {
		case "":
			return api.AbilityUnsupported, true
		case api.AbilityAvailable, api.AbilityPermissionRequired, api.AbilityUnavailable, api.AbilityUnsupported:
			return a, true
		}
		return a, false
	}
	var ok bool
	if h.Observe, ok = ab(h.Observe); !ok {
		return h, fault.New(api.CodeInvalidArgument, "unknown observe ability")
	}
	if h.Apply, ok = ab(h.Apply); !ok {
		return h, fault.New(api.CodeInvalidArgument, "unknown apply ability")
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
		return h, fault.New(api.CodeInvalidArgument, "invalid MIME type in ReadFormats")
	}
	if h.WriteFormats, ok = norm(h.WriteFormats); !ok {
		return h, fault.New(api.CodeInvalidArgument, "invalid MIME type in WriteFormats")
	}
	if len(h.DerivePNGFrom) > 0 {
		if h.DerivePNGFrom, ok = norm(h.DerivePNGFrom); !ok {
			return h, fault.New(api.CodeInvalidArgument, "invalid MIME type in DerivePNGFrom")
		}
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
