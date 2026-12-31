package reports

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/downloadproxy"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

const endpoint = "https://reports.uniclipboard.app/v1/reports"
const lifetime = 7 * 24 * time.Hour
const maxClockLead = 5 * time.Minute

var (
	ErrStorage     = errors.New("private report state unavailable")
	ErrProxy       = errors.New("network proxy settings unavailable")
	ErrDenied      = errors.New("report access denied")
	ErrUnconfirmed = errors.New("unconfirmed report")
	ErrMissing     = errors.New("receipt unavailable")
	ErrRejected    = errors.New("report rejected")
	ErrExpired     = errors.New("preview expired")
	ErrLimited     = errors.New("try again later")
	idPattern      = regexp.MustCompile(`^UR(-[0-9A-HJKMNP-TV-Z]{4}){4}$`)
)

type Client struct {
	profile   string
	transport http.RoundTripper
	lookup    chan struct{}
	mu        sync.Mutex
}

func New(profile string, transport http.RoundTripper) *Client {
	return &Client{profile: profile, transport: transport, lookup: make(chan struct{}, 1)}
}

// Read the saved profile for every request, including after a startup
// failure when unicd is unavailable. Never assume auto on a read error.
func (c *Client) openTransport() (http.RoundTripper, func(), error) {
	if c.transport != nil {
		return c.transport, func() {}, nil
	}
	raw, err := os.ReadFile(filepath.Join(c.profile, "config.toml"))
	if err != nil {
		return nil, nil, err
	}
	cfg, err := config.Parse(raw)
	if err != nil {
		return nil, nil, err
	}
	value := cfg.Desktop.DownloadProxy
	transport, closeIdle, err := downloadproxy.Open(value)
	if err != nil || (value != "" && value != downloadproxy.Automatic) {
		return transport, closeIdle, err
	}
	tr, ok := transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		return transport, closeIdle, nil
	}
	if tr == http.DefaultTransport {
		tr = tr.Clone()
		closeIdle = tr.CloseIdleConnections
	}
	selectProxy := tr.Proxy
	tr.Proxy = func(req *http.Request) (*url.URL, error) {
		return lookupProxy(req, selectProxy, c.lookup)
	}
	return tr, closeIdle, nil
}

