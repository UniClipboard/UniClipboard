package hyperrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/identity"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// TestManagedDERPRecovery keeps the old DERP offline throughout recovery and
// verifies the original trust records over two production unicd processes.
func TestManagedDERPRecovery(t *testing.T) {
	bin := os.Getenv("UNIC_MANAGED_DERP_E2E_BIN")
	if bin == "" {
		t.Skip("set UNIC_MANAGED_DERP_E2E_BIN to the built binaries")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	t.Cleanup(cancel)
	portProbe := buildRecoveryPortProbe(ctx, t)
	stack := startManagedRelay(ctx, t, bin)
	legacy := newLegacyDERP(t, stack)
	oldRelay := legacy.start(ctx, t)
	alpha := newMigrationProfile(t, stack, "recovery-alpha", legacy.mapURL)
	beta := newMigrationProfile(t, stack, "recovery-beta", legacy.mapURL)
	alpha.start(ctx, t, "none")
	beta.start(ctx, t, "none")
	pairManagedPeers(ctx, t, alpha.profile.client, beta.profile.client)
	alpha.capture(ctx, t)
	beta.capture(ctx, t)
	before := verifyMigrationRoute(ctx, t, legacy.counters, alpha, beta, "before-recovery")

	alpha.configureManaged(ctx, t, stack)
	beta.configureManaged(ctx, t, stack)
	stopMigrationProfiles(t, alpha, beta)
	oldRelay.stop(t)
	requireOfflineRecoveryRelay(ctx, t, legacy.counters)
	for _, profile := range []*migrationProfile{alpha, beta} {
		profile.start(ctx, t, "required")
		profile.profile.waitConnected(ctx, t, false)
	}
	verifyLegacyBinding(ctx, t, alpha, beta)
	verifyLegacyBinding(ctx, t, beta, alpha)
	t.Logf("PASS both approved devices lost their only original DERP, original_forwarded_packets_delta=%d", before.packets)

	alphaRepaired := recoverManagedIssuer(ctx, t, stack, portProbe, alpha, beta)
	betaRepaired := recoverManagedIssuer(ctx, t, stack, portProbe, beta, alpha)
	verifyMigratedBindings(ctx, t, alpha, beta, alphaRepaired, betaRepaired)
	alpha.profile.waitConnected(ctx, t, true)
	beta.profile.waitConnected(ctx, t, true)
	active := verifyMigrationRoute(ctx, t, stack, alpha, beta, "after-recovery-activation")
	t.Logf("PASS authorized recovery activated bidirectional business traffic before restart, forwarded_packets_delta=%d receiver_sha256=%x reverse_receiver_sha256=%x",
		active.packets, active.forward, active.reverse)
	stopMigrationProfiles(t, alpha, beta)
	requireOfflineRecoveryRelay(ctx, t, legacy.counters)
	startMigrationProfiles(ctx, t, "committed", alpha, beta)
	verifyMigratedBindings(ctx, t, alpha, beta, alphaRepaired, betaRepaired)
	post := verifyMigrationRoute(ctx, t, stack, alpha, beta, "after-recovery-restart")
	if beta.profile.requireCommit(ctx, t, "before-recovery-forward", alpha.id) != before.forward ||
		alpha.profile.requireCommit(ctx, t, "before-recovery-reverse", beta.id) != before.reverse {
		t.Fatal("the original receiver history changed during recovery")
	}
	t.Logf("PASS persisted recovery preserved approvals, permissions, and original history across both daemon restarts, forwarded_packets_delta=%d receiver_sha256=%x reverse_receiver_sha256=%x",
		post.packets, post.forward, post.reverse)
}

func recoverManagedIssuer(ctx context.Context, t *testing.T, stack *managedRelay, portProbe string, issuer, recipient *migrationProfile) endpointRecord {
	t.Helper()
	issuing, redeeming := issuer.profile.client, recipient.profile.client
	issuerFingerprint := recoveryFingerprint(ctx, t, issuing)
	recipientFingerprint := recoveryFingerprint(ctx, t, redeeming)
	badTicket, err := issuing.ExportDERPRecovery(ctx, recipient.id, differentRecoveryFingerprint(issuerFingerprint))
	requireRecoveryRejection(t, "issuer fingerprint", "identity_mismatch", err, stack.accessKey)
	if badTicket.Ticket != "" || issuer.readEndpoint(t).Prepared != nil {
		t.Fatal("a rejected issuer fingerprint created a ticket or candidate")
	}
	ticket, err := issuing.ExportDERPRecovery(ctx, recipient.id, issuerFingerprint)
	requireRecoverySuccess(t, "issue a recovery ticket for the existing binding", err)
	if ticket.Ticket == "" || ticket.ExpiresAtMs <= time.Now().UnixMilli() {
		t.Fatal("the valid recovery ticket is missing or expired")
	}
	prepared := issuer.waitLocalEndpoint(ctx, t, "prepared", 0)
	if prepared.Prepared == nil || prepared.Active != nil || prepared.Generation < 1 {
		t.Fatal("ticket issuance did not leave a probe-only candidate")
	}
	secrets := []string{ticket.Ticket, prepared.Prepared.Address, stack.accessKey}
	err = redeeming.JoinDERPRecovery(ctx, ticket.Ticket, differentRecoveryFingerprint(recipientFingerprint))
	requireRecoveryRejection(t, "recipient fingerprint", "identity_mismatch", err, secrets...)
	_, err = redeeming.Pair(ctx, ticket.Ticket)
	requireRecoveryRejection(t, "ordinary join", "unsupported", err, secrets...)
	verifyRecoveryClipboardRejection(ctx, t, redeeming, ticket.Ticket, secrets)
	verifyRecoveryPublicState(ctx, t, issuing, secrets)
	verifyRecoveryPublicState(ctx, t, redeeming, secrets)
	verifyLegacyBinding(ctx, t, recipient, issuer)
	probeRecoveryPorts(ctx, t, stack, portProbe, prepared.Prepared.Address)
	t.Log("PASS wrong fingerprints, ordinary pairing and clipboard input rejected; API state and audit export hid secrets; the candidate exposed only the probe port")

	requireRecoverySuccess(t, "redeem the ticket after the recipient confirms the issuer fingerprint", redeeming.JoinDERPRecovery(ctx, ticket.Ticket, recipientFingerprint))
	committed := issuer.waitLocalEndpoint(ctx, t, "committed", prepared.Generation)
	if committed.Active.Address != prepared.Prepared.Address {
		t.Fatal("recovery committed an endpoint other than the probed candidate")
	}
	verifyMigrationBinding(ctx, t, recipient, issuer, committed.Active.Address, prepared.Generation)
	requireRecoverySuccess(t, "repeat the same authenticated recovery exchange", redeeming.JoinDERPRecovery(ctx, ticket.Ticket, recipientFingerprint))
	verifyMigrationBinding(ctx, t, recipient, issuer, committed.Active.Address, prepared.Generation)
	t.Log("PASS exact fingerprints allowed a reverse-dial proof and durable activation; repeating the ticket preserved the same binding and generation")
	return committed
}

func recoveryFingerprint(ctx context.Context, t *testing.T, client *api.Client) string {
	t.Helper()
	state, err := client.Status(ctx)
	require(t, "read the previous peer fingerprint", err)
	if len(state.Peers) != 1 {
		t.Fatal("the recovery fixture lacks exactly one paired device")
	}
	fingerprint, err := identity.NormalizeFingerprint(state.Peers[0].Fingerprint)
	require(t, "read the complete previously paired fingerprint", err)
	return fingerprint
}

func differentRecoveryFingerprint(fingerprint string) string {
	if fingerprint[0] == '0' {
		return "1" + fingerprint[1:]
	}
	return "0" + fingerprint[1:]
}

func requireOfflineRecoveryRelay(ctx context.Context, t *testing.T, relay *managedRelay) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, relay.derpURL+"/derp/probe", http.NoBody)
	require(t, "construct old DERP availability check", err)
	if resp, err := relay.http.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatal("the original DERP still answered after shutdown")
	}
}

