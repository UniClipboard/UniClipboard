package servicebench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

func (r run) captureMemory(ctx context.Context) ([]sample.Metric, error) {
	binary := filepath.Join(r.out, "capture")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if err := r.command(ctx, nil, "go", "build", "-tags", "unic_e2e", "-o", binary, "./tools/bench/cmd/clipboard-memory"); err != nil {
		return nil, err
	}
	path := filepath.Join(r.out, "capture.json")
	var err error
	if runtime.GOOS == "linux" {
		err = r.command(ctx, []string{"UNIC_MEMORY_XVFB=1", "WAYLAND_DISPLAY=", "XDG_RUNTIME_DIR="}, "xvfb-run", "-a", binary, path)
	} else {
		err = r.command(ctx, nil, binary, path)
	}
	if err != nil {
		return nil, err
	}
	var s struct {
		Peak, Allocated uint64
		Samples         int
	}
	if err := read(path, &s); err != nil {
		return nil, err
	}
	if s.Peak == 0 || s.Allocated == 0 || s.Samples < 1 {
		return nil, errors.New("missing clipboard observations")
	}
	return []sample.Metric{peak("capture", s.Peak), {Name: "capture_allocated_bytes", Unit: "bytes", Value: float64(s.Allocated)}}, nil
}

func (r run) allocationMemory(ctx context.Context) ([]sample.Metric, error) {
	cmd := exec.CommandContext(ctx, "go", "test", "-p=1", "-run=^$",
		"-bench=^Benchmark(ReceivePNG|SubmissionJSON|QRImage|IndexBlob|ReadPNGPart|DownloadGrantedChunk)$",
		"-benchmem", "-benchtime=4x", "-count=3",
		"./engine/internal/receive", "./app/service/internal/server", "./internal/plugins/builtinpreview",
		"./engine/internal/history", "./internal/clipboardintegration", "./internal/relayclient")
	cmd.Dir = r.root
	cmd.Env = append(cmd.Environ(), "GOFLAGS=", "GOWORK=off")
	out, err := cmd.Output()
	if err != nil {
		return nil, errors.New("allocation benchmarks failed")
	}
	if err := os.WriteFile(filepath.Join(r.out, "allocation.txt"), out, 0o600); err != nil {
		return nil, err
	}
	return allocationMetrics(string(out))
}

func allocationMetrics(out string) ([]sample.Metric, error) {
	var metrics []sample.Metric
	for _, bench := range report.AllocationCases() {
		count := 0
		var bytes, allocs uint64
		for line := range strings.SplitSeq(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			name, _, _ := strings.Cut(fields[0], "-")
			if name != "Benchmark"+bench.Benchmark {
				continue
			}
			// SetBytes adds a throughput column before B/op.
			if len(fields) == 10 && fields[5] == "MB/s" {
				fields = append(fields[:4], fields[6:]...)
			}
			if len(fields) != 8 || fields[1] != "4" || fields[3] != "ns/op" || fields[5] != "B/op" || fields[7] != "allocs/op" {
				return nil, errors.New("invalid allocation sample")
			}
			b, e := strconv.ParseUint(fields[4], 10, 64)
			a, f := strconv.ParseUint(fields[6], 10, 64)
			if e != nil || f != nil || a == 0 || b == 0 {
				return nil, errors.New("invalid allocation counts")
			}
			bytes = max(bytes, b)
			allocs = max(allocs, a)
			count++
		}
		if count != 3 {
			return nil, fmt.Errorf("expected three measurements for %s", bench.Benchmark)
		}
		metrics = append(metrics, sample.Metric{Name: bench.Key + "_bytes", Unit: "bytes", Value: float64(bytes)}, sample.Metric{Name: bench.Key + "_allocations", Unit: "allocations", Value: float64(allocs)})
	}
	return metrics, nil
}
