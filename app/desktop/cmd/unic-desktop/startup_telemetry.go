package main

import (
	"context"
	"errors"
	"os"
	"time"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

func recordTrayLaunchFailure(dir string, flow *setupflow.Flow, elapsed time.Duration, err error) {
	attempt := observability.BeginStartup(dir, "desktop", releaseinfo.Version, elapsed, host.StartupPermission(dir))
	if attempt == nil {
		return
	}
	attempt.Phase("tray")
	attempt.Kind(host.StartupKind(flow))
	attempt.Finish(err)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	attempt.Wait(ctx)
}

type desktopStartupClient struct {
	token   string
	updates chan host.StartupUpdate
}

func startDesktopStartupClient(ctx context.Context, dir, kind string) *desktopStartupClient {
	token := os.Getenv(host.StartupEnv)
	_ = os.Unsetenv(host.StartupEnv)
	if token == "" {
		return nil
	}
	s := &desktopStartupClient{token: token, updates: make(chan host.StartupUpdate, 3)}
	if kind != "normal" {
		s.updates <- host.StartupUpdate{Token: token, Kind: kind}
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case update := <-s.updates:
				callCtx, cancel := context.WithTimeout(ctx, time.Second)
				_ = desktopprocess.Call(callCtx, dir, desktopprocess.Helper, "startup-update", update, nil)
				cancel()
				if update.Result != "" {
					return
				}
			}
		}
	}()
	return s
}

func (s *desktopStartupClient) send(stage, result string) {
	if s == nil {
		return
	}
	select {
	case s.updates <- host.StartupUpdate{Token: s.token, Stage: stage, Result: result}:
	default:
	}
}

func (s *desktopStartupClient) failed(err error) {
	result := "failed"
	if errors.Is(err, context.DeadlineExceeded) {
		result = "timeout"
	}
	if !errors.Is(err, context.Canceled) {
		s.send("", result)
	}
}
