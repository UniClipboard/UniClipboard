package observability

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var (
	quickPanelInteractiveBuckets = metric.WithExplicitBucketBoundaries(
		0.005, 0.01, 0.02, 0.035, 0.05, 0.075, 0.1, 0.15, 0.2, 0.3, 0.5, 0.75, 1, 2, 5, 10,
	)
	quickPanelSessionBuckets = metric.WithExplicitBucketBoundaries(
		0.25, 0.5, 1, 2, 5, 10, 20, 30, 60, 120, 300,
	)
)

// QuickPanelSample holds a bounded, anonymous Quick Panel telemetry sample
// submitted over the local socket to unicd.
type QuickPanelSample struct {
	Event             string   `json:"event"`
	Trigger           string   `json:"trigger,omitempty"`
	Warmth            string   `json:"warmth,omitempty"`
	Action            string   `json:"action,omitempty"`
	Milestone         string   `json:"milestone,omitempty"`
	Stage             string   `json:"stage,omitempty"`
	Kind              string   `json:"kind,omitempty"`
	Result            string   `json:"result,omitempty"`
	Code              string   `json:"code,omitempty"`
	Reason            string   `json:"reason,omitempty"`
	Outcome           string   `json:"outcome,omitempty"`
	Mode              string   `json:"mode,omitempty"`
	ContentKind       string   `json:"content_kind,omitempty"`
	UsedSearch        *bool    `json:"used_search,omitempty"`
	UsedFilter        *bool    `json:"used_filter,omitempty"`
	DurationSeconds   *float64 `json:"duration_seconds,omitempty"`
	PlacementMode     string   `json:"placement_mode,omitempty"`
	PlacementFallback string   `json:"placement_fallback,omitempty"`
}

type quickPanelInstruments struct {
	openAttempts      metric.Int64Counter
	openDuration      metric.Float64Histogram
	openStageDuration metric.Float64Histogram
	openSlow          metric.Int64Counter
	actionResults     metric.Int64Counter
	actionDuration    metric.Float64Histogram
	sessions          metric.Int64Counter
	sessionDuration   metric.Float64Histogram
	searchDuration    metric.Float64Histogram
	previewDuration   metric.Float64Histogram
}

func (q *quickPanelInstruments) init(m metric.Meter) error {
	var err error
	if q.openAttempts, err = m.Int64Counter("unic.quick_panel.open.attempts", metric.WithUnit("{attempt}")); err != nil {
		return err
	}
	if q.openDuration, err = m.Float64Histogram("unic.quick_panel.open.duration", metric.WithUnit("s"), quickPanelInteractiveBuckets); err != nil {
		return err
	}
	if q.openStageDuration, err = m.Float64Histogram("unic.quick_panel.open.stage.duration", metric.WithUnit("s"), quickPanelInteractiveBuckets); err != nil {
		return err
	}
	if q.openSlow, err = m.Int64Counter("unic.quick_panel.open.slow", metric.WithUnit("{attempt}")); err != nil {
		return err
	}
	if q.actionResults, err = m.Int64Counter("unic.quick_panel.action.results", metric.WithUnit("{action}")); err != nil {
		return err
	}
	if q.actionDuration, err = m.Float64Histogram("unic.quick_panel.action.duration", metric.WithUnit("s"), quickPanelInteractiveBuckets); err != nil {
		return err
	}
	if q.sessions, err = m.Int64Counter("unic.quick_panel.sessions", metric.WithUnit("{session}")); err != nil {
		return err
	}
	if q.sessionDuration, err = m.Float64Histogram("unic.quick_panel.session.duration", metric.WithUnit("s"), quickPanelSessionBuckets); err != nil {
		return err
	}
	if q.searchDuration, err = m.Float64Histogram("unic.quick_panel.search.duration", metric.WithUnit("s"), quickPanelInteractiveBuckets); err != nil {
		return err
	}
	if q.previewDuration, err = m.Float64Histogram("unic.quick_panel.preview.duration", metric.WithUnit("s"), quickPanelInteractiveBuckets); err != nil {
		return err
	}
	return nil
}

