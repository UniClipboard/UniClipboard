package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayclient"
)

func TestSharedPublicationFailureClassifiesRecipient(t *testing.T) {
	pending := &relayclient.Error{Status: http.StatusServiceUnavailable, Code: "unavailable"}
	for _, tc := range []struct {
		reason string
		err    error
		want   Code
	}{
		{reason: "forbidden", want: CodePermissionDenied},
		{reason: "payload_too_large", want: CodeLimitExceeded},
		{reason: "mailbox_full", err: pending, want: CodeResourceExhausted},
		{reason: "already_exists", want: CodeConflict},
		{reason: "expired", want: CodeResourceExpired},
		{reason: "excluded", want: CodeCancelled},
		{want: CodeUnavailable},
		{err: pending, want: CodeUnavailable},
	} {
		if got := code(sharedPublicationFailure(tc.reason, tc.err)); got != tc.want {
			t.Errorf("reject reason %q with publication error %v = %s, want %s", tc.reason, tc.err, got, tc.want)
		}
	}
}

func TestRelaySharedWorkerE2E(t *testing.T) {
	ready := os.Getenv("UNIC_SHARED_RELAY_WORKER_READY")
	if ready == "" {
		t.Skip("set UNIC_SHARED_RELAY_WORKER_READY to the Relay Worker fixture ready.json")
	}
	ctx := t.Context()
	info, err := loadWorkerReady(ready)
	labMust(t, err)
	control := newWorkerControl(info)
	var reset struct {
		Key string `json:"access_key"`
	}
	labMust(t, workerControl(control, http.MethodPost, "/reset", []byte(`{"quota_bytes":16777216}`), &reset))
	keyPath := filepath.Join(t.TempDir(), "credential")
	labMust(t, os.WriteFile(keyPath, []byte(reset.Key), 0o600))
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	relayConfig, err := workerRelayConfig(transport, ready, keyPath)
	labMust(t, err)
	resumeCommit := make(chan struct{})
	releaseCommit := sync.OnceFunc(func() { close(resumeCommit) })
	defer releaseCommit()
	faults := &sharedWorkerFaults{base: relayConfig.HTTPClient.Transport, resumeCommit: resumeCommit}
	controlHTTP := *relayConfig.HTTPClient
	controlHTTP.Transport = faults
	relayConfig.HTTPClient = &controlHTTP
	relay, err := relayclient.New(relayConfig)
	labMust(t, err)
	if !relay.SupportsShared(ctx) {
		t.Fatal("fixture does not advertise shared Relay")
	}

	newPeer := func() (*Engine, *deviceInfoTestTransport) {
		tr := newDeviceInfoTestTransport(t)
		settings := DefaultSettings()
		settings.Sync.LanDirect.Enabled = false
		settings.Sync.Relay = RelaySyncSettings{Enabled: true, URL: workerOrigin, MaxBytes: 8 << 20}
		e, err := New(ctx, Options{
			DataDir: t.TempDir(), Settings: settings, Plugins: []PluginInstance{{Plugin: tailcat.NewOn(tr), Builtin: true}},
			configureRelayClient: func(cfg *relayclient.Config) { *cfg = relayConfig },
		})
		labMust(t, err)
		t.Cleanup(func() { _ = e.Close(bg) })
		labMust(t, e.Start(ctx))
		return e, tr
	}
	sender, net := newPeer()
	var recipients []*Engine
	var ids []DeviceID
	for range 4 {
		receiver, network := newPeer()
		recipients = append(recipients, receiver)
		ids = append(ids, selfID(receiver))
		ticket, err := sender.ExportPairingTicket(ctx)
		labMust(t, err)
		_, err = receiver.JoinByTicket(ctx, JoinTicketRequest{RequestID: "join", Ticket: ticket.Ticket})
		labMust(t, err)
		approveDevice(t, sender, string(selfID(receiver)))
		approveDevice(t, receiver, string(selfID(sender)))
		labUntil(t, 10*time.Second, "authenticated shared Relay profiles", func() bool {
			a, aErr := sender.st.RelayRoute(string(selfID(receiver)))
			b, bErr := receiver.st.RelayRoute(string(selfID(sender)))
			return aErr == nil && bErr == nil && a.Shared && b.Shared
		})
		network.SetBlocked(true)
		labMust(t, receiver.SetRuntimeState(ctx, RuntimeSuspended))
	}
	net.SetBlocked(true)
	for _, id := range ids {
		labUntil(t, 10*time.Second, "no live peer session", func() bool {
			return !sharedTestPeerOnline(sender.pluginRegistry.peerBackends[0], id)
		})
	}

	dispatch := func(name string, marker byte, copies int) [32]byte {
		t.Helper()
		var before, after workerBalance
		labMust(t, workerControl(control, http.MethodGet, "/state", nil, &before))
		body := bytes.Repeat([]byte{marker}, (2<<20)+128)
		lease, err := sender.ImportContent(ctx, ContentInput{Files: []FileInput{{
			Name: name, Size: int64(len(body)), Reader: bytes.NewReader(body),
		}}})
		labMust(t, err)
		defer func() { _ = sender.ReleaseContent(ctx, lease.LeaseID) }()
		res, err := sender.CommitContent(ctx, CommitRequest{RequestID: RequestID(name), LeaseID: lease.LeaseID, DeviceIDs: ids})
		labMust(t, err)
		if name == "shared.bin" {
			verifySharedIntermediateProgress(t, sender, res.OperationID, ids)
			releaseCommit()
		}
		op := waitSend(t, sender, res.OperationID)
		if len(op.Targets) != len(ids) {
			t.Fatalf("reported %d targets, want %d", len(op.Targets), len(ids))
		}
		for _, target := range op.Targets {
			if target.State != TargetSent || target.ReceiptStage != ReceiptStageRelayStored {
				t.Fatalf("shared send status = %s, %s, %v", target.State, target.ReceiptStage, target.Error)
			}
		}
		labUntil(t, 10*time.Second, "settled Relay debit", func() bool {
			return workerControl(control, http.MethodGet, "/state", nil, &after) == nil && after.Used > before.Used
		})
		putCount := after.Put.Completed - before.Put.Completed
		debit := after.Used - before.Used
		if putCount != 3*copies || debit <= int64(copies*len(body)) || debit > int64(copies*(len(body)+4096)) {
			t.Fatalf("expected %d encrypted copies, got %d chunk PUTs and %d debited bytes", copies, putCount, debit)
		}
		t.Logf("%s: %d ciphertext chunk PUTs and %d bytes debited for %d devices", name, putCount, debit, len(ids))
		return sha256.Sum256(body)
	}

	claim := func(name string, want [32]byte) {
		t.Helper()
		// Claim and durably ACK each device before the next one comes online.
		for _, receiver := range recipients {
			labMust(t, receiver.SetRuntimeState(ctx, RuntimeActive))
			labUntil(t, 10*time.Second, "independent durable file receipt", func() bool {
				return receivedSharedFile(ctx, receiver, name, want)
			})
			receiver.relay.mu.Lock()
			mailbox := receiver.relay.control.mailboxes[workerOrigin]
			receiver.relay.mu.Unlock()
			if mailbox == nil {
				t.Fatal("receiver Relay mailbox missing")
			}
			labUntil(t, 10*time.Second, "independent ACK", func() bool {
				listing, err := relay.ListTransfers(ctx, receiver.ident, mailbox.id)
				return err == nil && len(listing) == 0
			})
			labMust(t, receiver.SetRuntimeState(ctx, RuntimeSuspended))
		}
	}

	claim("shared.bin", dispatch("shared.bin", 0x7b, 1))
	if !faults.create.Load() || !faults.commit.Load() || !faults.publish.Load() {
		t.Fatal("create, commit and publish each need a lost-response recovery")
	}

	// Simulate an offline client that last advertised only the v1 format.
	legacy, err := sender.st.RelayRoute(string(ids[3]))
	labMust(t, err)
	legacy.Shared = false
	labMust(t, sender.st.UpsertRelayRoute(legacy))
	claim("mixed.bin", dispatch("mixed.bin", 0x5a, 2))

	faults.legacyHealth.Store(true)
	claim("legacy-relay.bin", dispatch("legacy-relay.bin", 0x4d, 4))
	faults.legacyHealth.Store(false)
	legacy.Shared = true
	labMust(t, sender.st.UpsertRelayRoute(legacy))
	verifySharedSendSupersession(t, sender, control, ids)
}

