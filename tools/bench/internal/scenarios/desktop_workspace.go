package scenarios

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

const (
	workspaceWarmup = 60 * time.Second
	workspaceBefore = 10 * time.Second
	workspaceRest   = 30 * time.Second
	workspaceTail   = 10 * time.Second
	workspaceSample = 100 * time.Millisecond
	workspaceDwell  = 250 * time.Millisecond
	workspacePoll   = 15 * time.Millisecond
	workspaceRounds = 41  // One first visit and 40 warm visits to the destination.
	workspaceWheel  = 180 // DIPs in the pinned mygo automation protocol.
	workspaceIdle   = "workspace-before"
	workspaceActive = "workspace-active"
	workspaceAfter  = "workspace-after"
)

type workspacePage struct {
	label  string
	region string
}

var (
	workspaceHistory  = workspacePage{label: "History", region: "History entry"}
	workspaceAudit    = workspacePage{label: "Audit Log", region: "Audit trace list"}
	workspaceSettings = workspacePage{label: "Settings", region: "General"}
)

type workspaceOperation struct {
	Cycle       int     `json:"cycle"`
	Page        string  `json:"page"`
	Action      string  `json:"action"`
	StartMs     float64 `json:"start_ms"`
	DurationMs  float64 `json:"duration_ms"`
	FirstBefore string  `json:"first_visible_id_before,omitempty"`
	FirstAfter  string  `json:"first_visible_id_after,omitempty"`
	FirstY      float64 `json:"first_visible_y_before,omitempty"`
	LastY       float64 `json:"first_visible_y_after,omitempty"`
	MovedID     string  `json:"moved_id,omitempty"`
	MovedY      float64 `json:"movement_y,omitempty"`
}

type workspaceEvidence struct {
	Scenario         string                           `json:"scenario"`
	Status           string                           `json:"status"`
	Error            string                           `json:"error,omitempty"`
	Window           autoWindow                       `json:"window"`
	PIDs             map[string]int                   `json:"pids"`
	CycleCount       int                              `json:"cycle_count"`
	SampleIntervalMs int64                            `json:"sample_interval_ms"`
	WarmupSecond     float64                          `json:"warmup_seconds"`
	ActiveStartedUTC time.Time                        `json:"active_started_utc"`
	Phases           map[string][]sampler.GroupSample `json:"phases"`
	Operations       []workspaceOperation             `json:"operations"`
}

func configureWorkspaceScenarios(opts *Options) error {
	if !slices.Contains(opts.Suite, ScenarioFgAuditInteractive) && !slices.Contains(opts.Suite, ScenarioFgSettingsInteractive) {
		return nil
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return errors.New("workspace resource scenarios require a native macOS or Windows session")
	}
	if opts.Track != TrackInteractive {
		return errors.New("workspace resource scenarios require --track interactive")
	}
	if len(opts.Datasets) != 1 || opts.Datasets[0] != fixture.PresetStandard {
		return fmt.Errorf("workspace resource scenarios require --dataset %s", fixture.PresetStandard)
	}
	return nil
}

