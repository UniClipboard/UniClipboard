package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// TestClipboardObservationProcessesE2E drives the owner-only clipboard adapter
// RPC and real transport between two unicd processes with disposable profiles.
// The adapter provides synthetic native generations. The OS clipboard is idle.
func TestClipboardObservationProcessesE2E(t *testing.T) {
	if os.Getenv("UNIC_E2E") == "" {
		t.Skip("set UNIC_E2E=1")
	}
	t.Setenv("UNIC_RELAY_URL", "")
	t.Setenv("UNIC_RELAY_ACCESS_KEY", "")
	const replay = `TMPDIR=/private/tmp UNIC_E2E=1 go test -race ./e2e/cli -run '^TestClipboardObservationProcessesE2E$' -count=1 -v -artifacts`
	var observations []engine.Disposition
	t.Cleanup(func() {
		result := struct {
			Passed       bool                 `json:"passed"`
			Replay       string               `json:"replay"`
			Clipboard    string               `json:"clipboard"`
			Observations []engine.Disposition `json:"observations"`
		}{!t.Failed(), replay, "private adapter fixture", observations}
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "clipboard-observation.json"), append(data, '\n'), 0o600); err != nil {
			t.Error(err)
		}
	})

	cmds := commands()
	cmds["check-observations"] = func(ts *testscript.TestScript, _ bool, _ []string) {
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
		defer cancel()
		source := api.NewClient(stateOf(ts).node(ts, "alpha").sock)
		peer := api.NewClient(stateOf(ts).node(ts, "beta").sock)
		var session string
		ts.Check(source.AdapterCall(ctx, "", "register", api.AdapterRegistration{}, &session))
		call := func(method string, in, out any) {
			ts.Check(source.AdapterCall(ctx, session, method, in, out))
		}
		call("capabilities", engine.HostCapabilities{
			ReadFormats: []string{engine.MimeText}, WriteFormats: []string{engine.MimeText},
			Observe: engine.AbilityAvailable, Apply: engine.AbilityAvailable,
		}, nil)
		const epoch = "fixture-clipboard"
		observe := func(o engine.Observation, want engine.Disposition) engine.ObservationResult {
			var result engine.ObservationResult
			call("observe", o, &result)
			observations = append(observations, result.Disposition)
			if result.Disposition != want {
				ts.Fatalf("observation %d: got %q, want %q", o.Sequence, result.Disposition, want)
			}
			return result
		}
		textSnapshot := func(s string) clip.Snapshot {
			return clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte(s)}}}
		}
		importText := func(s string) engine.LeaseID {
			var content engine.ContentHandle
			call("import", api.AdapterImport{Snapshot: textSnapshot(s)}, &content)
			return content.LeaseID
		}
		waitFor := func(check func() bool) {
			for !check() {
				select {
				case <-ctx.Done():
					ts.Fatalf("timed out waiting for clipboard delivery")
				case <-time.After(20 * time.Millisecond):
				}
			}
		}
		peerHistory := func(want int) {
			waitFor(func() bool {
				page, err := peer.ListHistory(ctx, "", "")
				ts.Check(err)
				if len(page.Items) > want {
					ts.Fatalf("peer has %d history records, want %d", len(page.Items), want)
				}
				return len(page.Items) == want
			})
		}

		observe(engine.Observation{Epoch: epoch, Sequence: 1, Mode: engine.ObserveBaseline, CopyID: "empty"}, engine.DispBaseline)
		call("ready", nil, nil)
		copy := engine.Observation{Epoch: epoch, Sequence: 2, Mode: engine.ObserveChange, LeaseID: importText("fixture copied twice"), CopyID: "first"}
		first := observe(copy, engine.DispSubmitted)
		if replayed := observe(copy, engine.DispSubmitted); replayed != first {
			ts.Fatalf("observation retry changed its result")
		}
		copy.Sequence++
		observe(copy, engine.DispUnchanged)
		peerHistory(1)
		copy.Sequence++
		copy.CopyID = "second"
		second := observe(copy, engine.DispSubmitted)
		if second.HistoryID == "" || second.HistoryID == first.HistoryID || second.OperationID == first.OperationID {
			ts.Fatalf("distinct copy did not commit and dispatch independently")
		}
		peerHistory(2)
		call("release", copy.LeaseID, nil)

		const incoming = "fixture peer copy"
		send, err := peer.Submit(ctx, api.SubmitInput{RequestID: "fixture-peer-copy", Snapshot: textSnapshot(incoming)})
		ts.Check(err)
		if send.SyncDisposition != engine.SyncQueued {
			ts.Fatalf("peer did not queue its clipboard send")
		}
		var receipt engine.ReceivedContent
		waitFor(func() bool {
			received, err := source.Received(ctx)
			ts.Check(err)
			if len(received) == 1 {
				receipt = received[0]
			}
			return receipt.ReceiptID != ""
		})
		receiptSeen := time.Now()
		var ticket engine.ApplyTicket
		call("apply", engine.ApplyRequest{ReceiptID: receipt.ReceiptID, ExpectedEpoch: epoch, ExpectedSequence: 4}, &ticket)
		lease := importText(incoming)
		call("report", engine.ApplyResult{
			Token: ticket.Token, Outcome: engine.ApplyOutcomeApplied, BaselineLeaseID: lease,
			Epoch: epoch, Sequence: 5, CopyID: "applied",
		}, nil)
		call("release", ticket.LeaseID, nil)
		copy = engine.Observation{Epoch: epoch, Sequence: 6, Mode: engine.ObserveChange, LeaseID: lease}
		observe(copy, engine.DispUnchanged)
		copy.Sequence, copy.CopyID = 7, "applied"
		observe(copy, engine.DispUnchanged)

		call("apply-history", engine.ApplyHistoryRequest{HistoryID: second.HistoryID, ExpectedEpoch: epoch, ExpectedSequence: 7}, &ticket)
		call("report", engine.ApplyResult{Token: ticket.Token, Outcome: engine.ApplyOutcomeDeferred, ErrorCode: "conflict"}, nil)
		call("release", ticket.LeaseID, nil)
		copy.Sequence, copy.CopyID, copy.LocalOnly = 8, "", true
		kept := observe(copy, engine.DispLocalOnly)
		if kept.HistoryID == "" || kept.OperationID != "" {
			ts.Fatalf("ambiguous read-back did not stay local in history")
		}
		ops, err := source.Operations(ctx, api.OperationsFilter{})
		ts.Check(err)
		sends := 0
		for _, op := range ops {
			if op.Kind == engine.OperationSend {
				sends++
			}
		}
		if sends != 2 {
			ts.Fatalf("expected two send operations before the next genuine copy, got %d", sends)
		}

		// The same intentional copy is eligible again after the receipt window.
		time.Sleep(time.Until(receiptSeen.Add(3100 * time.Millisecond)))
		copy.Sequence, copy.CopyID, copy.LocalOnly = 9, "after-conflict", false
		observe(copy, engine.DispSubmitted)
		peerHistory(4)
		copy.Epoch, copy.Sequence, copy.Mode = "restarted-clipboard", 1, engine.ObserveBaseline
		observe(copy, engine.DispBaseline)
		call("release", lease, nil)
		call("close", nil, nil)
	}

	fixture := filepath.Join(t.TempDir(), "clipboard-observation.txt")
	if err := os.WriteFile(fixture, []byte("node-start alpha\nnode-start beta\npair alpha beta\ncheck-observations\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testscript.Run(t, testscript.Params{
		Files: []string{fixture}, WorkdirRoot: shortTemp(t), Cmds: cmds,
		Setup: func(env *testscript.Env) error {
			// Disable the server-side mock on alpha. The scenario injects its own
			// adapter observations and never requests native clipboard access.
			env.Values["nativeClipboardNode"] = "alpha"
			return setup(env)
		},
	})
}
