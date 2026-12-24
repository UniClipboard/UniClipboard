package panel

import (
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestQuickPanelSourceLabelsUseCurrentLanguage(t *testing.T) {
	l := newStaticLiveState()
	l.Browse.Catalogue = map[string][]engineapi.HistorySearchCandidate{
		"source": {
			{Value: "local", Label: "本机"},
			{Value: "migration", Label: "从旧版导入"},
			{Value: "device-test", Label: "本机"},
		},
	}
	p := &View{queue: fixtureQueue(), live: &quickLive{binding: l}}
	var oldFilter browse.Candidate
	for _, locale := range []struct {
		id, local, migration string
	}{
		{"en", "This device", "Imported from an earlier version"},
		{"zh-CN", "本机", "从旧版导入"},
		{"de", "Dieses Gerät", "Aus einer früheren Version importiert"},
	} {
		t.Run(locale.id, func(t *testing.T) {
			l.Browse.Language = locale.id
			want := map[string]string{"local": locale.local, "migration": locale.migration, "device-test": "本机"}
			seen := make(map[string]bool)
			l.Browse.Search.Buffer = "@"
			l.Browse.Search.Initialized = true
			l.Browse.Search.Change(l.Browse, 1, 1)
			for _, candidate := range p.Suggestions() {
				id := candidate.Value
				label, ok := want[id]
				if !ok {
					t.Errorf("unexpected source filter ID %q", id)
					continue
				}
				seen[id] = true
				if l.Browse.CandidateLabel(candidate) != label || p.filterLabel(candidate) != "@"+label {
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
}
