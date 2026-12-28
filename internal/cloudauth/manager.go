package cloudauth

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"
)

const unauthorizedRetryCooldown = 30 * time.Second

// ManagerOptions configures a cross-process Cloud session and device credential manager.
type ManagerOptions struct {
	HTTPClient *http.Client
	Now        func() time.Time
	DeviceName func() string
	OnRevoked  func()
}

// Manager coordinates cloud-session.json persistence, single-use refresh-token
// rotation, silent device credential rotation, and authoritative revocation
// transitions across concurrent processes (unic / unicd) for a single profile.
type Manager struct {
	profileDir string
	httpCli    *http.Client
	now        func() time.Time
	deviceName func() string
	onRevoked  func()

	opMu sync.Mutex // serializes lockedfile + Cloud rotation/refresh/revoke operations

	snapMu           sync.RWMutex // never held across I/O or network calls
	loaded           bool
	has              bool
	sess             Session
	cooldowns        map[string]time.Time
	discoveryRetryAt time.Time
}

// NewManager constructs a Manager for profileDir.
func NewManager(profileDir string, opts ManagerOptions) *Manager {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	devFn := opts.DeviceName
	if devFn == nil {
		devFn = func() string { return "" }
	}
	return &Manager{
		profileDir: strings.TrimSpace(profileDir),
		httpCli:    opts.HTTPClient,
		now:        nowFn,
		deviceName: devFn,
		onRevoked:  opts.OnRevoked,
		cooldowns:  map[string]time.Time{},
	}
}

func (m *Manager) withLock(fn func() error) error {
	if m.profileDir != "" {
		if err := os.MkdirAll(m.profileDir, 0o700); err != nil {
			return err
		}
		unlock, err := lockedfile.MutexAt(SessionLockPath(m.profileDir)).Lock()
		if err != nil {
			return err
		}
		defer unlock()
	}
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return fn()
}

func (m *Manager) publishSnapshot(s Session, has bool) {
	cp := s.Clone()
	m.snapMu.Lock()
	m.loaded = true
	m.has = has
	m.sess = cp
	m.snapMu.Unlock()
}

func (m *Manager) loadLocked() (Session, bool, error) {
	if m.profileDir == "" {
		m.snapMu.RLock()
		s, has := m.sess.Clone(), m.has
		m.snapMu.RUnlock()
		return s, has, nil
	}
	s, ok, err := LoadSession(m.profileDir)
	if err != nil {
		return Session{}, false, err
	}
	m.publishSnapshot(s, ok)
	return s.Clone(), ok, nil
}

func (m *Manager) saveLocked(s Session) error {
	if m.profileDir != "" {
		if err := SaveSession(m.profileDir, s); err != nil {
			return err
		}
	}
	m.publishSnapshot(s, true)
	return nil
}

func (m *Manager) deleteLocked() error {
	if m.profileDir != "" {
		if err := DeleteSession(m.profileDir); err != nil {
			return err
		}
	}
	m.publishSnapshot(Session{}, false)
	return nil
}

// Current returns a non-blocking snapshot of the latest published Cloud session
// (reading disk once at cold start if never loaded). Safe for hot-path
// credential and admission lookup while remote rotation/refresh is in flight.
func (m *Manager) Current() (Session, bool) {
	m.snapMu.RLock()
	if m.loaded {
		s, has := m.sess.Clone(), m.has
		m.snapMu.RUnlock()
		return s, has
	}
	m.snapMu.RUnlock()

	var loadedSess Session
	var loadedOK bool
	var loadErr error
	if m.profileDir != "" {
		loadedSess, loadedOK, loadErr = LoadSession(m.profileDir)
	}

	m.snapMu.Lock()
	defer m.snapMu.Unlock()
	if !m.loaded {
		if m.profileDir == "" || loadErr == nil {
			m.loaded = true
			m.has = loadedOK
			m.sess = loadedSess.Clone()
		}
	}
	return m.sess.Clone(), m.has
}

// Reload acquires the profile lock, re-reads cloud-session.json from disk, and
// refreshes the in-memory snapshot.
func (m *Manager) Reload() (Session, bool, error) {
	var out Session
	var ok bool
	err := m.withLock(func() error {
		var lerr error
		out, ok, lerr = m.loadLocked()
		return lerr
	})
	return out, ok, err
}

// Status returns a secret-free StatusSnapshot synchronized with disk.
func (m *Manager) Status() (StatusSnapshot, error) {
	s, ok, err := m.Reload()
	if err != nil {
		return StatusSnapshot{}, err
	}
	return s.Status(ok), nil
}