func validQPTrigger(v string) bool {
	switch v {
	case "hotkey", "double_tap", "cli", "tray_menu", "main_window", "keep_open":
		return true
	}
	return false
}

func validQPWarmth(v string) bool {
	switch v {
	case "warm", "cold", "already_visible":
		return true
	}
	return false
}

func validQPAction(v string) bool {
	switch v {
	case "open", "toggle", "favorites":
		return true
	}
	return false
}

func validQPMilestone(v string) bool {
	switch v {
	case "first_frame", "input_ready", "history_ready":
		return true
	}
	return false
}

func validQPOpenStage(v string) bool {
	switch v {
	case "target_capture", "process_launch", "main_dispatch", "placement", "window_create", "first_frame", "focus_wait", "history_load":
		return true
	}
	return false
}

func validQPOpenResult(v string) bool {
	switch v {
	case "succeeded", "failed", "cancelled":
		return true
	}
	return false
}

func validQPCode(v string) bool {
	switch v {
	case "none", "service_unavailable", "admission_rejected", "launch_failed", "ipc_failed", "window_failed", "history_failed", "timeout", "internal":
		return true
	}
	return false
}

func validQPActionKind(v string) bool {
	switch v {
	case "paste", "plain_paste", "paste_keep_open", "copy", "plugin_action":
		return true
	}
	return false
}

func validQPActionStage(v string) bool {
	switch v {
	case "prepare", "apply", "focus_return", "total":
		return true
	}
	return false
}

func validQPActionResult(kind, result string) bool {
	switch result {
	case "failed", "cancelled":
		return true
	case "dispatched":
		return kind == "paste" || kind == "plain_paste" || kind == "paste_keep_open"
	case "succeeded":
		return kind == "copy" || kind == "plugin_action"
	}
	return false
}

func validQPReason(v string) bool {
	switch v {
	case "none", "target", "permission", "protected", "focus", "plain", "clipboard", "input", "unsupported", "busy", "timeout", "internal":
		return true
	}
	return false
}

func validQPOutcome(v string) bool {
	switch v {
	case "pasted", "copied", "plugin_action", "dismissed_escape", "dismissed_blur", "dismissed_toggle", "superseded", "failed":
		return true
	}
	return false
}

func validQPSearchMode(v string) bool {
	return v == "local_filter" || v == "remote_query"
}

func validQPContentKind(v string) bool {
	switch v {
	case "text", "image", "files", "mixed", "unknown":
		return true
	}
	return false
}

func validQPPlacementMode(v string) bool {
	switch v {
	case "", "center", "cursor", "caret":
		return true
	}
	return false
}

func validQPPlacementFallback(v string) bool {
	switch v {
	case "", "none", "caret_to_control", "caret_to_cursor", "cursor_to_center":
		return true
	}
	return false
}

