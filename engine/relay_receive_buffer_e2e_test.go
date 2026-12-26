package engine_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/plugin"
)

type relayReceiveBufferFixture struct {
	ctx         context.Context
	server      *relayserver.Server
	url         string
	receiverDir string
	sender      *engine.Engine
	senderID    string
	receiverID  string
	historyCap  int64

	retention       time.Duration
	receiverMailbox atomic.Value
	lists           atomic.Int32
	listFailures    atomic.Int32
	streams         atomic.Int32
	downloads       atomic.Int32
	acks            atomic.Int32
	clockOffset     atomic.Int64
	failList        atomic.Bool
	failAck         atomic.Bool

	holdNextCommit atomic.Bool
	pauseEvents    atomic.Bool
	firstAckEnded  atomic.Bool
	eventsReached  chan struct{}
	resumeEvents   chan struct{}
	gateDownload   <-chan struct{}
	gateFirstAck   <-chan struct{}
	refreshStream  atomic.Pointer[relayRefreshStream]
}

func newRelayReceiveBufferFixture(t *testing.T, downloadGate, ackGate <-chan struct{}) *relayReceiveBufferFixture {
	t.Helper()
	return newRelayBufferWithRetention(t, downloadGate, ackGate, 0)
}

func newRelayBufferWithRetention(t *testing.T, downloadGate, ackGate <-chan struct{}, retention time.Duration) *relayReceiveBufferFixture {
	t.Helper()
	f := &relayReceiveBufferFixture{
		retention: retention,
		ctx:       t.Context(), gateDownload: downloadGate, gateFirstAck: ackGate,
		eventsReached: make(chan struct{}, 1), resumeEvents: make(chan struct{}),
	}
	f.receiverMailbox.Store("")
	f.server = relayserver.New(relayserver.Config{
		MaxTTL:            retention,
		KeepaliveInterval: 50 * time.Millisecond,
		EventFrameHook: func(r *http.Request, _ relayserver.SSEEvent, raw []byte, _ func([]byte) bool) ([]byte, bool) {
			if muted, _ := r.Context().Value(mutedRefreshCtxKey{}).(*atomic.Int32); muted != nil {
				muted.Add(1)
				return nil, false
			}
			return raw, false
		},
		Now: func() time.Time {
			return time.Now().Add(time.Duration(f.clockOffset.Load()))
		},
	})
	httpServer := httptest.NewServer(f)
	t.Cleanup(httpServer.Close)
	t.Cleanup(f.server.Close)
	f.url = httpServer.URL
	var err error
	f.receiverDir, err = filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	senderTransport := newToggleTransport()
	f.sender = startRelayTestEngine(t, "desktop", f.url, true, 10<<20, senderTransport)
	receiverTransport := newToggleTransport()
	receiver := startRelayTestEngineWithPlugin(t, "phone", f.url, true, 10<<20,
		tailcat.NewOn(receiverTransport), engine.Options{DataDir: f.receiverDir})
	f.senderID, f.receiverID = pairAndConnect(t, f.sender, receiver)
	waitUntil(t, 5*time.Second, "sender Relay route", func() bool {
		ds, err := f.sender.ListDevices(f.ctx)
		return err == nil && len(ds) == 1 && ds[0].Bindings[0].RelayRouteReady
	})
	if err := receiver.Close(f.ctx); err != nil {
		t.Fatal(err)
	}
	senderTransport.SetBlocked(true)
	waitUntil(t, 5*time.Second, "receiver offline", func() bool {
		ds, err := f.sender.ListDevices(f.ctx)
		return err == nil && len(ds) == 1 && ds[0].Bindings[0].Connection != engineapi.Connected
	})
	return f
}

