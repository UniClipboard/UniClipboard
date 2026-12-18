package helper

import (
	"context"
	"errors"
	"time"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
)

func (r *trayRuntime) prepareUpdate(ctx context.Context) error {
	r.opening.Lock()
	defer r.opening.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.isRetiring() {
		return desktopprocess.ErrUnavailable
	}
	if r.pauseAdmission() {
		return errors.New("desktop integration is paused")
	}
	if r.shortcut != nil {
		r.shortcut(false)
	}
	err := r.closeViews(ctx, desktopprocess.QuickPanel, desktopprocess.GUI)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = r.pause(false)
	}
	if err != nil {
		r.restoreUpdateRuntime()
		return err
	}
	r.mu.Lock()
	r.retiring = true
	r.mu.Unlock()
	return nil
}

func (r *trayRuntime) recoverUpdatePreparation() {
	r.opening.Lock()
	defer r.opening.Unlock()
	r.mu.Lock()
	r.retiring = false
	r.mu.Unlock()
	r.restoreUpdateRuntime()
}

func (r *trayRuntime) restoreUpdateRuntime() {
	r.mu.Lock()
	r.paused = false
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	if err := r.start(ctx, host.StartNormally); err != nil {
		host.LogFailure()
	}
	if r.shortcut != nil && ctx.Err() == nil {
		r.shortcut(false)
	}
}
