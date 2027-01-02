package mobilebench

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/e2e/mobile/d5"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

func route(batches []batch) string {
	var observed string
	for _, group := range batches {
		for _, event := range group.Transfers {
			if event.Route != "p2p" {
				return ""
			}
			path := event.Path
			if event.RelayBytes == nil || *event.RelayBytes < 0 {
				return "unknown"
			}
			if path == "direct" && *event.RelayBytes > 0 || path == "derp" && *event.RelayBytes < 3<<20 {
				return "mixed"
			}
			switch path {
			case "direct", "derp", "peer_relay", "unknown":
			case "":
				path = "unknown"
			default:
				return ""
			}
			if observed != "" && observed != path {
				return "mixed"
			}
			observed = path
		}
	}
	return observed
}

func (lab *Lab) readSync(side, raw string) ([]sample.Metric, error) {
	var proof syncProof
	data, err := os.ReadFile(filepath.Join(raw, "sync.json"))
	if err != nil || json.Unmarshal(data, &proof) != nil {
		return nil, errors.New("invalid sync proof")
	}
	values, err := lab.validateSync(side, proof)
	if err != nil {
		return nil, err
	}
	if lab.seenPeers == nil {
		lab.seenPeers = make(map[string]bool)
	}
	for _, peer := range []string{proof.Pair.Sender, proof.Pair.Receiver} {
		if lab.seenPeers[peer] {
			return nil, errors.New("D5 endpoint reused across rounds")
		}
		lab.seenPeers[peer] = true
	}
	return values, nil
}

var shaPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (lab Lab) validateSync(side string, proof syncProof) ([]sample.Metric, error) {
	if err := proof.validateDelivery(lab, side); err != nil {
		return nil, err
	}
	if len(proof.Idle) < 2 || Recovery(lab.Profile) == 0 {
		return nil, errors.New("invalid idle window")
	}
	initial := proof.Idle[0].Processes
	names, pids := map[string]bool{}, map[int]bool{}
	for _, proc := range initial {
		if proc.PID <= 0 || proc.Start == 0 || names[proc.Name] || pids[proc.PID] || proc.Name != proof.Build.Bundle && (!Android(lab.Scenario) || !strings.HasPrefix(proc.Name, pkg+":")) {
			return nil, errors.New("invalid receiver process")
		}
		names[proc.Name], pids[proc.PID] = true, true
	}
	if !names[proof.Build.Bundle] || Android(lab.Scenario) && !names[pkg+":sync"] {
		return nil, errors.New("missing receiver process")
	}
	series := syncSeries{initial: initial, limit: interval}
	if Android(lab.Scenario) {
		series.limit = 4 * time.Second
	}
	return series.metrics(lab, proof)
}

func (proof syncProof) validateDelivery(lab Lab, side string) error {
	pair := proof.Pair
	bundle, probe := "app.uniclipboard.UniClipboard.dev", ""
	if lab.Scenario == AndroidSync {
		bundle, probe = pkg, "d5-local-derp-v1"
		if proof.AndroidHome != "D1" {
			return errors.New("missing empty Android home")
		}
	}
	if proof.Build.Bundle != bundle || proof.Build.Probe != probe || proof.Build.Configuration != "Release" || proof.Build.Arch != "arm64" {
		return errors.New("invalid D5 receiver build")
	}
	if proof.Build != lab.Builds[side] || !proof.Stopped || !shaPattern.MatchString(pair.Sender) || !shaPattern.MatchString(pair.Receiver) || pair.Sender == pair.Receiver || len(proof.Batches) != 3 || len(proof.History) != 9 {
		return errors.New("invalid D5 endpoints or counts")
	}
	var hashes strings.Builder
	for _, entry := range proof.History {
		if entry.Origin != pair.Sender || !shaPattern.MatchString(entry.SHA256) {
			return errors.New("unexpected remote origin or digest")
		}
		hashes.WriteString(entry.SHA256 + "\n")
	}
	if d5.Digest([]byte(hashes.String())) != Expected("D5").SHA256 {
		return errors.New("wrong, duplicate or reordered images")
	}
	if proof.Route != "derp" && proof.Route != "direct" || proof.Route != lab.Route || route(proof.Batches) != proof.Route {
		return errors.New("unmatched D5 transport")
	}
	return nil
}

type syncSeries struct {
	initial      []counter
	previous     observation
	limit        time.Duration
	elapsed, cpu [3]time.Duration
	peak         float64
}

