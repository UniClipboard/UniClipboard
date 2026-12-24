package notifications

import (
	"context"
	"time"

	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/notifications"
)

const PermissionRefreshInterval = 5 * time.Second

// PermissionSession runs on the serial owner. The timer starts after a result
// is applied, so a slow host cannot accumulate passive permission reads.
type PermissionSession struct {
	port.PermissionSessionState

	ctx        context.Context
	cancel     context.CancelFunc
	post       func(func())
	after      func(time.Duration, func()) func()
	stopTimer  func()
	readFailed func()
}

func (s *PermissionSession) Show(parent context.Context, post func(func()), now time.Time, after func(time.Duration, func()) func(), readFailed func()) {
	if s.ctx != nil || parent.Err() != nil {
		return
	}
	s.ctx, s.cancel = context.WithCancel(parent)
	s.post, s.after, s.readFailed = post, after, readFailed
	if !s.Loaded {
		s.FirstReadAt = now
	}
	s.Refresh(time.Time{})
}

func (s *PermissionSession) Hide() {
	if s.cancel != nil {
		s.cancel()
	}
	if s.stopTimer != nil {
		s.stopTimer()
	}
	last := port.PermissionSessionState{PermissionActions: s.PermissionActions, Status: s.Status, Loaded: s.Loaded}
	*s = PermissionSession{PermissionSessionState: last}
}

func (s *PermissionSession) Refresh(manualAt time.Time) {
	if s.ctx == nil || s.ctx.Err() != nil {
		return
	}
	if s.Loading {
		if s.ManualReadAt.IsZero() {
			s.ManualReadAt = manualAt
		}
		return
	}
	if s.Read == nil {
		s.Status, s.Loaded = "unsupported", true
		return
	}
	if s.stopTimer != nil {
		s.stopTimer()
		s.stopTimer = nil
	}
	s.Loading, s.ManualReadAt = true, manualAt
	parent, post, read := s.ctx, s.post, s.Read
	go func() {
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		status, err := read(ctx)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		post(func() {
			if parent.Err() != nil {
				return
			}
			s.Loading, s.Loaded, s.ManualReadAt = false, true, time.Time{}
			s.stopTimer = s.after(PermissionRefreshInterval, func() {
				if parent.Err() == nil {
					s.stopTimer = nil
					s.Refresh(time.Time{})
				}
			})
			if err != nil {
				s.readFailed()
				return
			}
			switch status {
			case "granted", "denied", "not_determined", "supported", "unsupported", "unknown":
				s.Status = status
			default:
				s.Status = "unknown"
			}
		})
	}()
}

func (s *PermissionSession) OpenSettings(now time.Time, done func(error)) {
	if s.Opening || s.Open == nil || s.ctx == nil || s.ctx.Err() != nil {
		return
	}
	s.Opening, s.OpeningAt = true, now
	s.run(s.Open, 5*time.Second, func(err error) {
		s.Opening, s.OpeningAt = false, time.Time{}
		done(err)
	})
}

func (s *PermissionSession) Test(now time.Time, done func(error)) {
	if s.Testing || s.SendTest == nil || s.ctx == nil || s.ctx.Err() != nil {
		return
	}
	s.Testing, s.TestingAt = true, now
	s.run(s.SendTest, 8*time.Second, func(err error) {
		s.Testing, s.TestingAt = false, time.Time{}
		done(err)
		s.Refresh(time.Time{})
	})
}

func (s *PermissionSession) run(action func(context.Context) error, timeout time.Duration, done func(error)) {
	parent, post := s.ctx, s.post
	go func() {
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		err := action(ctx)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		post(func() {
			if parent.Err() == nil {
				done(err)
			}
		})
	}()
}

func (s *PermissionSession) Configure(actions port.PermissionActions) {
	s.Hide()
	s.PermissionActions = actions
	s.Status, s.Loaded = "unknown", false
}

func (s *PermissionSession) Bind() port.PermissionSession {
	return port.PermissionSession{PermissionSessionState: &s.PermissionSessionState, PermissionSessionActions: s}
}
