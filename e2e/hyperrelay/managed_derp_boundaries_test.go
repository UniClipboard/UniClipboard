package hyperrelay

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestManagedDERPDiscoveryFailures(t *testing.T) {
	bin := os.Getenv("UNIC_MANAGED_DERP_E2E_BIN")
	if bin == "" {
		t.Skip("set UNIC_MANAGED_DERP_E2E_BIN to the built binaries")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	t.Cleanup(cancel)
	dir := t.TempDir()
	cert, key := managedCertificate(t, dir)
	pair, err := tls.LoadX509KeyPair(cert, key)
	require(t, "load the redirect fixture certificate", err)
	stack := managedRelay{bin: bin, dir: dir, certificate: cert, accessKey: hex.EncodeToString(randomBytes(t, 32))}
	for _, name := range []string{"same-origin-redirect", "cross-origin-redirect"} {
		t.Run(name, func(t *testing.T) {
			redirectStack := stack
			redirectStack.origin = serveDiscoveryRedirect(t, pair, name == "cross-origin-redirect", stack.accessKey)
			profile := redirectStack.newProfile(t, name, stack.accessKey)
			profile.start(ctx, t, true)
			expectManagedFailure(ctx, t, profile, "redirect_rejected")
		})
	}
	t.Run("malformed-map", func(t *testing.T) {
		badMapStack := stack
		badMapStack.origin = serveMalformedMap(t, pair, stack.accessKey)
		profile := badMapStack.newProfile(t, "malformed-map", stack.accessKey)
		profile.start(ctx, t, true)
		expectManagedFailure(ctx, t, profile, "invalid_map")
	})
	t.Run("untrusted-tls", func(t *testing.T) {
		var requests atomic.Int64
		target := serveBoundaryTLS(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			w.WriteHeader(http.StatusBadGateway)
		}))
		untrustedStack := stack
		untrustedStack.origin = target.URL
		profile := untrustedStack.newProfile(t, "untrusted-tls", stack.accessKey)
		profile.start(ctx, t, true)
		expectManagedFailure(ctx, t, profile, "tls_verification_failed")
		if requests.Load() != 0 {
			t.Fatal("the untrusted TLS server handled a request")
		}
		t.Log("PASS TLS rejection happened before any HTTP request")
	})
}

func serveBoundaryTLS(t *testing.T, pair *tls.Certificate, handler http.Handler) *httptest.Server {
	t.Helper()
	s := httptest.NewUnstartedServer(handler)
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	if pair != nil {
		s.TLS = &tls.Config{Certificates: []tls.Certificate{*pair}, MinVersion: tls.VersionTLS12}
	}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func serveDiscoveryRedirect(t *testing.T, pair tls.Certificate, crossOrigin bool, key string) string {
	t.Helper()
	var discovery, target, targetCredentials atomic.Int64
	targetHandler := func(w http.ResponseWriter, r *http.Request) {
		target.Add(1)
		if r.Header.Get("X-Unic-Relay-Key") != "" {
			targetCredentials.Add(1)
		}
		w.WriteHeader(http.StatusBadGateway)
	}
	location := "/redirect-destination"
	if crossOrigin {
		otherOrigin := serveBoundaryTLS(t, &pair, http.HandlerFunc(targetHandler))
		location = otherOrigin.URL + location
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/relay/discovery", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Unic-Relay-Key") == key {
			discovery.Add(1)
		}
		http.Redirect(w, r, location, http.StatusFound)
	})
	mux.HandleFunc("/redirect-destination", targetHandler)
	origin := serveBoundaryTLS(t, &pair, mux)
	t.Cleanup(func() {
		if discovery.Load() != 1 || target.Load() != 0 || targetCredentials.Load() != 0 {
			t.Errorf("redirect isolation failed: authenticated_discovery=%d target_requests=%d target_credentials=%d", discovery.Load(), target.Load(), targetCredentials.Load())
			return
		}
		t.Log("PASS configured origin authenticated once, redirect target requests=0, target credentials=0")
	})
	return origin.URL
}

func serveMalformedMap(t *testing.T, pair tls.Certificate, key string) string {
	t.Helper()
	var discovery, maps, mapCredentials, enrollment atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/relay/discovery", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Unic-Relay-Key") == key {
			discovery.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"version":1,"managed_derp":{"region_id":901,"map_path":"/v1/p2p/derpmap.json","enrollment_path":"/v1/p2p/nodes"}}`)
	})
	mux.HandleFunc("/v1/p2p/derpmap.json", func(w http.ResponseWriter, r *http.Request) {
		maps.Add(1)
		if r.Header.Get("X-Unic-Relay-Key") != "" {
			mapCredentials.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"Regions":`)
	})
	mux.HandleFunc("/v1/p2p/nodes", func(w http.ResponseWriter, _ *http.Request) {
		enrollment.Add(1)
		w.WriteHeader(http.StatusForbidden)
	})
	origin := serveBoundaryTLS(t, &pair, mux)
	t.Cleanup(func() {
		if discovery.Load() != 1 || maps.Load() != 1 || mapCredentials.Load() != 0 || enrollment.Load() != 0 {
			t.Errorf("map rejection failed: authenticated_discovery=%d map_requests=%d map_credentials=%d enrollment_requests=%d",
				discovery.Load(), maps.Load(), mapCredentials.Load(), enrollment.Load())
			return
		}
		t.Log("PASS malformed map requested without credentials, enrollment requests=0")
	})
	return origin.URL
}

