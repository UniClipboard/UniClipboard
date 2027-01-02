package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/engine"
	engapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
)

// AdapterRegistration identifies one local adapter process across reconnects.
// LaunchID is local-only metadata; it is never an analytics distinct_id.
type AdapterRegistration struct {
	LaunchID string `json:"launch_id,omitempty"`
}

// AdapterRequest is restricted to a single owner-only local socket session.
type AdapterRequest struct {
	Session string          `json:"session,omitempty"`
	Method  string          `json:"method"`
	Value   json.RawMessage `json:"value,omitempty"`
}
type AdapterReply struct {
	Value json.RawMessage `json:"value,omitempty"`
	Error *engine.Error   `json:"error,omitempty"`
}

// AdapterSubmit preserves the original submit message field names. A nil
// selection means broadcast. An explicit empty selection is invalid.
type AdapterSubmit struct {
	RequestID  engapi.RequestID
	LeaseID    engapi.LeaseID
	Origin     engapi.Origin
	BackendIDs []engapi.PluginID
	DeviceIDs  []engapi.DeviceID
}

// AdapterImport carries the optional clipboard image only on the private
// import route. Shared clipboard reads and command results omit it.
type AdapterImport struct {
	clip.Snapshot
	FileImagePNG []byte `json:"file_image_png,omitempty"`
}
type DesktopCommand struct {
	ID        string           `json:"id"`
	Kind      string           `json:"kind"`
	Snapshot  clip.Snapshot    `json:"snapshot,omitempty"`
	HistoryID engapi.HistoryID `json:"history_id,omitempty"`
	RequestID string           `json:"request_id,omitempty"`
	ContentID engapi.ContentID `json:"content_id,omitempty"`
	// Copy-image preparation can include a full decode. Never start the
	// native write after the service has stopped waiting for this command.
	DeadlineMs int64 `json:"deadline_ms,omitempty"`
}
type DesktopResult struct {
	ID       string                   `json:"id"`
	Snapshot clip.Snapshot            `json:"snapshot,omitempty"`
	Restore  engapi.RestoreSyncResult `json:"restore"`
	Sequence uint64                   `json:"sequence,omitempty"`
	Error    *engine.Error            `json:"error,omitempty"`
}

// ExternalClipboardObservation is the verified baseline of an API write.
type ExternalClipboardObservation struct {
	engapi.Observation
	ClientWriteID string `json:"client_write_id"`
}

func (c *Client) AdapterCall(ctx context.Context, session, method string, in, out any) error {
	value, err := json.Marshal(in)
	if err != nil {
		return err
	}
	var reply AdapterReply
	if err = c.do(ctx, http.MethodPost, "/v1/adapter", AdapterRequest{session, method, value}, &reply); err != nil {
		return err
	}
	if reply.Error != nil {
		return reply.Error
	}
	if out != nil {
		return json.Unmarshal(reply.Value, out)
	}
	return nil
}

// ClipboardApplication is the result used by the Quick Panel before paste.
type ClipboardApplication struct {
	Mark    string `json:"mark,omitempty"`
	Failure string `json:"failure,omitempty"`
}

type ClipboardApplicationRequest struct {
	ID        string `json:"id"`
	Plain     bool   `json:"plain"`
	LocalOnly bool   `json:"local_only,omitempty"`
}

const ReasonClipboardUnsupported = "clipboard_unsupported"

func (c *Client) EnableDesktopClipboard(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/desktop/clipboard/enable?auto_lan_review_v1=1", nil, nil)
}

// LocalClipboardDisplay is a session hint only. The daemon checks the
// same hint against its own environment and opens the native board.
func LocalClipboardDisplay() string {
	if runtime.GOOS != "linux" && runtime.GOOS != "freebsd" {
		return ""
	}
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_CLIENT") != "" || os.Getenv("SSH_TTY") != "" {
		return ""
	}
	wayland := strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY"))
	if wayland != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") {
		if runtime.GOOS != "linux" || wayland == "" {
			return ""
		}
		if !filepath.IsAbs(wayland) {
			dir := os.Getenv("XDG_RUNTIME_DIR")
			if !filepath.IsAbs(dir) {
				return ""
			}
			wayland = filepath.Join(dir, wayland)
		}
		return wayland
	}
	display := X11Display()
	number, local := strings.CutPrefix(display, ":")
	if !local {
		return ""
	}
	server, screen, hasScreen := strings.Cut(number, ".")
	if _, err := strconv.ParseUint(server, 10, 16); err != nil {
		return ""
	}
	if hasScreen {
		if _, err := strconv.ParseUint(screen, 10, 16); err != nil {
			return ""
		}
	}
	return display
}

// X11Display treats unix:N and :N as the same local X server.
func X11Display() string {
	display := os.Getenv("DISPLAY")
	if strings.HasPrefix(display, "unix:") {
		return strings.TrimPrefix(display, "unix")
	}
	return display
}

type AutoClipboardRequest struct {
	Instance string `json:"instance"`
	Display  string `json:"display"`
	X11      string `json:"x11"`
}

// DesktopClipboardEnabled reports the retained adapter even while it reconnects.
func (c *Client) DesktopClipboardEnabled(ctx context.Context, instance string) (enabled bool, err error) {
	err = c.do(ctx, http.MethodGet, "/v1/desktop/clipboard/enable/auto?instance="+url.QueryEscape(instance), nil, &enabled)
	return
}

// Use a distinct path so an older daemon cannot ignore the session check.
func (c *Client) EnableAutoClipboard(ctx context.Context, instance, display string) error {
	return c.do(ctx, http.MethodPost, "/v1/desktop/clipboard/enable/auto", AutoClipboardRequest{
		Instance: instance, Display: display, X11: X11Display(),
	}, nil)
}

func (c *Client) ApplyDesktopClipboard(ctx context.Context, id string, plain bool) (out ClipboardApplication, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/desktop/clipboard/apply", ClipboardApplicationRequest{ID: id, Plain: plain}, &out)
	return
}

func (c *Client) ApplyDesktopClipboardLocalOnly(ctx context.Context, id string, plain bool) (out ClipboardApplication, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/desktop/clipboard/apply", ClipboardApplicationRequest{ID: id, Plain: plain, LocalOnly: true}, &out)
	return
}

func (c *Client) MatchDesktopClipboard(ctx context.Context, mark string) (out bool, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/desktop/clipboard/match", mark, &out)
	return
}

// EnableDesktopNotifications reports whether unicd owns system pair notifications.
func (c *Client) EnableDesktopNotifications(ctx context.Context) (enabled bool, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/desktop/notifications/enable", nil, &enabled)
	return
}

// DisableDesktopNotifications releases daemon-owned pair notifications when a
// Desktop tray process takes over native notification delivery.
func (c *Client) DisableDesktopNotifications(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/desktop/notifications/disable", nil, nil)
}
