package engine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/relayserver"
)

func TestRelayInlineDownloadGrantE2E(t *testing.T) {
	for _, tc := range []struct {
		name       string
		wantInline int32
		wantLegacy int32
	}{
		{name: "valid", wantInline: 1},
		{name: "absent", wantLegacy: 1},
		{name: "malformed", wantLegacy: 1},
		{name: "expired", wantLegacy: 1},
		{name: "size_mismatch", wantLegacy: 1},
		{name: "rejected", wantInline: 1, wantLegacy: 1},
		{name: "corrupt", wantInline: 1, wantLegacy: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			fixture := &inlineGrantRelayFixture{mode: tc.name}
			fixture.relay = relayserver.New(relayserver.Config{
				EventFrameHook: fixture.interceptEventFrame,
			})
			server := httptest.NewServer(fixture)
			t.Cleanup(server.Close)
			t.Cleanup(fixture.relay.Close)

			phoneTransport, macTransport := newToggleTransport(), newToggleTransport()
			phone := startRelayTestEngine(t, "Phone", server.URL, true, 10<<20, phoneTransport)
			mac := startRelayTestEngine(t, "Mac", server.URL, true, 10<<20, macTransport)
			phoneID, macID := pairAndConnect(t, phone, mac)
			waitUntil(t, 5*time.Second, "relay delivery route and live SSE", func() bool {
				devices, _ := phone.ListDevices(ctx)
				return len(devices) == 1 && len(devices[0].Bindings) > 0 &&
					devices[0].Bindings[0].RelayRouteReady && fixture.opened.Load() >= 2
			})
			phoneTransport.SetBlocked(true)
			macTransport.SetBlocked(true)
			waitUntil(t, 5*time.Second, "P2P disconnected", func() bool {
				devices, _ := phone.ListDevices(ctx)
				return len(devices) == 1 && len(devices[0].Bindings) > 0 && devices[0].Bindings[0].Connection != engineapi.Connected
			})

			const text = "test clipboard encrypted through the live relay"
			sendRelayDiagnosticText(ctx, t, phone, macID, "inline-download-"+tc.name, text, engineapi.TargetSent)
			var received engineapi.HistoryID
			waitUntil(t, 5*time.Second, "Mac history", func() bool {
				history, err := mac.ListHistory(ctx, engine.ListHistoryRequest{Limit: 10})
				if err != nil {
					return false
				}
				for _, item := range history.Items {
					if item.Kind == engineapi.HistoryText && item.Origin.Kind == engineapi.OriginKindRemoteDevice && item.Origin.DeviceID == engineapi.DeviceID(phoneID) {
						received = item.ID
						return true
					}
				}
				return false
			})
			content, err := mac.RetainHistoryContent(ctx, received)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := mac.ReleaseContent(ctx, content.LeaseID); err != nil {
					t.Errorf("release history content: %v", err)
				}
			}()
			if len(content.Content.Parts) != 1 {
				t.Fatalf("history parts = %d, want 1", len(content.Content.Parts))
			}
			body, err := mac.ReadContent(ctx, content.LeaseID, content.Content.Parts[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(body)
			_ = body.Close()
			if err != nil || string(data) != text {
				t.Fatalf("history content did not match: %v", err)
			}
			waitUntil(t, 5*time.Second, "relay acknowledged", func() bool { return fixture.relay.ActiveTransferCount() == 0 })

			receipt := struct {
				Scenario            string `json:"scenario"`
				InlineGets          int32  `json:"inline_storage_gets"`
				LegacyGrantGets     int32  `json:"legacy_grant_gets"`
				HistoryVerified     bool   `json:"history_verified"`
				CredentialsStripped bool   `json:"credentials_stripped"`
			}{tc.name, fixture.inlineGets.Load(), fixture.legacyGets.Load(), true, !fixture.badHeaders.Load()}
			data, err = json.MarshalIndent(receipt, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.ArtifactDir(), "relay-inline-grant.json")
			if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Logf("verification receipt: %s", path)
			if receipt.InlineGets != tc.wantInline || receipt.LegacyGrantGets != tc.wantLegacy || !receipt.CredentialsStripped {
				t.Errorf("inline GETs = %d, want %d; legacy grant GETs = %d, want %d; credentials stripped = %t",
					receipt.InlineGets, tc.wantInline, receipt.LegacyGrantGets, tc.wantLegacy, receipt.CredentialsStripped)
			}
		})
	}
}

type inlineGrantRelayFixture struct {
	relay      *relayserver.Server
	mode       string
	ciphertext atomic.Pointer[[]byte]
	opened     atomic.Int32
	inlineGets atomic.Int32
	legacyGets atomic.Int32
	badHeaders atomic.Bool
}

func (f *inlineGrantRelayFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/inline-object" && r.Method == http.MethodGet:
		f.inlineGets.Add(1)
		for key := range r.Header {
			if strings.EqualFold(key, "Authorization") || strings.HasPrefix(strings.ToLower(key), "x-unic-") {
				f.badHeaders.Store(true)
			}
		}
		if r.Header.Get("X-Fixture-Storage") != "allowed" {
			f.badHeaders.Store(true)
		}
		if f.mode == "rejected" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		data := f.ciphertext.Load()
		if data == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		payload := bytes.Clone(*data)
		if f.mode == "corrupt" {
			payload[0] ^= 1
		}
		_, _ = w.Write(payload)
	case strings.HasPrefix(r.URL.Path, "/_s3/") && r.Method == http.MethodPut:
		data, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.ciphertext.Store(&data)
		r.Body = io.NopCloser(bytes.NewReader(data))
		f.relay.ServeHTTP(w, r)
	case strings.HasPrefix(r.URL.Path, "/v1/relay/mailboxes/") && strings.HasSuffix(r.URL.Path, "/events"):
		f.relay.ServeHTTP(&relayDiagnosticStreamWriter{ResponseWriter: w, opened: &f.opened}, r)
	default:
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/relay/mailboxes/") && strings.HasSuffix(r.URL.Path, "/chunks/0") {
			f.legacyGets.Add(1)
		}
		f.relay.ServeHTTP(w, r)
	}
}

func (f *inlineGrantRelayFixture) interceptEventFrame(r *http.Request, ev relayserver.SSEEvent, raw []byte, _ func([]byte) bool) ([]byte, bool) {
	if f.mode == "absent" || ev.Event != "chunk_ready" {
		return raw, false
	}
	var frame struct {
		ID    string                     `json:"id"`
		Event string                     `json:"event"`
		Data  map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return raw, false
	}
	data := f.ciphertext.Load()
	if data == nil {
		return raw, false
	}
	size, expires := len(*data), time.Now().Add(time.Minute)
	if f.mode == "expired" {
		expires = time.Now().Add(-time.Minute)
	}
	if f.mode == "size_mismatch" {
		size++
	}
	grantURL := "http://" + r.Host + "/inline-object?signature=fixture-secret"
	grant, err := json.Marshal(map[string]any{
		"method": "GET", "url": grantURL, "expires_at_ms": expires.UnixMilli(), "size": size,
		"headers": map[string]string{
			"Authorization":     "fixture-relay-secret",
			"X-Unic-Relay-Key":  "fixture-relay-key",
			"X-Fixture-Storage": "allowed",
		},
	})
	if err != nil {
		return raw, false
	}
	if f.mode == "malformed" {
		grant = []byte(`{"expires_at_ms": "invalid"}`)
	}
	frame.Data["download_grant"] = grant
	encoded, err := json.Marshal(frame)
	if err != nil {
		return raw, false
	}
	return encoded, false
}
