package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

type previewPlan struct {
	Source            string         `json:"source"`
	Model             string         `json:"model"`
	Coverage          string         `json:"coverage,omitempty"`
	UnsupportedReason string         `json:"unsupportedReason,omitempty"`
	ChangedFiles      []string       `json:"changedFiles"`
	Summary           string         `json:"summary"`
	ImpactedAreas     []impactedArea `json:"impactedAreas"`
	ReviewHints       []string       `json:"reviewHints"`
	Scenarios         []planScenario `json:"scenarios"`
}

type impactedArea struct {
	Surface string `json:"surface"`
	Reason  string `json:"reason"`
}

type planScenario struct {
	ID     string     `json:"id"`
	Title  string     `json:"title"`
	Page   string     `json:"page"`
	Theme  string     `json:"theme"`
	Width  int        `json:"width"`
	Height int        `json:"height"`
	Steps  []planStep `json:"steps"`
}

type planStep struct {
	Action  string `json:"action"`
	NodeID  string `json:"nodeId,omitempty"`
	Role    string `json:"role,omitempty"`
	Label   string `json:"label,omitempty"`
	Text    string `json:"text,omitempty"`
	Key     string `json:"key,omitempty"`
	Name    string `json:"name,omitempty"`
	MS      int    `json:"ms,omitempty"`
	Caption string `json:"caption,omitempty"`
}

type manifestOutput struct {
	GeneratedAt       string            `json:"generatedAt"`
	Source            string            `json:"source"`
	Model             string            `json:"model"`
	Coverage          string            `json:"coverage,omitempty"`
	UnsupportedReason string            `json:"unsupportedReason,omitempty"`
	Summary           string            `json:"summary"`
	ChangedFiles      []string          `json:"changedFiles"`
	ImpactedAreas     []impactedArea    `json:"impactedAreas"`
	ReviewHints       []string          `json:"reviewHints"`
	Scenarios         []scenarioReceipt `json:"scenarios"`
}

type scenarioReceipt struct {
	ID          string              `json:"id"`
	Title       string              `json:"title"`
	Page        string              `json:"page"`
	Theme       string              `json:"theme"`
	Width       int                 `json:"width"`
	Height      int                 `json:"height"`
	PixelScale  float64             `json:"pixelScale"`
	DurationSec float64             `json:"durationSec"`
	MP4         string              `json:"mp4"`
	GIF         string              `json:"gif"`
	Screenshots []screenshotReceipt `json:"screenshots"`
	Steps       []stepReceipt       `json:"steps"`
	Warnings    []string            `json:"warnings,omitempty"`
}

type screenshotReceipt struct {
	File    string `json:"file"`
	Name    string `json:"name"`
	Caption string `json:"caption"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
}

type stepReceipt struct {
	Action  string `json:"action"`
	Caption string `json:"caption"`
	Target  string `json:"target,omitempty"`
	Status  string `json:"status"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "recorder: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	demoBin := flag.String("demo-bin", "", "path to unic-desktop-demo built with -tags ui_preview")
	seedPath := flag.String("seed", "", "path to seed.json")
	planPath := flag.String("plan", "", "path to plan.json")
	outDir := flag.String("out", ".build/ui-preview/out", "output directory (or output JSON path with -dump-tree)")
	fps := flag.Int("fps", 24, "output MP4 frames per second")
	captureMs := flag.Int("capture-ms", 100, "window capture polling interval in ms")
	dumpTree := flag.Bool("dump-tree", false, "dump live accessibility tree JSON for all visible windows and exit")
	dumpAfter := flag.String("dump-tree-after", "", "optional JSON file of preliminary steps to execute before dumping the live tree")
	page := flag.String("page", "history", "page to inspect in -dump-tree mode")
	theme := flag.String("theme", "light", "theme to inspect in -dump-tree mode")
	width := flag.Int("width", 1100, "window width in -dump-tree mode")
	height := flag.Int("height", 720, "window height in -dump-tree mode")
	flag.Parse()

	if *demoBin == "" {
		return errors.New("-demo-bin is required")
	}
	if *dumpTree {
		return runDumpTree(*demoBin, *seedPath, *outDir, *dumpAfter, planScenario{
			ID: "dump-tree", Page: *page, Theme: *theme, Width: *width, Height: *height,
		})
	}
	if *planPath == "" {
		return errors.New("-plan is required unless -dump-tree is set")
	}
	rawPlan, err := os.ReadFile(*planPath)
	if err != nil {
		return fmt.Errorf("read plan: %w", err)
	}
	var plan previewPlan
	if err := json.Unmarshal(rawPlan, &plan); err != nil {
		return fmt.Errorf("parse plan: %w", err)
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return fmt.Errorf("mkdir out: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	manifest := manifestOutput{
		GeneratedAt:       time.Now().UTC().Format(time.RFC3339),
		Source:            plan.Source,
		Model:             plan.Model,
		Coverage:          plan.Coverage,
		UnsupportedReason: plan.UnsupportedReason,
		Summary:           plan.Summary,
		ChangedFiles:      plan.ChangedFiles,
		ImpactedAreas:     plan.ImpactedAreas,
		ReviewHints:       plan.ReviewHints,
	}

	for _, sc := range plan.Scenarios {
		fmt.Printf("[recorder] running scenario %q (%s / %s)\n", sc.ID, sc.Page, sc.Theme)
		receipt, err := runScenario(ctx, *demoBin, *seedPath, *outDir, sc, *fps, time.Duration(*captureMs)*time.Millisecond)
		if err != nil {
			return fmt.Errorf("scenario %q: %w", sc.ID, err)
		}
		manifest.Scenarios = append(manifest.Scenarios, receipt)
	}

	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	manifestFile := filepath.Join(*outDir, "manifest.json")
	if err := os.WriteFile(manifestFile, append(rawManifest, '\n'), 0o644); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}
	fmt.Printf("[recorder] wrote manifest to %s\n", manifestFile)
	return nil
}

