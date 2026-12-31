// Package update drives the independent update role without opening a window.
package update

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/internal/desktopupdate"
	api "github.com/uniclipboard/unic/internal/localapi"
)

var ErrDisabled = errors.New("desktop updates disabled")

// Candidate binds the install operation to the exact native selection. Only
// its version and release notes cross the presentation boundary.
type Candidate struct {
	Version, Notes string
	Install        func(context.Context) error
}

// Host runs Dispatch synchronously on the role owner. Check binds the
// confirmation to archive verification, before any running role retires.
type Host struct {
	Dispatch                   func(func())
	Show                       func(desktopmodel.UpdateState, bool)
	Publish                    func(desktopmodel.UpdateState)
	Check                      func(ctx context.Context, cached bool, confirm func(context.Context) error) (*Candidate, error)
	Quit, Relaunch, LogFailure func()
}

type Session struct {
	ctx                        context.Context
	cancel                     context.CancelFunc
	host                       Host
	client                     *api.Client
	state                      desktopmodel.UpdateState
	user, checking, savingPref bool
	candidate                  *Candidate
	confirm                    chan struct{}
	workers                    sync.WaitGroup
}

func New(ctx context.Context, client *api.Client, host Host) *Session {
	ctx, cancel := context.WithCancel(ctx)
	return &Session{ctx: ctx, cancel: cancel, client: client, host: host}
}

// Close runs after the host stops dispatching. Release a waiting installer
// before waiting for the archive and any preference requests to finish.
func (s *Session) Close() {
	s.cancel()
	s.workers.Wait()
}

func (s *Session) Manual() bool { return s.user }
func (s *Session) Installing() bool {
	return s.state.Stage == desktopmodel.UpdateInstalling && s.confirm != nil
}

func (s *Session) Check(user bool) {
	if s.ctx.Err() != nil {
		return
	}
	s.user = s.user || user
	if user {
		s.host.Show(s.state, true)
	}
	if s.checking || s.confirm != nil {
		return
	}
	s.checking = true
	s.state.Stage = desktopmodel.UpdateChecking
	s.host.Publish(s.state)
	s.workers.Go(func() {
		ctx, cancel := context.WithTimeout(s.ctx, 45*time.Second)
		defer cancel()
		status, _ := s.client.DesktopUpdateStatus(ctx)
		up, err := s.host.Check(ctx, !user, s.confirmInstall)
		s.host.Dispatch(func() { s.checked(up, status, err) })
	})
}

func (s *Session) checked(up *Candidate, status api.DesktopUpdateStatus, err error) {
	s.checking = false
	if s.ctx.Err() != nil {
		return
	}
	// A manual request may have joined an in-flight service-owned offer.
	if s.user && errors.Is(err, desktopupdate.ErrNoCandidate) {
		s.Check(true)
		return
	}
	s.candidate = up
	if !s.user && (err != nil || up == nil) {
		s.host.Quit()
		return
	}
	s.state = desktopmodel.UpdateState{Stage: desktopmodel.UpdateCurrent, AutomaticDownloads: status.AutoDownloadUpdate}
	switch {
	case errors.Is(err, ErrDisabled):
		s.state.Stage = desktopmodel.UpdateUnavailable
	case err != nil:
		s.state.Stage = desktopmodel.UpdateFailed
	case up != nil:
		s.state.Stage = desktopmodel.UpdateAvailable
		s.state.Version, s.state.Notes = up.Version, up.Notes
		if !s.user && status.AutoDownloadUpdate {
			s.download()
			return
		}
		s.host.Show(s.state, false)
	}
	s.host.Publish(s.state)
}

