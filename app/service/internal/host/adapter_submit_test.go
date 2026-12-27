package host

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/service/internal/server"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

// Hold the ready reply after the service takes its receipt snapshot.
// The event subscription is live, but the reconciliation ticker has not started.
type adapterReadyBarrier struct {
	*Node
	snapshot chan struct{}
	release  chan struct{}
}

func (b *adapterReadyBarrier) AdapterCall(ctx context.Context, in api.AdapterRequest) api.AdapterReply {
	reply := b.Node.AdapterCall(ctx, in)
	if in.Method == "ready" && reply.Error == nil {
		select {
		case b.snapshot <- struct{}{}:
			select {
			case <-b.release:
			case <-ctx.Done():
			}
		case <-b.release:
		case <-ctx.Done():
		}
	}
	return reply
}

func TestAdapterSubmitSocket(t *testing.T) {
	ctx := t.Context()
	n, _, _, cleanup := openPanelTestNode(t, servicelifecycle.ModeStandalone, nil, true)
	defer cleanup()
	sock := filepath.Join(t.TempDir(), "a.sock")
	ln, err := server.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	barrier := &adapterReadyBarrier{n, make(chan struct{}), make(chan struct{})}
	srv := &http.Server{Handler: server.Handler(barrier, n.cfg)}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	client := api.NewClient(sock)
	var session string
	if err := client.AdapterCall(ctx, "", "register", nil, &session); err != nil {
		t.Fatal(err)
	}
	remote := &clipboardintegration.Remote{Client: client, Session: session}
	if err := client.AdapterCall(ctx, session, "capabilities", engineapi.HostCapabilities{Observe: engineapi.AbilityAvailable, ReadFormats: []string{engine.MimeText}}, nil); err != nil {
		t.Fatal(err)
	}
	var h engineapi.ContentHandle
	if err := client.AdapterCall(ctx, session, "import", api.AdapterImport{Snapshot: text("adapter fixture")}, &h); err != nil {
		t.Fatal(err)
	}
	foreign, err := n.e.RetainContent(ctx, h.Content.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = n.e.ReleaseContent(ctx, foreign.LeaseID) }()

	// Exercise the original wire fields independently of the Go request type.
	req := map[string]any{"RequestID": "adapter-send", "LeaseID": h.LeaseID, "Origin": "explicit"}
	submit := func(want engineapi.Code) engineapi.OperationID {
		t.Helper()
		var id engineapi.OperationID
		err := client.AdapterCall(ctx, session, "submit", req, &id)
		if want == "" {
			if err != nil || id == "" {
				t.Fatalf("queued operation missing: %v", err)
			}
		} else if e, ok := errors.AsType[*engine.Error](err); !ok || e.Code != want || id != "" {
			t.Fatalf("want %s without operation, got %v", want, err)
		}
		return id
	}
	for _, tc := range []struct {
		key   string
		value any
		code  engineapi.Code
	}{
		{"Origin", "clipboard", engineapi.CodeInvalidArgument},
		{"LeaseID", foreign.LeaseID, engineapi.CodeResourceExpired},
		{"BackendIDs", []string{}, engineapi.CodeInvalidArgument},
		{"DeviceIDs", []string{}, engineapi.CodeInvalidArgument},
	} {
		old := req[tc.key]
		req[tc.key] = tc.value
		submit(tc.code)
		req[tc.key] = old
	}
	if page, err := n.ListHistory(ctx, api.HistoryQuery{Limit: 10}); err != nil || len(page.Items) != 0 {
		t.Fatalf("invalid submission changed history: %v", err)
	}
	submit(engineapi.CodeNoTargets)
	submit(engineapi.CodeNoTargets)
	receipt, err := n.e.GetSubmission(ctx, "adapter-send")
	if err != nil || receipt.HistoryID == "" || receipt.SyncDisposition != engineapi.SyncNoTargets {
		t.Fatalf("missing local receipt: %v", err)
	}
	if page, err := n.ListHistory(ctx, api.HistoryQuery{Limit: 10}); err != nil || len(page.Items) != 1 || page.Items[0].ID != string(receipt.HistoryID) {
		t.Fatalf("replay changed history: %v", err)
	}
	sent := 0
	board := &fakeBoard{}
	cb := clipboardintegration.New(remote, board, 0, func(event api.Event) {
		if event.Kind == "sent" {
			sent++
		}
	})
	if err := cb.Send(ctx, text("local copy")); err != nil || sent != 0 {
		t.Fatalf("local copy: sent=%d err=%v", sent, err)
	}
	n.adapter.mu.Lock()
	baseline := n.adapter.baseline && n.adapter.lastEngineSeq == 1 && n.adapter.lastObservedContent != ""
	n.adapter.mu.Unlock()
	if !baseline || board.writes() != 1 {
		t.Fatal("copy did not establish the read-back baseline with one write")
	}
	st, err := n.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	peer := newHost(t, false)
	pair(t, &host{n: n, id: st.ID}, peer)
	req["RequestID"] = "adapter-queued"
	req["DeviceIDs"] = []string{peer.id}
	id := submit("")
	if submit("") != id {
		t.Fatal("replay changed operation")
	}
	eventually(t, "adapter submission received", func() bool { return got(peer) == "adapter fixture" })
	if err := cb.Send(ctx, text("remote copy")); err != nil || sent != 1 {
		t.Fatalf("queued copy: sent=%d err=%v", sent, err)
	}
	eventually(t, "clipboard copy received", func() bool { return got(peer) == "remote copy" })

	// Queue a real receipt between the baseline snapshot and its reply.
	if err := client.AdapterCall(ctx, session, "close", nil, nil); err != nil {
		t.Fatal(err)
	}
	run, cancel := context.WithCancel(ctx)
	ready, done := make(chan struct{}), make(chan struct{})
	receiver := &fakeBoard{}
	tracked := clipboardintegration.NewTrackedBoard(receiver)
	go func() {
		defer close(done)
		_ = clipboardintegration.RunRemoteReady(run, client, tracked, ready, n, nil, false)
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-barrier.snapshot:
	case <-time.After(5 * time.Second):
		t.Fatal("adapter did not reconnect")
	}
	incoming := text("reverse delivery")
	if _, err := peer.n.Submit(ctx, api.SubmitInput{RequestID: "adapter-reverse", Snapshot: incoming}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "reverse transfer received", func() bool {
		receipts, err := n.e.ListReceived(ctx)
		return err == nil && len(receipts) == 1
	})
	// Start before the first possible tick, excluding setup and peer transfer.
	started := time.Now()
	close(barrier.release)
	select {
	case <-ready:
	case <-time.After(400 * time.Millisecond):
		t.Fatal("adapter did not acknowledge readiness")
	}
	eventually(t, "new receipt applied", func() bool { return receiver.writes() > 0 })
	if latency := time.Since(started); latency >= 400*time.Millisecond {
		t.Fatalf("adapter missed receipt notification, first write after %s", latency)
	} else {
		t.Logf("adapter ready reply through first write: %s", latency)
	}
	time.Sleep(450 * time.Millisecond)
	back, err := receiver.Read()
	if err != nil || back.Hash() != incoming.Hash() || receiver.writes() != 1 {
		t.Fatal("unexpected clipboard content or duplicate write")
	}
	if receipts, err := n.e.ListReceived(ctx); err != nil || len(receipts) != 0 {
		t.Fatal("applied receipt was not dismissed")
	}
}
