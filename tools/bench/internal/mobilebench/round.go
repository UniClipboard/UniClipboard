package mobilebench

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

func Unit(name string) string {
	if strings.HasSuffix(name, "_cpu_pct") {
		return "%"
	}
	switch name {
	case "rendered_frames":
		return "frames"
	case "janky_pct":
		return "%"
	case "hitch_ms_per_second":
		return "ms/s"
	}
	if strings.HasSuffix(name, "_ms") {
		return "ms"
	}
	return "MiB"
}

func ValidValue(name string, value float64) bool {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return false
	}
	if strings.HasSuffix(name, "_cpu_pct") {
		return value >= 0
	}
	if name == "growth_mib" {
		return true
	}
	switch name {
	case "rendered_frames":
		return value >= 1 && math.Trunc(value) == value
	case "janky_pct":
		return value >= 0 && value <= 100
	case "hitch_ms_per_second":
		return value >= 0 && value <= 1000
	}
	return value > 0
}

type process struct {
	Name  string `json:"name"`
	PID   int    `json:"pid"`
	Start uint64 `json:"start"`
	PSS   int64  `json:"pss"`
}

type reading struct {
	Begin     float64   `json:"begin"`
	End       float64   `json:"end"`
	Processes []process `json:"processes"`
}

const pkg = "app.uniclipboard.android.dev"

func foregroundPSS(initial []process, points []reading) ([]float64, error) {
	var series [3][]int64
	invalid := errors.New("incomplete foreground PSS window")
	if len(points) != len(steady) || len(initial) < 2 {
		return nil, invalid
	}
	for index, point := range points {
		target := float64(steady[index]) * 1000
		if point.Begin < target || point.End < point.Begin || point.End > target+1000 || len(point.Processes) != len(initial) {
			return nil, invalid
		}
		var values [3]int64
		names, pids := map[string]bool{}, map[int]bool{}
		for position, item := range point.Processes {
			identity := item
			identity.PSS = 0
			if identity != initial[position] || item.PID <= 0 || item.Start == 0 || item.PSS <= 0 || names[item.Name] || pids[item.PID] {
				return nil, invalid
			}
			names[item.Name], pids[item.PID] = true, true
			switch item.Name {
			case pkg:
				values[1] = item.PSS
			case pkg + ":sync":
				values[2] = item.PSS
			default:
				if !strings.HasPrefix(item.Name, pkg+":") {
					return nil, invalid
				}
			}
			values[0] += item.PSS
		}
		if values[1] == 0 || values[2] == 0 {
			return nil, invalid
		}
		for slot, value := range values {
			series[slot] = append(series[slot], value)
		}
	}
	var result []float64
	for _, values := range series {
		slices.Sort(values)
		result = append(result, float64(values[2]+values[3])/2048)
	}
	return result, nil
}

func (lab *Lab) androidRound(ctx context.Context, side, raw string) ([]sample.Metric, error) {
	if !lab.ownsAVD(ctx) {
		return nil, errors.New("lost dedicated AVD")
	}
	if err := checkPower(ctx); err != nil {
		return nil, err
	}
	build, err := inspectAPK(ctx, filepath.Join(filepath.Dir(lab.round), "android.mjs"), side, lab.Scenario)
	if err != nil || build != lab.Builds[side] {
		return nil, errors.New("APK changed")
	}
	metrics, err := lab.observe(ctx, side, raw, apk(side))
	if !lab.ownsAVD(ctx) {
		return nil, errors.New("AVD replaced")
	}
	return metrics, errors.Join(err, checkPower(ctx))
}

func (lab *Lab) observe(ctx context.Context, side, raw, target string) ([]sample.Metric, error) {
	id := lab.Scenario
	build := lab.Builds[side]
	name := build.Name
	if Android(id) {
		name = lab.avd.name
	}
	output, err := command(ctx, "node", lab.round, id, lab.device, raw, target, name, build.SHA256)
	if err != nil {
		return nil, errors.New("mobile observation failed, inspect raw/round.json")
	}
	if output != "verified" {
		return nil, errors.New("missing verified interaction evidence")
	}
	return lab.readRound(side, raw)
}

func (lab *Lab) readRound(side, raw string) ([]sample.Metric, error) {
	id, build := lab.Scenario, lab.Builds[side]
	var receipt struct {
		Action      string     `json:"action"`
		Verified    bool       `json:"verified"`
		Completed   bool       `json:"completed"`
		Stopped     bool       `json:"stopped"`
		SHA256      string     `json:"sha256"`
		Steps       []string   `json:"steps"`
		Manifest    Manifest   `json:"manifest"`
		Initial     []process  `json:"initial"`
		Points      []reading  `json:"points"`
		Values      []*float64 `json:"values"`
		Environment string     `json:"environment"`
	}
	data, err := os.ReadFile(filepath.Join(raw, "round.json"))
	if err != nil || json.Unmarshal(data, &receipt) != nil || !receipt.Verified || receipt.Action != Action(id) {
		return nil, errors.New("missing verified interaction evidence")
	}
	if receipt.SHA256 != build.SHA256 || len(receipt.Steps) == 0 || (Action(id) != "" && !receipt.Completed) {
		return nil, errors.New("incomplete mobile action")
	}
	if Android(id) {
		if !receipt.Stopped || receipt.Manifest != Expected(Dataset(id)) || receipt.Environment == "" {
			return nil, errors.New("invalid Android fixture or environment")
		}
		if lab.Display == "" {
			lab.Display = receipt.Environment
		}
		if lab.Display != receipt.Environment {
			return nil, errors.New("Android display changed")
		}
	}
	var values []float64
	if Action(id) == "" {
		values, err = foregroundPSS(receipt.Initial, receipt.Points)
		if err != nil {
			return nil, err
		}
	} else {
		for _, value := range receipt.Values {
			if value == nil {
				return nil, errors.New("missing frame metric")
			}
			values = append(values, *value)
		}
	}
	names := MetricNames(id)
	if len(values) != len(names) {
		return nil, errors.New("missing mobile metric")
	}
	var result []sample.Metric
	for index, name := range names {
		if !ValidValue(name, values[index]) {
			return nil, errors.New("invalid mobile metric")
		}
		result = append(result, sample.Metric{Name: name, Unit: Unit(name), Value: values[index]})
	}
	return result, nil
}
