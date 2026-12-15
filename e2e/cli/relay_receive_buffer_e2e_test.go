package e2e

import (
	"context"
	"encoding/json"
	"fmt"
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

	"github.com/rogpeppe/go-internal/testscript"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/nativeboard"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/relayserver"
)

// TestRelayReceiveBufferProcessesE2E runs the real unic CLI and two unicd
// processes against a local Relay. The fixture controls HTTP faults and Relay expiry.
func TestRelayReceiveBufferProcessesE2E(t *testing.T) {
	runRelayReceiveProcesses(t, "relay-receiver-restarts", relayReceiverRestartScript, false)
}

func TestRelayCrossRouteOrderingProcessesE2E(t *testing.T) {
	runRelayReceiveProcesses(t, "relay-cross-route-ordering", relayCrossRouteOrderingScript, false)
}

func TestRelayCrossRouteOrderingNativeClipboardE2E(t *testing.T) {
	if os.Getenv("UNIC_E2E_ISOLATED_SYSTEM_CLIPBOARD") != "1" {
		t.Skip("run only on an isolated desktop under UNIC_E2E_ISOLATED_SYSTEM_CLIPBOARD=1")
	}
	t.Setenv("UNIC_E2E_NAMED_PASTEBOARD", "")
	runRelayReceiveProcesses(t, "relay-cross-route-native-clipboard", relayCrossRouteOrderingScript, true)
}

