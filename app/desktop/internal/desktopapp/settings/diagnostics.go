package settings

import (
	"context"
	"errors"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/observability"
)

// DiagnosticSession keeps temporary changes separate from saved preferences.
// Workers deliver results through the serial owner.
type DiagnosticSession struct {
	Levels    observability.LogLevelState
	Telemetry observability.TelemetryState
	Loaded    bool
	Failed    bool
	BusyKind  string
	BusyAt    time.Time
	NextRead  time.Time
	Export    func(context.Context) (string, error)
	OpenLogs  func(context.Context) error

	generation uint64
}

var ErrDiagnosticQueue = errors.New("diagnostic operation not queued")

func (s *DiagnosticSession) OverrideActive() bool {
	return s.Loaded && (s.Levels.Local.Expires != nil || s.Levels.Remote.Expires != nil)
}

func (s *DiagnosticSession) Due(now time.Time) bool {
	return s.BusyKind == "" && !now.Before(s.NextRead)
}

// Deadline includes the live countdown only while a temporary level is active.
func (s *DiagnosticSession) Deadline(now time.Time) time.Time {
	if s.BusyKind != "" {
		return time.Time{}
	}
	due := s.NextRead
	if tick := now.Add(time.Second); s.OverrideActive() && (due.IsZero() || tick.Before(due)) {
		due = tick
	}
	return due
}

// Hide invalidates status reads. An explicit save dialog or override can
// finish independently of the page.
func (s *DiagnosticSession) Hide() {
	if s.BusyKind == "refresh" {
		s.generation++
		s.BusyKind, s.BusyAt = "", time.Time{}
	}
}

// Recover discards service state without affecting a native file action.
func (s *DiagnosticSession) Recover() {
	s.generation++
	if s.BusyKind != "export" && s.BusyKind != "open-logs" {
		s.BusyKind, s.BusyAt = "", time.Time{}
	}
	s.Loaded, s.NextRead = false, time.Time{}
}

// Request reads both effective signals, or changes just the requested target.
// A zero start time denotes a passive refresh without a foreground indicator.
func (s *DiagnosticSession) Request(client *api.Client, enqueue func(func(context.Context) func()) bool, at time.Time, target string, reset bool, failed func(error)) {
	if s.BusyKind != "" || client == nil {
		return
	}
	s.BusyAt, s.BusyKind = at, "refresh"
	if target != "" {
		s.BusyKind = "override:" + target
	}
	generation := s.generation
	if !enqueue(func(ctx context.Context) func() {
		var levels observability.LogLevelState
		var telemetry observability.TelemetryState
		var err error
		switch {
		case target == "":
			levels, err = client.LogLevels(ctx)
			if err == nil {
				telemetry, err = client.Telemetry(ctx)
			}
		case reset:
			levels, err = client.ResetLogLevel(ctx, target)
		default:
			levels, err = client.SetLogLevel(ctx, target, "debug", 900)
		}
		return func() {
			if s.generation != generation {
				return
			}
			s.BusyKind, s.BusyAt = "", time.Time{}
			s.Failed, s.Loaded = err != nil, err == nil
			s.NextRead = time.Now().Add(5 * time.Second)
			if err != nil {
				failed(err)
				return
			}
			s.Levels = levels
			if target == "" {
				s.Telemetry = telemetry
			}
		}
	}) {
		s.BusyKind, s.BusyAt = "", time.Time{}
		s.NextRead = time.Now().Add(5 * time.Second)
		s.Failed = true
		failed(ErrDiagnosticQueue)
	}
}

// RunFileAction uses a separate worker so a native file picker cannot block
// the service queue. An empty successful export means the user canceled.
func (s *DiagnosticSession) RunFileAction(parent context.Context, post func(func()), at time.Time, export bool, done func(string, error)) {
	if s.BusyKind != "" || parent.Err() != nil {
		return
	}
	save, open := s.Export, s.OpenLogs
	if (export && save == nil) || (!export && open == nil) {
		done("", errors.ErrUnsupported)
		return
	}
	s.BusyAt, s.BusyKind = at, "open-logs"
	if export {
		s.BusyKind = "export"
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
		defer cancel()
		var path string
		var err error
		if export {
			path, err = save(ctx)
		} else {
			err = open(ctx)
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		post(func() {
			s.BusyKind, s.BusyAt = "", time.Time{}
			if parent.Err() == nil {
				done(path, err)
			}
		})
	}()
}
