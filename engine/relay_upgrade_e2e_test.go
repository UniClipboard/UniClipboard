package engine_test

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/internal/sqldb"
)

// TestRelayProfileUpgradeE2E covers a missing capability table blocking reads
// and writes, lost history or trust on upgrade, and an offline send that never
// reaches receiver history even after both profiles reopen.
func TestRelayProfileUpgradeE2E(t *testing.T) {
	for _, fixture := range []struct {
		name         string
		priorVersion int
		prepare      string
	}{
		{name: "fresh"},
		{
			name:         "released_v9",
			priorVersion: 9,
			prepare: `DROP TABLE IF EXISTS device_relay_original_images;
DROP TABLE IF EXISTS device_relay_original_images_v2;
PRAGMA user_version = 9;`,
		},
		{
			name:         "affected_v10",
			priorVersion: 10,
			prepare:      `DROP TABLE IF EXISTS device_relay_original_images; PRAGMA user_version = 10;`,
		},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			ctx := t.Context()
			relay := relayserver.New(relayserver.Config{})
			t.Cleanup(relay.Close)
			server := httptest.NewServer(relay)
			t.Cleanup(server.Close)
			senderDir, receiverDir := relayUpgradeDataDir(t), relayUpgradeDataDir(t)
			start := func(name, dir string, blocked bool) *engine.Engine {
				transport := newToggleTransport()
				transport.SetBlocked(blocked)
				return startRelayTestEngineWithPlugin(t, name, server.URL, true, 10<<20,
					tailcat.NewOn(transport), engine.Options{DataDir: dir})
			}
			sender := start("desktop", senderDir, false)
			receiver := start("phone", receiverDir, false)
			senderID, receiverID := pairAndConnect(t, sender, receiver)
			waitForRelayUpgradeBinding(t, sender, receiverID, engineapi.Connected)

			// Keep a received history record and the saved route on the profile
			// being upgraded. Both belong to the same existing device binding.
			const beforeText = "relay-upgrade-existing-history"
			sendDiagnosticText(ctx, t, receiver, senderID, "before-upgrade", beforeText,
				engineapi.TargetSent, engineapi.ReceiptStageRemoteReceived)
			beforeID := waitForHistoryText(t, sender, receiverID, beforeText, 1)
			if fixture.prepare != "" {
				if err := sender.Close(ctx); err != nil {
					t.Fatal(err)
				}
				prepareRelayUpgradeProfile(t, senderDir, fixture.prepare)
				// Start without P2P to prove the saved route is readable before
				// a new exchange could replace it.
				sender = start("desktop", senderDir, true)
				waitForRelayUpgradeBinding(t, sender, receiverID, engineapi.Disconnected)
				if got := waitForHistoryText(t, sender, receiverID, beforeText, 1); got != beforeID {
					t.Fatal("upgrade changed the existing history record")
				}
				if err := sender.Close(ctx); err != nil {
					t.Fatal(err)
				}
				sender = start("desktop", senderDir, false)
				waitForRelayUpgradeBinding(t, sender, receiverID, engineapi.Connected)
				waitForRelayUpgradeExchange(t, senderDir)
			}

			if err := receiver.Close(ctx); err != nil {
				t.Fatal(err)
			}
			waitForRelayUpgradeBinding(t, sender, receiverID, engineapi.Disconnected)
			const offlineText = "relay-upgrade-offline-delivery"
			sendRelayDiagnosticText(ctx, t, sender, receiverID, "after-upgrade", offlineText, engineapi.TargetSent)
			if got := relay.ActiveTransferCount(); got != 1 {
				t.Fatalf("pending Relay transfers = %d, want 1", got)
			}
			receiver = start("phone", receiverDir, true)
			waitForHistoryText(t, receiver, senderID, offlineText, 2)
			waitUntil(t, 5*time.Second, "Relay consumption after upgrade",
				func() bool { return relay.ActiveTransferCount() == 0 })

			receipt, err := json.MarshalIndent(map[string]any{
				"fixture": fixture.name, "prior_schema_version": fixture.priorVersion,
				"route_ready": true, "sender_receipt": "relay_stored",
				"receiver_history_verified": true, "relay_consumed": true,
				"replay": "go test -race ./engine -run '^TestRelayProfileUpgradeE2E$' -count=1 -v -artifacts",
			}, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "relay-profile-upgrade.json"),
				append(receipt, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func relayUpgradeDataDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func waitForRelayUpgradeBinding(t *testing.T, eng *engine.Engine, peerID string, connection engineapi.Connection) {
	t.Helper()
	waitUntil(t, 5*time.Second, "paired device and readable Relay route ("+string(connection)+")", func() bool {
		devices, err := eng.ListDevices(t.Context())
		if err != nil || len(devices) != 1 || devices[0].ID != peerID || len(devices[0].Bindings) != 1 {
			return false
		}
		b := devices[0].Bindings[0]
		return b.State == engineapi.BindingAuthorized && b.Connection == connection && b.RelayRouteReady
	})
}

func prepareRelayUpgradeProfile(t *testing.T, dir, ddl string) {
	t.Helper()
	db, err := sql.Open(sqldb.Driver, "file:"+filepath.Join(dir, "unic.db")+sqldb.WriteOptions)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	// Mark the saved route so the test can verify a subsequent write.
	if _, err := db.Exec(ddl + "\nUPDATE device_relay_routes SET updated_ms = 1;"); err != nil {
		t.Fatal(err)
	}
}

func waitForRelayUpgradeExchange(t *testing.T, dir string) {
	t.Helper()
	db, err := sql.Open(sqldb.Driver, "file:"+filepath.Join(dir, "unic.db")+sqldb.SearchOptions)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	waitUntil(t, 5*time.Second, "new Relay route saved after reconnect", func() bool {
		var updated int64
		err := db.QueryRowContext(t.Context(), "SELECT updated_ms FROM device_relay_routes").Scan(&updated)
		return err == nil && updated > 1
	})
}
