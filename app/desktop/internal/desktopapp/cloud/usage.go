package cloud

import (
	"context"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/cloudauth"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func (s *Session) UsageLoaded() bool { return !s.UsageFetchedAt.IsZero() }

// StopUsage cancels an offscreen request without evicting the last good value.
func (s *Session) StopUsage() {
	if s.usageCancel != nil {
		s.usageCancel()
		s.usageCancel = nil
		s.usageLastTryAt = time.Time{}
	}
	s.UsageLoading = false
}

func (s *Session) clearUsage() {
	s.StopUsage()
	s.Usage = cloudauth.RelayUsage{}
	s.UsageFailed = false
	s.UsageFetchedAt = time.Time{}
	s.usageLastTryAt = time.Time{}
}

// Observe runs on an owner event while Cloud or Sync is visible. There is no
// recurring quota poll. Only an explicit refresh bypasses the cache limits.
func (s *Session) Observe(parent context.Context, host Host, refresh bool) {
	saved := host.Current()
	dir := profileDir(saved)
	s.load(dir)
	if !ShowsQuota(saved.Config.Sync.Relay) {
		s.clearUsage()
		return
	}
	if !s.SignedIn() || s.Busy() || s.UsageLoading || parent.Err() != nil {
		return
	}
	now := time.Now()
	if !refresh && (now.Sub(s.usageLastTryAt) < 3*time.Second || now.Sub(s.UsageFetchedAt) < 30*time.Second) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	s.usageCancel, s.UsageLoading, s.usageLastTryAt = cancel, true, now
	mgr := s.manager(dir, strings.TrimSpace(saved.Config.DeviceName))
	sess, fetch := s.account, s.FetchUsage
	go func() {
		defer cancel()
		var usage cloudauth.RelayUsage
		var updated cloudauth.Session
		var err error
		if fetch != nil {
			usage, updated, err = fetch(ctx, sess)
		} else {
			if dir == "" {
				_, _ = mgr.SetSession(sess)
			}
			usage, updated, err = mgr.GetRelayUsage(ctx)
		}
		host.Post(func() {
			if parent.Err() == nil && s.usageLastTryAt.Equal(now) {
				s.acceptUsage(host.Current(), dir, sess, updated, usage, err)
			}
		})
	}()
}

func (s *Session) acceptUsage(current *config.State, dir string, sess, updated cloudauth.Session, usage cloudauth.RelayUsage, err error) {
	s.usageCancel, s.UsageLoading = nil, false
	if profileDir(current) != dir || !ShowsQuota(current.Config.Sync.Relay) || !s.account.SameSignIn(sess) {
		s.clearUsage()
		return
	}
	if dir != "" {
		s.Reload(current)
		if !s.SignedIn() || !s.account.SameSignIn(sess) {
			return
		}
	}
	if updated.EffectiveState() != "" {
		if !updated.SameSignIn(sess) {
			s.clearUsage()
			return
		}
		if dir == "" {
			s.account = updated
		}
		if updated.EffectiveState() == cloudauth.SessionStateReauthRequired {
			s.UsageFailed = false
			return
		}
	}
	s.UsageFailed = err != nil
	if err == nil {
		s.Usage, s.UsageFetchedAt = usage, time.Now()
	}
}

func (s *Session) UsageURL() string {
	base, err := cloudauth.ResolveCloudURL(s.account.CloudURL)
	if err != nil || base == "" {
		base = cloudauth.DefaultCloudURL
	}
	return strings.TrimRight(base, "/") + "/account/usage"
}

type Level uint8

const (
	Normal Level = iota
	Warning
	Exhausted
)

type Quota struct {
	Percent             float64
	Remaining, MaxBytes int64
	Level               Level
}

func (s *Session) Quota() Quota {
	u := s.Usage
	q := Quota{Remaining: u.RemainingBytes, MaxBytes: u.MaxTransferBytes}
	if q.MaxBytes <= 0 && s.account.DeviceCredential != nil {
		q.MaxBytes = s.account.DeviceCredential.MaxTransferBytes
	}
	if q.MaxBytes <= 0 {
		q.MaxBytes = 25 << 20
	}
	if q.Remaining == 0 && u.QuotaBytes > u.UsedBytes {
		q.Remaining = u.QuotaBytes - u.UsedBytes
	}
	q.Remaining = max(0, q.Remaining)
	if u.QuotaBytes > 0 {
		q.Percent = min(100, float64(u.UsedBytes)*100/float64(u.QuotaBytes))
		if q.Percent >= 100 || q.Remaining == 0 {
			q.Level = Exhausted
		} else if q.Percent >= 80 {
			q.Level = Warning
		}
	}
	return q
}

func (s *Session) Indicator(relay config.RelaySync) Level {
	if s.ReauthRequired() {
		return Warning
	}
	if ShowsQuota(relay) && s.SignedIn() && s.UsageLoaded() {
		q := s.Quota()
		if q.Level == Exhausted {
			return Exhausted
		}
		if q.Percent >= 90 {
			return Warning
		}
	}
	return Normal
}
