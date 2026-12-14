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

// Prepare verifies adapter capabilities and returns the executable action
// declarations. Errors contain only fixed reasons that the host may expose.
func Prepare(s plugin.Spec, impl plugin.Plugin, events []string) ([]Action, error) {
	if s.SettingsSHA256 != "" {
		digest, err := hex.DecodeString(s.SettingsSHA256)
		if err != nil || len(digest) != sha256.Size || s.SettingsSHA256 != hex.EncodeToString(digest) {
			return nil, errors.New("invalid settings schema digest")
		}
	}
	var proc, act, obs, backend, enr bool
	for _, c := range s.Capabilities {
		switch c {
		case plugin.CapSyncBackend:
			backend = true
		case plugin.CapObserver:
			obs = true
		case plugin.CapProcessor:
			proc = true
		case plugin.CapAction:
			act = true
		case plugin.CapEnricher:
			enr = true
		default:
			return nil, errors.New("unsupported capability")
		}
	}
	if repeated(s.Capabilities) {
		return nil, errors.New("a capability is listed twice")
	}
	if _, ok := impl.(plugin.Processor); proc != ok {
		return nil, errors.New("capability processor does not match the implementation")
	}
	switch s.ProcessorStage {
	case "", plugin.ProcessorStageGuard, plugin.ProcessorStageAnnotate:
	default:
		return nil, errors.New("unknown processor stage")
	}
	if s.ProcessorStage != "" && !proc {
		return nil, errors.New("only processors declare a processor stage")
	}
	if _, ok := impl.(plugin.Actor); act != ok {
		return nil, errors.New("capability action does not match the implementation")
	}
	if _, ok := impl.(plugin.Enricher); enr != ok {
		return nil, errors.New("capability enricher does not match the implementation")
	}
	if enr != (s.Enricher != nil) {
		return nil, errors.New("enricher spec must be declared exactly when the plugin has the enricher capability")
	}
	if s.Enricher != nil {
		if verr := validateEnricherSpec(*s.Enricher); verr != nil {
			return nil, verr
		}
	}
	if !backend && (s.ExternalChannels || s.RemoteRevocation) {
		return nil, errors.New("only sync backends declare channels")
	}
	if s.RemoteRevocation && !s.ExternalChannels {
		return nil, errors.New("remote revocation applies to external channels")
	}
	switch {
	case backend && s.TransportKind != plugin.TransportPeerSessions && s.TransportKind != plugin.TransportObjectStore:
		return nil, errors.New("a sync backend declares peer_sessions or object_store")
	case !backend && s.TransportKind != "":
		return nil, errors.New("only sync backends declare a transport kind")
	}
	if _, ok := impl.(plugin.Observer); obs != ok {
		return nil, errors.New("capability observer does not match the implementation")
	}
	if act != (len(s.Actions) != 0) {
		return nil, errors.New("actions must be declared exactly when the plugin has the action capability")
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
	if repeated(events) {
		return errors.New("an event is listed twice")
	}
	if len(events) != 0 && ((proc && procEv == 0) || (obs && obsEv == 0)) {
		return errors.New("no subscribed event for one of its capabilities")
	}
	if (!proc && procEv != 0) || (!obs && obsEv != 0) {
		return errors.New("an event does not match its capabilities")
	}
	return nil
}

func validateEnricherSpec(es plugin.EnricherSpec) error {
	if es.TimeoutMS < 0 || es.TimeoutMS > rpc.MaxEnrichTimeoutMs {
		return errors.New("enricher timeout is outside 0..120000ms")
	}
	if len(es.Accepts) == 0 || len(es.Accepts) > 3 {
		return errors.New("invalid enricher accepts")
	}
	for i, k := range es.Accepts {
		if (k != "text" && k != "image" && k != "files") || slices.Contains(es.Accepts[:i], k) {
			return errors.New("invalid or repeated enricher input type")
		}
	}
	if len(es.Triggers) == 0 || len(es.Triggers) > 3 {
		return errors.New("invalid enricher triggers")
	}
	for i, t := range es.Triggers {
		if (t != plugin.EnrichTriggerOnCommit && t != plugin.EnrichTriggerOnDemand && t != plugin.EnrichTriggerManual) || slices.Contains(es.Triggers[:i], t) {
			return errors.New("invalid or repeated enricher trigger")
		}
	}
	if len(es.RequiredTags) > 16 {
		return errors.New("too many enricher required tags")
	}
	if !validTags(es.RequiredTags) {
		return errors.New("invalid or repeated enricher required tag")
	}
	if len(es.Annotations) > 16 {
		return errors.New("too many enricher annotation types")
	}
	for i, a := range es.Annotations {
		if !rpc.ValidAnnotationType(a) || slices.Contains(es.Annotations[:i], a) {
			return errors.New("invalid or repeated enricher annotation type")
		}
	}
	return nil
}

func validTags(tags []string) bool {
	for i, tag := range tags {
		if tag == "" || len(tag) > rpc.MaxTagBytes || !utf8.ValidString(tag) || slices.Contains(tags[:i], tag) {
			return false
		}
	}
	return true
}