// ValidateQuickPanelSample checks finite enums and non-negative numeric bounds.
func ValidateQuickPanelSample(s *QuickPanelSample) bool {
	if s == nil {
		return false
	}
	// The local debug record includes every supplied field. Validate optional
	// fields before checking the requirements for the selected event.
	if (s.Trigger != "" && !validQPTrigger(s.Trigger)) ||
		(s.Warmth != "" && !validQPWarmth(s.Warmth)) ||
		(s.Action != "" && !validQPAction(s.Action)) ||
		(s.Milestone != "" && !validQPMilestone(s.Milestone)) ||
		(s.Stage != "" && !validQPOpenStage(s.Stage) && !validQPActionStage(s.Stage)) ||
		(s.Kind != "" && !validQPActionKind(s.Kind)) ||
		(s.Result != "" && !validQPOpenResult(s.Result) && s.Result != "dispatched") ||
		(s.Code != "" && !validQPCode(s.Code)) ||
		(s.Reason != "" && !validQPReason(s.Reason)) ||
		(s.Outcome != "" && !validQPOutcome(s.Outcome)) ||
		(s.Mode != "" && !validQPSearchMode(s.Mode)) ||
		(s.ContentKind != "" && !validQPContentKind(s.ContentKind)) ||
		!validQPPlacementMode(s.PlacementMode) || !validQPPlacementFallback(s.PlacementFallback) {
		return false
	}
	if s.DurationSeconds != nil && (!validNonNegativeFloat(*s.DurationSeconds) ||
		math.Round(*s.DurationSeconds*1000) >= math.MaxInt64) {
		return false
	}
	switch s.Event {
	case "open_attempt":
		if !validQPTrigger(s.Trigger) || !validQPWarmth(s.Warmth) || !validQPAction(s.Action) || !validQPOpenResult(s.Result) {
			return false
		}
		if s.Code == "" {
			if s.Result == "failed" {
				return false
			}
			s.Code = "none"
		}
		if !validQPCode(s.Code) {
			return false
		}
		if s.Result == "failed" && s.Code == "none" {
			return false
		}
		if s.Result != "failed" && s.Code != "none" {
			return false
		}
		return true
	case "open_duration":
		return validQPMilestone(s.Milestone) && validQPTrigger(s.Trigger) && validQPWarmth(s.Warmth) && s.DurationSeconds != nil
	case "open_stage":
		return validQPOpenStage(s.Stage) && validQPWarmth(s.Warmth) && s.DurationSeconds != nil
	case "open_slow":
		return validQPOpenStage(s.Stage) && validQPWarmth(s.Warmth)
	case "action_result":
		if !validQPActionKind(s.Kind) || !validQPActionResult(s.Kind, s.Result) {
			return false
		}
		if s.Reason == "" {
			if s.Result == "failed" {
				return false
			}
			s.Reason = "none"
		}
		if !validQPReason(s.Reason) {
			return false
		}
		if s.Result == "failed" && s.Reason == "none" {
			return false
		}
		if s.Result != "failed" && s.Reason != "none" {
			return false
		}
		return true
	case "action_duration":
		return validQPActionKind(s.Kind) && validQPActionStage(s.Stage) && validQPActionResult(s.Kind, s.Result) &&
			s.DurationSeconds != nil
	case "session":
		return validQPOutcome(s.Outcome) && s.UsedSearch != nil && s.UsedFilter != nil && s.DurationSeconds != nil
	case "search":
		return validQPSearchMode(s.Mode) && validQPOpenResult(s.Result) && s.DurationSeconds != nil
	case "preview":
		return validQPContentKind(s.ContentKind) && validQPOpenResult(s.Result) && s.DurationSeconds != nil
	default:
		return false
	}
}

// RecordDesktopQuickPanelSample validates and admits a Quick Panel telemetry
// sample submitted over the local socket. It also writes a local-only DEBUG
// desktop.quick_panel log entry when local debug logging is active.
func (c *Controller) RecordDesktopQuickPanelSample(s QuickPanelSample) error {
	if !ValidateQuickPanelSample(&s) {
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return errors.New("unavailable")
		}
		c.drop(2, 2, 1)
		return errors.New("invalid_argument")
	}
	c.mu.Lock()
	expired := c.expireLevelsLocked()
	closed := c.closed
	g := c.metrics
	localDebug := !closed && c.levelLocked(0).Effective == "debug"
	if localDebug {
		c.logQuickPanelLocked(s)
	}
	c.mu.Unlock()
	if expired {
		c.changed()
	}
	if closed {
		return errors.New("unavailable")
	}
	if c.opts.CLITemporary || g == nil {
		return nil
	}
	_ = g.enqueueResource(metricRecord{quickPanel: &s})
	return nil
}