func verifySharedIntermediateProgress(t *testing.T, sender *Engine, id OperationID, ids []DeviceID) {
	t.Helper()
	labUntil(t, 10*time.Second, "partial progress on every shared target", func() bool {
		op, err := sender.GetOperation(t.Context(), id)
		if err != nil || len(op.Targets) != len(ids) {
			return false
		}
		return !slices.ContainsFunc(op.Targets, func(target TargetStatus) bool {
			p := target.Progress
			return target.State != TargetSending || p == nil || p.BytesSent <= 0 || p.BytesSent >= p.TotalBytes
		})
	})
}

func verifySharedSendSupersession(t *testing.T, sender *Engine, control *http.Client, ids []DeviceID) {
	t.Helper()
	ctx := t.Context()
	target := ids[0]
	labMust(t, workerControl(control, http.MethodPost, "/put/arm", nil, nil))
	released := false
	defer func() {
		if !released {
			_ = workerControl(control, http.MethodPost, "/put/release", nil, nil)
		}
	}()
	startAutoBaseline(t, sender, "shared-worker")
	copied := "automatic clipboard before explicit send"
	auto := observeAutoContent(t, sender, "shared-worker", 2, ContentInput{
		Representations: []RepresentationInput{{MIME: MimeText, Size: int64(len(copied)), Reader: strings.NewReader(copied)}},
	})
	labUntil(t, 10*time.Second, "blocked shared upload", func() bool {
		var balance workerBalance
		return workerControl(control, http.MethodGet, "/state", nil, &balance) == nil && balance.Put.Waiting
	})
	replacement := importText(t, sender, "explicit replacement")
	id, err := sender.SubmitContent(ctx, SubmitRequest{
		RequestID: "replace-shared", Origin: OriginExplicit, LeaseID: replacement.LeaseID, DeviceIDs: []DeviceID{target},
	})
	labMust(t, err)
	op := waitSend(t, sender, id)
	if len(op.Targets) != 1 || op.Targets[0].ReceiptStage != ReceiptStageRelayStored {
		t.Fatal("new send did not finish while other recipients' shared upload was blocked")
	}
	labMust(t, workerControl(control, http.MethodPost, "/put/release", nil, nil))
	released = true
	statuses := waitSend(t, sender, auto.OperationID).Targets
	if len(statuses) != len(ids) {
		t.Fatalf("old operation has %d targets, want %d", len(statuses), len(ids))
	}
	found := false
	for _, status := range statuses {
		if status.TargetID == string(target) {
			found = true
			if status.State != TargetSuperseded {
				t.Fatalf("replaced target state = %s, want superseded", status.State)
			}
		} else if status.ReceiptStage != ReceiptStageRelayStored {
			t.Fatal("replacing one peer canceled another peer's shared delivery")
		}
	}
	if !found {
		t.Fatal("old operation lost the replaced target")
	}
}

