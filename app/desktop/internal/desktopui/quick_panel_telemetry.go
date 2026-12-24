package desktopui

import (
	"sync"
	"time"

	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/internal/observability"
)

// OpenTelemetryMeta carries cross-process monotonic timing and trigger context
// from the activator (tray, GUI, or --quick-panel CLI) to ProcessPanel.
type OpenTelemetryMeta struct {
	Trigger         string
	Warmth          string
	Action          string
	PreIPCNs        int64
	TargetCaptureNs int64
	ProcessLaunchNs int64
	IPCReceivedAt   time.Time
}

type qpTelemetry struct {
	mu   sync.Mutex
	emit func(observability.QuickPanelSample)

	trigger string
	warmth  string
	action  string
	preIPC  time.Duration

	ipcRecvAt      time.Time
	windowShownAt  time.Time
	firstFrameAt   time.Time
	historyStartAt time.Time
	sessionStartAt time.Time

	activeStage      string
	firstFrameDone   bool
	inputReadyDone   bool
	historyReadyDone bool
	openFinished     bool
	slowFired        bool
	slowTimer        *time.Timer

	sessionOutcome string
	usedSearch     bool
	usedFilter     bool
	sessionClosed  bool

	searchActive  bool
	searchMode    string
	searchStartAt time.Time

	previewID      string
	previewKind    string
	previewStartAt time.Time
}

func newQPTelemetry(emit func(observability.QuickPanelSample), meta OpenTelemetryMeta) *qpTelemetry {
	if emit == nil {
		return nil
	}
	now := time.Now()
	trigger := meta.Trigger
	if trigger == "" {
		trigger = "hotkey"
	}
	warmth := meta.Warmth
	if warmth == "" {
		warmth = "warm"
	}
	action := meta.Action
	if action == "" {
		action = "open"
	}
	recvAt := meta.IPCReceivedAt
	if recvAt.IsZero() {
		recvAt = now
	}
	preIPC := time.Duration(max(int64(0), meta.PreIPCNs))
	t := &qpTelemetry{
		emit:           emit,
		trigger:        trigger,
		warmth:         warmth,
		action:         action,
		preIPC:         preIPC,
		ipcRecvAt:      recvAt,
		sessionStartAt: now,
		activeStage:    "main_dispatch",
	}
	if meta.TargetCaptureNs > 0 {
		sec := time.Duration(meta.TargetCaptureNs).Seconds()
		emit(observability.QuickPanelSample{
			Event:           "open_stage",
			Stage:           "target_capture",
			Warmth:          warmth,
			DurationSeconds: &sec,
		})
	}
	if warmth == "cold" && meta.ProcessLaunchNs > 0 {
		sec := time.Duration(meta.ProcessLaunchNs).Seconds()
		emit(observability.QuickPanelSample{
			Event:           "open_stage",
			Stage:           "process_launch",
			Warmth:          warmth,
			DurationSeconds: &sec,
		})
	}
	if !meta.IPCReceivedAt.IsZero() {
		sec := now.Sub(meta.IPCReceivedAt).Seconds()
		if sec < 0 {
			sec = 0
		}
		emit(observability.QuickPanelSample{
			Event:           "open_stage",
			Stage:           "main_dispatch",
			Warmth:          warmth,
			DurationSeconds: &sec,
		})
	}
	t.slowTimer = time.AfterFunc(time.Second, t.onSlowTimeout)
	return t
}

func (t *qpTelemetry) onSlowTimeout() {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.openFinished || t.slowFired {
		t.mu.Unlock()
		return
	}
	t.slowFired = true
	stage := t.activeStage
	warmth := t.warmth
	emit := t.emit
	t.mu.Unlock()
	if stage == "" {
		stage = "first_frame"
	}
	emit(observability.QuickPanelSample{
		Event:  "open_slow",
		Stage:  stage,
		Warmth: warmth,
	})
}

func (t *qpTelemetry) stitchedSeconds(now time.Time) float64 {
	d := t.preIPC + now.Sub(t.ipcRecvAt)
	if d < 0 {
		d = 0
	}
	return d.Seconds()
}

func (t *qpTelemetry) recordPlacement(dur time.Duration, mode string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.activeStage = "window_create"
	warmth := t.warmth
	emit := t.emit
	t.mu.Unlock()
	sec := max(0.0, dur.Seconds())
	emit(observability.QuickPanelSample{
		Event:           "open_stage",
		Stage:           "placement",
		Warmth:          warmth,
		PlacementMode:   mode,
		DurationSeconds: &sec,
	})
}

