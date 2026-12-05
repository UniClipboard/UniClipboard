package hyperrelay

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"tailscale.com/tailcfg"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/sqldb"
)

// TestManagedDERPMigration verifies transition, recovery, and rollback against
// two isolated production daemons and two distinct upstream DERP processes.
func TestManagedDERPMigration(t *testing.T) {
	bin := os.Getenv("UNIC_MANAGED_DERP_E2E_BIN")
	if bin == "" {
		t.Skip("set UNIC_MANAGED_DERP_E2E_BIN to the built binaries")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	t.Cleanup(cancel)
	stack := startManagedRelay(ctx, t, bin)
	legacy := newLegacyDERP(t, stack)
	oldRelay := legacy.start(ctx, t)
	alpha := newMigrationProfile(t, stack, "migration-alpha", legacy.mapURL)
	beta := newMigrationProfile(t, stack, "migration-beta", legacy.mapURL)
	alpha.start(ctx, t, "none")
	beta.start(ctx, t, "none")
	pairManagedPeers(ctx, t, alpha.profile.client, beta.profile.client)
	alpha.capture(ctx, t)
	beta.capture(ctx, t)
	legacyTransfer := verifyMigrationRoute(ctx, t, legacy.counters, alpha, beta, "before-migration")
	t.Logf("PASS newly paired legacy profiles use the old DERP, forwarded_packets_delta=%d, receiver_sha256=%x", legacyTransfer.packets, legacyTransfer.forward)

	alpha.configureManaged(ctx, t, stack)
	beta.configureManaged(ctx, t, stack)
	stopMigrationProfiles(t, alpha, beta)
	startMigrationProfiles(ctx, t, "required", alpha, beta)
	verifyLegacyBinding(ctx, t, alpha, beta)
	verifyLegacyBinding(ctx, t, beta, alpha)
	retained := verifyMigrationRoute(ctx, t, legacy.counters, alpha, beta, "saved-before-transition")
	t.Logf("PASS configuration save and restart kept the old route and approvals, forwarded_packets_delta=%d, receiver_sha256=%x", retained.packets, retained.forward)

	// Interrupt the first preparation with no remote peer to acknowledge it.
	beta.process.stop(t)
	alpha.profile.waitConnected(ctx, t, false)
	requestMigration(ctx, t, false, alpha)
	cancelled := alpha.waitLocalEndpoint(ctx, t, "prepared", 0)
	alpha.process.stop(t)
	fault := stack.discoveryFault
	blockedBefore := fault.rejected.Load()
	fault.unavailable.Store(true)
	t.Cleanup(func() { fault.unavailable.Store(false) })
	alpha.start(ctx, t, "prepared")
	waitManaged(ctx, t, "the uncommitted proposal blocked by the discovery outage", func(context.Context) bool {
		return fault.rejected.Load()-blockedBefore >= 2
	})
	requestMigration(ctx, t, true, alpha)
	afterCancel := alpha.waitLocalEndpoint(ctx, t, "", 0)
	if afterCancel.Prepared != nil || afterCancel.Active != nil || afterCancel.Generation != cancelled.Generation {
		t.Fatal("cancelling preparation changed the original active route or reused the reservation")
	}
	verifyLegacyBinding(ctx, t, alpha, beta)
	fault.unavailable.Store(false)
	t.Log("PASS explicit cancellation removed only the uncommitted proposal while discovery was unavailable")
	requestMigration(ctx, t, false, alpha)
	prepared := alpha.waitLocalEndpoint(ctx, t, "prepared", 0)
	if prepared.Prepared == nil || prepared.Active != nil || prepared.Generation != cancelled.Generation+1 {
		t.Fatal("the candidate became authoritative while the peer was offline")
	}
	alpha.process.stop(t)
	alpha.start(ctx, t, "prepared")
	stillPrepared := alpha.waitLocalEndpoint(ctx, t, "prepared", 0)
	if stillPrepared.Prepared == nil || stillPrepared.Active != nil || stillPrepared.Generation != prepared.Generation {
		t.Fatal("a restarted proposal replaced the active endpoint before the peer returned")
	}
	verifyLegacyBinding(ctx, t, alpha, beta)
	beta.start(ctx, t, "required")
	alphaMigrated := alpha.waitLocalEndpoint(ctx, t, "committed", prepared.Generation)
	verifyMigrationBinding(ctx, t, beta, alpha, alphaMigrated.Active.Address, prepared.Generation)
	requestMigration(ctx, t, false, beta)
	betaMigrated := beta.waitLocalEndpoint(ctx, t, "committed", 1)
	verifyMigratedBindings(ctx, t, alpha, beta, alphaMigrated, betaMigrated)
	t.Logf("PASS pre-commit interruption automatically resumed generation %d when the peer returned, and both remote bindings committed", prepared.Generation)

	stopMigrationProfiles(t, alpha, beta)
	oldRelay.stop(t)
	recoverAfterDiscoveryOutage(ctx, t, stack, alpha, beta)
	verifyMigratedBindings(ctx, t, alpha, beta, alphaMigrated, betaMigrated)
	verifyActiveConfigGuard(ctx, t, stack, alpha, legacy.counters.derpURL)
	managedTransfer := verifyMigrationRoute(ctx, t, stack, alpha, beta, "after-migration-restart")
	t.Logf("PASS managed DERP after both restarts with old DERP stopped, forwarded_packets_delta=%d, receiver_sha256=%x, reverse_receiver_sha256=%x",
		managedTransfer.packets, managedTransfer.forward, managedTransfer.reverse)

	oldRelay = legacy.start(ctx, t)
	cancelledRollback := cancelPendingRollback(ctx, t, alpha, beta, alphaMigrated, betaMigrated)
	requestMigration(ctx, t, true, alpha, beta)
	alphaRolledBack := alpha.waitLocalEndpoint(ctx, t, "rolled_back", cancelledRollback+1)
	betaRolledBack := beta.waitLocalEndpoint(ctx, t, "rolled_back", betaMigrated.Active.Generation+1)
	verifyMigratedBindings(ctx, t, alpha, beta, alphaRolledBack, betaRolledBack)
	if alphaRolledBack.Active.Address != alpha.original.Addr || betaRolledBack.Active.Address != beta.original.Addr {
		t.Fatal("rollback did not commit the original addresses")
	}
	stopMigrationProfiles(t, alpha, beta)
	stack.derper.stop(t)
	startMigrationProfiles(ctx, t, "rolled_back", alpha, beta)
	verifyMigratedBindings(ctx, t, alpha, beta, alphaRolledBack, betaRolledBack)
	rolledBack := verifyMigrationRoute(ctx, t, legacy.counters, alpha, beta, "after-rollback-restart")
	if beta.profile.requireCommit(ctx, t, "before-migration-forward", alpha.id) != legacyTransfer.forward {
		t.Fatal("rollback lost the pre-transition history")
	}
	t.Logf("PASS rollback kept approvals and history, used a higher generation, and delivered over old DERP with managed DERP stopped, forwarded_packets_delta=%d, receiver_sha256=%x, reverse_receiver_sha256=%x",
		rolledBack.packets, rolledBack.forward, rolledBack.reverse)

	restartManagedDERP(ctx, t, stack)
	requestMigration(ctx, t, false, alpha, beta)
	alphaReapplied := alpha.waitLocalEndpoint(ctx, t, "committed", alphaRolledBack.Active.Generation+1)
	betaReapplied := beta.waitLocalEndpoint(ctx, t, "committed", betaRolledBack.Active.Generation+1)
	verifyMigratedBindings(ctx, t, alpha, beta, alphaReapplied, betaReapplied)
	if alphaReapplied.Active.Address != alphaMigrated.Active.Address || betaReapplied.Active.Address != betaMigrated.Active.Address {
		t.Fatal("reapplying after rollback did not reuse the retained managed endpoints")
	}
	stopMigrationProfiles(t, alpha, beta)
	oldRelay.stop(t)
	startMigrationProfiles(ctx, t, "committed", alpha, beta)
	reapplied := verifyMigrationRoute(ctx, t, stack, alpha, beta, "after-reapply-restart")
	t.Logf("PASS reapply reused retained managed listeners at higher generations, forwarded_packets_delta=%d, receiver_sha256=%x, reverse_receiver_sha256=%x",
		reapplied.packets, reapplied.forward, reapplied.reverse)
}

func verifyActiveConfigGuard(ctx context.Context, t *testing.T, stack *managedRelay, profile *migrationProfile, alternateOrigin string) {
	t.Helper()
	client := api.NewClient(profile.profile.socket)
	var statusCode int
	client.WrapTransport(func(base http.RoundTripper) http.RoundTripper {
		return checkRelayProjection(func(r *http.Request) (*http.Response, error) {
			resp, err := base.RoundTrip(r)
			if err == nil {
				statusCode = resp.StatusCode
			}
			return resp, err
		})
	})
	original, err := client.Config(ctx)
	require(t, "get the committed configuration revision", err)
	for _, attempt := range []struct {
		name, origin string
		managed      bool
	}{
		{name: "disable-managed", origin: stack.origin, managed: false},
		{name: "switch-origin", origin: alternateOrigin, managed: true},
	} {
		input := migrationTOML(profile.name, attempt.origin, stack.accessKey, attempt.managed)
		_, err := client.SaveConfig(ctx, original.Revision, input)
		if statusCode != http.StatusConflict || api.ReasonOf(err) != "derp_endpoint_in_use" {
			t.Fatalf("active endpoint config change %s returned HTTP %d and reason %s", attempt.name, statusCode, api.ReasonOf(err))
		}
		state, err := client.Config(ctx)
		require(t, "recheck the guarded configuration revision", err)
		if state.Revision != original.Revision || !state.Config.Sync.Relay.ManagedDERP || state.Config.Sync.Relay.URL != stack.origin {
			t.Fatal("a refused setting change modified the saved configuration")
		}
	}
	const historyConfig = "\n[history]\nmax_items = 1200\n"
	settings := append(migrationTOML(profile.name, stack.origin, stack.accessKey, true), historyConfig...)
	updated, err := client.SaveConfig(ctx, original.Revision, settings)
	require(t, "save unrelated settings while the managed path is committed", err)
	if updated.Revision == original.Revision || updated.Config.History.MaxItems != 1200 || updated.DERP == nil || updated.DERP.MigrationState != "committed" {
		t.Fatal("an unrelated setting did not preserve the committed path")
	}
	replacementKey := hex.EncodeToString(randomBytes(t, 32))
	rekeyed, err := client.SaveConfig(ctx, updated.Revision, append(migrationTOML(profile.name, stack.origin, replacementKey, true), historyConfig...))
	require(t, "save a nonempty replacement key for the same origin", err)
	if rekeyed.Revision == updated.Revision || !rekeyed.Config.Sync.Relay.AccessKeySet || rekeyed.DERP == nil || rekeyed.DERP.MigrationState != "committed" {
		t.Fatal("the same-origin replacement key did not preserve the committed path")
	}
	_, err = client.SaveConfig(ctx, rekeyed.Revision, settings)
	require(t, "restore the accepted fixture key before subsequent restarts", err)
	t.Log("PASS active route configuration guard rejected disabling or changing origin with HTTP 409 and allowed unrelated changes and same-origin key replacement")
}

func recoverAfterDiscoveryOutage(ctx context.Context, t *testing.T, stack *managedRelay, profiles ...*migrationProfile) {
	t.Helper()
	fault := stack.discoveryFault
	before := fault.rejected.Load()
	fault.unavailable.Store(true)
	t.Cleanup(func() { fault.unavailable.Store(false) })
	for _, profile := range profiles {
		profile.start(ctx, t, "committed")
		profile.profile.waitConnected(ctx, t, false)
	}
	waitManaged(ctx, t, "retries during the discovery outage", func(context.Context) bool {
		return fault.rejected.Load()-before >= int64(3*len(profiles))
	})
	blocked := fault.rejected.Load() - before
	fault.unavailable.Store(false)
	for _, profile := range profiles {
		profile.profile.waitConnected(ctx, t, true)
	}
	t.Logf("PASS committed endpoint recovery required no additional request or restart after discovery returned, blocked_requests=%d", blocked)
}

func cancelPendingRollback(ctx context.Context, t *testing.T, alpha, beta *migrationProfile, activeAlpha, activeBeta endpointRecord) int64 {
	t.Helper()
	beta.process.stop(t)
	alpha.profile.waitConnected(ctx, t, false)
	requestMigration(ctx, t, true, alpha)
	pending := alpha.waitLocalEndpoint(ctx, t, "prepared", 0)
	if pending.Prepared == nil || pending.Active == nil || *pending.Active != *activeAlpha.Active {
		t.Fatal("preparing rollback replaced the committed managed address")
	}
	requestMigration(ctx, t, true, alpha)
	retained := alpha.waitLocalEndpoint(ctx, t, "committed", activeAlpha.Active.Generation)
	if *retained.Active != *activeAlpha.Active || retained.Generation != pending.Generation {
		t.Fatal("cancelling rollback did not preserve the committed managed listener")
	}
	beta.start(ctx, t, "committed")
	alpha.profile.waitConnected(ctx, t, true)
	beta.profile.waitConnected(ctx, t, true)
	verifyMigratedBindings(ctx, t, alpha, beta, activeAlpha, activeBeta)
	t.Log("PASS cancelling prepared rollback kept the committed managed listener and authorized bindings")
	return pending.Generation
}

func restartManagedDERP(ctx context.Context, t *testing.T, stack *managedRelay) {
	t.Helper()
	previous := stack.derper.cmd
	stack.derper = launchManagedProcess(ctx, t, previous.Path, []string{}, previous.Args[1:]...)
	stack.derper.waitHTTP(ctx, t, stack.http, stack.derpURL+"/derp/probe", "restored managed DERP readiness")
}

type legacyDERP struct {
	bin, addr, certDir, mapURL string
	counters                   *managedRelay
}

func newLegacyDERP(t *testing.T, stack *managedRelay) legacyDERP {
	t.Helper()
	certDir := filepath.Dir(stack.certificate)
	keys, err := tls.LoadX509KeyPair(stack.certificate, filepath.Join(certDir, "localhost.key"))
	require(t, "load the original DERP fixture certificate", err)
	addr := managedAddress(t)
	port, err := strconv.Atoi(managedPort(t, addr))
	require(t, "decode the original DERP port", err)
	const region = 902
	doc, err := json.Marshal(tailcfg.DERPMap{OmitDefaultRegions: true, Regions: map[tailcfg.DERPRegionID]*tailcfg.DERPRegion{
		region: {RegionID: region, RegionCode: "legacy-loopback", Nodes: []*tailcfg.DERPNode{
			{Name: "902a", RegionID: region, HostName: "localhost", DERPPort: port, STUNPort: -1},
		}},
	}})
	require(t, "encode the original manual DERP map", err)
	mapServer := serveBoundaryTLS(t, &keys, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(doc)
	}))
	return legacyDERP{
		bin: filepath.Join(stack.bin, "derper"), addr: addr, certDir: certDir, mapURL: mapServer.URL + "/derpmap.json",
		counters: &managedRelay{derpURL: "https://localhost:" + strconv.Itoa(port), http: stack.http},
	}
}

