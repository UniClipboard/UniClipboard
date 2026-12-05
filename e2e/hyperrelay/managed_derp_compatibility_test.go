package hyperrelay

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

// TestManagedDERPLegacyPeer uses the normal fixture binaries plus unicd-legacy
// built from the specified baseline source. Only the new peer requests a transition.
func TestManagedDERPLegacyPeer(t *testing.T) {
	bin := os.Getenv("UNIC_MANAGED_DERP_E2E_BIN")
	if bin == "" {
		t.Skip("set UNIC_MANAGED_DERP_E2E_BIN to the built binaries")
	}
	oldBinary := filepath.Join(bin, "unicd-legacy")
	_, err := os.Stat(oldBinary)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("add unicd-legacy built from 53af6af5637396900992166e1256bda42cb8cfd7")
	}
	require(t, "locate the baseline daemon binary", err)
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	t.Cleanup(cancel)
	stack := startManagedRelay(ctx, t, bin)
	legacy := newLegacyDERP(t, stack)
	legacy.start(ctx, t)
	modern := newMigrationProfile(t, stack, "modern", legacy.mapURL)
	baseline := newMigrationProfile(t, stack, "baseline", legacy.mapURL)
	baseline.profile.bin = oldBinary
	modern.start(ctx, t, "none")
	baseline.process = baseline.profile.start(ctx, t, true)
	waitManaged(ctx, t, "the baseline daemon status without DERP transition support", func(probe context.Context) bool {
		state, err := baseline.profile.client.Status(probe)
		return err == nil && state.ID != "" && state.DERP == nil
	})
	verifyLegacyTransitionAPI(ctx, t, baseline.profile)
	pairManagedPeers(ctx, t, modern.profile.client, baseline.profile.client)
	modern.capture(ctx, t)
	baseline.capture(ctx, t)
	before := verifyMigrationRoute(ctx, t, legacy.counters, modern, baseline, "mixed-pair-before-prepare")
	t.Logf("PASS mixed-version pairing and old DERP, forwarded_packets_delta=%d, receiver_sha256=%x, reverse_receiver_sha256=%x",
		before.packets, before.forward, before.reverse)

	modern.configureManaged(ctx, t, stack)
	modern.process.stop(t)
	baseline.profile.waitConnected(ctx, t, false)
	modern.start(ctx, t, "required")
	modern.profile.waitConnected(ctx, t, true)
	baseline.profile.waitConnected(ctx, t, true)
	verifyLegacyBinding(ctx, t, modern, baseline)
	verifyBaselineBinding(ctx, t, baseline, modern)

	newDERPBefore := stack.packetsSent(ctx, t)
	requestMigration(ctx, t, false, modern)
	prepared := modern.waitLocalEndpoint(ctx, t, "prepared", 0)
	if prepared.Prepared == nil || prepared.Active != nil || prepared.Generation != 1 {
		t.Fatal("preparation replaced the old authority without a compatible peer")
	}
	after := verifyMigrationRoute(ctx, t, legacy.counters, modern, baseline, "mixed-pair-after-prepare")
	verifyLegacyBinding(ctx, t, modern, baseline)
	verifyBaselineBinding(ctx, t, baseline, modern)
	if final := modern.waitLocalEndpoint(ctx, t, "prepared", 0); final.Active != nil || final.Generation != prepared.Generation {
		t.Fatal("an unsupported peer made the candidate authoritative")
	}
	if newPackets := stack.packetsSent(ctx, t) - newDERPBefore; newPackets != 0 {
		t.Fatalf("the candidate DERP unexpectedly forwarded %d packets", newPackets)
	}
	if baseline.profile.requireCommit(ctx, t, "mixed-pair-before-prepare-forward", modern.id) != before.forward {
		t.Fatal("preparing the candidate affected baseline history")
	}
	t.Logf("PASS baseline endpoint and trust retained while the new endpoint stayed prepared, old_forwarded_packets_delta=%d, new_forwarded_packets_delta=0, receiver_sha256=%x, reverse_receiver_sha256=%x",
		after.packets, after.forward, after.reverse)
}

func verifyLegacyTransitionAPI(ctx context.Context, t *testing.T, profile managedProfile) {
	t.Helper()
	client := api.NewClient(profile.socket)
	var status int
	client.WrapTransport(func(base http.RoundTripper) http.RoundTripper {
		return checkRelayProjection(func(r *http.Request) (*http.Response, error) {
			resp, err := base.RoundTrip(r)
			if err == nil {
				status = resp.StatusCode
			}
			return resp, err
		})
	})
	if _, err := client.BeginDERPTransition(ctx, false); err == nil || status != http.StatusNotFound {
		t.Fatalf("the baseline transition endpoint returned HTTP %d instead of 404", status)
	}
}

func verifyBaselineBinding(ctx context.Context, t *testing.T, baseline, peer *migrationProfile) {
	t.Helper()
	state, err := baseline.profile.client.Status(ctx)
	require(t, "read the baseline trusted binding", err)
	if state.ID != baseline.id || state.DERP != nil || len(state.Pending) != 0 || len(state.Peers) != 1 ||
		state.Peers[0].ID != peer.id || !state.Peers[0].Connected || len(state.Peers[0].Bindings) != 1 {
		t.Fatal("the baseline stopped using the confirmed identity and existing connection")
	}
	current, original := state.Peers[0].Bindings[0], baseline.bindings[0]
	if current.ID != original.ID || current.Revision != original.Revision || current.State != original.State ||
		current.SyncEnabled != original.SyncEnabled || current.Policy != original.Policy {
		t.Fatal("the baseline authorization or binding policy changed")
	}
	var addr []byte
	err = baseline.db.QueryRowContext(ctx, "SELECT endpoint FROM device_bindings WHERE id=? AND state='authorized'", original.ID).Scan(&addr)
	require(t, "read the baseline fixture's original persisted route", err)
	if string(addr) != peer.original.Addr || baseline.readEndpoint(t).Addr != baseline.original.Addr {
		t.Fatal("the baseline lost the previously verified listener")
	}
}
