package mobilebench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/e2e/mobile/d5"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

func Recovery(profile string) int {
	switch profile {
	case "quick":
		return 3
	case "standard":
		return 10
	case "soak":
		return 35
	}
	return 0
}

func (lab *Lab) buildTools(ctx context.Context, root string) error {
	dir, err := os.MkdirTemp("/private/tmp", "d5-")
	if err != nil {
		return err
	}
	lab.tools = dir
	for name, path := range map[string]string{"sender": "./e2e/ios-sync-latency/lab", "derp": "./e2e/mobile-to-desktop/derp"} {
		build := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(dir, name), path)
		build.Dir = root
		if build.Run() != nil {
			return fmt.Errorf("build D5 %s", name)
		}
	}
	return nil
}

type counter struct {
	Name  string
	PID   int
	Start uint64
	Bytes uint64
	CPU   *uint64
}

type observation struct {
	Begin, End time.Duration
	Processes  []counter
}

type batch struct {
	Start, End     time.Duration
	Transfers      []d5.Delivery
	Sync, Recovery []observation
}

type syncProof struct {
	AndroidHome string `json:",omitempty"`
	Build       Build
	Pair        d5.Pair
	Idle        []observation
	Batches     []batch
	History     []d5.Entry
	Route       string
	Stopped     bool
}

type endpoint struct {
	androidHome string
	read        func() ([]counter, error)
	stop        func() error
}

