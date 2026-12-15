package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/engine"
	engapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
)

type SubmitInput struct {
	HistoryID   string        `json:"history_id,omitempty"`
	Async       bool          `json:"async,omitempty"`
	LocalOnly   bool          `json:"local_only,omitempty"`
	SuppressCue bool          `json:"suppress_cue,omitempty"`
	RequestID   string        `json:"request_id"`
	Snapshot    clip.Snapshot `json:"snapshot"`
	// DeviceIDs limits the send to these paired devices; nil sends to all.
	DeviceIDs []string `json:"device_ids,omitempty"`
}

// MarshalJSON preserves the distinction between nil DeviceIDs (omitted, send to
// all paired devices) and a non-nil empty slice (explicit "device_ids": []).
func (in SubmitInput) MarshalJSON() ([]byte, error) {
	type wire struct {
		HistoryID   string        `json:"history_id,omitempty"`
		Async       bool          `json:"async,omitempty"`
		LocalOnly   bool          `json:"local_only,omitempty"`
		SuppressCue bool          `json:"suppress_cue,omitempty"`
		RequestID   string        `json:"request_id"`
		Snapshot    clip.Snapshot `json:"snapshot"`
		DeviceIDs   *[]string     `json:"device_ids,omitempty"`
	}
	w := wire{
		HistoryID:   in.HistoryID,
		Async:       in.Async,
		LocalOnly:   in.LocalOnly,
		SuppressCue: in.SuppressCue,
		RequestID:   in.RequestID,
		Snapshot:    in.Snapshot,
	}
	if in.DeviceIDs != nil {
		ids := in.DeviceIDs
		w.DeviceIDs = &ids
	}
	return json.Marshal(w)
}

type ActionInput struct {
	CancelOnContext bool   `json:"cancel_on_context,omitempty"`
	RequestID       string `json:"request_id"`
	Apply           bool   `json:"apply"`
}
type ActionOutput struct {
	Item       HistoryItem             `json:"item"`
	Submission engine.SubmissionResult `json:"submission"`
	Effect     *engapi.ActionEffect    `json:"effect,omitempty"`
	HostOpen   *HostOpenEffect         `json:"host_open,omitempty"`
	Applied    bool                    `json:"applied"`
	ApplyError *engine.Error           `json:"apply_error,omitempty"`
}
type OperationsFilter struct {
	Active    bool
	HistoryID string
}

type OperationsLister interface {
	Operations(context.Context, OperationsFilter) ([]engine.Operation, error)
}

type ReceiveDiscarder interface {
	DiscardReceive(context.Context, string) error
}

type HeadlessBackend interface {
	Submit(context.Context, SubmitInput) (engine.SubmissionResult, error)
	Submission(context.Context, string) (engine.SubmissionResult, error)
	Operation(context.Context, string) (engine.Operation, error)
	Received(context.Context) ([]engapi.ReceivedContent, error)
	ReceivedContent(context.Context, string, int) (HistoryContent, error)
	DismissReceived(context.Context, string) error
	Capabilities(context.Context) (engapi.Capabilities, error)
	ExecuteAction(context.Context, string, string, ActionInput) (ActionOutput, error)
}

func (c *Client) Operations(ctx context.Context, filter OperationsFilter) (out []engine.Operation, err error) {
	q := url.Values{}
	if filter.Active {
		q.Set("active", "true")
	}
	if filter.HistoryID != "" {
		q.Set("history_id", filter.HistoryID)
	}
	path := "/v1/operations"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	err = c.do(ctx, "GET", path, nil, &out)
	return
}

func (c *Client) DiscardReceive(ctx context.Context, id string) error {
	return c.do(ctx, "POST", "/v1/operations/"+url.PathEscape(id)+"/discard", nil, nil)
}

func (c *Client) Submit(ctx context.Context, v SubmitInput) (out engine.SubmissionResult, err error) {
	err = c.do(ctx, "POST", "/v1/submissions", v, &out)
	return
}
func (c *Client) Submission(ctx context.Context, id string) (out engine.SubmissionResult, err error) {
	err = c.do(ctx, "GET", "/v1/submissions/"+url.PathEscape(id), nil, &out)
	return
}
func (c *Client) Capabilities(ctx context.Context) (out engapi.Capabilities, err error) {
	err = c.do(ctx, "GET", "/v1/capabilities", nil, &out)
	return
}
func (c *Client) Received(ctx context.Context) (out []engapi.ReceivedContent, err error) {
	err = c.do(ctx, "GET", "/v1/received", nil, &out)
	return
}
func (c *Client) DismissReceived(ctx context.Context, id string) error {
	return c.do(ctx, "DELETE", "/v1/received/"+url.PathEscape(id), nil, nil)
}
func (c *Client) ExecuteAction(ctx context.Context, id, key string, in ActionInput) (out ActionOutput, err error) {
	err = c.do(ctx, "POST", "/v1/history/"+url.PathEscape(id)+"/actions/"+key, in, &out)
	return
}
func (c *Client) CopyReceivedContent(ctx context.Context, id string, part int, w io.Writer) error {
	return c.copyContent(ctx, "/v1/received/"+url.PathEscape(id)+"/content?part="+strconv.Itoa(part), w)
}
func (c *Client) copyContent(ctx context.Context, path string, w io.Writer) error {
	req, e := http.NewRequestWithContext(ctx, "GET", "http://unic"+path, nil)
	if e != nil {
		return e
	}
	resp, e := c.hc.Do(req)
	if e != nil {
		return e
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		var v errBody
		_ = json.NewDecoder(resp.Body).Decode(&v)
		return &Error{Message: v.Error, Reason: v.Reason}
	}
	_, e = io.Copy(w, resp.Body)
	return e
}

func (c *Client) CancelSubmission(ctx context.Context, id string) error {
	return c.do(ctx, "DELETE", "/v1/submissions/"+url.PathEscape(id), nil, nil)
}
func (c *Client) WaitSubmission(ctx context.Context, id string, progress func(string)) (engine.SubmissionResult, error) {
	for {
		out, err := c.Submission(ctx, id)
		if err != nil {
			return out, err
		}
		if progress != nil {
			progress(out.Stage)
		}
		if out.Phase == engapi.SubmissionFailed {
			return out, out.Error
		}
		if out.Phase == engapi.SubmissionCommitted {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