func (series *syncSeries) counters(point observation, index, phase int) (float64, error) {
	var total uint64
	for slot, proc := range point.Processes {
		first := series.initial[slot]
		if proc.Name != first.Name || proc.PID != first.PID || proc.Start != first.Start || proc.Bytes == 0 || proc.Bytes > 1<<40 || proc.CPU == nil {
			return 0, errors.New("missing counter or replaced process")
		}
		total += proc.Bytes
		if series.previous.Processes == nil {
			continue
		}
		before := *series.previous.Processes[slot].CPU
		if *proc.CPU < before || *proc.CPU-before > uint64(120*time.Second) {
			return 0, errors.New("CPU counter reset or invalid delta")
		}
		if index > 0 {
			series.cpu[phase] += time.Duration(*proc.CPU - before)
		}
	}
	return float64(total) / (1 << 20), nil
}

func (series *syncSeries) window(points []observation, phase, seconds int) (float64, error) {
	if len(points) < 2 {
		return 0, errors.New("missing window")
	}
	var memory []float64
	if phase != 0 && !reflect.DeepEqual(points[0], series.previous) {
		return 0, errors.New("missing shared phase boundary")
	}
	for index, point := range points {
		gap := point.Begin - series.previous.End
		maxGap := interval + 200*time.Millisecond
		if index == 0 {
			maxGap = 200 * time.Millisecond
			if phase != 0 {
				gap = 0
			}
		}
		if len(point.Processes) != len(series.initial) || gap < 0 || point.End <= point.Begin || point.End-point.Begin >= series.limit || gap > maxGap {
			return 0, errors.New("missing or late D5 sample")
		}
		if index > 0 && (phase != 1 || index != len(points)-1) && gap < interval {
			return 0, errors.New("irregular sampling")
		}
		value, err := series.counters(point, index, phase)
		if err != nil {
			return 0, err
		}
		memory = append(memory, value)
		series.previous = point
	}
	duration := series.previous.End - points[0].End
	want := time.Duration(seconds) * time.Second
	if duration <= 0 || seconds > 0 && (duration < want || points[len(points)-2].End-points[0].End >= want) {
		return 0, errors.New("invalid CPU interval")
	}
	series.elapsed[phase] += duration
	if phase == 1 {
		series.peak = max(series.peak, slices.Max(memory))
	}
	tail := memory[max(0, len(memory)-5):]
	slices.Sort(tail)
	return (tail[(len(tail)-1)/2] + tail[len(tail)/2]) / 2, nil
}

func (series *syncSeries) metrics(lab Lab, proof syncProof) ([]sample.Metric, error) {
	baseline, err := series.window(proof.Idle, 0, 5)
	if err != nil {
		return nil, err
	}
	var first, recovered float64
	var delivery time.Duration
	for index, group := range proof.Batches {
		if len(group.Transfers) != 3 || len(group.Sync) < 2 || group.Start < group.Sync[0].End || group.Start-group.Sync[0].End > 200*time.Millisecond || group.End <= group.Start || group.End > group.Sync[len(group.Sync)-1].Begin || group.End-group.Start > 90*time.Second {
			return nil, errors.New("invalid transfer window")
		}
		var batchDuration time.Duration
		for _, event := range group.Transfers {
			if event.Target != proof.Pair.Receiver || event.Status != "sent" || event.Receipt != "remote_received" || event.CommitToReceipt <= 0 || event.CommitToReceipt > 30*time.Second {
				return nil, errors.New("unconfirmed target")
			}
			batchDuration += event.CommitToReceipt
		}
		if batchDuration > group.End-group.Start {
			return nil, errors.New("invalid receipt times")
		}
		delivery += batchDuration
		if _, err := series.window(group.Sync, 1, 0); err != nil {
			return nil, err
		}
		recovered, err = series.window(group.Recovery, 2, Recovery(lab.Profile))
		if err != nil {
			return nil, err
		}
		if index == 0 {
			first = recovered
		}
	}
	values := []float64{delivery.Seconds() * 1000}
	for phase, duration := range series.elapsed {
		values = append(values, 100*float64(series.cpu[phase])/float64(duration))
	}
	values = append(values, baseline, series.peak, recovered, recovered-first)
	for _, duration := range series.elapsed {
		values = append(values, duration.Seconds()*1000)
	}
	var metrics []sample.Metric
	for index, name := range MetricNames(lab.Scenario) {
		if !ValidValue(name, values[index]) {
			return nil, errors.New("invalid D5 metric")
		}
		metrics = append(metrics, sample.Metric{Name: name, Unit: Unit(name), Value: values[index]})
	}
	return metrics, nil
}
