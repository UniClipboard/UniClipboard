package e2e

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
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
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/relayserver"
)

// TestLANDirectMixedRoutes runs four real service processes and the CLI. The
// Tailcat seam reports direct traffic; the Relay server and storage are local fixtures.
func TestLANDirectMixedRoutes(t *testing.T) {
	requireLANProcessFixture(t)
	t.Setenv("UNIC_RELAY_URL", "")
	t.Setenv("UNIC_RELAY_ACCESS_KEY", "")
	relay := relayserver.New(relayserver.Config{KeepaliveInterval: 50 * time.Millisecond})
	var created, downloads, acks atomic.Int32
	var relayWrites atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_s3/") || r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transfers") {
			// Count even an empty or chunked request. No request implies no payload.
			relayWrites.Add(1)
		}
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transfers"):
			created.Add(1)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/_s3/"):
			downloads.Add(1)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/ack"):
			acks.Add(1)
		}
		relay.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(relay.Close)

	a, b, c, d := newObservabilityRun(t), newObservabilityRun(t), newObservabilityRun(t), newObservabilityRun(t)
	a.artifactName, b.artifactName = "lan-route-sender", "lan-route-lan"
	c.artifactName, d.artifactName = "lan-route-direct", "lan-route-relay"
	cfg := func(lanEnabled bool) string {
		return fmt.Sprintf("[audit]\nenabled=true\n[telemetry]\nenabled=false\n[sync]\ncross_network_file_max_bytes=64\n[sync.lan_direct]\nenabled=%t\n[sync.relay]\nenabled=true\nurl=%q\n", lanEnabled, server.URL)
	}
	for i, h := range []*observabilityRun{a, b, c, d} {
		h.startConfig(t, cfg(i < 2))
	}
	t.Cleanup(func() { a.stop(t); b.stop(t); c.stop(t); d.stop(t) })
	for _, h := range []*observabilityRun{b, c, d} {
		pairSyncServices(t, a, h)
	}
	targetID := func(h *observabilityRun) string {
		var status api.Status
		if json.Unmarshal(h.get(t, "/v1/status"), &status) != nil || status.ID == "" {
			t.Fatal("read fixture node identity")
		}
		return status.ID
	}
	lanID, directID, relayID := targetID(b), targetID(c), targetID(d)
	peerReady := func(id string, connected bool, relayReady bool) bool {
		var status api.Status
		if json.Unmarshal(a.get(t, "/v1/status"), &status) != nil {
			t.Fatal("read sender fixture status")
		}
		for _, p := range status.Peers {
			if p.ID == id {
				return p.Connected == connected && len(p.Bindings) == 1 && p.Bindings[0].RelayRouteReady == relayReady
			}
		}
		return false
	}
	a.eventually(t, func() bool {
		return peerReady(lanID, true, true) && peerReady(directID, true, true) && peerReady(relayID, true, true) &&
			lanCandidateCount(t, a) == 1 && lanCandidateCount(t, b) == 1
	})
	if lanCandidateCount(t, c) != 0 || lanCandidateCount(t, d) != 0 {
		t.Fatal("LAN-disabled peers introduced candidates")
	}
	syncControl(t, a, "path-direct")
	syncControl(t, c, "path-direct")
	d.stop(t)
	a.eventually(t, func() bool { return peerReady(relayID, false, true) })

	type traffic struct {
		Written    int64
		Offers     int64
		OfferBytes int64 `json:"offer_bytes"`
	}
	written := func() traffic {
		var n traffic
		if json.Unmarshal(a.get(t, "/test/sync/written"), &n) != nil {
			t.Fatal("missing transport byte count")
		}
		return n
	}
	baseline := written()
	payload := strings.Repeat("one operation, three routes\n", 224)
	op, exit := lanFixtureSendOperation(t, a, []string{lanID, directID, relayID}, payload)
	if exit != 0 || op.Outcome != engineapi.OutcomeSuccess || len(op.Targets) != 3 {
		t.Fatalf("mixed send exit=%d outcome=%s targets=%d", exit, op.Outcome, len(op.Targets))
	}
	wantRoutes := map[string]engineapi.TransportRoute{lanID: engineapi.RouteLANDirect, directID: engineapi.RouteP2P, relayID: engineapi.RouteRelay}
	wantReceipts := map[string]engineapi.ReceiptStage{lanID: engineapi.ReceiptStageRemoteReceived, directID: engineapi.ReceiptStageRemoteReceived, relayID: engineapi.ReceiptStageRelayStored}
	for _, target := range op.Targets {
		if target.State != engineapi.TargetSent || target.TransportRoute != wantRoutes[target.TargetID] || target.ReceiptStage != wantReceipts[target.TargetID] {
			t.Fatalf("unexpected target state=%s route=%s receipt=%s", target.State, target.TransportRoute, target.ReceiptStage)
		}
		delete(wantRoutes, target.TargetID)
	}
	if len(wantRoutes) != 0 {
		t.Fatal("expected each selected device exactly once")
	}
	if created.Load() != 1 || relay.ActiveTransferCount() != 1 || downloads.Load() != 0 {
		t.Fatal("Relay must have one stored transfer and no download while its receiver is stopped")
	}
	a.eventually(t, func() bool { return hasLANFixtureDirectAudit(t, a, op, directID) })
	for _, h := range []*observabilityRun{b, c} {
		h.eventually(t, func() bool { return lanBoardMatches(h, engine.MimeText, []byte(payload)) })
		if countLANRemoteHistory(t, h) != 1 {
			t.Fatal("LAN or direct P2P receiver did not commit exactly once")
		}
	}

	d.startConfig(t, cfg(false))
	d.eventually(t, func() bool { return countLANRemoteHistory(t, d) == 1 })
	a.eventually(t, func() bool { return relay.ActiveTransferCount() == 0 && relay.StoredObjectCount() == 0 })
	if created.Load() != 1 || downloads.Load() != 1 || acks.Load() != 1 || countLANRemoteHistory(t, d) != 1 || countLANRemoteHistory(t, a) != 0 {
		t.Fatal("expected one Relay creation, download, acknowledgement and receiver commit with no sender echo")
	}

	t.Logf("fixture SHA-256: %x", sha256.Sum256([]byte(payload)))
	t.Log("one operation, three unique targets, lan_direct and direct p2p remote_received, relay_stored until receiver restart")
	t.Log("three receiver commits, one Relay creation, one download and one acknowledgement, zero pending Relay objects")

	// The same recipient has no LAN candidate and retains both other
	// routes. Calibrate the counters with the successful mixed send above.
	if written().Written <= baseline.Written || relayWrites.Load() == 0 {
		t.Fatal("uncalibrated transport counters")
	}
	blocked := func(t *testing.T, path string) {
		t.Helper()
		if !peerReady(directID, true, true) || lanCandidateCount(t, c) != 0 {
			t.Fatal("missing alternative routes")
		}
		file := filepath.Join(a.dir, "blocked-"+path)
		if err := os.WriteFile(file, make([]byte, 65), 0o600); err != nil {
			t.Fatal("create over-limit input")
		}
		history := countLANRemoteHistory(t, c)
		before, requests := written(), relayWrites.Load()
		target, exit := lanFixtureSend(t, a, directID, "-f", file)
		if exit != 4 {
			t.Fatalf("over-limit exit=%d", exit)
		}
		// A disabled LAN receiver can still advertise the released
		// file control capability. Account for its rejected offer separately.
		time.Sleep(time.Second)
		after := written()
		delta, uploads := after.Written-before.Written, relayWrites.Load()-requests
		offers, control := after.Offers-before.Offers, after.OfferBytes-before.OfferBytes
		var code engineapi.Code
		if target.Error != nil {
			code = target.Error.Code
		}
		t.Logf("path=%s rejected_bytes=65 code=%s peer_bytes=%d offers=%d offer_bytes=%d relay_write_requests=%d window_ms=1000", path, code, delta, offers, control, uploads)
		assertLANFailedFileTarget(t, target, engineapi.CodeSyncDisabled)
		if offers != 1 || control <= 0 || delta != control || uploads != 0 || countLANRemoteHistory(t, c) != history || !peerReady(directID, true, true) {
			t.Fatal("expected only the rejected compatibility offer and both live alternatives")
		}
	}
	blocked(t, "direct")
	a.run(t, "direct-fallback-from-stale-candidate", func(t *testing.T) {
		b.cli(t, "config", "set", "sync.lan_direct.enabled", "false")
		b.eventually(t, func() bool { return lanCandidateCount(t, b) == 0 })
		if lanCandidateCount(t, a) != 1 || !peerReady(lanID, true, true) {
			t.Fatal("expected a stale sender candidate and an active Tailcat connection")
		}
		fresh := "stale LAN candidate falls back to the connected direct peer"
		op, exit := lanFixtureSendOperation(t, a, []string{lanID}, fresh)
		if exit != 0 || len(op.Targets) != 1 || op.Targets[0].TransportRoute != engineapi.RouteP2P || op.Targets[0].ReceiptStage != engineapi.ReceiptStageRemoteReceived {
			t.Fatal("expected one confirmed direct P2P target after the stale LAN candidate")
		}
		a.eventually(t, func() bool { return hasLANFixtureDirectAudit(t, a, op, lanID) })
		b.eventually(t, func() bool { return lanBoardMatches(b, engine.MimeText, []byte(fresh)) })
		if countLANRemoteHistory(t, b) != 2 || created.Load() != 1 {
			t.Fatal("fallback must commit once and leave the Relay untouched")
		}
		t.Log("stale LAN candidate fell back to direct P2P and committed once without another Relay transfer")
	})
	if t.Failed() {
		return
	}

	a.run(t, "derp-fallback-with-and-without-relay", func(t *testing.T) {
		syncControl(t, a, "path-derp")
		a.eventually(t, func() bool { return peerReady(directID, true, true) })
		blocked(t, "derp")
		viaRelay := strings.Repeat("relay preferred over DERP compatibility\n", 160)
		target, exit := lanFixtureSend(t, a, directID, viaRelay)
		if exit != 0 || target.TransportRoute != engineapi.RouteRelay || target.ReceiptStage != engineapi.ReceiptStageRelayStored {
			t.Fatal("expected Relay to precede the active DERP compatibility path")
		}
		c.eventually(t, func() bool { return countLANRemoteHistory(t, c) == 2 })
		a.eventually(t, func() bool { return relay.ActiveTransferCount() == 0 && relay.StoredObjectCount() == 0 })
		if created.Load() != 2 || downloads.Load() != 2 || acks.Load() != 2 {
			t.Fatal("DERP fallback did not create and consume one additional Relay transfer")
		}

		c.cli(t, "config", "set", "sync.relay.enabled", "false")
		a.eventually(t, func() bool { return peerReady(directID, true, false) })
		withdrawn := "active DERP delivers after the receiver withdraws its Relay route"
		op, exit := lanFixtureSendOperation(t, a, []string{directID}, withdrawn)
		if exit != 0 || len(op.Targets) != 1 || op.Targets[0].TransportRoute != engineapi.RouteP2P || op.Targets[0].ReceiptStage != engineapi.ReceiptStageRemoteReceived {
			t.Fatal("expected a confirmed P2P receipt after the receiver withdrew Relay")
		}
		a.eventually(t, func() bool { return hasLANFixturePathAudit(t, a, op, directID, "derp") })
		c.eventually(t, func() bool { return lanBoardMatches(c, engine.MimeText, []byte(withdrawn)) })
		if countLANRemoteHistory(t, c) != 3 || created.Load() != 2 {
			t.Fatal("receiver withdrawal must use the existing DERP session without a Relay upload")
		}

		c.cli(t, "config", "set", "sync.relay.enabled", "true")
		a.eventually(t, func() bool { return peerReady(directID, true, true) })
		a.cli(t, "config", "set", "sync.relay.enabled", "false")
		legacy := "DERP compatibility path remains available with Relay disabled"
		op, exit = lanFixtureSendOperation(t, a, []string{directID}, legacy)
		if exit != 0 || len(op.Targets) != 1 || op.Targets[0].TransportRoute != engineapi.RouteP2P || op.Targets[0].ReceiptStage != engineapi.ReceiptStageRemoteReceived {
			t.Fatal("expected the existing P2P compatibility path while Relay is disabled")
		}
		a.eventually(t, func() bool { return hasLANFixturePathAudit(t, a, op, directID, "derp") })
		c.eventually(t, func() bool { return lanBoardMatches(c, engine.MimeText, []byte(legacy)) })
		if countLANRemoteHistory(t, c) != 4 || created.Load() != 2 {
			t.Fatal("DERP compatibility must commit once and leave the disabled Relay untouched")
		}
		t.Log("active DERP selected Relay when eligible and delivered over DERP after receiver withdrawal or sender disable")
	})
}

func hasLANFixtureDirectAudit(t *testing.T, sender *observabilityRun, op engine.Operation, directID string) bool {
	return hasLANFixturePathAudit(t, sender, op, directID, "direct")
}

func hasLANFixturePathAudit(t *testing.T, sender *observabilityRun, op engine.Operation, targetID, path string) bool {
	t.Helper()
	var traces engineapi.AuditListResult
	if json.Unmarshal(sender.get(t, "/v1/audit/traces?history_id="+string(op.HistoryID)), &traces) != nil {
		t.Fatal("read send audit summaries")
	}
	for _, trace := range traces.Traces {
		var detail engineapi.AuditTraceDetail
		if json.Unmarshal(sender.get(t, "/v1/audit/traces/"+trace.TraceID), &detail) != nil {
			t.Fatal("read send audit steps")
		}
		for _, step := range detail.Steps {
			if step.Type == "sync.target_route" && step.Meta != nil && step.Meta.TargetID == targetID &&
				step.Meta.Route == string(engineapi.RouteP2P) && step.Meta.TransportPath == path {
				return true
			}
		}
	}
	return false
}