func (f *relayReceiveBufferFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.retention > 0 && (r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, "/v1/relay/mailboxes/")) {
		w.Header().Set("X-Unic-Relay-TTL", strconv.FormatInt(int64(f.retention/time.Second), 10))
	}
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/commit") && f.holdNextCommit.Swap(false) {
		// The sender finishes locally while this chunk remains unavailable.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	isTransfers := strings.HasSuffix(r.URL.Path, "/transfers")
	if r.Method == http.MethodPost && isTransfers {
		f.receiverMailbox.Store(strings.TrimSuffix(r.URL.Path, "/transfers"))
	}
	mailbox := f.receiverMailbox.Load().(string)
	if mailbox != "" && strings.HasPrefix(r.URL.Path, mailbox+"/") {
		switch {
		case r.Method == http.MethodGet && isTransfers:
			f.lists.Add(1)
			if f.failList.Swap(false) {
				f.listFailures.Add(1)
				http.Error(w, "temporary mailbox query failure", http.StatusServiceUnavailable)
				return
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
			attempt := f.streams.Add(1)
			if stream := f.refreshStream.Load(); stream != nil {
				stream.serve(f.server, attempt, w, r)
				return
			}
			if f.pauseEvents.Load() {
				select {
				case f.eventsReached <- struct{}{}:
				default:
				}
				select {
				case <-f.resumeEvents:
				case <-r.Context().Done():
					return
				}
			}
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/ack"):
			first := f.acks.Add(1) == 1
			if f.failAck.Load() {
				http.Error(w, "temporary consume confirmation failure", http.StatusServiceUnavailable)
				return
			}
			if first && f.gateFirstAck != nil {
				defer f.firstAckEnded.Store(true)
				select {
				case <-f.gateFirstAck:
				case <-r.Context().Done():
					return
				}
			}
		}
	}
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/_s3/") {
		f.downloads.Add(1)
		if f.gateDownload != nil {
			select {
			case <-f.gateDownload:
			case <-r.Context().Done():
				return
			}
		}
	}
	f.server.ServeHTTP(w, r)
}

func (f *relayReceiveBufferFixture) send(t *testing.T, text string) {
	t.Helper()
	sendRelayDiagnosticText(f.ctx, t, f.sender, f.receiverID, text, text, engineapi.TargetSent)
}

type relayReceiveStartGate struct {
	*tailcat.Plugin
	reached chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (p *relayReceiveStartGate) PushRelayProfiles() {
	p.once.Do(func() {
		close(p.reached)
		<-p.release
	})
	p.Plugin.PushRelayProfiles()
}

func (f *relayReceiveBufferFixture) newReceiver(t *testing.T, startupGate *relayReceiveStartGate, processor plugin.Plugin) *engine.Engine {
	t.Helper()
	settings := engine.DefaultSettings()
	settings.DeviceName = "phone"
	settings.Sync.Relay = engineapi.RelaySyncSettings{Enabled: true, URL: f.url, MaxBytes: 10 << 20}
	transport := newToggleTransport()
	transport.SetBlocked(true)
	var backend plugin.Plugin = tailcat.NewOn(transport)
	if startupGate != nil {
		startupGate.Plugin = backend.(*tailcat.Plugin)
		backend = startupGate
	}
	opts := engine.Options{
		DataDir: f.receiverDir, Settings: settings,
		History: engineapi.HistoryOptions{MaxBytes: f.historyCap},
		Plugins: []engineapi.PluginInstance{{Plugin: backend, Builtin: true}},
	}
	if processor != nil {
		opts.Plugins = append(opts.Plugins, engineapi.PluginInstance{Plugin: processor})
	}
	receiver, err := engine.New(f.ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = receiver.Close(context.Background()) })
	return receiver
}

func (f *relayReceiveBufferFixture) startReceiver(t *testing.T, processor plugin.Plugin) *engine.Engine {
	t.Helper()
	receiver := f.newReceiver(t, nil, processor)
	if err := receiver.Start(f.ctx); err != nil {
		t.Fatal(err)
	}
	return receiver
}

func relayReceiveHistoryCount(t *testing.T, ctx context.Context, receiver *engine.Engine) int {
	t.Helper()
	history, err := receiver.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	return len(history.Items)
}

type relayRefreshStream struct {
	disconnect      chan struct{}
	rejected        chan time.Time
	reconnected     chan time.Time
	dropped         atomic.Int32
	beforeReconnect chan struct{}
	allowReconnect  <-chan struct{}
	requestedReplay atomic.Bool
}

type mutedRefreshCtxKey struct{}

