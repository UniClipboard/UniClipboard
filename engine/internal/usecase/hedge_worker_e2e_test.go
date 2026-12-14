package usecase

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"tailscale.com/derp/derpserver"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

const workerOrigin = "https://relay.uniclipboard.app"
const workerStorageOrigin = "https://relay-storage.test"
const workerCancelHeader = "X-Unic-Relay-Reservation-Cancel"

type workerReady struct {
	RelayOrigin   string `json:"relay_origin"`
	StorageOrigin string `json:"storage_origin"`
	TLSAddress    string `json:"tls_address"`
	CAFile        string `json:"ca_file"`
	ControlSocket string `json:"control_socket"`
}

func loadWorkerReady(path string) (workerReady, error) {
	var info workerReady
	data, err := os.ReadFile(path)
	if err != nil {
		return info, err
	}
	if err = json.Unmarshal(data, &info); err != nil {
		return info, err
	}
	host, port, err := net.SplitHostPort(info.TLSAddress)
	n, numErr := strconv.Atoi(port)
	if err != nil || numErr != nil || host != "127.0.0.1" || n < 1 || n > 65535 ||
		info.RelayOrigin != workerOrigin || info.StorageOrigin != workerStorageOrigin {
		return info, errors.New("unexpected Worker fixture origin or non-loopback TLS address")
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return info, err
	}
	if info.CAFile != filepath.Join(dir, "ca.pem") || info.ControlSocket != filepath.Join(dir, "control.sock") {
		return info, errors.New("unexpected Worker fixture CA or socket path")
	}
	st, err := os.Lstat(info.ControlSocket)
	if err != nil || st.Mode()&os.ModeSocket == 0 {
		return info, errors.New("Worker fixture Unix socket is absent")
	}
	return info, nil
}

