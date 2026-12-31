package servicebench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/procmetrics"
	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/scenarios"
)

func (r run) historyMemory(ctx context.Context, bins scenarios.Binaries, id string) (metrics []sample.Metric, err error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	p, err := fixture.InitProfile(ctx, fixture.ProfileOptions{UnicBin: bins.Unic, UnicdBin: bins.Unicd})
	if err != nil {
		return nil, errors.New("history profile initialization failed")
	}
	defer func() { err = errors.Join(err, p.Cleanup()) }()
	const rows = 10000
	if id == "service.search-memory" {
		if err := seedSearch(ctx, p.HomeDir, rows); err != nil {
			return nil, errors.New("history seed failed")
		}
	}
	pid, err := p.StartDaemon(ctx)
	if err != nil {
		return nil, errors.New("history daemon startup failed")
	}
	f, err := os.Create(filepath.Join(r.out, "history-memory.jsonl"))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	enc := json.NewEncoder(f)
	if err := enc.Encode(map[string]string{"basis": procmetrics.PerformanceMemoryBasis()}); err != nil {
		return nil, err
	}
	if id == "service.text-memory" {
		metrics, err = writeTexts(ctx, p, enc)
	} else {
		metrics, err = measureSearch(ctx, api.NewClient(p.SocketPath), rows, enc)
	}
	if err != nil {
		return nil, err
	}

	start := time.Now()
	var high uint64
	for i := range 11 {
		due := start.Add(settleDelay + time.Duration(i)*500*time.Millisecond)
		if err := wait(ctx, time.Until(due)); err != nil {
			return nil, err
		}
		s := procmetrics.ReadPIDPerformanceSnapshot(pid)
		if s.MemoryStatus != procmetrics.StatusOK || s.MemoryFootprintBytes == 0 || time.Since(due) >= 500*time.Millisecond {
			return nil, fmt.Errorf("missing or late history memory sample %d", i)
		}
		high = max(high, s.MemoryFootprintBytes)
		if err := enc.Encode(map[string]uint64{"elapsed_ms": uint64(time.Since(start).Milliseconds()), "bytes": s.MemoryFootprintBytes}); err != nil {
			return nil, err
		}
	}
	return append(metrics, peak("settled", high)), nil
}

func writeTexts(ctx context.Context, p *fixture.Profile, enc *json.Encoder) ([]sample.Metric, error) {
	var m fixture.Manifest
	for i := range 60 {
		text := strings.Repeat(fmt.Sprintf("row%04d ", i), 2048)
		m.Texts = append(m.Texts, fixture.TextItem{Index: i, Content: text, Bytes: len(text)})
	}
	var result fixture.SeedResult
	start := time.Now()
	if err := fixture.SeedHistoryViaCLI(ctx, p, "", &m, &result); err != nil {
		return nil, fmt.Errorf("text verification failed after %d commits", result.SeededTexts)
	}
	result.DurationMs = time.Since(start).Milliseconds()
	if err := enc.Encode(result); err != nil {
		return nil, err
	}

	return []sample.Metric{{Name: "write_verify_ms", Unit: "ms", Value: float64(result.DurationMs)}}, nil
}

func measureSearch(ctx context.Context, c *api.Client, rows int, enc *json.Encoder) ([]sample.Metric, error) {
	var metrics []sample.Metric
	for i, name := range []string{"first_search_us", "reopened_search_us"} {
		if i > 0 {
			if err := wait(ctx, 13*time.Second); err != nil {
				return nil, err
			}
		}
		times, err := searchHistory(ctx, c, rows)
		if err != nil {
			return nil, fmt.Errorf("history search verification failed in pass %d", i+1)
		}
		if err := enc.Encode(map[string][]int64{"search_us": times}); err != nil {
			return nil, err
		}
		metrics = append(metrics, sample.Metric{Name: name, Unit: "us", Value: float64(times[0])})
	}
	return metrics, nil
}