// WinHTTP PAC discovery is synchronous. Allow at most one outstanding
// lookup per client, and never give it a report body or an owner key.
func lookupProxy(req *http.Request, resolve func(*http.Request) (*url.URL, error), slot chan struct{}) (*url.URL, error) {
	ctx := req.Context()
	select {
	case slot <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-slot
			return nil, err
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	origin := &http.Request{URL: &url.URL{Scheme: req.URL.Scheme, Host: req.URL.Host}}
	type result struct {
		proxy *url.URL
		err   error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-slot }()
		proxy, err := resolve(origin)
		done <- result{proxy, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-done:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return r.proxy, r.err
	}
}

type Receipt struct {
	ID       string    `json:"reportId"`
	Received time.Time `json:"receivedAt"`
	Expires  time.Time `json:"expiresAt"`
}

// Retry-After is scoped to one operation. Receipt lookup and withdrawal
// have separate admission budgets at the service.
type delays struct{ Upload, Check, Delete time.Time }

func (d *delays) forMethod(method string) *time.Time {
	switch method {
	case http.MethodPost:
		return &d.Upload
	case http.MethodDelete:
		return &d.Delete
	default:
		return &d.Check
	}
}

type Record struct {
	Receipt
	Deleting  bool
	CreatedAt time.Time
	key       string
	waits     delays
	frozen    *Preview
	canRetry  bool
}

func (r Record) Pending() bool { return r.key != "" && r.ID == "" && !r.Deleting }
func (r Record) CanRetry() bool {
	return r.Pending() && r.canRetry && r.frozen != nil && time.Now().Unix() < r.CreatedAt.Unix()+900
}

func (c *Client) Upload(ctx context.Context, p *Preview) (Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p == nil || p.Expired() {
		return Record{}, ErrExpired
	}
	var nonce [32]byte
	rand.Read(nonce[:])
	// Keep local ordering precision. Only whole seconds belong on the wire.
	created := time.Now().UTC()
	r := Record{CreatedAt: created, key: strconv.FormatInt(created.Unix(), 10) + "." + hex.EncodeToString(nonce[:]), frozen: p}
	if ctx.Err() != nil || c.save(r) != nil {
		return Record{}, ErrStorage
	}
	return c.send(ctx, r, p)
}

func (c *Client) send(ctx context.Context, r Record, p *Preview) (Record, error) {
	err := c.request(ctx, &r, http.MethodPost, p.body)
	if errors.Is(err, ErrRejected) {
		// An earlier upload could still commit after a retry was rejected.
		if r.frozen == nil {
			return r, ErrUnconfirmed
		}
		if c.forget(r) != nil {
			return r, ErrStorage
		}
		return Record{}, err
	}
	return c.finish(r, err)
}

func (c *Client) Retry(ctx context.Context, r Record) (Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(r.waits.Upload) {
		return r, ErrLimited
	}
	if !r.CanRetry() {
		r.frozen = nil
		r.canRetry = false
		return r, ErrExpired
	}
	retry := r
	retry.frozen = nil
	retry.canRetry = false
	result, err := c.send(ctx, retry, r.frozen)
	if errors.Is(err, ErrProxy) {
		// Local proxy validation failed before dispatch. Keep the original retry.
		return r, err
	}
	return result, err
}

func (c *Client) Check(ctx context.Context, r Record) (Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !r.Pending() {
		return r, ErrMissing
	}
	r.canRetry = false
	err := c.request(ctx, &r, http.MethodGet, nil)
	r.canRetry = errors.Is(err, ErrMissing)
	return c.finish(r, err)
}

func (c *Client) finish(r Record, err error) (Record, error) {
	if err == nil {
		r.frozen = nil
		if c.save(r) != nil {
			return r, ErrStorage
		}
	} else if errors.Is(err, ErrLimited) && c.save(r) != nil {
		return r, ErrStorage
	}
	return r, err
}

func (c *Client) Delete(ctx context.Context, r Record) (Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r.key == "" {
		return r, ErrStorage
	}
	r.Deleting = true
	r.Receipt = Receipt{}
	r.frozen = nil
	if c.save(r) != nil {
		return r, ErrStorage
	}
	if err := c.request(ctx, &r, http.MethodDelete, nil); err != nil {
		if errors.Is(err, ErrLimited) && c.save(r) != nil {
			return r, ErrStorage
		}
		return r, err
	}
	if c.forget(r) != nil {
		return r, ErrStorage
	}
	return Record{}, nil
}

func (c *Client) request(ctx context.Context, r *Record, method string, body []byte) error {
	blocked := r.waits.forMethod(method)
	if time.Now().Before(*blocked) {
		return ErrLimited
	}
	timeout := 10 * time.Second
	if method == http.MethodPost {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	transport, closeIdle, err := c.openTransport()
	if err != nil {
		return ErrProxy
	}
	defer closeIdle()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return ErrUnconfirmed
	}
	req.Header.Set("Authorization", "Report "+r.key)
	req.Header.Set("Accept-Encoding", "identity")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return ErrUnconfirmed
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		// Stop any further upload, including after a subsequent missing receipt.
		r.frozen = nil
		r.canRetry = false
		return ErrDenied
	}
	if resp.StatusCode == 429 || resp.StatusCode == 503 {
		secs, err := strconv.ParseUint(resp.Header.Get("Retry-After"), 10, 32)
		if err != nil || secs == 0 {
			secs = 60
		}
		*blocked = time.Now().Add(time.Duration(secs) * time.Second)
		return ErrLimited
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	if err != nil || len(data) > 1024 {
		return ErrUnconfirmed
	}
	if method == http.MethodDelete {
		if resp.StatusCode == 204 && len(data) == 0 {
			return nil
		}
		return ErrUnconfirmed
	}
	fields := flatObject(data)
	if method == http.MethodGet && resp.StatusCode == 404 && len(fields) == 1 && fields["code"] == "not_found" {
		return ErrMissing
	}
	if method == http.MethodPost && len(fields) == 1 {
		code, _ := fields["code"].(string)
		if terminalRejection(resp.StatusCode, code) {
			return ErrRejected
		}
	}
	return parseReceipt(r, method, resp.StatusCode, data, fields)
}
func terminalRejection(status int, code string) bool {
	return status == 400 && code == "invalid_report" || status == 413 && code == "too_large" || status == 415 && code == "unsupported_media" || status == 422 && code == "unsupported_version"
}
func parseReceipt(r *Record, method string, status int, data []byte, fields map[string]any) error {
	if status != 200 && (method != http.MethodPost || status != 201) {
		return ErrUnconfirmed
	}
	var receipt Receipt
	if len(fields) != 3 || fields["reportId"] == nil || fields["receivedAt"] == nil || fields["expiresAt"] == nil ||
		json.Unmarshal(data, &receipt) != nil || !idPattern.MatchString(receipt.ID) ||
		receipt.Received.Location() != time.UTC || receipt.Expires.Location() != time.UTC || receipt.Expires.Sub(receipt.Received) != lifetime || receipt.Received.Unix() < r.CreatedAt.Unix()-int64(maxClockLead/time.Second) ||
		receipt.Received.Unix() >= r.CreatedAt.Unix()+900 || !receipt.Expires.After(time.Now()) {
		return ErrUnconfirmed
	}
	r.Receipt = receipt
	return nil
}