func workerRelayConfig(base *http.Transport, readyPath, keyPath string) (relayclient.Config, error) {
	info, err := loadWorkerReady(readyPath)
	if err != nil {
		return relayclient.Config{}, err
	}
	pem, err := os.ReadFile(info.CAFile)
	if err != nil {
		return relayclient.Config{}, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return relayclient.Config{}, errors.New("invalid fixture CA")
	}
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		return relayclient.Config{}, err
	}
	credential := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(credential, "uc_fixture_") || len(credential) != len("uc_fixture_")+64 {
		return relayclient.Config{}, errors.New("fixture credential is not synthetic")
	}
	base.Proxy = nil
	base.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		switch address {
		case "relay.uniclipboard.app:443", "relay-storage.test:443":
			return (&net.Dialer{}).DialContext(ctx, "tcp", info.TLSAddress)
		default:
			return nil, errors.New("non-fixture dial blocked")
		}
	}
	httpClient := &http.Client{Transport: workerTransport{base: base},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return relayclient.Config{
		BaseURL: info.RelayOrigin, AccessKey: credential,
		HTTPClient: httpClient, SSEClient: httpClient, StorageClient: httpClient,
		Logger: slog.New(slog.NewJSONHandler(workerCleanupLog{}, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}, nil
}

type workerWire struct {
	HeldCreate, LateCreateStatus                                                            int
	DeleteConfirmed, LateCreateRejected                                                     bool
	PUTBytes, P2PBodyBytes                                                                  int64
	ReservedCreates, LegacyCreates, CreateStatus, Deletes, DeleteStatus, HeldGET, LostReply int
	RegisterStatus, ListStatus, EventStatus, TransportErrors                                int
	Ciphertext                                                                              int64
	ExpiresMs                                                                               int64
	Cancellation                                                                            workerCancellation
	PNGProgress                                                                             []workerProgressSample
	MailboxScans                                                                            int
	Continuation                                                                            phase2WorkerHTTP
}

type workerTransport struct{ base *http.Transport }

func (c workerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || (req.URL.Host != "relay.uniclipboard.app" && req.URL.Host != "relay-storage.test") {
		return nil, errors.New("non-fixture origin blocked")
	}
	p := phaseActive.Load()
	if p == nil {
		return c.base.RoundTrip(req)
	}
	if strings.HasPrefix(p.scenario, "phase2_") {
		return c.observeContinuation(p, req)
	}
	isReserved := req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/reserved-transfers")
	isLegacy := req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/transfers")
	isDelete := req.Method == http.MethodDelete && strings.Contains(req.URL.Path, "/transfers/")
	if isDelete && workerCancelFault(p.scenario) && req.Header.Get(workerCancelHeader) == "1" {
		return c.cancelWithFault(p, req)
	}
	if isReserved || isLegacy {
		p.mu.Lock()
		if isReserved {
			p.worker.ReservedCreates++
			if req.GetBody != nil {
				if body, err := req.GetBody(); err == nil {
					var env relaycrypto.Envelope
					if json.NewDecoder(io.LimitReader(body, 64<<10)).Decode(&env) == nil {
						p.worker.Ciphertext = env.TotalCiphertextBytes
						p.worker.ExpiresMs = env.ExpiresMs
					}
					_ = body.Close()
				}
			}
		} else {
			p.worker.LegacyCreates++
		}
		p.mu.Unlock()
	}
	if isReserved && p.scenario == "unsupported" {
		p.mu.Lock()
		p.worker.CreateStatus = 404
		p.mu.Unlock()
		return &http.Response{StatusCode: 404, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	}
	if isReserved && p.scenario == "worker_late_create" {
		return c.holdCreate(p, req)
	}
	if req.Method == http.MethodPut && req.URL.Host == "relay-storage.test" {
		p.mu.Lock()
		p.worker.PUTBytes += max(0, req.ContentLength)
		p.mu.Unlock()
	}
	if p.scenario == "worker_settled" && req.Method == http.MethodGet && req.URL.Host == "relay-storage.test" {
		p.mu.Lock()
		p.worker.HeldGET++
		p.mu.Unlock()
		select {
		case <-p.release:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	resp, err := c.base.RoundTrip(req)
	if err != nil {
		if req.Context().Err() == nil {
			p.mu.Lock()
			p.worker.TransportErrors++
			p.mu.Unlock()
		}
		return nil, err
	}
	p.mu.Lock()
	switch {
	case req.Method == http.MethodPut && strings.Contains(req.URL.Path, "/senders/"):
		p.worker.RegisterStatus = resp.StatusCode
	case req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/transfers"):
		p.worker.ListStatus = resp.StatusCode
		if resp.StatusCode == http.StatusOK {
			p.worker.MailboxScans++
		}
	case req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/events"):
		p.worker.EventStatus = resp.StatusCode
	}
	if isDelete {
		p.worker.Deletes++
		p.worker.DeleteStatus = resp.StatusCode
		p.worker.DeleteConfirmed = req.Header.Get(workerCancelHeader) == "1" && resp.Header.Get(workerCancelHeader) == "1"
	}
	if isReserved {
		p.worker.CreateStatus = resp.StatusCode
	}
	p.mu.Unlock()
	if isReserved && p.scenario == "lost_create" && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		p.mu.Lock()
		p.worker.LostReply++
		p.mu.Unlock()
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	return resp, nil
}

// Keep the original authenticated request at the test transport. Forward it
// only after the test observes the Worker's response to the earlier DELETE.
func (c workerTransport) holdCreate(p *phaseProbe, req *http.Request) (*http.Response, error) {
	defer func() { _ = req.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(req.Body, (64<<10)+1))
	if err != nil || len(body) > 64<<10 {
		return nil, errors.New("cannot buffer reserved create for the late-order fixture")
	}
	original := req.Clone(context.Background())
	p.mu.Lock()
	p.worker.HeldCreate++
	p.lateCreate = func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		late := original.WithContext(ctx)
		late.Body = io.NopCloser(bytes.NewReader(body))
		resp, err := c.base.RoundTrip(late)
		if err != nil {
			return
		}
		defer func() { _ = resp.Body.Close() }()
		var reply struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&reply)
		p.mu.Lock()
		p.worker.LateCreateStatus = resp.StatusCode
		p.worker.LateCreateRejected = reply.Error == "reservation_cancelled"
		p.mu.Unlock()
	}
	p.mu.Unlock()
	<-req.Context().Done()
	return nil, req.Context().Err()
}

type workerBalance struct {
	Generation   int            `json:"generation"`
	MonthStart   int64          `json:"month_start_ms"`
	Quota        int64          `json:"quota_bytes"`
	Used         int64          `json:"used_bytes"`
	Held         int64          `json:"held_bytes"`
	Available    int64          `json:"available_bytes"`
	Reservations map[string]int `json:"reservations"`
	Put          struct {
		Waiting                       bool
		Started, Completed, Discarded int
	} `json:"put"`
	Objects struct{ Total, Staged, Snapshots int } `json:"objects"`
	Cloud   struct {
		VerifyCalls  int   `json:"verify_calls"`
		SettleCalls  int   `json:"settle_calls"`
		SettledCount int   `json:"settled_count"`
		SettledBytes int64 `json:"settled_bytes"`
		Entries      []struct {
			MonthStart int64 `json:"month_start_ms"`
			Bytes      int64 `json:"bytes"`
		} `json:"entries"`
	} `json:"cloud"`
}

func newWorkerControl(info workerReady) *http.Client {
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", info.ControlSocket)
	}}, Timeout: 5 * time.Second}
}

