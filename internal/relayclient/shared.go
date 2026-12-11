package relayclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/uniclipboard/unic/internal/relaycrypto"
)

type SharedDelivery struct {
	MailboxID     string               `json:"mailbox_id"`
	DeliveryToken string               `json:"delivery_token"`
	Envelope      relaycrypto.Envelope `json:"envelope"`
}

// SupportsShared checks compatibility before any mutating request.
func (c *Client) SupportsShared(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.origin+"/healthz", http.NoBody)
	if err != nil {
		return false
	}
	resp, err := c.do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode == http.StatusOK && resp.Header.Get(relaycrypto.SharedCapabilityHeader) == "1"
}

func sharedTransfersPath(mailboxID string) string {
	return "/v1/relay/mailboxes/" + mailboxID + "/shared-transfers"
}

func (c *Client) CreateSharedTransfer(ctx context.Context, deliveries []SharedDelivery) (CreateTransferResponse, error) {
	if len(deliveries) < 2 || len(deliveries) > relaycrypto.MaxSharedRecipients {
		return CreateTransferResponse{}, &Error{Code: "invalid_argument"}
	}
	anchor := deliveries[0]
	body := struct {
		Deliveries []SharedDelivery `json:"deliveries"`
	}{Deliveries: deliveries}
	var out CreateTransferResponse
	if err := c.postShared(ctx, sharedTransfersPath(anchor.MailboxID), anchor.DeliveryToken, body, &out); err != nil {
		return CreateTransferResponse{}, err
	}
	if out.TransferID != anchor.Envelope.TransferID || out.UploadMode != "presigned" {
		return CreateTransferResponse{}, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	return out, nil
}

func (c *Client) UploadSharedChunk(ctx context.Context, anchor SharedDelivery, index int, ciphertext []byte, grant *ChunkUploadGrant) error {
	base := sharedTransfersPath(anchor.MailboxID) + "/" + anchor.Envelope.TransferID
	if err := c.putChunk(ctx, base, anchor.DeliveryToken, index, ciphertext, grant); err != nil {
		return err
	}
	return retryShared(ctx, func() error {
		return c.commitChunk(ctx, base, anchor.DeliveryToken, index)
	})
}

func (c *Client) PublishSharedTransfer(ctx context.Context, anchor SharedDelivery, exclude []string) ([]string, error) {
	path := sharedTransfersPath(anchor.MailboxID) + "/" + anchor.Envelope.TransferID + "/publish"
	body := struct {
		Exclude []string `json:"exclude"`
	}{Exclude: exclude}
	var out struct {
		Delivered []string `json:"delivered"`
	}
	if err := c.postShared(ctx, path, anchor.DeliveryToken, body, &out); err != nil {
		return nil, err
	}
	if out.Delivered == nil || len(out.Delivered) > relaycrypto.MaxSharedRecipients {
		return nil, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	return out.Delivered, nil
}

func (c *Client) postShared(ctx context.Context, path, token string, value, out any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return &Error{Code: "invalid_argument"}
	}
	// Both operations freeze their request by transfer ID. Retry the same
	// bytes after uncertain responses so recovery cannot create a new debit.
	return retryShared(ctx, func() error { return c.postSharedOnce(ctx, path, token, body, out) })
}

func retryShared(ctx context.Context, request func() error) error {
	err := request()
	var re *Error
	if ctx.Err() == nil && errors.As(err, &re) && (re.Status == 0 || re.Status >= 500) {
		return request()
	}
	return err
}

func (c *Client) postSharedOnce(ctx context.Context, path, token string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+path, bytes.NewReader(body))
	if err != nil {
		return &Error{Code: "invalid_argument"}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return mapHTTPStatus(resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(out); err != nil {
		return &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	return nil
}
