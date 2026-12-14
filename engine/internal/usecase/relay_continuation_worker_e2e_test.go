package usecase

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"tailscale.com/derp/derpserver"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
)

// The fixture sends four chunks. Record the successful request counts and
// their indices separately so a duplicate request cannot satisfy the check.
type phase2WorkerHTTP struct {
	Requests, Creates, Reserved, CreateStatus, ACKs, Deletes int
	PUTs, GETs, Commits                                      int
	PUTIndices, GETIndices, CommitIndices                    uint64
	PUTBytes                                                 int64
	Envelope                                                 phase2Envelope
}

func (c workerTransport) observeContinuation(p *phaseProbe, req *http.Request) (*http.Response, error) {
	method, path := req.Method, req.URL.Path
	create := method == http.MethodPost && strings.HasSuffix(path, "/transfers")
	var env phase2Envelope
	if create && req.GetBody != nil {
		if body, err := req.GetBody(); err == nil {
			raw, err := io.ReadAll(io.LimitReader(body, wire.MaxControl))
			_ = body.Close()
			if err == nil {
				env = observePhase2Envelope(raw)
			}
		}
	}
	p.mu.Lock()
	p.worker.Continuation.Requests++
	p.mu.Unlock()
	resp, err := c.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	stats := &p.worker.Continuation
	if create {
		stats.Creates++
		stats.Envelope = env
		stats.CreateStatus = resp.StatusCode
	}
	if method == http.MethodPost && strings.HasSuffix(path, "/reserved-transfers") {
		stats.Reserved++
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp, nil
	}
	mask := workerChunkMask(path)
	switch {
	case req.URL.Host == "relay-storage.test" && method == http.MethodPut:
		stats.PUTs++
		stats.PUTBytes += req.ContentLength
		stats.PUTIndices |= mask
	case req.URL.Host == "relay-storage.test" && method == http.MethodGet:
		stats.GETs++
		stats.GETIndices |= mask
	case method == http.MethodPost && strings.HasSuffix(path, "/commit"):
		stats.Commits++
		stats.CommitIndices |= mask
	case method == http.MethodPost && strings.HasSuffix(path, "/ack"):
		stats.ACKs++
	case method == http.MethodDelete && strings.Contains(path, "/transfers/"):
		stats.Deletes++
	}
	return resp, nil
}

func workerChunkMask(path string) uint64 {
	_, suffix, found := strings.Cut(path, "/chunks/")
	if !found {
		return 0
	}
	index, _, _ := strings.Cut(suffix, "/")
	i, err := strconv.ParseUint(index, 10, 6)
	if err != nil {
		return 0
	}
	return 1 << i
}

type phase2WorkerReceipt struct {
	Scenario, WorkerBundleSHA256, ExpectedSHA256 string
	SenderPID, ReceiverPID, FileBytes            int
	HistoryDelta                                 int
	Sender, Receiver                             labReply
	SenderSetup, ReceiverSetup                   workerWire
	SenderFinal                                  labReply
	Before, After                                workerBalance
	Failure                                      string
}

