//go:build !unic_client

package observability

import (
	"encoding/json"
	"log/slog"
	"strconv"
	"time"
)

// LocalEnabled lets local-only producers avoid diagnostic work when only
// the remote sink accepts the level. Recheck at enqueue after overrides.
func (h *handler) LocalEnabled(level slog.Level) bool {
	c := h.c
	c.mu.Lock()
	expired := c.expireLevelsLocked()
	local, _ := Level(c.levelLocked(0).Effective)
	enabled := !c.closed && level >= local
	c.mu.Unlock()
	if expired {
		c.changed()
	}
	return enabled
}

type historyLog struct {
	Time     string `json:"time"`
	Level    string `json:"level"`
	Message  string `json:"msg"`
	Decision string `json:"decision,omitempty"`
	Sync     string `json:"sync,omitempty"`
	Origin   string `json:"origin"`
	Kind     string `json:"content_kind,omitempty"`
	Group    string `json:"group,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Elapsed  string `json:"elapsed_ms,omitempty"`
	Members  string `json:"members,omitempty"`
	Tag      string `json:"group_tag,omitempty"`
}

// Read only explicit scalar attributes. Do not resolve LogValuers or
// inherit context from a derived logger.
func (e *historyLog) attr(a slog.Attr) bool {
	if a.Value.Kind() == slog.KindString {
		e.stringField(a.Key, a.Value.String())
		return true
	}
	if a.Value.Kind() == slog.KindInt64 {
		v := a.Value.Int64()
		if a.Key == "elapsed_ms" && v >= 0 && v < 3000 {
			e.Elapsed = strconv.FormatInt(v, 10)
		}
		if a.Key == "members" && v >= 2 {
			e.Members = strconv.FormatInt(v, 10)
		}
	}
	if a.Key == "group_tag" && a.Value.Kind() == slog.KindUint64 && a.Value.Uint64() <= 1<<32-1 {
		e.Tag = strconv.FormatUint(a.Value.Uint64(), 10)
	}
	return true
}

func (e *historyLog) stringField(key, v string) {
	switch key {
	case "sync":
		switch v {
		case "duplicate_suppressed", "local_only", "not_requested", "disabled", "policy_filtered", "no_targets", "no_backend", "queued", "failed":
			e.Sync = v
		}
	case "decision":
		if v == "new" || v == "exact_reuse" || v == "rich_echo" {
			e.Decision = v
		}
	case "origin":
		if v == "local" || v == "apple_handoff" || v == "device" || v == "external" {
			e.Origin = v
		}
	case "content_kind":
		if v == "text" || v == "image" || v == "files" {
			e.Kind = v
		}
	case "group":
		if v == "joined" || v == "skipped" {
			e.Group = v
		}
	case "reason":
		switch v {
		case "missing_dimensions", "no_match", "previous_window", "previous_source", "previous_dimensions", "previous_size":
			e.Reason = v
		}
	}
}

func (e historyLog) valid(l slog.Level) bool {
	if e.Origin == "" || e.Kind == "" || e.Decision == "" {
		return false
	}
	if e.Group == "joined" {
		return l == slog.LevelInfo && e.Kind != "text" && e.Decision != "rich_echo" && e.Reason == "" && e.Elapsed != "" && e.Members != "" && e.Tag != ""
	}
	if e.Elapsed != "" || e.Members != "" || e.Tag != "" {
		return false
	}
	if e.Group == "skipped" {
		return l == slog.LevelDebug && e.Kind != "text" && e.Decision == "new" && e.Reason != ""
	}
	return e.Reason == "" && (e.Decision == "new" && l == slog.LevelDebug || e.Decision != "new" && l == slog.LevelInfo)
}

func (h *handler) historyDecision(r slog.Record) {
	if h.grouped {
		return
	}
	var e historyLog
	r.Attrs(e.attr)
	if r.Message == "clipboard.handoff" {
		if r.Level != slog.LevelInfo || e.Origin != "apple_handoff" || e.Sync == "" {
			return
		}
		e = historyLog{Origin: e.Origin, Sync: e.Sync}
	} else if e.Sync != "" || !e.valid(r.Level) {
		return
	}
	e.Time = r.Time.UTC().Format(time.RFC3339Nano)
	e.Level = r.Level.String()
	e.Message = r.Message
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	c := h.c
	c.mu.Lock()
	expired := c.expireLevelsLocked()
	local, _ := Level(c.levelLocked(0).Effective)
	if !c.closed && r.Level >= local {
		c.enqueueLocalLogLocked(append(data, '\n'))
	}
	c.mu.Unlock()
	if expired {
		c.changed()
	}
}
