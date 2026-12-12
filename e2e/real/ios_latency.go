package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	iosLatencySuite = "ios-sync-latency"
	iosEndpointKind = "ios_simulator"
)

var iosSimulatorID = regexp.MustCompile(`^[0-9A-F]{8}(-[0-9A-F]{4}){3}-[0-9A-F]{12}$`)
var iosRuntimeName = regexp.MustCompile(`^iOS \d+(\.\d+){1,2}$`)

type iosLatencyLab struct {
	App      string   `toml:"app"`
	Sender   string   `toml:"sender"`
	Receiver string   `toml:"receiver"`
	Cases    []string `toml:"cases"`
}

type iosImageEvidence struct {
	SHA   string `json:"sha256"`
	Bytes int64  `json:"bytes"`
}

type iosLatencyEvidence struct {
	EndpointKind         string            `json:"endpoint_kind"`
	ShellOrigin          string            `json:"shell_origin"`
	AppVersion           string            `json:"app_version,omitempty"`
	Xcode                string            `json:"xcode_version,omitempty"`
	Tools                map[string]string `json:"tools,omitempty"`
	InstalledAppVerified bool              `json:"installed_app_verified"`
	App                  map[string]string `json:"app_sha256,omitempty"`
	Endpoints            map[string]string `json:"simulator_runtimes,omitempty"`
	Fixture              *iosImageEvidence `json:"fixture,omitempty"`
	Cases                []iosLatencyCase  `json:"cases,omitempty"`
}

type iosLatencyCase struct {
	Case             string   `json:"case"`
	Status           string   `json:"status"`
	Failure          string   `json:"failure,omitempty"`
	Route            string   `json:"route,omitempty"`
	ReceiptStage     string   `json:"receipt_stage,omitempty"`
	ReceiverSHA      string   `json:"receiver_sha256,omitempty"`
	ReceiverBytes    int64    `json:"receiver_bytes,omitempty"`
	ReceiverMatches  int      `json:"receiver_matches,omitempty"`
	ReceiverCommitMS *int64   `json:"receiver_commit_ms,omitempty"`
	RemoteReceiptMS  *int64   `json:"remote_receipt_ms,omitempty"`
	RelayRequests    *int     `json:"relay_transfer_requests,omitempty"`
	RelayEnabled     *bool    `json:"relay_enabled,omitempty"`
	RelayCommitMS    *int64   `json:"relay_commit_delay_ms,omitempty"`
	P2PBodyKiBPS     *int     `json:"p2p_body_kib_s,omitempty"`
	Evidence         []string `json:"evidence,omitempty"`
}

type iosDriverManifest struct {
	Devices map[string]struct {
		UUID    string `json:"uuid"`
		Runtime string `json:"runtime"`
	} `json:"devices"`
	Tools                map[string]string `json:"tools"`
	App                  map[string]string `json:"app"`
	AppVersion           string            `json:"app_version"`
	Xcode                string            `json:"xcode_version"`
	SourceHead           string            `json:"source_head"`
	InstalledAppVerified bool              `json:"installed_app_verified"`
	CleanupFailed        bool              `json:"cleanup_failed"`
	Fixture              iosImageEvidence  `json:"fixture"`
	Cases                map[string]struct {
		Passed bool `json:"passed"`
	} `json:"cases"`
}

func readIOSLatencyLab(path string) (iosLatencyLab, error) {
	var cfg struct {
		Version int           `toml:"version"`
		IOS     iosLatencyLab `toml:"ios"`
	}
	md, err := toml.DecodeFile(path, &cfg)
	if err != nil {
		return cfg.IOS, errors.New("cannot decode iOS lab configuration")
	}
	if keys := md.Undecoded(); len(keys) != 0 {
		return cfg.IOS, fmt.Errorf("unknown iOS lab configuration field: %s", keys[0])
	}
	lab := cfg.IOS
	lab.Sender, lab.Receiver = strings.ToUpper(lab.Sender), strings.ToUpper(lab.Receiver)
	if cfg.Version != 1 || lab.App == "" || !iosSimulatorID.MatchString(lab.Sender) ||
		!iosSimulatorID.MatchString(lab.Receiver) || lab.Sender == lab.Receiver {
		return lab, errors.New("iOS lab requires version=1, a prebuilt app, and two distinct Simulator UUIDs")
	}
	if !filepath.IsAbs(lab.App) {
		lab.App = filepath.Join(filepath.Dir(path), lab.App)
	}
	lab.App, err = filepath.Abs(lab.App)
	return lab, err
}

