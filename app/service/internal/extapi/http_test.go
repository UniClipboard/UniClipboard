package extapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type stubBackend struct{}

func (stubBackend) ExternalSystemAvailable() bool { return false }
func (stubBackend) ExternalSystemSnapshot(context.Context) (clip.Snapshot, error) {
	return clip.Snapshot{}, nil
}
func (stubBackend) Received(context.Context) ([]engineapi.ReceivedContent, error) {
	return nil, nil
}
func (stubBackend) ReceivedContent(context.Context, string, int) (api.HistoryContent, error) {
	return api.HistoryContent{}, nil
}
func (stubBackend) ExternalWrite(context.Context, engine.ContentInput, string, bool, engineapi.RequestID) (engineapi.SyncDisposition, uint64, error) {
	return "", 0, nil
}

func TestValidHostLoopbackAndAnyHost(t *testing.T) {
	auth := func(tok string) (<-chan struct{}, bool) {
		return make(chan struct{}), tok == "valid-token"
	}

	t.Run("loopback-only", func(t *testing.T) {
		h := New(stubBackend{}, t.TempDir(), "17420", true, true, auth)
		for _, host := range []string{"127.0.0.1:17420", "localhost:17420", "[::1]:17420"} {
			req := httptest.NewRequest(http.MethodGet, "/ext/v1/health", http.NoBody)
			req.Host = host
			req.Header.Set("Authorization", "Bearer valid-token")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("loopback host %q status = %d, want 200", host, rec.Code)
			}
		}
		req := httptest.NewRequest(http.MethodGet, "/ext/v1/health", http.NoBody)
		req.Host = "192.168.1.42:17420"
		req.Header.Set("Authorization", "Bearer valid-token")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("LAN host on loopback listener status = %d, want 403", rec.Code)
		}
	})

	t.Run("allow-any-host-0.0.0.0", func(t *testing.T) {
		h := New(stubBackend{}, t.TempDir(), "18080", true, true, auth)
		h.SetAllowAnyHost(true)

		for _, host := range []string{"192.168.1.42:18080", "my-mac.local:18080", "127.0.0.1:18080"} {
			req := httptest.NewRequest(http.MethodGet, "/ext/v1/health", http.NoBody)
			req.Host = host
			req.Header.Set("Authorization", "Bearer valid-token")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("any-host %q status = %d, want 200", host, rec.Code)
			}
		}

		// Wrong port still rejected.
		req := httptest.NewRequest(http.MethodGet, "/ext/v1/health", http.NoBody)
		req.Host = "192.168.1.42:17420"
		req.Header.Set("Authorization", "Bearer valid-token")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("wrong port status = %d, want 403", rec.Code)
		}

		// Origin header still rejected even when bound to 0.0.0.0.
		req = httptest.NewRequest(http.MethodGet, "/ext/v1/health", http.NoBody)
		req.Host = "192.168.1.42:18080"
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Authorization", "Bearer valid-token")
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("origin header status = %d, want 403", rec.Code)
		}

		// Missing token still unauthorized.
		req = httptest.NewRequest(http.MethodGet, "/ext/v1/health", http.NoBody)
		req.Host = "192.168.1.42:18080"
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("missing token status = %d, want 401", rec.Code)
		}
	})
}
