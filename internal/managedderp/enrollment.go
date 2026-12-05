package managedderp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"tailscale.com/types/key"

	"github.com/uniclipboard/unic/internal/relaycrypto"
)

// Role is how the enrolled Tailcat key participates in DERP.
type Role string

const (
	RoleListener Role = "listener"
	RoleDialer   Role = "dialer"
)

const (
	maxRegistrationResponse = 4 << 10
	maxCachedLeases         = 256
	maxParallelRegistration = 16
	maintainRetryInitial    = time.Second
	maintainRetryMax        = 30 * time.Second
)

type registrationKey struct {
	node key.NodePublic
	role Role
}

func (r registrationKey) valid() bool {
	return !r.node.IsZero() && (r.role == RoleListener || r.role == RoleDialer)
}

type lease struct {
	expiresAt time.Time
	refreshAt time.Time
}

type registrationAttempt struct {
	done  chan struct{}
	lease lease
	err   error
}

// Enroll registers a Tailcat key before it can create a DERP connection.
// A valid lease still permits connects during a transient renewal failure.
func (c *Client) Enroll(ctx context.Context, node key.NodePublic, role Role) error {
	registered, err := c.enroll(ctx, registrationKey{node: node, role: role})
	if ctx.Err() == nil && registered.expiresAt.After(time.Now()) && retryable(err) {
		return nil
	}
	return err
}

// Maintain renews a lease until the caller cancels ctx. The optional report
// callback receives the first result and later changes, including recovery.
func (c *Client) Maintain(ctx context.Context, node key.NodePublic, role Role, report func(error)) {
	id := registrationKey{node: node, role: role}
	retry := maintainRetryInitial
	lastCode := ""
	first := true
	for ctx.Err() == nil {
		registered, err := c.enroll(ctx, id)
		if ctx.Err() != nil {
			return
		}
		code := Code(err)
		if report != nil && (first || code != lastCode) {
			report(err)
		}
		lastCode, first = code, false
		delay := time.Until(registered.refreshAt)
		if err != nil {
			delay = retry
			retry = min(retry*2, maintainRetryMax)
		} else {
			retry = maintainRetryInitial
		}
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return
		}
	}
}

func retryable(err error) bool {
	return errors.Is(err, errTimeout) || errors.Is(err, errUnavailable) || errors.Is(err, errLimited)
}

func (c *Client) enroll(ctx context.Context, id registrationKey) (lease, error) {
	if !id.valid() {
		return lease{}, errInvalidRequest
	}
	if err := ctx.Err(); err != nil {
		return lease{}, transportError(err)
	}
	c.mu.Lock()
	cached := c.leases[id]
	if time.Now().Before(cached.refreshAt) {
		c.mu.Unlock()
		return cached, nil
	}
	attempt := c.inflight[id]
	if attempt == nil {
		if len(c.inflight) >= maxParallelRegistration {
			c.mu.Unlock()
			return cached, errLimited
		}
		attempt = &registrationAttempt{done: make(chan struct{}), lease: cached}
		c.inflight[id] = attempt
		// Bound the shared request with the HTTP client timeout. A departing
		// waiter must not cancel enrollment for other concurrent dials.
		go c.completeRegistration(context.WithoutCancel(ctx), id, attempt)
	}
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return lease{}, transportError(ctx.Err())
	case <-attempt.done:
		if err := ctx.Err(); err != nil {
			return lease{}, transportError(err)
		}
		return attempt.lease, attempt.err
	}
}

func (c *Client) completeRegistration(ctx context.Context, id registrationKey, attempt *registrationAttempt) {
	registered, err := c.requestEnrollment(ctx, id)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		c.remember(id, registered)
		attempt.lease = registered
	} else if !retryable(err) {
		delete(c.leases, id)
		attempt.lease = lease{}
	}
	attempt.err = err
	delete(c.inflight, id)
	close(attempt.done)
}

// remember keeps local state bounded even if a relay issues unlimited leases.
// The caller holds c.mu.
func (c *Client) remember(id registrationKey, registered lease) {
	if _, exists := c.leases[id]; !exists && len(c.leases) >= maxCachedLeases {
		var oldest registrationKey
		var expiry time.Time
		for candidate, cached := range c.leases {
			if expiry.IsZero() || cached.expiresAt.Before(expiry) {
				oldest, expiry = candidate, cached.expiresAt
			}
		}
		delete(c.leases, oldest)
	}
	c.leases[id] = registered
}

func (c *Client) requestEnrollment(ctx context.Context, id registrationKey) (lease, error) {
	body, err := json.Marshal(struct {
		NodeKey string `json:"node_key"`
		Role    Role   `json:"role"`
	}{NodeKey: id.node.String(), Role: id.role})
	if err != nil {
		return lease{}, errInvalidRequest
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+c.enrollment, bytes.NewReader(body))
	if err != nil {
		return lease{}, errInvalidRequest
	}
	owner, err := relaycrypto.SignOwnerAuth(c.owner, c.origin, req.Method, req.URL.RequestURI(), body, time.Now(), "")
	if err != nil {
		return lease{}, errInvalidRequest
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(accessKeyHeader, c.accessKey)
	req.Header.Set("X-Unic-PubKey", owner.PubKey)
	req.Header.Set("X-Unic-Timestamp", owner.Timestamp)
	req.Header.Set("X-Unic-Nonce", owner.Nonce)
	req.Header.Set("X-Unic-Sig", owner.Sig)
	resp, err := c.http.Do(req)
	if err != nil {
		return lease{}, transportError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return lease{}, responseError(resp.StatusCode)
	}
	var reply struct {
		ID        string    `json:"registration_id"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := decodeJSON(resp.Body, maxRegistrationResponse, &reply); err != nil {
		return lease{}, err
	}
	now := time.Now()
	remaining := reply.ExpiresAt.Sub(now)
	_, offset := reply.ExpiresAt.Zone()
	if !validRegistrationID(reply.ID) || offset != 0 || remaining <= 0 || remaining > 25*time.Hour {
		return lease{}, errInvalidResponse
	}
	return lease{expiresAt: reply.ExpiresAt, refreshAt: now.Add(3 * remaining / 5)}, nil
}

func validRegistrationID(id string) bool {
	return len(id) <= 128 && !strings.Contains(id, "/") && validEndpointPath("/"+id)
}
