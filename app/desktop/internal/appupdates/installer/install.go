//go:build !unic_client

// Package installer binds the native updater to one consent decision per attempt.
package installer

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"runtime"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/internal/desktopupdate"
)

// Candidate binds installation consent to one invocation of Install. mygo
// may open the full archive after a verified delta fails to reconstruct.
type Candidate struct {
	Version, Notes string
	update         *mygo.Update
}

type source interface {
	mygo.UpdateSource
	TransferSizes(address string) (patch, full int64)
}

type installSource struct{ source }

type attemptKey struct{}

// mygo carries the Install context into each Open, including a fallback.
// Keep consent local to this call even when the candidate is retried.
type installAttempt struct {
	prepare                  func(context.Context) error
	cancel                   context.CancelFunc
	prepared                 bool
	selected, last, fallback string
	verifiedBytes, fullBytes int64
}

func Check(ctx context.Context, src source) (*Candidate, error) {
	s := &installSource{source: src}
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
	err := c.update.Install(context.WithValue(ctx, attemptKey{}, attempt), nil)
	attempt.log(c.Version, err)
	return err
}

func (s *installSource) Open(ctx context.Context, address string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	attempt, ok := ctx.Value(attemptKey{}).(*installAttempt)
	if !ok || attempt.prepare == nil {
		return nil, errors.New("missing installation approval handler")
	}
	patch, full := s.TransferSizes(address)
	open := s.source.Open
	if daemon, ok := s.source.(*desktopupdate.DaemonSource); ok && attempt.prepared {
		open = daemon.OpenFallback
	}
	f, err := open(ctx, address)
	attempt.recordTransfer(patch, full, err)
	if err != nil || attempt.prepared {
		return f, err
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

// Both sources verify the complete payload before returning it. An index
// rejection happens after the signed patch has already been downloaded.
func (a *installAttempt) recordTransfer(patch, full int64, err error) {
	a.fullBytes = full
	a.last = "full"
	if patch > 0 {
		a.last = "delta"
		switch {
		case err == nil:
			a.verifiedBytes += patch
		case errors.Is(err, desktopupdate.ErrDeltaIndex):
			a.verifiedBytes += patch
			a.fallback = "delta_index"
		default:
			a.fallback = "delta_download_or_verification"
		}
	} else if err == nil {
		a.verifiedBytes += full
	}
	if a.selected == "" {
		a.selected = a.last
	}
}

// stderr is the Update role's private update.log. Keep arbitrary error text,
// local paths and download addresses out of these records.
func (a *installAttempt) log(version string, err error) {
	result := "installed"
	switch {
	case errors.Is(err, context.Canceled):
		result = "cancelled"
	case err != nil:
		result = "failed"
	case runtime.GOOS == "darwin":
		result = "staged"
	}
	reason := ""
	if a.selected == "delta" && a.last == "full" {
		reason = a.fallback
		if reason == "" {
			reason = "delta_apply"
		}
	}
	slog.New(slog.NewJSONHandler(os.Stderr, nil)).Info("desktop_update_install",
		"from", mygo.App.Version(), "to", version, "selected", a.selected, "last", a.last,
		"verifiedBytes", a.verifiedBytes, "fullBytes", a.fullBytes,
		"fallbackReason", reason, "result", result)
}