type scenarioRunner struct {
	ctx        context.Context
	client     *autoClient
	track      *cursorTrack
	started    time.Time
	outDir     string
	sc         planScenario
	dark       bool
	receipt    *scenarioReceipt
	capLoop    *captureLoop
	winOffsets map[int]pointF
}

func runScenario(ctx context.Context, demoBin, seedPath, outDir string, sc planScenario, fps int, captureInterval time.Duration) (scenarioReceipt, error) {
	receipt := scenarioReceipt{
		ID:     sc.ID,
		Title:  sc.Title,
		Page:   sc.Page,
		Theme:  sc.Theme,
		Width:  sc.Width,
		Height: sc.Height,
	}
	tmpDir, err := os.MkdirTemp("", "unic-ui-preview-*")
	if err != nil {
		return receipt, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	sockPath := filepath.Join(tmpDir, "automation.sock")
	cmd, err := startDemoProcess(ctx, demoBin, seedPath, sockPath, sc)
	if err != nil {
		return receipt, err
	}
	defer stopDemoProcess(cmd)

	client := &autoClient{endpoint: sockPath}
	if err := client.waitWindow(ctx, 25*time.Second); err != nil {
		return receipt, err
	}
	client.idle(ctx, 2000)

	dark := sc.Theme == "dark"
	firstCap, err := client.captureComposite(ctx, dark, sc.Width)
	if err != nil {
		return receipt, fmt.Errorf("initial capture: %w", err)
	}
	receipt.PixelScale = firstCap.Scale

	started := time.Now()
	track := &cursorTrack{}
	track.initAt(float64(sc.Width)*0.52, float64(sc.Height)*0.48)

	capLoop := startCaptureLoop(ctx, client, dark, sc.Width, started, captureInterval, rawFrame{At: 0, Img: firstCap.Img}, firstCap.WinOffsets)
	runner := &scenarioRunner{
		ctx:        ctx,
		client:     client,
		track:      track,
		started:    started,
		outDir:     outDir,
		sc:         sc,
		dark:       dark,
		receipt:    &receipt,
		capLoop:    capLoop,
		winOffsets: firstCap.WinOffsets,
	}
	for idx, step := range sc.Steps {
		sr, stepErr := runner.executeStep(idx, step)
		if stepErr != nil {
			capLoop.stop()
			return receipt, stepErr
		}
		receipt.Steps = append(receipt.Steps, sr)
	}

	if finalCap, capErr := client.captureComposite(ctx, dark, sc.Width); capErr == nil {
		capLoop.appendFrame(rawFrame{At: time.Since(started).Seconds(), Img: finalCap.Img}, finalCap.WinOffsets)
	}
	snapshot := capLoop.stop()
	_ = client.sendKey(ctx, client.windowID, "CmdOrCtrl+Q")

	mp4Name := sc.ID + ".mp4"
	gifName := sc.ID + ".gif"
	dur, err := encodeRecording(ctx, snapshot, track, firstCap.Scale, fps, dark, filepath.Join(outDir, mp4Name), filepath.Join(outDir, gifName))
	if err != nil {
		return receipt, err
	}
	ensureFallbackScreenshot(&receipt, outDir, sc.ID, snapshot)
	receipt.DurationSec = dur
	receipt.MP4 = mp4Name
	receipt.GIF = gifName
	return receipt, nil
}

func startDemoProcess(ctx context.Context, demoBin, seedPath, sockPath string, sc planScenario) (*exec.Cmd, error) {
	args := []string{
		"-page", sc.Page,
		"-theme", sc.Theme,
		"-width", strconv.Itoa(sc.Width),
		"-height", strconv.Itoa(sc.Height),
	}
	if seedPath != "" {
		args = append(args, "-seed", seedPath)
	}
	cmd := exec.CommandContext(ctx, demoBin, args...)
	cmd.Env = append(os.Environ(), "MYGO_AUTOMATION="+sockPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start demo: %w", err)
	}
	return cmd, nil
}

func stopDemoProcess(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
}

type captureLoop struct {
	mu      sync.Mutex
	frames  []rawFrame
	offsets map[int]pointF
	stopCh  chan struct{}
	doneCh  chan struct{}
	stopped bool
}

func startCaptureLoop(ctx context.Context, client *autoClient, dark bool, fallbackW int, started time.Time, interval time.Duration, initial rawFrame, initialOffsets map[int]pointF) *captureLoop {
	cl := &captureLoop{
		frames:  []rawFrame{initial},
		offsets: initialOffsets,
		stopCh:  make(chan struct{}),
		doneCh:  make(chan struct{}),
	}
	go func() {
		defer close(cl.doneCh)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-cl.stopCh:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				capRes, err := client.captureComposite(ctx, dark, fallbackW)
				if err == nil {
					cl.appendFrame(rawFrame{At: time.Since(started).Seconds(), Img: capRes.Img}, capRes.WinOffsets)
				}
			}
		}
	}()
	return cl
}

