// Package relayclient implements the HTTPS client for the Direct-to-S3
// Hyper Relay HTTP API (docs/contracts/hybrid-relay-contract.md §3).
// Control-plane calls authenticate with the relay origin while ciphertext chunk
// bytes are uploaded/downloaded directly against S3-compatible object storage
// via short-lived presigned URLs without leaking relay credentials.
package relayclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/syncdiag"

	"github.com/coder/websocket"

	"github.com/uniclipboard/unic/internal/relaycrypto"
)

const (
	// DefaultURL is the production official relay endpoint; UNIC_RELAY_URL or settings override it.
	DefaultURL = "https://relay.uniclipboard.app"

	defaultRequestTimeout       = 30 * time.Second
	defaultStorageTimeout       = 60 * time.Second
	defaultHeartbeatInterval    = 25 * time.Second
	defaultHeartbeatTimeout     = 15 * time.Second
	defaultWSWriteTimeout       = 10 * time.Second
	maxWSEventFrameBytes        = 1 << 20
	presignRefreshSkew          = 10 * time.Second
	maxStorageRedirects         = 3
	maxInlineDownloadGrantBytes = 8 << 10
)

// Error is a redacted HTTP relay failure mapped to a stable class.
// It never includes raw presigned URLs, access keys, or delivery tokens.
type Error struct {
	Status int
	Code   string

	// diagnosticCode refines the stable caller-facing Code for local logs.
	diagnosticCode string
	blockedIP      netip.Addr
}

func (e *Error) Error() string {
	if e.Status > 0 {
		return fmt.Sprintf("relay: %s (http %d)", e.Code, e.Status)
	}
	return "relay: " + e.Code
}

// CredentialUnavailable reports a local admission refusal or a 401 challenge.
// A 403 may revoke the sender's permission and must remain terminal.
func (e *Error) CredentialUnavailable() bool {
	return e.diagnosticCode == "auth_unavailable" || e.Status == http.StatusUnauthorized
}

// Config configures a Direct-to-S3 Relay HTTP client.
type Config struct {
	SelfHosted bool
	Quality    syncdiag.Relay
	BaseURL    string
	// AccessKey is an optional static X-Unic-Relay-Key fallback (from
	// config.toml or UNIC_RELAY_ACCESS_KEY).
	AccessKey string
	// AccessKeyProvider, when non-nil, dynamically supplies X-Unic-Relay-Key and
	// admission decisions on control-plane requests. Returning allow=false
	// blocks sending the request when a protected origin has no usable credential.
	AccessKeyProvider func() (key string, allow bool)
	// OnAuthFailure, when non-nil, is invoked when a control-plane or SSE
	// request receives HTTP 401. It receives the rejected X-Unic-Relay-Key value
	// and returns true if credentials were rotated and the request may retry once.
	OnAuthFailure        func(ctx context.Context, rejectedKey string) bool
	HTTPClient           *http.Client
	SSEClient            *http.Client
	StorageClient        *http.Client
	Logger               *slog.Logger
	AllowLoopbackStorage bool
	// DisableInline suppresses ?inline=1, Accept: application/octet-stream,
	// and inline capability negotiation (used to test legacy client interoperability).
	DisableInline bool
	// HeartbeatInterval controls how often the WebSocket event client sends a
	// text "ping" frame (default 25s).
	HeartbeatInterval time.Duration
	// HeartbeatTimeout controls how long to wait for a "pong" or any frame after
	// sending "ping" before closing the WebSocket to trigger reconnect (default 15s).
	HeartbeatTimeout time.Duration
	Now              func() time.Time
}

type inlineCapState uint8

const (
	inlineCapUnknown inlineCapState = iota
	inlineCapDisabled
	inlineCapEnabled
)

// Client speaks the Direct-to-S3 Relay HTTP API to a single configured origin.
type Client struct {
	uploadSample      atomic.Pointer[uploadSample]
	quality           syncdiag.Relay
	origin            string
	accessKey         string
	accessKeyProvider func() (string, bool)
	onAuthFailure     func(context.Context, string) bool
	allowLoopback     bool
	disableInline     bool
	httpCli           *http.Client
	sseCli            *http.Client
	storageOverride   *http.Client
	directStorageCli  *http.Client
	proxiedStorageCli *http.Client
	logger            *slog.Logger
	heartbeatInterval time.Duration
	heartbeatTimeout  time.Duration
	now               func() time.Time

	selfHosted bool
	ttlMillis  atomic.Int64
	probeTTL   sync.Once
	inlineMu   sync.Mutex
	inlineCap  inlineCapState
	inlineMax  int64
	directCap  inlineCapState
	directMax  int64
}

// New creates a Client for cfg.BaseURL (defaults to DefaultURL when empty).
func New(cfg Config) (*Client, error) {
	raw := strings.TrimSpace(cfg.BaseURL)
	if raw == "" {
		raw = DefaultURL
	}
	origin, err := relaycrypto.NormalizeRelayOrigin(raw)
	if err != nil {
		return nil, err
	}
	httpCli := cfg.HTTPClient
	if httpCli == nil {
		httpCli = &http.Client{Timeout: defaultRequestTimeout}
	}
	sseCli := cfg.SSEClient
	if sseCli == nil {
		sseCli = &http.Client{} // no overall timeout for long-lived SSE streams
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	allowLoopback := cfg.AllowLoopbackStorage || isLoopbackOrigin(origin)

	heartbeatInterval := cfg.HeartbeatInterval
	if heartbeatInterval <= 0 {
		heartbeatInterval = defaultHeartbeatInterval
	}
	heartbeatTimeout := cfg.HeartbeatTimeout
	if heartbeatTimeout <= 0 {
		heartbeatTimeout = defaultHeartbeatTimeout
	}

	c := &Client{
		quality:           cfg.Quality,
		origin:            origin,
		selfHosted:        cfg.SelfHosted,
		accessKey:         cfg.AccessKey,
		accessKeyProvider: cfg.AccessKeyProvider,
		onAuthFailure:     cfg.OnAuthFailure,
		allowLoopback:     allowLoopback,
		disableInline:     cfg.DisableInline,
		storageOverride:   cfg.StorageClient,
		logger:            cfg.Logger,
		heartbeatInterval: heartbeatInterval,
		heartbeatTimeout:  heartbeatTimeout,
		now:               now,
	}
	if cfg.DisableInline {
		c.inlineCap = inlineCapDisabled
	}
	c.httpCli = c.withControlRedirectGuard(httpCli, defaultRequestTimeout)
	c.sseCli = c.withControlRedirectGuard(sseCli, 0)
	c.directStorageCli = c.newStorageHTTPClient(false)
	c.proxiedStorageCli = c.newStorageHTTPClient(true)
	return c, nil
}

type controlAttemptCtxKey struct{}

type controlAttemptState struct {
	hasRetryReject bool
	retryRejectKey string
	presented      string
}

var (
	errAdmissionDenied  = errors.New("relay admission denied")
	errRetryNotEligible = errors.New("relay auth retry not eligible")
)

type controlAuthTransport struct {
	client *Client
	base   http.RoundTripper
}

func (t *controlAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	if cloned.URL == nil || !t.client.sameBoundOrigin(cloned.URL) {
		stripRelayHeaders(cloned.Header)
		return nil, &Error{Code: "origin_mismatch"}
	}
	key, allow := t.client.resolveAccessKey()
	if !allow {
		cloned.Header.Del("X-Unic-Relay-Key")
		return nil, errAdmissionDenied
	}
	key = strings.TrimSpace(key)
	if st, _ := req.Context().Value(controlAttemptCtxKey{}).(*controlAttemptState); st != nil {
		if st.hasRetryReject && (key == "" || key == st.retryRejectKey) {
			cloned.Header.Del("X-Unic-Relay-Key")
			return nil, errRetryNotEligible
		}
		st.presented = key
	}
	if key != "" {
		cloned.Header.Set("X-Unic-Relay-Key", key)
	} else {
		cloned.Header.Del("X-Unic-Relay-Key")
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(cloned)
}

func (c *Client) withControlRedirectGuard(src *http.Client, defaultTimeout time.Duration) *http.Client {
	var cli http.Client
	if src != nil {
		cli = *src
	} else if defaultTimeout > 0 {
		cli.Timeout = defaultTimeout
	}
	cli.Transport = &controlAuthTransport{
		client: c,
		base:   cli.Transport,
	}
	prevCheck := cli.CheckRedirect
	cli.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			stripRelayHeaders(req.Header)
			return &Error{Code: "origin_mismatch"}
		}
		if req.URL == nil || !c.sameBoundOrigin(req.URL) {
			stripRelayHeaders(req.Header)
			return &Error{Code: "origin_mismatch"}
		}
		if prevCheck != nil {
			if err := prevCheck(req, via); err != nil {
				stripRelayHeaders(req.Header)
				return err
			}
		}
		return nil
	}
	return &cli
}

