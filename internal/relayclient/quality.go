package relayclient

import (
	"context"
	"errors"

	"github.com/uniclipboard/unic/internal/syncdiag"
)

// Node is based on the bound control origin, never the storage provider,
// recommended region or client location.
func Node(origin string, official bool) string {
	switch origin {
	case DefaultURL:
		return "global"
	case "https://relay.unic.z2blog.com":
		return "cn"
	case "":
		return "unknown"
	}
	if official {
		return "unknown"
	}
	return "self_hosted"
}

func (c *Client) Quality() syncdiag.Relay { return c.quality }

func Result(err error) string {
	if err == nil {
		return "succeeded"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if e, ok := errors.AsType[*Error](err); ok {
		switch {
		case e.diagnosticCode == "timeout" || e.Status == 408 || e.Status == 504:
			return "timeout"
		case e.diagnosticCode == "auth_unavailable" || e.Status == 401 || e.Status == 403:
			return "auth"
		case e.Status == 413 || e.Status == 429:
			return "limited"
		case e.Code == "cancelled":
			return "cancelled"
		}
	}
	return "failed"
}

func (c *Client) measure(phase string, size int64) func(*error) {
	span := c.quality.Start()
	return func(err *error) { span.End(phase, Result(*err), size) }
}

func (c *Client) refresh(ctx context.Context, key string) bool {
	span := c.quality.Start()
	rotated := c.onAuthFailure(ctx, key)
	result := "auth"
	if rotated {
		result = "succeeded"
	} else if ctx.Err() != nil {
		result = Result(ctx.Err())
	}
	span.End("refresh", result, 0)
	return rotated
}
