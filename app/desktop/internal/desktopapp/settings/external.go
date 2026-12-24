package settings

import (
	"context"

	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// ExternalSession owns a secret only while the enabled page is visible.
// Queued work and late replies are bound to that visit.
type ExternalSession struct {
	port.ExternalSessionState
	loading bool
	ctx     context.Context
	cancel  context.CancelFunc
	Client  *api.Client
	enqueue func(func(context.Context) func()) bool
}

func (s *ExternalSession) Show(parent context.Context, enqueue func(func(context.Context) func()) bool) {
	client := s.Client
	if s.ctx != nil || parent.Err() != nil || client == nil {
		return
	}
	s.ctx, s.cancel = context.WithCancel(parent)
	s.enqueue = enqueue
	s.request(client.ExternalAPIToken, nil)
}

func (s *ExternalSession) Hide() {
	if s.cancel != nil {
		s.cancel()
	}
	*s = ExternalSession{Client: s.Client}
}

// ResolveLAN runs only on an explicit LAN binding. Network enumeration can
// block independently of private service requests.
func (s *ExternalSession) ResolveLAN(lookup func() string, post func(func())) {
	if lookup == nil || s.ctx == nil || s.ctx.Err() != nil || s.LANAddress != "" {
		return
	}
	scope := s.ctx
	go func() {
		address := lookup()
		post(func() {
			if scope.Err() == nil {
				s.LANAddress = address
			}
		})
	}()
}

// ChangeToken runs only on an explicit action. Rotation requires the existing
// credential and the caller must first collect destructive confirmation.
func (s *ExternalSession) ChangeToken(rotate bool, done func(bool)) {
	if s.ctx == nil || s.ctx.Err() != nil || s.Busy || s.loading || rotate != (s.Token != "") {
		return
	}
	if rotate {
		s.request(s.Client.RotateExternalAPIToken, done)
	} else {
		s.request(s.Client.EnsureExternalAPIToken, done)
	}
}

func (s *ExternalSession) request(action func(context.Context) (api.ExternalAPIToken, error), done func(bool)) {
	scope := s.ctx
	s.Busy, s.loading = done != nil, done == nil
	if !s.enqueue(func(ctx context.Context) func() {
		if scope.Err() != nil {
			return func() {}
		}
		result, err := action(ctx)
		return func() {
			if scope.Err() != nil {
				return
			}
			s.Busy, s.loading, s.Loaded = false, false, true
			if err == nil {
				s.Token = result.Token
			}
			if done != nil {
				done(err == nil)
			}
		}
	}) {
		s.Busy, s.loading = false, false
		if done != nil {
			done(false)
		}
	}
}

func (s *ExternalSession) Bind() port.ExternalSession {
	return port.ExternalSession{ExternalSessionState: &s.ExternalSessionState, ExternalSessionActions: s}
}