// SetSession persists a freshly signed-in Session under the cross-process lock.
func (m *Manager) SetSession(sess Session) (Session, error) {
	cp := sess.Clone()
	if cp.EffectiveState() == SessionStateActive {
		cp.State = SessionStateActive
	}
	err := m.withLock(func() error {
		return m.saveLocked(cp)
	})
	if err != nil {
		return Session{}, err
	}
	return cp.Clone(), nil
}

// EnsureDeviceCredential ensures the active Cloud session holds a valid,
// non-expired scoped relay device credential, rotating through Cloud when needed.
func (m *Manager) EnsureDeviceCredential(ctx context.Context) (DeviceCredential, Session, error) {
	var cred DeviceCredential
	var sess Session
	var revoked bool
	err := m.withLock(func() error {
		cur, ok, lerr := m.loadLocked()
		if lerr != nil {
			return lerr
		}
		if !ok || cur.EffectiveState() != SessionStateActive {
			return errors.New("no active Unic Cloud session")
		}
		if !cur.NeedsRotation(m.now()) && cur.DeviceCredential != nil {
			cred = *cur.DeviceCredential.clone()
			sess = cur
			return nil
		}
		var rerr error
		cred, sess, revoked, rerr = m.provisionPrimaryLocked(ctx, cur)
		return rerr
	})
	if revoked && m.onRevoked != nil {
		m.onRevoked()
	}
	return cred, sess, err
}

// RotateIfDue checks whether the persisted device credential has entered its
// rotate_after_ms window or expired, and silently rotates it with Cloud if so.
func (m *Manager) RotateIfDue(ctx context.Context) (bool, Session, error) {
	var rotated bool
	var sess Session
	var revoked bool
	err := m.withLock(func() error {
		cur, ok, lerr := m.loadLocked()
		if lerr != nil {
			return lerr
		}
		if !ok || cur.EffectiveState() != SessionStateActive {
			sess = cur
			return nil
		}
		if !cur.NeedsRotation(m.now()) {
			sess = cur
			return nil
		}
		_, updated, rev, perr := m.provisionPrimaryLocked(ctx, cur)
		revoked = rev
		sess = updated
		if perr == nil {
			rotated = true
		}
		return perr
	})
	if revoked && m.onRevoked != nil {
		m.onRevoked()
	}
	return rotated, sess, err
}

// HandleRelayUnauthorized handles a relay control-plane or SSE 401 response.
// Under lock it re-reads disk so an already-rotated sibling credential is
// reused immediately, applies a 30s per-key cooldown, and otherwise silently
// re-issues the device credential (handling authoritative session revocation).
func (m *Manager) HandleRelayUnauthorized(ctx context.Context, rejectedKey string) (bool, Session, error) {
	var rotated bool
	var sess Session
	var revoked bool
	err := m.withLock(func() error {
		cur, ok, lerr := m.loadLocked()
		if lerr != nil {
			return lerr
		}
		if !ok || cur.EffectiveState() != SessionStateActive {
			sess = cur
			return nil
		}
		now := m.now()
		// Another worker/process may have already rotated to a newer credential.
		if cur.HasActiveCredential(now) && rejectedKey != "" && cur.DeviceCredential.Credential != rejectedKey {
			sess = cur
			rotated = true
			return nil
		}
		if !m.admitUnauthorizedRetry(rejectedKey, now) {
			sess = cur
			return nil
		}
		_, updated, rev, perr := m.provisionLocked(ctx, cur, relayCredentialRequest{primary: true})
		revoked = rev
		sess = updated
		if perr == nil {
			rotated = true
		}
		return perr
	})
	if revoked && m.onRevoked != nil {
		m.onRevoked()
	}
	return rotated, sess, err
}

func (m *Manager) admitUnauthorizedRetry(rejectedKey string, now time.Time) bool {
	if now.Before(m.cooldowns[rejectedKey]) {
		return false
	}
	for key, until := range m.cooldowns {
		if !now.Before(until) {
			delete(m.cooldowns, key)
		}
	}
	m.cooldowns[rejectedKey] = now.Add(unauthorizedRetryCooldown)
	return true
}

