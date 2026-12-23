package marketplace

import (
	"slices"
	"strings"

	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
	"github.com/uniclipboard/unic/plugin"
	pluginsettings "github.com/uniclipboard/unic/plugin/settings"
)

// StageEffectiveOrder computes the engine's actual execution order for the
// plugins belonging to a single stage: unlisted plugins keep their assembly
// order ahead of those explicitly named in configuredOrder.
func StageEffectiveOrder(configuredOrder, candidates []string) []string {
	out := make([]string, 0, len(candidates))
	for _, id := range candidates {
		if !slices.Contains(configuredOrder, id) {
			out = append(out, id)
		}
	}
	for _, id := range configuredOrder {
		if slices.Contains(candidates, id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

type Stages struct {
	Guard, Annotate, Enricher, SyncBackends []string
}

func (s *Session) Stages(cfg config.Config) Stages {
	var guardCandidates, annotateCandidates, enricherCandidates, syncBackends []string
	// Built-in assembly order matches app/service/internal/host/node.go.
	if cfg.PluginEnabled(builtinsecurity.ID) {
		guardCandidates = append(guardCandidates, builtinsecurity.ID)
	}
	if cfg.PluginEnabled("builtin.classify") {
		annotateCandidates = append(annotateCandidates, "builtin.classify")
	}
	if cfg.PluginEnabled(builtinpreview.ID) {
		enricherCandidates = append(enricherCandidates, builtinpreview.ID)
	}
	if cfg.PluginEnabled("builtin.tailcat") {
		syncBackends = append(syncBackends, "builtin.tailcat")
	}
	for _, item := range s.Installed {
		if !item.Configured {
			continue
		}
		if slices.Contains(item.Capabilities, plugin.CapProcessor) {
			if item.ProcessorStage == plugin.ProcessorStageGuard {
				guardCandidates = append(guardCandidates, item.ID)
			} else {
				annotateCandidates = append(annotateCandidates, item.ID)
			}
		}
		if slices.Contains(item.Capabilities, plugin.CapEnricher) {
			enricherCandidates = append(enricherCandidates, item.ID)
		}
		if slices.Contains(item.Capabilities, plugin.CapSyncBackend) {
			syncBackends = append(syncBackends, item.ID)
		}
	}
	slices.Sort(syncBackends)
	return Stages{
		Guard:        StageEffectiveOrder(cfg.Plugins.Order, guardCandidates),
		Annotate:     StageEffectiveOrder(cfg.Plugins.Order, annotateCandidates),
		Enricher:     StageEffectiveOrder(cfg.Plugins.Order, enricherCandidates),
		SyncBackends: syncBackends,
	}
}

func (s *Session) Filter(query, category, language string) []api.MarketplaceEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	var filtered []api.MarketplaceEntry
	for _, entry := range s.Catalog.Plugins {
		if category == "official" && !entry.Official {
			continue
		}
		if category != "all" && category != "official" && entry.Category != category {
			continue
		}
		translated := Localized(entry, language)
		if q != "" {
			hay := strings.ToLower(strings.Join([]string{entry.Name, entry.Summary, entry.Description, entry.Author, translated.Name, translated.Summary, translated.Description, translated.Author, entry.ID}, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, translated)
	}
	return filtered
}

// Localized resolves each display field independently. A more
// specific language overrides its primary language, which overrides the
// catalog's default text. Installation and identity fields are untouched.
func Localized(entry api.MarketplaceEntry, language string) api.MarketplaceEntry {
	chain := pluginsettings.LanguageChain(language)
	for _, tag := range slices.Backward(chain) {
		for language, text := range entry.I18N {
			if !strings.EqualFold(language, tag) {
				continue
			}
			if text.Name != "" {
				entry.Name = text.Name
			}
			if text.Author != "" {
				entry.Author = text.Author
			}
			if text.Summary != "" {
				entry.Summary = text.Summary
			}
			if text.Description != "" {
				entry.Description = text.Description
			}
			if len(text.Highlights) > 0 {
				entry.Highlights = text.Highlights
			}
			if len(text.HowTo) > 0 {
				entry.HowTo = text.HowTo
			}
			if text.Privacy != "" {
				entry.Privacy = text.Privacy
			}
		}
	}
	return entry
}
