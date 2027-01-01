// Package supportreports prepares, submits and manages one-time support reports.
package supportreports

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/internal/logarchive"
)

//go:embed report.schema.json
var schema []byte

type rule struct {
	Ref              string `json:"$ref"`
	Enum             []string
	Const            string
	Minimum, Maximum int
}

// Read only the finite event vocabulary in the pinned cloud schema. Unknown
// message types and local-only attributes never reach the wire.
var vocabulary = sync.OnceValue(func() map[string]map[string]rule {
	var document struct {
		Defs map[string]json.RawMessage `json:"$defs"`
	}
	var fields struct {
		OneOf []struct{ Properties map[string]rule }
	}
	if json.Unmarshal(schema, &document) != nil || json.Unmarshal(document.Defs["EventFields"], &fields) != nil {
		return nil
	}
	messages := map[string]map[string]rule{}
	for _, branch := range fields.OneOf {
		attrs := branch.Properties
		names := attrs["msg"]
		delete(attrs, "msg")
		for k, attr := range attrs {
			if attr.Ref != "" {
				var resolved rule
				if json.Unmarshal(document.Defs[strings.TrimPrefix(attr.Ref, "#/$defs/")], &resolved) != nil {
					return nil
				}
				attrs[k] = resolved
			}
		}
		for _, name := range append(names.Enum, names.Const) {
			if name != "" {
				messages[name] = attrs
			}
		}
	}
	return messages
})

// Both local log lines and server receipts must be flat and unambiguous.
func flatObject(raw []byte) map[string]any {
	if !utf8.Valid(raw) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	fields := make(map[string]any, 10)
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] != nil {
			return nil
		}
		v, err := dec.Token()
		if err != nil {
			return nil
		}
		switch v.(type) {
		case string, json.Number:
			fields[name] = v
		default:
			return nil
		}
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') {
		return nil
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil
	}
	return fields
}

func (r rule) normalize(value any) (any, bool) {
	if len(r.Enum) > 0 {
		str, ok := value.(string)
		return str, ok && slices.Contains(r.Enum, str)
	}
	if r.Maximum == 0 {
		return nil, false
	}
	var raw string
	switch v := value.(type) {
	case string:
		raw = v
	case json.Number:
		raw = v.String()
	}
	n, err := strconv.Atoi(raw)
	return n, err == nil && n >= r.Minimum && n <= r.Maximum
}

func validPair(f map[string]any) bool {
	switch f["msg"] {
	case "sync.transfer":
		return f["direction"] == "outgoing" || f["receipt_stage"] == nil && f["ack_ms"] == nil
	case "sync.connection":
		if f["path"] != nil && (f["phase"] != "manual_check" || f["result"] != "succeeded") {
			return false
		}
		switch f["phase"] {
		case "probe_ping_send", "probe_pong_send":
			return f["direction"] == "outgoing"
		case "probe_ping_receive", "probe_pong_receive":
			return f["direction"] == "incoming" && (f["duration_ms"] == nil || f["duration_ms"] == 0)
		case "probe_pong_wait":
			return f["direction"] == "incoming"
		}
	}
	if f["stage"] == nil || f["result"] == nil {
		return true
	}
	result := f["result"]
	switch f["stage"] {
	case "observe":
		return result == "accepted" || result == "baseline" || result == "loop_prevented" || result == "policy_filtered" || result == "failed"
	case "send_queue", "queue":
		return result == "started" || result == "cancelled" || result == "superseded"
	case "failure":
		return result == "failed" || result == "cancelled" || result == "discarded"
	case "submission":
		return result != "started" && result != "superseded" && result != "discarded"
	case "route", "first_progress":
		return false
	}
	switch result {
	case "succeeded", "failed", "cancelled":
		return true
	case "superseded":
		return f["stage"] == "send"
	case "rejected", "duplicate", "policy_filtered":
		return f["stage"] == "receive"
	case "deferred":
		return f["stage"] == "apply"
	}
	return false
}

type event struct {
	at   time.Time
	data json.RawMessage
}

