// Package plugins owns plugin declarations and per-instance execution rules.
package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

var pluginIDRe = regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-z][a-z0-9_-]*)+$`)

var observerEvents = []string{plugin.EventCommitted, plugin.EventUpdated, plugin.EventDeleted, plugin.EventExpired,
	plugin.EventPasted, plugin.EventAppStarted, plugin.EventAppShutdown}

func ValidID(id string) bool { return len(id) <= 128 && pluginIDRe.MatchString(id) }

func repeated(values []string) bool {
	for i, v := range values {
		if slices.Contains(values[:i], v) {
			return true
		}
	}
	return false
}

var validCapabilities = map[string]bool{
	plugin.CapSyncBackend: true,
	plugin.CapObserver:    true,
	plugin.CapProcessor:   true,
	plugin.CapAction:      true,
	plugin.CapEnricher:    true,
}

var validProcessorStages = map[string]bool{
	"":                            true,
	plugin.ProcessorStageGuard:    true,
	plugin.ProcessorStageAnnotate: true,
}

var validEnrichAccepts = map[string]bool{
	"text": true, "image": true, "files": true,
}

var validEnrichTriggers = map[string]bool{
	plugin.EnrichTriggerOnCommit: true,
	plugin.EnrichTriggerOnDemand: true,
	plugin.EnrichTriggerManual:   true,
}

func firstRuleError(rules []struct {
	bad bool
	msg string
}) error {
	for _, r := range rules {
		if r.bad {
			return errors.New(r.msg)
		}
	}
	return nil
}

func uniqueAllowed(values []string, allowed map[string]bool) bool {
	return uniqueBy(values, func(v string) bool { return allowed[v] })
}

func uniqueBy(values []string, ok func(string) bool) bool {
	for i, v := range values {
		if !ok(v) || slices.Contains(values[:i], v) {
			return false
		}
	}
	return true
}

func validSettingsDigest(raw string) bool {
	if raw == "" {
		return true
	}
	digest, err := hex.DecodeString(raw)
	return err == nil && len(digest) == sha256.Size && raw == hex.EncodeToString(digest)
}

// Prepare verifies adapter capabilities and returns the executable action
// declarations. Errors contain only fixed reasons that the host may expose.
func Prepare(s plugin.Spec, impl plugin.Plugin, events []string) ([]Action, error) {
	if !plugin.ValidManagement(s.Management) {
		return nil, errors.New("invalid management profile")
	}
	if !validSettingsDigest(s.SettingsSHA256) {
		return nil, errors.New("invalid settings schema digest")
	}
	caps := make(map[string]bool, len(s.Capabilities))
	for _, c := range s.Capabilities {
		if !validCapabilities[c] && (!s.ExternalChannels || !originalCapability(c)) {
			return nil, errors.New("unsupported capability")
		}
		if caps[c] {
			return nil, errors.New("a capability is listed twice")
		}
		caps[c] = true
	}
	proc, act, obs, backend, enr := caps[plugin.CapProcessor], caps[plugin.CapAction], caps[plugin.CapObserver], caps[plugin.CapSyncBackend], caps[plugin.CapEnricher]
	_, isProc := impl.(plugin.Processor)
	_, isAct := impl.(plugin.Actor)
	_, isEnr := impl.(plugin.Enricher)
	_, isObs := impl.(plugin.Observer)
	if err := firstRuleError([]struct {
		bad bool
		msg string
	}{
		{proc != isProc, "capability processor does not match the implementation"},
		{!validProcessorStages[s.ProcessorStage], "unknown processor stage"},
		{s.ProcessorStage != "" && !proc, "only processors declare a processor stage"},
		{act != isAct, "capability action does not match the implementation"},
		{enr != isEnr, "capability enricher does not match the implementation"},
		{enr != (s.Enricher != nil), "enricher spec must be declared exactly when the plugin has the enricher capability"},
	}); err != nil {
		return nil, err
	}
	if s.Enricher != nil {
		if verr := validateEnricherSpec(*s.Enricher); verr != nil {
			return nil, verr
		}
	}
	validTransport := s.TransportKind == plugin.TransportPeerSessions || s.TransportKind == plugin.TransportObjectStore
	if err := firstRuleError([]struct {
		bad bool
		msg string
	}{
		{!backend && (s.ExternalChannels || s.RemoteRevocation), "only sync backends declare channels"},
		{s.RemoteRevocation && !s.ExternalChannels, "remote revocation applies to external channels"},
		{backend && !validTransport, "a sync backend declares peer_sessions or object_store"},
		{!backend && s.TransportKind != "", "only sync backends declare a transport kind"},
		{obs != isObs, "capability observer does not match the implementation"},
		{act != (len(s.Actions) != 0), "actions must be declared exactly when the plugin has the action capability"},
	}); err != nil {
		return nil, err
	}

	actions, err := prepareActions(s.Actions)
	if err != nil {
		return nil, err
	}
	if err := validateEvents(events, proc, obs); err != nil {
		return nil, err
	}
	return actions, nil
}

func validateEvents(events []string, proc, obs bool) error {
	var procEv, obsEv int
	for _, ev := range events {
		switch {
		case ev == plugin.EventCaptured || ev == plugin.EventReceived:
			procEv++
		case slices.Contains(observerEvents, ev):
			obsEv++
		default:
			return errors.New("unknown event")
		}
	}
	return firstRuleError([]struct {
		bad bool
		msg string
	}{
		{repeated(events), "an event is listed twice"},
		{len(events) != 0 && ((proc && procEv == 0) || (obs && obsEv == 0)), "no subscribed event for one of its capabilities"},
		{(!proc && procEv != 0) || (!obs && obsEv != 0), "an event does not match its capabilities"},
	})
}

func validateEnricherSpec(es plugin.EnricherSpec) error {
	return firstRuleError([]struct {
		bad bool
		msg string
	}{
		{es.TimeoutMS < 0 || es.TimeoutMS > rpc.MaxEnrichTimeoutMs, "enricher timeout is outside 0..120000ms"},
		{len(es.Accepts) == 0 || len(es.Accepts) > 3, "invalid enricher accepts"},
		{!uniqueAllowed(es.Accepts, validEnrichAccepts), "invalid or repeated enricher input type"},
		{len(es.Triggers) == 0 || len(es.Triggers) > 3, "invalid enricher triggers"},
		{!uniqueAllowed(es.Triggers, validEnrichTriggers), "invalid or repeated enricher trigger"},
		{len(es.RequiredTags) > 16, "too many enricher required tags"},
		{!validTags(es.RequiredTags), "invalid or repeated enricher required tag"},
		{len(es.Annotations) > 16, "too many enricher annotation types"},
		{!uniqueBy(es.Annotations, rpc.ValidAnnotationType), "invalid or repeated enricher annotation type"},
	})
}

func validTags(tags []string) bool {
	return uniqueBy(tags, func(tag string) bool {
		return tag != "" && len(tag) <= rpc.MaxTagBytes && utf8.ValidString(tag)
	})
}
