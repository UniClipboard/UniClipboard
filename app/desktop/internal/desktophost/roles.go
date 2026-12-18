// Package desktophost shares profile access, process lifecycle and IPC between Desktop commands.
package desktophost

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/resourcereport"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/observability"
)

func OpenSettings() (*config.Manager, error) {
	path, err := paths.Config()
	if err != nil {
		return nil, err
	}
	return config.Open(path, func(string, ...any) {})
}

var resourceReportInterval time.Duration

func StartResourceReporter(ctx context.Context, role, socket string, settings *config.Manager, initial string) *resourcereport.Reporter {
	return resourcereport.New(ctx, resourcereport.Options{
		Role:     role,
		Socket:   socket,
		Settings: settings,
		Interval: resourceReportInterval,
		Initial:  initial,
	})
}

func RoleContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// CloseViews waits for each role to release its lock without killing processes by PID.
func CloseViews(ctx context.Context, dir string, roles ...desktopprocess.Role) error {
	for _, role := range roles {
		err := desktopprocess.Call(ctx, dir, role, "quit", nil, nil)
		if errors.Is(err, desktopprocess.ErrStaleBuild) {
			if _, rerr := desktopprocess.RetireStale(ctx, dir, role); rerr != nil {
				return rerr
			}
			continue
		}
		if err != nil && !errors.Is(err, desktopprocess.ErrUnavailable) {
			return err
		}
	}
	for _, role := range roles {
		for {
			_, err := desktopprocess.Probe(ctx, dir, role)
			if errors.Is(err, desktopprocess.ErrUnavailable) {
				break
			}
			if errors.Is(err, desktopprocess.ErrStaleBuild) {
				if _, rerr := desktopprocess.RetireStale(ctx, dir, role); rerr != nil {
					return rerr
				}
				continue
			}
			if err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	return nil
}

var roleEnvironment = func(_ desktopprocess.Role, env []string) []string { return env }

func Launch(ctx context.Context, dir, socket string, role desktopprocess.Role, args ...string) (desktopprocess.Info, error) {
	return LaunchWithEnv(ctx, dir, socket, role, nil, args...)
}

func LaunchWithEnv(ctx context.Context, dir, socket string, role desktopprocess.Role, extraEnv []string, args ...string) (desktopprocess.Info, error) {
	info, _, err := LaunchWithExit(ctx, dir, socket, role, extraEnv, args...)
	return info, err
}

func LaunchWithExit(ctx context.Context, dir, socket string, role desktopprocess.Role, extraEnv []string, args ...string) (desktopprocess.Info, <-chan struct{}, error) {
	env := roleEnvironment(role, append(os.Environ(), extraEnv...))
	if desktopprocess.Paired && role == desktopprocess.Helper {
		env = HelperEnvironment(env)
	}
	info, exited, err := desktopprocess.LaunchEnvWithExit(ctx, dir, socket, role, env, args...)
	if errors.Is(err, desktopprocess.ErrStaleBuild) && (role == desktopprocess.QuickPanel || role == desktopprocess.GUI || role == desktopprocess.Update) {
		if retired, rerr := desktopprocess.RetireStale(ctx, dir, role); rerr == nil && retired {
			return desktopprocess.LaunchEnvWithExit(ctx, dir, socket, role, env, args...)
		}
	}
	return info, exited, err
}

// RunRole names the process and installs crash reporting before entering a role.
func RunRole(selectedRole desktopprocess.Role, run func() error) error {
	SetRoleProcessName(selectedRole)
	crashRole := desktopCrashRole(selectedRole)
	if dir, derr := paths.Dir(); derr == nil {
		if closeCrash, cerr := observability.InstallCrashOutput(dir, crashRole); cerr == nil {
			defer closeCrash()
		}
		defer func() {
			if rec := recover(); rec != nil {
				reportDesktopPanic(dir, crashRole, rec)
				panic(rec)
			}
		}()
	}
	return run()
}

func desktopCrashRole(role desktopprocess.Role) string {
	switch role {
	case desktopprocess.Helper:
		return "tray"
	case desktopprocess.GUI:
		return "gui"
	case desktopprocess.QuickPanel:
		return "quick_panel"
	case desktopprocess.Stack:
		return "stack"
	case desktopprocess.Update:
		return "update"
	default:
		return "gui"
	}
}

func reportDesktopPanic(dir, role string, recovered any) {
	report := observability.BuildPanicReport("desktop", role, recovered, 2)
	if cli, err := Client(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		err = cli.SendException(ctx, report)
		cancel()
		if err == nil {
			return
		}
	}
	_ = observability.WritePendingException(dir, report)
}

func Client() (*api.Client, error) {
	s, e := paths.Socket()
	if e != nil {
		return nil, e
	}
	return api.NewClient(s), nil
}
