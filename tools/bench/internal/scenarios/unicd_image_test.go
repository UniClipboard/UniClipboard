package scenarios

import (
	"slices"
	"testing"
)

func TestParseUnicdImageScenariosAndDefaults(t *testing.T) {
	// Default suite must remain unchanged (opt-in only).
	all := AllScenarioIDs()
	if slices.Contains(all, ScenarioUnicdImage) || slices.Contains(all, ScenarioUnicdImagePaired) {
		t.Fatalf("unicd image scenarios must remain opt-in, not in AllScenarioIDs(): %v", all)
	}

	parsed, err := ParseScenarios("unicd-image,unicd-image-paired")
	if err != nil {
		t.Fatalf("ParseScenarios: %v", err)
	}
	if len(parsed) != 2 || parsed[0] != ScenarioUnicdImage || parsed[1] != ScenarioUnicdImagePaired {
		t.Fatalf("unexpected parsed suite: %v", parsed)
	}
	if !isHeadlessOnlySuite(parsed) {
		t.Fatal("expected unicd-image,unicd-image-paired to be headless-only")
	}
	if isHeadlessOnlySuite([]string{ScenarioUnicdImage, ScenarioBgIdleNormal}) {
		t.Fatal("mixed suite must not be headless-only")
	}

	opts := Options{
		Suite:   parsed,
		Track:   TrackBoth,
		Profile: ProfileDefault,
	}
	if err := opts.SetDatasets(""); err != nil {
		t.Fatalf("SetDatasets: %v", err)
	}
	if opts.Track != TrackProduction {
		t.Fatalf("headless-only default track = %q, want %q", opts.Track, TrackProduction)
	}
	if len(opts.Datasets) != 0 {
		t.Fatalf("headless-only default datasets = %v, want empty", opts.Datasets)
	}
}
