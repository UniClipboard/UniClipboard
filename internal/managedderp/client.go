// Package managedderp discovers a self-hosted DERP region and enrolls Tailcat keys.
package managedderp

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"tailscale.com/tailcfg"

	"github.com/uniclipboard/unic/internal/relaycrypto"
)

const (
	discoveryPath   = "/v1/relay/discovery"
	accessKeyHeader = "X-Unic-Relay-Key"
	requestTimeout  = 5 * time.Second
	maxDocument     = 16 << 10
)

type statusError string

const (
	errInvalidOrigin   statusError = "invalid_origin"
	errInvalidSetup    statusError = "invalid_discovery"
	errInvalidMap      statusError = "invalid_map"
	errMissingKey      statusError = "missing_access_key"
	errInvalidRequest  statusError = "invalid_request"
	errInvalidResponse statusError = "invalid_response"
	errRedirect        statusError = "redirect_rejected"
	errTLS             statusError = "tls_verification_failed"
	errUnavailable     statusError = "unavailable"
	errUnauthorized    statusError = "unauthorized"
	errDenied          statusError = "permission_denied"
	errConflict        statusError = "conflict"
	errLimited         statusError = "resource_exhausted"
	errTimeout         statusError = "timeout"
	errCancelled       statusError = "cancelled"
)

func (e statusError) Error() string { return string(e) }

func (e statusError) Is(target error) bool {
	return e == errCancelled && target == context.Canceled || e == errTimeout && target == context.DeadlineExceeded
}

// Code returns a safe failure category without request or response details.
func Code(err error) string {
	if err == nil {
		return ""
	}
	if status, ok := errors.AsType[statusError](err); ok {
		return string(status)
	}
	return string(transportError(err))
}

// Client binds managed DERP registration to the discovered HTTPS origin.
type Client struct {
	http       *http.Client
	origin     string
	accessKey  string
	owner      relaycrypto.Signer
	enrollment string
	region     *tailcfg.DERPRegion

	mu       sync.Mutex
	leases   map[registrationKey]lease
	inflight map[registrationKey]*registrationAttempt
}

type discoveryDocument struct {
	Version int `json:"version"`
	Managed *struct {
		MapPath        string               `json:"map_path"`
		EnrollmentPath string               `json:"enrollment_path"`
		RegionID       tailcfg.DERPRegionID `json:"region_id"`
	} `json:"managed_derp"`
}

// Discover fetches a configured HTTPS origin's managed DERP capability. A nil
// client and nil error mean the origin only supports the Hyper relay.
func Discover(ctx context.Context, origin, accessKey string, owner relaycrypto.Signer) (*Client, error) {
	origin, err := normalizeOrigin(origin)
	if err != nil {
		return nil, err
	}
	accessKey = strings.TrimSpace(accessKey)
	httpClient := &http.Client{
		Timeout: requestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var doc discoveryDocument
	status, err := getJSON(ctx, httpClient, origin+discoveryPath, accessKey, &doc)
	if err != nil {
		if errors.Is(err, errInvalidResponse) {
			return nil, errInvalidSetup
		}
		return nil, err
	}
	switch status {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusGone:
		return nil, nil
	case http.StatusOK:
		if doc.Version != 1 {
			return nil, errInvalidSetup
		}
	default:
		return nil, responseError(status)
	}
	managed := doc.Managed
	if managed == nil {
		return nil, nil
	}
	if !validEndpointPath(managed.MapPath) || !validEndpointPath(managed.EnrollmentPath) ||
		managed.MapPath == managed.EnrollmentPath || managed.RegionID < 900 || managed.RegionID > 999 {
		return nil, errInvalidSetup
	}
	if accessKey == "" {
		return nil, errMissingKey
	}
	if owner == nil {
		return nil, errInvalidRequest
	}
	var derpMap tailcfg.DERPMap
	status, err = getJSON(ctx, httpClient, origin+managed.MapPath, "", &derpMap)
	if err != nil {
		if errors.Is(err, errInvalidResponse) {
			return nil, errInvalidMap
		}
		return nil, err
	}
	if status != http.StatusOK {
		return nil, responseError(status)
	}
	region := derpMap.Regions[managed.RegionID]
	if len(derpMap.Regions) != 1 || derpMap.HomeParams != nil || !validRegion(region) || region.RegionID != managed.RegionID {
		return nil, errInvalidMap
	}
	return &Client{
		http: httpClient, origin: origin, accessKey: accessKey, owner: owner,
		enrollment: managed.EnrollmentPath, region: region,
		leases: make(map[registrationKey]lease), inflight: make(map[registrationKey]*registrationAttempt),
	}, nil
}

func normalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", errInvalidOrigin
	}
	if p := u.Port(); p != "" {
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return "", errInvalidOrigin
		}
	}
	origin, err := relaycrypto.NormalizeRelayOrigin(raw)
	if err != nil {
		return "", errInvalidOrigin
	}
	return origin, nil
}