func (s *relayRefreshStream) serve(relay *relayserver.Server, attempt int32, w http.ResponseWriter, r *http.Request) {
	switch attempt {
	case 1:
		ctx := r.Context()
		if s.beforeReconnect == nil {
			ctx = context.WithValue(ctx, mutedRefreshCtxKey{}, &s.dropped)
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			select {
			case <-s.disconnect:
				cancel()
			case <-ctx.Done():
			}
		}()
		relay.ServeHTTP(w, r.WithContext(ctx))
	case 2, 3:
		if s.beforeReconnect != nil {
			s.requestedReplay.Store(r.Header.Get("Last-Event-ID") != "")
			if attempt == 2 {
				close(s.beforeReconnect)
			}
			select {
			case <-s.allowReconnect:
				relay.ServeHTTP(w, r)
			case <-r.Context().Done():
			}
			return
		}
		http.Error(w, "temporary SSE failure", http.StatusServiceUnavailable)
		s.rejected <- time.Now()
	default:
		if attempt == 4 {
			s.reconnected <- time.Now()
		}
		relay.ServeHTTP(w, r)
	}
}

func TestRelayReceiveBufferE2E(t *testing.T) {
	var passed []string
	t.Cleanup(func() {
		receipt, err := json.MarshalIndent(struct {
			Passed []string `json:"passed_scenarios"`
			Replay string   `json:"replay"`
		}{passed, "go test -race ./engine -run '^TestRelayReceiveBufferE2E$' -count=1 -v -artifacts"}, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "relay-receive-buffer.json"), receipt, 0o600); err != nil {
			t.Error(err)
		}
	})
	run := func(name string, test func(*testing.T)) {
		if t.Run(name, test) {
			passed = append(passed, name)
		}
	}
	run("startup_keeps_download_until_engine_ready", func(t *testing.T) {
		f := newRelayReceiveBufferFixture(t, nil, nil)
		f.send(t, "offline-before-engine-start")
		if got := f.server.ActiveTransferCount(); got != 1 {
			t.Fatalf("before startup: pending = %d, want 1", got)
		}

		release := make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		gate := &relayReceiveStartGate{reached: make(chan struct{}), release: release}
		receiver := f.newReceiver(t, gate, nil)
		t.Cleanup(unblock)
		started := make(chan error, 1)
		go func() { started <- receiver.Start(f.ctx) }()
		select {
		case <-gate.reached:
		case <-time.After(5 * time.Second):
			t.Fatal("receiver did not reach the startup gate")
		}
		waitUntil(t, 5*time.Second, "download while Engine is starting", func() bool { return f.downloads.Load() == 1 })
		select {
		case err := <-started:
			t.Fatalf("startup returned while its gate was closed: %v", err)
		case <-time.After(250 * time.Millisecond):
		}
		if n, a := f.server.ActiveTransferCount(), f.acks.Load(); n != 1 || a != 0 {
			t.Fatalf("before Engine is ready: pending=%d consume ACKs=%d, want 1 and 0", n, a)
		}
		unblock()
		if err := <-started; err != nil {
			t.Fatal(err)
		}
		waitForHistoryText(t, receiver, f.senderID, "offline-before-engine-start", 1)
		waitUntil(t, 5*time.Second, "consumption after history commit", func() bool { return f.server.ActiveTransferCount() == 0 })
	})
	run("mailbox_retry_while_sse_connected", func(t *testing.T) {
		f := newRelayReceiveBufferFixture(t, nil, nil)
		f.send(t, "recover-query-failure")
		f.failList.Store(true)

		receiver := f.startReceiver(t, nil)
		waitForHistoryText(t, receiver, f.senderID, "recover-query-failure", 1)
		waitUntil(t, 5*time.Second, "retry consumed transfer", func() bool { return f.server.ActiveTransferCount() == 0 })
		if got := f.listFailures.Load(); got != 1 {
			t.Fatalf("first query failure count = %d, want 1", got)
		}
		if got := f.streams.Load(); got != 1 {
			t.Fatalf("SSE start count = %d, want 1 continuous subscription", got)
		}
	})
	run("manual_refresh_checks_mailbox_and_resumes_disconnected_sse", func(t *testing.T) {
		f := newRelayReceiveBufferFixture(t, nil, nil)
		f.send(t, "manual-refresh-seed")
		stream := &relayRefreshStream{
			disconnect: make(chan struct{}), rejected: make(chan time.Time, 2),
			reconnected: make(chan time.Time, 1),
		}
		f.refreshStream.Store(stream)
		receiver := f.startReceiver(t, nil)
		waitForHistoryText(t, receiver, f.senderID, "manual-refresh-seed", 1)
		waitUntil(t, 5*time.Second, "startup relay scan and healthy SSE", func() bool {
			return f.streams.Load() == 1 && f.lists.Load() >= 2 && f.server.ActiveTransferCount() == 0
		})
		startupLists := f.lists.Load()
		f.send(t, "manual-refresh-with-live-sse")
		waitUntil(t, 5*time.Second, "live transfer notifications suppressed", func() bool {
			return stream.dropped.Load() == 2
		})
		if count := relayReceiveHistoryCount(t, f.ctx, receiver); count != 1 {
			t.Fatalf("history before manual refresh = %d, want only the seed", count)
		}
		if err := receiver.RefreshRelay(f.ctx); err != nil {
			t.Fatal(err)
		}
		waitForHistoryText(t, receiver, f.senderID, "manual-refresh-with-live-sse", 2)
		scans, streams := f.lists.Load(), f.streams.Load()
		if scans <= startupLists || streams != 1 {
			t.Fatalf("manual refresh did not scan on the existing SSE stream: scans=%d, streams=%d", scans, streams)
		}
		t.Logf("manual mailbox queries=%d; healthy SSE subscriptions=%d", scans-startupLists, streams)

		// Two failed reconnect attempts advance the automatic backoff to two
		// seconds. Manual refresh must wake the existing loop before it elapses.
		disconnectedAt := time.Now()
		close(stream.disconnect)
		var failedAt time.Time
		for range 2 {
			select {
			case failedAt = <-stream.rejected:
			case <-time.After(5 * time.Second):
				t.Fatal("receiver did not enter reconnect backoff")
			}
		}
		if failedAt.Sub(disconnectedAt) < time.Second {
			t.Fatal("refresh on a live stream affected a later disconnect's backoff")
		}
		// The server has written 503. Give the client time to read that response
		// and begin its backoff before issuing the explicit refresh.
		time.Sleep(100 * time.Millisecond)
		if err := receiver.RefreshRelay(f.ctx); err != nil {
			t.Fatal(err)
		}
		select {
		case reconnectedAt := <-stream.reconnected:
			elapsed := reconnectedAt.Sub(failedAt)
			if elapsed >= time.Second {
				t.Fatalf("SSE reconnect took %s after failure, want under one second", elapsed)
			}
			t.Logf("SSE reconnected %s after the injected failure during a two-second automatic backoff", elapsed)
		case <-time.After(time.Second):
			t.Fatal("manual refresh did not wake the SSE reconnect loop")
		}
		f.send(t, "live-transfer-after-manual-reconnect")
		waitForHistoryText(t, receiver, f.senderID, "live-transfer-after-manual-reconnect", 3)
	})
	run("websocket_open_recovers_transfer_after_first_list", func(t *testing.T) {
		f := newRelayReceiveBufferFixture(t, nil, nil)
		f.send(t, "sse-gap-seed")
		receiver := f.startReceiver(t, nil)
		waitForHistoryText(t, receiver, f.senderID, "sse-gap-seed", 1)
		waitUntil(t, 5*time.Second, "seed consumption", func() bool { return f.server.ActiveTransferCount() == 0 })
		if err := receiver.Close(f.ctx); err != nil {
			t.Fatal(err)
		}

		lists, streams := f.lists.Load(), f.streams.Load()
		f.pauseEvents.Store(true)
		resumeEvents := sync.OnceFunc(func() { close(f.resumeEvents) })
		receiver = f.startReceiver(t, nil)
		t.Cleanup(resumeEvents)
		select {
		case <-f.eventsReached:
		case <-time.After(5 * time.Second):
			t.Fatal("receiver did not reach the SSE subscription")
		}
		if got := f.lists.Load() - lists; got != 1 {
			t.Fatalf("mailbox scans before SSE opened = %d, want 1", got)
		}
		f.send(t, "sent-after-list-before-sse")
		if got := f.server.ActiveTransferCount(); got != 1 {
			t.Fatalf("pending transfers before SSE opened = %d, want 1", got)
		}
		resumeEvents()
		waitForHistoryText(t, receiver, f.senderID, "sent-after-list-before-sse", 2)
		waitUntil(t, 5*time.Second, "gap transfer consumed", func() bool { return f.server.ActiveTransferCount() == 0 })
		if got := f.streams.Load() - streams; got != 1 {
			t.Fatalf("SSE subscriptions after reopen = %d, want 1", got)
		}
	})
	run("unfinished_uploads_do_not_hold_slot_from_ready_transfers", func(t *testing.T) {
		f := newRelayReceiveBufferFixture(t, nil, nil)
		f.holdNextCommit.Store(true)
		f.send(t, "offline-unfinished-upload")
		receiver := f.startReceiver(t, nil)
		waitUntil(t, 5*time.Second, "SSE subscription and its mailbox scan", func() bool {
			return f.streams.Load() == 1 && f.lists.Load() >= 2
		})
		ops, err := receiver.ListOperations(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, op := range ops {
			if op.Receive != nil {
				t.Fatal("the incomplete mailbox entry occupied the slot")
			}
		}

		f.holdNextCommit.Store(true)
		f.send(t, "live-unfinished-upload")
		waitUntil(t, 5*time.Second, "live incomplete upload acquired the slot", func() bool {
			ops, err := receiver.ListOperations(f.ctx)
			return err == nil && len(ops) == 1 && ops[0].Receive != nil && ops[0].Receive.State == engineapi.ReceiveReceiving
		})
		f.send(t, "ready-upload-behind-stalled-upload")
		waitUntil(t, 8*time.Second, "slot yielded and ready transfer consumed", func() bool {
			return f.acks.Load() == 1 && f.server.ActiveTransferCount() == 2
		})
		waitForHistoryText(t, receiver, f.senderID, "ready-upload-behind-stalled-upload", 1)
		if got := f.downloads.Load(); got != 1 {
			t.Fatalf("content downloads = %d, want only the ready transfer", got)
		}
	})
	run("startup_selects_latest_and_manual_refresh_drains_older_entries", func(t *testing.T) {
		downloadGate, ackGate := make(chan struct{}), make(chan struct{})
		releaseDownload := sync.OnceFunc(func() { close(downloadGate) })
		releaseAck := sync.OnceFunc(func() { close(ackGate) })
		f := newRelayBufferWithRetention(t, downloadGate, ackGate, 24*time.Hour)
		f.send(t, "backlog-marker-one")
		f.send(t, "backlog-marker-two")
		f.send(t, "backlog-marker-three")
		if got := f.server.ActiveTransferCount(); got != 3 {
			t.Fatalf("offline backlog = %d, want 3", got)
		}

		receiver := f.startReceiver(t, nil)
		t.Cleanup(releaseDownload)
		t.Cleanup(releaseAck)
		waitUntil(t, 5*time.Second, "first file download", func() bool { return f.downloads.Load() > 0 })
		time.Sleep(200 * time.Millisecond)
		if got := f.downloads.Load(); got != 1 {
			t.Fatalf("downloads with an occupied slot = %d, want 1", got)
		}
		if got := f.acks.Load(); got != 0 {
			t.Fatalf("consume ACKs before content download = %d, want 0", got)
		}
		releaseDownload()
		waitUntil(t, 5*time.Second, "first consume ACK", func() bool { return f.acks.Load() > 0 })
		waitForHistoryText(t, receiver, f.senderID, "backlog-marker-three", 1)
		if err := receiver.RefreshRelay(f.ctx); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 5*time.Second, "older history commits while first ACK is held", func() bool {
			return relayReceiveHistoryCount(t, f.ctx, receiver) == 3
		})
		if f.firstAckEnded.Load() {
			t.Fatal("manual refresh waited for the held ACK")
		}
		releaseAck()
		waitForHistoryText(t, receiver, f.senderID, "backlog-marker-one", 3)
		waitForHistoryText(t, receiver, f.senderID, "backlog-marker-two", 3)
		waitUntil(t, 5*time.Second, "all transfers consumed", func() bool { return f.server.ActiveTransferCount() == 0 })
	})
	run("reconnect_selects_latest_and_leaves_older_entries_until_expiry", func(t *testing.T) {
		f := newRelayBufferWithRetention(t, nil, nil, 24*time.Hour)
		f.send(t, "relay-reconnect-seed")
		allowReconnect := make(chan struct{})
		reconnect := sync.OnceFunc(func() { close(allowReconnect) })
		stream := &relayRefreshStream{
			disconnect: make(chan struct{}), beforeReconnect: make(chan struct{}), allowReconnect: allowReconnect,
		}
		f.refreshStream.Store(stream)
		receiver := f.startReceiver(t, nil)
		t.Cleanup(reconnect)
		waitForHistoryText(t, receiver, f.senderID, "relay-reconnect-seed", 1)
		waitUntil(t, 5*time.Second, "initial stream connected and scanned", func() bool {
			return f.streams.Load() == 1 && f.lists.Load() >= 2
		})
		f.send(t, "relay-live-before-reconnect")
		waitForHistoryText(t, receiver, f.senderID, "relay-live-before-reconnect", 2)
		waitUntil(t, 5*time.Second, "initial transfers consumed", func() bool { return f.server.ActiveTransferCount() == 0 })
		close(stream.disconnect)
		select {
		case <-stream.beforeReconnect:
		case <-time.After(5 * time.Second):
			t.Fatal("receiver did not start reconnecting")
		}
		f.send(t, "relay-reconnect-older")
		f.send(t, "relay-reconnect-newest")
		reconnect()
		waitForHistoryText(t, receiver, f.senderID, "relay-reconnect-newest", 3)
		waitUntil(t, 5*time.Second, "newest transfer consumed", func() bool { return f.server.ActiveTransferCount() == 1 })
		if stream.requestedReplay.Load() {
			t.Fatal("receiver requested a replay of disconnected mailbox events")
		}
		if err := receiver.Close(f.ctx); err != nil {
			t.Fatal(err)
		}
		lists := f.lists.Load()
		f.refreshStream.Store(nil)
		receiver = f.startReceiver(t, nil)
		waitUntil(t, 5*time.Second, "restart and connection scans", func() bool { return f.lists.Load() >= lists+2 })
		if got := f.downloads.Load(); got != 3 {
			t.Fatalf("downloads including seed, live and newest = %d, want 3", got)
		}
		if got := f.server.ActiveTransferCount(); got != 1 {
			t.Fatalf("older entries retained after restart = %d, want 1", got)
		}
		f.clockOffset.Store(int64(relaycrypto.MaxTTL + time.Second))
		if got := f.server.ActiveTransferCount(); got != 1 {
			t.Fatalf("older entries after 30 minutes = %d, want 1", got)
		}
		f.clockOffset.Store(int64(f.retention + time.Second))
		if got := f.server.ActiveTransferCount(); got != 0 {
			t.Fatalf("older entries after expiry = %d, want 0", got)
		}
		if err := receiver.RefreshRelay(f.ctx); err != nil {
			t.Fatal(err)
		}
		waitForHistoryText(t, receiver, f.senderID, "relay-reconnect-newest", 3)
	})
	run("receiver_stops_before_commit", func(t *testing.T) {
		downloadGate := make(chan struct{})
		releaseDownload := sync.OnceFunc(func() { close(downloadGate) })
		f := newRelayReceiveBufferFixture(t, downloadGate, nil)
		f.send(t, "interrupt-before-history")
		receiver := f.startReceiver(t, nil)
		t.Cleanup(releaseDownload)
		waitUntil(t, 5*time.Second, "blocked content download", func() bool { return f.downloads.Load() == 1 })
		if got := relayReceiveHistoryCount(t, f.ctx, receiver); got != 0 {
			t.Fatalf("history while ciphertext download is blocked = %d, want 0", got)
		}
		if err := receiver.Close(f.ctx); err != nil {
			t.Fatal(err)
		}
		if n, a := f.server.ActiveTransferCount(), f.acks.Load(); n != 1 || a != 0 {
			t.Fatalf("after stop: pending=%d consume ACKs=%d, want 1 and 0", n, a)
		}
		releaseDownload()
		receiver = f.startReceiver(t, nil)
		waitForHistoryText(t, receiver, f.senderID, "interrupt-before-history", 1)
		waitUntil(t, 5*time.Second, "reopened receiver consumes transfer", func() bool { return f.server.ActiveTransferCount() == 0 })
	})
	run("ack_failure_survives_restart", func(t *testing.T) {
		f := newRelayReceiveBufferFixture(t, nil, nil)
		f.send(t, "commit-before-ack-failure")
		f.failAck.Store(true)
		receiver := f.startReceiver(t, nil)
		waitUntil(t, 5*time.Second, "failed consume confirmation attempt", func() bool { return f.acks.Load() > 0 })
		waitForHistoryText(t, receiver, f.senderID, "commit-before-ack-failure", 1)
		if got := f.server.ActiveTransferCount(); got != 1 {
			t.Fatalf("after failed ACK: pending = %d, want 1", got)
		}
		if err := receiver.Close(f.ctx); err != nil {
			t.Fatal(err)
		}

		f.failAck.Store(false)
		receiver = f.startReceiver(t, nil)
		waitUntil(t, 5*time.Second, "duplicate acknowledged after restart", func() bool { return f.server.ActiveTransferCount() == 0 })
		waitForHistoryText(t, receiver, f.senderID, "commit-before-ack-failure", 1)
	})
	run("history_failure_leaves_transfer_pending", func(t *testing.T) {
		f := newRelayReceiveBufferFixture(t, nil, nil)
		f.send(t, "content-over-history-cap")
		f.historyCap = 1
		receiver := f.startReceiver(t, nil)
		waitUntil(t, 5*time.Second, "history capacity failure", func() bool {
			ops, err := receiver.ListOperations(f.ctx)
			if err != nil {
				return false
			}
			for _, op := range ops {
				if op.Receive != nil && op.Receive.State == engineapi.ReceiveFailed {
					return true
				}
			}
			return false
		})
		if n, a, h := f.server.ActiveTransferCount(), f.acks.Load(), relayReceiveHistoryCount(t, f.ctx, receiver); n != 1 || a != 0 || h != 0 {
			t.Fatalf("after history failure: pending=%d consume ACKs=%d history=%d, want 1, 0 and 0", n, a, h)
		}
		if err := receiver.Close(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.historyCap = 0
		receiver = f.startReceiver(t, nil)
		waitForHistoryText(t, receiver, f.senderID, "content-over-history-cap", 1)
		waitUntil(t, 5*time.Second, "consume confirmation after capacity recovery", func() bool { return f.server.ActiveTransferCount() == 0 })
	})
	run("persist_false_delivered_without_consumption", func(t *testing.T) {
		f := newRelayReceiveBufferFixture(t, nil, nil)
		f.send(t, "transient-receipt")
		receiver := f.startReceiver(t, relayTransientProcessor{})
		waitUntil(t, 5*time.Second, "transient Received item", func() bool {
			items, err := receiver.ListReceived(f.ctx)
			return err == nil && len(items) == 1 && items[0].HistoryID == ""
		})
		if got := relayReceiveHistoryCount(t, f.ctx, receiver); got != 0 {
			t.Fatalf("persist=false history entries = %d, want 0", got)
		}
		f.send(t, "first-persistent-receipt")
		waitForHistoryText(t, receiver, f.senderID, "first-persistent-receipt", 1)
		waitUntil(t, 5*time.Second, "persistent receipt alone consumed", func() bool { return f.server.ActiveTransferCount() == 1 })
		if err := receiver.Close(f.ctx); err != nil {
			t.Fatal(err)
		}

		f.send(t, "second-persistent-receipt")
		receiver = f.startReceiver(t, relayTransientProcessor{})
		waitForHistoryText(t, receiver, f.senderID, "second-persistent-receipt", 2)
		waitUntil(t, 5*time.Second, "only transient receipt remains after restart", func() bool { return f.server.ActiveTransferCount() == 1 })
		items, err := receiver.ListReceived(f.ctx)
		if err != nil || len(items) != 1 || items[0].HistoryID == "" {
			t.Fatalf("transient receipt was published again after restart, count=%d error=%v", len(items), err)
		}
		if got := f.acks.Load(); got != 2 {
			t.Fatalf("consume ACK count = %d, want two persistent receipts only", got)
		}
		if err := receiver.Close(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.clockOffset.Store(int64(11 * time.Minute))
		if got := f.server.ActiveTransferCount(); got != 0 {
			t.Fatalf("after relay expiration: pending = %d, want 0", got)
		}
	})
}

type relayTransientProcessor struct{}

func (relayTransientProcessor) Spec() plugin.Spec {
	return plugin.Spec{
		ID: "test.transient-relay", Version: "1.0.0", APIVersion: 1,
		Capabilities: []string{plugin.CapProcessor},
	}
}

func (relayTransientProcessor) Init(context.Context, plugin.Host, plugin.Config) error {
	return nil
}

func (relayTransientProcessor) Start(context.Context) error { return nil }
func (relayTransientProcessor) Close(context.Context) error { return nil }

func (relayTransientProcessor) Process(_ context.Context, c plugin.ProcessContext) error {
	if c.Item().Text == "transient-receipt" {
		return c.SetPersist(false)
	}
	return nil
}
