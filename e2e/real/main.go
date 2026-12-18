// Command real coordinates production CLI and native application tests.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/e2e/testderp"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := mainCommand(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func mainCommand(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: unic-e2e doctor|plan|run --lab FILE [--suite sync|ios-sync-latency] [--out DIR] [--source DIR]")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	if args[0] == "worker" {
		runID := fs.String("run-id", "", "run identity")
		name := fs.String("node", "", "node label")
		controlAddr := fs.String("control-addr", "", "optional host control TCP address")
		controlTokenFile := fs.String("control-token-file", "", "optional private file containing one-time control token")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return workerMain(ctx, *runID, *name, *controlAddr, *controlTokenFile)
	}
	if args[0] != "doctor" && args[0] != "run" && args[0] != "plan" {
		return fmt.Errorf("unknown harness command")
	}
	labFile := fs.String("lab", "", "node inventory")
	out := fs.String("out", "", "artifact directory (must not exist)")
	source := fs.String("source", ".", "repository root")
	suite := fs.String("suite", "sync", "suite name")
	allowShared := fs.Bool("allow-shared-hosts", false, "explicit controlled logical-node acceptance; not distinct-machine evidence")
	benchmark := fs.Bool("benchmark", false, "measure one transfer matrix from frozen benchmark inputs")
	keepPrivate := fs.Bool("keep-private", false, "retain node profiles and controller private artifacts for diagnosis")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || *labFile == "" {
		return errors.New("--lab is required")
	}
	switch *suite {
	case iosLatencySuite:
		return iosLatencyCommand(ctx, args[0], *labFile, *source, *out, *keepPrivate)
	case "sync":
	default:
		return fmt.Errorf("unknown suite %q", *suite)
	}
	cfg, err := controllerLab(*labFile, *benchmark, *allowShared)
	if err != nil {
		return err
	}
	if args[0] != "doctor" && len(cfg.Nodes) < 2 {
		return fmt.Errorf("run and plan require at least two nodes")
	}
	names := labels(cfg)
	if args[0] == "plan" {
		var pairs [][2]string
		for i, a := range names {
			for _, b := range names[i+1:] {
				pairs = append(pairs, [2]string{a, b})
			}
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"nodes": names, "pairing_edges": pairs, "directed_links": len(names) * (len(names) - 1), "payload_cells": len(payloads(cfg.Suite)), "repetitions": cfg.Suite.Repetitions, "scenarios": cfg.Suite.Scenarios, "executes_hosts": false, "planned_measurements": plannedMeasurements(cfg), "payload_bytes_upper_bound": plannedPayloadBound(cfg), "payload_budget_excludes_setup_and_transport_overhead": true})
	}
	c, err := newController(args[0], *source, *out, *keepPrivate)
	if err != nil {
		return err
	}
	c.config = cfg
	if *benchmark {
		c.benchmarkLab = *labFile
	}
	limits := []string{
		"System clipboard, native rendering, sleep/wake and network switching are not exercised.",
		"HTML submission uses a test injector through the production local API; other content uses the production CLI.",
		"Distinct OS machine identities do not attest bare-metal hardware or exclude virtual machines.",
		"Network paths remain unknown unless observed independently; SSH or Parallels transport reachability does not prove a direct synchronization path.",
		"Negative checks use bounded observation windows. Stops use the observed service generation; Unix SIGTERM or Windows termination are fallbacks. Forced stops are recorded.",
		"Three samples do not support a reliable tail-latency percentile. Inspect all raw samples and bounds.",
	}
	hasWake := false
	for _, s := range cfg.Suite.Scenarios {
		if s == "wake-refresh" {
			hasWake = true
			break
		}
	}
	if hasWake {
		hasParallels := false
		for _, n := range cfg.Nodes {
			if n.Transport == "parallels" {
				hasParallels = true
				break
			}
		}
		if hasParallels {
			limits[0] = "System clipboard, native rendering, physical OS sleep/wake UI hooks (e.g. AppKit NSWorkspaceDidWakeNotification) and physical network interface switching are not exercised; wake-refresh exercises Parallels VM pause/resume and service POST /v1/network/changed."
		} else {
			limits[0] = "System clipboard, native rendering, physical OS sleep/wake and physical network interface switching are not exercised; wake-refresh exercises service POST /v1/network/changed and manual connection refresh."
		}
	}
	c.manifest.Suite = cfg.Suite
	c.manifest.SharedHostControl = *allowShared
	c.manifest.Limits = limits
	if *benchmark && *allowShared && args[0] == "run" {
		relay, err := testderp.Start()
		if err != nil {
			return err
		}
		defer relay.Close()
		c.derpMapURL = relay.URL()
		c.manifest.Limits = append(c.manifest.Limits, "Shared-host control uses a loopback DERP map and relay.")
	}
	if args[0] != "doctor" {
		c.manifest.PlannedMeasurements = plannedMeasurements(cfg)
		c.manifest.PayloadBound = plannedPayloadBound(cfg)
	}
	return c.execute(ctx, args[0], *allowShared)
}