func (cl *captureLoop) appendFrame(f rawFrame, offsets map[int]pointF) {
	cl.mu.Lock()
	cl.frames = append(cl.frames, f)
	if len(offsets) > 0 {
		cl.offsets = offsets
	}
	cl.mu.Unlock()
}

func (cl *captureLoop) windowOffset(windowID int) pointF {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	if off, ok := cl.offsets[windowID]; ok {
		return off
	}
	return pointF{}
}

func (cl *captureLoop) stop() []rawFrame {
	if !cl.stopped {
		cl.stopped = true
		close(cl.stopCh)
		<-cl.doneCh
	}
	cl.mu.Lock()
	defer cl.mu.Unlock()
	return append([]rawFrame(nil), cl.frames...)
}

func (r *scenarioRunner) executeStep(idx int, step planStep) (stepReceipt, error) {
	sr := stepReceipt{Action: step.Action, Caption: step.Caption}
	switch step.Action {
	case "observe":
		ms := step.MS
		if ms <= 0 {
			ms = 700
		}
		time.Sleep(time.Duration(ms) * time.Millisecond)
		sr.Status = "ok"
		return sr, nil
	case "screenshot":
		return r.stepScreenshot(idx, step, sr)
	case "key":
		return r.stepKey(step, sr), nil
	case "visible", "absent":
		return r.stepCheckVisibility(step, sr)
	case "hover", "click", "type":
		return r.stepPointerAction(step, sr), nil
	default:
		sr.Status = "skipped"
		return sr, nil
	}
}

func (r *scenarioRunner) stepCheckVisibility(step planStep, sr stepReceipt) (stepReceipt, error) {
	nodes, _, err := r.client.allTrees(r.ctx)
	if err != nil {
		return sr, fmt.Errorf("read accessibility tree for %q: %w", step.Label, err)
	}
	_, visible := matchNode(nodes, step.NodeID, step.Role, step.Label)
	if visible != (step.Action == "visible") {
		return sr, fmt.Errorf("expected %q to be %s", step.Label, step.Action)
	}
	sr.Target = step.Label
	sr.Status = "ok"
	return sr, nil
}

