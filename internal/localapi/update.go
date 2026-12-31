package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"net/url"
	"strconv"
	"time"
)

type DesktopUpdateRequest struct {
	CurrentVersion string `json:"current_version"`
	PublicKey      string `json:"public_key"`
}

type DesktopUpdateSelection struct {
	Token    string          `json:"token"`
	Manifest json.RawMessage `json:"manifest"`
}

type DesktopUpdateStatus struct {
	AutoCheckUpdate    bool   `json:"auto_check_update"`
	AutoDownloadUpdate bool   `json:"auto_download_update"`
	AvailableVersion   string `json:"available_version,omitempty"`
}

type DesktopUpdatePreferences struct {
	AutoCheckUpdate    *bool  `json:"auto_check_update,omitempty"`
	AutoDownloadUpdate *bool  `json:"auto_download_update,omitempty"`
	SkipVersion        string `json:"skip_version,omitempty"`
}

func (c *Client) RegisterDesktopUpdate(ctx context.Context, req DesktopUpdateRequest) (out DesktopUpdateStatus, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/desktop/update/register", req, &out)
	return
}

func (c *Client) DesktopUpdateStatus(ctx context.Context) (out DesktopUpdateStatus, err error) {
	err = c.do(ctx, http.MethodGet, "/v1/desktop/update/status", nil, &out)
	return
}

func (c *Client) SetDesktopUpdatePreferences(ctx context.Context, req DesktopUpdatePreferences) (out DesktopUpdateStatus, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/desktop/update/preferences", req, &out)
	return
}

func (c *Client) DesktopUpdateCandidate(ctx context.Context, req DesktopUpdateRequest) (out DesktopUpdateSelection, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/desktop/update/candidate", req, &out)
	return
}

func (c *Client) CheckDesktopUpdate(ctx context.Context, req DesktopUpdateRequest) (out DesktopUpdateSelection, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/desktop/update/check", req, &out)
	return
}

// The signed total is already held by the client. Only report the current
// offset, and never include it on the final verified response.
const UpdateProgressHeader = "Unic-Update-Progress"

func WriteUpdateProgress(w http.ResponseWriter, received int64) {
	// The daemon holds the transfer slot during staging. A stalled client
	// must not block it, and this deadline must not cover the next read.
	controller := http.NewResponseController(w)
	if controller.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil {
		return
	}
	defer func() { _ = controller.SetWriteDeadline(time.Time{}) }()
	w.Header().Set(UpdateProgressHeader, strconv.FormatInt(received, 10))
	w.WriteHeader(http.StatusProcessing)
	w.Header().Del(UpdateProgressHeader)
}

// OpenDesktopUpdate streams the archive selected by a successful check.
func (c *Client) OpenDesktopUpdate(ctx context.Context, token string, progress func(int64)) (io.ReadCloser, error) {
	return c.openDesktopArtifact(ctx, "archive", token, progress)
}

// OpenDesktopDelta requests only the matching patch bound to this token.
func (c *Client) OpenDesktopDelta(ctx context.Context, token string, progress func(int64)) (io.ReadCloser, error) {
	return c.openDesktopArtifact(ctx, "delta", token, progress)
}

func (c *Client) openDesktopArtifact(ctx context.Context, kind, token string, progress func(int64)) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unic/v1/desktop/update/"+kind+"/"+url.PathEscape(token), http.NoBody)
	if err != nil {
		return nil, err
	}
	if progress != nil {
		req.Header.Set(UpdateProgressHeader, "bytes")
		trace := &httptrace.ClientTrace{Got1xxResponse: func(code int, h textproto.MIMEHeader) error {
			if code == http.StatusProcessing {
				if n, err := strconv.ParseInt(h.Get(UpdateProgressHeader), 10, 64); err == nil && n >= 0 {
					progress(n)
				}
			}
			return nil
		}}
		req = req.WithContext(httptrace.WithClientTrace(ctx, trace))
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, &Error{Message: "desktop update archive is unavailable"}
	}
	return resp.Body, nil
}