func project(line []byte, now time.Time) (event, bool) {
	if len(line) > 8192 {
		return event{}, false
	}
	f := flatObject(line)
	msg, _ := f["msg"].(string)
	rules, known := vocabulary()[msg]
	if !known {
		return event{}, msg != ""
	}
	stamp, _ := f["time"].(string)
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || at.After(now) {
		return event{}, false
	}
	if at.Before(now.Add(-24 * time.Hour)) {
		return event{}, true
	}
	switch f["level"] {
	case "DEBUG", "INFO", "WARN", "ERROR":
	default:
		return event{}, false
	}
	for name, value := range f {
		if name == "time" || name == "level" || name == "msg" {
			continue
		}
		r, allowed := rules[name]
		if !allowed {
			delete(f, name)
			continue
		}
		v, ok := r.normalize(value)
		if !ok {
			return event{}, false
		}
		f[name] = v
	}
	if !validPair(f) {
		return event{}, false
	}
	at = at.UTC().Truncate(time.Millisecond)
	f["time"] = at.Format(time.RFC3339Nano)
	raw, err := json.Marshal(f)
	if err != nil || len(raw) > 8192 {
		return event{}, false
	}
	return event{at, raw}, true
}

type report struct {
	SchemaVersion int               `json:"schemaVersion"`
	Platform      string            `json:"platform"`
	Version       string            `json:"version"`
	Build         int               `json:"build"`
	Source        string            `json:"source"`
	Partial       bool              `json:"partial"`
	Events        []json.RawMessage `json:"events"`
}

// Preview holds only the frozen, approved-format bytes, never the local log.
type Preview struct {
	body    []byte
	created time.Time
	Count   int
	Partial bool
}

func (p *Preview) Size() int     { return len(p.body) }
func (p *Preview) Expired() bool { return time.Since(p.created) >= 5*time.Minute }

var versionPattern = regexp.MustCompile(`^\d{1,5}\.\d{1,5}\.\d{1,5}$`)
var ErrEmpty = errors.New("no eligible events")

// App contains only metadata allowed by the v1 report schema.
type App struct {
	Platform string
	Version  string
	Build    string
}

func (c *Client) Preview(ctx context.Context) (*Preview, error) {
	return c.PreviewWithRecentLogs(ctx, false, nil)
}

// PreviewWithRecentLogs uses the mobile ring only when no eligible disk
// snapshot is available. Both sources pass through the same projection.
func (c *Client) PreviewWithRecentLogs(ctx context.Context, incomplete bool, recent func() string) (*Preview, error) {
	now := time.Now()
	r := report{SchemaVersion: 1, Platform: c.app.Platform, Source: "disk", Version: c.app.Version, Partial: incomplete}
	if !versionPattern.MatchString(r.Version) {
		r.Version = "dev"
	}
	if build, err := strconv.ParseUint(c.app.Build, 10, 31); err == nil {
		r.Build = int(build)
	}
	events, err := c.readEvents(ctx, &r, now, recent)
	if err != nil {
		return nil, err
	}
	slices.Reverse(events)
	slices.SortStableFunc(events, func(a, b event) int { return a.at.Compare(b.at) })
	r.Events = make([]json.RawMessage, len(events))
	for i, e := range events {
		r.Events[i] = e.data
	}
	body, err := json.Marshal(r)
	if err != nil || len(body) > 4<<20 {
		return nil, ErrRejected
	}
	return &Preview{body: body, created: now, Count: len(r.Events), Partial: r.Partial}, nil
}

func (c *Client) readEvents(ctx context.Context, r *report, now time.Time, recent func() string) ([]event, error) {
	var events []event
	used := 0
	visit := func(data []byte) bool {
		if data == nil {
			r.Partial = true
			return true
		}
		end := bytes.LastIndexByte(data, '\n')
		if end != len(data)-1 {
			r.Partial = true
		}
		for end >= 0 {
			start := bytes.LastIndexByte(data[:end], '\n') + 1
			if ctx.Err() != nil {
				return false
			}
			e, ok := project(data[start:end], now)
			end = start - 1
			if !ok {
				r.Partial = true
			}
			if e.data == nil {
				continue
			}
			used += len(e.data) + 1
			if len(events) == 10000 || used > 4<<20-256 {
				r.Partial = true
				return false
			}
			events = append(events, e)
		}
		return true
	}
	err := logarchive.ReadSegments(ctx, c.logs, visit)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if recent != nil && (err != nil || len(events) == 0) {
		events = nil
		used = 0
		r.Source, r.Partial = "memory", true
		visit([]byte(recent()))
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil && (recent == nil || len(events) == 0) {
		return nil, err
	}
	if len(events) == 0 {
		return nil, ErrEmpty
	}
	return events, nil
}