func expectManagedFailure(ctx context.Context, t *testing.T, profile managedProfile, errorCode string) {
	t.Helper()
	var last api.Status
	defer func() {
		if t.Failed() && last.DERP != nil {
			t.Logf("last DERP state: mode=%s enrollment=%s error=%s", last.DERP.EffectiveMode, last.DERP.EnrollmentState, last.DERP.ErrorCode)
		}
	}()
	waitManaged(ctx, t, "safe managed DERP error "+errorCode, func(probe context.Context) bool {
		var err error
		last, err = profile.client.Status(probe)
		return err == nil && last.DERP != nil && last.DERP.EffectiveMode == "unavailable" &&
			last.DERP.EnrollmentState == "failed" && last.DERP.ErrorCode == errorCode
	})
	if _, err := profile.client.ExportTicket(ctx); err == nil {
		t.Fatal("the failed fresh profile published a pairing ticket")
	}
	t.Logf("PASS unavailable/failed/%s, pairing tickets=0", errorCode)
}

func (profile managedProfile) savedAddress(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(profile.home, "plugin-data", "builtin.tailcat", "tailcat.json"))
	require(t, "read fixture-owned listener state", err)
	var state struct {
		Addr string `json:"addr"`
	}
	require(t, "decode fixture-owned listener state", json.Unmarshal(raw, &state))
	if state.Addr == "" {
		t.Fatal("fixture listener address is empty")
	}
	return state.Addr
}

func verifyLegacyDiscovery(ctx context.Context, t *testing.T, stack *managedRelay, alpha, beta managedProfile, alphaID, betaID string) {
	t.Helper()
	addrBefore := beta.savedAddress(t)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, stack.origin+"/v1/relay/discovery", http.NoBody)
	require(t, "create the legacy discovery probe", err)
	request.Header.Set("X-Unic-Relay-Key", stack.accessKey)
	response, err := stack.http.Do(request)
	require(t, "check the authenticated legacy Hyper origin", err)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("legacy Hyper discovery returned HTTP %d", response.StatusCode)
	}
	beta.start(ctx, t, true)
	waitManaged(ctx, t, "legacy discovery unsupported with the same managed profile", func(probe context.Context) bool {
		state, err := beta.client.Status(probe)
		return err == nil && state.ID == betaID && state.DERP != nil && state.DERP.EffectiveMode == "managed" &&
			state.DERP.EnrollmentState == "unsupported" && state.DERP.ErrorCode == ""
	})
	if beta.savedAddress(t) != addrBefore {
		t.Fatal("legacy discovery replaced the saved listener address")
	}
	alpha.waitConnected(ctx, t, true)
	beta.waitConnected(ctx, t, true)
	alpha.submit(ctx, t, "legacy-pinned-listener", engine.RouteP2P, engine.ReceiptStageRemoteReceived)
	digest := beta.requireCommit(ctx, t, "legacy-pinned-listener", alphaID)
	t.Logf("PASS authentic Hyper 404 preserved device identity and saved listener, receiver_sha256=%x", digest)
}

type checkRelayProjection func(*http.Request) (*http.Response, error)

func (check checkRelayProjection) RoundTrip(r *http.Request) (*http.Response, error) { return check(r) }

func verifyManagedRedaction(ctx context.Context, t *testing.T, profile managedProfile, origin, accessKey string) {
	t.Helper()
	addr := profile.savedAddress(t)
	privateFields := [][]byte{[]byte(accessKey), []byte(addr), []byte(`"access_key":`), []byte(`"server_key":`), []byte(`"psk":`)}
	var checks int
	client := api.NewClient(profile.socket)
	client.WrapTransport(func(base http.RoundTripper) http.RoundTripper {
		return checkRelayProjection(func(r *http.Request) (*http.Response, error) {
			resp, err := base.RoundTrip(r)
			if err != nil {
				return nil, err
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			if err != nil {
				return nil, err
			}
			for _, secret := range privateFields {
				if bytes.Contains(body, secret) {
					t.Error("an API response contained a relay secret or a private transport field")
				}
			}
			checks++
			resp.Body = io.NopCloser(bytes.NewReader(body))
			return resp, nil
		})
	})
	state, err := client.Config(ctx)
	require(t, "get the redacted config response", err)
	if !state.Config.Sync.Relay.AccessKeySet || !state.Config.Sync.Relay.ManagedDERP || state.DERP == nil {
		t.Fatal("GET config omitted the managed DERP or access-key presence state")
	}
	config := []byte(managedProfileTOML("beta-renamed", origin, ""))
	saved, err := client.SaveConfig(ctx, state.Revision, config)
	require(t, "save the same-origin configuration without submitting its key", err)
	if saved.Revision == state.Revision || !saved.Config.Sync.Relay.AccessKeySet || !saved.Config.Sync.Relay.ManagedDERP || saved.DERP == nil {
		t.Fatal("PUT config failed to preserve the same-origin access key or report managed DERP")
	}
	status, err := client.Status(ctx)
	require(t, "get the redacted runtime status", err)
	if status.DERP == nil || status.DERP.EffectiveMode != "managed" || status.DERP.EnrollmentState != "registered" || checks != 3 {
		t.Fatal("runtime status or the raw-response privacy audit was incomplete")
	}
	t.Log("PASS raw GET config, PUT config and GET status were redacted; same-origin save preserved the configured access key")
}
