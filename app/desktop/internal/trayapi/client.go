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
