package mobilebench

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

const simulatorRuntime = "com.apple.CoreSimulator.SimRuntime.iOS-26-5"
const model = "iPhone 16 Pro"

type Build struct {
	Probe         string `json:"probe,omitempty"`
	Commit        string `json:"commit"`
	SHA256        string `json:"sha256"`
	Name          string `json:"name"`
	Bundle        string `json:"bundle"`
	Configuration string `json:"configuration"`
	Version       string `json:"version"`
	Number        string `json:"build"`
	Arch          string `json:"arch"`
}

type Lab struct {
	Profile           string `json:"profile,omitempty"`
	Route             string `json:"route,omitempty"`
	tools             string
	seenPeers         map[string]bool
	Scenario          string `json:"scenario"`
	Display           string `json:"display,omitempty"`
	round             string
	avd               *emulator
	ClipboardIsolated bool             `json:"clipboard_isolated,omitempty"`
	Cleaned           bool             `json:"cleaned"`
	Power             string           `json:"power"`
	Thermal           string           `json:"thermal"`
	Builds            map[string]Build `json:"builds"`
	Runtime           string           `json:"runtime"`
	Model             string           `json:"model"`
	Host              string           `json:"host"`
	device            string
	flow              string
	home              string
	driver            bool
}

func command(ctx context.Context, tool string, args ...string) (string, error) {
	timeout := 150 * time.Second
	if tool == "node" && filepath.Base(args[0]) == "round.mjs" {
		timeout = 4 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, tool, args...).Output()
	if err != nil {
		return "", fmt.Errorf("%s %s failed", tool, filepath.Base(args[0]))
	}
	return strings.TrimSpace(string(output)), nil
}

func sim(ctx context.Context, args ...string) (string, error) {
	return command(ctx, "xcrun", append([]string{"simctl"}, args...)...)
}

func app(side string) string {
	if side == "base" {
		return os.Getenv("UNIC_IOS_BASE_APP")
	}
	return os.Getenv("UNIC_IOS_APP")
}

func inspect(ctx context.Context, flow, side string) (Build, error) {
	var build Build
	if !filepath.IsAbs(app(side)) {
		return build, errors.New("provide absolute Release app path")
	}
	data, err := command(ctx, "node", flow, "inspect", app(side))
	if err != nil || json.Unmarshal([]byte(data), &build) != nil || build.SHA256 == "" {
		return build, fmt.Errorf("invalid %s simulator app or build receipt", side)
	}
	return build, nil
}

func Check(ctx context.Context, id string) error {
	if Sync(id) {
		if path := os.Getenv("UNIC_D5_PATH"); path != "" && path != "derp" && path != "direct" {
			return errors.New("expected direct or derp for UNIC_D5_PATH")
		}
	}
	if Android(id) {
		if os.Getenv("UNIC_ANDROID_LAB") != "create" {
			return errors.New("set UNIC_ANDROID_LAB=create to authorize a fresh AVD")
		}
		if _, err := os.Stat(filepath.Join(os.Getenv("ANDROID_HOME"), imagePath, "system.img")); err != nil {
			return errors.New("install Android 35 Google APIs arm64 image")
		}
		for _, side := range []string{"candidate", "base"} {
			if side == "base" && apk(side) == "" {
				continue
			}
			if _, err := inspectAPK(ctx, Perf+"android.mjs", side, id); err != nil {
				return err
			}
		}
		return checkPower(ctx)
	}
	if os.Getenv("UNIC_IOS_LAB") != "create" {
		return errors.New("set UNIC_IOS_LAB=create to authorize a fresh simulator")
	}
	if _, err := os.Stat("e2e/mobile/node_modules/.bin/agent-device"); err != nil && !Sync(id) {
		return errors.New("install e2e/mobile dependencies")
	}
	list, err := sim(ctx, "list", "runtimes", "available", "--json")
	if err != nil || !strings.Contains(list, simulatorRuntime) {
		return errors.New("install iOS 26.5 simulator runtime")
	}
	if _, err := inspect(ctx, Flow, "candidate"); err != nil {
		return err
	}
	if app("base") != "" {
		_, err = inspect(ctx, Flow, "base")
	}
	if err != nil {
		return err
	}
	return checkHost(ctx)
}

