package audit

import (
	"context"
	"strings"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// ApplyRange accepts local minute precision, including the last minute. Keep
// the previous accepted interval on invalid input.
func (s *Session) ApplyRange(start, end string) bool {
	const layout = "2006-01-02 15:04"
	from, fromErr := time.ParseInLocation(layout, strings.TrimSpace(start), time.Local)
	until, untilErr := time.ParseInLocation(layout, strings.TrimSpace(end), time.Local)
	if fromErr != nil || untilErr != nil || from.After(until) {
		return false
	}
	s.Page.Performance.SinceMs = from.UnixMilli()
	s.Page.Performance.UntilMs = until.Add(time.Minute - time.Millisecond).UnixMilli()
	if s.Visible() && s.filter.Section == "perf" && s.window == "custom" {
		s.refresh()
	}
	return true
}

func (s *Session) readPerformance() {
	q := engineapi.AuditPluginPerfQuery{Window: s.window, Runtime: s.runtime}
	if q.Window == "custom" {
		q.Window = ""
		q.SinceMs, q.UntilMs = s.Page.Performance.SinceMs, s.Page.Performance.UntilMs
	}
	background := engineapi.AuditBackgroundPerfQuery{SinceMs: q.SinceMs, UntilMs: q.UntilMs, Limit: 100}
	if q.Window != "" {
		background.UntilMs = time.Now().UnixMilli()
		background.SinceMs = background.UntilMs - duration(q.Window).Milliseconds()
	}
	p := &s.Page.Performance
	p.Loading, p.LoadingSince = true, time.Now()
	lifetime, cancel := context.WithCancel(s.visit)
	s.stopRead = cancel
	if !s.queue(lifetime, func(ctx context.Context) func() {
		ctx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		data, err := s.client.GetAuditPluginPerf(ctx, q)
		var result engineapi.AuditBackgroundPerfResult
		if err == nil && ctx.Err() == nil {
			result, err = s.client.GetAuditBackgroundPerf(ctx, background)
		}
		return func() {
			cancel()
			s.deadline = time.Now().Add(5 * time.Second)
			p.Loading, p.LoadingSince = false, time.Time{}
			p.Failed = err != nil
			if err == nil {
				p.Loaded, p.BackgroundLoaded, p.Data, p.Background = true, true, data, result
			}
		}
	}) {
		s.retryRead()
	}
}

func duration(window string) time.Duration {
	switch window {
	case "15m":
		return 15 * time.Minute
	case "24h":
		return 24 * time.Hour
	case "7d":
		return 7 * 24 * time.Hour
	case "30d":
		return 30 * 24 * time.Hour
	case "90d":
		return 90 * 24 * time.Hour
	default:
		return time.Hour
	}
}
