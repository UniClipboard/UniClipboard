package mobilebench

import (
	"os/exec"
	"slices"
	"testing"
)

func TestForegroundPSS(t *testing.T) {
	initial := []process{{pkg, 42, 1, 0}, {pkg + ":sync", 43, 2, 0}, {pkg + ":other", 44, 3, 0}}
	var points []reading
	for index, second := range steady {
		rows := slices.Clone(initial)
		rows[0].PSS = int64(index+1) * 1024
		rows[1].PSS = int64(6-index) * 1024
		rows[2].PSS = 512
		points = append(points, reading{float64(second) * 1000, float64(second)*1000 + 500, rows})
	}
	result, err := foregroundPSS(initial, points)
	if err != nil || !slices.Equal(result, []float64{7.5, 3.5, 3.5}) {
		t.Fatalf("%v %v", result, err)
	}
	if _, err := foregroundPSS(initial, points[:5]); err == nil {
		t.Fatal("missing sample")
	}
	for _, change := range []func(*reading){
		func(item *reading) { item.Begin-- },
		func(item *reading) { item.End += 1000 },
		func(item *reading) { item.Processes = item.Processes[:2] },
		func(item *reading) { item.Processes[1].PID++ },
		func(item *reading) { item.Processes[1].Start++ },
		func(item *reading) { item.Processes[1].PSS = 0 },
		func(item *reading) { item.Processes[1] = item.Processes[0] },
	} {
		bad := slices.Clone(points)
		bad[1].Processes = slices.Clone(points[1].Processes)
		change(&bad[1])
		if _, err := foregroundPSS(initial, bad); err == nil {
			t.Fatal("invalid PSS observation accepted")
		}
	}
}

func TestInteractionEvidence(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires Node")
	}
	cmd := exec.Command("node", "--test", Perf+"parsers.test.mjs")
	cmd.Dir = "../../../.."
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}
