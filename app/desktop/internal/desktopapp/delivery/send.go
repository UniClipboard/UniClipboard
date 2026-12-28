package delivery

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/wire"
)

type send struct {
	request                     engineapi.RequestID
	cancel                      context.CancelFunc
	cancelling                  bool
	stage, retryItem, historyID string
}

func (s *Session) Sending() bool { return s.send != nil }

func (s *Session) Retrying(item string, visible engineapi.RequestID) bool {
	return s.send != nil && item != "" && s.send.retryItem == item && visible != s.send.request
}

// Capture explicit paired device IDs before the registry can change. Offline
// devices are eligible. An empty list must never fall back to a new submission.
func (s *Session) begin(peers []desktopmodel.Peer, id, target string) (api.SubmitInput, string, context.Context) {
	if s.Sending() || id == "" || target == "" || s.client == nil || s.ctx.Err() != nil {
		return api.SubmitInput{}, "", nil
	}
	var ids []string
	var name string
	for _, peer := range peers {
		if peer.ID == "" || peer.ID == "local" || (target != "all" && target != peer.ID) {
			continue
		}
		ids = append(ids, peer.ID)
		name = peer.Name
		if target != "all" {
			break
		}
	}
	if len(ids) == 0 {
		return api.SubmitInput{}, "", nil
	}
	if len(ids) > 1 {
		name = ""
	}
	in := api.SubmitInput{RequestID: wire.NewID(), HistoryID: id, DeviceIDs: ids, Async: true}
	ctx, cancel := context.WithCancel(s.ctx)
	s.send = &send{historyID: id, request: engineapi.RequestID(in.RequestID), cancel: cancel}
	return in, name, ctx
}

// A lost admission reply can be reconciled with the same request ID. Never
// retry the POST. Keep admission separate from the cancellable operation wait.
func submit(admission, wait context.Context, client *api.Client, in api.SubmitInput, progress func(string)) (out engine.SubmissionResult, admitted bool, err error) {
	out, err = client.Submit(admission, in)
	var rejected *api.Error
	if err != nil && admission.Err() == nil && !errors.As(err, &rejected) && !errors.Is(err, api.ErrNoDaemon) {
		out, err = client.Submission(admission, in.RequestID)
	}
	if err != nil {
		return out, false, err
	}
	if out.Phase == engineapi.SubmissionProcessing {
		out, err = client.WaitSubmission(wait, in.RequestID, progress)
	}
	return out, true, err
}

func result(out engine.SubmissionResult, err error) port.Result {
	switch {
	case err != nil || out.Error != nil || out.Phase == engineapi.SubmissionFailed || out.SyncDisposition == engineapi.SyncFailed:
		return port.Failed
	case out.SyncDisposition == engineapi.SyncDisabled:
		return port.Paused
	case out.SyncDisposition == engineapi.SyncQueued:
		return port.Queued
	default:
		return port.Unqueued
	}
}

// Send follows a main window request through the end of its operation.
func (s *Session) Send(peers []desktopmodel.Peer, id, target string, done func(port.Result)) {
	in, _, ctx := s.begin(peers, id, target)
	if ctx != nil {
		s.follow(ctx, in, done)
	}
}

// Retry the selected device. Preserve receipts for unmatched targets
// and keep following older operations that can still update those receipts.
func (s *Session) Retry(peers []desktopmodel.Peer, id, target, item string, stored []api.HistoryTargetSync, done func(port.Result)) {
	previous, ok := s.record(id, stored)
	if !ok || target == "" || target == "all" || !slices.ContainsFunc(previous.Targets, func(t engine.TargetStatus) bool {
		return port.ItemID(id, Target(t)) == item && port.RetryTarget(Target(t), false) == target
	}) {
		return
	}
	in, _, ctx := s.begin(peers, id, target)
	if ctx == nil {
		return
	}
	s.send.retryItem = item
	if s.retries == nil {
		s.retries = make(map[engineapi.RequestID]retry)
	}
	sources := slices.Clone(s.retries[previous.RequestID].sources)
	if previous.ID != "" {
		sources = append(sources, previous.ID)
	}
	s.retries[s.send.request] = retry{targets: slices.Clone(previous.Targets), sources: sources}
	s.follow(ctx, in, done)
}

func (s *Session) Cancel() {
	if a := s.send; a != nil && !a.cancelling {
		a.cancelling = true
		a.cancel()
	}
}

func (s *Session) follow(ctx context.Context, in api.SubmitInput, done func(port.Result)) {
	a, client, owner, post := s.send, s.client, s.ctx, s.post
	progress := func(stage string) {
		post(func() {
			if s.send == a && !a.cancelling {
				a.stage = stage
				if stage == "sending" {
					s.Request()
				}
			}
		})
	}
	go func() {
		defer a.cancel()
		out, admitted, err := submit(owner, ctx, client, in, progress)
		if err == nil && out.OperationID != "" {
			progress("sending")
			err = waitOperation(ctx, client, out.OperationID)
		}
		outcome := result(out, err)
		if ctx.Err() != nil {
			if admitted {
				stop, end := context.WithTimeout(context.Background(), 3*time.Second)
				_ = client.CancelSubmission(stop, in.RequestID)
				end()
			}
			outcome = port.Cancelled
		}
		post(func() {
			if s.send != a || owner.Err() != nil {
				return
			}
			s.send = nil
			s.Request()
			if r, ok := s.retries[a.request]; ok {
				// A retry can appear on the feed before its submit reply.
				if !r.seen && out.OperationID == "" && (out.Phase == engineapi.SubmissionFailed || out.Phase == engineapi.SubmissionCommitted) {
					delete(s.retries, a.request)
				} else {
					r.expiresAt = time.Now().Add(recentWindow)
					s.retries[a.request] = r
				}
			}
			done(outcome)
		})
	}()
}

func waitOperation(ctx context.Context, client *api.Client, id engineapi.OperationID) error {
	for {
		op, err := client.Operation(ctx, string(id))
		if err != nil || op.Done() {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// SendFromPanel hands off only after queue acceptance. Its owner can defer
// the completion while it determines whether the panel lost focus.
func (s *Session) SendFromPanel(peers []desktopmodel.Peer, id, target string, post func(context.Context, func()), done func(cuemodel.SendNotice, bool)) bool {
	in, name, ctx := s.begin(peers, id, target)
	if ctx == nil {
		return false
	}
	a, client := s.send, s.client
	go func() {
		call, cancel := context.WithTimeout(ctx, 15*time.Second)
		out, _, err := submit(call, call, client, in, nil)
		cancel()
		if ctx.Err() != nil {
			return
		}
		notice := cuemodel.SendNotice{
			OperationID: string(out.OperationID), RequestID: cmp.Or(string(out.RequestID), in.RequestID),
			TargetName: name, TargetCount: len(in.DeviceIDs),
		}
		post(ctx, func() {
			if s.send != a || ctx.Err() != nil {
				return
			}
			s.send = nil
			a.cancel()
			done(notice, result(out, err) == port.Queued)
		})
	}()
	return true
}

// OwnsSend reports whether this history row still owns the active request.
func (s *Session) OwnsSend(id string) bool {
	return s.send != nil && s.send.historyID == id
}

// DetachPanel discards a late completion without cancelling an accepted send.
func (s *Session) DetachPanel() {
	if s.send != nil {
		s.send.cancel()
		s.send = nil
	}
}
