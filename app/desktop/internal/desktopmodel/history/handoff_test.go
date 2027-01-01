package history

import (
	"testing"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localdata"
)

func TestHandoffSourceRoundTrip(t *testing.T) {
	origin := string(api.OriginKindAppleHandoff)
	row := Row(localdata.HistoryItem{Origin: origin}, api.HistorySearchPreview{})
	source := searchSource(row.Source)
	if row.Source != origin || source.Kind != origin || source.DeviceID != "" {
		t.Fatalf("Handoff was projected as another source: %v", source)
	}
}
