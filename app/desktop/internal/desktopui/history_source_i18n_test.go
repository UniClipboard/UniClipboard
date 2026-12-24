package desktopui

import (
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestHistorySourceLabelsUseCurrentLanguage(t *testing.T) {
	d := fixtureView(&viewState{live: fixtureBinding(&fixtureOptions{
		catalogue: map[string][]engineapi.HistorySearchCandidate{
			"source": {
				{Value: "local", Label: "本机"},
				{Value: "migration", Label: "从旧版导入"},
				{Value: "device-test", Label: "本机"},
			},
		},
	})})
	p := &quickPanelState{queue: fixtureQueue(), live: &quickLive{binding: d.live}}
	var oldFilter browse.Candidate
	for _, locale := range []struct {
		id, local, migration string
	}{
		{"en", "This device", "Imported from an earlier version"},
		{"zh-CN", "本机", "从旧版导入"},
		{"de", "Dieses Gerät", "Aus einer früheren Version importiert"},
	} {
		t.Run(locale.id, func(t *testing.T) {
			d.live.read.Language = locale.id
			want := map[string]string{"local": locale.local, "migration": locale.migration, "device-test": "本机"}
			for id, label := range want {
				if got := d.historySourceName(browse.Entry{Source: id}); got != label {
					t.Errorf("history source %s = %q, want %q", id, got, label)
				}
			}
			searchLabels := make(map[string]string)
			for _, candidate := range fixtureCandidates(d.live.read, "@") {
				searchLabels[candidate.Value] = d.live.read.CandidateLabel(candidate)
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
			seen := make(map[string]bool)
			d.live.read.Search.Buffer = "@"
			d.live.read.Search.Initialized = true
			d.live.read.Search.Change(d.live.read, 1, 1)
			for _, candidate := range p.suggestions() {
				id := candidate.Value
				label, ok := want[id]
				if !ok {
					t.Errorf("unexpected source filter ID %q", id)
					continue
				}
				seen[id] = true
				if d.live.read.CandidateLabel(candidate) != label || p.filterLabel(candidate) != "@"+label {
					t.Errorf("Quick Panel source %s shows %+v, want %q and original ID", id, candidate, label)
				}
				if id == "local" && candidate.Label != "本机" {
					t.Errorf("raw search alias = %q, want original catalogue label", candidate.Label)
				}
				if locale.id == "en" && id == "migration" {
					oldFilter = candidate
				}
			}
			if len(seen) != len(want) {
				t.Fatalf("Quick Panel source IDs = %v, want %v", seen, want)
			}
			if got := p.filterLabel(oldFilter); got != "@"+locale.migration {
				t.Errorf("existing Quick Panel filter label = %q, want %q", got, "@"+locale.migration)
			}
		})
	}
	d.live.read.Loaded = false
	d.live.read.Language = "en"
	if got := d.live.read.SourceName("local"); got != "This device" {
		t.Errorf("local label without a catalogue = %q", got)
	}
}