func (r *runner) runWorkspaceOnce(ctx context.Context, id string, repetition int) (res report.ScenarioResult) {
	dataset := fixture.PresetStandard
	res = report.ScenarioResult{
		ID: id, Dataset: string(dataset), Track: string(TrackInteractive), Preset: string(r.opts.Profile),
		Rounds: 1, Status: "PASS", ExpectedRoles: []string{"unicd", "gui"},
		Latencies: make(map[string]report.LatencyMetric),
	}
	evidence := workspaceEvidence{
		Scenario: id, CycleCount: workspaceRounds, SampleIntervalMs: workspaceSample.Milliseconds(),
		WarmupSecond: workspaceWarmup.Seconds(), Phases: make(map[string][]sampler.GroupSample),
	}
	var runErr error
	setFailure := func(err error) {
		res.Status = "FAIL"
		runErr = errors.Join(runErr, err)
		res.Error = runErr.Error()
	}
	artifactBase := fmt.Sprintf("%s-%02d", id, repetition)
	defer func() {
		evidence.Status, evidence.Error = res.Status, res.Error
		name := artifactBase + ".json"
		data, err := json.MarshalIndent(evidence, "", "  ")
		if err == nil {
			err = os.WriteFile(filepath.Join(r.opts.OutputDir, name), data, 0o600)
		}
		if err != nil {
			setFailure(fmt.Errorf("write workspace evidence: %w", err))
			return
		}
		r.workspaceArtifacts = append(r.workspaceArtifacts, name)
		res.Notes = append(res.Notes, "Raw samples and operations: "+name)
	}()

	sess, err := newBenchSession(ctx, r.opts.Binaries.Unic, r.opts.Binaries.UnicdProbe, r.opts.Binaries.DesktopE2EProbe, "normal", true, "")
	if err != nil {
		setFailure(err)
		return
	}
	sess.windowSize = "1100x560"
	defer func() {
		if err := sess.teardown(r.opts.KeepProfile); err != nil {
			setFailure(fmt.Errorf("clean up workspace benchmark: %w", err))
		}
	}()
	if id == ScenarioFgAuditInteractive {
		if err := sess.profile.EnableAudit(); err != nil {
			setFailure(err)
			return
		}
	}
	if err := sess.seed(ctx, r.fixtureDirs[dataset], r.manifests[dataset]); err != nil {
		setFailure(err)
		return
	}
	rolePIDs, err := sess.startNormalBackground(ctx)
	if err != nil {
		setFailure(err)
		return
	}
	service, err := sess.service(ctx)
	if err == nil {
		err = verifyServiceOwnership(service, sess.profile.HomeDir)
	}
	if err == nil && service.PID != rolePIDs["unicd"] {
		err = fmt.Errorf("unicd PID changed during launch: got %d, want %d", service.PID, rolePIDs["unicd"])
	}
	if err != nil {
		setFailure(err)
		return
	}
	guiPID, _, err := sess.openGUI(ctx)
	if err != nil {
		setFailure(err)
		return
	}
	evidence.PIDs = map[string]int{"unicd": rolePIDs["unicd"], "gui": guiPID}

	automation := &automationClient{socket: filepath.Join(sess.profile.HomeDir, "automation.sock")}
	window, err := automation.WaitContentWindow(ctx, "")
	if err != nil {
		setFailure(err)
		return
	}
	evidence.Window = window
	if _, err := waitWorkspace(ctx, automation, window.ID, "history data", func(nodes []autoNode) bool {
		return len(workspaceAnchors(nodes, workspaceHistory)) > 0
	}); err != nil {
		setFailure(err)
		return
	}
	r.logf("%s: GUI %d and unicd %d ready; warming up for %s", id, guiPID, evidence.PIDs["unicd"], workspaceWarmup)
	if err := waitWorkspaceDuration(ctx, workspaceWarmup); err != nil {
		setFailure(err)
		return
	}

	if err := sampleWorkspacePhase(ctx, workspaceIdle, &evidence, &res, func() error {
		return waitWorkspaceDuration(ctx, workspaceBefore)
	}); err != nil {
		setFailure(err)
		return
	}

	page := workspaceAudit
	if id == ScenarioFgSettingsInteractive {
		page = workspaceSettings
	}
	r.logf("%s: switching between %s and History for %d cycles", id, page.label, workspaceRounds)
	if err := runWorkspaceCycles(ctx, automation, window, page, &evidence, &res); err != nil {
		setFailure(err)
		return
	}

	r.logf("%s: collecting %s of post-cycle recovery on History", id, workspaceRest)
	if err := sampleWorkspacePhase(ctx, workspaceAfter, &evidence, &res, func() error {
		return waitWorkspaceDuration(ctx, workspaceRest)
	}); err != nil {
		setFailure(err)
		return
	}
	tail := evidence.Phases[workspaceAfter]
	for len(tail) > 0 && tail[0].ElapsedSec < workspaceRest.Seconds()-workspaceTail.Seconds() {
		tail = tail[1:]
	}
	if len(tail) < 2 {
		setFailure(fmt.Errorf("workspace-after-tail: only %d resource samples", len(tail)))
		return
	}
	res.Phases = append(res.Phases, sampler.SummarizePhase("workspace-after-tail", tail, res.ExpectedRoles, 0, 0))
	res.Notes = append(res.Notes,
		"Each cycle verifies a switch, a downward scroll and an upward scroll in each page.",
		"Native mygo automation observes the window tree. The interactive build uses an isolated directory clipboard.",
		"Resource sampling excludes fixture generation, process launch, window capture, and teardown.",
	)
	if page == workspaceAudit {
		if name, err := captureWorkspace(ctx, automation, window.ID, page, r.opts.OutputDir, artifactBase); err == nil {
			r.workspaceArtifacts = append(r.workspaceArtifacts, name)
			res.Notes = append(res.Notes, "Post-measurement native window capture: "+name)
		} else {
			res.Notes = append(res.Notes, fmt.Sprintf("Post-measurement capture unavailable: %v", err))
		}
	}
	return
}