func newController(mode, source, output string, keepPrivate bool) (*controller, error) {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	runID := hex.EncodeToString(id)
	if output == "" {
		output = filepath.Join(".cache", "real", runID)
	}
	root, err := filepath.Abs(source)
	if err != nil {
		return nil, err
	}
	absolute, err := filepath.Abs(output)
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	selfSHA, _, err := fileSHA(self)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absolute), 0o700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(absolute, 0o700); os.IsExist(err) {
		return nil, errors.New("output directory must not exist")
	} else if err != nil {
		return nil, err
	}
	c := &controller{output: absolute, public: filepath.Join(absolute, "public"), private: filepath.Join(absolute, "private"), source: root}
	if err := os.Mkdir(c.public, 0o700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(c.private, 0o700); err != nil {
		return nil, err
	}
	c.manifest = manifest{Version: 1, RunID: runID, Mode: mode, Status: "running", Started: time.Now().UTC(), ControllerSHA: selfSHA, KeepPrivate: keepPrivate}
	return c, nil
}

type controller struct {
	derpMapURL                                string
	benchmarkLab                              string
	config                                    lab
	output, public, private, source, snapshot string
	nodes                                     []*node
	manifest                                  manifest
	heartbeatCancel                           context.CancelFunc
	heartbeatCtx                              context.Context
	heartbeatWG                               sync.WaitGroup
}

