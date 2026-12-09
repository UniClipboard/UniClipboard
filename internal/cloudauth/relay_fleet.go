package cloudauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
)

const relayDirectoryTTL = 5 * time.Minute

type relayCredentialRequest struct {
	origin  string
	drain   bool
	primary bool
}

// RelayDiscovery is the authenticated Cloud directory used for new deliveries.
type RelayDiscovery struct {
	RecommendedOrigin string   `json:"relay_url,omitempty"`
	TrustedOrigins    []string `json:"trusted_relay_origins"`
	OriginsExpireAtMs int64    `json:"trusted_relay_origins_expires_at_ms,omitempty"`
}

func (d RelayDiscovery) validated(now time.Time) RelayDiscovery {
	if d.TrustedOrigins == nil {
		return RelayDiscovery{}
	}
	origins := make([]string, 0, len(d.TrustedOrigins))
	for _, origin := range d.TrustedOrigins {
		if relayclient.CanonicalOfficialOrigin(origin) && !slices.Contains(origins, origin) {
			origins = append(origins, origin)
		}
	}
	d.TrustedOrigins = origins
	if !slices.Contains(origins, d.RecommendedOrigin) {
		d.RecommendedOrigin = ""
	}
	d.OriginsExpireAtMs = min(d.OriginsExpireAtMs, now.Add(relayDirectoryTTL).UnixMilli())
	return d
}

func (d RelayDiscovery) current(now time.Time) bool {
	return d.TrustedOrigins != nil && now.UnixMilli() < d.OriginsExpireAtMs &&
		d.OriginsExpireAtMs <= now.Add(relayDirectoryTTL).UnixMilli()
}

func credentialOrigin(cred DeviceCredential) string {
	if cred.RelayURL == "" {
		return relayclient.DefaultURL
	}
	norm, _ := NormalizeAdvertisedRelayURL(cred.RelayURL)
	return norm
}

// RelayCredential returns a usable credential bound to origin. Existing
// deliveries can still use it after the discovery directory expires.
func (s Session) RelayCredential(origin string, now time.Time) (DeviceCredential, bool) {
	if s.EffectiveState() != SessionStateActive {
		return DeviceCredential{}, false
	}
	cred, ok := s.RelayCredentials[origin]
	if !ok && s.DeviceCredential != nil {
		cred = *s.DeviceCredential
	}
	if cred.Credential == "" || credentialOrigin(cred) != origin ||
		(cred.ExpiresAtMs > 0 && now.UnixMilli() >= cred.ExpiresAtMs) {
		return DeviceCredential{}, false
	}
	return cred, true
}

func (s *Session) setRelayCredential(cred DeviceCredential, primary bool) {
	origin := credentialOrigin(cred)
	if s.RelayCredentials == nil {
		s.RelayCredentials = make(map[string]DeviceCredential)
	}
	if primary && s.DeviceCredential != nil {
		previous := credentialOrigin(*s.DeviceCredential)
		s.RelayCredentials[previous] = *s.DeviceCredential
	}
	if primary || (s.DeviceCredential != nil && credentialOrigin(*s.DeviceCredential) == origin) {
		s.DeviceCredential = cred.clone()
		delete(s.RelayCredentials, origin)
		return
	}
	s.RelayCredentials[origin] = *cred.clone()
}

// RelayDirectory returns a private snapshot of fresh official origins. Known
// directories that cannot be refreshed still disable new deliveries.
func (m *Manager) RelayDirectory(ctx context.Context, refresh bool) (string, []string, bool) {
	cur, ok := m.Current()
	if !ok || cur.EffectiveState() != SessionStateActive {
		return "", nil, false
	}
	discovery := cur.RelayDiscovery
	if !discovery.current(m.now()) && refresh {
		updated, _ := m.EnsureRelayDiscovery(ctx)
		if updated.TrustedOrigins != nil {
			discovery = updated
		} else if cur, ok = m.Current(); ok {
			discovery = cur.RelayDiscovery
		}
	}
	if discovery.current(m.now()) {
		return discovery.RecommendedOrigin, discovery.TrustedOrigins, true
	}
	return "", nil, discovery.TrustedOrigins != nil
}

// EnsureRelayDiscovery refreshes the directory without rotating the Cloud
// session unless its access token requires renewal.
func (m *Manager) EnsureRelayDiscovery(ctx context.Context) (RelayDiscovery, error) {
	var discovery RelayDiscovery
	var revoked bool
	err := m.withLock(func() error {
		cur, ok, err := m.loadLocked()
		if err != nil || !ok || cur.EffectiveState() != SessionStateActive {
			return err
		}
		discovery = cur.RelayDiscovery
		if discovery.current(m.now()) || m.now().Before(m.discoveryRetryAt) {
			return nil
		}
		cur, revoked, err = m.refreshRelayDiscoveryLocked(ctx, cur)
		discovery = cur.RelayDiscovery
		return err
	})
	if revoked && m.onRevoked != nil {
		m.onRevoked()
	}
	if !discovery.current(m.now()) {
		discovery.TrustedOrigins = nil
		discovery.RecommendedOrigin = ""
	}
	return discovery, err
}

