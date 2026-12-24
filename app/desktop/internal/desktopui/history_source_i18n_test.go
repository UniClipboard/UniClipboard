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
	for _, locale := range []struct {
		id, local, migration string
	}{
		{"en", "This device", "Imported from an earlier version"},
		{"zh-CN", "本机", "从旧版导入"},
		{"de", "Dieses Gerät", "Aus einer früheren Version importiert"},
	} {
		t.Run(locale.id, func(t *testing.T) {
			d.live.Browse.Language = locale.id
			want := map[string]string{"local": locale.local, "migration": locale.migration, "device-test": "本机"}
			for id, label := range want {
				if got := d.historySourceName(browse.Entry{Source: id}); got != label {
					t.Errorf("history source %s = %q, want %q", id, got, label)
				}
			}
			searchLabels := make(map[string]string)
			for _, candidate := range fixtureCandidates(d.live.Browse, "@") {
				searchLabels[candidate.Value] = d.live.Browse.CandidateLabel(candidate)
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
	d.live.Browse.Loaded = false
	d.live.Browse.Language = "en"
	if got := d.live.Browse.SourceName("local"); got != "This device" {
		t.Errorf("local label without a catalogue = %q", got)
	}
}