func (lab *Lab) Start(ctx context.Context, root string, commits map[string]string) error {
	lab.round = filepath.Join(root, Perf, "round.mjs")
	lab.flow = filepath.Join(root, Flow)
	lab.home = filepath.Join(root, HomeFlow)
	lab.Builds = map[string]Build{}
	for side, commit := range commits {
		var build Build
		var err error
		if Android(lab.Scenario) {
			build, err = inspectAPK(ctx, filepath.Join(root, Perf, "android.mjs"), side, lab.Scenario)
		} else {
			build, err = inspect(ctx, lab.flow, side)
		}
		if err != nil {
			return err
		}
		if build.Commit != commit {
			return fmt.Errorf("%s app source does not match selected revision", side)
		}
		lab.Builds[side] = build
	}
	lab.Model, lab.Runtime = model, simulatorRuntime
	host, err := command(ctx, "sw_vers", "-buildVersion")
	if err != nil {
		return err
	}
	lab.Host = host
	lab.Power, lab.Thermal = "AC", "nominal"
	if Sync(lab.Scenario) {
		lab.Route = os.Getenv("UNIC_D5_PATH")
		if lab.Route == "" {
			lab.Route = "derp"
		}
		if err := lab.buildTools(ctx, root); err != nil {
			return err
		}
	}
	if Android(lab.Scenario) {
		return lab.startAVD(ctx)
	}
	if err := checkHost(ctx); err != nil {
		return err
	}
	lab.ClipboardIsolated = true
	device, err := sim(ctx, "create", "Unic iOS Benchmark", model, simulatorRuntime)
	if err != nil || !regexp.MustCompile(`^[A-Fa-f0-9]{8}(-[A-Fa-f0-9]{4}){3}-[A-Fa-f0-9]{12}$`).MatchString(device) {
		return errors.New("cannot create isolated simulator")
	}
	lab.device = device
	_, err = sim(ctx, "bootstatus", device, "-b")
	return err
}

func (lab *Lab) Close() (result error) {
	if lab.tools != "" {
		defer func() {
			result = errors.Join(result, os.RemoveAll(lab.tools))
			lab.Cleaned = result == nil && lab.Cleaned
		}()
	}
	if lab.avd != nil {
		err := lab.avd.close()
		lab.Cleaned = err == nil
		return err
	}
	if lab.device == "" {
		return nil
	}
	ctx := context.Background()
	var driverErr error
	if lab.driver {
		_, driverErr = command(ctx, "node", lab.flow, "close", lab.device)
	}
	_, shutdown := sim(ctx, "shutdown", lab.device)
	_, remove := sim(ctx, "delete", lab.device)
	err := errors.Join(driverErr, shutdown, remove)
	lab.Cleaned = err == nil
	return err
}

func checkHost(ctx context.Context) error {
	sharing, err := command(ctx, "defaults", "read", "com.apple.iphonesimulator", "PasteboardAutomaticSync")
	if err != nil || sharing != "0" {
		return errors.New("disable Simulator automatic pasteboard sync before testing")
	}
	return checkPower(ctx)
}

func checkPower(ctx context.Context) error {
	power, err := command(ctx, "pmset", "-g", "batt")
	if err != nil || !strings.HasPrefix(power, "Now drawing from 'AC Power'") {
		return errors.New("mobile benchmark requires AC power")
	}
	thermal, err := command(ctx, "osascript", "-l", "JavaScript", "-e", `ObjC.import("Foundation"); $.NSProcessInfo.processInfo.thermalState`)
	if err != nil || thermal != "0" {
		return errors.New("mobile benchmark requires nominal thermal state")
	}
	return nil
}

func (lab *Lab) install(ctx context.Context, side string) (string, error) {
	build := lab.Builds[side]
	current, err := inspect(ctx, lab.flow, side)
	if err != nil || current != build {
		return "", errors.New("app changed during benchmark")
	}
	if lab.driver {
		if _, err := sim(ctx, "uninstall", lab.device, build.Bundle); err != nil {
			return "", errors.New("cannot reset simulator profile")
		}
	}
	if _, err = sim(ctx, "install", lab.device, app(side)); err != nil {
		return "", err
	}
	container, err := sim(ctx, "get_app_container", lab.device, build.Bundle, "app")
	if err != nil {
		return "", err
	}
	executable := filepath.Join(container, build.Name)
	data, err := os.ReadFile(executable)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != build.SHA256 {
		return "", errors.New("installed executable mismatch")
	}
	return executable, nil
}

func (lab *Lab) launch(ctx context.Context, bundle string) (string, error) {
	return sim(ctx, "launch", lab.device, bundle, "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN")
}

func (lab *Lab) diagnose(ctx context.Context, bundle, dataset string) error {
	if _, err := lab.launch(ctx, bundle); err != nil {
		return err
	}
	start := time.Now()
	if !lab.driver {
		lab.driver = true
		if _, err := command(ctx, "node", lab.flow, "prepare", lab.device); err != nil {
			return errors.New("prepare iOS observer failed")
		}
	}
	if err := wait(ctx, start, 5); err != nil {
		return err
	}
	if _, err := command(ctx, "node", lab.flow, "check", lab.device); err != nil {
		return errors.New("diagnostic welcome check failed")
	}
	if dataset != "D0" {
		if err := lab.checkpoint(ctx, "setup", dataset); err != nil {
			return err
		}
	}
	_, err := sim(ctx, "terminate", lab.device, bundle)
	return err
}

func confirm(ctx context.Context, pid int, executable string) (sampler.ProcessSample, error) {
	initial, err := sampler.SampleProcess(pid)
	if err != nil || initial.StartTicks == 0 {
		return initial, errors.New("missing launch process")
	}
	actual, err := command(ctx, "ps", "-ww", "-p", strconv.Itoa(pid), "-o", "comm=")
	if err != nil || actual != executable {
		return initial, errors.New("PID does not match installed executable")
	}
	return initial, nil
}
