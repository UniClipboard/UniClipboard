package e2e

// Cost and residue comparison for 0021: HEAD binaries (no automatic service) against the candidate.
// Both sides are plain release builds without the race detector or fixture tags.
// The thresholds below were fixed before the measurement run and are not changed after seeing results.
// They were fixed after the implementation existed, so this is not a pre-implementation baseline.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	warmOverheadMax   = 50 * time.Millisecond // candidate warm status median minus baseline median
	coldStatusMax     = 5 * time.Second       // candidate cold status median
	concurrentColdMax = 15 * time.Second      // 16 simultaneous cold commands, wall time
	residueLogMax     = 64 << 10              // cli-daemon.log after repeated cold starts
)

func median(d []time.Duration) time.Duration {
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[len(d)/2]
}

func TestServiceLifecycleResources(t *testing.T) {
	baseDir, candDir := os.Getenv("UNIC_BENCH_BASE"), os.Getenv("UNIC_BENCH_CAND")
	// The unified runner owns repetition counts and cross-revision comparisons.
	single := os.Getenv("UNIC_BENCH_SINGLE_REPEATS")
	if candDir == "" || (single == "" && baseDir == "") {
		t.Skip("run through make service-lifecycle-bench or ./bench run service.lifecycle")
	}
	repeatCold := 30
	if single != "" {
		count, err := strconv.Atoi(single)
		if err != nil || count < repeatCold || baseDir != "" {
			t.Fatal("single-side lifecycle requires at least 30 cold invocations and no baseline")
		}
		repeatCold = count
	}
	root := shortTemp(t)
	env := func(name string) (home, sock string, env []string) {
		home = filepath.Join(root, name)
		_ = os.MkdirAll(home, 0o700)
		_ = os.WriteFile(filepath.Join(home, "config.toml"), []byte("\n[telemetry]\nenabled=false\n"), 0o600)
		sock = filepath.Join(root, name+".sock")
		env = append(os.Environ(), "UNIC_HOME="+home, "UNIC_SOCK="+sock, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
		// Prepare both sides with the candidate's explicit initialization outside
		// the timed section; the historical baseline need not expose this command.
		if err := initializeFixtureProfile(filepath.Join(candDir, "unic"), home, env); err != nil {
			t.Fatal("isolated profile initialization failed")
		}
		return home, sock, env
	}
	timeStatus := func(bin string, e []string) time.Duration {
		cmd := exec.Command(filepath.Join(bin, "unic"), "device", "list", "--json")
		cmd.Env = e
		began := time.Now()
		if _, err := cmd.CombinedOutput(); err != nil {
			t.Fatal("device list failed")
		}
		return time.Since(began)
	}
	warm := func(bin, name string) time.Duration {
		_, sock, e := env(name)
		d := exec.Command(filepath.Join(bin, "unicd"))
		d.Env = e
		if err := d.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = d.Process.Signal(syscall.SIGTERM); _ = d.Wait() }()
		// The socket file appears several seconds before the server accepts requests, so wait for a real answer.
		hc := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		}}}
		for range 100 {
			if resp, err := hc.Get("http://unic/v1/service"); err == nil {
				_ = resp.Body.Close()
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		var samples []time.Duration
		for range 21 {
			samples = append(samples, timeStatus(bin, e))
		}
		return median(samples[1:]) // the first call warms the process cache
	}
	var base time.Duration
	if baseDir != "" {
		base = warm(baseDir, "warm-base")
	}
	cand := warm(candDir, "warm-cand")
	if baseDir != "" && cand-base > warmOverheadMax {
		t.Errorf("warm status overhead %s exceeds %s (baseline %s, candidate %s)", cand-base, warmOverheadMax, base, cand)
	}

	// Cold commands start and stop a temporary service each time.
	home, sock, e := env("cold")
	var cold []time.Duration
	for range 9 {
		cold = append(cold, timeStatus(candDir, e))
	}
	if m := median(cold); m > coldStatusMax {
		t.Errorf("cold status median %s exceeds %s", m, coldStatusMax)
	}

	// Many simultaneous cold commands share one generation.
	_, _, ce := env("burst")
	var wg sync.WaitGroup
	maxProcs := 0
	stop, sampled := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(sampled)
		for {
			select {
			case <-stop:
				return
			default:
				out, _ := exec.Command("pgrep", "-f", filepath.Join(candDir, "unicd")).Output()
				maxProcs = max(maxProcs, len(strings.Fields(string(out))))
				time.Sleep(20 * time.Millisecond)
			}
		}
	}()
	began := time.Now()
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(filepath.Join(candDir, "unic"), "device", "list", "--json")
			cmd.Env = ce
			if _, err := cmd.CombinedOutput(); err != nil {
				t.Error("concurrent device list failed")
			}
		}()
	}
	wg.Wait()
	burst := time.Since(began)
	close(stop)
	<-sampled
	if burst > concurrentColdMax {
		t.Errorf("16 concurrent cold commands took %s, limit %s", burst, concurrentColdMax)
	}
	if maxProcs > 1 {
		t.Errorf("observed %d unicd processes at once; expected one shared generation", maxProcs)
	}

	// Repeated invocations leave nothing behind and nothing grows.
	for range repeatCold {
		timeStatus(candDir, e)
	}
	if out, _ := exec.Command("pgrep", "-f", filepath.Join(candDir, "unicd")).Output(); len(strings.Fields(string(out))) != 0 {
		t.Error("unicd processes remain after repeated cold commands")
	}
	if _, err := os.Stat(sock); err == nil {
		t.Error("socket remains after repeated cold commands")
	}
	if info, err := os.Stat(filepath.Join(home, "cli-daemon.log")); err == nil && info.Size() > residueLogMax {
		t.Errorf("cli-daemon.log grew to %d bytes", info.Size())
	}
	entries, _ := os.ReadDir(home)
	summary := map[string]any{
		"thresholds_ms": map[string]int64{"warm_overhead_max": warmOverheadMax.Milliseconds(), "cold_status_max": coldStatusMax.Milliseconds(), "concurrent_cold_max": concurrentColdMax.Milliseconds()},
		"candidate": map[string]any{
			"warm_status_median_ms": cand.Milliseconds(), "cold_status_median_ms": median(cold).Milliseconds(),
			"concurrent_16_wall_ms": burst.Milliseconds(), "max_simultaneous_unicd": maxProcs,
			"state_dir_entries_after_repeats": len(entries), "repeat_cold_invocations": repeatCold,
		},
		"build": "go build, no race detector, no fixture tags",
	}
	if baseDir != "" {
		summary["baseline"] = map[string]any{"commit": "clean HEAD checkout", "warm_status_median_ms": base.Milliseconds(), "cold_status": "not available: the command failed without a running service"}
		summary["build"] = "go build, no race detector, no fixture tags, same toolchain on both sides"
	}
	b, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("UNIC_E2E_ARTIFACTS")
	if dir == "" {
		dir = t.TempDir()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "resource-bench.json"), append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}
