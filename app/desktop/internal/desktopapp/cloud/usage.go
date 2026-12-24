package cloud

import (
	"context"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cloud"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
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
	s.Usage = port.Usage{}
	s.UsageFailed = false
	s.UsageFetchedAt = time.Time{}
	s.usageLastTryAt = time.Time{}
}

// Observe runs on an owner event while Cloud or Sync is visible. There is no
// recurring quota poll. Only an explicit refresh bypasses the cache limits.
func (s *Session) Observe(parent context.Context, host port.Host, refresh bool) {
	saved := s.Current()
	dir := profileDir(saved)
	s.load(dir)
	if !port.ShowsQuota(settings.RelayView(saved.Config.Sync.Relay)) {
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
				s.acceptUsage(s.Current(), dir, sess, updated, usage, err)
			}
		})
	}()
}

func (s *Session) acceptUsage(current *config.State, dir string, sess, updated cloudauth.Session, usage cloudauth.RelayUsage, err error) {
	s.usageCancel, s.UsageLoading = nil, false
	if profileDir(current) != dir || !port.ShowsQuota(settings.RelayView(current.Config.Sync.Relay)) || !s.account.SameSignIn(sess) {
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
		s.Usage, s.UsageFetchedAt = port.Usage{Tier: usage.Tier, PeriodEnd: usage.PeriodEnd, QuotaBytes: usage.QuotaBytes, UsedBytes: usage.UsedBytes, RemainingBytes: usage.RemainingBytes, MaxTransferBytes: usage.MaxTransferBytes}, time.Now()
	}
}

func (s *Session) UsageURL() string {
	base, err := cloudauth.ResolveCloudURL(s.account.CloudURL)
	if err != nil || base == "" {
		base = cloudauth.DefaultCloudURL
	}
	return strings.TrimRight(base, "/") + "/account/usage"
}

func (s *Session) Quota() port.Quota {
	u := s.Usage
	q := port.Quota{Remaining: u.RemainingBytes, MaxBytes: u.MaxTransferBytes}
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
			q.Level = port.Exhausted
		} else if q.Percent >= 80 {
			q.Level = port.Warning
		}
	}
	return q
}

func (s *Session) Indicator(relay model.Relay) port.Level {
	if s.ReauthRequired() {
		return port.Warning
	}
	if port.ShowsQuota(relay) && s.SignedIn() && s.UsageLoaded() {
		q := s.Quota()
		if q.Level == port.Exhausted {
			return port.Exhausted
		}
		if q.Percent >= 90 {
			return port.Warning
		}
	}
	return port.Normal
}