func (c *controller) execute(ctx context.Context, mode string, allowShared bool) (result error) {
	defer func() {
		if c.heartbeatCancel != nil {
			c.heartbeatCancel()
			c.heartbeatWG.Wait()
		}
		for _, n := range c.nodes {
			if err := n.close(c.manifest.RunID, c.manifest.KeepPrivate); err != nil {
				c.manifest.CleanupErrors = append(c.manifest.CleanupErrors, err.Error())
			}
			for i := range c.manifest.Nodes {
				if c.manifest.Nodes[i].Name == n.name {
					c.manifest.Nodes[i].Cleanup = n.cleanup
				}
			}
		}
		if len(c.manifest.CleanupErrors) > 0 && result == nil {
			result = fmt.Errorf("owned_node_cleanup_failed")
		}
		if c.snapshot != "" && len(c.manifest.Source.Files) > 0 {
			if err := checkSnapshot(c.snapshot, c.manifest.Source); err != nil && result == nil {
				result = err
			} else if err == nil {
				c.manifest.SnapshotUnchanged = true
			}
		}
		if !c.manifest.KeepPrivate && len(c.manifest.CleanupErrors) == 0 {
			if err := os.RemoveAll(c.private); err != nil {
				c.manifest.CleanupErrors = append(c.manifest.CleanupErrors, "controller_private_cleanup_failed")
				if result == nil {
					result = fmt.Errorf("controller_private_cleanup_failed")
				}
			} else {
				c.manifest.PrivateRemoved = true
			}
		}
		c.manifest.Status = "passed"
		if result != nil {
			c.manifest.Status = "failed"
			c.manifest.Failure = result.Error()
		}
		c.manifest.Finished = time.Now().UTC()
		if err := c.save(); err != nil && result == nil {
			result = err
		}
		if err := c.report(); err != nil && result == nil {
			result = err
		}
		fmt.Println("REPORT", filepath.Join(c.public, "report.md"))
	}()
	if err := c.save(); err != nil {
		return err
	}
	source, err := c.captureSource(ctx)
	if err != nil {
		return err
	}
	c.manifest.Source = source
	b, err := command(ctx, c.snapshot, nil, "go", "version")
	if err != nil {
		return err
	}
	c.manifest.Go = strings.TrimSpace(string(b))
	targets := map[string]platform{}
	for _, name := range labels(c.config) {
		p, err := detect(ctx, c.config.Nodes[name])
		if err != nil {
			return fmt.Errorf("%s: %s", name, err)
		}
		n := &node{name: name, config: c.config.Nodes[name], platform: p, private: filepath.Join(c.private, name+"-control.log")}
		c.nodes = append(c.nodes, n)
		targets[p.OS+"-"+p.Arch] = p
		fmt.Printf("PROBE %s %s/%s\n", name, p.OS, p.Arch)
	}
	builds := map[string]map[string]string{}
	keys := []string{}
	for key := range targets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		p := targets[key]
		fmt.Println("BUILD", key)
		hashes, err := buildTarget(ctx, c.snapshot, filepath.Join(c.private, "artifacts", key), p.OS, p.Arch, mode == "run")
		if err != nil {
			return err
		}
		builds[key] = hashes
	}
	c.heartbeatCtx, c.heartbeatCancel = context.WithCancel(context.Background())
	privateNodes := map[string]any{}
	machineNames := map[string]string{}
	for _, n := range c.nodes {
		key := n.platform.OS + "-" + n.platform.Arch
		n.hashes = builds[key]
		suffix := ""
		if n.platform.OS == "windows" {
			suffix = ".exe"
		}
		if err := n.bootstrap(ctx, filepath.Join(c.private, "artifacts", key, "unic-e2e-worker"+suffix), c.manifest.RunID); err != nil {
			return err
		}
		c.startHeartbeat(n)
		privateNodes[n.name] = map[string]any{"host": n.config.Host, "root": n.hello.Root, "socket": n.hello.Socket, "bootstrap": n.platform.Bootstrap}
		if err = writeJSON(filepath.Join(c.private, "nodes.json"), privateNodes); err != nil {
			return err
		}
		h := n.hello
		if h.Protocol != protocolVersion || h.OS != n.platform.OS || h.Arch != n.platform.Arch || h.WorkerSHA != n.hashes["unic-e2e-worker"+suffix] {
			return fmt.Errorf("%s: worker_identity_mismatch", n.name)
		}
		c.manifest.Nodes = append(c.manifest.Nodes, nodeEvidence{Name: n.name, Transport: n.config.Transport, OS: h.OS, Arch: h.Arch, Machine: h.Machine, Free: h.FreeBytes, Programs: n.hashes})
		if previous, ok := machineNames[h.Machine]; ok && !allowShared {
			return fmt.Errorf("duplicate_machine_identity: %s and %s", previous, n.name)
		}
		machineNames[h.Machine] = n.name
		c.manifest.MachineCount = len(machineNames)
		if h.FreeBytes < c.requiredSpace() {
			return fmt.Errorf("%s: insufficient_free_space", n.name)
		}
		if mode == "run" {
			hashes := map[string]string{}
			for _, name := range []string{"unic" + suffix, "unicd" + suffix} {
				if err = n.copy(ctx, filepath.Join(c.private, "artifacts", key, name), strings.ReplaceAll(h.Root, "\\", "/")+"/bin/"+name); err != nil {
					return err
				}
				hashes[name] = n.hashes[name]
			}
			plugins, err := c.plugins()
			if err != nil {
				return err
			}
			if err := n.action(ctx, "configure", installConfig{Name: n.name, Hashes: hashes, Plugins: plugins, DERPMapURL: c.derpMapURL}); err != nil {
				return err
			}
		}
		fmt.Println("READY", n.name)
	}
	if err = c.check("node connectivity, unique-machine policy, private workspace, free space and artifact hashes"); err != nil {
		return err
	}
	if mode == "doctor" {
		return nil
	}
	if c.benchmarkLab != "" && !allowShared {
		if err := c.verifyBenchmarkDevices(ctx); err != nil {
			return err
		}
	}
	if err := c.runScenarios(ctx); err != nil {
		return err
	}
	if len(c.manifest.Samples) != c.manifest.PlannedMeasurements {
		return fmt.Errorf("incomplete_measurement_matrix")
	}
	return nil
}
func (c *controller) requiredSpace() uint64 {
	max := int64(0)
	for _, p := range payloads(c.config.Suite) {
		size := p.Size
		if p.Kind == "png" {
			size = size * size * 4
		}
		if p.Kind == "html" {
			size *= 2
		}
		if size > max {
			max = size
		}
	}
	if len(c.config.Suite.DirectoryBytes) > 0 {
		return 1 << 30
	}
	return uint64(128<<20 + max*4)
}
func (c *controller) plugins() (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, name := range []string{"sensitive", "emailtag"} {
		for _, file := range []string{"spec.toml", "main.lua"} {
			b, err := os.ReadFile(filepath.Join(c.snapshot, "plugins", "examples", "lua", name, file))
			if err != nil {
				return nil, fmt.Errorf("plugin_fixture_missing")
			}
			out[name+"/"+file] = b
		}
	}
	return out, nil
}
func (c *controller) startHeartbeat(n *node) {
	c.heartbeatWG.Add(1)
	go func() {
		defer c.heartbeatWG.Done()
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-c.heartbeatCtx.Done():
				return
			case <-ticker.C:
				if n.paused.Load() {
					continue
				}
				probe, done := context.WithTimeout(context.Background(), 15*time.Second)
				_ = n.action(probe, "clock", nil)
				done()
			}
		}
	}()
}
