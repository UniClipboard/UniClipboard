package scenarios

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

const (
	DropCycles = 20
	DropWindow = 5 * time.Second
)

func (r *runner) runDrop(ctx context.Context, res *report.ScenarioResult) (err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	bins := r.opts.Binaries
	s, err := newBenchSession(ctx, bins.Unic, bins.UnicdProbe, bins.DesktopE2EProbe, "normal", true, filepath.Join(r.opts.OutputDir, "drop-probe"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.teardown(r.opts.KeepProfile)) }()
	if _, err = s.startNormalBackground(ctx); err != nil {
		return err
	}
	auto := automationClient{socket: filepath.Join(s.profile.HomeDir, "automation-panel.sock")}
	var pid int
	var warm []float64
	for i := 0; i <= DropCycles; i++ {
		win, currentPID, ms, err := s.openDrop(ctx, &auto)
		if err != nil {
			return err
		}
		if i == 0 {
			pid = currentPID
		} else if currentPID != pid {
			return errors.New("shared Drop process changed")
		}
		if i == 0 {
			// Keep the cold role alive without ever creating a clipboard view.
			if err := s.roleCommand(ctx, "quick-panel", "prewarm"); err != nil {
				return err
			}
			res.Latencies["cold_first_frame_ms"] = summarizeLatency("cold_first_frame_ms", []float64{ms}, "Helper command launch to first Drop frame")
		} else {
			warm = append(warm, ms)
		}
		if i == 1 {
			if err := r.sampleDrop(ctx, res, pid, "drop-visible"); err != nil {
				return err
			}
		}
		if err := auto.closeDrop(ctx, win.ID); err != nil {
			return fmt.Errorf("close Drop %d: %w", i, err)
		}
		if i == 0 {
			if err := r.sampleDrop(ctx, res, pid, "drop-standby"); err != nil {
				return err
			}
		}
	}
	res.Latencies["warm_first_frame_ms"] = summarizeLatency("warm_first_frame_ms", warm, "Same process, new radar window")
	return r.sampleDrop(ctx, res, pid, "drop-closed")
}

func (r *runner) sampleDrop(ctx context.Context, res *report.ScenarioResult, pid int, phase string) error {
	samples, e := r.sampleWindow(ctx, phase, map[string]int{"quick-panel": pid}, res.ExpectedRoles, DropWindow)
	if e != nil {
		return e
	}
	summary := sampler.SummarizePhase(phase, samples, res.ExpectedRoles, 0, 0)
	res.Phases = append(res.Phases, summary)
	if len(samples) < 2 || len(summary.MissingRoles) > 0 || summary.PrimaryMemoryBytes.Median <= 0 {
		return fmt.Errorf("incomplete Drop samples: %s", phase)
	}
	return nil
}

func (s *benchSession) openDrop(ctx context.Context, auto *automationClient) (autoWindow, int, float64, error) {
	start := time.Now()
	if err := s.roleCommand(ctx, "helper", "open-drop"); err != nil {
		return autoWindow{}, 0, 0, err
	}
	info, err := s.roleProbe(ctx, "quick-panel")
	if err != nil {
		return autoWindow{}, 0, 0, err
	}
	win, err := auto.WaitContentWindow(ctx, "")
	if err != nil {
		return autoWindow{}, 0, 0, err
	}
	if win.Title != "Unic · Drop" {
		return autoWindow{}, 0, 0, errors.New("unexpected panel window")
	}
	ms, err := s.dropFrame(ctx, info.PID, start)
	return win, info.PID, ms, err
}

func (s *benchSession) dropFrame(ctx context.Context, pid int, start time.Time) (float64, error) {
	path := filepath.Join(s.metricsDir, fmt.Sprintf("drop-%d.frame", pid))
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		raw, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			return 0, err
		}
		at, err := strconv.ParseInt(string(raw), 10, 64)
		if err == nil && at > start.UnixNano() && at <= time.Now().UnixNano() {
			return float64(at-start.UnixNano()) / 1e6, nil
		}
		select {
		case <-ctx.Done():
			return 0, errors.New("missing fresh Drop frame")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (a *automationClient) closeDrop(ctx context.Context, id int) error {
	nodes, err := a.Tree(ctx, id)
	if err != nil {
		return err
	}
	button, ok := findNodeByRoleAndLabels(nodes, "button", "Close")
	if !ok {
		return errors.New("missing Close button")
	}
	if err := a.Act(ctx, id, button.ID, "press", ""); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for {
		windows, err := a.Windows(ctx)
		if err != nil {
			return err
		}
		if len(windows) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("panel window still present")
		case <-time.After(20 * time.Millisecond):
		}
	}
}
