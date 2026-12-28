package history

import (
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestHistorySourceLabelsUseCurrentLanguage(t *testing.T) {
	d := historyFixture(t, nil)
	d.browser.Catalogue = map[string][]engineapi.HistorySearchCandidate{
		"source": {
			{Value: "local", Label: "本机"},
			{Value: "migration", Label: "从旧版导入"},
			{Value: "device-test", Label: "本机"},
		},
	}
	for _, locale := range []struct {
		id, local, migration string
	}{
		{"en", "This device", "Imported from an earlier version"},
		{"zh-CN", "本机", "从旧版导入"},
		{"de", "Dieses Gerät", "Aus einer früheren Version importiert"},
	} {
		t.Run(locale.id, func(t *testing.T) {
			d.browser.Language = locale.id
			want := map[string]string{"local": locale.local, "migration": locale.migration, "device-test": "本机"}
			for id, label := range want {
				if got := d.historySourceName(browse.Entry{Source: id}); got != label {
					t.Errorf("history source %s = %q, want %q", id, got, label)
				}
			}
			searchLabels := make(map[string]string)
			editor := browse.Editor{Buffer: "@", Initialized: true, Start: 1, End: 1}
			editor.Refresh(d.browser)
			for _, candidate := range editor.Options {
				searchLabels[candidate.Value] = d.browser.CandidateLabel(candidate)
			}
			popoverLabels := make(map[string]string)
			for _, pair := range d.filterPopoverSources() {
				popoverLabels[pair[0]] = pair[1]
			}
			for id, label := range want {
				if got := searchLabels[id]; got != label {
					t.Errorf("history search candidate %s label = %q, want %q", id, got, label)
				}
				if got := popoverLabels[id]; got != label {
					t.Errorf("history filter %s label = %q, want %q", id, got, label)
				}
			}
		})
	}
	d.browser.Loaded = false
	d.browser.Language = "en"
	if got := d.browser.SourceName("local"); got != "This device" {
		t.Errorf("local label without a catalogue = %q", got)
	}
}

func TestLiveProductionParityHelpers(t *testing.T) {
	// 1. projectHistory formats TotalBytes with desktopkit.FormatBytes for readable cards and facts.
	small := browse.ProjectHistory(api.HistoryItem{ID: "a", Kind: "text", TotalBytes: 42})
	if small.Size != "42 B" {
		t.Fatalf("small size=%q, want 42 B", small.Size)
	}
	large := browse.ProjectHistory(api.HistoryItem{ID: "b", Kind: "image", TotalBytes: 286 * 1024})
	if large.Size != "286.0 KB" {
		t.Fatalf("large size=%q, want 286.0 KB", large.Size)
	}

	// 2. entryBodyText falls back to search preview before detail text is prefetched.
	e := browse.Entry{Title: "Title", Preview: "Title\nSecond line preview"}
	if got := browse.BodyText(e); got != e.Preview {
		t.Fatalf("entryBodyText=%q, want preview fallback", got)
	}
	if got := listRowExcerpt(e, e.Title); got != "Second line preview" {
		t.Fatalf("listRowExcerpt=%q, want Second line preview", got)
	}

	// 3. Live filter popover exposes only Engine-supported types, includes catalogue sources,
	//    and generates prospective count queries.
	d := historyFixture(t, nil)
	d.browser.Catalogue = map[string][]engineapi.HistorySearchCandidate{
		"source": {
			{Value: "local", Label: "本机"},
			{Value: "external", Label: "外部来源"},
		},
	}
	kinds := browse.Types
	for _, k := range kinds {
		if k[1] == "代码" || k[1] == "链接" {
			t.Fatalf("live filter popover must not expose unsupported kind %q", k)
		}
	}
	foundRich := false
	for _, k := range kinds {
		if k[1] == "富文本" {
			foundRich = true
		}
	}
	if !foundRich {
		t.Fatalf("live filter popover missing 富文本: %v", kinds)
	}
	foundExternal := false
	for _, src := range d.filterPopoverSources() {
		if src[0] == "external" {
			foundExternal = true
		}
	}
	if !foundExternal {
		t.Fatalf("live filter popover missing catalogue source external: %v", d.filterPopoverSources())
	}
	if qs := d.filterPopoverProspectiveQueries(); len(qs) == 0 {
		t.Fatal("expected prospective queries for live filter popover")
	}
}