// ClearDeviceCredential revokes any active session-bound device credential
// on Cloud (best-effort) and clears DeviceCredential locally under lock while
// preserving the signed-in OAuth session.
func (m *Manager) ClearDeviceCredential(ctx context.Context) error {
	var revoked bool
	err := m.withLock(func() error {
		cur, ok, lerr := m.loadLocked()
		if lerr != nil || !ok {
			return lerr
		}
		if cur.EffectiveState() != SessionStateActive || (cur.DeviceCredential == nil && len(cur.RelayCredentials) == 0) {
			return nil
		}
		updated, rev := m.revokeDeviceCredentialLocked(ctx, cur)
		revoked = rev
		if rev {
			return nil
		}
		updated.DeviceCredential = nil
		updated.RelayCredentials = nil
		return m.saveLocked(updated)
	})
	if revoked && m.onRevoked != nil {
		m.onRevoked()
	}
	return err
}

// Logout revokes the device credentials and Cloud refresh session best-effort
// and deletes the persisted session file under lock.
func (m *Manager) Logout(ctx context.Context) error {
	return m.withLock(func() error {
		cur, ok, lerr := m.loadLocked()
		if lerr != nil {
			return lerr
		}
		if ok && cur.EffectiveState() == SessionStateActive {
			// Revoke the family first, including any unacknowledged successor.
			// Reserve part of the remaining deadline for an independent DELETE
			// if the family request stalls without reaching Cloud.
			remote, cancel := context.WithTimeout(ctx, defaultHTTPTimeout)
			defer cancel()
			deadline, _ := remote.Deadline()
			remaining := time.Until(deadline)
			family, stop := context.WithTimeout(remote, remaining-min(remaining/3, 2*time.Second))
			_ = Logout(family, m.httpCli, cur)
			stop()
			_ = RevokeDeviceCredentials(remote, m.httpCli, cur)
		}
		return m.deleteLocked()
	})
}

// DeleteAccount permanently deletes the signed-in Unic Cloud account
// via POST /api/v1/account/delete with {"confirm":true}. It only removes the
// local session file after Cloud confirms deletion with HTTP 204. A 401
// response is never treated as deletion confirmation; instead, standard token
// refresh and authoritative revocation handling are applied.
func (m *Manager) DeleteAccount(ctx context.Context) error {
	var revoked bool
	err := m.withLock(func() error {
		cur, ok, lerr := m.loadLocked()
		if lerr != nil {
			return lerr
		}
		if !ok || cur.EffectiveState() != SessionStateActive {
			return errors.New("no active Unic Cloud session")
		}
		httpCli := clientOrDefault(m.httpCli)
		cur, rev, err := m.ensureAccessTokenLocked(ctx, httpCli, cur.Clone(), false)
		if err != nil {
			revoked = rev
			return err
		}
		cloudURL, cerr := ResolveCloudURL(cur.CloudURL)
		if cerr != nil {
			return cerr
		}
		apiErr, derr := deleteAccount(ctx, httpCli, cloudURL, cur.AccessToken)
		if derr != nil && apiErr != nil && apiErr.IsAuthoritativeRevocation() {
			_, _ = m.markReauthRequiredLocked(cur)
			revoked = true
			return derr
		}
		if derr != nil && apiErr != nil && apiErr.Status == http.StatusUnauthorized && strings.TrimSpace(cur.RefreshToken) != "" {
			var rerr error
			cur, rev, rerr = m.ensureAccessTokenLocked(ctx, httpCli, cur, true)
			if rerr != nil {
				revoked = rev
				return rerr
			}
			apiErr, derr = deleteAccount(ctx, httpCli, cloudURL, cur.AccessToken)
			if derr != nil && apiErr != nil && apiErr.IsAuthoritativeRevocation() {
				_, _ = m.markReauthRequiredLocked(cur)
				revoked = true
				return derr
			}
		}
		if derr != nil {
			return derr
		}
		return m.deleteLocked()
	})
	if revoked && m.onRevoked != nil {
		m.onRevoked()
	}
	return err
}

