package marketplace

import (
	"slices"
	"strings"

	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/marketplace"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
	"github.com/uniclipboard/unic/plugin"
)

func (s *Session) Stages(cfg form.Fields) port.Stages {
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
	return port.Stages{
		Guard:        port.StageEffectiveOrder(cfg.Plugins.Order, guardCandidates),
		Annotate:     port.StageEffectiveOrder(cfg.Plugins.Order, annotateCandidates),
		Enricher:     port.StageEffectiveOrder(cfg.Plugins.Order, enricherCandidates),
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
		translated := port.Localized(entry, language)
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