func (c *Client) sameBoundOrigin(u *url.URL) bool {
	if u == nil {
		return false
	}
	base, err := url.Parse(c.origin)
	if err != nil {
		return false
	}
	if canonicalSchemeHostPort(u) != canonicalSchemeHostPort(base) {
		return false
	}
	basePath := strings.TrimRight(base.EscapedPath(), "/")
	if basePath == "" {
		return true
	}
	reqPath := u.EscapedPath()
	return reqPath == basePath || strings.HasPrefix(reqPath, basePath+"/")
}

func canonicalSchemeHostPort(u *url.URL) string {
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return scheme + "://" + host + ":" + port
	}
	return scheme + "://" + host
}

// Origin returns the canonical relay origin.
func (c *Client) Origin() string { return c.origin }

// EnvelopeTTL uses the origin's last capability response. A cold outbound
// client probes only once, even when a legacy server omits the header.
func (c *Client) EnvelopeTTL(ctx context.Context) time.Duration {
	if !c.selfHosted {
		return relaycrypto.DefaultTTL
	}
	if c.ttlMillis.Load() == 0 {
		c.probeTTL.Do(func() {
			ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodHead, c.origin+"/healthz", http.NoBody)
			if err != nil {
				return
			}
			if resp, err := c.do(req); err == nil {
				_ = resp.Body.Close()
			}
		})
	}
	if ms := c.ttlMillis.Load(); ms > 0 {
		return time.Duration(ms) * time.Millisecond
	}
	return relaycrypto.DefaultTTL
}

// VerifyEnvelope derives the receive limit from local configuration, never a response header.
func (c *Client) VerifyEnvelope(env relaycrypto.Envelope, selfID string, senderPK []byte, now time.Time) (relaycrypto.VerifiedEnvelope, error) {
	if c.selfHosted {
		return relaycrypto.VerifySelfHostedEnvelope(c.origin, env, selfID, senderPK, now)
	}
	return relaycrypto.VerifyEnvelope(c.origin, env, selfID, senderPK, now)
}

// ValidatePeerOrigin enforces SSRF protection by verifying a peer-advertised
// relay origin matches this client's configured origin exactly.
func (c *Client) ValidatePeerOrigin(peerOrigin string) error {
	norm, err := relaycrypto.NormalizeRelayOrigin(peerOrigin)
	if err != nil || norm != c.origin {
		return &Error{Code: "origin_mismatch"}
	}
	return nil
}

// CanonicalOfficialOrigin accepts a canonical HTTPS origin without a path.
func CanonicalOfficialOrigin(raw string) bool {
	norm, err := relaycrypto.NormalizeRelayOrigin(raw)
	if err != nil || norm != raw {
		return false
	}
	u, err := url.Parse(norm)
	return err == nil && u.Scheme == "https" && u.Path == ""
}

// ValidateOfficialPeerOrigin checks an official peer route against the
// authenticated Cloud directory.
func ValidateOfficialPeerOrigin(origin string, trusted []string) error {
	if !CanonicalOfficialOrigin(origin) || !slices.Contains(trusted, origin) {
		return &Error{Code: "origin_mismatch"}
	}
	return nil
}

// ChunkUploadGrant is one presigned PUT grant returned on transfer creation or upload-url refresh.
// Callers must never log URL because it carries temporary bearer signatures.
type ChunkUploadGrant struct {
	Index       int               `json:"index"`
	Method      string            `json:"method"`
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers,omitempty"`
	ExpiresAtMs int64             `json:"expires_at_ms"`
}

// CreateTransferResponse is returned by CreateTransfer.
type CreateTransferResponse struct {
	TransferID    string             `json:"transfer_id"`
	ExpiresAtMs   int64              `json:"expires_at_ms"`
	MaxChunkBytes int                `json:"max_chunk_bytes"`
	UploadMode    string             `json:"upload_mode"`
	UploadURLs    []ChunkUploadGrant `json:"upload_urls,omitempty"`
}

// PresignedDownload is returned by GET .../transfers/{id}/chunks/{index}
// or attached to an authenticated chunk-ready event.
// Callers must never log URL because it carries temporary bearer signatures.
type PresignedDownload struct {
	Method      string            `json:"method"`
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers,omitempty"`
	ExpiresAtMs int64             `json:"expires_at_ms"`
	Size        int64             `json:"size"`
}

// TransferSummary is one pending transfer entry returned by ListTransfers.
type TransferSummary struct {
	TransferID      string               `json:"transfer_id"`
	Envelope        relaycrypto.Envelope `json:"envelope"`
	AvailableBitmap string               `json:"available_bitmap"`
	ExpiresAtMs     int64                `json:"expires_at_ms"`
}

// SSEEvent is one server-sent event delivered on SubscribeEvents.
type SSEEvent struct {
	ID              string                `json:"id"`
	Event           string                `json:"event"`
	TransferID      string                `json:"transfer_id"`
	Envelope        *relaycrypto.Envelope `json:"envelope,omitempty"`
	ChunkIndex      *int                  `json:"chunk_index,omitempty"`
	AvailableBitmap string                `json:"available_bitmap,omitempty"`
	ExpiresAtMs     int64                 `json:"expires_at_ms,omitempty"`
	// DownloadGrant is an optional in-memory credential from the event stream.
	DownloadGrant *PresignedDownload `json:"-"`
	// InlineChunk is an optional transient single-chunk ciphertext delivered on live inline SSE.
	InlineChunk []byte `json:"-"`
}

// InlineMaxBytes reports the server's advertised maximum inline ciphertext size
// and whether the server's inline capability has been observed yet.
func (c *Client) InlineMaxBytes() (int64, bool) {
	c.inlineMu.Lock()
	defer c.inlineMu.Unlock()
	switch c.inlineCap {
	case inlineCapEnabled:
		return c.inlineMax, true
	case inlineCapDisabled:
		return 0, true
	default:
		return 0, false
	}
}

func (c *Client) setInlineDisabled() {
	c.inlineMu.Lock()
	c.inlineCap = inlineCapDisabled
	c.inlineMax = 0
	c.inlineMu.Unlock()
}

// DirectMaxBytes reports the server's advertised maximum 1-RTT edge direct
// ciphertext size and whether the server's direct capability has been observed.
func (c *Client) DirectMaxBytes() (int64, bool) {
	c.inlineMu.Lock()
	defer c.inlineMu.Unlock()
	switch c.directCap {
	case inlineCapEnabled:
		return c.directMax, true
	case inlineCapDisabled:
		return 0, true
	default:
		return 0, false
	}
}

func (c *Client) setDirectDisabled() {
	c.inlineMu.Lock()
	c.directCap = inlineCapDisabled
	c.directMax = 0
	c.inlineMu.Unlock()
}

func (c *Client) observeDirectCapability(resp *http.Response) {
	if resp == nil {
		return
	}
	raw := strings.TrimSpace(resp.Header.Get(relaycrypto.DirectCapabilityHeader))
	if raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return
		}
		if n > relaycrypto.MaxDirectMaxBytes {
			n = relaycrypto.MaxDirectMaxBytes
		}
		c.inlineMu.Lock()
		if n <= 0 {
			c.directCap = inlineCapDisabled
			c.directMax = 0
		} else {
			c.directCap = inlineCapEnabled
			c.directMax = n
		}
		c.inlineMu.Unlock()
		return
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		c.setDirectDisabled()
	}
}

func (c *Client) observeInlineCapability(resp *http.Response) {
	if resp == nil {
		return
	}
	if c.selfHosted && (resp.StatusCode == http.StatusSwitchingProtocols || resp.StatusCode/100 == 2) {
		ttl := relaycrypto.DefaultTTL
		raw := strings.TrimSpace(resp.Header.Get("X-Unic-Relay-TTL"))
		// Check representability before converting the advertised seconds to nanoseconds.
		if seconds, err := strconv.ParseUint(raw, 10, 64); err == nil && seconds > 0 && seconds <= uint64(math.MaxInt64/time.Second) {
			ttl = time.Duration(seconds) * time.Second
		}
		c.ttlMillis.Store(ttl.Milliseconds())
	}
	c.observeDirectCapability(resp)
	if c.disableInline {
		return
	}
	raw := strings.TrimSpace(resp.Header.Get(relaycrypto.InlineCapabilityHeader))
	if raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return
		}
		if n > relaycrypto.MaxInlineMaxBytes {
			n = relaycrypto.MaxInlineMaxBytes
		}
		c.inlineMu.Lock()
		if n <= 0 {
			c.inlineCap = inlineCapDisabled
			c.inlineMax = 0
		} else {
			c.inlineCap = inlineCapEnabled
			c.inlineMax = n
		}
		c.inlineMu.Unlock()
		return
	}
	// Only a 2xx response from the origin itself without the capability header proves legacy server mode.
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		c.setInlineDisabled()
	}
}