func requireRecoveryRejection(t *testing.T, check, reason string, err error, secrets ...string) {
	t.Helper()
	apiErr, ok := errors.AsType[*api.Error](err)
	if !ok || apiErr.Reason != reason {
		t.Fatalf("the %s request did not return %s", check, reason)
	}
	requireRecoveryRedaction(t, []byte(apiErr.Error()), secrets)
}

func requireRecoverySuccess(t *testing.T, operation string, err error) {
	t.Helper()
	if apiErr, ok := errors.AsType[*api.Error](err); ok {
		t.Fatalf("%s: HTTP %d", operation, apiErr.Status)
	}
	require(t, operation, err)
}

func verifyRecoveryClipboardRejection(ctx context.Context, t *testing.T, client *api.Client, ticket string, secrets []string) {
	t.Helper()
	before, err := client.ListHistory(ctx, "", "")
	require(t, "read the history revision before clipboard rejection", err)
	result, err := client.Submit(ctx, api.SubmitInput{RequestID: "private-recovery-clipboard", Snapshot: clip.Snapshot{
		Parts: []clip.Part{{Format: clip.Text, Data: []byte("private recovery ticket: " + ticket)}},
	}})
	requireRecoveryRejection(t, "clipboard submission", "permission_denied", err, secrets...)
	after, err := client.ListHistory(ctx, "", "")
	require(t, "read the history revision after clipboard rejection", err)
	if result.HistoryID != "" || result.OperationID != "" || before.Revision != after.Revision {
		t.Fatal("a rejected recovery ticket created a history or send operation")
	}
}

