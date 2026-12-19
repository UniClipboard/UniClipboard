package engine_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/cloudauth"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/internal/testboard"
)

type fleetFixtureNode struct {
	server        *httptest.Server
	stream        atomic.Pointer[io.ReadCloser]
	origin        string
	key           string
	creates       atomic.Int64
	registrations atomic.Int64
	wrongKey      atomic.Int64
	failedEvents  atomic.Bool
}

func newFleetFixtureNode(t *testing.T, origin, key string) *fleetFixtureNode {
	t.Helper()
	node := &fleetFixtureNode{origin: origin, key: key}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv := relayserver.New(relayserver.Config{
		Origin: origin, AccessKey: key, StorageBaseURL: "https://" + ts.Listener.Addr().String(),
	})
	ts.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/v1/relay/") {
			if req.Header.Get("X-Unic-Relay-Key") != key {
				node.wrongKey.Add(1)
			}
			if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/transfers") {
				node.creates.Add(1)
			}
			if req.Method == http.MethodPut && strings.Contains(req.URL.Path, "/senders/") {
				node.registrations.Add(1)
			}
			if node.failedEvents.Load() && strings.HasSuffix(req.URL.Path, "/events") {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		srv.ServeHTTP(w, req)
	})
	ts.StartTLS()
	node.server = ts
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})
	return node
}

type fleetFixtureTransport struct {
	nodes map[string]*fleetFixtureNode
}

func (tr fleetFixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	for _, node := range tr.nodes {
		if req.URL.Host != strings.TrimPrefix(node.origin, "https://") &&
			req.URL.Host != strings.TrimPrefix(node.server.URL, "https://") {
			continue
		}
		routed := req.Clone(req.Context())
		target := *req.URL
		target.Host = strings.TrimPrefix(node.server.URL, "https://")
		routed.URL = &target
		resp, err := node.server.Client().Transport.RoundTrip(routed)
		if err == nil && resp.StatusCode == http.StatusSwitchingProtocols {
			body := resp.Body
			node.stream.Store(&body)
		}
		return resp, err
	}
	return nil, &url.Error{Op: "route fixture", Err: io.ErrUnexpectedEOF}
}

type fleetFixtureAuth struct {
	manager *cloudauth.Manager
}

func (a fleetFixtureAuth) AccessKey(origin string) (string, bool) {
	session, _ := a.manager.Current()
	cred, usable := session.RelayCredential(origin, time.Now())
	return cred.Credential, usable
}

func (a fleetFixtureAuth) OnUnauthorized(ctx context.Context, origin, rejected string) bool {
	return a.manager.HandleFleetRelayUnauthorized(ctx, origin, rejected)
}

func (a fleetFixtureAuth) RelayDirectory(ctx context.Context, refresh bool) (string, []string, bool) {
	return a.manager.RelayDirectory(ctx, refresh)
}

func (a fleetFixtureAuth) EnsureRelayOrigin(ctx context.Context, origin string) bool {
	allowed, _ := a.manager.EnsureRelayCredential(ctx, origin, "")
	return allowed
}

func (a fleetFixtureAuth) EnsureDrainingRelayOrigin(ctx context.Context, origin string) {
	_, _ = a.manager.EnsureDrainingRelayCredential(ctx, origin, "")
}

// Expose the wire capabilities of a legacy peer using the normal peer backend.
type legacyRelayFixturePeer struct {
	*tailcat.Plugin
	SetRelayFleetCallbacks struct{}
}

type fleetMetrics struct {
	*observability.Controller
	mu     sync.Mutex
	counts map[string]int
}

func (m *fleetMetrics) RelayEpoch() uint64 { return 1 }
func (m *fleetMetrics) RecordSync(r syncdiag.Record) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !syncdiag.Valid(r) {
		m.counts["invalid"]++
		return
	}
	m.counts[r.Node+"/"+r.Phase+"/"+r.Result]++
}

func newFleetMetrics(t *testing.T) *fleetMetrics {
	metrics := &fleetMetrics{Controller: observability.New(observability.Options{Dir: t.TempDir()}), counts: make(map[string]int)}
	t.Cleanup(func() { metrics.Close(context.Background()) })
	return metrics
}

