package main

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
)

type desktopUpdateSource struct {
	mygo.UpdateSource
	prepare func(context.Context) error
}

// Complete signature verification before the installer may retire any roles.
func (s *desktopUpdateSource) Open(ctx context.Context, url string) (io.ReadCloser, error) {
	archive, err := s.UpdateSource.Open(ctx, url)
	if err != nil {
		return nil, err
	}
	if err = s.prepare(ctx); err != nil {
		_ = archive.Close()
		return nil, err
	}
	return archive, nil
}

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
	if err := r.start(ctx, startNormally); err != nil {
		logHostFailure()
	}
	if r.shortcut != nil && ctx.Err() == nil {
		state := r.shortcut(false)
		r.mu.Lock()
		r.state.Shortcut = state
		r.mu.Unlock()
	}
}