// GetRelayUsage fetches the signed-in account's monthly hybrid relay usage
// from Unic Cloud GET /api/relay/v2/usage, refreshing the OAuth access
// token if needed and handling authoritative session revocation.
func (m *Manager) GetRelayUsage(ctx context.Context) (RelayUsage, Session, error) {
	var sess Session
	httpCli := clientOrDefault(m.httpCli)
	// Keep the usage GET outside the profile lock. Refresh and revocation
	// still serialize with other session mutations.
	loadSession := func(forceRefresh bool, rejected bool) error {
		var revoked bool
		err := m.withLock(func() error {
			cur, ok, err := m.loadLocked()
			if err != nil {
				return err
			}
			if !ok || cur.EffectiveState() != SessionStateActive ||
				(sess.EffectiveState() != "" && !sess.SameSignIn(cur)) {
				return errors.New("no matching active Unic Cloud session")
			}
			if rejected {
				if cur.AccessToken != sess.AccessToken {
					return nil
				}
				sess, err = m.markReauthRequiredLocked(cur)
				revoked = err == nil
				return err
			}
			sess, revoked, err = m.ensureAccessTokenLocked(ctx, httpCli, cur, forceRefresh && cur.AccessToken == sess.AccessToken)
			return err
		})
		if revoked && m.onRevoked != nil {
			m.onRevoked()
		}
		return err
	}
	if err := loadSession(false, false); err != nil {
		return RelayUsage{}, sess, err
	}
	cloudURL, err := ResolveCloudURL(sess.CloudURL)
	if err != nil {
		return RelayUsage{}, sess, err
	}
	usage, apiErr, err := getRelayUsage(ctx, httpCli, cloudURL, sess.AccessToken)
	if apiErr != nil && apiErr.Status == http.StatusUnauthorized && !apiErr.IsAuthoritativeRevocation() {
		if err := loadSession(true, false); err != nil {
			return RelayUsage{}, sess, err
		}
		usage, apiErr, err = getRelayUsage(ctx, httpCli, cloudURL, sess.AccessToken)
	}
	if err != nil {
		if apiErr != nil && apiErr.IsAuthoritativeRevocation() {
			_ = loadSession(false, true)
		}
		return RelayUsage{}, sess, err
	}
	cur, ok, err := m.Reload()
	if err != nil {
		return RelayUsage{}, sess, err
	}
	if !ok || cur.EffectiveState() != SessionStateActive || !sess.SameSignIn(cur) {
		return RelayUsage{}, cur, errors.New("the Unic Cloud session changed during the usage request")
	}
	if cur.DeviceCredential != nil && cur.DeviceCredential.MaxTransferBytes > 0 {
		usage.MaxTransferBytes = cur.DeviceCredential.MaxTransferBytes
	}
	usage.FetchedAtMs = m.now().UnixMilli()
	return usage, cur, nil
}

func (m *Manager) ensureAccessTokenLocked(ctx context.Context, httpCli *http.Client, cur Session, force bool) (Session, bool, error) {
	now := m.now()
	needsRefresh := force || cur.RefreshRequestID != "" || strings.TrimSpace(cur.AccessToken) == "" ||
		(cur.AccessExpiresAtMs > 0 && now.Add(accessRefreshSkew).UnixMilli() >= cur.AccessExpiresAtMs)
	if !needsRefresh {
		return cur, false, nil
	}
	if err := ctx.Err(); err != nil {
		return cur, false, err
	}
	// Keep the original token and request ID together across ambiguous failures.
	// Every owner reloads this pair under the profile lock before retrying.
	if cur.RefreshRequestID == "" {
		id, err := randomBase64URL(32)
		if err != nil {
			return cur, false, err
		}
		cur.RefreshRequestID = id
		if err := m.saveLocked(cur); err != nil {
			return cur, false, err
		}
	}
	refreshed, err := finishRefresh(ctx, httpCli, cur)
	if err != nil {
		if isAuthoritativeRevocation(err) {
			if saved, serr := m.markReauthRequiredLocked(cur); serr == nil {
				return saved, true, err
			}
			return cur, true, err
		}
		return cur, false, err
	}
	// Commit the successor and remove the pending ID in the same atomic write.
	if serr := m.saveLocked(refreshed); serr != nil {
		return cur, false, serr
	}
	return refreshed, false, nil
}