func (lab *Lab) iosReceiver(ctx context.Context, side, dir string) (endpoint, error) {
	executable, err := lab.install(ctx, side)
	if err != nil {
		return endpoint{}, err
	}
	var info struct {
		Map string `json:"map_url"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "derp.json"))
	if err != nil || json.Unmarshal(data, &info) != nil || info.Map == "" {
		return endpoint{}, errors.New("missing map")
	}
	bundle := lab.Builds[side].Bundle
	profile := filepath.Join(dir, "receiver")
	launch := exec.CommandContext(ctx, "xcrun", "simctl", "launch", lab.device, bundle, "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN")
	launch.Env = append(os.Environ(), "SIMCTL_CHILD_UNIC_MOBILE_DATA_DIR="+profile, "SIMCTL_CHILD_UNIC_MOBILE_CACHE_DIR="+filepath.Join(profile, "cache"), "SIMCTL_CHILD_UNIC_TAILCAT_DERP_MAP_URL="+info.Map)
	output, err := launch.Output()
	if err != nil {
		return endpoint{}, errors.New("launch receiver")
	}
	stop := func() error {
		_, terminate := sim(context.Background(), "terminate", lab.device, bundle)
		_, remove := sim(context.Background(), "uninstall", lab.device, bundle)
		return errors.Join(terminate, remove)
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(string(output)), bundle+": "))
	if err != nil || pid <= 0 {
		return endpoint{}, errors.Join(errors.New("invalid receiver PID"), stop())
	}
	initial, err := confirm(ctx, pid, executable)
	if err != nil {
		return endpoint{}, errors.Join(err, stop())
	}
	return endpoint{stop: stop, read: func() ([]counter, error) {
		current, err := sampler.SampleProcess(pid)
		if err != nil || current.StartTicks != initial.StartTicks {
			return nil, errors.New("receiver replaced")
		}
		return []counter{{bundle, pid, current.StartTicks, current.PhysFootprintBytes, &current.CPUTotalNS}}, nil
	}}, nil
}

func (lab *Lab) syncRound(ctx context.Context, side, raw string) (metrics []sample.Metric, err error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	record := syncProof{Build: lab.Builds[side]}
	defer func() {
		data, marshalErr := json.MarshalIndent(record, "", "  ")
		err = errors.Join(err, marshalErr, os.WriteFile(filepath.Join(raw, "sync.json"), data, 0o600))
	}()
	check := checkHost
	if Android(lab.Scenario) {
		check = checkPower
	}
	if err := check(ctx); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(lab.tools, "round-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	ready := filepath.Join(dir, "derp.json")
	derp := exec.CommandContext(ctx, filepath.Join(lab.tools, "derp"), "--ready", ready)
	if err := derp.Start(); err != nil {
		return nil, err
	}
	defer func() { _ = derp.Process.Kill(); _ = derp.Wait() }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(25 * time.Millisecond) {
		if _, statErr := os.Stat(ready); statErr == nil {
			break
		}
		if time.Now().After(deadline) {
			return nil, errors.New("DERP startup")
		}
	}
	if err := lab.transfer(ctx, side, dir, &record); err != nil {
		return nil, err
	}
	if err := check(ctx); err != nil {
		return nil, err
	}
	record.Route = route(record.Batches)
	return lab.validateSync(side, record)
}

type senderDiagnostic struct {
	failure error
}

func (diagnostic *senderDiagnostic) Write(data []byte) (int, error) {
	message := strings.TrimSpace(string(data))
	if reason, found := strings.CutPrefix(message, "latency fixture: "); found {
		switch reason {
		case "pairing failed", "enable sender audit", "relay counter unavailable", "invalid relay counter",
			"import PNG", "submit PNG", "flush audit", "list audit", "read audit", "duplicate route result",
			"timed out: route result", "query history", "unexpected remote record", "invalid blob", "invalid payload", "read history":
			diagnostic.failure = errors.New("D5 sender: " + reason)
		default:
			if strings.HasPrefix(reason, "wrong completion:") {
				diagnostic.failure = errors.New("D5 sender: wrong completion")
			}
		}
	}
	return len(data), nil
}

func (lab *Lab) transfer(ctx context.Context, side, dir string, record *syncProof) (err error) {
	sender := exec.CommandContext(ctx, filepath.Join(lab.tools, "sender"), "d5", dir)
	var diagnostic senderDiagnostic
	sender.Stderr = &diagnostic
	sender.Env = append(os.Environ(), "IN_TS_TEST=true", "TS_DEBUG_NEVER_DIRECT_UDP="+strconv.FormatBool(lab.Route == "derp"))
	input, err := sender.StdinPipe()
	if err != nil {
		return err
	}
	output, err := sender.StdoutPipe()
	if err != nil {
		return err
	}
	if err := sender.Start(); err != nil {
		return err
	}
	defer func() {
		if sender.ProcessState == nil {
			_ = sender.Process.Kill()
			_ = sender.Wait()
		}
		if err != nil && diagnostic.failure != nil {
			err = errors.Join(err, diagnostic.failure)
		}
	}()
	request, response := json.NewEncoder(input), json.NewDecoder(output)
	if response.Decode(&record.Pair) != nil {
		return errors.New("D5 pairing failed")
	}
	start := lab.iosReceiver
	if Android(lab.Scenario) {
		start = lab.androidReceiver
	}
	receiver, err := start(ctx, side, dir)
	if err != nil {
		return err
	}
	record.AndroidHome = receiver.androidHome
	defer func() {
		if receiver.stop != nil {
			err = errors.Join(err, receiver.stop())
		}
	}()
	for deadline := time.Now().Add(45 * time.Second); ; time.Sleep(250 * time.Millisecond) {
		var connected bool
		if request.Encode("connected") != nil || response.Decode(&connected) != nil || time.Now().After(deadline) {
			return errors.New("receiver not connected")
		}
		if connected {
			break
		}
	}
	if err := record.measure(receiver, request, response, lab.Profile); err != nil {
		return err
	}
	err = receiver.stop()
	receiver.stop = nil
	if err != nil {
		return err
	}
	record.Stopped = true
	if request.Encode("verify") != nil || response.Decode(&record.History) != nil || sender.Wait() != nil {
		return errors.New("receiver verification failed")
	}
	return nil
}

func (record *syncProof) measure(receiver endpoint, request *json.Encoder, response *json.Decoder, profile string) error {
	clock := time.Now()
	take := func(points *[]observation) error {
		begin := time.Since(clock)
		rows, err := receiver.read()
		*points = append(*points, observation{begin, time.Since(clock), rows})
		return err
	}
	window := func(points *[]observation, seconds int) error {
		for {
			if len(*points) != 0 {
				time.Sleep(interval)
			}
			if err := take(points); err != nil {
				return err
			}
			items := *points
			if items[len(items)-1].End-items[0].End >= time.Duration(seconds)*time.Second {
				return nil
			}
		}
	}
	if err := window(&record.Idle, 5); err != nil {
		return err
	}
	last := record.Idle[len(record.Idle)-1]
	for index := range 3 {
		record.Batches = append(record.Batches, batch{})
		current := &record.Batches[index]
		current.Sync = []observation{last}
		current.Start = time.Since(clock)
		done := make(chan batch, 1)
		go func() {
			var sent batch
			for range 3 {
				var event d5.Delivery
				if request.Encode("send") != nil || response.Decode(&event) != nil {
					break
				}
				sent.Transfers = append(sent.Transfers, event)
			}
			sent.End = time.Since(clock)
			done <- sent
		}()
		if err := sampleTransfer(current, done, take); err != nil {
			return err
		}
		current.Recovery = []observation{current.Sync[len(current.Sync)-1]}
		if err := window(&current.Recovery, Recovery(profile)); err != nil {
			return err
		}
		last = current.Recovery[len(current.Recovery)-1]
	}
	return nil
}

const interval = 500 * time.Millisecond

func sampleTransfer(current *batch, done <-chan batch, take func(*[]observation) error) error {
	for {
		select {
		case sent := <-done:
			current.End, current.Transfers = sent.End, sent.Transfers
			if len(sent.Transfers) != 3 {
				return errors.New("missing sender receipt")
			}
			return take(&current.Sync)
		case <-time.After(interval):
			if err := take(&current.Sync); err != nil {
				return err
			}
		}
	}
}