func (r *scenarioRunner) stepScreenshot(idx int, step planStep, sr stepReceipt) (stepReceipt, error) {
	r.client.idle(r.ctx, 800)
	capRes, err := r.client.captureComposite(r.ctx, r.dark, r.sc.Width)
	if err != nil {
		sr.Status = "warn"
		r.receipt.Warnings = append(r.receipt.Warnings, fmt.Sprintf("screenshot %q failed: %v", step.Name, err))
		return sr, nil
	}
	shotName := step.Name
	if shotName == "" {
		shotName = fmt.Sprintf("step-%02d", idx+1)
	}
	fileName := fmt.Sprintf("%s-%02d-%s.png", r.sc.ID, len(r.receipt.Screenshots)+1, shotName)
	var buf bytes.Buffer
	if err := png.Encode(&buf, capRes.Img); err != nil {
		return sr, err
	}
	if err := os.WriteFile(filepath.Join(r.outDir, fileName), buf.Bytes(), 0o644); err != nil {
		return sr, err
	}
	b := capRes.Img.Bounds()
	r.receipt.Screenshots = append(r.receipt.Screenshots, screenshotReceipt{
		File:    fileName,
		Name:    shotName,
		Caption: step.Caption,
		Width:   b.Dx(),
		Height:  b.Dy(),
	})
	sr.Target = fileName
	sr.Status = "ok"
	return sr, nil
}

func (r *scenarioRunner) stepKey(step planStep, sr stepReceipt) stepReceipt {
	if err := r.client.sendKey(r.ctx, r.client.windowID, step.Key); err != nil {
		sr.Status = "warn"
		r.receipt.Warnings = append(r.receipt.Warnings, fmt.Sprintf("key %q failed: %v", step.Key, err))
		return sr
	}
	r.client.idle(r.ctx, 800)
	time.Sleep(320 * time.Millisecond)
	sr.Target = step.Key
	sr.Status = "ok"
	return sr
}

func (r *scenarioRunner) stepPointerAction(step planStep, sr stepReceipt) stepReceipt {
	nodes, _, err := r.client.allTrees(r.ctx)
	if err != nil {
		sr.Status = "warn"
		r.receipt.Warnings = append(r.receipt.Warnings, fmt.Sprintf("tree lookup failed: %v", err))
		return sr
	}
	node, ok := matchNode(nodes, step.NodeID, step.Role, step.Label)
	if !ok {
		sr.Status = "failed"
		r.receipt.Warnings = append(r.receipt.Warnings, fmt.Sprintf("element not found: id=%q role=%q label=%q", step.NodeID, step.Role, step.Label))
		return sr
	}
	winID := node.WindowID
	if winID == 0 {
		winID = r.client.windowID
	}
	r.client.scrollIntoView(r.ctx, winID, node.ID)
	localX := node.Bounds.X + node.Bounds.Width/2
	localY := node.Bounds.Y + node.Bounds.Height/2
	off := r.capLoop.windowOffset(winID)
	canvasX, canvasY := off.x+localX, off.y+localY

	const moveDur = 0.36
	r.track.moveTo(canvasX, canvasY, time.Since(r.started).Seconds(), moveDur)
	time.Sleep(time.Duration(moveDur * float64(time.Second)))

	switch step.Action {
	case "click":
		r.track.clickAt(canvasX, canvasY, time.Since(r.started).Seconds())
		if err := r.client.clickAt(r.ctx, winID, localX, localY); err != nil {
			sr.Status = "warn"
			r.receipt.Warnings = append(r.receipt.Warnings, fmt.Sprintf("click %q failed: %v", node.Label, err))
			return sr
		}
		r.client.idle(r.ctx, 1000)
		time.Sleep(360 * time.Millisecond)
		sr.Target = node.Label
		sr.Status = "ok"
	case "type":
		r.track.clickAt(canvasX, canvasY, time.Since(r.started).Seconds())
		_ = r.client.clickAt(r.ctx, winID, localX, localY)
		if err := r.client.setValue(r.ctx, winID, node.ID, step.Text); err != nil {
			sr.Status = "warn"
			r.receipt.Warnings = append(r.receipt.Warnings, fmt.Sprintf("type %q failed: %v", node.Label, err))
			return sr
		}
		r.client.idle(r.ctx, 1000)
		time.Sleep(450 * time.Millisecond)
		sr.Target = fmt.Sprintf("%s=%q", node.Label, step.Text)
		sr.Status = "ok"
	default:
		time.Sleep(280 * time.Millisecond)
		sr.Target = node.Label
		sr.Status = "ok"
	}
	return sr
}