func (c *Client) resolveAccessKey() (string, bool) {
	if c.accessKeyProvider != nil {
		k, allow := c.accessKeyProvider()
		if !allow {
			return "", false
		}
		return strings.TrimSpace(k), true
	}
	return strings.TrimSpace(c.accessKey), true
}

func (c *Client) signOwnerRequest(req *http.Request, owner relaycrypto.Signer, body []byte) error {
	hdr, err := relaycrypto.SignOwnerAuth(owner, c.origin, req.Method, req.URL.RequestURI(), body, c.now(), "")
	if err != nil {
		return err
	}
	req.Header.Set("X-Unic-PubKey", hdr.PubKey)
	req.Header.Set("X-Unic-Timestamp", hdr.Timestamp)
	req.Header.Set("X-Unic-Nonce", hdr.Nonce)
	req.Header.Set("X-Unic-Sig", hdr.Sig)
	return nil
}

func mapHTTPStatus(status int) error {
	switch status {
	case http.StatusBadRequest:
		return &Error{Status: status, Code: "invalid_argument"}
	case http.StatusUnauthorized, http.StatusForbidden:
		return &Error{Status: status, Code: "permission_denied"}
	case http.StatusNotFound, http.StatusGone:
		return &Error{Status: status, Code: "not_found"}
	case http.StatusConflict:
		return &Error{Status: status, Code: "conflict"}
	case http.StatusRequestEntityTooLarge:
		return &Error{Status: status, Code: "limit_exceeded"}
	case http.StatusTooManyRequests:
		return &Error{Status: status, Code: "resource_exhausted"}
	default:
		return &Error{Status: status, Code: "unavailable"}
	}
}

func networkDiagnosticCode(err error) string {
	var dns *net.DNSError
	var network net.Error
	var certificate *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.As(err, &dns):
		return "dns"
	case errors.As(err, &certificate), errors.As(err, &record):
		return "tls"
	default:
		return ""
	}
}

type logChunkSuccessKey struct{}

// WithLogChunkSuccess instructs chunk upload helpers to emit local debug
// success diagnostics even when index != 0 (for example, the first chunk
// uploaded over Relay after P2P-to-Relay continuation).
func WithLogChunkSuccess(ctx context.Context) context.Context {
	return context.WithValue(ctx, logChunkSuccessKey{}, true)
}

func shouldLogChunkSuccess(ctx context.Context, index int) bool {
	if index == 0 {
		return true
	}
	v, _ := ctx.Value(logChunkSuccessKey{}).(bool)
	return v
}

func (c *Client) logSendStep(ctx context.Context, step string, logSuccess bool, err error, extra ...slog.Attr) {
	if err == nil && !logSuccess {
		return
	}
	logRelayStep(ctx, c.logger, "sync.relay_send", step, "", err, extra...)
}

// LogSendStep writes a local send diagnostic. Callers pass only fixed step and
// result values and allowlisted attributes, never request data.
func LogSendStep(ctx context.Context, logger *slog.Logger, step, result string, err error, attrs ...slog.Attr) {
	logRelayStep(ctx, logger, "sync.relay_send", step, result, err, attrs...)
}

// LogReceiveStep writes a local receive diagnostic. Callers pass only
// fixed step and result values and allowlisted attributes, never request data.
// An empty result is inferred from err.
func LogReceiveStep(ctx context.Context, logger *slog.Logger, step, result string, err error, attrs ...slog.Attr) {
	logRelayStep(ctx, logger, "sync.relay_receive", step, result, err, attrs...)
}

func logRelayStep(ctx context.Context, logger *slog.Logger, event, step, result string, err error, extra ...slog.Attr) {
	if logger == nil {
		return
	}
	code := ""
	inferred := "succeeded"
	var relayErr *Error
	if err != nil {
		inferred = "failed"
		switch {
		case errors.Is(err, context.Canceled):
			inferred, code = "cancelled", "cancelled"
		case errors.As(err, &relayErr) && relayErr != nil:
			code = relayErr.diagnosticCode
			if code == "" {
				code = relayErr.Code
			}
		default:
			code = networkDiagnosticCode(err)
		}
		if code == "" {
			code = "unavailable"
		}
	}
	if result == "" {
		result = inferred
	}
	level := slog.LevelDebug
	if result == "failed" {
		level = slog.LevelWarn
	}
	attrs := make([]slog.Attr, 0, len(extra)+4)
	attrs = append(attrs, extra...)
	attrs = append(attrs, slog.String("relay_step", step), slog.String("result", result))
	if code != "" {
		attrs = append(attrs, slog.String("relay_code", code))
	}
	if relayErr != nil {
		if relayErr.Status >= 100 && relayErr.Status <= 599 {
			attrs = append(attrs, slog.String("http_status", strconv.Itoa(relayErr.Status)))
		}
		if relayErr.blockedIP.IsValid() {
			attrs = append(attrs, slog.String("blocked_ip", relayErr.blockedIP.String()))
		}
	}
	logger.LogAttrs(ctx, level, event, attrs...)
}

func (c *Client) mapControlSendError(ctx context.Context, err error) error {
	if errors.Is(err, errAdmissionDenied) {
		return &Error{Code: "unavailable", diagnosticCode: "auth_unavailable"}
	}
	var re *Error
	if errors.As(err, &re) {
		return re
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &Error{Code: "unavailable", diagnosticCode: networkDiagnosticCode(err)}
}

func (c *Client) do(req *http.Request) (*http.Response, error) {
	return c.doControl(req, nil)
}

func (c *Client) doControl(req *http.Request, timing *createTiming) (*http.Response, error) {
	attempt := &controlAttemptState{}
	req = req.WithContext(context.WithValue(req.Context(), controlAttemptCtxKey{}, attempt))
	resp, err := c.doControlAttempt(req, timing, "1")
	if err != nil {
		return nil, c.mapControlSendError(req.Context(), err)
	}
	if resp.StatusCode == http.StatusUnauthorized && c.onAuthFailure != nil && (req.Body == nil || req.GetBody != nil) {
		refreshStarted := time.Now()
		rotated := c.refresh(req.Context(), attempt.presented)
		if timing != nil {
			timing.attrs = append(timing.attrs, durationAttr("auth_refresh_us", time.Since(refreshStarted)))
		}
		if !rotated {
			if _, allow := c.resolveAccessKey(); !allow {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				return nil, &Error{Code: "unavailable", diagnosticCode: "auth_unavailable"}
			}
			return resp, nil
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		resp.Body = http.NoBody

		retryAttempt := &controlAttemptState{
			hasRetryReject: true,
			retryRejectKey: attempt.presented,
		}
		retryCtx := context.WithValue(req.Context(), controlAttemptCtxKey{}, retryAttempt)
		retryReq, rerr := cloneRequestForRetry(req.WithContext(retryCtx))
		if rerr != nil {
			if _, allow := c.resolveAccessKey(); !allow {
				return nil, &Error{Code: "unavailable", diagnosticCode: "auth_unavailable"}
			}
			return resp, nil
		}
		c.quality.Start().End("retry", "succeeded", 0)
		resp2, err2 := c.doControlAttempt(retryReq, timing, "2")
		if err2 != nil {
			if errors.Is(err2, errRetryNotEligible) {
				c.observeInlineCapability(resp)
				return resp, nil
			}
			return nil, c.mapControlSendError(req.Context(), err2)
		}
		c.observeInlineCapability(resp2)
		return resp2, nil
	}
	c.observeInlineCapability(resp)
	return resp, nil
}

func cloneRequestForRetry(req *http.Request) (*http.Request, error) {
	cp := req.Clone(req.Context())
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		cp.Body = body
	}
	return cp, nil
}

// ---- Direct object storage SSRF guard & credential stripping ----

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return isLoopbackHost(u.Hostname())
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(h)
	if err != nil {
		return false
	}
	return addr.Unmap().IsLoopback()
}

func isAllowedStorageIP(addr netip.Addr, allowLoopback bool) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return false
	}
	if addr.IsLoopback() {
		return allowLoopback
	}
	if addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() ||
		cgnatPrefix.Contains(addr) {
		return false
	}
	return true
}

func blockedStorageAddress(ip netip.Addr) *Error {
	return &Error{
		Code:           "invalid_storage_url",
		diagnosticCode: "address_blocked",
		blockedIP:      ip.Unmap().WithZone(""),
	}
}