// Once dispatched, rotation belongs to the locked session, not the originating
// screen or relay query. Respect the caller's deadline and bound shutdown even
// when the caller supplied no deadline.
func finishRefresh(ctx context.Context, cli *http.Client, cur Session) (Session, error) {
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	deadline := time.Now().Add(8 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	rotation, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	defer cancel()
	return Refresh(rotation, cli, cur)
}

func (m *Manager) revokeDeviceCredentialLocked(ctx context.Context, sess Session) (Session, bool) {
	httpCli := clientOrDefault(m.httpCli)
	cur, rev, err := m.ensureAccessTokenLocked(ctx, httpCli, sess.Clone(), false)
	if rev {
		return cur, true
	}
	if err != nil || strings.TrimSpace(cur.AccessToken) == "" {
		return cur, false
	}
	cloudURL, cerr := ResolveCloudURL(cur.CloudURL)
	if cerr != nil {
		return cur, false
	}
	apiErr, _ := deleteDeviceCredential(ctx, httpCli, cloudURL, cur.AccessToken)
	if apiErr != nil && apiErr.Status == http.StatusUnauthorized && !apiErr.IsAuthoritativeRevocation() {
		cur, rev, err = m.ensureAccessTokenLocked(ctx, httpCli, cur, true)
		if err != nil {
			return cur, rev
		}
		apiErr, _ = deleteDeviceCredential(ctx, httpCli, cloudURL, cur.AccessToken)
	}
	if apiErr.IsAuthoritativeRevocation() {
		if saved, serr := m.markReauthRequiredLocked(cur); serr == nil {
			return saved, true
		}
		return cur, true
	}
	return cur, false
}

func (m *Manager) provisionPrimaryLocked(ctx context.Context, cur Session) (DeviceCredential, Session, bool, error) {
	target := relayCredentialRequest{primary: true}
	if cur.TrustedOrigins == nil {
		cred, updated, revoked, err := m.provisionLocked(ctx, cur, target)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != "relay_origin_unavailable" {
			return cred, updated, revoked, err
		}
		cur = updated
	}
	if !cur.current(m.now()) {
		var revoked bool
		var err error
		cur, revoked, err = m.refreshRelayDiscoveryLocked(ctx, cur)
		if err != nil {
			return DeviceCredential{}, cur, revoked, err
		}
	}
	target.origin = cur.RecommendedOrigin
	if target.origin == "" || !cur.current(m.now()) {
		return DeviceCredential{}, cur, false, errors.New("no available Cloud-recommended relay")
	}
	return m.provisionLocked(ctx, cur, target)
}

func (m *Manager) provisionLocked(ctx context.Context, sess Session, target relayCredentialRequest) (DeviceCredential, Session, bool, error) {
	httpCli := clientOrDefault(m.httpCli)
	cur, rev, err := m.ensureAccessTokenLocked(ctx, httpCli, sess.Clone(), false)
	if err != nil {
		return DeviceCredential{}, cur, rev, err
	}

	cloudURL, err := ResolveCloudURL(cur.CloudURL)
	if err != nil {
		return DeviceCredential{}, cur, false, err
	}
	label := resolveDeviceName(firstNonEmpty(m.deviceName(), cur.DeviceName))
	cred, apiErr, err := postDeviceCredential(ctx, httpCli, cloudURL, cur.AccessToken, label, target)
	if err != nil && apiErr != nil && apiErr.IsAuthoritativeRevocation() {
		if saved, serr := m.markReauthRequiredLocked(cur); serr == nil {
			return DeviceCredential{}, saved, true, err
		}
		return DeviceCredential{}, cur, true, err
	}
	if err != nil && apiErr != nil && apiErr.Status == http.StatusUnauthorized && strings.TrimSpace(cur.RefreshToken) != "" {
		var rerr error
		cur, rev, rerr = m.ensureAccessTokenLocked(ctx, httpCli, cur, true)
		if rerr != nil {
			return DeviceCredential{}, cur, rev, rerr
		}
		cred, apiErr, err = postDeviceCredential(ctx, httpCli, cloudURL, cur.AccessToken, label, target)
		if err != nil && apiErr != nil && apiErr.IsAuthoritativeRevocation() {
			if saved, serr := m.markReauthRequiredLocked(cur); serr == nil {
				return DeviceCredential{}, saved, true, err
			}
			return DeviceCredential{}, cur, true, err
		}
	}
	if err != nil {
		return DeviceCredential{}, cur, false, err
	}
	cur.State = SessionStateActive
	cur.setRelayCredential(cred, target.primary)
	if serr := m.saveLocked(cur); serr != nil {
		return DeviceCredential{}, cur, false, serr
	}
	return cred, cur, false, nil
}

func (m *Manager) markReauthRequiredLocked(sess Session) (Session, error) {
	revokedSess := Session{
		State:        SessionStateReauthRequired,
		CloudURL:     sess.CloudURL,
		DeviceName:   sess.DeviceName,
		User:         sess.User,
		SignedInAtMs: sess.SignedInAtMs,
	}
	err := m.saveLocked(revokedSess)
	return revokedSess, err
}

func isAuthoritativeRevocation(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsAuthoritativeRevocation()
}