func (s *Session) Handle(action desktopmodel.UpdateAction) {
	if s.ctx.Err() != nil {
		return
	}
	switch action {
	case desktopmodel.UpdateRetry:
		s.Check(true)
	case desktopmodel.UpdateLater, desktopmodel.UpdateClose:
		if !s.Installing() {
			s.cancel()
			s.host.Quit()
		}
	case desktopmodel.UpdateDownload:
		if s.state.Stage == desktopmodel.UpdateAvailable {
			s.user = true
			s.download()
		}
	case desktopmodel.UpdateSkip:
		if s.state.Stage == desktopmodel.UpdateAvailable {
			s.savePreferences(api.DesktopUpdatePreferences{SkipVersion: s.state.Version})
		}
	case desktopmodel.UpdateToggleAutomaticDownloads:
		if s.state.Stage != desktopmodel.UpdateAvailable || s.savingPref {
			return
		}
		s.savingPref = true
		on := !s.state.AutomaticDownloads
		s.state.AutomaticDownloads = on
		s.host.Publish(s.state)
		s.savePreferences(api.DesktopUpdatePreferences{AutoDownloadUpdate: &on})
	case desktopmodel.UpdateRestart:
		if s.state.Stage == desktopmodel.UpdateReady {
			s.user = true
			s.state.Received, s.state.Total = 0, 0
			s.state.Stage = desktopmodel.UpdateInstalling
			s.host.Publish(s.state)
			close(s.confirm)
		}
	}
}

func (s *Session) savePreferences(pref api.DesktopUpdatePreferences) {
	s.workers.Go(func() {
		ctx, cancel := context.WithTimeout(s.ctx, 45*time.Second)
		defer cancel()
		status, err := s.client.SetDesktopUpdatePreferences(ctx, pref)
		if err != nil && s.ctx.Err() == nil {
			s.host.LogFailure()
		}
		s.host.Dispatch(func() {
			if s.ctx.Err() != nil {
				return
			}
			if pref.AutoDownloadUpdate == nil {
				if err == nil {
					s.host.Quit()
				}
				return
			}
			s.savingPref = false
			if err == nil {
				s.state.AutomaticDownloads = status.AutoDownloadUpdate
			} else {
				s.state.AutomaticDownloads = !*pref.AutoDownloadUpdate
			}
			s.host.Publish(s.state)
		})
	})
}

func (s *Session) download() {
	if s.confirm != nil || s.savingPref || s.candidate == nil {
		return
	}
	s.confirm = make(chan struct{})
	s.state.Stage = desktopmodel.UpdateDownloading
	s.host.Publish(s.state)
	up, manual := s.candidate, s.user
	s.workers.Go(func() {
		if manual {
			ctx, cancel := context.WithTimeout(s.ctx, 45*time.Second)
			fresh, err := s.host.Check(ctx, false, s.confirmInstall)
			cancel()
			if err == nil {
				up = fresh
			}
		}
		var err error
		if up != nil {
			err = up.Install(desktopupdate.WithProgress(s.ctx, s.progress))
		}
		s.host.Dispatch(func() {
			s.confirm = nil
			switch {
			case s.ctx.Err() != nil:
				return
			case !s.user:
				s.host.Quit()
				return
			case err != nil:
				s.state.Stage = desktopmodel.UpdateFailed
			case up == nil:
				s.state.Stage = desktopmodel.UpdateCurrent
			default:
				s.host.Relaunch()
				return
			}
			s.host.Publish(s.state)
		})
	})
}

// The installer worker waits here with the verified archive still open.
func (s *Session) confirmInstall(ctx context.Context) error {
	var confirm <-chan struct{}
	s.host.Dispatch(func() {
		confirm = s.confirm
		if ctx.Err() == nil && s.ctx.Err() == nil && confirm != nil {
			s.state.Stage = desktopmodel.UpdateReady
			s.host.Show(s.state, s.user)
			s.host.Publish(s.state)
		}
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-confirm:
		return ctx.Err()
	}
}

// A failed patch can require a full download after approval. Keep the
// installing stage so that Escape cannot interrupt the prepared installer.
func (s *Session) progress(received, total int64) {
	s.host.Dispatch(func() {
		if s.ctx.Err() != nil || (s.state.Stage != desktopmodel.UpdateDownloading && !s.Installing()) {
			return
		}
		s.state.Received, s.state.Total = received, total
		s.host.Publish(s.state)
	})
}
