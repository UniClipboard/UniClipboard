package settings

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/internal/diagnostics"
)

// DiagnosticSessionState is borrowed read-only on the serial owner.
type DiagnosticSessionState struct {
	Levels    diagnostics.LogLevelState
	Telemetry diagnostics.TelemetryState
	Loaded    bool
	Failed    bool
	BusyKind  string
	BusyAt    time.Time
	NextRead  time.Time
	Export    func(context.Context) (string, error)
	OpenLogs  func(context.Context) error
}

type DiagnosticSession struct {
	*DiagnosticSessionState
	DiagnosticSessionActions
}

type DiagnosticSessionActions interface {
	OverrideActive() bool
	Due(now time.Time) bool
	Deadline(now time.Time) time.Time
	Hide()
	Recover()
	Request(enqueue func(func(context.Context) func()) bool, at time.Time, target string, reset bool, failed func(error))
	RunFileAction(parent context.Context, post func(func()), at time.Time, export bool, done func(string, error))
}
