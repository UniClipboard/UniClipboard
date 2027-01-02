package mobilebench

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

func (lab *Lab) Replay(side, raw string) ([]sample.Metric, error) {
	id := lab.Scenario
	if Sync(id) {
		return lab.readSync(side, raw)
	}
	if Android(id) {
		if lab.Display == "" {
			return nil, errors.New("missing AVD display")
		}
		return lab.readRound(side, raw)
	}
	var record proof
	data, err := os.ReadFile(filepath.Join(raw, "flow.json"))
	if err != nil || json.Unmarshal(data, &record) != nil || !record.Diagnostic || !record.Stopped ||
		record.Build != lab.Builds[side] || record.PID <= 0 || record.Start == 0 {
		return nil, errors.New("invalid launch or cleanup")
	}
	home := record.Home
	if id == ID {
		if home != nil || record.Before < 3*time.Second || record.Before >= 5*time.Second || record.After < 20*time.Second {
			return nil, errors.New("invalid welcome window")
		}
	} else if home == nil || home.Dataset != Dataset(id) || home.Seed != Expected(Dataset(id)) || !home.Verified {
		return nil, errors.New("invalid home fixture")
	}
	if Action(id) != "" {
		return lab.readRound(side, raw)
	}
	data, err = os.ReadFile(filepath.Join(raw, "memory.jsonl"))
	if err != nil {
		return nil, err
	}
	var points []point
	for line := range bytes.Lines(data) {
		var item point
		if err := json.Unmarshal(line, &item); err != nil {
			return nil, err
		}
		points = append(points, item)
	}
	initial := sampler.ProcessSample{PID: record.PID, StartTicks: record.Start}
	if home == nil {
		return metrics(initial, points)
	}
	if (home.State != "runningBackground" && home.State != "runningBackgroundSuspended") || home.Checks < 1 || home.Checks > 10 {
		return nil, errors.New("missing background observation")
	}
	return homeMetrics(initial, points, home)
}
