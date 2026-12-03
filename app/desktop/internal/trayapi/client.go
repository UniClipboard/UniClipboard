// Package trayapi implements local service lifecycle and host setup requests
// without depending on Engine or the application configuration.
package trayapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

// ErrNoDaemon means nothing listens on the socket.
var ErrNoDaemon = errors.New("the unic service is not running")

type errorBody struct {
	Error  string `json:"error"`
	Reason string `json:"reason,omitempty"`
}

type responseError struct {
	message string
	reason  string
}

func (e *responseError) Error() string { return e.message }

// ReasonOf returns the reason in a daemon error reply, or an empty string.
func ReasonOf(err error) string {
	var reply *responseError
	if errors.As(err, &reply) {
		return reply.reason
	}
	return ""
}

type Client struct {
	socket string
}

func NewClient(socket string) *Client {
	return &Client{socket: socket}
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://unic"+path, body)
	if err != nil {
		return err
	}
	var dial net.Dialer
	conn, err := dial.DialContext(ctx, "unix", c.socket)
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return ErrNoDaemon
		}
		return err
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return err
		}
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	// The service speaks HTTP over one local socket. Use the standard HTTP
	// parser with one request per connection and an explicit close.
	req.Close = true
	if err := req.Write(conn); err != nil {
		return err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(); _ = resp.Body.Close() }()
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		var e errorBody
		_ = decoder.Decode(&e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return &responseError{message: e.Error, reason: e.Reason}
	}
	if out != nil {
		return decoder.Decode(out)
	}
	return nil
}

func (c *Client) Service(ctx context.Context) (v servicelifecycle.Instance, err error) {
	err = c.do(ctx, http.MethodGet, "/v1/service", nil, &v)
	return
}

func (c *Client) StopService(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/v1/service/stop", map[string]string{"id": id}, nil)
}

const ReasonClipboardUnsupported = "clipboard_unsupported"

func (c *Client) EnableDesktopClipboard(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/desktop/clipboard/enable", nil, nil)
}

func (c *Client) EnableDesktopNotifications(ctx context.Context) (enabled bool, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/desktop/notifications/enable", nil, &enabled)
	return
}

func (c *Client) DisableDesktopNotifications(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/desktop/notifications/disable", nil, nil)
}

// CueTriggerResult is the minimal response returned by POST /v1/cue/trigger.
type CueTriggerResult struct {
	Triggered bool `json:"triggered"`
	Result    *struct {
		Effect *struct {
			Kind   string `json:"kind"`
			Target string `json:"target,omitempty"`
			Value  string `json:"value,omitempty"`
		} `json:"effect,omitempty"`
	} `json:"result,omitempty"`
}

// TriggerCue atomically consumes the active Cue slot and returns any host-intent effect.
func (c *Client) TriggerCue(ctx context.Context, cueID, requestID string) (out CueTriggerResult, err error) {
	body := map[string]string{"request_id": requestID}
	if cueID != "" {
		body["cue_id"] = cueID
	}
	err = c.do(ctx, http.MethodPost, "/v1/cue/trigger", body, &out)
	return
}

// SubscribeEvents reads content-free SSE events from GET /v1/events until ctx ends or the stream closes.
func (c *Client) SubscribeEvents(ctx context.Context, onEvent func(kind, info string)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unic/v1/events", nil)
	if err != nil {
		return err
	}
	var dial net.Dialer
	conn, err := dial.DialContext(ctx, "unix", c.socket)
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return ErrNoDaemon
		}
		return err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := req.Write(conn); err != nil {
		return err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return &responseError{message: resp.Status}
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 64<<10)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "" {
			continue
		}
		var ev struct {
			Kind string `json:"kind"`
			Info string `json:"info"`
		}
		if json.Unmarshal([]byte(raw), &ev) == nil && ev.Kind != "" {
			onEvent(ev.Kind, ev.Info)
		}
	}
	return scanner.Err()
}