func (legacy legacyDERP) start(ctx context.Context, t *testing.T) *managedProcess {
	t.Helper()
	proc := launchManagedProcess(ctx, t, legacy.bin, []string{},
		"-a="+legacy.addr, "-hostname=localhost", "-http-port=-1", "-certmode=manual", "-certdir="+legacy.certDir,
		"-c="+filepath.Join(legacy.certDir, "legacy-derper.key"), "-stun=false")
	proc.waitHTTP(ctx, t, legacy.counters.http, legacy.counters.derpURL+"/derp/probe", "legacy DERP TLS readiness")
	return proc
}

type migrationProfile struct {
	profile  managedProfile
	process  *managedProcess
	name     string
	id       string
	bindings []engine.DeviceBinding
	original endpointRecord
	db       *sql.DB
}

type endpointRecord struct {
	PSK        string `json:"psk"`
	Addr       string `json:"addr"`
	ServerKey  string `json:"server_key"`
	ClientKey  string `json:"client_key"`
	Generation int64  `json:"endpoint_generation"`
	Prepared   *struct {
		Address string `json:"address"`
	} `json:"prepared_endpoint"`
	Active *struct {
		Address    string `json:"address"`
		Generation int64  `json:"generation"`
	} `json:"active_endpoint"`
}

func newMigrationProfile(t *testing.T, stack *managedRelay, name, mapURL string) *migrationProfile {
	t.Helper()
	profile := stack.newProfile(t, name, stack.accessKey)
	config := fmt.Sprintf("device_name=%q\n[telemetry]\nenabled=false\n[sync]\nderp_map_url=%q\n[sync.relay]\nenabled=false\n", name, mapURL)
	require(t, "write the first-run manual map configuration", os.WriteFile(filepath.Join(profile.home, "config.toml"), []byte(config), 0o600))
	db, err := sql.Open(sqldb.Driver, "file:"+filepath.Join(profile.home, "unic.db")+"?mode=ro")
	require(t, "open a read-only acceptance database handle", err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return &migrationProfile{profile: profile, name: name, db: db}
}

func (p *migrationProfile) start(ctx context.Context, t *testing.T, phase string) {
	t.Helper()
	p.process = p.profile.start(ctx, t, true)
	p.waitStatus(ctx, t, phase)
}

func (p *migrationProfile) waitStatus(ctx context.Context, t *testing.T, phase string) {
	t.Helper()
	var state api.Status
	defer func() {
		if t.Failed() && state.DERP != nil {
			t.Logf("last migration state %s: mode=%s enrollment=%s phase=%s error=%s", p.name,
				state.DERP.EffectiveMode, state.DERP.EnrollmentState, state.DERP.MigrationState, state.DERP.ErrorCode)
		}
	}()
	waitManaged(ctx, t, "profile "+p.name+" DERP status "+phase, func(probe context.Context) bool {
		var err error
		state, err = p.profile.client.Status(probe)
		return err == nil && state.DERP != nil && (phase == "" || state.DERP.MigrationState == phase)
	})
}

func (p *migrationProfile) capture(ctx context.Context, t *testing.T) {
	t.Helper()
	state, err := p.profile.client.Status(ctx)
	require(t, "capture the original device identity and binding policy", err)
	if state.ID == "" || len(state.Peers) != 1 || len(state.Peers[0].Bindings) != 1 {
		t.Fatal("could not capture the original paired binding")
	}
	p.id = state.ID
	p.bindings = state.Peers[0].Bindings
	p.original = p.readEndpoint(t)
	if p.original.Addr == "" || p.original.PSK == "" || p.original.ClientKey == "" || p.original.ServerKey == "" ||
		p.original.Active != nil || p.original.Generation != 0 {
		t.Fatal("the baseline is not an original generated listener")
	}
}

func (p *migrationProfile) configureManaged(ctx context.Context, t *testing.T, stack *managedRelay) {
	t.Helper()
	current, err := p.profile.client.Config(ctx)
	require(t, "get the old configuration revision", err)
	updated, err := p.profile.client.SaveConfig(ctx, current.Revision, migrationTOML(p.name, stack.origin, stack.accessKey, true))
	require(t, "save managed DERP without a manual map", err)
	if updated.Revision == current.Revision || !updated.Config.Sync.Relay.ManagedDERP || updated.Config.Sync.DERPMapURL != "" {
		t.Fatal("the managed configuration save did not take effect")
	}
}

func migrationTOML(name, origin, key string, managed bool) []byte {
	return fmt.Appendf(nil, "device_name=%q\n[telemetry]\nenabled=false\n[sync.relay]\nenabled=false\nmanaged_derp=%t\nurl=%q\naccess_key=%q\n", name, managed, origin, key)
}

func (p *migrationProfile) readEndpoint(t *testing.T) endpointRecord {
	t.Helper()
	path := filepath.Join(p.profile.home, "plugin-data", "builtin.tailcat", "tailcat.json")
	raw, err := os.ReadFile(path)
	require(t, "read fixture-owned persisted endpoint metadata", err)
	var record endpointRecord
	require(t, "decode fixture-owned endpoint metadata", json.Unmarshal(raw, &record))
	return record
}

func (p *migrationProfile) waitLocalEndpoint(ctx context.Context, t *testing.T, phase string, generation int64) endpointRecord {
	t.Helper()
	p.waitStatus(ctx, t, phase)
	record := p.readEndpoint(t)
	if record.Addr != p.original.Addr || record.ClientKey != p.original.ClientKey || record.PSK != p.original.PSK || record.ServerKey != p.original.ServerKey {
		t.Fatal("the transition altered the original listener identity or key material")
	}
	if generation > 0 && (record.Active == nil || record.Active.Generation != generation || record.Prepared != nil) {
		t.Fatal("the expected generation and endpoint were not committed together")
	}
	return record
}

func stopMigrationProfiles(t *testing.T, profiles ...*migrationProfile) {
	t.Helper()
	for _, p := range profiles {
		p.process.stop(t)
	}
}

func startMigrationProfiles(ctx context.Context, t *testing.T, phase string, profiles ...*migrationProfile) {
	t.Helper()
	for _, p := range profiles {
		p.start(ctx, t, phase)
	}
	for _, p := range profiles {
		p.profile.waitConnected(ctx, t, true)
	}
}

func requestMigration(ctx context.Context, t *testing.T, rollback bool, profiles ...*migrationProfile) {
	t.Helper()
	results := make(chan error, len(profiles))
	for _, profile := range profiles {
		go func() {
			_, err := profile.profile.client.BeginDERPTransition(ctx, rollback)
			results <- err
		}()
	}
	var err error
	for range profiles {
		err = errors.Join(err, <-results)
	}
	if apiErr, ok := errors.AsType[*api.Error](err); ok {
		t.Fatalf("transition request (rollback=%t) rejected: %s", rollback, apiErr.Reason)
	}
	require(t, "request a staged DERP endpoint transition", err)
}

func verifyLegacyBinding(ctx context.Context, t *testing.T, profile, peer *migrationProfile) {
	t.Helper()
	profile.waitLocalEndpoint(ctx, t, "", 0)
	verifyMigrationBinding(ctx, t, profile, peer, peer.original.Addr, 0)
}

func verifyMigratedBindings(ctx context.Context, t *testing.T, alpha, beta *migrationProfile, ar, br endpointRecord) {
	t.Helper()
	verifyMigrationBinding(ctx, t, alpha, beta, br.Active.Address, br.Active.Generation)
	verifyMigrationBinding(ctx, t, beta, alpha, ar.Active.Address, ar.Active.Generation)
}

func verifyMigrationBinding(ctx context.Context, t *testing.T, profile, peer *migrationProfile, address string, generation int64) {
	t.Helper()
	state, err := profile.profile.client.Status(ctx)
	require(t, "read existing pairing approval and policy", err)
	if state.ID != profile.id || len(state.Pending) != 0 || len(state.Peers) != 1 || state.Peers[0].ID != peer.id || len(state.Peers[0].Bindings) != 1 {
		t.Fatal("device identity or existing pairing changed")
	}
	now, before := state.Peers[0].Bindings[0], profile.bindings[0]
	if now.ID != before.ID || now.Revision != before.Revision || now.State != before.State || now.SyncEnabled != before.SyncEnabled || now.Policy != before.Policy {
		t.Fatal("the transition altered the trusted binding policy")
	}
	waitManaged(ctx, t, "the exact persisted peer endpoint and generation", func(probe context.Context) bool {
		var storedAddress []byte
		var storedGeneration int64
		err := profile.db.QueryRowContext(probe, "SELECT endpoint, endpoint_generation FROM device_bindings WHERE id=?", before.ID).
			Scan(&storedAddress, &storedGeneration)
		return err == nil && string(storedAddress) == address && storedGeneration == generation
	})
}

type migrationDelivery struct {
	packets int64
	forward [32]byte
	reverse [32]byte
}

func verifyMigrationRoute(ctx context.Context, t *testing.T, relay *managedRelay, alpha, beta *migrationProfile, label string) migrationDelivery {
	t.Helper()
	before := relay.packetsSent(ctx, t)
	alpha.profile.submit(ctx, t, label+"-forward", engine.RouteP2P, engine.ReceiptStageRemoteReceived)
	forward := beta.profile.requireCommit(ctx, t, label+"-forward", alpha.id)
	beta.profile.submit(ctx, t, label+"-reverse", engine.RouteP2P, engine.ReceiptStageRemoteReceived)
	reverse := alpha.profile.requireCommit(ctx, t, label+"-reverse", beta.id)
	packets := relay.packetsSent(ctx, t) - before
	if packets <= 0 {
		t.Fatalf("no DERP forwards for the verified sync at %s", label)
	}
	return migrationDelivery{packets: packets, forward: forward, reverse: reverse}
}