func iosLatencyCases(ctx context.Context, source string, requested []string) ([]string, error) {
	out, err := command(ctx, source, nil, "python3", "-B", "e2e/ios-sync-latency/run.py", "--list-cases")
	if err != nil {
		return nil, errors.New("iOS case catalog unavailable")
	}
	var catalog []string
	if err := json.Unmarshal(out, &catalog); err != nil || len(catalog) == 0 {
		return nil, errors.New("invalid iOS case catalog")
	}
	if len(requested) == 0 {
		requested = catalog
	}
	seen := make(map[string]bool, len(requested))
	for _, name := range requested {
		if !nodeLabel.MatchString(name) || !slices.Contains(catalog, name) || seen[name] {
			return nil, errors.New("unknown or duplicate iOS case")
		}
		seen[name] = true
	}
	return requested, nil
}

func iosLatencyCommand(ctx context.Context, mode, labFile, source, output string, keepPrivate bool) error {
	lab, err := readIOSLatencyLab(labFile)
	if err != nil {
		return err
	}
	if mode == "plan" {
		cases, err := iosLatencyCases(ctx, source, lab.Cases)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{
			"suite": iosLatencySuite, "endpoint_kind": iosEndpointKind, "nodes": []string{"sender", "receiver"},
			"scenarios": cases, "planned_measurements": len(cases), "executes_hosts": false, "shell_origin": "prebuilt",
		})
	}
	c, err := newController(mode, source, output, keepPrivate)
	if err != nil {
		return err
	}
	c.manifest.IOSLatency = &iosLatencyEvidence{EndpointKind: iosEndpointKind, ShellOrigin: "prebuilt"}
	c.manifest.SharedHostControl = true
	c.manifest.Limits = []string{
		"Two iOS Simulators share one macOS host. The suite covers the foreground Shell history send.",
		"Receiver-body pacing and Relay commit delays come from local test fixtures.",
		"The frozen source builds fixture programs. The Shell is a prebuilt input verified by installed artifact hashes.",
		"Each case reports one sample, timed from the Engine send attempt to the receiver commit and authenticated receipt.",
	}
	return c.executeIOSLatency(ctx, lab)
}

func (c *controller) executeIOSLatency(ctx context.Context, lab iosLatencyLab) (result error) {
	defer func() { result = c.finishIOSLatency(result) }()
	if err := c.save(); err != nil {
		return err
	}
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return errors.New("iOS simulator suite requires an Apple silicon Mac")
	}
	snapshot := filepath.Join(c.private, "source")
	identity, err := freezeSource(ctx, c.source, snapshot, "e2e/ios-sync-latency", "e2e/mobile", "e2e/mobile-to-desktop/derp")
	if err != nil {
		return err
	}
	c.snapshot, c.manifest.Source = snapshot, identity
	lab.Cases, err = iosLatencyCases(ctx, snapshot, lab.Cases)
	if err != nil {
		return err
	}
	if c.manifest.Mode == "run" {
		c.manifest.PlannedMeasurements = len(lab.Cases)
		for _, name := range lab.Cases {
			c.manifest.IOSLatency.Cases = append(c.manifest.IOSLatency.Cases, iosLatencyCase{Case: name, Status: "not_run"})
		}
	}
	if err := c.installIOSLatencyDeps(ctx); err != nil {
		return err
	}
	if err := c.checkIOSLatency(ctx, lab); err != nil {
		return err
	}
	if c.manifest.Mode == "doctor" {
		return nil
	}
	return c.runIOSLatency(ctx, lab)
}

func (c *controller) installIOSLatencyDeps(ctx context.Context) error {
	for _, name := range []string{"e2e/mobile/package.json", "e2e/mobile/bun.lock"} {
		if !validIOSChecksum(c.manifest.Source.Files[name]) {
			return fmt.Errorf("missing frozen dependency input: %s", name)
		}
	}
	dir := filepath.Join(c.snapshot, "e2e", "mobile")
	installCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if _, err := command(installCtx, dir, nil, "bun", "install", "--frozen-lockfile", "--ignore-scripts"); err != nil {
		return errors.New("failed to install locked mobile E2E dependencies in the iOS snapshot")
	}
	return nil
}

