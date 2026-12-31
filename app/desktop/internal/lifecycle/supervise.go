package lifecycle

import (
	"context"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

// Supervisor reads the host's service snapshot under its transition lock.
// Health checks run outside that lock. Only an owned process has an exit pipe.
type Supervisor struct {
	Client  *api.Client
	Current func() (owned *Process, adapters *Adapters, wanted bool)
	Pause   func()
	Start   func(context.Context) error
}

const (
	supervisePollInterval = 2 * time.Second
	superviseRetryMax     = 30 * time.Second
)

func (s Supervisor) Run(ctx context.Context) {
	s.superviseWith(ctx, supervisePollInterval, superviseRetryMax)
}

func (s Supervisor) superviseWith(ctx context.Context, poll, maxBackoff time.Duration) {
	if poll <= 0 {
		poll = supervisePollInterval
	}
	if maxBackoff < poll {
		maxBackoff = poll
	}
	retryDelay := poll
	timer := time.NewTimer(poll)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if s.step(ctx) {
				timer.Reset(retryDelay)
				retryDelay = min(retryDelay*2, maxBackoff)
			} else {
				retryDelay = poll
				timer.Reset(poll)
			}
		}
	}
}

func (s Supervisor) step(ctx context.Context) (startFailed bool) {
	owned, adapters, wanted := s.Current()
	if !wanted || ctx.Err() != nil {
		return false
	}
	if adapters != nil {
		if !adapters.Failed() && !s.serviceFailed(ctx, owned) || ctx.Err() != nil {
			return false
		}
		s.Pause()
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	return s.Start(ctx) != nil
}

func (s Supervisor) serviceFailed(ctx context.Context, service *Process) bool {
	if service != nil {
		select {
		case <-service.Done():
			return true
		default:
			return false
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	_, err := s.Client.Service(ctx)
	cancel()
	return err != nil
}