func (c *Client) validateStorageURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" || u.Fragment != "" {
		return nil, &Error{Code: "invalid_storage_url"}
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, &Error{Code: "invalid_storage_url"}
	}
	switch scheme {
	case "https":
		// Allowed; IP/hostname restrictions still enforced below.
	case "http":
		// Plain HTTP is strictly limited to loopback test storage when enabled.
		if !c.allowLoopback || !isLoopbackHost(host) {
			return nil, &Error{Code: "invalid_storage_url"}
		}
	default:
		return nil, &Error{Code: "invalid_storage_url"}
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		if !c.allowLoopback {
			return nil, &Error{Code: "invalid_storage_url"}
		}
		return u, nil
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if !isAllowedStorageIP(addr, c.allowLoopback) {
			return nil, blockedStorageAddress(addr)
		}
	}
	return u, nil
}

func safeStorageDialContext(allowLoopback bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	return safeStorageDialContextWith(allowLoopback, net.DefaultResolver.LookupNetIP, dialer.DialContext)
}

func safeStorageDialContextWith(
	allowLoopback bool,
	lookup func(ctx context.Context, network, host string) ([]netip.Addr, error),
	dial func(ctx context.Context, network, addr string) (net.Conn, error),
) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, &Error{Code: "invalid_storage_url"}
		}
		if ip, perr := netip.ParseAddr(host); perr == nil {
			if !isAllowedStorageIP(ip, allowLoopback) {
				return nil, blockedStorageAddress(ip)
			}
			return dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		}
		ips, err := lookup(ctx, "ip", host)
		if err != nil || len(ips) == 0 {
			code := networkDiagnosticCode(err)
			if code == "" {
				code = "dns"
			}
			return nil, &Error{Code: "unavailable", diagnosticCode: code}
		}
		var (
			allowed      []netip.Addr
			firstBlocked netip.Addr
		)
		for _, ip := range ips {
			if !isAllowedStorageIP(ip, allowLoopback) {
				if !firstBlocked.IsValid() {
					firstBlocked = ip
				}
				continue
			}
			allowed = append(allowed, ip.Unmap())
		}
		if len(allowed) == 0 {
			return nil, blockedStorageAddress(firstBlocked)
		}
		var lastErr error
		for _, ip := range allowed {
			conn, derr := dial(ctx, network, net.JoinHostPort(ip.String(), port))
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, &Error{Code: "unavailable"}
	}
}

func stripRelayHeaders(h http.Header) {
	for k := range h {
		lk := strings.ToLower(k)
		if lk == "authorization" || lk == "x-unic-relay-key" || strings.HasPrefix(lk, "x-unic-") {
			h.Del(k)
		}
	}
}

func applySafeStorageHeaders(h http.Header, headers map[string]string) {
	for k, v := range headers {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "" || lk == "authorization" || lk == "host" || lk == "content-length" ||
			lk == "x-unic-relay-key" || strings.HasPrefix(lk, "x-unic-") {
			continue
		}
		h.Set(k, v)
	}
}

func (c *Client) newStorageHTTPClient(useProxy bool) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if useProxy {
		tr.Proxy = http.ProxyFromEnvironment
	} else {
		tr.Proxy = nil
		tr.DialContext = safeStorageDialContext(c.allowLoopback)
	}
	return &http.Client{
		Timeout:   defaultStorageTimeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxStorageRedirects {
				return &Error{Code: "unavailable", diagnosticCode: "redirect_blocked"}
			}
			// Never follow redirects on PUT uploads.
			if len(via) > 0 && via[0].Method != http.MethodGet && via[0].Method != http.MethodHead {
				return &Error{Code: "invalid_storage_url", diagnosticCode: "redirect_blocked"}
			}
			if _, err := c.validateStorageURL(req.URL.String()); err != nil {
				return err
			}
			stripRelayHeaders(req.Header)
			return nil
		},
	}
}

func (c *Client) doStorage(req *http.Request) (*http.Response, error) {
	stripRelayHeaders(req.Header)
	cli := c.directStorageCli
	if c.storageOverride != nil {
		cli = c.storageOverride
	} else if p, err := http.ProxyFromEnvironment(req); err == nil && p != nil {
		cli = c.proxiedStorageCli
	}
	resp, err := cli.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
		var re *Error
		if errors.As(err, &re) {
			return nil, re
		}
		return nil, &Error{Code: "unavailable", diagnosticCode: networkDiagnosticCode(err)}
	}
	return resp, nil
}

// ---- Control-plane & Direct-to-S3 endpoints ----

// RegisterSender registers or updates an allowed sender delivery token hash on mailboxID.
func (c *Client) RegisterSender(ctx context.Context, owner relaycrypto.Signer, mailboxID, tokenHash string, maxBytes int64) error {
	var body []byte
	if maxBytes > 0 {
		body, _ = json.Marshal(map[string]int64{"max_bytes": maxBytes})
	}
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/senders/%s", mailboxID, tokenHash)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.origin+path, bytes.NewReader(body))
	if err != nil {
		return &Error{Code: "invalid_argument"}
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if err := c.signOwnerRequest(req, owner, body); err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return mapHTTPStatus(resp.StatusCode)
	}
	return nil
}

// RevokeSender removes a previously registered sender delivery token hash.
func (c *Client) RevokeSender(ctx context.Context, owner relaycrypto.Signer, mailboxID, tokenHash string) error {
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/senders/%s", mailboxID, tokenHash)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.origin+path, nil)
	if err != nil {
		return &Error{Code: "invalid_argument"}
	}
	if err := c.signOwnerRequest(req, owner, nil); err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return mapHTTPStatus(resp.StatusCode)
	}
	return nil
}

// CreateTransfer announces a transfer (single-chunk or multi-chunk) with its
// signed outer envelope and receives inline presigned PUT grants.
func (c *Client) CreateTransfer(ctx context.Context, mailboxID, deliveryToken string, env relaycrypto.Envelope, prepare *CreatePreparation) (CreateTransferResponse, error) {
	return c.createPresigned(ctx, mailboxID, deliveryToken, env, prepare, "transfers")
}

// CreateReservedTransfer requests releasable quota. Failure here never retries
// at the legacy charge-on-create endpoint.
func (c *Client) CreateReservedTransfer(ctx context.Context, mailboxID, deliveryToken string, env relaycrypto.Envelope, prepare *CreatePreparation) (CreateTransferResponse, error) {
	return c.createPresigned(ctx, mailboxID, deliveryToken, env, prepare, "reserved-transfers")
}