func (m *Manager) refreshRelayDiscoveryLocked(ctx context.Context, cur Session) (Session, bool, error) {
	httpCli := clientOrDefault(m.httpCli)
	cur, revoked, err := m.ensureAccessTokenLocked(ctx, httpCli, cur, false)
	if err != nil || cur.current(m.now()) {
		return cur, revoked, err
	}
	discovery, apiErr, err := getRelayDiscovery(ctx, httpCli, cur)
	if apiErr != nil && apiErr.Status == http.StatusUnauthorized && !apiErr.IsAuthoritativeRevocation() {
		cur, revoked, err = m.ensureAccessTokenLocked(ctx, httpCli, cur, true)
		if err != nil || cur.current(m.now()) {
			return cur, revoked, err
		}
		discovery, apiErr, err = getRelayDiscovery(ctx, httpCli, cur)
	}
	if isAuthoritativeRevocation(err) {
		saved, saveErr := m.markReauthRequiredLocked(cur)
		return saved, true, errors.Join(err, saveErr)
	}
	if err != nil {
		m.discoveryRetryAt = m.now().Add(time.Second)
		if apiErr != nil && apiErr.Status == http.StatusNotFound && cur.TrustedOrigins == nil {
			m.discoveryRetryAt = m.now().Add(relayDirectoryTTL)
			return cur, false, nil
		}
		return cur, false, err
	}
	cur.RelayDiscovery = discovery.validated(m.now())
	return cur, false, m.saveLocked(cur)
}

func getRelayDiscovery(ctx context.Context, httpCli *http.Client, cur Session) (RelayDiscovery, *APIError, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cur.CloudURL+"/api/v1/device-credentials/relay/discovery", http.NoBody)
	if err != nil {
		return RelayDiscovery{}, nil, errors.New("invalid Cloud discovery request")
	}
	req.Header.Set("Authorization", "Bearer "+cur.AccessToken)
	resp, err := doCloudRequest(httpCli, cur.CloudURL, req)
	if err != nil {
		return RelayDiscovery{}, nil, errors.New("cloud relay discovery request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONRespBytes))
	if err != nil {
		return RelayDiscovery{}, nil, errors.New("failed to read Cloud relay discovery")
	}
	if resp.StatusCode != http.StatusOK {
		apiErr := &APIError{Status: resp.StatusCode, Code: parseCloudErrorCode(body), Op: "cloud relay discovery"}
		return RelayDiscovery{}, apiErr, apiErr
	}
	var discovery RelayDiscovery
	if err := json.Unmarshal(body, &discovery); err != nil || discovery.TrustedOrigins == nil {
		return RelayDiscovery{}, nil, errors.New("cloud returned invalid relay discovery")
	}
	return discovery, nil, nil
}

// EnsureRelayCredential obtains or rotates a Cloud credential for one trusted
// origin. A rejected credential can be replaced at most once per cooldown.
func (m *Manager) EnsureRelayCredential(ctx context.Context, origin, rejected string) (bool, error) {
	return m.ensureRelayCredential(ctx, relayCredentialRequest{origin: origin}, rejected)
}

// EnsureDrainingRelayCredential renews an origin previously used by this
// profile for settling an existing delivery. Cloud checks the node and family.
func (m *Manager) EnsureDrainingRelayCredential(ctx context.Context, origin, rejected string) (bool, error) {
	return m.ensureRelayCredential(ctx, relayCredentialRequest{origin: origin, drain: true}, rejected)
}

// HandleFleetRelayUnauthorized retries with a credential for the same origin.
// A former mailbox can renew only after Cloud confirms that it is draining.
func (m *Manager) HandleFleetRelayUnauthorized(ctx context.Context, origin, rejected string) bool {
	_, trusted, _ := m.RelayDirectory(ctx, true)
	allowed, _ := m.ensureRelayCredential(ctx, relayCredentialRequest{
		origin: origin,
		drain:  trusted != nil && !slices.Contains(trusted, origin),
	}, rejected)
	return allowed
}

func (m *Manager) ensureRelayCredential(ctx context.Context, target relayCredentialRequest, rejected string) (bool, error) {
	var allowed, revoked bool
	err := m.withLock(func() error {
		cur, ok, err := m.loadLocked()
		if err != nil || !ok || cur.EffectiveState() != SessionStateActive {
			return err
		}
		now := m.now()
		cred, usable := cur.RelayCredential(target.origin, now)
		if usable && ((rejected == "" && (cred.RotateAfterMs <= 0 || now.UnixMilli() < cred.RotateAfterMs)) ||
			(rejected != "" && cred.Credential != rejected)) {
			allowed = true
			return nil
		}
		trusted := slices.Contains(cur.TrustedOrigins, target.origin)
		_, known := cur.RelayCredentials[target.origin]
		if !cur.current(now) || (!target.drain && !trusted) ||
			(target.drain && (trusted || (!known && (cur.DeviceCredential == nil || credentialOrigin(*cur.DeviceCredential) != target.origin)))) {
			allowed = usable && rejected == ""
			return nil
		}
		if rejected != "" && !m.admitUnauthorizedRetry(rejected, now) {
			return nil
		}
		_, _, revoked, err = m.provisionLocked(ctx, cur, target)
		allowed = err == nil || (usable && rejected == "" && !revoked)
		return err
	})
	if revoked && m.onRevoked != nil {
		m.onRevoked()
	}
	return allowed, err
}
