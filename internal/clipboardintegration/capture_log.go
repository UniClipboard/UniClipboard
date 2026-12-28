package clipboardintegration

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Independent of Clipboard.mu so diagnostics still work during a blocked
// native read, IPC call or session teardown. Shared across reconnects.
type captureLog struct {
	logger                        *slog.Logger
	mu                            sync.Mutex
	phase                         string
	since, lastPoll, lastReport   time.Time
	lastLog                       map[string]time.Time
	reads, observations, failures int64
	images                        imageCounts
}

type imageCounts struct {
	reads, imports, observations, persisted int64
}

// Only the presence of a history ID may reach diagnostics.
type captureDetails struct {
	image, persisted bool
}

func (l *captureLog) start(phase string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.phase, l.since = phase, time.Now()
	switch phase {
	case "poll":
		l.lastPoll = l.since
	case "read":
		l.reads++
	}
	l.mu.Unlock()
}

func (l *captureLog) result(phase, result string, err error) {
	l.record(phase, result, err, captureDetails{})
}

func (l *captureLog) record(phase, result string, err error, details captureDetails) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	level := slog.LevelDebug
	code := ""
	if err != nil || result == "failed" || result == "skipped" {
		l.failures++
		level = slog.LevelWarn
		code = asCode(err)
	} else if phase == "observe" && result != "unchanged" {
		l.observations++
		if details.image {
			l.images.observations++
			if details.persisted {
				l.images.persisted++
			}
		}
	} else if details.image && phase == "read" {
		l.images.reads++
	} else if details.image && phase == "import" {
		l.images.imports++
	} else if result == "ready" || result == "reconnecting" {
		level = slog.LevelInfo
	}
	kind := ""
	if details.image {
		kind = "image"
	}
	if level != slog.LevelDebug {
		key := phase + result + kind
		if time.Since(l.lastLog[key]) < time.Minute {
			return
		}
		l.lastLog[key] = time.Now()
	}
	if !l.logger.Enabled(context.Background(), level) {
		return
	}
	duration := int64(-1)
	if phase == l.phase || phase == "image" && l.phase == "read" {
		duration = time.Since(l.since).Milliseconds()
	}
	l.logger.Log(context.Background(), level, "desktop.clipboard_capture",
		"phase", phase, "result", result, "code", code, "duration_ms", duration, "content_kind", kind)
}

func (l *captureLog) report() {
	l.mu.Lock()
	defer l.mu.Unlock()
	elapsed := time.Since(l.since)
	level, result := slog.LevelInfo, "active"
	if elapsed >= 5*time.Second {
		level, result = slog.LevelWarn, "stalled"
	} else if time.Since(l.lastReport) < time.Minute {
		return
	}
	if result == "stalled" {
		if time.Since(l.lastLog[result]) < time.Minute {
			return
		}
		l.lastLog[result] = time.Now()
	}
	l.lastReport = time.Now()
	age := int64(-1)
	if !l.lastPoll.IsZero() {
		age = time.Since(l.lastPoll).Milliseconds()
	}
	l.logger.Log(context.Background(), level, "desktop.clipboard_capture",
		"phase", l.phase, "result", result, "duration_ms", elapsed.Milliseconds(),
		"poll_age_ms", age, "reads", l.reads, "observations", l.observations, "failures", l.failures,
		"image_reads", l.images.reads, "image_imports", l.images.imports,
		"image_observations", l.images.observations, "image_persisted", l.images.persisted)
	l.reads, l.observations, l.failures = 0, 0, 0
	l.images = imageCounts{}
}

func startCaptureLog(logger *slog.Logger) (*captureLog, func()) {
	if logger == nil {
		return nil, func() {}
	}
	diag := &captureLog{logger: logger, lastLog: make(map[string]time.Time), lastReport: time.Now()}
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				diag.report()
			}
		}
	}()
	return diag, func() { close(done) }
}