func (t *qpTelemetry) markHistoryLoadStart() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.historyStartAt = time.Now()
	t.mu.Unlock()
}

func (t *qpTelemetry) recordWindowCreate(dur time.Duration) {
	if t == nil {
		return
	}
	now := time.Now()
	t.mu.Lock()
	t.windowShownAt = now
	t.activeStage = "first_frame"
	warmth := t.warmth
	emit := t.emit
	t.mu.Unlock()
	sec := max(0.0, dur.Seconds())
	emit(observability.QuickPanelSample{
		Event:           "open_stage",
		Stage:           "window_create",
		Warmth:          warmth,
		DurationSeconds: &sec,
	})
}

func (t *qpTelemetry) onFrame(focused, hasSearch, hasFilter bool) {
	if t == nil {
		return
	}
	now := time.Now()
	var samples []observability.QuickPanelSample
	t.mu.Lock()
	if hasSearch {
		t.usedSearch = true
	}
	if hasFilter {
		t.usedFilter = true
	}
	if !t.firstFrameDone {
		t.firstFrameDone = true
		t.firstFrameAt = now
		if !t.windowShownAt.IsZero() {
			ffSec := max(0.0, now.Sub(t.windowShownAt).Seconds())
			samples = append(samples, observability.QuickPanelSample{
				Event:           "open_stage",
				Stage:           "first_frame",
				Warmth:          t.warmth,
				DurationSeconds: &ffSec,
			})
		}
		totalSec := t.stitchedSeconds(now)
		samples = append(samples, observability.QuickPanelSample{
			Event:           "open_duration",
			Milestone:       "first_frame",
			Trigger:         t.trigger,
			Warmth:          t.warmth,
			DurationSeconds: &totalSec,
		})
		if !focused {
			t.activeStage = "focus_wait"
		}
	}
	if t.firstFrameDone && !t.inputReadyDone && focused {
		t.inputReadyDone = true
		fwSec := max(0.0, now.Sub(t.firstFrameAt).Seconds())
		samples = append(samples, observability.QuickPanelSample{
			Event:           "open_stage",
			Stage:           "focus_wait",
			Warmth:          t.warmth,
			DurationSeconds: &fwSec,
		})
		totalSec := t.stitchedSeconds(now)
		samples = append(samples, observability.QuickPanelSample{
			Event:           "open_duration",
			Milestone:       "input_ready",
			Trigger:         t.trigger,
			Warmth:          t.warmth,
			DurationSeconds: &totalSec,
		})
		if !t.historyReadyDone {
			t.activeStage = "history_load"
		} else {
			samples = t.finishOpenLocked(samples, "succeeded", "none")
		}
	}
	emit := t.emit
	t.mu.Unlock()
	for _, s := range samples {
		emit(s)
	}
}

func (t *qpTelemetry) onHistoryReady(failed bool) {
	if t == nil {
		return
	}
	now := time.Now()
	var samples []observability.QuickPanelSample
	t.mu.Lock()
	if t.historyReadyDone {
		t.mu.Unlock()
		return
	}
	t.historyReadyDone = true
	if !t.historyStartAt.IsZero() {
		hSec := max(0.0, now.Sub(t.historyStartAt).Seconds())
		samples = append(samples, observability.QuickPanelSample{
			Event:           "open_stage",
			Stage:           "history_load",
			Warmth:          t.warmth,
			DurationSeconds: &hSec,
		})
	}
	if !failed {
		totalSec := t.stitchedSeconds(now)
		samples = append(samples, observability.QuickPanelSample{
			Event:           "open_duration",
			Milestone:       "history_ready",
			Trigger:         t.trigger,
			Warmth:          t.warmth,
			DurationSeconds: &totalSec,
		})
	}
	if failed {
		samples = t.finishOpenLocked(samples, "failed", "history_failed")
	} else if t.inputReadyDone {
		samples = t.finishOpenLocked(samples, "succeeded", "none")
	}
	emit := t.emit
	t.mu.Unlock()
	for _, s := range samples {
		emit(s)
	}
}

func (t *qpTelemetry) finishOpenLocked(samples []observability.QuickPanelSample, result, code string) []observability.QuickPanelSample {
	if t.openFinished {
		return samples
	}
	t.openFinished = true
	if t.slowTimer != nil {
		t.slowTimer.Stop()
		t.slowTimer = nil
	}
	return append(samples, observability.QuickPanelSample{
		Event:   "open_attempt",
		Trigger: t.trigger,
		Warmth:  t.warmth,
		Action:  t.action,
		Result:  result,
		Code:    code,
	})
}