func workerControl(client *http.Client, method, path string, data []byte, out any) error {
	req, err := http.NewRequest(method, "http://fixture"+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	if len(data) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		return fmt.Errorf("fixture %s %s: status %d", method, path, resp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
	}
	return nil
}

type workerRow struct {
	Scenario, MIME             string
	PlainBytes                 int
	ExpectedSHA256             string
	Before, Barrier, After     workerBalance
	SenderSetup, ReceiverSetup workerWire
	AuthorizedRoutes           bool
	Sender, Receiver           labReply
	AfterCleanupSend           labReply
	ReceiverAfterExpiry        *labReply
	Expiry                     *workerExpiry
	P2PClaim                   bool
	HistoryDelta               int
	Failure                    string
}

func TestPhase1WorkerE2E(t *testing.T) {
	readyPath, outPath := os.Getenv("UNIC_0042_WORKER_READY"), os.Getenv("UNIC_0042_WORKER_RESULTS")
	if readyPath == "" || outPath == "" {
		t.Skip("set UNIC_0042_WORKER_READY and UNIC_0042_WORKER_RESULTS")
	}
	info, err := loadWorkerReady(readyPath)
	labMust(t, err)
	control := newWorkerControl(info)
	f, err := os.OpenFile(outPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	labMust(t, err)
	defer func() { labMust(t, f.Close()) }()
	enc := json.NewEncoder(f)
	derp := derpserver.New(key.NewNode(), func(string, ...any) {})
	derpHTTP := httptest.NewUnstartedServer(derpserver.Handler(derp))
	derpHTTP.Config.ErrorLog = log.New(io.Discard, "", 0)
	derpHTTP.StartTLS()
	t.Cleanup(derpHTTP.Close)
	t.Cleanup(func() { _ = derp.Close() })
	region := &tailcfg.DERPRegion{RegionID: 1, RegionCode: "fixture", Nodes: []*tailcfg.DERPNode{{
		Name: "fixture", RegionID: 1, HostName: "127.0.0.1", IPv4: "127.0.0.1", IPv6: "none",
		DERPPort: derpHTTP.Listener.Addr().(*net.TCPAddr).Port, STUNPort: -1, InsecureForTests: true,
	}}}
	scenarios := []string{
		"cancel_reservation", "worker_settled", "relay_first", "lost_create", "worker_late_create", "reject_429", "unsupported",
		"cancel_bare_204", "cancel_503", "cancel_deadline", "png_progress", "png_progress_missing",
	}
	if selected := os.Getenv("UNIC_0042_WORKER_CASES"); selected != "" {
		scenarios = strings.Split(selected, ",")
	}
	for _, scenario := range scenarios {
		mimes := []string{content.MimeText, content.MimePNG}
		if scenario == "cancel_expiry" || workerProgressCase(scenario) {
			mimes = []string{content.MimePNG}
		}
		for _, mime := range mimes {
			if !t.Run(scenario+"/"+mime, func(t *testing.T) {
				row := workerRun(t, control, readyPath, derp, region, scenario, mime)
				labMust(t, enc.Encode(row))
				labMust(t, f.Sync())
				if row.Failure != "" {
					t.Fatal(row.Failure)
				}
			}) {
				return
			}
		}
	}
}

func workerRun(t *testing.T, control *http.Client, readyPath string, derp *derpserver.Server, region *tailcfg.DERPRegion, scenario, mime string) workerRow {
	plain := labFixture(mime)
	row := workerRow{Scenario: scenario, MIME: mime, PlainBytes: len(plain), ExpectedSHA256: fmt.Sprintf("%x", sha256.Sum256(plain))}
	quota := 1 << 20
	if scenario == "reject_429" {
		quota = 1
	}
	var account struct {
		Key string `json:"access_key"`
	}
	labMust(t, workerControl(control, "POST", "/reset", []byte(fmt.Sprintf(`{"quota_bytes":%d}`, quota)), &account))
	state := func() workerBalance {
		var snapshot workerBalance
		labMust(t, workerControl(control, "GET", "/state", nil, &snapshot))
		return snapshot
	}
	row.Before = state()
	root, err := filepath.EvalSymlinks(t.TempDir())
	labMust(t, err)
	keyPath := filepath.Join(root, "access.key")
	labMust(t, os.WriteFile(keyPath, []byte(account.Key), 0o600))
	relayEnv := []string{"UNIC_0042_WORKER_NODE=" + readyPath, "UNIC_0042_WORKER_KEY_FILE=" + keyPath}
	a, aKey := labStart(t, filepath.Join(root, "node-a"), workerOrigin, region, relayEnv...)
	b, bKey := labStart(t, filepath.Join(root, "node-b"), workerOrigin, region, relayEnv...)
	if !phaseAwait(12*time.Second, func() bool {
		return derp.IsClientConnectedForTest(aKey) && derp.IsClientConnectedForTest(bKey)
	}) {
		row.Failure = "local DERP registrations did not become ready"
		return row
	}
	var ticket string
	if !phaseAwait(12*time.Second, func() bool {
		ticket = b.ask(t, labCommand{Action: "ticket"}).Ticket
		return ticket != ""
	}) {
		row.Failure = "receiver pairing ticket did not become ready"
		return row
	}
	a.ask(t, labCommand{Action: "join", Peer: ticket})
	if !phaseAwait(15*time.Second, func() bool {
		sender := a.ask(t, labCommand{Action: "ready", Peer: b.ID})
		receiver := b.ask(t, labCommand{Action: "ready", Peer: a.ID})
		row.SenderSetup, row.ReceiverSetup = sender.Worker, receiver.Worker
		row.AuthorizedRoutes = sender.Ready && sender.RelayReady && receiver.Ready && receiver.RelayReady
		return row.AuthorizedRoutes && row.SenderSetup.RegisterStatus == 204 && row.ReceiverSetup.RegisterStatus == 204 &&
			row.SenderSetup.EventStatus == http.StatusSwitchingProtocols && row.ReceiverSetup.EventStatus == http.StatusSwitchingProtocols
	}) {
		row.Failure = "both authenticated sessions, Worker registrations and event subscriptions did not become ready"
		row.After = state()
		return row
	}
	a.ask(t, labCommand{Action: "arm", Scenario: scenario})
	b.ask(t, labCommand{Action: "arm", Scenario: scenario})
	initial := b.ask(t, labCommand{Action: "snapshot"}).History
	if scenario == "cancel_reservation" || workerCancelFault(scenario) || scenario == "png_progress_missing" {
		labMust(t, workerControl(control, "POST", "/put/arm", nil, nil))
		// Reset cancels the fixture's buffered PUT. It does not provide evidence
		// for release. Capture the final balance before stopping the engines.
	}
	a.ask(t, labCommand{Action: "send", Scenario: scenario, MIME: mime})
	await := func(label string, timeout time.Duration, check func() bool) bool {
		if row.Failure != "" {
			return false
		}
		if !phaseAwait(timeout, check) {
			row.Failure = "fixture did not observe " + label
			return false
		}
		return true
	}
	row.P2PClaim = await("receiver P2P claim before Relay outcome", 3*time.Second, func() bool {
		return b.ask(t, labCommand{Action: "snapshot"}).Claims == 1
	})
	switch scenario {
	case "cancel_reservation", "cancel_bare_204", "cancel_503", "cancel_deadline", "cancel_expiry", "png_progress_missing":
		await("SQLite-backed hold and staged PUT", 4*time.Second, func() bool {
			row.Barrier = state()
			return row.Barrier.Held > 0 && row.Barrier.Put.Waiting
		})
	case "worker_settled":
		await("service commit and held receiver download", 4*time.Second, func() bool {
			row.Barrier = state()
			return row.Barrier.Used > 0 && b.ask(t, labCommand{Action: "snapshot"}).Worker.HeldGET > 0
		})
	case "lost_create":
		await("Worker hold and client-side lost create response", 4*time.Second, func() bool {
			row.Barrier = state()
			return row.Barrier.Held > 0 && a.ask(t, labCommand{Action: "snapshot"}).Worker.LostReply == 1
		})
	case "worker_late_create":
		await("original create waiting outside the Worker", 4*time.Second, func() bool {
			return a.ask(t, labCommand{Action: "snapshot"}).Worker.HeldCreate == 1
		})
	case "reject_429", "unsupported":
		await("reserved endpoint rejection", 4*time.Second, func() bool {
			return a.ask(t, labCommand{Action: "snapshot"}).Worker.CreateStatus >= 400
		})
	}
	if scenario != "relay_first" {
		a.ask(t, labCommand{Action: "unblock"})
	}
	row.Sender = a.ask(t, labCommand{Action: "end"})
	if scenario == "worker_late_create" && await("mirrored Worker 202 before forwarding CREATE", 4*time.Second, func() bool {
		row.Barrier = state()
		w := a.ask(t, labCommand{Action: "snapshot"}).Worker
		return w.DeleteStatus == 202 && w.DeleteConfirmed && row.Barrier.Held == 0 && row.Barrier.Used == 0
	}) {
		if !a.ask(t, labCommand{Action: "forward_held_create"}).Ready {
			row.Failure = "fixture could not forward the held original request"
		}
	}
	if scenario == "worker_settled" {
		b.ask(t, labCommand{Action: "unblock"})
	}
	wantUsed := scenario == "worker_settled" || scenario == "relay_first"
	wantHeld := scenario == "cancel_deadline" || scenario == "cancel_expiry"
	await("Worker reservations and Engine cleanup", 6*time.Second, func() bool {
		row.After = state()
		s, r := a.ask(t, labCommand{Action: "snapshot"}), b.ask(t, labCommand{Action: "snapshot"})
		// Without a DELETE the uncommitted announcement can wait in the
		// receiver's assembly table through the envelope deadline. It owns
		// no P2P claim, receive quota, or temporary file in this state.
		assembliesDrained := r.Assemblies == 0 || (wantHeld && r.Assemblies == 1)
		return (row.After.Held > 0) == wantHeld && row.After.Objects.Total == 0 && s.SendWorkers == 0 &&
			r.Claims == 0 && assembliesDrained && r.Pending == 0 && r.Temp == 0 &&
			(!wantUsed || row.After.Cloud.SettledCount == 1)
	})
	row.After = state()
	row.Receiver = b.ask(t, labCommand{Action: "snapshot"})
	row.Sender.Worker = a.ask(t, labCommand{Action: "snapshot"}).Worker
	row.HistoryDelta = row.Receiver.History - initial
	if workerCancelFault(scenario) && row.Sender.Operation != "" {
		row.AfterCleanupSend = a.ask(t, labCommand{Action: "send_status", Peer: string(row.Sender.Operation)})
	}
	if row.Failure == "" {
		row.Failure = checkWorkerRow(row)
	}
	if row.Failure == "" && scenario == "cancel_expiry" {
		// Preserve the normal deadline case before spending time observing the
		// natural Worker alarms. A later failure still reports both snapshots.
		t.Logf("initial cancellation passed at %s, holds %d bytes, envelope expires at %s",
			time.Now().UTC().Format(time.RFC3339Nano), row.After.Held, time.UnixMilli(row.Sender.Worker.ExpiresMs).UTC().Format(time.RFC3339Nano))
		row.Expiry, row.Failure = workerWaitExpiry(control, row.After, row.Sender.Worker.ExpiresMs, state)
		receiver := b.ask(t, labCommand{Action: "snapshot"})
		row.ReceiverAfterExpiry = &receiver
		if row.Failure == "" && (receiver.Assemblies != 0 || receiver.Claims != 0 ||
			receiver.Pending != 0 || receiver.Temp != 0 || receiver.History-initial != 1 || receiver.Hash != row.ExpectedSHA256) {
			row.Failure = "receiver did not drain the expired assembly or keep the single verified history entry"
		}
	}
	return row
}

func checkWorkerRow(r workerRow) string {
	w := r.Sender.Worker
	wantRelay := r.Scenario != "png_progress"
	if w.LegacyCreates != 0 || (wantRelay && (w.ReservedCreates != 1 || w.Ciphertext <= 0)) ||
		(!wantRelay && w.ReservedCreates != 0) {
		return "unexpected reserved or legacy post count"
	}
	if !r.P2PClaim || r.HistoryDelta != 1 || r.Sender.Receipt != delivery.ReceiptStageRemoteReceived ||
		r.Receiver.Hash != r.ExpectedSHA256 {
		return "delivery was not exactly one verified history entry"
	}
	wantRoute := delivery.RouteP2P
	if r.Scenario == "relay_first" {
		wantRoute = delivery.RouteRelay
	}
	if r.Sender.Route != wantRoute {
		return "unexpected winning route"
	}
	if (wantRoute == delivery.RouteP2P && w.P2PBodyBytes != int64(r.PlainBytes)) || (wantRoute == delivery.RouteRelay && w.P2PBodyBytes != 0) {
		return "unexpected P2P payload byte count"
	}
	if r.After.Generation != r.Before.Generation || r.Before.Used != 0 || r.Before.Held != 0 ||
		r.After.Cloud.VerifyCalls != 0 {
		return "unexpected account generation, hold, or remote verification request"
	}
	if workerCancelFault(r.Scenario) {
		return checkWorkerCancelFault(r)
	}
	if workerProgressCase(r.Scenario) {
		if failure := checkWorkerProgress(r); failure != "" {
			return failure
		}
	}
	if r.After.Held != 0 {
		return "unexpected outstanding hold"
	}
	switch r.Scenario {
	case "cancel_reservation", "lost_create", "png_progress_missing":
		if (r.Scenario != "lost_create" && w.PUTBytes != w.Ciphertext) || (r.Scenario == "lost_create" && w.PUTBytes != 0) {
			return "unexpected upload byte count before cancellation"
		}
		if r.Barrier.Held != w.Ciphertext || r.After.Available != r.Before.Available || r.After.Used != 0 ||
			r.After.Reservations["released"] != 1 || r.After.Cloud.SettleCalls != 0 || w.Deletes < 1 || w.DeleteStatus != 204 || !w.DeleteConfirmed {
			return "unused SQLite-backed hold did not return after sender DELETE"
		}
	case "worker_late_create":
		if w.LateCreateStatus != 409 || !w.LateCreateRejected || r.After.Available != r.Before.Available || r.After.Used != 0 ||
			r.After.Reservations["released"] != 0 || r.After.Cloud.SettleCalls != 0 {
			return "late create acquired quota or did not return 409 reservation_cancelled"
		}
	case "worker_settled", "relay_first":
		if (r.Scenario == "worker_settled" && r.Barrier.Used != w.Ciphertext) ||
			r.After.Used != w.Ciphertext || r.After.Available != r.Before.Available-w.Ciphertext ||
			r.After.Reservations["settled"] != 1 || r.After.Cloud.SettledBytes != w.Ciphertext ||
			r.After.Cloud.SettleCalls != 1 || r.After.Cloud.SettledCount != 1 || len(r.After.Cloud.Entries) != 1 ||
			r.After.Cloud.Entries[0].Bytes != w.Ciphertext || r.After.Cloud.Entries[0].MonthStart != r.After.MonthStart ||
			w.PUTBytes != w.Ciphertext || w.Deletes < 1 || w.DeleteStatus != 204 || !w.DeleteConfirmed {
			return "committed bytes were refunded, not settled, or billed twice"
		}
	case "reject_429", "unsupported":
		code := 429
		if r.Scenario == "unsupported" {
			code = 404
		}
		if w.CreateStatus != code || r.After.Available != r.Before.Available || r.After.Used != 0 ||
			r.After.Cloud.SettleCalls != 0 || r.After.Reservations["released"] != 0 {
			return "reservation rejection changed the real balance or triggered settlement"
		}
	}
	return ""
}