func TestOfficialRelayFleetEndToEnd(t *testing.T) {
	metrics := newFleetMetrics(t)
	ctx := t.Context()
	global := newFleetFixtureNode(t, relayclient.DefaultURL, "fixture-global")
	west := newFleetFixtureNode(t, "https://west.example.test", "fixture-west")
	east := newFleetFixtureNode(t, "https://relay.unic.z2blog.com", "fixture-east")
	nodes := map[string]*fleetFixtureNode{global.origin: global, west.origin: west, east.origin: east}
	client := &http.Client{Transport: fleetFixtureTransport{nodes: nodes}}

	var eastDraining atomic.Bool
	var drainRenewals atomic.Int64
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		preferred := map[string]string{"Bearer west": west.origin, "Bearer east": east.origin}[req.Header.Get("Authorization")]
		if preferred == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if req.URL.Path == "/api/v1/device-credentials/relay/discovery" && req.Method == http.MethodGet {
			origins := []string{global.origin, west.origin}
			if !eastDraining.Load() {
				origins = append(origins, east.origin)
			} else if preferred == east.origin {
				preferred = global.origin
			}
			_ = json.NewEncoder(w).Encode(cloudauth.RelayDiscovery{
				RecommendedOrigin: preferred, TrustedOrigins: origins, OriginsExpireAtMs: time.Now().Add(time.Minute).UnixMilli(),
			})
			return
		}
		if req.URL.Path != "/api/v1/device-credentials/relay" || req.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var request struct {
			Origin string `json:"relay_origin"`
			Drain  bool   `json:"drain"`
		}
		if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		node := nodes[request.Origin]
		if node == nil || request.Drain != (node == east && eastDraining.Load()) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if request.Drain {
			drainRenewals.Add(1)
		}
		_ = json.NewEncoder(w).Encode(cloudauth.DeviceCredential{
			Credential: node.key, RelayURL: node.origin, ExpiresAtMs: time.Now().Add(time.Hour).UnixMilli(),
		})
	}))
	t.Cleanup(cloud.Close)

	newOptions := func(account string) (engine.Options, *cloudauth.Manager) {
		manager := cloudauth.NewManager(t.TempDir(), cloudauth.ManagerOptions{HTTPClient: cloud.Client()})
		_, err := manager.SetSession(cloudauth.Session{
			CloudURL: cloud.URL, AccessToken: account, RefreshToken: "fixture",
		})
		if err != nil {
			t.Fatal(err)
		}
		discovery, err := manager.EnsureRelayDiscovery(ctx)
		if err != nil {
			t.Fatal(err)
		}
		credential, _, err := manager.EnsureDeviceCredential(ctx)
		if err != nil || credential.RelayURL != discovery.RecommendedOrigin {
			t.Fatalf("initial credential does not match the Cloud recommendation: %v", err)
		}
		opts := engine.Options{Tracer: metrics, RelayAuth: fleetFixtureAuth{manager}}
		engine.ConfigureRelayForTest(&opts, func(cfg *relayclient.Config) {
			cfg.HTTPClient = client
			cfg.SSEClient = client
			cfg.StorageClient = client
			cfg.AllowLoopbackStorage = true
		})
		return opts, manager
	}
	westTransport, eastTransport := newToggleTransport(), newToggleTransport()
	westOpts, westManager := newOptions("west")
	eastOpts, eastManager := newOptions("east")
	eastOpts.HostCapabilities = engineapi.HostCapabilities{
		ReadFormats: []string{engine.MimeText}, WriteFormats: []string{engine.MimeText}, Observe: engineapi.AbilityAvailable, Apply: engineapi.AbilityAvailable,
	}
	a := startRelayTestEngineWithPlugin(t, "West", "", true, 8<<20, tailcat.NewOn(westTransport), westOpts)
	b := startRelayTestEngineWithPlugin(t, "East", "", true, 8<<20, tailcat.NewOn(eastTransport), eastOpts)
	aID, bID := pairAndConnect(t, a, b)
	waitFleetRoute(t, a, bID, true, true)
	waitFleetRoute(t, b, aID, true, true)

	westTransport.SetBlocked(true)
	eastTransport.SetBlocked(true)
	waitFleetRoute(t, a, bID, true, false)
	waitFleetRoute(t, b, aID, true, false)
	boardDir := t.TempDir()
	adapter := clipboardintegration.New(clipboardintegration.Local{Engine: b}, testboard.Dir(boardDir), 25*time.Millisecond, nil)
	adapter.Initialize(ctx)
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); adapter.Run(runCtx) }()
	t.Cleanup(func() { stop(); <-done })
	sendFleetText(t, a, b, aID, bID, "west to east")
	waitUntil(t, 4*time.Second, "automatic Relay clipboard write", func() bool {
		body, err := os.ReadFile(filepath.Join(boardDir, "text"))
		metrics.mu.Lock()
		defer metrics.mu.Unlock()
		return err == nil && string(body) == "west to east" && metrics.counts["cn/apply/succeeded"] == 1
	})
	stop()
	<-done
	sendFleetText(t, b, a, bID, aID, "east to west")
	if west.creates.Load() != 1 || east.creates.Load() != 1 || global.creates.Load() != 0 {
		t.Fatal("cross-origin sends did not use exactly the two receiver mailboxes")
	}

	// An existing copy remains on East while the receiver is suspended.
	if err := b.SetRuntimeState(ctx, engineapi.RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	const storedBeforeDrain = "stored before east drain"
	queued := queueFleetText(t, a, bID, storedBeforeDrain)
	waitUntil(t, 10*time.Second, "east copy stored before drain", func() bool {
		op, err := a.GetOperation(ctx, queued)
		return err == nil && op.Done() && len(op.Targets) == 1 && op.Targets[0].ReceiptStage == engineapi.ReceiptStageRelayStored
	})
	eastDraining.Store(true)
	expireFixtureDirectory(t, westManager)
	_, _ = westManager.EnsureRelayDiscovery(ctx)
	waitFleetRoute(t, a, bID, false, false)
	session, _ := eastManager.Current()
	if session.DeviceCredential == nil || session.DeviceCredential.RelayURL != east.origin {
		t.Fatal("east receiver did not hold its original origin credential")
	}
	session.DeviceCredential.ExpiresAtMs = time.Now().Add(-time.Second).UnixMilli()
	session.OriginsExpireAtMs = session.DeviceCredential.ExpiresAtMs
	if _, err := eastManager.SetSession(session); err != nil {
		t.Fatal(err)
	}
	if err := b.SetRuntimeState(ctx, engineapi.RuntimeActive); err != nil {
		t.Fatal(err)
	}
	waitFleetText(t, a, b, aID, queued, storedBeforeDrain)
	if drainRenewals.Load() == 0 || east.creates.Load() != 2 {
		t.Fatal("the existing east mailbox was not renewed and drained")
	}

	eastDraining.Store(false)
	expireFixtureDirectory(t, westManager)
	expireFixtureDirectory(t, eastManager)
	westTransport.SetBlocked(false)
	eastTransport.SetBlocked(false)
	for _, host := range []*engine.Engine{a, b} {
		if err := host.NotifyNetworkChanged(ctx); err != nil {
			t.Fatal(err)
		}
		host.NotifyRelayAuthChanged()
	}
	waitFleetRoute(t, a, bID, true, true)
	east.failedEvents.Store(true)
	waitUntil(t, 5*time.Second, "active regional subscription", func() bool { return east.stream.Load() != nil })
	lastStream := east.stream.Load()
	_ = (*lastStream).Close()
	waitUntil(t, 12*time.Second, "healthy global mailbox profile after regional failures", func() bool {
		return global.registrations.Load() > 0 && engine.RelayRouteOriginForTest(a, bID) == global.origin
	})
	eastTransport.SetBlocked(true)
	waitFleetRoute(t, a, bID, true, false)
	sendFleetText(t, a, b, aID, bID, "global fallback after regional failures")

	// Restore the authenticated subscription while the global route is still advertised.
	eastTransport.SetBlocked(false)
	if err := b.NotifyNetworkChanged(ctx); err != nil {
		t.Fatal(err)
	}
	waitFleetRoute(t, a, bID, true, true)
	east.failedEvents.Store(false)
	b.NotifyRelayAuthChanged()
	waitUntil(t, 8*time.Second, "regional subscription restored", func() bool {
		return east.stream.Load() != lastStream
	})
	readyAt := time.Now()
	waitUntil(t, 15*time.Second, "regional profile restored after a stable subscription", func() bool {
		return engine.RelayRouteOriginForTest(a, bID) == east.origin
	})
	t.Logf("regional profile recovery after reconnect: %s", time.Since(readyAt))
	eastTransport.SetBlocked(true)
	waitFleetRoute(t, a, bID, true, false)
	sendFleetText(t, a, b, aID, bID, "regional delivery after recovery")

	// A legacy peer has no fleet-directory hook and sees only the global
	// mailbox profile. The regional pair can keep its other mailbox.
	legacyTransport := newToggleTransport()
	legacyOpts := engine.Options{}
	engine.ConfigureRelayForTest(&legacyOpts, func(cfg *relayclient.Config) {
		cfg.HTTPClient, cfg.SSEClient, cfg.StorageClient = client, client, client
		cfg.AllowLoopbackStorage = true
		cfg.AccessKey = global.key
	})
	c := startRelayTestEngineWithPlugin(t, "Legacy", "", true, 8<<20, legacyRelayFixturePeer{
		Plugin: tailcat.NewOn(legacyTransport),
	}, legacyOpts)
	westTransport.SetBlocked(false)
	cID, _ := pairAndConnect(t, c, a)
	waitFleetRoute(t, a, cID, true, true)
	waitFleetRoute(t, c, aID, true, true)
	legacyTransport.SetBlocked(true)
	waitFleetRoute(t, c, aID, true, false)
	sendFleetText(t, c, a, cID, aID, "legacy to global")
	if global.creates.Load() != 2 || west.creates.Load() != 1 || east.creates.Load() != 3 {
		t.Fatal("legacy send did not use the global mailbox")
	}
	for _, node := range nodes {
		if node.wrongKey.Load() != 0 {
			t.Fatal("a control request reached an origin with the wrong credential")
		}
	}
	waitUntil(t, 4*time.Second, "final Relay receipt observation", func() bool {
		metrics.mu.Lock()
		defer metrics.mu.Unlock()
		return metrics.counts["global/receive/succeeded"] >= 2
	})
	metrics.mu.Lock()
	defer metrics.mu.Unlock()
	data, err := json.MarshalIndent(metrics.counts, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "relay-quality.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int{
		"invalid": 0, "cn/apply/succeeded": 1,
		"cn/store/succeeded": 3, "global/store/succeeded": 1, "unknown/store/succeeded": 1,
		"cn/receive/succeeded": 3, "global/receive/succeeded": 2, "unknown/receive/succeeded": 1,
	} {
		if metrics.counts[key] != want {
			t.Errorf("%s: got %d, want %d", key, metrics.counts[key], want)
		}
	}
	if metrics.counts["cn/connect/failed"] == 0 {
		t.Error("regional outage missing")
	}
	t.Log("verified receiver origins, draining credential renewal, regional health fallback, legacy global delivery, and zero cross-origin credential use")
}