type sharedWorkerFaults struct {
	base                                  http.RoundTripper
	create, commit, publish, legacyHealth atomic.Bool
	resumeCommit                          <-chan struct{}
}

func (f *sharedWorkerFaults) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodPost && strings.Contains(req.URL.Path, "/shared-transfers/") &&
		strings.HasSuffix(req.URL.Path, "/chunks/1/commit") {
		select {
		case <-f.resumeCommit:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	resp, err := f.base.RoundTrip(req)
	if err == nil && req.URL.Path == "/healthz" && f.legacyHealth.Load() {
		resp.Header.Del("X-Unic-Relay-Shared-Version")
	}
	if err != nil || req.Method != http.MethodPost || resp.StatusCode/100 != 2 ||
		!strings.Contains(req.URL.Path, "/shared-transfers") {
		return resp, err
	}
	var point *atomic.Bool
	switch {
	case strings.HasSuffix(req.URL.Path, "/shared-transfers"):
		point = &f.create
	case strings.HasSuffix(req.URL.Path, "/commit"):
		point = &f.commit
	case strings.HasSuffix(req.URL.Path, "/publish"):
		point = &f.publish
	}
	if point == nil || !point.CompareAndSwap(false, true) {
		return resp, nil
	}
	_ = resp.Body.Close()
	return nil, errors.New("fixture dropped the successful response")
}

func sharedTestPeerOnline(b *peerProcBackend, id DeviceID) bool {
	for _, peer := range b.liveTargets() {
		if peer.peerID == string(id) {
			return true
		}
	}
	return false
}

func receivedSharedFile(ctx context.Context, receiver *Engine, name string, want [32]byte) bool {
	page, err := receiver.ListHistory(ctx, ListHistoryRequest{Limit: 10})
	if err != nil {
		return false
	}
	for _, item := range page.Items {
		if len(item.Parts) == 1 && matchesSharedFile(ctx, receiver, item.ID, name, want) {
			return true
		}
	}
	return false
}

func matchesSharedFile(ctx context.Context, receiver *Engine, id HistoryID, name string, want [32]byte) bool {
	lease, err := receiver.RetainHistoryContent(ctx, id)
	if err != nil {
		return false
	}
	defer func() { _ = receiver.ReleaseContent(ctx, lease.LeaseID) }()
	if len(lease.Content.Parts) != 1 || lease.Content.Parts[0].Name != name {
		return false
	}
	rc, err := receiver.ReadContent(ctx, lease.LeaseID, lease.Content.Parts[0].ID)
	if err != nil {
		return false
	}
	defer func() { _ = rc.Close() }()
	hash := sha256.New()
	_, err = io.Copy(hash, rc)
	return err == nil && [32]byte(hash.Sum(nil)) == want
}