func (c *Client) createPresigned(ctx context.Context, mailboxID, deliveryToken string, env relaycrypto.Envelope, prepare *CreatePreparation, endpoint string) (_ CreateTransferResponse, err error) {
	defer c.measure("create", env.TotalCiphertextBytes)(&err)
	var timing *createTiming
	if c.logger != nil && c.logger.Enabled(ctx, slog.LevelDebug) {
		timing = newCreateTiming(prepare)
	}
	defer func() {
		if timing != nil {
			timing.attrs = append(timing.attrs, durationAttr("duration_us", time.Since(timing.started)))
			logRelayStep(ctx, c.logger, "sync.relay_send", "transfer_create", "", err, timing.attrs...)
			return
		}
		c.logSendStep(ctx, "transfer_create", true, err)
	}()
	body, err := json.Marshal(env)
	if err != nil {
		return CreateTransferResponse{}, err
	}
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/%s", mailboxID, endpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+path, bytes.NewReader(body))
	if err != nil {
		return CreateTransferResponse{}, &Error{Code: "invalid_argument"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+deliveryToken)
	httpStarted := time.Now()
	resp, err := c.doControl(req, timing)
	if timing != nil {
		timing.attrs = append(timing.attrs,
			durationAttr("request_build_us", httpStarted.Sub(timing.started)),
			durationAttr("request_http_us", time.Since(httpStarted)))
	}
	if err != nil {
		return CreateTransferResponse{}, err
	}
	if timing != nil {
		if ray := c.responseRay(resp); ray != "" {
			timing.attrs = append(timing.attrs, slog.String("relay_ray", ray))
		}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return CreateTransferResponse{}, mapHTTPStatus(resp.StatusCode)
	}
	var out CreateTransferResponse
	decodeStarted := time.Now()
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(&out)
	if timing != nil {
		timing.attrs = append(timing.attrs, durationAttr("response_decode_us", time.Since(decodeStarted)))
	}
	if decodeErr != nil {
		return CreateTransferResponse{}, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	if out.UploadMode != "presigned" || endpoint == "reserved-transfers" && out.TransferID != env.TransferID {
		return CreateTransferResponse{}, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	return out, nil
}

func isLegacyInlineFormatReject(status int, body []byte) bool {
	if status == http.StatusUnsupportedMediaType {
		return true
	}
	if status != http.StatusBadRequest {
		return false
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return false
	}
	var errObj struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(trimmed, &errObj) != nil {
		return false
	}
	return errObj.Error == "invalid_json"
}

// CreateTransferInline announces a single-chunk text/* transfer with an inline
// ciphertext frame (EncodeSingleFrame). The server may commit inline ("inline")
// or return "direct" or "presigned" in the same RTT. If a legacy server without the
// inline capability header rejects the binary frame format, this retries once
// idempotently as plain Envelope JSON.
func (c *Client) CreateTransferInline(ctx context.Context, mailboxID, deliveryToken string, env relaycrypto.Envelope, ciphertext0 []byte, prepare *CreatePreparation) (_ CreateTransferResponse, err error) {
	if maxInline, known := c.InlineMaxBytes(); (known && maxInline <= 0) || c.disableInline || int64(len(ciphertext0)) > relaycrypto.MaxInlineMaxBytes {
		return c.CreateTransfer(ctx, mailboxID, deliveryToken, env, prepare)
	}
	span := c.quality.Start()
	fallback := false
	defer func() {
		if !fallback {
			span.End("inline", Result(err), env.TotalCiphertextBytes)
		}
	}()
	var timing *createTiming
	if c.logger != nil && c.logger.Enabled(ctx, slog.LevelDebug) {
		timing = newCreateTiming(prepare)
	}
	defer func() {
		if timing != nil {
			timing.attrs = append(timing.attrs, durationAttr("duration_us", time.Since(timing.started)))
			logRelayStep(ctx, c.logger, "sync.relay_send", "transfer_create", "", err, timing.attrs...)
			return
		}
		c.logSendStep(ctx, "transfer_create", true, err)
	}()
	frame, err := relaycrypto.EncodeSingleFrame(env, ciphertext0)
	if err != nil {
		return CreateTransferResponse{}, err
	}
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/transfers", mailboxID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+path, bytes.NewReader(frame))
	if err != nil {
		return CreateTransferResponse{}, &Error{Code: "invalid_argument"}
	}
	req.Header.Set("Content-Type", relaycrypto.InlineContentType)
	// Older senders reject a direct response to an inline frame.
	req.Header.Set("X-Unic-Relay-Accept-Direct", "1")
	req.Header.Set("Authorization", "Bearer "+deliveryToken)
	httpStarted := time.Now()
	resp, err := c.doControl(req, timing)
	if timing != nil {
		timing.attrs = append(timing.attrs,
			durationAttr("request_build_us", httpStarted.Sub(timing.started)),
			durationAttr("request_http_us", time.Since(httpStarted)))
	}
	if err != nil {
		return CreateTransferResponse{}, err
	}
	if timing != nil {
		if ray := c.responseRay(resp); ray != "" {
			timing.attrs = append(timing.attrs, slog.String("relay_ray", ray))
		}
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		hasCapHeader := strings.TrimSpace(resp.Header.Get(relaycrypto.InlineCapabilityHeader)) != ""
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if !hasCapHeader && isLegacyInlineFormatReject(resp.StatusCode, errBody) {
			c.setInlineDisabled()
			fallback = true
			span.End("fallback", "succeeded", 0)
			return c.CreateTransfer(ctx, mailboxID, deliveryToken, env, prepare)
		}
		return CreateTransferResponse{}, mapHTTPStatus(resp.StatusCode)
	}
	defer func() { _ = resp.Body.Close() }()
	var out CreateTransferResponse
	decodeStarted := time.Now()
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(&out)
	if timing != nil {
		timing.attrs = append(timing.attrs, durationAttr("response_decode_us", time.Since(decodeStarted)))
	}
	if decodeErr != nil {
		return CreateTransferResponse{}, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	switch out.UploadMode {
	case "inline", "presigned":
	case "direct":
		if out.TransferID != env.TransferID {
			return CreateTransferResponse{}, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
		}
	default:
		return CreateTransferResponse{}, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	if timing != nil {
		timing.attrs = append(timing.attrs, slog.String("inline_result", out.UploadMode))
	}
	return out, nil
}

func isDirectUploadBusy(status int, body []byte) bool {
	if status != http.StatusTooManyRequests {
		return false
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return false
	}
	var errObj struct {
		Error string `json:"error"`
	}
	return json.Unmarshal(trimmed, &errObj) == nil && errObj.Error == "upload_busy"
}

// CreateTransferDirect announces a single-chunk transfer (<= 2 MiB + 16 B) with
// a binary frame (EncodeSingleFrame) so the edge Worker can create, store in R2,
// and commit in 1 RTT ("direct") or downgrade to "presigned" in the same RTT.
func (c *Client) CreateTransferDirect(ctx context.Context, mailboxID, deliveryToken string, env relaycrypto.Envelope, ciphertext0 []byte, prepare *CreatePreparation) (_ CreateTransferResponse, err error) {
	if maxDirect, known := c.DirectMaxBytes(); !known || maxDirect <= 0 || int64(len(ciphertext0)) > maxDirect {
		return c.CreateTransfer(ctx, mailboxID, deliveryToken, env, prepare)
	}
	span := c.quality.Start()
	fallback := false
	defer func() {
		if !fallback {
			span.End("direct", Result(err), env.TotalCiphertextBytes)
		}
	}()
	var timing *createTiming
	if c.logger != nil && c.logger.Enabled(ctx, slog.LevelDebug) {
		timing = newCreateTiming(prepare)
	}
	defer func() {
		if timing != nil {
			timing.attrs = append(timing.attrs, durationAttr("duration_us", time.Since(timing.started)))
			logRelayStep(ctx, c.logger, "sync.relay_send", "transfer_create", "", err, timing.attrs...)
			return
		}
		c.logSendStep(ctx, "transfer_create", true, err)
	}()
	frame, err := relaycrypto.EncodeSingleFrame(env, ciphertext0)
	if err != nil {
		return CreateTransferResponse{}, err
	}
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/transfers", mailboxID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+path, bytes.NewReader(frame))
	if err != nil {
		return CreateTransferResponse{}, &Error{Code: "invalid_argument"}
	}
	req.Header.Set("Content-Type", relaycrypto.DirectContentType)
	req.Header.Set("Authorization", "Bearer "+deliveryToken)
	httpStarted := time.Now()
	resp, err := c.doControl(req, timing)
	if timing != nil {
		timing.attrs = append(timing.attrs,
			durationAttr("request_build_us", httpStarted.Sub(timing.started)),
			durationAttr("request_http_us", time.Since(httpStarted)))
	}
	if err != nil {
		return CreateTransferResponse{}, err
	}
	if timing != nil {
		if ray := c.responseRay(resp); ray != "" {
			timing.attrs = append(timing.attrs, slog.String("relay_ray", ray))
		}
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		hasCapHeader := strings.TrimSpace(resp.Header.Get(relaycrypto.DirectCapabilityHeader)) != ""
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if !hasCapHeader && isLegacyInlineFormatReject(resp.StatusCode, errBody) {
			c.setDirectDisabled()
			fallback = true
			span.End("fallback", "succeeded", 0)
			return c.CreateTransfer(ctx, mailboxID, deliveryToken, env, prepare)
		}
		if isDirectUploadBusy(resp.StatusCode, errBody) {
			fallback = true
			span.End("fallback", "succeeded", 0)
			return c.CreateTransfer(ctx, mailboxID, deliveryToken, env, prepare)
		}
		return CreateTransferResponse{}, mapHTTPStatus(resp.StatusCode)
	}
	defer func() { _ = resp.Body.Close() }()
	var out CreateTransferResponse
	decodeStarted := time.Now()
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(&out)
	if timing != nil {
		timing.attrs = append(timing.attrs, durationAttr("response_decode_us", time.Since(decodeStarted)))
	}
	if decodeErr != nil {
		return CreateTransferResponse{}, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	if out.UploadMode != "direct" && out.UploadMode != "presigned" {
		return CreateTransferResponse{}, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	return out, nil
}

// RequestChunkUploadURL issues or refreshes a short-lived presigned PUT URL for chunk index.
func (c *Client) RequestChunkUploadURL(ctx context.Context, mailboxID, deliveryToken, transferID string, index int) (_ ChunkUploadGrant, err error) {
	base := fmt.Sprintf("/v1/relay/mailboxes/%s/transfers/%s", mailboxID, transferID)
	return c.requestChunkUploadURL(ctx, base, deliveryToken, index)
}

func (c *Client) requestChunkUploadURL(ctx context.Context, base, deliveryToken string, index int) (_ ChunkUploadGrant, err error) {
	defer c.measure("grant", 0)(&err)
	started := time.Now()
	defer func() {
		c.logSendStep(ctx, "upload_grant", shouldLogChunkSuccess(ctx, index), err, durationAttr("duration_us", time.Since(started)))
	}()
	path := fmt.Sprintf("%s/chunks/%d/upload-url", base, index)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+path, nil)
	if err != nil {
		return ChunkUploadGrant{}, &Error{Code: "invalid_argument"}
	}
	req.Header.Set("Authorization", "Bearer "+deliveryToken)
	resp, err := c.do(req)
	if err != nil {
		return ChunkUploadGrant{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return ChunkUploadGrant{}, mapHTTPStatus(resp.StatusCode)
	}
	var grant ChunkUploadGrant
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&grant); err != nil {
		return ChunkUploadGrant{}, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	grant.Index = index
	if grant.URL == "" {
		return ChunkUploadGrant{}, &Error{Code: "invalid_storage_url"}
	}
	return grant, nil
}

// CommitChunk notifies the relay control plane that chunk index was uploaded to S3.
func (c *Client) CommitChunk(ctx context.Context, mailboxID, deliveryToken, transferID string, index int) (err error) {
	base := fmt.Sprintf("/v1/relay/mailboxes/%s/transfers/%s", mailboxID, transferID)
	return c.commitChunk(ctx, base, deliveryToken, index)
}

func (c *Client) commitChunk(ctx context.Context, base, deliveryToken string, index int) (err error) {
	defer c.measure("commit", 0)(&err)
	started := time.Now()
	defer func() {
		c.logSendStep(ctx, "chunk_commit", shouldLogChunkSuccess(ctx, index), err, durationAttr("duration_us", time.Since(started)))
	}()
	path := fmt.Sprintf("%s/chunks/%d/commit", base, index)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+path, nil)
	if err != nil {
		return &Error{Code: "invalid_argument"}
	}
	req.Header.Set("Authorization", "Bearer "+deliveryToken)
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return mapHTTPStatus(resp.StatusCode)
	}
	return nil
}

func (c *Client) uploadToPresignedURL(ctx context.Context, grant ChunkUploadGrant, ciphertext []byte, logSuccess bool) (err error) {
	defer c.measure("upload", int64(len(ciphertext)))(&err)
	step := "storage_url"
	var putStarted time.Time
	defer func() {
		if step == "object_put" && !putStarted.IsZero() {
			c.logSendStep(ctx, step, logSuccess, err, durationAttr("duration_us", time.Since(putStarted)))
			return
		}
		c.logSendStep(ctx, step, logSuccess, err)
	}()
	method := strings.ToUpper(strings.TrimSpace(grant.Method))
	if method == "" {
		method = http.MethodPut
	}
	if method != http.MethodPut {
		return &Error{Code: "invalid_storage_url"}
	}
	parsed, err := c.validateStorageURL(grant.URL)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, parsed.String(), bytes.NewReader(ciphertext))
	if err != nil {
		return &Error{Code: "invalid_storage_url"}
	}
	c.logSendStep(ctx, step, logSuccess, nil)
	step = "object_put"
	putStarted = time.Now()
	req.ContentLength = int64(len(ciphertext))
	applySafeStorageHeaders(req.Header, grant.Headers)

	resp, err := c.doStorage(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		return mapHTTPStatus(resp.StatusCode)
	}
	return nil
}

func (c *Client) grantUsable(grant *ChunkUploadGrant) bool {
	if grant == nil || strings.TrimSpace(grant.URL) == "" {
		return false
	}
	if grant.ExpiresAtMs <= 0 {
		return true
	}
	return time.UnixMilli(grant.ExpiresAtMs).After(c.now().Add(presignRefreshSkew))
}

// UploadChunk uploads one ciphertext chunk directly to S3-compatible object storage
// using the supplied inline grant (or requesting/refreshing a fresh presigned URL)
// and then commits the chunk with the relay control plane.
func (c *Client) UploadChunk(ctx context.Context, mailboxID, deliveryToken, transferID string, index int, ciphertext []byte, grant *ChunkUploadGrant) error {
	if err := c.PutChunk(ctx, mailboxID, deliveryToken, transferID, index, ciphertext, grant); err != nil {
		return err
	}
	return c.CommitChunk(ctx, mailboxID, deliveryToken, transferID, index)
}

type uploadSample struct {
	at             time.Time
	bytesPerSecond float64
}

// RecentUploadRate is scoped to this client and storage path. No network
// probe is made to estimate the cost of a possible Relay upload.
func (c *Client) RecentUploadRate(now time.Time) float64 {
	sample := c.uploadSample.Load()
	if sample == nil || now.Sub(sample.at) > time.Minute {
		return 0
	}
	return sample.bytesPerSecond
}

// PutChunk writes ciphertext to storage. The relay does not publish it until CommitChunk.
func (c *Client) PutChunk(ctx context.Context, mailboxID, deliveryToken, transferID string, index int, ciphertext []byte, grant *ChunkUploadGrant) error {
	base := fmt.Sprintf("/v1/relay/mailboxes/%s/transfers/%s", mailboxID, transferID)
	started := time.Now()
	err := c.putChunk(ctx, base, deliveryToken, index, ciphertext, grant)
	if err != nil {
		c.uploadSample.Store(nil)
	} else if len(ciphertext) >= 256<<10 {
		now := time.Now()
		if elapsed := now.Sub(started); elapsed > 0 {
			c.uploadSample.Store(&uploadSample{at: now, bytesPerSecond: float64(len(ciphertext)) / elapsed.Seconds()})
		}
	}
	return err
}

func (c *Client) putChunk(ctx context.Context, base, deliveryToken string, index int, ciphertext []byte, grant *ChunkUploadGrant) error {
	logSuccess := shouldLogChunkSuccess(ctx, index)
	usedCached := c.grantUsable(grant)
	var effective ChunkUploadGrant
	if usedCached {
		effective = *grant
		c.logSendStep(ctx, "upload_grant", logSuccess, nil)
	} else {
		var err error
		effective, err = c.requestChunkUploadURL(ctx, base, deliveryToken, index)
		if err != nil {
			return err
		}
	}

	err := c.uploadToPresignedURL(ctx, effective, ciphertext, logSuccess)
	var failure *Error
	if err == nil || !usedCached || !errors.As(err, &failure) || (failure.Status != http.StatusForbidden && failure.Status != http.StatusUnauthorized) {
		return err
	}
	c.quality.Start().End("retry", "succeeded", 0)
	fresh, err := c.requestChunkUploadURL(ctx, base, deliveryToken, index)
	if err != nil {
		return err
	}
	return c.uploadToPresignedURL(ctx, fresh, ciphertext, logSuccess)
}

// ListTransfers retrieves unexpired pending transfers for mailboxID.
func (c *Client) ListTransfers(ctx context.Context, owner relaycrypto.Signer, mailboxID string) ([]TransferSummary, error) {
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/transfers", mailboxID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.origin+path, nil)
	if err != nil {
		return nil, &Error{Code: "invalid_argument"}
	}
	if err := c.signOwnerRequest(req, owner, nil); err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, mapHTTPStatus(resp.StatusCode)
	}
	var res struct {
		Transfers []TransferSummary `json:"transfers"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&res); err != nil {
		return nil, &Error{Code: "unavailable"}
	}
	return res.Transfers, nil
}

// DownloadChunk requests a short-lived presigned GET URL from the relay control
// plane and downloads ciphertext chunk index directly from object storage, bounded by maxBytes.
func (c *Client) DownloadChunk(ctx context.Context, owner relaycrypto.Signer, mailboxID, transferID string, index int, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = relaycrypto.MaxChunkSize + relaycrypto.GCMTagSize
	}
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/transfers/%s/chunks/%d", mailboxID, transferID, index)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.origin+path, nil)
	if err != nil {
		return nil, &Error{Code: "invalid_argument"}
	}
	if !c.disableInline {
		req.Header.Set("Accept", "application/octet-stream, application/json")
	}
	if err := c.signOwnerRequest(req, owner, nil); err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, mapHTTPStatus(resp.StatusCode)
	}
	ctHeader := strings.ToLower(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]))
	if ctHeader == "application/octet-stream" {
		return readChunkBody(ctx, resp, maxBytes)
	}
	var pd PresignedDownload
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&pd); err != nil {
		return nil, &Error{Code: "unavailable"}
	}
	method := strings.ToUpper(strings.TrimSpace(pd.Method))
	if method != "" && method != http.MethodGet {
		return nil, &Error{Code: "invalid_storage_url"}
	}
	if pd.Size > maxBytes {
		return nil, &Error{Code: "limit_exceeded"}
	}
	return c.downloadPresignedChunk(ctx, &pd, maxBytes)
}

func (c *Client) usableDownloadGrant(grant *PresignedDownload) bool {
	return grant != nil &&
		strings.EqualFold(strings.TrimSpace(grant.Method), http.MethodGet) &&
		strings.TrimSpace(grant.URL) != "" &&
		grant.ExpiresAtMs > 0 && grant.ExpiresAtMs > c.now().UnixMilli() &&
		grant.Size > 0
}

// DownloadGrantedChunk downloads ciphertext directly using a live event grant.
func (c *Client) DownloadGrantedChunk(ctx context.Context, grant *PresignedDownload, maxBytes int64) ([]byte, error) {
	if !c.usableDownloadGrant(grant) {
		return nil, &Error{Code: "invalid_storage_url"}
	}
	if maxBytes <= 0 || grant.Size > maxBytes {
		return nil, &Error{Code: "limit_exceeded"}
	}
	data, err := c.downloadPresignedChunk(ctx, grant, grant.Size)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != grant.Size {
		return nil, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	return data, nil
}

func (c *Client) downloadPresignedChunk(ctx context.Context, pd *PresignedDownload, maxBytes int64) ([]byte, error) {
	parsed, err := c.validateStorageURL(pd.URL)
	if err != nil {
		return nil, err
	}
	sReq, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, &Error{Code: "invalid_storage_url"}
	}
	applySafeStorageHeaders(sReq.Header, pd.Headers)

	sResp, err := c.doStorage(sReq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sResp.Body.Close() }()
	if sResp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(sResp.Body, 4096))
		return nil, mapHTTPStatus(sResp.StatusCode)
	}
	return readChunkBody(ctx, sResp, maxBytes)
}

func readChunkBody(ctx context.Context, resp *http.Response, maxBytes int64) ([]byte, error) {
	// Content-Length is only a bounded allocation hint. Read through EOF
	// to preserve transport errors and detect an extra byte independently.
	r := io.LimitReader(resp.Body, maxBytes+1)
	var data []byte
	var err error
	// Small messages get little benefit from reserving a separate buffer.
	if size := resp.ContentLength; size > 4<<10 && size <= maxBytes && size <= relaycrypto.MaxChunkSize+relaycrypto.GCMTagSize {
		var buf bytes.Buffer
		buf.Grow(int(size) + bytes.MinRead)
		_, err = buf.ReadFrom(r)
		data = buf.Bytes()
	} else {
		data, err = io.ReadAll(r)
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Error{Code: "unavailable"}
	}
	if int64(len(data)) > maxBytes {
		return nil, &Error{Code: "limit_exceeded"}
	}
	return data, nil
}

// AckTransfer acknowledges completion so the server deletes stored chunks immediately.
func (c *Client) AckTransfer(ctx context.Context, owner relaycrypto.Signer, mailboxID, transferID string) error {
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/transfers/%s/ack", mailboxID, transferID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+path, nil)
	if err != nil {
		return &Error{Code: "invalid_argument"}
	}
	if err := c.signOwnerRequest(req, owner, nil); err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return mapHTTPStatus(resp.StatusCode)
	}
	return nil
}

// DeleteTransferAsOwner deletes a pending transfer on behalf of the mailbox owner (e.g. DiscardReceive).
func (c *Client) DeleteTransferAsOwner(ctx context.Context, owner relaycrypto.Signer, mailboxID, transferID string) error {
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/transfers/%s", mailboxID, transferID)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.origin+path, nil)
	if err != nil {
		return &Error{Code: "invalid_argument"}
	}
	if err := c.signOwnerRequest(req, owner, nil); err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return mapHTTPStatus(resp.StatusCode)
	}
	return nil
}

const (
	reservationCancelHeader = "X-Unic-Relay-Reservation-Cancel"
	sharedCancelHeader      = "X-Unic-Relay-Shared-Cancel"
)

// DeleteTransferAsSender cancels and cleans up an in-flight upload on behalf of the sender.
func (c *Client) DeleteTransferAsSender(ctx context.Context, mailboxID, deliveryToken, transferID string) error {
	return c.deleteTransferAsSender(ctx, mailboxID, deliveryToken, transferID, "")
}

// CancelReservedTransfer also prevents a delayed create from acquiring a hold.
func (c *Client) CancelReservedTransfer(ctx context.Context, mailboxID, deliveryToken, transferID string) error {
	return c.deleteTransferAsSender(ctx, mailboxID, deliveryToken, transferID, reservationCancelHeader)
}

func (c *Client) deleteTransferAsSender(ctx context.Context, mailboxID, deliveryToken, transferID, cancelHeader string) (err error) {
	defer func() { c.logSendStep(ctx, "transfer_cleanup", true, err) }()
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/transfers/%s", mailboxID, transferID)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.origin+path, nil)
	if err != nil {
		return &Error{Code: "invalid_argument"}
	}
	req.Header.Set("Authorization", "Bearer "+deliveryToken)
	if cancelHeader != "" {
		req.Header.Set(cancelHeader, "1")
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if cancelHeader != "" {
		accepted := resp.StatusCode == http.StatusNoContent ||
			cancelHeader == reservationCancelHeader && resp.StatusCode == http.StatusAccepted
		if !accepted {
			return mapHTTPStatus(resp.StatusCode)
		}
		if resp.Header.Get(cancelHeader) != "1" {
			return &Error{Status: resp.StatusCode, Code: "invalid_response"}
		}
		return nil
	}
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return mapHTTPStatus(resp.StatusCode)
	}
	return nil
}

const gracefulUnsubscribeTimeout = 500 * time.Millisecond

func parseSubscriptionID(vals []string) string {
	if len(vals) != 1 {
		return ""
	}
	id := strings.TrimSpace(vals[0])
	if id == "" || len(id) > 128 {
		return ""
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c <= ' ' || c >= 0x7f {
			return ""
		}
	}
	return id
}

// DeleteSubscription closes an established inline SSE subscription cleanly on
// the Relay server using Owner Auth without affecting other active streams.
func (c *Client) DeleteSubscription(ctx context.Context, owner relaycrypto.Signer, mailboxID, subscriptionID string) error {
	subID := parseSubscriptionID([]string{subscriptionID})
	if subID == "" {
		return &Error{Code: "invalid_argument"}
	}
	body, err := json.Marshal(struct {
		SubscriptionID string `json:"subscription_id"`
	}{SubscriptionID: subID})
	if err != nil {
		return &Error{Code: "invalid_argument"}
	}
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/events", mailboxID)
	attempt := &controlAttemptState{}
	attemptCtx := context.WithValue(ctx, controlAttemptCtxKey{}, attempt)
	req, err := http.NewRequestWithContext(attemptCtx, http.MethodDelete, c.origin+path, bytes.NewReader(body))
	if err != nil {
		return &Error{Code: "invalid_argument"}
	}
	req.Header.Set("Content-Type", "application/json")
	if err := c.signOwnerRequest(req, owner, body); err != nil {
		return err
	}
	resp, err := c.doControlAttempt(req, nil, "1")
	if err != nil {
		return c.mapControlSendError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	c.observeInlineCapability(resp)
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed {
		return mapHTTPStatus(resp.StatusCode)
	}
	return nil
}

func toWebSocketURL(rawHTTP string) (string, error) {
	u, err := url.Parse(rawHTTP)
	if err != nil {
		return "", err
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	default:
		return "", &Error{Code: "invalid_argument"}
	}
	return u.String(), nil
}

// SubscribeEvents streams mailbox events over WebSocket until ctx is cancelled,
// the connection ends, or onEvent returns a non-nil error.
func (c *Client) SubscribeEvents(ctx context.Context, owner relaycrypto.Signer, mailboxID, lastEventID string, onEvent func(SSEEvent) error) error {
	return c.SubscribeEventsWithReady(ctx, owner, mailboxID, lastEventID, nil, onEvent)
}

// SubscribeEventsWithReady calls ready after the server accepts the WebSocket
// upgrade. The callback must return promptly so event delivery can proceed.
func (c *Client) SubscribeEventsWithReady(ctx context.Context, owner relaycrypto.Signer, mailboxID, lastEventID string, ready func(), onEvent func(SSEEvent) error) (err error) {
	var connected, closed bool
	var subID string
	var lastHeartbeatNano atomic.Int64
	LogReceiveStep(ctx, c.logger, "sse_connect", "started", nil)
	defer func() {
		if !connected {
			LogReceiveStep(ctx, c.logger, "sse_connect", "", err)
			return
		}
		var attrs []slog.Attr
		if hb := lastHeartbeatNano.Load(); hb > 0 {
			ageMs := time.Since(time.Unix(0, hb)).Milliseconds()
			if ageMs < 0 {
				ageMs = 0
			}
			attrs = append(attrs, slog.String("heartbeat_age_ms", strconv.FormatInt(ageMs, 10)))
		}
		if closed {
			attrs = append(attrs, slog.String("relay_code", "eof"))
			LogReceiveStep(ctx, c.logger, "sse_disconnect", "closed", nil, attrs...)
			return
		}
		LogReceiveStep(ctx, c.logger, "sse_disconnect", "", err, attrs...)
	}()
	path := fmt.Sprintf("/v1/relay/mailboxes/%s/events", mailboxID)
	if !c.disableInline {
		path += "?inline=1"
	}
	fullHTTPURL := c.origin + path
	parsedHTTPURL, parseErr := url.Parse(fullHTTPURL)
	if parseErr != nil {
		return &Error{Code: "invalid_argument"}
	}
	wsURL, wsURLErr := toWebSocketURL(fullHTTPURL)
	if wsURLErr != nil {
		return &Error{Code: "invalid_argument"}
	}

	openStream := func(attempt *controlAttemptState) (*websocket.Conn, *http.Response, error) {
		attemptCtx := context.WithValue(ctx, controlAttemptCtxKey{}, attempt)
		authHdr, signErr := relaycrypto.SignOwnerAuth(owner, c.origin, http.MethodGet, parsedHTTPURL.RequestURI(), nil, c.now(), "")
		if signErr != nil {
			return nil, nil, signErr
		}
		hdr := make(http.Header, 5)
		hdr.Set("X-Unic-PubKey", authHdr.PubKey)
		hdr.Set("X-Unic-Timestamp", authHdr.Timestamp)
		hdr.Set("X-Unic-Nonce", authHdr.Nonce)
		hdr.Set("X-Unic-Sig", authHdr.Sig)
		if lastEventID != "" {
			hdr.Set("Last-Event-ID", lastEventID)
		}
		conn, resp, dialErr := websocket.Dial(attemptCtx, wsURL, &websocket.DialOptions{
			HTTPClient: c.sseCli,
			HTTPHeader: hdr,
		})
		if dialErr != nil {
			if errors.Is(dialErr, errRetryNotEligible) {
				return nil, nil, mapHTTPStatus(http.StatusUnauthorized)
			}
			if resp != nil && resp.StatusCode != 0 && resp.StatusCode != http.StatusSwitchingProtocols {
				return nil, resp, nil
			}
			return nil, nil, c.mapControlSendError(ctx, dialErr)
		}
		return conn, resp, nil
	}

	attempt := &controlAttemptState{}
	conn, resp, err := openStream(attempt)
	if err != nil {
		return err
	}
	if conn == nil && resp != nil && resp.StatusCode == http.StatusUnauthorized && c.onAuthFailure != nil {
		rotated := c.refresh(ctx, attempt.presented)
		if !rotated {
			if _, allow := c.resolveAccessKey(); !allow {
				return &Error{Code: "unavailable", diagnosticCode: "auth_unavailable"}
			}
			return mapHTTPStatus(http.StatusUnauthorized)
		}
		retryAttempt := &controlAttemptState{
			hasRetryReject: true,
			retryRejectKey: attempt.presented,
		}
		c.quality.Start().End("retry", "succeeded", 0)
		conn, resp, err = openStream(retryAttempt)
		if err != nil {
			return err
		}
	}
	if resp != nil {
		c.observeInlineCapability(resp)
	}
	if conn == nil {
		if resp != nil && resp.StatusCode != 0 {
			return mapHTTPStatus(resp.StatusCode)
		}
		return &Error{Code: "unavailable"}
	}
	conn.SetReadLimit(maxWSEventFrameBytes)

	defer func() {
		if connected && subID != "" && errors.Is(ctx.Err(), context.Canceled) {
			unsubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gracefulUnsubscribeTimeout)
			defer cancel()
			_ = c.DeleteSubscription(unsubCtx, owner, mailboxID, subID)
		}
	}()

	readCtx, cancelRead := context.WithCancel(context.Background())
	var closeOnce sync.Once
	closeNormal := func() {
		closeOnce.Do(func() {
			_ = conn.Close(websocket.StatusNormalClosure, "")
			cancelRead()
		})
	}
	closeNow := func() {
		closeOnce.Do(func() {
			_ = conn.CloseNow()
			cancelRead()
		})
	}
	doneWatching := make(chan struct{})
	var bgWG sync.WaitGroup
	defer func() {
		close(doneWatching)
		closeNow()
		bgWG.Wait()
	}()

	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				closeNormal()
			} else {
				closeNow()
			}
		case <-doneWatching:
		}
	}()

	if resp != nil {
		subID = parseSubscriptionID(resp.Header.Values(relaycrypto.InlineSubscriptionHeader))
	}
	connected = true
	LogReceiveStep(ctx, c.logger, "sse_connect", "", nil)
	if ready != nil {
		ready()
	}

	var lastRecvNano atomic.Int64
	lastRecvNano.Store(time.Now().UnixNano())
	var heartbeatTimedOut atomic.Bool
	recvSignal := make(chan struct{}, 1)

	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		ticker := time.NewTicker(c.heartbeatInterval)
		defer ticker.Stop()
		writeTimeout := defaultWSWriteTimeout
		if c.heartbeatTimeout < writeTimeout {
			writeTimeout = c.heartbeatTimeout
		}
		for {
			select {
			case <-readCtx.Done():
				return
			case <-ticker.C:
				sentAt := time.Now().UnixNano()
				writeCtx, cancelWrite := context.WithTimeout(readCtx, writeTimeout)
				werr := conn.Write(writeCtx, websocket.MessageText, []byte("ping"))
				cancelWrite()
				if werr != nil {
					if ctx.Err() == nil {
						heartbeatTimedOut.Store(true)
					}
					closeNow()
					return
				}
				timer := time.NewTimer(c.heartbeatTimeout)
				for lastRecvNano.Load() < sentAt {
					select {
					case <-readCtx.Done():
						timer.Stop()
						return
					case <-recvSignal:
					case <-timer.C:
						if lastRecvNano.Load() < sentAt {
							heartbeatTimedOut.Store(true)
							closeNow()
							return
						}
					}
				}
				timer.Stop()
			}
		}
	}()

	for {
		msgType, payload, rerr := conn.Read(readCtx)
		if rerr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if heartbeatTimedOut.Load() {
				return &Error{Code: "unavailable", diagnosticCode: "timeout"}
			}
			if websocket.CloseStatus(rerr) != -1 || errors.Is(rerr, io.EOF) {
				closed = true
				return errors.New("relay: event stream ended")
			}
			code := networkDiagnosticCode(rerr)
			if code == "" {
				code = "stream_read"
			}
			return &Error{Code: "unavailable", diagnosticCode: code}
		}
		nowNano := time.Now().UnixNano()
		lastRecvNano.Store(nowNano)
		select {
		case recvSignal <- struct{}{}:
		default:
		}
		if msgType != websocket.MessageText {
			continue
		}
		if string(payload) == "pong" {
			lastHeartbeatNano.Store(nowNano)
			c.quality.Start().End("heartbeat", "succeeded", 0)
			LogReceiveStep(ctx, c.logger, "sse_heartbeat", "", nil)
			continue
		}
		var frame struct {
			ID    string          `json:"id"`
			Event string          `json:"event"`
			Data  json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(payload, &frame); err != nil || len(bytes.TrimSpace(frame.Data)) == 0 {
			LogReceiveStep(ctx, c.logger, "sse_decode", "failed", nil, slog.String("relay_code", "invalid_response"))
			continue
		}
		var wireEvent struct {
			SSEEvent
			DownloadGrant  json.RawMessage `json:"download_grant"`
			InlineChunkB64 string          `json:"inline_chunk_b64"`
		}
		if err := json.Unmarshal(frame.Data, &wireEvent); err != nil {
			LogReceiveStep(ctx, c.logger, "sse_decode", "failed", nil, slog.String("relay_code", "invalid_response"))
			continue
		}
		ev := wireEvent.SSEEvent
		if ev.ID == "" {
			ev.ID = frame.ID
		}
		if ev.Event == "" {
			ev.Event = frame.Event
		}
		rawGrant := wireEvent.DownloadGrant
		if ev.Event == "chunk_ready" && ev.ChunkIndex != nil && *ev.ChunkIndex == 0 &&
			len(rawGrant) > 0 && len(rawGrant) <= maxInlineDownloadGrantBytes {
			var grant PresignedDownload
			if json.Unmarshal(rawGrant, &grant) == nil && c.usableDownloadGrant(&grant) {
				ev.DownloadGrant = &grant
			}
		}
		if (ev.Event == "transfer_announced" || ev.Event == "transfer_single_ready") &&
			ev.Envelope != nil && ev.Envelope.TotalChunks == 1 &&
			len(wireEvent.InlineChunkB64) > 0 &&
			len(wireEvent.InlineChunkB64) <= base64.RawURLEncoding.EncodedLen(relaycrypto.MaxInlineMaxBytes) {
			if ct, derr := base64.RawURLEncoding.DecodeString(wireEvent.InlineChunkB64); derr == nil &&
				len(ct) > 0 && len(ct) <= relaycrypto.MaxInlineMaxBytes &&
				int64(len(ct)) == ev.Envelope.TotalCiphertextBytes {
				ev.InlineChunk = ct
			}
		}
		if onEvent != nil {
			if err := onEvent(ev); err != nil {
				return err
			}
		}
	}
}
