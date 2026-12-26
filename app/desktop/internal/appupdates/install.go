//go:build !unic_client

// The resident Helper registers updates. Only the launcher installs them with MyGo.
package appupdates

import (
	"context"
	"errors"
	"io"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/internal/desktopupdate"
)

// Candidate binds installation consent to one invocation of Install. mygo
// may open the full archive after a verified delta fails to reconstruct.
type Candidate struct {
	Version, Notes string
	update         *mygo.Update
}

type installSource struct{ mygo.UpdateSource }

type attemptKey struct{}

// mygo carries the Install context into each Open, including a fallback.
// Keep consent local to this call even when the candidate is retried.
type installAttempt struct {
	prepare  func(context.Context) error
	cancel   context.CancelFunc
	prepared bool
}

func Check(ctx context.Context, source mygo.UpdateSource) (*Candidate, error) {
	s := &installSource{UpdateSource: source}
	mygo.Updater.SetSource(s)
	up, err := mygo.Updater.Check(ctx)
	if err != nil || up == nil {
		return nil, err
	}
	return &Candidate{Version: up.Version, Notes: up.Notes, update: up}, nil
}

func (c *Candidate) Install(ctx context.Context, prepare func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	attempt := &installAttempt{prepare: prepare, cancel: cancel}
	return c.update.Install(context.WithValue(ctx, attemptKey{}, attempt), nil)
}

func (s *installSource) Open(ctx context.Context, address string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	attempt, ok := ctx.Value(attemptKey{}).(*installAttempt)
	if !ok || attempt.prepare == nil {
		return nil, errors.New("missing installation approval handler")
	}
	if attempt.prepared {
		if daemon, ok := s.UpdateSource.(*desktopupdate.DaemonSource); ok {
			return daemon.OpenFallback(ctx, address)
		}
		return s.UpdateSource.Open(ctx, address)
	}
	f, err := s.UpdateSource.Open(ctx, address)
	if err != nil {
		return nil, err
	}
	if err = attempt.prepare(ctx); err != nil {
		// Prevent mygo from treating declined consent as a retryable delta error.
		attempt.cancel()
		_ = f.Close()
		return nil, err
	}
	attempt.prepared = true
	return f, nil
}
