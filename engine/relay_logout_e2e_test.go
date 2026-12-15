package engine_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type logoutReproTransport struct{ *toggleTransport }

func (*logoutReproTransport) Path(net.Conn, bool) string { return rpc.LinkPathUnknown }

type logoutRelayAuth struct{ configured atomic.Bool }

func (*logoutRelayAuth) AccessKey(string) (string, bool)                     { return "", true }
func (*logoutRelayAuth) OnUnauthorized(context.Context, string, string) bool { return false }
func (a *logoutRelayAuth) RelayConfiguredEnabled() bool                      { return a.configured.Load() }

func TestRelayLogoutKeepsOnlineP2P(t *testing.T) {
	ctx := t.Context()
	relay := relayserver.New(relayserver.Config{MaxTransferBytes: 10 << 20})
	t.Cleanup(relay.Close)
	var relayCreates atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/transfers") ||
			strings.HasSuffix(r.URL.Path, "/reserved-transfers")) {
			relayCreates.Add(1)
		}
		relay.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	start := func(name string, transport *toggleTransport, auth engineapi.RelayAuthProvider) *engine.Engine {
		return startRelayTestEngineWithPlugin(t, name, server.URL, true, 10<<20,
			tailcat.NewOn(&logoutReproTransport{transport}), engine.Options{RelayAuth: auth})
	}
	auth := &logoutRelayAuth{}
	auth.configured.Store(true)
	desktopTransport, phoneTransport := newToggleTransport(), newToggleTransport()
	desktop, phone := start("Desktop", desktopTransport, nil), start("Phone", phoneTransport, auth)
	desktopID, phoneID := pairAndConnect(t, desktop, phone)
	peerState := func(connected, relayReady bool) bool {
		ds, err := desktop.ListDevices(ctx)
		return err == nil && len(ds) == 1 && len(ds[0].Bindings) == 1 &&
			(ds[0].Bindings[0].Connection == engineapi.Connected) == connected &&
			ds[0].Bindings[0].RelayRouteReady == relayReady
	}
	waitUntil(t, 5*time.Second, "authenticated session and saved Relay route", func() bool { return peerState(true, true) })

	setEffectiveRelay := func(enabled bool) {
		t.Helper()
		state, err := phone.GetState(ctx)
		if err != nil {
			t.Fatal(err)
		}
		state.Settings.Value.Sync.Relay.Enabled = enabled
		if _, err := phone.UpdateSettings(ctx, engine.UpdateSettingsRequest{
			ExpectedRevision: state.Settings.Revision, Value: state.Settings.Value,
		}); err != nil {
			t.Fatal(err)
		}
	}
	send := func(sender *engine.Engine, requestID, body string) engine.TargetStatus {
		t.Helper()
		sub, err := sender.CommitAutomaticText(ctx, engineapi.AutomaticTextRequest{RequestID: engineapi.RequestID(requestID), Text: body})
		if err != nil || sub.OperationID == "" {
			t.Fatalf("expected send operation, got %v", err)
		}
		var op engine.Operation
		waitUntil(t, 5*time.Second, "terminal send outcome", func() bool {
			op, err = sender.GetOperation(ctx, sub.OperationID)
			return err == nil && op.Done() && len(op.Targets) == 1
		})
		return op.Targets[0]
	}
	// A Cloud credential hold changes effective Relay without disabling it in
	// the host configuration. Its registered route still accepts offline work.
	setEffectiveRelay(false)
	const heldText = "text queued while the receiver renews credentials"
	held := send(desktop, "held", heldText)
	if held.State != engineapi.TargetSent || held.TransportRoute != engineapi.RouteRelay || held.ReceiptStage != engineapi.ReceiptStageRelayStored ||
		relayCreates.Load() != 1 || !peerState(true, true) {
		t.Fatalf("temporary credential hold lost offline Relay: state=%s route=%s receipt=%s", held.State, held.TransportRoute, held.ReceiptStage)
	}

	// Signing out during the hold changes only the durable setting. The
	// already-disabled Engine must still notify the peer.
	auth.configured.Store(false)
	phone.NotifyRelayAuthChanged()
	waitUntil(t, 5*time.Second, "Relay route withdrawn on the live session", func() bool { return peerState(true, false) })

	reverse := send(phone, "phone-to-desktop", "reverse test fixture")
	if reverse.State != engineapi.TargetSent || reverse.TransportRoute != engineapi.RouteP2P || reverse.ReceiptStage != engineapi.ReceiptStageRemoteReceived {
		t.Fatalf("reverse path: state=%s route=%s receipt=%s", reverse.State, reverse.TransportRoute, reverse.ReceiptStage)
	}
	waitForHistoryText(t, desktop, phoneID, "reverse test fixture", 2)
	t.Log("phone to desktop: P2P remote receipt after phone disabled Relay")

	forward := send(desktop, "desktop-to-phone", "forward test fixture")
	if forward.State != engineapi.TargetSent || forward.TransportRoute != engineapi.RouteP2P || forward.ReceiptStage != engineapi.ReceiptStageRemoteReceived {
		t.Fatalf("expected P2P remote receipt: state=%s route=%s receipt=%s relay_pending=%d",
			forward.State, forward.TransportRoute, forward.ReceiptStage, relay.ActiveTransferCount())
	}
	waitForHistoryText(t, phone, desktopID, "forward test fixture", 2)
	if got := relayCreates.Load(); got != 1 {
		t.Fatalf("created %d Relay transfers, want only the pre-logout transfer", got)
	}

	auth.configured.Store(true)
	setEffectiveRelay(true)
	waitUntil(t, 5*time.Second, "Relay route advertised after re-enabling", func() bool { return peerState(true, true) })
	waitForHistoryText(t, phone, desktopID, heldText, 3)

	desktopTransport.SetBlocked(true)
	phoneTransport.SetBlocked(true)
	waitUntil(t, 5*time.Second, "disconnected peer retains its Relay profile", func() bool { return peerState(false, true) })
	auth.configured.Store(false)
	setEffectiveRelay(false)
	desktopTransport.SetBlocked(false)
	phoneTransport.SetBlocked(false)
	for _, node := range []*engine.Engine{desktop, phone} {
		if err := node.NotifyNetworkChanged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	waitUntil(t, 5*time.Second, "Relay route withdrawn after reconnecting", func() bool { return peerState(true, false) })
}
