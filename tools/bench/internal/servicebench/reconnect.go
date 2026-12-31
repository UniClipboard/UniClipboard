package servicebench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
	"github.com/uniclipboard/unic/tools/bench/internal/scenarios"
)

const (
	historyRows = 4396
	peerCount   = 8
)

type reconnectReceipt struct {
	receipt
	FailureStage  string                  `json:"failure_stage,omitempty"`
	Runtime       report.ProbeRoleSummary `json:"runtime"`
	HistoryRows   int                     `json:"history_rows"`
	ActivePlugins []string                `json:"active_plugins"`
	RecoveryMS    int64                   `json:"recovery_ms"`
	SearchUS      []int64                 `json:"search_us"`
	Latency       sampler.MetricStats     `json:"search_latency_us"`
	Windows       []window                `json:"windows"`
}

type window struct {
	Phase      string              `json:"phase"`
	Connected  int                 `json:"connected"`
	Bytes      sampler.MetricStats `json:"footprint_bytes"`
	CPUPercent float64             `json:"cpu_percent"`
}

var errClipboardChanged = errors.New("system clipboard sequence unavailable or changed")

func (runner run) reconnect(ctx context.Context, dir, output string) ([]sample.Metric, error) {
	r := reconnectReceipt{receipt: newReceipt(), HistoryRows: historyRows}
	err := r.runReconnect(ctx, dir, runner.root)
	switch {
	case errors.Is(err, errClipboardChanged):
		r.Error = errClipboardChanged.Error()
		err = errClipboardChanged
	case err != nil:
		r.Error = "reconnect measurement or verification failed"
		err = errors.New(r.Error)
	case r.SettledMaxBytes >= budgetBytes:
		r.Error = "reconnect footprint at or above limit"
	default:
		r.Status = "pass"
	}
	metrics := []sample.Metric{{Name: "search_p95_us", Unit: "us", Value: r.Latency.P95}, {Name: "recovery_ms", Unit: "ms", Value: float64(r.RecoveryMS)}}
	for _, w := range r.Windows {
		metrics = append(metrics, peak(w.Phase, uint64(w.Bytes.Max)))
	}
	return metrics, errors.Join(err, writeReceipt(output, r))
}

func (r *reconnectReceipt) runReconnect(ctx context.Context, dir, root string) (err error) {
	probe := filepath.Join(dir, "Probe.app", "Contents", "MacOS", "unicd")
	if err := identifyBinary(probe, &r.receipt, "unic_e2e,bench_probe"); err != nil {
		return err
	}
	before, err := sampler.ClipboardSequence()
	if err != nil {
		return err
	}
	defer func() {
		after, e := sampler.ClipboardSequence()
		if e != nil || before != after {
			err = errors.Join(err, errClipboardChanged)
		}
	}()
	relay, err := fixture.StartLoopbackDERP()
	if err != nil {
		return err
	}
	defer relay.Close()
	var nodes []*fixture.Profile
	defer func() {
		for _, p := range nodes {
			err = errors.Join(err, p.Cleanup())
		}
	}()
	for i := 0; i <= peerCount; i++ {
		bin := filepath.Join(dir, "unicd")
		if i == 0 {
			bin = probe
		}
		p, e := fixture.InitSyncProfile(ctx, fixture.SyncProfileOptions{
			UnicBin: filepath.Join(dir, "unic"), UnicdBin: bin,
			DeviceName: fmt.Sprintf("gate-%d", i), DERPMapURL: relay.URL(),
		})
		if e != nil {
			return fmt.Errorf("init node %d: %w", i, e)
		}
		nodes = append(nodes, p)
	}
	hub := nodes[0]
	if err := r.seed(ctx, hub, relay.URL(), root); err != nil {
		return err
	}
	// Record only fixture steps. Underlying errors can contain pairing data.
	r.FailureStage = "start hub"
	if _, err := hub.StartDaemon(ctx); err != nil {
		return err
	}
	sender := hub.HTTPClient(30 * time.Second)
	for i, peer := range nodes[1:] {
		r.FailureStage = fmt.Sprintf("start peer %d", i+1)
		if _, err := peer.StartDaemon(ctx); err != nil {
			return err
		}
		if err := scenarios.PairLocalDaemons(ctx, sender, peer.HTTPClient(30*time.Second)); err != nil {
			r.FailureStage = fmt.Sprintf("pair peer %d: %s", i+1, err)
			return err
		}
	}
	// Sequential pair approvals do not guarantee simultaneous connectivity.
	r.FailureStage = "wait for all peers"
	ready, cancel := context.WithTimeout(ctx, 45*time.Second)
	err = waitForAllPeers(ready, api.NewClient(hub.SocketPath))
	cancel()
	if err != nil {
		return err
	}
	r.FailureStage = "stop fixture daemons"
	if err := hub.StopDaemon(ctx); err != nil {
		return err
	}
	for _, p := range nodes[2:] {
		if err := p.StopDaemon(ctx); err != nil {
			return err
		}
	}
	// Start the runtime counter stream only for the measured process.
	metrics := filepath.Join(hub.HomeDir, "probe")
	hub.ExtraEnv = append(hub.ExtraEnv, "UNIC_BENCH_METRICS_DIR="+metrics)
	r.FailureStage = "restart hub"
	r.PID, err = hub.StartDaemon(ctx)
	if err != nil {
		return err
	}
	r.FailureStage = ""
	measureErr := r.measure(ctx, api.NewClient(hub.SocketPath), nodes[2:])
	summaries, readErr := scenarios.ParseRuntimeMetricsDir(metrics)
	r.Runtime = summaries["unicd"]
	if readErr == nil && r.Runtime.SampleCount < 2 {
		readErr = errors.New("missing unicd runtime samples")
	}
	return errors.Join(measureErr, readErr)
}