func ensureFallbackScreenshot(receipt *scenarioReceipt, outDir, scenarioID string, snapshot []rawFrame) {
	if len(receipt.Screenshots) > 0 || len(snapshot) == 0 {
		return
	}
	fallbackName := scenarioID + "-01-final.png"
	f, err := os.Create(filepath.Join(outDir, fallbackName))
	if err != nil {
		return
	}
	_ = png.Encode(f, snapshot[len(snapshot)-1].Img)
	_ = f.Close()
	b := snapshot[len(snapshot)-1].Img.Bounds()
	receipt.Screenshots = append(receipt.Screenshots, screenshotReceipt{
		File: fallbackName, Name: "final", Caption: "最终界面状态", Width: b.Dx(), Height: b.Dy(),
	})
}

func runDumpTree(demoBin, seedPath, outPath, preStepsPath string, sc planScenario) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	tmpDir, err := os.MkdirTemp("", "unic-ui-tree-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	sockPath := filepath.Join(tmpDir, "automation.sock")
	cmd, err := startDemoProcess(ctx, demoBin, seedPath, sockPath, sc)
	if err != nil {
		return err
	}
	defer stopDemoProcess(cmd)

	client := &autoClient{endpoint: sockPath}
	if err := client.waitWindow(ctx, 25*time.Second); err != nil {
		return err
	}
	client.idle(ctx, 2000)

	if preStepsPath != "" {
		if err := executePreDumpSteps(ctx, client, preStepsPath); err != nil {
			return err
		}
	}

	nodes, ws, err := client.allTrees(ctx)
	if err != nil {
		return fmt.Errorf("dump tree: %w", err)
	}
	_ = client.sendKey(ctx, client.windowID, "CmdOrCtrl+Q")

	visible := make([]autoNode, 0, len(nodes))
	for _, n := range nodes {
		if hasValidBounds(n) && n.Label != "" {
			visible = append(visible, n)
		}
	}
	payload, err := json.MarshalIndent(map[string]any{
		"page":    sc.Page,
		"theme":   sc.Theme,
		"width":   sc.Width,
		"height":  sc.Height,
		"windows": ws,
		"nodes":   visible,
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(outPath, append(payload, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("[recorder] dumped %d visible labeled nodes across %d window(s) (%s/%s) to %s\n", len(visible), len(ws), sc.Page, sc.Theme, outPath)
	return nil
}

func executePreDumpSteps(ctx context.Context, client *autoClient, stepsPath string) error {
	raw, err := os.ReadFile(stepsPath)
	if err != nil {
		return fmt.Errorf("read pre-steps: %w", err)
	}
	var steps []planStep
	if err := json.Unmarshal(raw, &steps); err != nil {
		return fmt.Errorf("parse pre-steps: %w", err)
	}
	for _, step := range steps {
		switch step.Action {
		case "observe":
			time.Sleep(150 * time.Millisecond)
		case "key":
			_ = client.sendKey(ctx, client.windowID, step.Key)
			client.idle(ctx, 800)
		case "click", "type":
			nodes, _, err := client.allTrees(ctx)
			if err != nil {
				continue
			}
			node, ok := matchNode(nodes, step.NodeID, step.Role, step.Label)
			if !ok {
				continue
			}
			winID := node.WindowID
			if winID == 0 {
				winID = client.windowID
			}
			client.scrollIntoView(ctx, winID, node.ID)
			lx := node.Bounds.X + node.Bounds.Width/2
			ly := node.Bounds.Y + node.Bounds.Height/2
			_ = client.clickAt(ctx, winID, lx, ly)
			if step.Action == "type" {
				_ = client.setValue(ctx, winID, node.ID, step.Text)
			}
			client.idle(ctx, 1000)
			time.Sleep(200 * time.Millisecond)
		}
	}
	return nil
}