func expireFixtureDirectory(t *testing.T, manager *cloudauth.Manager) {
	t.Helper()
	session, _ := manager.Current()
	session.OriginsExpireAtMs = time.Now().Add(-time.Second).UnixMilli()
	if _, err := manager.SetSession(session); err != nil {
		t.Fatal(err)
	}
}

func waitFleetRoute(t *testing.T, host *engine.Engine, peer string, ready, online bool) {
	t.Helper()
	waitUntil(t, 10*time.Second, "relay route and peer connection", func() bool {
		devices, _ := host.ListDevices(t.Context())
		for _, device := range devices {
			if device.ID == peer && len(device.Bindings) > 0 {
				binding := device.Bindings[0]
				return binding.RelayRouteReady == ready && (binding.Connection == engineapi.Connected) == online
			}
		}
		return false
	})
}

func sendFleetText(t *testing.T, from, to *engine.Engine, fromID, toID, text string) {
	t.Helper()
	waitFleetText(t, from, to, fromID, queueFleetText(t, from, toID, text), text)
}

func queueFleetText(t *testing.T, from *engine.Engine, toID, text string) engineapi.OperationID {
	t.Helper()
	ctx := t.Context()
	content, err := from.ImportContent(ctx, engineapi.ContentInput{
		Representations: []engineapi.RepresentationInput{{MIME: engine.MimeText, Size: int64(len(text)), Reader: strings.NewReader(text)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := from.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: engineapi.RequestID(text), LeaseID: content.LeaseID, DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(toID)},
	})
	if err != nil || result.SyncDisposition != engineapi.SyncQueued {
		t.Fatalf("relay submission result=%+v err=%v", result, err)
	}
	return result.OperationID
}

func waitFleetText(t *testing.T, from, to *engine.Engine, fromID string, operationID engineapi.OperationID, text string) {
	t.Helper()
	ctx := t.Context()
	waitUntil(t, 10*time.Second, "encrypted relay delivery and receiver history", func() bool {
		operation, err := from.GetOperation(ctx, operationID)
		if err != nil || !operation.Done() || len(operation.Targets) != 1 || operation.Targets[0].TransportRoute != engineapi.RouteRelay ||
			operation.Targets[0].ReceiptStage != engineapi.ReceiptStageRelayStored {
			return false
		}
		page, err := to.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 20})
		if err != nil {
			return false
		}
		for _, item := range page.Items {
			if item.Origin.DeviceID != engineapi.DeviceID(fromID) {
				continue
			}
			lease, err := to.RetainHistoryContent(ctx, item.ID)
			if err != nil || len(lease.Content.Parts) == 0 {
				continue
			}
			reader, err := to.ReadContent(ctx, lease.LeaseID, lease.Content.Parts[0].ID)
			if err == nil {
				data, _ := io.ReadAll(reader)
				_ = reader.Close()
				_ = to.ReleaseContent(ctx, lease.LeaseID)
				if string(data) == text {
					return true
				}
			} else {
				_ = to.ReleaseContent(ctx, lease.LeaseID)
			}
		}
		return false
	})
}