func sampleWorkspacePhase(ctx context.Context, phase string, evidence *workspaceEvidence, res *report.ScenarioResult, workload func() error) error {
	sampling := startBackgroundSampler(ctx, phase, evidence.PIDs, res.ExpectedRoles, workspaceSample)
	runErr := workload()
	samples, samplingErr := sampling.stop()
	evidence.Phases[phase] = samples
	if len(samples) < 2 {
		samplingErr = errors.Join(samplingErr, fmt.Errorf("%s: only %d resource samples", phase, len(samples)))
	}
	for _, sample := range samples {
		if len(sample.MissingRoles) > 0 {
			samplingErr = errors.Join(samplingErr, fmt.Errorf("%s: missing measured process roles %v", phase, sample.MissingRoles))
			break
		}
	}
	if len(samples) > 0 {
		res.Phases = append(res.Phases, sampler.SummarizePhase(phase, samples, res.ExpectedRoles, 0, 0))
	}
	return errors.Join(runErr, samplingErr)
}

func runWorkspaceCycles(ctx context.Context, automation *automationClient, window autoWindow, page workspacePage, evidence *workspaceEvidence, res *report.ScenarioResult) error {
	var warmOpen, historyOpen, scroll []float64
	evidence.ActiveStartedUTC = time.Now().UTC()
	activeStart := time.Now()
	timed := func(cycle int, target workspacePage, action string, fn func(*workspaceOperation) error) (float64, error) {
		start := time.Now()
		operation := workspaceOperation{Cycle: cycle, Page: target.label, Action: action, StartMs: workspaceMilliseconds(start.Sub(activeStart))}
		err := fn(&operation)
		operation.DurationMs = workspaceMilliseconds(time.Since(start))
		evidence.Operations = append(evidence.Operations, operation)
		if err != nil {
			return 0, fmt.Errorf("cycle %d %s %s: %w", cycle, action, target.label, err)
		}
		return operation.DurationMs, nil
	}
	err := sampleWorkspacePhase(ctx, workspaceActive, evidence, res, func() error {
		for cycle := 1; cycle <= workspaceRounds; cycle++ {
			for _, target := range []workspacePage{page, workspaceHistory} {
				openMs, scrollMs, stepErr := runWorkspaceVisit(ctx, automation, window, cycle, target, timed)
				if stepErr != nil {
					return stepErr
				}
				switch {
				case target == workspaceHistory:
					historyOpen = append(historyOpen, openMs)
				case cycle == 1:
					res.Latencies["workspace_first_open_ms"] = summarizeLatency("workspace_first_open_ms", []float64{openMs}, "Window-scoped click to the first visible page data in the native window tree.")
				default:
					warmOpen = append(warmOpen, openMs)
				}
				scroll = append(scroll, scrollMs...)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	res.Latencies["workspace_warm_open_ms"] = summarizeLatency("workspace_warm_open_ms", warmOpen, "Window-scoped click to page data in the native window tree (40 warm visits).")
	res.Latencies["history_return_ms"] = summarizeLatency("history_return_ms", historyOpen, "Window-scoped click to a history row in the native window tree.")
	res.Latencies["workspace_scroll_ms"] = summarizeLatency("workspace_scroll_ms", scroll, "Synthetic wheel dispatch to verified visible row displacement.")
	return nil
}

func runWorkspaceVisit(
	ctx context.Context,
	automation *automationClient,
	window autoWindow,
	cycle int,
	target workspacePage,
	timed func(int, workspacePage, string, func(*workspaceOperation) error) (float64, error),
) (float64, []float64, error) {
	nodes, err := automation.Tree(ctx, window.ID)
	if err != nil {
		return 0, nil, err
	}
	button, err := workspaceNavigation(nodes, target)
	if err != nil {
		return 0, nil, err
	}
	var arrived []autoNode
	openMs, err := timed(cycle, target, "open", func(op *workspaceOperation) error {
		if err := workspaceClick(ctx, automation, window.ID, button); err != nil {
			return err
		}
		arrived, err = waitWorkspace(ctx, automation, window.ID, target.label+" data", func(nodes []autoNode) bool {
			tab, tabErr := workspaceNavigation(nodes, target)
			return tabErr == nil && workspaceActiveTab(tab) && len(workspaceAnchors(nodes, target)) > 0
		})
		if err == nil {
			anchor := workspaceAnchors(arrived, target)[0]
			op.FirstAfter, op.LastY = anchor.ID, anchor.Bounds.Y
		}
		return err
	})
	if err != nil {
		return 0, nil, err
	}
	var scrolls []float64
	for _, movement := range []struct {
		action string
		delta  int
	}{{"wheel_down", workspaceWheel}, {"wheel_up", -workspaceWheel}} {
		ms, err := timed(cycle, target, movement.action, func(op *workspaceOperation) error {
			var sendErr error
			arrived, sendErr = scrollWorkspace(ctx, automation, window, target, arrived, movement.delta, op)
			return sendErr
		})
		if err != nil {
			return 0, nil, err
		}
		scrolls = append(scrolls, ms)
	}
	return openMs, scrolls, waitWorkspaceDuration(ctx, workspaceDwell)
}

func waitWorkspaceDuration(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func workspaceMilliseconds(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

func workspaceNavigation(nodes []autoNode, page workspacePage) (autoNode, error) {
	var choices []autoNode
	for _, node := range nodes {
		if (node.Role == "button" || node.Role == "tab") && node.Label == page.label && workspaceVisible(node) {
			choices = append(choices, node)
		}
	}
	if len(choices) != 1 {
		return autoNode{}, fmt.Errorf("expected one visible %q navigation control, got %d", page.label, len(choices))
	}
	return choices[0], nil
}

func workspaceVisible(node autoNode) bool {
	return !slices.Contains(node.States, "offscreen") && node.Bounds.Width > 1 && node.Bounds.Height > 1
}

func workspaceActiveTab(node autoNode) bool {
	return slices.Contains(node.States, "checked") || slices.Contains(node.States, "selected")
}

func workspaceClick(ctx context.Context, automation *automationClient, windowID int, node autoNode) error {
	if !workspaceVisible(node) {
		return fmt.Errorf("dispatch click %q: control is outside the visible window", node.Label)
	}
	x := node.Bounds.X + node.Bounds.Width/2
	y := node.Bounds.Y + node.Bounds.Height/2
	if err := automation.Input(ctx, windowID, []map[string]any{{"type": "click", "x": x, "y": y}}); err != nil {
		return fmt.Errorf("dispatch click %q: %w", node.Label, err)
	}
	return nil
}

func isWorkspaceAnchor(node autoNode, page workspacePage) bool {
	if !workspaceVisible(node) {
		return false
	}
	switch page {
	case workspaceHistory:
		return node.Role == "listItem"
	case workspaceAudit:
		// mygo exposes RoleOption as a selectable list item and keeps the
		// element key. Audit uses the stored trace ID directly.
		if node.Role != "listItem" || !slices.Contains(node.States, "selectable") {
			return false
		}
		id, ok := strings.CutPrefix(node.KeyString(), "trc_")
		return ok && len(id) == 24 && strings.Trim(id, "0123456789abcdef") == ""
	case workspaceSettings:
		return node.Role == "group" && node.Label != ""
	default:
		return false
	}
}

func isWorkspaceAnchorContainer(parent autoNode, page workspacePage) bool {
	switch page {
	case workspaceAudit:
		return parent.Role == "list" && parent.Label == page.region && workspaceVisible(parent)
	case workspaceSettings:
		return parent.Role == "region" && parent.Label == page.region
	case workspaceHistory:
		return parent.Role == "list" && (parent.Label == page.region || parent.Label == "History items")
	default:
		return false
	}
}

func workspaceAnchors(nodes []autoNode, page workspacePage) []autoNode {
	byID := make(map[string]autoNode, len(nodes))
	for _, node := range nodes {
		byID[node.ID] = node
	}
	var anchors []autoNode
	for _, node := range nodes {
		if !isWorkspaceAnchor(node, page) {
			continue
		}
		for parent := byID[node.Parent]; parent.ID != ""; parent = byID[parent.Parent] {
			if !isWorkspaceAnchorContainer(parent, page) {
				continue
			}
			if node.Bounds.Y+node.Bounds.Height > parent.Bounds.Y+2 && node.Bounds.Y < parent.Bounds.Y+parent.Bounds.Height-2 {
				anchors = append(anchors, node)
			}
			break
		}
	}
	return anchors
}

func waitWorkspace(ctx context.Context, automation *automationClient, windowID int, label string, ready func([]autoNode) bool) ([]autoNode, error) {
	waitCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for {
		nodes, err := automation.Tree(waitCtx, windowID)
		if err != nil {
			return nil, fmt.Errorf("observe %s: %w", label, err)
		}
		if ready(nodes) {
			return nodes, nil
		}
		if err := waitWorkspaceDuration(waitCtx, workspacePoll); err != nil {
			var roles []string
			for _, node := range nodes {
				if ((node.Role == "button" || node.Role == "tab") && workspaceActiveTab(node)) || node.Role == "region" || node.Role == "list" {
					roles = append(roles, node.Role+"="+node.Label)
				}
			}
			return nil, fmt.Errorf("observe %s: %w (visible workspace: %s)", label, err, strings.Join(roles, ", "))
		}
	}
}

func scrollWorkspace(ctx context.Context, automation *automationClient, window autoWindow, page workspacePage, nodes []autoNode, delta int, op *workspaceOperation) ([]autoNode, error) {
	before := workspaceAnchors(nodes, page)
	if len(before) == 0 {
		return nil, fmt.Errorf("%s has no visible scroll anchors", page.label)
	}
	anchor := before[len(before)/2]
	x := anchor.Bounds.X + anchor.Bounds.Width/2
	y := min(max(anchor.Bounds.Y+anchor.Bounds.Height/2, 128), window.Bounds.Height-40)
	op.FirstBefore, op.FirstY = before[0].ID, before[0].Bounds.Y
	if err := automation.Input(ctx, window.ID, []map[string]any{{"type": "wheel", "x": x, "y": y, "dy": delta, "precise": true}}); err != nil {
		return nil, err
	}
	beforeY := make(map[string]float64, len(before))
	for _, old := range before {
		beforeY[old.ID] = old.Bounds.Y
	}
	nodes, err := waitWorkspace(ctx, automation, window.ID, page.label+" wheel displacement", func(current []autoNode) bool {
		after := workspaceAnchors(current, page)
		if len(after) == 0 {
			return false
		}
		for _, newNode := range after {
			oldY, ok := beforeY[newNode.ID]
			if !ok {
				continue
			}
			movement := newNode.Bounds.Y - oldY
			if math.Abs(movement) > 1 && movement*float64(delta) < 0 {
				op.MovedID, op.MovedY = newNode.ID, movement
				return true
			}
		}
		return before[0].ID != after[0].ID
	})
	if err == nil {
		after := workspaceAnchors(nodes, page)
		op.FirstAfter, op.LastY = after[0].ID, after[0].Bounds.Y
	}
	return nodes, err
}

func captureWorkspace(ctx context.Context, automation *automationClient, windowID int, page workspacePage, dir, base string) (string, error) {
	nodes, err := automation.Tree(ctx, windowID)
	if err != nil {
		return "", err
	}
	button, err := workspaceNavigation(nodes, page)
	if err != nil {
		return "", err
	}
	if err := workspaceClick(ctx, automation, windowID, button); err != nil {
		return "", err
	}
	if _, err := waitWorkspace(ctx, automation, windowID, page.label+" screenshot", func(nodes []autoNode) bool {
		return len(workspaceAnchors(nodes, page)) > 0
	}); err != nil {
		return "", err
	}
	var image struct {
		PNG    []byte `json:"png"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	}
	if err := automation.call(ctx, "capture", map[string]any{"window": windowID}, &image); err != nil {
		return "", err
	}
	if len(image.PNG) == 0 || image.Width <= 0 || image.Height <= 0 {
		return "", errors.New("empty window image")
	}
	name := base + ".png"
	return name, os.WriteFile(filepath.Join(dir, name), image.PNG, 0o600)
}
