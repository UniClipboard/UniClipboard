package api

import (
	"context"
	"net/http"
)

// ExternalAPIToken carries the credential only on its explicit owner-only
// management route.
type ExternalAPIToken struct {
	Token string `json:"token"`
}

func (c *Client) ExternalAPIToken(ctx context.Context) (out ExternalAPIToken, err error) {
	err = c.do(ctx, http.MethodGet, "/v1/external-api/token", nil, &out)
	return
}

func (c *Client) EnsureExternalAPIToken(ctx context.Context) (out ExternalAPIToken, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/external-api/token", nil, &out)
	return
}

func (c *Client) RotateExternalAPIToken(ctx context.Context) (out ExternalAPIToken, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/external-api/token/rotate", nil, &out)
	return
}