// TestPhase2WorkerE2E runs the actual Worker bundle and SQLite DO quota ledger
// through its private TLS fixture. The node processes use the standard relay
// client and the same Tailcat byte-level probes as TestPhase2ProcessE2E.
func TestPhase2WorkerE2E(t *testing.T) {
	readyPath, outPath := os.Getenv("UNIC_0042_WORKER_READY"), os.Getenv("UNIC_0042_PHASE2_WORKER_RESULTS")
	if readyPath == "" || outPath == "" {
		t.Skip("set UNIC_0042_WORKER_READY and UNIC_0042_PHASE2_WORKER_RESULTS")
	}
	info, err := loadWorkerReady(readyPath)
	labMust(t, err)
	ready, err := os.ReadFile(readyPath)
	labMust(t, err)
	var revision struct {
		SHA256 string `json:"worker_bundle_sha256"`
	}
	labMust(t, json.Unmarshal(ready, &revision))
	if len(revision.SHA256) != sha256.Size*2 {
		t.Fatal("missing Worker bundle SHA-256")
	}
	control := newWorkerControl(info)
	f, err := os.OpenFile(outPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	labMust(t, err)
	defer func() { labMust(t, f.Close()) }()
	receipt := json.NewEncoder(f)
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
	for _, scenario := range []string{"phase2_healthy_medium", "phase2_worker_stall"} {
		t.Run(scenario, func(t *testing.T) {
			row := phase2WorkerReceipt{Scenario: scenario, WorkerBundleSHA256: revision.SHA256, FileBytes: phase2FourChunks}
			row.ExpectedSHA256 = fmt.Sprintf("%x", sha256.Sum256(phase2File(row.FileBytes, scenario)))
			t.Cleanup(func() {
				if t.Failed() {
					row.Failure = "see test log"
				}
				labMust(t, receipt.Encode(row))
				labMust(t, f.Sync())
			})
			runPhase2WorkerCase(t, control, readyPath, derp, region, &row)
		})
	}
}

func runPhase2WorkerCase(t *testing.T, control *http.Client, readyPath string, derp *derpserver.Server, region *tailcfg.DERPRegion, row *phase2WorkerReceipt) {
	const quota = 8 << 20
	var account struct {
		Key string `json:"access_key"`
	}
	labMust(t, workerControl(control, http.MethodPost, "/reset", []byte(fmt.Sprintf(`{"quota_bytes":%d}`, quota)), &account))
	state := func() workerBalance {
		var snapshot workerBalance
		labMust(t, workerControl(control, http.MethodGet, "/state", nil, &snapshot))
		return snapshot
	}
	row.Before = state()
	defer func() { row.After = state() }()
	root, err := filepath.EvalSymlinks(t.TempDir())
	labMust(t, err)
	keyPath := filepath.Join(root, "access.key")
	labMust(t, os.WriteFile(keyPath, []byte(account.Key), 0o600))
	env := []string{"UNIC_0042_PHASE2_NODE=1", "UNIC_0042_WORKER_NODE=" + readyPath, "UNIC_0042_WORKER_KEY_FILE=" + keyPath}
	a, aKey := labStart(t, filepath.Join(root, "node-a"), workerOrigin, region, env...)
	b, bKey := labStart(t, filepath.Join(root, "node-b"), workerOrigin, region, env...)
	row.SenderPID, row.ReceiverPID = a.pid, b.pid
	labUntil(t, 12*time.Second, "local DERP registrations", func() bool {
		return derp.IsClientConnectedForTest(aKey) && derp.IsClientConnectedForTest(bKey)
	})
	var ticket string
	labUntil(t, 12*time.Second, "receiver pairing ticket", func() bool {
		ticket = b.ask(t, labCommand{Action: "ticket"}).Ticket
		return ticket != ""
	})
	a.ask(t, labCommand{Action: "join", Peer: ticket})
	labUntil(t, 15*time.Second, "authenticated Worker profiles and completed startup scans", func() bool {
		ready := func(reply labReply) bool {
			w := reply.Worker
			return reply.Ready && reply.RelayReady && w.RegisterStatus == http.StatusNoContent &&
				w.EventStatus == http.StatusSwitchingProtocols && w.MailboxScans >= 2
		}
		fromA := a.ask(t, labCommand{Action: "ready", Peer: b.ID})
		fromB := b.ask(t, labCommand{Action: "ready", Peer: a.ID})
		row.SenderSetup, row.ReceiverSetup = fromA.Worker, fromB.Worker
		return ready(fromA) && ready(fromB)
	})
	history := b.ask(t, labCommand{Action: "snapshot"}).History
	a.ask(t, labCommand{Action: "arm", Scenario: row.Scenario})
	b.ask(t, labCommand{Action: "arm", Scenario: row.Scenario})
	a.ask(t, labCommand{Action: "send", Scenario: row.Scenario, FileSize: row.FileBytes})
	labUntil(t, 17*time.Second, "terminal sender and receiver commit", func() bool {
		if !row.Sender.Ready {
			row.Sender = a.ask(t, labCommand{Action: "poll_end"})
		}
		row.Receiver = b.ask(t, labCommand{Action: "snapshot"})
		row.HistoryDelta = row.Receiver.History - history
		return row.Sender.Ready && (row.Sender.Target != delivery.TargetSent || row.HistoryDelta != 0)
	})
	row.SenderFinal = a.ask(t, labCommand{Action: "snapshot"})
	if row.Sender.Target != delivery.TargetSent || row.Sender.Receipt != delivery.ReceiptStageRemoteReceived ||
		row.HistoryDelta != 1 || row.Receiver.Hash != row.ExpectedSHA256 {
		t.Fatalf("expected one remote commit with the fixture hash, got state=%s route=%s stage=%s code=%s history=%d hash=%s",
			row.Sender.Target, row.Sender.Route, row.Sender.Receipt, row.Sender.Code, row.HistoryDelta, row.Receiver.Hash)
	}
	if row.SenderFinal.Continuation == nil || row.Receiver.Continuation == nil {
		t.Fatal("P2P instrumentation did not produce wire evidence")
	}
	offers := row.SenderFinal.Continuation.Offers
	if len(offers) != 1 || offers[0].Chunks != 4 || offers[0].ChunkSize != relaycrypto.MinChunkSize {
		t.Fatalf("unexpected P2P envelope offers: %+v", offers)
	}
	healthy := row.Scenario == "phase2_healthy_medium"
	wantCharge := offers[0].Ciphertext
	if healthy {
		wantCharge = 0
	}
	labUntil(t, 8*time.Second, "released worker and relay resources and settled quota", func() bool {
		row.SenderFinal = a.ask(t, labCommand{Action: "snapshot"})
		row.Receiver = b.ask(t, labCommand{Action: "snapshot"})
		row.After = state()
		return row.After.Objects.Total == 0 && row.After.Held == 0 && row.After.Cloud.SettledBytes == wantCharge &&
			row.SenderFinal.SendWorkers == 0 && row.SenderFinal.Temp == 0 && row.Receiver.Assemblies == 0 && row.Receiver.Temp == 0
	})
	row.HistoryDelta = row.Receiver.History - history
	if row.HistoryDelta != 1 || row.After.Used-row.Before.Used != wantCharge || row.After.Available != quota-wantCharge ||
		row.After.Cloud.VerifyCalls != 0 || row.After.Generation != row.Before.Generation {
		t.Fatalf("unexpected history or account ledger: delta=%d before=%+v after=%+v", row.HistoryDelta, row.Before, row.After)
	}
	send, recv := row.SenderFinal.Worker.Continuation, row.Receiver.Worker.Continuation
	if healthy {
		if row.Sender.Route != delivery.RouteP2P || send.Requests != 0 || recv.Requests != 0 || row.After.Cloud.SettledCount != 0 {
			t.Fatalf("healthy P2P delivery used Relay: sender=%+v receiver=%+v", send, recv)
		}
		return
	}
	const missing = 0b1110
	p2p := row.SenderFinal.Continuation
	if row.Sender.Route != delivery.RouteHybrid || send.Envelope != offers[0] ||
		send.Creates != 1 || send.Reserved != 0 || send.CreateStatus < 200 || send.CreateStatus >= 300 ||
		send.PUTs != 3 || send.Commits != 3 || send.PUTIndices != missing || send.CommitIndices != missing ||
		recv.GETs != 3 || recv.GETIndices != missing || recv.ACKs != 1 || send.Deletes+recv.Deletes != 0 ||
		send.PUTBytes != wantCharge-int64(relaycrypto.MinChunkSize+relaycrypto.GCMTagSize) ||
		row.After.Cloud.SettledCount != 1 || len(row.After.Cloud.Entries) != 1 ||
		row.After.Cloud.Entries[0].MonthStart != row.Before.MonthStart ||
		!slices.Equal(p2p.ChunkFrames, []int{0, 1}) || p2p.BodyGapStartedAt == 0 || p2p.BodyGapEndedAt != 0 ||
		p2p.ChunkBytes != int64(relaycrypto.MinChunkSize+relaycrypto.GCMTagSize) ||
		!slices.Equal(row.Receiver.Continuation.Recorded, []int{0}) {
		t.Fatalf("expected sparse continuation and full envelope charge: sender=%+v receiver=%+v", send, recv)
	}
}
