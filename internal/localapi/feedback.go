package api

import (
	"context"
	"net/http"
)

// EventCopyFeedback carries only a short-lived correlation ID. It grants no access.
const EventCopyFeedback = "desktop-copy-feedback"

// CopyFeedback is accessible only on the profile's private socket.
// Pixels are premultiplied RGBA, packed without padding.
type CopyFeedback struct {
	Kind          string `json:"kind"`
	Count         int    `json:"count,omitempty"`
	Bytes         int64  `json:"bytes,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	PreviewWidth  int    `json:"preview_width,omitempty"`
	PreviewHeight int    `json:"preview_height,omitempty"`
	Pixels        []byte `json:"pixels,omitempty"`
}

func (c *Client) CopyFeedback(ctx context.Context, id string) (out CopyFeedback, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/desktop/clipboard/feedback", id, &out)
	return
}
