package cloudauth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type refreshTransport func(*http.Request) (*http.Response, error)

func (rt refreshTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer func() { _ = req.Body.Close() }()
	}
	return rt(req)
}

func cloudReply(r *http.Request, status int, body string) (*http.Response, error) {
	return &http.Response{Request: r, StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func refreshProfile(t *testing.T, transport refreshTransport) *Manager {
	t.Helper()
	m := NewManager(t.TempDir(), ManagerOptions{HTTPClient: &http.Client{Transport: transport}})
	_, err := m.SetSession(Session{
		CloudURL: DefaultCloudURL, RefreshToken: "first", SignedInAtMs: 123,
		AccessToken: "expired", AccessExpiresAtMs: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

const renewedSession = `{"access_token":"valid","expires_in":900,"refresh_token":"second","trusted_relay_origins":[],"trusted_relay_origins_expires_at_ms":4102444800000}`

func TestRefreshSurvivesCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	m := refreshProfile(t, func(req *http.Request) (*http.Response, error) {
		calls++
		cancel()
		deadline, bounded := req.Context().Deadline()
		if req.Context().Err() != nil || !bounded || time.Until(deadline) > 8*time.Second {
			t.Error("started refresh needs its own bounded lifetime")
		}
		return cloudReply(req, 200, renewedSession)
	})
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if _, err := m.EnsureRelayDiscovery(stopped); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatal("a canceled caller started a refresh")
	}
	if _, err := m.EnsureRelayDiscovery(ctx); err != nil {
		t.Fatal(err)
	}
	s, ok, err := LoadSession(m.profileDir)
	if err != nil || !ok || s.RefreshToken != "second" || calls != 1 {
		t.Fatal("refresh was not committed after caller cancellation")
	}
}

func refreshID(t *testing.T, req *http.Request, dir string) string {
	t.Helper()
	var body struct {
		ID    string `json:"refresh_request_id"`
		Token string `json:"refresh_token"`
	}
	if req.URL.Path != "/api/auth/refresh" || json.NewDecoder(req.Body).Decode(&body) != nil || body.Token != "first" {
		t.Fatal("expected a refresh of the initial credential")
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(body.ID)
	if err != nil || len(raw) != 32 {
		t.Fatal("missing or invalid refresh request ID")
	}
	disk, err := os.ReadFile(SessionPath(dir))
	var saved struct {
		ID string `json:"refresh_request_id"`
	}
	if err != nil || json.Unmarshal(disk, &saved) != nil || saved.ID != body.ID {
		t.Fatal("request was sent before its ID was persisted")
	}
	return body.ID
}

func TestRefreshResumesAfterRestart(t *testing.T) {
	for _, failure := range []string{"lost response", "missing successor", "write failure"} {
		t.Run(failure, func(t *testing.T) {
			var dir, firstID string
			m := refreshProfile(t, func(req *http.Request) (*http.Response, error) {
				id := refreshID(t, req, dir)
				if firstID != "" {
					if id != firstID {
						return cloudReply(req, 401, `{"error":"invalid_grant"}`)
					}
					return cloudReply(req, 200, renewedSession)
				}
				firstID = id
				switch failure {
				case "lost response":
					return nil, io.ErrUnexpectedEOF
				case "missing successor":
					return cloudReply(req, 200, `{"access_token":"partial"}`)
				default:
					// Leave the original session intact but make the response write fail.
					if err := os.Rename(SessionPath(dir), SessionPath(dir)+".pending"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(SessionPath(dir), 0o700); err != nil {
						t.Fatal(err)
					}
					return cloudReply(req, 200, renewedSession)
				}
			})
			dir = m.profileDir
			if _, err := m.EnsureRelayDiscovery(t.Context()); err == nil || firstID == "" {
				t.Fatal("expected interrupted rotation")
			}
			if failure == "write failure" {
				if err := os.Remove(SessionPath(dir)); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(SessionPath(dir)+".pending", SessionPath(dir)); err != nil {
					t.Fatal(err)
				}
			}
			reopened := NewManager(dir, ManagerOptions{HTTPClient: m.httpCli})
			status, err := reopened.Status()
			public, marshalErr := json.Marshal(status)
			if err != nil || marshalErr != nil || !status.SignedIn || bytes.Contains(public, []byte(firstID)) {
				t.Fatal("interrupted refresh changed status or leaked its ID")
			}
			if _, err := reopened.EnsureRelayDiscovery(t.Context()); err != nil {
				t.Fatal(err)
			}
			checkRefreshCommitted(t, dir)
		})
	}
}

func checkRefreshCommitted(t *testing.T, dir string) {
	t.Helper()
	s, ok, err := LoadSession(dir)
	if err != nil || !ok || s.SignedInAtMs != 123 || s.RefreshToken != "second" {
		t.Fatal("successor not committed to the same sign-in")
	}
	disk, err := os.ReadFile(SessionPath(dir))
	if err != nil || bytes.Contains(disk, []byte("refresh_request_id")) {
		t.Fatal("completed request ID remained on disk")
	}
}

func TestRefreshRejectsInvalidGrant(t *testing.T) {
	m := refreshProfile(t, func(req *http.Request) (*http.Response, error) {
		return cloudReply(req, 401, `{"error":"invalid_grant"}`)
	})
	if _, err := m.EnsureRelayDiscovery(t.Context()); err == nil {
		t.Fatal("accepted revoked session")
	}
	st, err := m.Status()
	disk, readErr := os.ReadFile(SessionPath(m.profileDir))
	if err != nil || readErr != nil || !st.ReauthRequired || bytes.Contains(disk, []byte("refresh_")) {
		t.Fatal("revocation did not clear all refresh state")
	}
}

func TestLogoutWithUnacknowledgedRefresh(t *testing.T) {
	var calls []string
	m := refreshProfile(t, func(req *http.Request) (*http.Response, error) {
		calls = append(calls, req.URL.Path)
		if req.URL.Path == "/api/auth/refresh" {
			return nil, io.ErrUnexpectedEOF
		}
		if req.URL.Path == "/api/auth/revoke" {
			var body map[string]string
			if json.NewDecoder(req.Body).Decode(&body) != nil || len(body) != 1 || body["refresh_token"] != "first" {
				t.Fatal("logout must revoke by the last known token only")
			}
		}
		return cloudReply(req, 204, "")
	})
	if _, err := m.EnsureRelayDiscovery(t.Context()); err == nil {
		t.Fatal("expected a lost response")
	}
	if err := m.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calls, ",") != "/api/auth/refresh,/api/auth/revoke,/api/v1/device-credentials/relay" {
		t.Fatal("logout rotated again or did not prioritize family revocation")
	}
	if _, err := os.Stat(SessionPath(m.profileDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("logout left a pending request on disk")
	}
}

func TestLogoutReservesTimeForDeviceCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		var calls []string
		m := refreshProfile(t, func(req *http.Request) (*http.Response, error) {
			calls = append(calls, req.URL.Path)
			if req.URL.Path == "/api/auth/revoke" {
				<-req.Context().Done()
				return nil, req.Context().Err()
			}
			if req.Context().Err() != nil || req.Method != http.MethodDelete || req.Header.Get("Authorization") != "Bearer valid" {
				t.Fatal("device cleanup needs a live request with the existing access token")
			}
			return cloudReply(req, 204, "")
		})
		s, _ := m.Current()
		s.AccessToken = "valid"
		s.AccessExpiresAtMs = time.Now().Add(time.Hour).UnixMilli()
		if _, err := m.SetSession(s); err != nil {
			t.Fatal(err)
		}
		if err := m.Logout(ctx); err != nil {
			t.Fatal(err)
		}
		if ctx.Err() != nil || strings.Join(calls, ",") != "/api/auth/revoke,/api/v1/device-credentials/relay" {
			t.Fatal("stalled family revocation consumed the device cleanup budget")
		}
		if _, err := os.Stat(SessionPath(m.profileDir)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("logout left a local session after family revocation timed out")
		}
	})
}

func TestClearDeviceCredentialKeepsRotatedSession(t *testing.T) {
	m := refreshProfile(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/auth/refresh" {
			return cloudReply(req, 200, renewedSession)
		}
		if req.Header.Get("Authorization") != "Bearer valid" {
			return cloudReply(req, 401, `{"error":"unauthorized"}`)
		}
		return cloudReply(req, 204, "")
	})
	s, _ := m.Current()
	s.AccessExpiresAtMs = time.Now().Add(time.Hour).UnixMilli()
	s.DeviceCredential = &DeviceCredential{Credential: "device"}
	if _, err := m.SetSession(s); err != nil {
		t.Fatal(err)
	}
	if err := m.ClearDeviceCredential(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkRefreshCommitted(t, m.profileDir)
}