func (t *qpTelemetry) onSearchStart(mode string) {
	if t == nil {
		return
	}
	now := time.Now()
	var cancelled *observability.QuickPanelSample
	t.mu.Lock()
	if t.searchActive {
		sec := max(0.0, now.Sub(t.searchStartAt).Seconds())
		cancelled = &observability.QuickPanelSample{
			Event:           "search",
			Mode:            t.searchMode,
			Result:          "cancelled",
			DurationSeconds: &sec,
		}
	}
	t.searchActive = true
	t.searchMode = mode
	t.searchStartAt = now
	emit := t.emit
	t.mu.Unlock()
	if cancelled != nil {
		emit(*cancelled)
	}
}

func (t *qpTelemetry) onSearchEnd(result string) {
	if t == nil {
		return
	}
	now := time.Now()
	t.mu.Lock()
	if !t.searchActive {
		t.mu.Unlock()
		return
	}
	t.searchActive = false
	mode := t.searchMode
	sec := max(0.0, now.Sub(t.searchStartAt).Seconds())
	emit := t.emit
	t.mu.Unlock()
	emit(observability.QuickPanelSample{
		Event:           "search",
		Mode:            mode,
		Result:          result,
		DurationSeconds: &sec,
	})
}

func (t *qpTelemetry) onPreviewStart(id string, kind panelmodel.Kind) {
	if t == nil || id == "" {
		return
	}
	now := time.Now()
	t.mu.Lock()
	t.previewID = id
	t.previewKind = mapQPContentKind(kind)
	t.previewStartAt = now
	t.mu.Unlock()
}

func (t *qpTelemetry) onPreviewReady(id string) {
	if t == nil || id == "" {
		return
	}
	now := time.Now()
	t.mu.Lock()
	if t.previewID != id || t.previewStartAt.IsZero() {
		t.mu.Unlock()
		return
	}
	kind := t.previewKind
	sec := max(0.0, now.Sub(t.previewStartAt).Seconds())
	t.previewID = ""
	t.previewStartAt = time.Time{}
	emit := t.emit
	t.mu.Unlock()
	emit(observability.QuickPanelSample{
		Event:           "preview",
		ContentKind:     kind,
		Result:          "succeeded",
		DurationSeconds: &sec,
	})
}

func (t *qpTelemetry) setOutcome(outcome string) {
	if t == nil || outcome == "" {
		return
	}
	t.mu.Lock()
	if t.sessionOutcome == "" || outcome == "pasted" || outcome == "copied" || outcome == "plugin_action" {
		t.sessionOutcome = outcome
	}
	t.mu.Unlock()
}

func (t *qpTelemetry) closeSession(defaultOutcome string) {
	if t == nil {
		return
	}
	now := time.Now()
	var samples []observability.QuickPanelSample
	t.mu.Lock()
	if t.sessionClosed {
		t.mu.Unlock()
		return
	}
	t.sessionClosed = true
	samples = t.finishOpenLocked(samples, "cancelled", "none")
	if t.searchActive {
		t.searchActive = false
		sec := max(0.0, now.Sub(t.searchStartAt).Seconds())
		samples = append(samples, observability.QuickPanelSample{
			Event:           "search",
			Mode:            t.searchMode,
			Result:          "cancelled",
			DurationSeconds: &sec,
		})
	}
	outcome := t.sessionOutcome
	if outcome == "" {
		outcome = defaultOutcome
	}
	if outcome == "" {
		outcome = "dismissed_escape"
	}
	usedSearch := t.usedSearch
	usedFilter := t.usedFilter
	durSec := max(0.0, now.Sub(t.sessionStartAt).Seconds())
	samples = append(samples, observability.QuickPanelSample{
		Event:           "session",
		Outcome:         outcome,
		UsedSearch:      &usedSearch,
		UsedFilter:      &usedFilter,
		DurationSeconds: &durSec,
	})
	emit := t.emit
	t.mu.Unlock()
	for _, s := range samples {
		emit(s)
	}
}

func mapQPContentKind(kind panelmodel.Kind) string {
	switch kind {
	case panelmodel.Text, panelmodel.RichText, panelmodel.Code, panelmodel.Link:
		return "text"
	case panelmodel.Image:
		return "image"
	case panelmodel.File, panelmodel.Folder:
		return "files"
	default:
		return "unknown"
	}
}