func validEndpointPath(value string) bool {
	if len(value) < 2 || len(value) > 512 || value[0] != '/' || path.Clean(value) != value {
		return false
	}
	for _, r := range value {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/-._~", r) {
			return false
		}
	}
	return true
}

func validRegion(region *tailcfg.DERPRegion) bool {
	return region != nil && region.RegionID.IsValid() && !region.NoMeasureNoHome &&
		len(region.Nodes) == 1 && validNode(region.Nodes[0], region.RegionID)
}

func validNode(node *tailcfg.DERPNode, id tailcfg.DERPRegionID) bool {
	return node != nil && node.RegionID == id && node.Name != "" && validHostname(node.HostName) &&
		node.DERPPort >= 0 && node.DERPPort <= 65535 && node.STUNPort >= -1 && node.STUNPort <= 65535 &&
		!node.InsecureForTests && node.CertName == "" && node.IPv4 == "" && node.IPv6 == "" &&
		!node.STUNOnly && node.STUNTestIP == "" && !node.CanPort80
}

func validHostname(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil || len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(strings.ToLower(host), ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789-", r) {
				return false
			}
		}
	}
	return true
}

// Region returns a copy of the region verified during discovery.
func (c *Client) Region() *tailcfg.DERPRegion { return c.region.Clone() }

// Origin returns the canonical HTTPS origin for private transport state.
func (c *Client) Origin() string { return c.origin }

// MatchesRegion checks the effective endpoints carried by a Tailcat address.
// Tailcat replaces the original region ID when encoding an embedded region.
func (c *Client) MatchesRegion(region *tailcfg.DERPRegion) bool {
	if !validRegion(region) {
		return false
	}
	configured, candidate := c.region.Nodes[0], region.Nodes[0]
	return strings.EqualFold(configured.HostName, candidate.HostName) &&
		effectivePort(configured.DERPPort, 443) == effectivePort(candidate.DERPPort, 443) &&
		effectivePort(configured.STUNPort, 3478) == effectivePort(candidate.STUNPort, 3478)
}

func effectivePort(port, defaultPort int) int {
	if port == 0 {
		return defaultPort
	}
	return port
}

func getJSON(ctx context.Context, client *http.Client, endpoint, accessKey string, dst any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return 0, errInvalidRequest
	}
	if accessKey != "" {
		req.Header.Set(accessKeyHeader, accessKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, transportError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, decodeJSON(resp.Body, maxDocument, dst)
}

func decodeJSON(body io.Reader, limit int64, dst any) error {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return transportError(err)
	}
	if int64(len(data)) > limit || json.Unmarshal(data, dst) != nil {
		return errInvalidResponse
	}
	return nil
}

func transportError(err error) statusError {
	var tlsErr *tls.CertificateVerificationError
	var netErr net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return errCancelled
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return errTimeout
	case errors.As(err, &tlsErr):
		return errTLS
	default:
		return errUnavailable
	}
}

func responseError(status int) statusError {
	switch {
	case status == http.StatusUnauthorized:
		return errUnauthorized
	case status == http.StatusForbidden:
		return errDenied
	case status == http.StatusConflict:
		return errConflict
	case status == http.StatusTooManyRequests:
		return errLimited
	case status >= 300 && status < 400:
		return errRedirect
	case status >= 500:
		return errUnavailable
	default:
		return errInvalidResponse
	}
}
