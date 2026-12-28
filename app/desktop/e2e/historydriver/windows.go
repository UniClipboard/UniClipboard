package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Use the same owner and queues as an installed window. Only worker and
// service notifications can advance this process. There is no frame clock.
type owner struct {
	port.Browser
	wake         chan struct{}
	fields       refresh.Set
	disconnected bool
}

func attach(b port.Browser) *owner {
	o := &owner{Browser: b, wake: make(chan struct{}, 1)}
	b.Events.Start(port.Observer{
		Wake: func() {
			select {
			case o.wake <- struct{}{}:
			default:
			}
		},
		Update:  func(m port.Metadata) { o.fields |= m.Fields },
		Recover: func() { o.disconnected = true },
	})
	return o
}

func (o *owner) wait(done func() bool) error {
	for !done() {
		select {
		case <-o.Context.Done():
			return errors.New("headless owner deadline exceeded")
		case <-o.wake:
			o.Events.Drain()
			if o.disconnected {
				return errors.New("headless subscription lost")
			}
			o.Events.Refresh()
		}
	}
	return nil
}

// A stale Quick Panel opener must see the authoritative version after a
// rejected write. A panel close must not cancel the main window page read.
func replayWindows(ctx context.Context, client *api.Client, calls *counter) error {
	main := attach(window.NewDesktop(ctx, client).Bind().Browser)
	defer main.Events.Close()
	before := calls.reads.Load()
	var pages []desktopmodel.HistoryPage
	browse := func(direction history.Direction) error {
		main.History.Browse(desktopmodel.HistoryCriteria{}, direction, collectPages(&pages))
		return main.wait(func() bool { return !main.History.Busy() })
	}
	if err := browse(history.Reconcile); err != nil {
		return err
	}
	if len(pages) != 1 || len(pages[0].Rows) != 50 || !main.History.HasMore() || main.fields&refresh.Config == 0 {
		return errors.New("headless main window missing page or preferences")
	}
	saved, err := client.Config(ctx)
	if err != nil || saved.Revision == "" || saved.Revision != main.Settings.View().Revision {
		return errors.New("headless settings unavailable")
	}
	current := saved.Revision
	saved.Revision = "expired-" + saved.Revision
	panel := attach(window.NewPanel(ctx, client, saved, history.Originals{}).Browser)
	defer panel.Events.Close()
	write, err := panel.Settings.Prepare(panel.Settings.DeviceName("stale opener"))
	if err != nil {
		return errors.New("stale opener failed before server admission")
	}
	finished := false
	var rejection error
	if !panel.Events.Enqueue(func(ctx context.Context) func() {
		apply := write.Save(ctx)
		return func() { rejection = apply(); finished = true }
	}, 10*time.Second) {
		write.Cancel()
		return errors.New("panel write not admitted")
	}
	if err := panel.wait(func() bool { return finished }); err != nil {
		return err
	}
	reply, ok := errors.AsType[*api.Error](rejection)
	snap := panel.Settings.View()
	if !ok || reply.Status != http.StatusConflict || snap.Revision != current || snap.Config.DeviceName != saved.Config.DeviceName || main.Settings.View().Revision != current {
		return errors.New("rejected write did not restore the saved version")
	}
	// A wake may already be posted to the owner while a close is handled.
	// Deliver it as the host would, after cancellation, without a fresh frame.
	delivered := false
	panel.Events.Post(func() { delivered = true })
	panel.Events.Close()
	panel.Events.Drain()
	if delivered {
		return errors.New("a closed panel ran an already queued callback")
	}
	if panel.Context.Err() == nil || main.Context.Err() != nil {
		return errors.New("panel and desktop lifetimes not isolated")
	}
	dir := main.History.Range(40, 49, 50)
	if dir != history.Older {
		return errors.New("headless viewport did not request the second page")
	}
	if err := browse(dir); err != nil {
		return err
	}
	if len(pages) != 2 || len(pages[1].Rows) <= 50 || pages[1].Problem != "" || pages[1].Selected != pages[0].Selected || calls.reads.Load()-before != 2 {
		return errors.New("headless owner repeated a read or lost page selection")
	}
	for i, row := range pages[0].Rows {
		if pages[1].Rows[i].ID != row.ID {
			return errors.New("paging changed the first window")
		}
	}
	return nil
}

type observedSend struct {
	http.RoundTripper
	count             atomic.Int32
	historyID, peerID string
}

func (s *observedSend) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost && r.URL.Path == "/v1/submissions" {
		if s.count.Add(1) != 1 || r.GetBody == nil {
			return nil, errors.New("unexpected submission")
		}
		body, err := r.GetBody()
		if err != nil {
			return nil, err
		}
		defer func() { _ = body.Close() }()
		var in api.SubmitInput
		if json.NewDecoder(body).Decode(&in) != nil || !in.Async || in.HistoryID != s.historyID || !slices.Equal(in.DeviceIDs, []string{s.peerID}) || in.RequestID == "" {
			return nil, errors.New("submission changed the selected history or target")
		}
	}
	return s.RoundTripper.RoundTrip(r)
}

// Run before enabling synchronization on two paired private services.
// No extra row, second submission or actual transfer is allowed.
func replaySend(ctx context.Context, client *api.Client) error {
	var request struct{ HistoryID, PeerID string }
	if json.NewDecoder(os.Stdin).Decode(&request) != nil || request.HistoryID == "" || request.PeerID == "" {
		return errors.New("missing paired fixture")
	}
	observed := observedSend{historyID: request.HistoryID, peerID: request.PeerID}
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper { observed.RoundTripper = next; return &observed })
	o := attach(window.NewDesktop(ctx, client).Bind().Browser)
	defer o.Events.Close()
	o.Events.Request(refresh.Devices | refresh.Config)
	o.Events.Refresh()
	if err := o.wait(func() bool { return o.fields&refresh.Devices != 0 && o.fields&refresh.Config != 0 }); err != nil {
		return err
	}
	peers := o.Devices.Peers()
	if len(peers) != 1 || peers[0].ID != request.PeerID || o.Settings.View().Config.Sync.Enabled {
		return errors.New("expected one approved peer and paused synchronization")
	}
	var replies []delivery.Result
	done := func(result delivery.Result) { replies = append(replies, result) }
	o.Delivery.Send(peers, request.HistoryID, request.PeerID, done)
	o.Delivery.Send(peers, request.HistoryID, request.PeerID, done)
	if err := o.wait(func() bool { return !o.Delivery.Sending() }); err != nil {
		return err
	}
	if observed.count.Load() != 1 || !slices.Equal(replies, []delivery.Result{delivery.Paused}) {
		return errors.New("headless send lost pause or admitted a duplicate")
	}
	return json.NewEncoder(os.Stdout).Encode(struct{ PausedSubmissions int32 }{observed.count.Load()})
}
