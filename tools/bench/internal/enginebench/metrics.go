package enginebench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

type observations []sample.Metric

func (m *observations) add(name, unit, value string) error {
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid %s measurement", name)
	}
	*m = append(*m, sample.Metric{Name: name, Unit: unit, Value: float64(n)})
	return nil
}

func commit(log string) ([]sample.Metric, error) {
	var m observations
	peak := `Maximum resident set size \(kbytes\):\s+(\d+)`
	if runtime.GOOS == "darwin" {
		peak = `(\d+)\s+maximum resident set size`
	}
	for _, field := range []struct {
		name, unit, pattern string
		count               int
	}{
		{"commit_ns", "ns", `commit_ns=(\d+)`, 100},
		{"idle_heap_bytes", "bytes", `idle_heap_bytes=(\d+)`, 1},
		{"idle_rss_kib", "KiB", `idle_rss_kib=(\d+)`, 1},
		{"goroutines", "count", `goroutines=(\d+)`, 1},
		{"peak_rss_bytes", "bytes", peak, 1},
	} {
		rows := regexp.MustCompile(field.pattern).FindAllStringSubmatch(log, -1)
		if len(rows) != field.count {
			return nil, fmt.Errorf("expected %d samples of %s, got %d", field.count, field.name, len(rows))
		}
		for _, row := range rows {
			if err := m.add(field.name, field.unit, row[1]); err != nil {
				return nil, err
			}
		}
	}
	if runtime.GOOS == "linux" {
		m[len(m)-1].Value *= 1024
	}
	return m, nil
}

func allocations(log string, subscribe bool) ([]sample.Metric, error) {
	prefix, pattern := "select_", `bindings=(\d+) allocs=(\d+)`
	sizes := []string{"1", "32"}
	if subscribe {
		prefix, pattern = "subscribe_", `BenchmarkSubscribeDevices/(\d+)-\d+\s+50\s+.*?\s(\d+) allocs/op`
		sizes = []string{"0", "1", "10", "100"}
	}
	rows := regexp.MustCompile(pattern).FindAllStringSubmatch(log, -1)
	if len(rows) != len(sizes) {
		return nil, errors.New("incomplete allocation samples")
	}
	var m observations
	for i, row := range rows {
		if row[1] != sizes[i] {
			return nil, errors.New("unexpected allocation workload size")
		}
		if err := m.add(prefix+row[1]+"_allocs", "allocs/op", row[2]); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func retention(log string) ([]sample.Metric, error) {
	pattern := regexp.MustCompile(`rows=(\d+) need=(\d+) run=(\d+) victims=\d+ ns=(\d+) alloc=(\d+) sql=(\d+)`)
	rows := pattern.FindAllStringSubmatch(log, -1)
	if len(rows) != 36 {
		return nil, errors.New("incomplete retention samples")
	}
	var m observations
	for i, row := range rows {
		// The fixture visits each size and shortfall in order, starting with
		// one unmeasured warm-up in every cell.
		size := []string{"1", "256", "513"}[i/12]
		need := strconv.Itoa(i / 4 % 3)
		if row[1] != size || row[2] != need || row[3] != strconv.Itoa(i%4) {
			return nil, errors.New("unexpected retention sample sequence")
		}
		if i%4 == 0 {
			continue
		}
		if (need == "0") != (row[6] == "0") {
			return nil, errors.New("unexpected query counter")
		}
		prefix := "plan_" + size + "_" + need + "_"
		for j, field := range []struct{ name, unit string }{{"ns", "ns"}, {"bytes", "bytes"}, {"sql", "queries"}} {
			if err := m.add(prefix+field.name, field.unit, row[j+4]); err != nil {
				return nil, err
			}
		}
	}
	for _, size := range []string{"1", "256", "513"} {
		if !strings.Contains(log, "rows="+size+" rollback_reopen=pass retired_after_release=0") {
			return nil, errors.New("retention rollback verification missing")
		}
	}
	return m, nil
}

func lifecycle(log string) ([]sample.Metric, error) {
	stages := []string{"inbox", "unic.db", "history", "identity", "plugin", "cache"}
	rows := regexp.MustCompile(`reopen=(\S+) heap_bytes=(\d+) goroutines=(\d+)`).FindAllStringSubmatch(log, -1)
	if len(rows) != len(stages) {
		return nil, errors.New("incomplete lifecycle samples")
	}
	var m observations
	for i, row := range rows {
		if row[1] != stages[i] {
			return nil, errors.New("unexpected lifecycle stage")
		}
		prefix := "reopen_" + row[1] + "_"
		if err := m.add(prefix+"heap_bytes", "bytes", row[2]); err != nil {
			return nil, err
		}
		if err := m.add(prefix+"goroutines", "count", row[3]); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func (r run) contention(ctx context.Context) ([]sample.Metric, error) {
	for _, name := range []string{"contention.block", "contention.mutex"} {
		info, err := os.Stat(filepath.Join(r.out, name))
		if err != nil || info.Size() == 0 {
			return nil, fmt.Errorf("missing or empty %s", name)
		}
	}
	log, err := r.execute(ctx, "mutex.txt", r.root, "go", "tool", "pprof", "-top", "-cum", "-nodefraction=0", "-nodecount=0", "-unit=ns", filepath.Join(r.out, "contention.mutex"))
	if err != nil {
		return nil, err
	}
	var m observations
	// Attribution may disappear with inlining. Never substitute zero.
	for _, symbol := range []struct{ name, suffix string }{
		{"runtime_mutex_ns", "/runtime.(*Lifetime).Unlock"},
		{"publication_mutex_ns", "/submission.(*Service).publishSubmission"},
	} {
		for line := range strings.SplitSeq(log, "\n") {
			fields := strings.Fields(line)
			if len(fields) < 6 || !strings.HasSuffix(fields[5], symbol.suffix) {
				continue
			}
			if err := m.add(symbol.name, "ns", strings.TrimSuffix(fields[3], "ns")); err != nil {
				return nil, err
			}
			break
		}
	}
	return m, nil
}
