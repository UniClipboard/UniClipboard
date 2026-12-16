package observability

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os/exec"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
	"github.com/uniclipboard/unic/internal/startuptrace"
)

type StartupRole string

const (
	StartupTray       StartupRole = "tray"
	StartupDaemon     StartupRole = "unicd"
	StartupGUI        StartupRole = "gui"
	StartupQuickPanel StartupRole = "quick_panel"
)

type startupLog struct {
	role StartupRole
	c    *Controller
}

type startupLogKey struct{}

// WithStartupLog uses the local segment writer before the ordinary Engine
// logger can exist. It never applies or changes telemetry configuration.
func WithStartupLog(ctx context.Context, dir string, role StartupRole) (context.Context, func()) {
	if existing, ok := ctx.Value(startupLogKey{}).(*startupLog); ok && existing.role == role {
		return ctx, func() {}
	}
	switch role {
	case StartupTray, StartupDaemon, StartupGUI, StartupQuickPanel:
	default:
		return ctx, func() {}
	}
	c := newLocalController(Options{Dir: dir})
	ctx = context.WithValue(ctx, startupLogKey{}, &startupLog{role: role, c: c})
	ctx = startuptrace.With(ctx, StartupPhase)
	return ctx, func() {
		c.Close(context.Background())
	}
}

// StartupPhase records a phase before work begins so that a live export can
// identify a phase that is still waiting.
func StartupPhase(ctx context.Context, phase string) func(error) {
	log, _ := ctx.Value(startupLogKey{}).(*startupLog)
	if log == nil {
		return func(error) {}
	}
	started := time.Now()
	log.record(phase, "started", "", 0)
	return func(err error) {
		result, code := startupOutcome(err)
		log.record(phase, result, code, time.Since(started))
	}
}

// StartupStatus records a categorical startup event outside a phase pair.
func StartupStatus(ctx context.Context, phase, result, code string) {
	if log, ok := ctx.Value(startupLogKey{}).(*startupLog); ok {
		log.record(phase, result, code, 0)
	}
}

// StartupWaiting records an elapsed interval before the phase completes.
func StartupWaiting(ctx context.Context, phase string, elapsed time.Duration) {
	if log, ok := ctx.Value(startupLogKey{}).(*startupLog); ok {
		log.record(phase, "waiting", "", elapsed)
	}
}

type startupCoder interface {
	StartupErrorCode() string
}

func startupOutcome(err error) (string, string) {
	var coded startupCoder
	var engineErr *engine.Error
	var exit *exec.ExitError
	var netErr net.Error
	switch {
	case err == nil:
		return "succeeded", ""
	case errors.As(err, &coded):
		switch coded.StartupErrorCode() {
		case "plugin_platform_mismatch", "plugin_unavailable":
			return "failed", coded.StartupErrorCode()
		}
		return "failed", "unavailable"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "failed", "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled", "cancelled"
	case errors.Is(err, fs.ErrPermission):
		return "failed", "permission_denied"
	case errors.Is(err, fs.ErrNotExist):
		return "failed", "not_found"
	case errors.As(err, &engineErr) && engineErr.Code == engineapi.CodeInUse,
		errors.As(err, &exit) && exit.ExitCode() == servicelifecycle.ExitDirectoryInUse:
		return "failed", "directory_in_use"
	case errors.As(err, &engineErr) && engineErr.Code == engineapi.CodeIdentityMismatch:
		return "failed", "identity_mismatch"
	case exit != nil:
		return "failed", "process_exited"
	default:
		return "failed", "unavailable"
	}
}

func (s *startupLog) record(phase, result, code string, duration time.Duration) {
	switch phase {
	case "runtime_start", "native_ready", "runtime_transition", "transition_lock", "profile_admission",
		"existing_service", "cli_login_check", "service_spawn", "service_ready", "service_retirement", "clipboard_enable",
		"daemon_config", "host_open", "host_plugins_discover",
		"store_open", "history_open", "identity_open", "plugins_load", "cache_open", "startup_cleanup",
		"engine_start", "socket_listen", "http_ready",
		"tray_request", "gui_profile", "gui_prepare", "tray_role_start", "start_runtime_request",
		"win_v_register", "win_v_refresh_startup", "win_v_refresh_retry",
		"win_v_received", "win_v_dispatched", "panel_request", "panel_open":
	default:
		return
	}
	level := "INFO"
	switch result {
	case "started", "succeeded", "cancelled", "reused":
	case "failed", "waiting", "retrying", "rejected":
		level = "WARN"
	default:
		return
	}
	switch code {
	case "", "timeout", "cancelled", "permission_denied", "not_found", "directory_in_use", "process_exited", "unavailable",
		"plugin_platform_mismatch", "plugin_unavailable",
		"no_service", "identity_mismatch", "retiring", "desktop_owned", "cli_temporary",
		"standalone", "profile_mismatch", "unknown_mode":
	default:
		return
	}
	entry := struct {
		Time       time.Time   `json:"time"`
		Level      string      `json:"level"`
		Message    string      `json:"msg"`
		Role       StartupRole `json:"role"`
		Phase      string      `json:"phase"`
		Result     string      `json:"result"`
		Code       string      `json:"code,omitempty"`
		DurationMs int64       `json:"duration_ms"`
	}{time.Now().UTC(), level, "desktop.startup", s.role, phase, result, code, duration.Milliseconds()}
	encoded, err := json.Marshal(entry)
	if err != nil {
		return
	}
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	if !s.c.closed {
		s.c.enqueueLocalLogLocked(append(encoded, '\n'))
	}
}
