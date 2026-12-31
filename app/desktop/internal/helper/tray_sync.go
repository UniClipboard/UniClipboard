package helper

import (
	"context"
	"errors"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/resident"
)

// Only the resident thread owns the menu and the pending click.
type traySync struct {
	enabled, busy, failed bool
	version               uint64
	change                func(bool)
}

func (s *traySync) item(lang string) resident.Item {
	// A native menu can stay open across a configuration change. Bind the
	// action to its displayed label, never invert a value read after the click.
	target := !s.enabled
	label := "暂停同步"
	if target {
		label = "恢复同步"
	}
	label = i18n.Translate(lang, label)
	if s.failed {
		label += " · " + i18n.Translate(lang, "操作失败")
	}
	return resident.Item{Label: label, Click: func() { s.change(target) }}
}

func (s *traySync) observe(enabled bool) bool {
	// The file watcher can coalesce a pause and a subsequent resume into
	// one observation with the original value. It still fences a late reply.
	s.version++
	if s.enabled == enabled {
		return false
	}
	s.enabled, s.failed = enabled, false
	return true
}

func (s *traySync) start(ctx context.Context, target bool, hooks trayHooks, refresh func()) {
	if ctx.Err() != nil || s.busy || s.enabled == target {
		return
	}
	s.busy = true
	version := s.version
	go func() {
		call, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := hooks.setSync(call, target)
		cancel()
		hooks.runOnMain(func() {
			s.busy = false
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				host.LogFailure()
				// An unrelated configuration change cannot dismiss the error.
				if s.enabled == target {
					return
				}
				s.failed = true
				refresh()
				return
			}
			if s.version == version {
				s.observe(target)
				refresh()
			}
		})
	}()
}

func (r *trayRuntime) setTraySync(ctx context.Context, enabled bool) error {
	if !r.isReadyFast() {
		return errors.New("desktop service unavailable")
	}
	client := r.client()
	state, err := client.Config(ctx)
	if err != nil {
		return err
	}
	if state.Error != "" {
		return errors.New("invalid configuration")
	}
	if state.Config.Sync.Enabled == enabled && state.ApplyError == "" {
		return nil
	}
	session := settings.New(state)
	write, err := session.Begin(session.SyncEnabled(enabled))
	if err != nil {
		return err
	}
	if err := session.Finish(write.Save(ctx, client)); err != nil {
		return err
	}
	if session.Current().Config.Sync.Enabled != enabled {
		return errors.New("sync setting not saved")
	}
	return nil
}
