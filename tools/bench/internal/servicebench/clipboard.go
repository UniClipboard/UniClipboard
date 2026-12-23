package servicebench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"path/filepath"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

func (r run) clipboardLatency(ctx context.Context) ([]sample.Metric, error) {
	path := filepath.Join(r.out, "clipboard-latency.json")
	env := []string{"UNIC_CLIPBOARD_LATENCY_RESULTS=" + path}
	if err := r.command(ctx, env, "go", "test", "-mod=readonly", "-tags=unic_e2e", "-count=1",
		"-timeout=3m", "-run=^TestClipboardLatencyE2E$", "./engine"); err != nil {
		return nil, err
	}
	// A skipped or unmatched test can exit successfully. Require the fresh
	// receipt, including the native cleanup verdict, before pooling observations.
	var receipt struct {
		Passed  bool
		Samples []struct {
			Kind, SHA256 string
			Bytes        int64
			Phase        *int    `json:"host_phase_ms"`
			Copy         float64 `json:"copy_to_request_ms"`
			Transfer     float64 `json:"transfer_ms"`
			Write        float64 `json:"commit_to_write_ms"`
			Total        float64 `json:"end_to_end_ms"`
			Readback     float64 `json:"copy_to_readback_ms"`
		}
	}
	if err := read(path, &receipt); err != nil {
		return nil, err
	}
	if !receipt.Passed || len(receipt.Samples) != 30 {
		return nil, errors.New("incomplete clipboard latency receipt")
	}
	sizes := map[string]int64{"text": 128, "image": 1 << 20, "file": 5 << 20}
	count := map[string]int{}
	phases := map[int]int{}
	seen := map[string]bool{}
	var metrics []sample.Metric
	for _, s := range receipt.Samples {
		size, ok := sizes[s.Kind]
		digest, err := hex.DecodeString(s.SHA256)
		if !ok || s.Bytes != size || count[s.Kind] >= 10 || err != nil || len(digest) != sha256.Size || seen[s.SHA256] ||
			s.Copy <= 0 || s.Transfer <= 0 || s.Write <= 0 || s.Readback <= s.Total ||
			math.Abs(s.Copy+s.Transfer+s.Write-s.Total) > 0.001 {
			return nil, errors.New("invalid or duplicate clipboard latency sample")
		}
		count[s.Kind]++
		seen[s.SHA256] = true
		if s.Phase == nil || *s.Phase < 0 || phases[*s.Phase] >= 6 {
			return nil, errors.New("invalid clipboard host phase")
		}
		// The first delivery in each phase writes to a fresh pasteboard.
		if phases[*s.Phase] == 0 {
			metrics = append(metrics, sample.Metric{Name: "first_commit_to_write_ms", Unit: "ms", Value: s.Write})
		}
		phases[*s.Phase]++
		metrics = append(metrics,
			sample.Metric{Name: s.Kind + "_copy_to_request_ms", Unit: "ms", Value: s.Copy},
			sample.Metric{Name: s.Kind + "_commit_to_write_ms", Unit: "ms", Value: s.Write},
			sample.Metric{Name: s.Kind + "_transfer_ms", Unit: "ms", Value: s.Transfer},
			sample.Metric{Name: s.Kind + "_copy_to_readback_ms", Unit: "ms", Value: s.Readback})
	}
	if len(phases) != 5 {
		return nil, errors.New("expected five clipboard host phases of six copies each")
	}
	return metrics, nil
}