func (c *controller) checkIOSLatency(ctx context.Context, lab iosLatencyLab) error {
	fmt.Println("PROBE iOS simulator sender, receiver and Shell")
	log, err := os.OpenFile(filepath.Join(c.private, "doctor.log"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	cmd := c.iosDriver(ctx, lab, "--doctor")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, log
	if err := cmd.Run(); err != nil {
		return errors.New("iOS simulator preflight failed")
	}
	var observed iosDriverManifest
	if err := json.Unmarshal(out.Bytes(), &observed); err != nil {
		return errors.New("invalid iOS simulator preflight evidence")
	}
	evidence := c.manifest.IOSLatency
	evidence.Endpoints = make(map[string]string, 2)
	for role, id := range map[string]string{"sender": lab.Sender, "receiver": lab.Receiver} {
		d := observed.Devices[role]
		if d.UUID != id || !iosRuntimeName.MatchString(d.Runtime) {
			return errors.New("iOS simulator identity preflight failed")
		}
		evidence.Endpoints[role] = d.Runtime
	}
	evidence.App = make(map[string]string, 3)
	for _, name := range []string{"UniClipboardUIShell", "main.jsbundle", "Frameworks/UnicCore.framework/UnicCore"} {
		sha := observed.App[name]
		if !validIOSChecksum(sha) {
			return errors.New("iOS Shell hash preflight failed")
		}
		evidence.App[name] = sha
	}
	evidence.AppVersion, evidence.Xcode = observed.AppVersion, observed.Xcode
	evidence.Tools = observed.Tools
	return c.check("two booted iOS simulators and prebuilt Shell verified")
}

func (c *controller) iosDriver(ctx context.Context, lab iosLatencyLab, extra ...string) *exec.Cmd {
	args := []string{"-B", "e2e/ios-sync-latency/run.py", "--app", lab.App, "--sender", lab.Sender, "--receiver", lab.Receiver}
	cmd := exec.CommandContext(ctx, "python3", append(args, extra...)...)
	cmd.Dir = c.snapshot
	cmd.Env = append(cmd.Environ(), "UNIC_E2E_SOURCE_HEAD="+c.manifest.Source.Head)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 40 * time.Second
	return cmd
}

func (c *controller) runIOSLatency(ctx context.Context, lab iosLatencyLab) error {
	work := filepath.Join(c.private, "ios")
	args := []string{"--output", work, "--source-head", c.manifest.Source.Head}
	for _, name := range lab.Cases {
		args = append(args, "--case", name)
	}
	log, err := os.OpenFile(filepath.Join(c.private, "runner.log"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	cmd := c.iosDriver(ctx, lab, args...)
	cmd.Stdout, cmd.Stderr = log, log
	fmt.Printf("RUN %d iOS simulator cases\n", len(lab.Cases))
	runErr := cmd.Run()
	recordErr := c.collectIOSLatency(work)
	if ctx.Err() != nil {
		if runErr != nil && len(c.manifest.CleanupErrors) == 0 {
			c.manifest.CleanupErrors = append(c.manifest.CleanupErrors, "Simulator teardown interrupted")
		}
		return ctx.Err()
	}
	if runErr != nil {
		return errors.Join(errors.New("iOS simulator run failed"), recordErr)
	}
	return recordErr
}

func validIOSChecksum(sha string) bool {
	b, err := hex.DecodeString(sha)
	return len(b) == 32 && err == nil
}

func readIOSJSON(path string, into any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, into)
}

func (c *controller) collectIOSLatency(work string) error {
	var observed iosDriverManifest
	if err := readIOSJSON(filepath.Join(work, "manifest.json"), &observed); err != nil {
		return errors.New("iOS simulator run did not produce a manifest")
	}
	if observed.CleanupFailed {
		c.manifest.CleanupErrors = append(c.manifest.CleanupErrors, "owned Simulator Shell could not be terminated")
	}
	evidence := c.manifest.IOSLatency
	if !observed.InstalledAppVerified || !maps.Equal(observed.App, evidence.App) ||
		observed.SourceHead != c.manifest.Source.Head || !validIOSChecksum(observed.Fixture.SHA) || observed.Fixture.Bytes <= 0 {
		return errors.New("iOS simulator run did not verify the source, installed Shell and fixture")
	}
	evidence.InstalledAppVerified = true
	evidence.Fixture = &observed.Fixture
	failed := false
	for i := range evidence.Cases {
		row := &evidence.Cases[i]
		entry, exists := observed.Cases[row.Case]
		if !exists {
			failed = true
			continue
		}
		row.Status = "failed"
		row.Failure = "native_case_failed"
		if err := collectIOSCase(work, c.public, row, entry.Passed, observed.Fixture); err != nil {
			row.Failure = "native_case_evidence_incomplete"
		}
		failed = failed || row.Status != "passed"
	}
	if failed || len(observed.Cases) != len(evidence.Cases) {
		return errors.New("iOS simulator case coverage is incomplete")
	}
	return nil
}

func collectIOSCase(work, public string, row *iosLatencyCase, passed bool, expected iosImageEvidence) error {
	var receipt struct {
		Case            string `json:"case"`
		Route           string `json:"route"`
		Failure         string `json:"failure"`
		ReceiverMS      *int64 `json:"receiver_commit_ms"`
		RemoteReceiptMS *int64 `json:"remote_receipt_ms"`
		RelayEnabled    *bool  `json:"relay_enabled"`
		P2PBodyKiBPS    *int   `json:"p2p_body_kib_s"`
		Receipt         struct {
			Stage string `json:"receipt_stage"`
		} `json:"receipt"`
		Receiver struct {
			Matched int `json:"matched"`
			iosImageEvidence
		} `json:"receiver"`
		Relay struct {
			Events        []json.RawMessage `json:"events"`
			CommitDelayMS *int64            `json:"commit_delay_ms"`
		} `json:"relay"`
	}
	source := filepath.Join(work, row.Case)
	if err := readIOSJSON(filepath.Join(source, "receipt.json"), &receipt); err != nil || receipt.Case != row.Case {
		return errors.New("missing iOS case receipt")
	}
	row.RelayEnabled, row.P2PBodyKiBPS, row.RelayCommitMS = receipt.RelayEnabled, receipt.P2PBodyKiBPS, receipt.Relay.CommitDelayMS
	if receipt.Route == "p2p" || receipt.Route == "relay" {
		row.Route = receipt.Route
	}
	if receipt.Receipt.Stage == "remote_received" {
		row.ReceiptStage = receipt.Receipt.Stage
	}
	if validIOSChecksum(receipt.Receiver.SHA) {
		row.ReceiverSHA = receipt.Receiver.SHA
	}
	row.ReceiverBytes, row.ReceiverMatches = receipt.Receiver.Bytes, receipt.Receiver.Matched
	row.ReceiverCommitMS, row.RemoteReceiptMS = receipt.ReceiverMS, receipt.RemoteReceiptMS
	if receipt.Relay.Events != nil {
		count := len(receipt.Relay.Events)
		row.RelayRequests = &count
	}
	if !passed {
		return nil
	}
	if receipt.Failure != "" || row.Route != "p2p" || row.ReceiptStage != "remote_received" ||
		receipt.Receiver.iosImageEvidence != expected || row.ReceiverMatches != 1 ||
		row.RelayRequests == nil || *row.RelayRequests != 0 || !validIOSTimes(row) {
		return errors.New("invalid iOS case receipt")
	}
	if err := publishIOSCaptures(source, public, row); err != nil {
		return err
	}
	row.Status, row.Failure = "passed", ""
	return nil
}

func validIOSTimes(row *iosLatencyCase) bool {
	return row.ReceiverCommitMS != nil && row.RemoteReceiptMS != nil &&
		*row.ReceiverCommitMS >= 0 && *row.RemoteReceiptMS >= *row.ReceiverCommitMS
}

func publishIOSCaptures(source, public string, row *iosLatencyCase) error {
	target := filepath.Join(public, row.Case)
	if err := os.Mkdir(target, 0o700); err != nil {
		return err
	}
	names := []string{"sender.png", "receiver.png"}
	if row.P2PBodyKiBPS != nil && *row.P2PBodyKiBPS > 0 {
		names = append(names, "p2p-body.tsv")
	}
	for _, name := range names {
		if err := copyIOSCapture(filepath.Join(source, name), filepath.Join(target, name)); err != nil {
			return err
		}
		row.Evidence = append(row.Evidence, filepath.ToSlash(filepath.Join(row.Case, name)))
	}
	return nil
}

func copyIOSCapture(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 16<<20 {
		return errors.New("invalid iOS capture")
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func (c *controller) finishIOSLatency(result error) error {
	if c.snapshot != "" {
		if err := checkSnapshot(c.snapshot, c.manifest.Source); err != nil {
			result = errors.Join(result, err)
		} else {
			c.manifest.SnapshotUnchanged = true
		}
	}
	if !c.manifest.KeepPrivate && len(c.manifest.CleanupErrors) == 0 {
		if err := os.RemoveAll(c.private); err != nil {
			c.manifest.CleanupErrors = append(c.manifest.CleanupErrors, "controller_private_cleanup_failed")
		} else {
			c.manifest.PrivateRemoved = true
		}
	}
	if len(c.manifest.CleanupErrors) != 0 {
		result = errors.Join(result, errors.New("iOS simulator cleanup failed"))
	}
	c.manifest.Status = "passed"
	if result != nil {
		c.manifest.Status, c.manifest.Failure = "failed", result.Error()
		if _, localPathError := errors.AsType[*os.PathError](result); localPathError {
			c.manifest.Failure = "iOS artifact access failed"
		}
	}
	c.manifest.Finished = time.Now().UTC()
	if err := c.save(); err != nil {
		return errors.Join(result, err)
	}
	if err := c.reportIOSLatency(); err != nil {
		return errors.Join(result, err)
	}
	fmt.Println("REPORT", filepath.Join(c.public, "report.md"))
	return result
}

func (c *controller) reportIOSLatency() error {
	m := c.manifest
	var text, raw bytes.Buffer
	fmt.Fprintf(&text, "# iOS Simulator image send latency\n\nStatus: **%s**. Run: `%s` (%s).\n\n", m.Status, m.RunID, m.Mode)
	fmt.Fprintf(&text, "Sender: %s. Receiver: %s. Prebuilt Shell verified on both endpoints: %t.\n\n",
		m.IOSLatency.Endpoints["sender"], m.IOSLatency.Endpoints["receiver"], m.IOSLatency.InstalledAppVerified)
	fmt.Fprintf(&text, "Keep private artifacts: %t. Controller private directory removed: %t.\n", m.KeepPrivate, m.PrivateRemoved)
	if m.Failure != "" {
		fmt.Fprintf(&text, "\nFailure: %s\n", m.Failure)
	}
	text.WriteString("\n## Cases\n\n| Case | Result | Route | Receiver commit (ms) | Sender receipt (ms) | Evidence |\n|---|---|---|---:|---:|---|\n")
	files := []string{"manifest.json", "report.md", "results.jsonl"}
	enc := json.NewEncoder(&raw)
	for _, row := range m.IOSLatency.Cases {
		if err := enc.Encode(row); err != nil {
			return err
		}
		links := make([]string, 0, len(row.Evidence))
		for _, path := range row.Evidence {
			links = append(links, fmt.Sprintf("[%s](%s)", filepath.Base(path), path))
		}
		fmt.Fprintf(&text, "| %s | %s | %s | %s | %s | %s |\n", row.Case, row.Status, row.Route,
			iosReportMS(row.ReceiverCommitMS), iosReportMS(row.RemoteReceiptMS), strings.Join(links, ", "))
		files = append(files, row.Evidence...)
	}
	text.WriteString("\n## Limits\n\n")
	for _, line := range m.Limits {
		fmt.Fprintf(&text, "- %s\n", line)
	}
	if err := os.WriteFile(filepath.Join(c.public, "report.md"), text.Bytes(), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(c.public, "results.jsonl"), raw.Bytes(), 0o600); err != nil {
		return err
	}
	return writeChecksums(c.public, files)
}

func iosReportMS(value *int64) string {
	if value == nil {
		return "-"
	}
	return strconv.FormatInt(*value, 10)
}