func (c *Controller) logQuickPanelLocked(s QuickPanelSample) {
	obj := map[string]any{
		"time":  time.Now().UTC().Format(time.RFC3339Nano),
		"level": "DEBUG",
		"msg":   "desktop.quick_panel",
		"event": s.Event,
	}
	if s.Trigger != "" {
		obj["trigger"] = s.Trigger
	}
	if s.Warmth != "" {
		obj["warmth"] = s.Warmth
	}
	if s.Action != "" {
		obj["action"] = s.Action
	}
	if s.Milestone != "" {
		obj["milestone"] = s.Milestone
	}
	if s.Stage != "" {
		obj["stage"] = s.Stage
	}
	if s.Kind != "" {
		obj["kind"] = s.Kind
	}
	if s.Result != "" {
		obj["result"] = s.Result
	}
	if s.Code != "" {
		obj["code"] = s.Code
	}
	if s.Reason != "" {
		obj["reason"] = s.Reason
	}
	if s.Outcome != "" {
		obj["outcome"] = s.Outcome
	}
	if s.Mode != "" {
		obj["mode"] = s.Mode
	}
	if s.ContentKind != "" {
		obj["content_kind"] = s.ContentKind
	}
	if s.UsedSearch != nil {
		obj["used_search"] = *s.UsedSearch
	}
	if s.UsedFilter != nil {
		obj["used_filter"] = *s.UsedFilter
	}
	if s.PlacementMode != "" {
		obj["placement_mode"] = s.PlacementMode
	}
	if s.PlacementFallback != "" {
		obj["placement_fallback"] = s.PlacementFallback
	}
	if s.DurationSeconds != nil {
		obj["duration_ms"] = int64(math.Round(*s.DurationSeconds * 1000))
	}
	encoded, err := json.Marshal(obj)
	if err == nil {
		c.enqueueLocalLogLocked(append(encoded, '\n'))
	}
}

func (g *generation) recordQuickPanel(s QuickPanelSample) {
	ctx := context.Background()
	switch s.Event {
	case "open_attempt":
		g.inst.quickPanel.openAttempts.Add(ctx, 1, metric.WithAttributes(
			attribute.String("trigger", s.Trigger),
			attribute.String("warmth", s.Warmth),
			attribute.String("action", s.Action),
			attribute.String("result", s.Result),
			attribute.String("code", s.Code),
		))
	case "open_duration":
		g.inst.quickPanel.openDuration.Record(ctx, *s.DurationSeconds, metric.WithAttributes(
			attribute.String("milestone", s.Milestone),
			attribute.String("trigger", s.Trigger),
			attribute.String("warmth", s.Warmth),
		))
	case "open_stage":
		g.inst.quickPanel.openStageDuration.Record(ctx, *s.DurationSeconds, metric.WithAttributes(
			attribute.String("stage", s.Stage),
			attribute.String("warmth", s.Warmth),
		))
	case "open_slow":
		g.inst.quickPanel.openSlow.Add(ctx, 1, metric.WithAttributes(
			attribute.String("stage", s.Stage),
			attribute.String("warmth", s.Warmth),
		))
	case "action_result":
		g.inst.quickPanel.actionResults.Add(ctx, 1, metric.WithAttributes(
			attribute.String("kind", s.Kind),
			attribute.String("result", s.Result),
			attribute.String("reason", s.Reason),
		))
	case "action_duration":
		g.inst.quickPanel.actionDuration.Record(ctx, *s.DurationSeconds, metric.WithAttributes(
			attribute.String("kind", s.Kind),
			attribute.String("stage", s.Stage),
			attribute.String("result", s.Result),
		))
	case "session":
		g.inst.quickPanel.sessions.Add(ctx, 1, metric.WithAttributes(
			attribute.String("outcome", s.Outcome),
			attribute.Bool("used_search", *s.UsedSearch),
			attribute.Bool("used_filter", *s.UsedFilter),
		))
		g.inst.quickPanel.sessionDuration.Record(ctx, *s.DurationSeconds, metric.WithAttributes(
			attribute.String("outcome", s.Outcome),
		))
	case "search":
		g.inst.quickPanel.searchDuration.Record(ctx, *s.DurationSeconds, metric.WithAttributes(
			attribute.String("mode", s.Mode),
			attribute.String("result", s.Result),
		))
	case "preview":
		g.inst.quickPanel.previewDuration.Record(ctx, *s.DurationSeconds, metric.WithAttributes(
			attribute.String("content_kind", s.ContentKind),
			attribute.String("result", s.Result),
		))
	}
}
