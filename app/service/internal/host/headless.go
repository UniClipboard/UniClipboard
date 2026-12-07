package host

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const activeOperationRecentWindow = 10 * time.Second

func (n *Node) Submission(ctx context.Context, id string) (engine.SubmissionResult, error) {
	n.submissions.mu.Lock()
	r := n.submissions.entries[id]
	if r != nil {
		select {
		case <-r.done:
			out := r.out
			n.submissions.mu.Unlock()
			return out, nil
		default:
			n.submissions.mu.Unlock()
			if out, err := n.e.GetSubmission(ctx, engine.RequestID(id)); err == nil {
				return out, nil
			}
			return engine.SubmissionResult{RequestID: engine.RequestID(id), Phase: engine.SubmissionProcessing}, nil
		}
	}
	n.submissions.mu.Unlock()
	v, e := n.e.GetSubmission(ctx, engine.RequestID(id))
	return v, apiErr0(e)
}
func (n *Node) Operation(ctx context.Context, id string) (engine.Operation, error) {
	v, e := n.e.GetOperation(ctx, engine.OperationID(id))
	return v, apiErr0(e)
}

func (n *Node) Operations(ctx context.Context, filter api.OperationsFilter) ([]engine.Operation, error) {
	all, e := n.e.ListOperations(ctx)
	if e != nil {
		return nil, apiErr0(e)
	}
	now := time.Now()
	out := make([]engine.Operation, 0, len(all))
	for _, op := range all {
		if filter.HistoryID != "" && string(op.HistoryID) != filter.HistoryID {
			continue
		}
		if filter.Active {
			switch op.Kind {
			case engine.OperationSend:
				if op.Done() && now.Sub(time.UnixMilli(op.UpdatedAtMs)) > activeOperationRecentWindow {
					continue
				}
			case engine.OperationReceive:
				if op.Done() {
					continue
				}
			default:
				continue
			}
		}
		out = append(out, op)
	}
	return out, nil
}
func (n *Node) DiscardReceive(ctx context.Context, id string) error {
	return apiErr0(n.e.DiscardReceive(ctx, engine.OperationID(id)))
}
func (n *Node) Capabilities(ctx context.Context) (engine.Capabilities, error) {
	v, e := n.e.GetCapabilities(ctx)
	return v, apiErr0(e)
}
func (n *Node) Received(ctx context.Context) ([]engine.ReceivedContent, error) {
	v, e := n.e.ListReceived(ctx)
	if v == nil {
		v = []engine.ReceivedContent{}
	}
	return v, apiErr0(e)
}
func (n *Node) DismissReceived(ctx context.Context, id string) error {
	return apiErr0(n.e.DismissReceived(ctx, engine.ReceiptID(id)))
}
func (n *Node) ReceivedContent(ctx context.Context, id string, part int) (api.HistoryContent, error) {
	rs, e := n.e.ListReceived(ctx)
	if e != nil {
		return api.HistoryContent{}, apiErr(e, false)
	}
	for _, r := range rs {
		if string(r.ReceiptID) != id {
			continue
		}
		if part < 0 || part >= len(r.Content.Parts) {
			return api.HistoryContent{}, &api.Error{Status: 404, Reason: "not_found", Message: "no such part"}
		}
		h, e := n.e.RetainContent(ctx, r.Content.ID)
		if e != nil {
			return api.HistoryContent{}, apiErr(e, false)
		}
		release := func() { _ = n.e.ReleaseContent(context.Background(), h.LeaseID) }
		p := h.Content.Parts[part]
		reader, e := n.e.ReadContent(ctx, h.LeaseID, p.ID)
		if e != nil {
			release()
			return api.HistoryContent{}, apiErr(e, false)
		}
		return api.HistoryContent{MIME: p.MIME, Name: p.Name, Size: p.Size, ReadCloser: releasing{reader, release}}, nil
	}
	return api.HistoryContent{}, &api.Error{Status: 404, Reason: "not_found", Message: "receipt expired or absent"}
}
func (n *Node) ExecuteAction(ctx context.Context, id, key string, in api.ActionInput) (out api.ActionOutput, err error) {
	if strings.HasPrefix(key, HostOpenPrefix) {
		return n.executeHostQuickOpen(ctx, id, key)
	}
	if in.RequestID == "" {
		in.RequestID = randomID()
	}
	if in.Apply {
		if err := n.checkActionApply(ctx); err != nil {
			return out, err
		}
	}
	r, e := n.e.RunAction(ctx, engine.RunActionRequest{RequestID: engine.RequestID(in.RequestID), Key: key, HistoryID: engine.HistoryID(id), CancelOnContext: in.CancelOnContext})
	if e != nil {
		return out, apiErr(e, false)
	}
	out.Submission = r.SubmissionResult
	out.Effect = r.Effect
	if r.HistoryID == "" {
		return out, nil
	}
	out.Item, e = n.GetHistory(ctx, string(r.HistoryID))
	if e != nil {
		return out, e
	}
	if in.Apply {
		e = n.clip.UseHistory(ctx, r.HistoryID)
		if e == nil {
			out.Applied = true
		} else {
			var ee *engine.Error
			if errors.As(e, &ee) {
				out.ApplyError = ee
			} else {
				out.ApplyError = adapterError(engine.CodeUnavailable)
			}
		}
	}
	return out, nil
}

func (n *Node) checkActionApply(ctx context.Context) error {
	caps, err := n.e.GetCapabilities(ctx)
	if err != nil {
		return apiErr(err, false)
	}
	switch caps.Host.Apply {
	case engine.AbilityAvailable:
		return nil
	case engine.AbilityPermissionRequired:
		return apiErr(adapterError(engine.CodePermissionDenied), false)
	case engine.AbilityUnsupported:
		return apiErr(adapterError(engine.CodeUnsupported), false)
	default:
		return apiErr(adapterError(engine.CodeUnavailable), false)
	}
}

func (n *Node) checkPlainTextHistory(ctx context.Context, source engine.HistoryID) error {
	item, err := n.e.GetItem(ctx, source)
	if err != nil {
		return apiErr(err, false)
	}
	for _, part := range item.Parts {
		if part.MIME == clip.Text {
			return nil
		}
	}
	return &api.Error{Status: 400, Reason: "plain", Message: "history item has no plain-text representation"}
}

// UseHistoryLocal applies a stored history item to the daemon clipboard
// without triggering restore-sync.
func (n *Node) UseHistoryLocal(ctx context.Context, id string) error {
	if err := n.checkActionApply(ctx); err != nil {
		return err
	}
	if err := n.clip.UseHistory(ctx, engine.HistoryID(id)); err != nil {
		return clipboardintegration.ErrClipboard
	}
	return nil
}

// ApplyPlainTextHistory runs the tracked daemon clipboard's plain-paste command.
func (n *Node) ApplyPlainTextHistory(ctx context.Context, request, source string) error {
	if err := n.checkPlainTextHistory(ctx, engine.HistoryID(source)); err != nil {
		return err
	}
	if err := n.checkActionApply(ctx); err != nil {
		return err
	}
	result, err := n.e.PreparePlainTextHistory(ctx, engine.RequestID(request), engine.HistoryID(source))
	if err != nil {
		return apiErr(err, false)
	}
	if err := n.clip.UseHistory(ctx, result); err != nil {
		return clipboardintegration.ErrClipboard
	}
	return nil
}
