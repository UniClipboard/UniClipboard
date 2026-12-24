package marketplace

import (
	"slices"
	"strings"

	"github.com/uniclipboard/unic/internal/localdata"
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

// Localized resolves each display field independently. A more
// specific language overrides its primary language, which overrides the
// catalog's default text. Installation and identity fields are untouched.
func Localized(entry localdata.MarketplaceEntry, language string) localdata.MarketplaceEntry {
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
