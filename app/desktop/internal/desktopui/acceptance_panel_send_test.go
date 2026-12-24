package desktopui

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// A rejected POST has no service disposition.
const panelRejected engineapi.SyncDisposition = ""

// Failure inventory: repeat Enter resubmits, the panel sends a different row or
// peer, an unconfirmed send hides the panel, or Cue receives a missing, duplicate
// or mismatched operation. Hold only the panel's reply. The independent client
// can verify service admission while the panel still awaits confirmation.
type panelReply int

const (
	normalReply panelReply = iota
	lostReply
	changeFilter
)

func checkQuickPanelHistorySend(ctx context.Context, t *testing.T, client *api.Client, historyID, peerID string, want engineapi.SyncDisposition, mode panelReply) {
	t.Helper()
	panelClient := api.NewClient(client.Path)
	started := make(chan api.SubmitInput, 1)
	release := make(chan struct{})
	detached := make(chan struct{})
	var posts, lookups atomic.Int32
	var lookedUp atomic.Value
	panelClient.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return historySendTransport(func(r *http.Request) (*http.Response, error) {
			if mode == lostReply && r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/submissions/") {
				lookups.Add(1)
				lookedUp.Store(r.URL.Path)
			}
			if r.Method != http.MethodPost || r.URL.Path != "/v1/submissions" {
				return next.RoundTrip(r)
			}
			if posts.Add(1) != 1 {
				_ = r.Body.Close()
				return nil, errors.New("duplicate panel submission")
			}
			in, err := historySendInput(r)
			if err != nil {
				_ = r.Body.Close()
				return nil, err
			}
			var response *http.Response
			if want == panelRejected {
				_ = r.Body.Close()
				response = &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden", Body: http.NoBody}
			} else if response, err = next.RoundTrip(r); err != nil {
				return nil, err
			}
			started <- in
			select {
			case <-release:
				if mode == lostReply {
					// unicd has committed. Only the reply goes missing.
					_ = response.Body.Close()
					return nil, errors.New("simulated lost admission reply")
				}
				return response, nil
			case <-r.Context().Done():
				close(detached)
				_ = response.Body.Close()
				return nil, r.Context().Err()
			}
		})
	})

	p := fixtureLiveQuick(ctx, panelClient, "light")
	defer p.binding.Events.Close()
	var notices []cuemodel.SendNotice
	p.OnSendQueued = func(n cuemodel.SendNotice) { notices = append(notices, n) }
	view := ui.NewTesterWith(p.Draw, 380, 366, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	defer view.Close()
	var row int
	waitLiveService(ctx, t, "panel send row and peer", func() bool {
		view.Frame()
		row = slices.IndexFunc(p.binding.Browse.Rows, func(entry browse.Entry) bool { return entry.ID == historyID })
		return row >= 0 && len(p.binding.Devices.Peers()) == 1
	})
	p.SelectRow(row)
	peer := p.binding.Devices.Peers()[0]
	if !p.CanSendActive() || peer.ID != peerID {
		t.Fatal("panel did not load the paired device")
	}
	view.Key(panelCommandKey()|ui.Shift, ui.KeyD)
	width, height := p.SatelliteSize()
	menu := ui.NewTester(p.DrawSatellite, float32(width), float32(height))
	all, found := menu.AccessByRole(ui.RoleButton, p.binding.Browse.Tr("所有设备"))
	menu.Close()
	if !found || all.Disabled {
		t.Fatal("panel Send To did not open at All devices")
	}
	view.Key(0, ui.KeyEnter)
	var in api.SubmitInput
	select {
	case in = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("panel submission did not reach the reply barrier")
	}
	if in.RequestID == "" || !in.Async || in.LocalOnly || in.HistoryID != historyID || !slices.Equal(in.DeviceIDs, []string{peerID}) {
		t.Fatal("panel did not submit the original history ID and explicit paired target asynchronously")
	}
	view.Key(0, ui.KeyEnter)
	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result, err := client.WaitSubmission(lookupCtx, in.RequestID, nil)
	if want == panelRejected {
		if api.ReasonOf(err) != string(engineapi.CodeNotFound) {
			t.Fatal("the service recorded a rejected panel request")
		}
	} else if err != nil || result.Phase != engineapi.SubmissionCommitted || result.SyncDisposition != want ||
		string(result.RequestID) != in.RequestID || string(result.HistoryID) != historyID {
		t.Fatalf("panel submission did not commit the original row with disposition %s", want)
	}
	view.Advance(desktopkit.LazyLoadDelay + 10*time.Millisecond)
	if !p.ShowSendBusy() || !p.Visible() || len(notices) != 0 || posts.Load() != 1 {
		t.Fatal("pending panel send lost its busy state, closed, handed off to Cue, or submitted twice")
	}
	if want == engineapi.SyncQueued && mode == normalReply {
		captureLiveFrame(t, view, "panel-send-pending")
	}
	if mode == changeFilter {
		// A committed send can outlive the query that selected the row.
		// Its late reply cannot take over the next query or dismiss the panel.
		if err := view.Click("仅看已收藏"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if !p.binding.Browse.Search.Favorite {
			t.Fatal("panel did not apply Favorites")
		}
		select {
		case <-detached:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("the new filter did not detach the previous send")
		}
		view.Frame()
		if !p.Visible() || len(notices) != 0 || posts.Load() != 1 || p.binding.Delivery.Sending() {
			t.Fatal("a previous send affected the new query")
		}
		return
	}
	close(release)
	waitLiveService(ctx, t, "panel send reply", func() bool {
		view.Frame()
		return !p.ShowSendBusy()
	})
	view.Frame()
	if posts.Load() != 1 {
		t.Fatal("panel sent more than one submission for repeated Enter")
	}
	if mode == lostReply && (lookups.Load() != 1 || lookedUp.Load() != "/v1/submissions/"+in.RequestID) {
		t.Fatal("a lost committed reply must trigger one lookup by the same request ID")
	}
	if want != engineapi.SyncQueued {
		if _, alert := view.AccessByRole(ui.RoleAlert, ""); alert || !p.Visible() || len(notices) != 0 || !p.CanSendActive() {
			t.Fatal("an unqueued send must leave the panel ready without an alert or Cue handoff")
		}
		if want == engineapi.SyncDisabled {
			captureLiveFrame(t, view, "panel-send-disabled")
		}
		return
	}
	expected := cuemodel.SendNotice{OperationID: string(result.OperationID), RequestID: in.RequestID, TargetName: peer.Name, TargetCount: 1}
	if p.Visible() || expected.OperationID == "" || len(notices) != 1 || notices[0] != expected {
		t.Fatalf("queued panel send must hide and hand off the matching operation once (visible=%t, notices=%d)", p.Visible(), len(notices))
	}
}