func (r *reconnectReceipt) seed(ctx context.Context, p *fixture.Profile, relay, root string) error {
	if err := seedSearch(ctx, p.HomeDir, historyRows); err != nil {
		return err
	}
	size, err := seedAudit(ctx, p.HomeDir)
	if err != nil {
		return err
	}
	r.FixtureBytes = size
	for _, name := range []string{"emailtag", "urltag", "textcase"} {
		src := filepath.Join(root, "plugins", "examples", "lua", name)
		if err := os.CopyFS(filepath.Join(p.HomeDir, "plugins", "lua", name), os.DirFS(src)); err != nil {
			return err
		}
	}
	cfg := fmt.Sprintf(`device_name="gate-0"
[sync]
enabled=true
derp_map_url=%q
[telemetry]
enabled=true
endpoint="https://127.0.0.1:1"
[plugins]
order=["example.lua-emailtag","example.lua-urltag","example.lua-textcase"]
`, relay)
	p.ExtraEnv = append(p.ExtraEnv, fmt.Sprintf("UNIC_E2E_NAMED_PASTEBOARD=org.uniclipboard.e2e.gate.%d", time.Now().UnixNano()))
	return os.WriteFile(p.ConfigPath, []byte(cfg), 0o600)
}

func seedSearch(ctx context.Context, home string, rows int) (err error) {
	db, err := store.Open(filepath.Join(home, "unic.db"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	now := time.Now().UnixMilli()
	for i := 1; i <= rows; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := fmt.Sprintf("%032x", i)
		text := strings.Repeat("fixture "+id+" ", 31)
		size := int64(len(text))
		_, _, err = db.InsertHistory(store.HistoryItem{ID: id, CreatedMs: now - int64(rows) + int64(i), Kind: "text", OriginKind: "local", TotalBytes: size,
			Parts: []store.HistoryPart{{Kind: "rep", MIME: "text/plain", Size: size, Inline: []byte(text)}}, SearchReady: true,
			SearchDocs: []store.SearchDocument{{Text: text, Folded: text, Kind: "text"}}})
		if err != nil {
			return err
		}
	}
	return nil
}

func expectPeers(ctx context.Context, c *api.Client, want int) error {
	st, err := c.Status(ctx)
	if err != nil {
		return err
	}
	n := 0
	for _, p := range st.Peers {
		if p.Connected {
			n++
		}
	}
	if len(st.Peers) != peerCount || n != want {
		return fmt.Errorf("expected %d/%d connected, got %d/%d", want, peerCount, n, len(st.Peers))
	}
	return nil
}

func (r *reconnectReceipt) measure(ctx context.Context, c *api.Client, offline []*fixture.Profile) error {
	start := time.Now()
	if err := c.EnableDesktopClipboard(ctx); err != nil {
		return err
	}
	plugins, err := c.Plugins(ctx)
	if err != nil {
		return err
	}
	for _, id := range []string{"example.lua-emailtag", "example.lua-urltag", "example.lua-textcase"} {
		if !slices.ContainsFunc(plugins, func(p api.PluginInfo) bool { return p.ID == id && p.RunningVersion != "" }) {
			return fmt.Errorf("missing active fixture plugin %s", id)
		}
		r.ActivePlugins = append(r.ActivePlugins, id)
	}
	if err := wait(ctx, settleDelay); err != nil {
		return err
	}
	if err := r.window(ctx, c, start, "offline", 1, 240); err != nil {
		return err
	}
	if err := r.search(ctx, c); err != nil {
		return err
	}
	if err := r.sample("search", start); err != nil {
		return err
	}
	if err := wait(ctx, settleDelay); err != nil {
		return err
	}
	if err := r.window(ctx, c, start, "after_search", 1, 20); err != nil {
		return err
	}
	began := time.Now()
	if err := restartPeers(ctx, c, offline); err != nil {
		return err
	}
	r.RecoveryMS = time.Since(began).Milliseconds()
	if err := r.sample("recovered", start); err != nil {
		return err
	}
	if err := wait(ctx, settleDelay); err != nil {
		return err
	}
	return r.window(ctx, c, start, "online", peerCount, 20)
}

func (r *reconnectReceipt) window(ctx context.Context, c *api.Client, start time.Time, phase string, want, count int) error {
	first := len(r.Memory)
	values := make([]float64, 0, count)
	began := time.Now()
	for i := range count {
		if err := wait(ctx, time.Until(began.Add(time.Duration(i)*250*time.Millisecond))); err != nil {
			return err
		}
		if i%20 == 0 || i == count-1 {
			if err := expectPeers(ctx, c, want); err != nil {
				return fmt.Errorf("%s: %w", phase, err)
			}
		}
		if err := r.sample(phase, start); err != nil {
			return err
		}
		n := r.Memory[first+i].FootprintBytes
		values = append(values, float64(n))
		r.SettledMaxBytes = max(r.SettledMaxBytes, n)
	}
	a, b := r.Memory[first], r.Memory[len(r.Memory)-1]
	if b.ElapsedMS <= a.ElapsedMS || b.CPUTotalNS < a.CPUTotalNS {
		return errors.New("invalid process counters")
	}
	w := window{Phase: phase, Connected: want, Bytes: sampler.SummarizeValues(values), CPUPercent: float64(b.CPUTotalNS-a.CPUTotalNS) / 1e4 / float64(b.ElapsedMS-a.ElapsedMS)}
	r.Windows = append(r.Windows, w)
	return nil
}

func (r *reconnectReceipt) search(ctx context.Context, c *api.Client) error {
	times, err := searchHistory(ctx, c, historyRows)
	if err != nil {
		return err
	}
	r.SearchUS = times
	var values []float64
	for _, us := range times {
		values = append(values, float64(us))
	}
	r.Latency = sampler.SummarizeValues(values)
	return nil
}

func searchHistory(ctx context.Context, c *api.Client, rows int) ([]int64, error) {
	var times []int64
	for i := range 36 {
		id := fmt.Sprintf("%032x", 1+i*103%rows)
		term := [...]string{"fixture", id, "zznomatch"}[i%3]
		start := time.Now()
		page, err := c.SearchHistory(ctx, engineapi.HistorySearchRequest{Query: engineapi.HistorySearchQuery{TextTerms: []string{term}}, Limit: 20})
		if err != nil {
			return nil, err
		}
		us := time.Since(start).Microseconds()
		if page.IndexIncomplete || len(page.Hits) != [...]int{20, 1, 0}[i%3] || i%3 == 1 && page.Hits[0].Item.ID != id {
			return nil, fmt.Errorf("invalid history search result at query %d", i)
		}
		if i%3 == 0 {
			for j, hit := range page.Hits {
				if hit.Item.ID != fmt.Sprintf("%032x", rows-j) {
					return nil, fmt.Errorf("invalid history order at query %d", i)
				}
			}
		}
		times = append(times, us)
	}
	return times, nil
}

func restartPeers(ctx context.Context, c *api.Client, offline []*fixture.Profile) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	errs := make([]error, len(offline))
	for i, p := range offline {
		wg.Go(func() { _, errs[i] = p.StartDaemon(ctx) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return waitForAllPeers(ctx, c)
}

func waitForAllPeers(ctx context.Context, c *api.Client) error {
	for {
		if err := expectPeers(ctx, c, peerCount); err == nil {
			return nil
		}
		if err := wait(ctx, 100*time.Millisecond); err != nil {
			return fmt.Errorf("waiting for all peers: %w", err)
		}
	}
}