func runRelayReceiveProcesses(t *testing.T, name, script string, nativeClipboard bool) {
	t.Helper()
	if os.Getenv("UNIC_E2E") == "" {
		t.Skip("set UNIC_E2E=1")
	}
	t.Setenv("UNIC_RELAY_URL", "")
	t.Setenv("UNIC_RELAY_ACCESS_KEY", "")
	var clockOffset atomic.Int64
	relay := relayserver.New(relayserver.Config{
		KeepaliveInterval: 50 * time.Millisecond,
		Now:               func() time.Time { return time.Now().Add(time.Duration(clockOffset.Load())) },
	})
	var receiverMailbox atomic.Value
	receiverMailbox.Store("")
	var failList, holdDownload, failAck atomic.Bool
	var queriesFailed, downloads, acks, streams atomic.Int32
	// Repeated attempts for one transfer must not satisfy the two-transfer check.
	var ackMu sync.Mutex
	unconfirmed := make(map[string]struct{})
	downloadGate := make(chan struct{})
	releaseDownload := sync.OnceFunc(func() { close(downloadGate) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isTransferRoot := strings.HasSuffix(r.URL.Path, "/transfers")
		if r.Method == http.MethodPost && isTransferRoot {
			receiverMailbox.Store(strings.TrimSuffix(r.URL.Path, "/transfers"))
		}
		mailbox := receiverMailbox.Load().(string)
		if mailbox != "" && strings.HasPrefix(r.URL.Path, mailbox+"/") {
			switch {
			case isTransferRoot && r.Method == http.MethodGet && failList.Swap(false):
				queriesFailed.Add(1)
				http.Error(w, "temporary mailbox query failure", http.StatusServiceUnavailable)
				return
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/ack"):
				acks.Add(1)
				fail := failAck.Load()
				ackMu.Lock()
				if fail {
					unconfirmed[r.URL.Path] = struct{}{}
				} else {
					delete(unconfirmed, r.URL.Path)
				}
				ackMu.Unlock()
				if fail {
					http.Error(w, "temporary consume confirmation failure", http.StatusServiceUnavailable)
					return
				}
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
				streams.Add(1)
			}
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/_s3/") {
			downloads.Add(1)
			if holdDownload.Load() {
				select {
				case <-downloadGate:
				case <-r.Context().Done():
					return
				}
			}
		}
		relay.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(relay.Close)
	t.Cleanup(releaseDownload)

	getCount := map[string]func() int{
		"unconfirmed": func() int {
			ackMu.Lock()
			defer ackMu.Unlock()
			return len(unconfirmed)
		},
		"pending":   relay.ActiveTransferCount,
		"downloads": func() int { return int(downloads.Load()) },
		"acks":      func() int { return int(acks.Load()) },
		"failed":    func() int { return int(queriesFailed.Load()) },
		"streams":   func() int { return int(streams.Load()) },
	}
	var observations []string
	var clipboardKind, clipboardFlag = "directory fixture", ""
	if nativeClipboard {
		clipboardKind = "isolated native system clipboard"
		clipboardFlag = "UNIC_E2E_ISOLATED_SYSTEM_CLIPBOARD=1 "
	}
	t.Cleanup(func() {
		receipt, err := json.MarshalIndent(struct {
			Passed       bool     `json:"passed"`
			Clipboard    string   `json:"clipboard"`
			Replay       string   `json:"replay"`
			Observations []string `json:"observations"`
		}{
			!t.Failed(),
			clipboardKind,
			fmt.Sprintf("%sUNIC_E2E=1 go test -race ./e2e/cli -run '^%s$' -count=1 -v -artifacts", clipboardFlag, t.Name()),
			observations,
		}, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "relay-receive-processes.json"), receipt, 0o600); err != nil {
			t.Error(err)
		}
	})

	cmds := commands()
	cmds["relay-board-enable"] = func(ts *testscript.TestScript, _ bool, args []string) {
		n := stateOf(ts).node(ts, args[0])
		if n.nativeClipboard {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			ts.Check(api.NewClient(n.sock).EnableDesktopClipboard(ctx))
		}
	}
	cmds["relay-board-wait"] = func(ts *testscript.TestScript, neg bool, args []string) {
		if !stateOf(ts).node(ts, args[0]).nativeClipboard {
			cmdBoardWait(ts, neg, args)
		} else {
			board, err := nativeboard.New()
			ts.Check(err)
			want := ts.ReadFile(args[2])
			deadline := time.Now().Add(12 * time.Second)
			for {
				snapshot, err := board.Read()
				if err == nil && len(snapshot.Parts) == 1 && snapshot.Parts[0].Format == clip.Text && string(snapshot.Parts[0].Data) == want {
					break
				}
				if time.Now().After(deadline) {
					ts.Fatalf("native clipboard did not contain the expected test marker")
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
		observations = append(observations, "clipboard="+ts.ReadFile(args[2]))
	}
	cmds["relay-faults"] = func(ts *testscript.TestScript, _ bool, args []string) {
		switch args[0] {
		case "first-list":
			failList.Store(true)
		case "hold-download":
			holdDownload.Store(true)
		case "release-download":
			releaseDownload()
		case "fail-ack":
			failAck.Store(true)
		case "allow-ack":
			failAck.Store(false)
		case "expire-backlog":
			clockOffset.Store(int64(relaycrypto.MaxTTL + time.Second))
		default:
			ts.Fatalf("unknown Relay fault %s", args[0])
		}
	}
	cmds["relay-count"] = func(ts *testscript.TestScript, _ bool, args []string) {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		read := getCount[args[0]]
		want, err := strconv.Atoi(args[1])
		ts.Check(err)
		atLeast := len(args) == 3 && args[2] == "at-least"
		for {
			got := read()
			if got == want || atLeast && got > want {
				observations = append(observations, fmt.Sprintf("%s=%d", args[0], got))
				return
			}
			select {
			case <-ctx.Done():
				ts.Fatalf("Relay %s = %d, want %d", args[0], got, want)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	cmds["relay-route"] = func(ts *testscript.TestScript, _ bool, args []string) {
		n := stateOf(ts).node(ts, args[0])
		client := api.NewClient(n.sock)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		wantConnected := args[1] == "online"
		for {
			st, err := client.Status(ctx)
			routeReady := err == nil && len(st.Peers) == 1 &&
				len(st.Peers[0].Bindings) > 0 && st.Peers[0].Bindings[0].RelayRouteReady
			if routeReady && st.Peers[0].Connected == wantConnected {
				return
			}
			select {
			case <-ctx.Done():
				ts.Fatalf("%s did not report the Relay route with connection state %s (route=%v, peers=%d)",
					args[0], args[1], routeReady, len(st.Peers))
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	cmds["relay-history"] = func(ts *testscript.TestScript, _ bool, args []string) {
		n := stateOf(ts).node(ts, args[0])
		client := api.NewClient(n.sock)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		want := args[1:]
		for {
			page, err := client.ListHistory(ctx, "", "")
			if err == nil && len(page.Items) == len(want) {
				got := make(map[string]bool, len(page.Items))
				for _, item := range page.Items {
					text, err := client.HistoryPreview(ctx, item)
					if err != nil {
						ts.Check(err)
					}
					got[text] = true
				}
				if len(got) == len(want) {
					match := true
					for _, text := range want {
						match = match && got[text]
					}
					if match {
						observations = append(observations, fmt.Sprintf("receiver_history=%d", len(want)))
						return
					}
				}
			}
			select {
			case <-ctx.Done():
				ts.Fatalf("history with %d exact Relay entries did not appear", len(want))
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	cmds["relay-superseded-receipt"] = func(ts *testscript.TestScript, _ bool, args []string) {
		n := stateOf(ts).node(ts, args[0])
		client := api.NewClient(n.sock)
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		seq, err := strconv.ParseUint(args[1], 10, 64)
		ts.Check(err)
		for {
			receipts, err := client.Received(ctx)
			if err == nil {
				for _, r := range receipts {
					if r.SendSeq == seq && r.DeliveryMode == engineapi.DeliveryCatchup &&
						r.AutoApplySuperseded && r.ApplyState == engineapi.ApplyAvailable && r.HistoryID != "" {
						observations = append(observations, fmt.Sprintf("catchup_sequence=%d; automatic_write_blocked=true; manual_apply=available", seq))
						return
					}
				}
			}
			select {
			case <-ctx.Done():
				ts.Fatalf("expected sequence %d to remain available as a superseded catch-up receipt", seq)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	f := filepath.Join(t.TempDir(), name+".txt")
	if err := os.WriteFile(f, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	testscript.Run(t, testscript.Params{
		Files:       []string{f},
		WorkdirRoot: shortTemp(t),
		Cmds:        cmds,
		Setup: func(env *testscript.Env) error {
			if nativeClipboard {
				env.Values["nativeClipboardNode"] = "beta"
			}
			if err := os.WriteFile(filepath.Join(env.WorkDir, "newest-text"), []byte("process-fast-p2p-C"), 0o600); err != nil {
				return err
			}
			for _, name := range []string{"alpha", "beta"} {
				dir := filepath.Join(env.WorkDir, name)
				if err := os.MkdirAll(dir, 0o700); err != nil {
					return err
				}
				cfg := fmt.Sprintf("device_name=%q\n[telemetry]\nenabled=false\n[sync.lan_direct]\nenabled=false\n[sync.relay]\nenabled=true\nurl=%q\n", name, server.URL)
				if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(cfg), 0o600); err != nil {
					return err
				}
			}
			return setup(env)
		},
	})
}

const relayReceiverRestartScript = `
node-start alpha
node-start beta
pair alpha beta
relay-route alpha online

# Queue an older entry and the first marker in one offline window.
node-stop beta TERM
node-stop alpha TERM
node-start alpha
relay-route alpha offline
u alpha send --to all --json process-older-skipped
stdout '"receipt_stage":"relay_stored"'
u alpha send --to all --json process-marker-one
stdout '"receipt_stage":"relay_stored"'
relay-count pending 2
node-stop alpha TERM

# A first mailbox failure must recover within the same WebSocket subscription.
# Kill the receiver while the newest transfer is blocked, before any consumption.
relay-faults first-list
relay-faults hold-download
node-start beta
relay-count failed 1
relay-count streams 1
relay-count downloads 1
sleep 200ms
relay-count downloads 1
relay-count streams 1
relay-count acks 0
relay-history beta
node-stop beta KILL
relay-count acks 0
relay-count pending 2
relay-faults release-download

# Automatic catch-up selects only the newest entry. Lose its consumption ACK.
relay-faults fail-ack
node-start beta
relay-history beta process-marker-one
relay-count unconfirmed 1
relay-count downloads 2
relay-count pending 2
node-stop beta KILL

# A second offline window makes the next marker eligible for automatic catch-up.
node-start alpha
relay-route alpha offline
u alpha send --to all --json process-marker-two
stdout '"receipt_stage":"relay_stored"'
relay-count pending 3
node-stop alpha TERM
node-start beta
relay-history beta process-marker-one process-marker-two
relay-count acks 2 at-least
relay-count unconfirmed 2
relay-count downloads 3
relay-count pending 3
node-stop beta KILL

# Both durable commits must retry their own ACK without another download.
relay-faults allow-ack
node-start beta
relay-count unconfirmed 0
relay-count pending 1
relay-history beta process-marker-one process-marker-two
relay-count downloads 3

# Advance only the Relay clock, after both ACKs have removed their transfers.
node-stop beta TERM
relay-faults expire-backlog
relay-count pending 0
`

const relayCrossRouteOrderingScript = `
node-start alpha
node-start beta
pair alpha beta
relay-route alpha online

# Commit the older transfer to the mailbox before the newer send exists.
node-stop beta TERM
node-stop alpha TERM
node-start alpha
relay-route alpha offline
u alpha send --to all --json process-slow-relay-A
stdout '"receipt_stage":"relay_stored"'
relay-count pending 1

# Keep the old transfer on Relay and restart the sender to exercise durable
# sequence allocation. Use the real desktop adapter with an isolated board.
relay-faults hold-download
node-stop alpha TERM
node-start alpha
node-start beta
relay-board-enable beta
relay-count downloads 1
relay-route alpha online
u alpha send --to all --json process-fast-p2p-C
stdout '"receipt_stage":"remote_received"'
stdout '"transport_route":"p2p"'
relay-board-wait beta text newest-text
relay-history beta process-fast-p2p-C

relay-faults release-download
relay-history beta process-fast-p2p-C process-slow-relay-A
relay-superseded-receipt beta 1
relay-count pending 0
relay-board-wait beta text newest-text
`