func verifyRecoveryPublicState(ctx context.Context, t *testing.T, client *api.Client, secrets []string) {
	t.Helper()
	state, err := client.Status(ctx)
	require(t, "read local status while recovery is prepared", err)
	config, err := client.Config(ctx)
	require(t, "read the local config projection while recovery is prepared", err)
	data, err := json.Marshal([]any{state, config})
	require(t, "encode public status and config projections", err)
	requireRecoveryRedaction(t, data, secrets)
	var audit bytes.Buffer
	require(t, "export isolated recovery audit records", client.ExportAudit(ctx, "jsonl", engine.AuditListQuery{}, &audit))
	requireRecoveryRedaction(t, audit.Bytes(), secrets)
}

func requireRecoveryRedaction(t *testing.T, data []byte, secrets []string) {
	t.Helper()
	for _, secret := range secrets {
		if secret != "" && bytes.Contains(data, []byte(secret)) {
			t.Fatal("a recovery response exposed a ticket, endpoint credential, or access key")
		}
	}
}

type recoveryProbeFixture struct {
	Address, Origin, AccessKey string
}

func buildRecoveryPortProbe(ctx context.Context, t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "recovery-port-probe")
	cmd := exec.CommandContext(ctx, "go", "build", "-tags", "ts_omit_captiveportal,ts_omit_portmapper", "-o", bin, "./recoveryprobe")
	require(t, "build the isolated recovery port probe executable", cmd.Run())
	return bin
}

func probeRecoveryPorts(ctx context.Context, t *testing.T, stack *managedRelay, bin, address string) {
	t.Helper()
	data, err := json.Marshal(recoveryProbeFixture{Address: address, Origin: stack.origin, AccessKey: stack.accessKey})
	require(t, "encode the private probe fixture in memory", err)
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = []string{"SSL_CERT_FILE=" + stack.certificate, "HOME=" + t.TempDir(), "GODEBUG=x509sslcertoverrideplatform=1", "IN_TS_TEST=true",
		"TS_DEBUG_NEVER_DIRECT_UDP=true", "GORACE=atexit_sleep_ms=0"}
	cmd.Stdin = bytes.NewReader(data)
	output, err := cmd.Output()
	// The probe labels are fixed and carry no fixture credentials.
	switch string(output) {
	case "read\n", "identity\n", "transport\n", "start\n", "probe-port\n", "business-port\n", "close\n":
		t.Fatalf("candidate port verification failed at %s", bytes.TrimSpace(output))
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 2 {
		for _, frame := range recoveryPanicSymbol.FindAllSubmatch(exit.Stderr, 12) {
			t.Logf("candidate port probe crash frame %s", frame[1])
		}
	}
	require(t, "run the isolated candidate port verification", err)
}

// Match symbols only. A stack line may also contain arguments and paths.
var recoveryPanicSymbol = regexp.MustCompile(`(?m)^((?:github\.com/tailscale/tailcat\.|tailscale\.com/|main\.)[A-Za-z0-9_./*()-]+)\([^\n]*$`)
