package relayclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/uniclipboard/unic/internal/relaycrypto"
)

type SharedDelivery struct {
	MailboxID     string               `json:"mailbox_id"`
	DeliveryToken string               `json:"delivery_token"`
	Envelope      relaycrypto.Envelope `json:"envelope"`
}

type SharedPublishResult struct {
	Delivered []string          `json:"delivered"`
	Rejected  map[string]string `json:"rejected"`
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

func (c *Client) CreateSharedTransfer(ctx context.Context, deliveries []SharedDelivery) (_ CreateTransferResponse, err error) {
	defer c.measure("create", 0)(&err)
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
	return c.retryShared(ctx, func() error {
		return c.commitChunk(ctx, base, anchor.DeliveryToken, index)
	})
}

func (c *Client) WithdrawSharedDelivery(ctx context.Context, mailboxID, token, transferID string) error {
	return c.retryShared(ctx, func() error {
		return c.deleteTransferAsSender(ctx, mailboxID, token, transferID, sharedCancelHeader)
	})
}

// PublishSharedTransfer returns the latest confirmed outcomes even if publication
// is still pending. Replaying the frozen request never creates another upload.
func (c *Client) PublishSharedTransfer(ctx context.Context, anchor SharedDelivery, exclude []string) (_ SharedPublishResult, retErr error) {
	defer c.measure("publish", 0)(&retErr)
	path := sharedTransfersPath(anchor.MailboxID) + "/" + anchor.Envelope.TransferID + "/publish"
	body, err := json.Marshal(struct {
		Exclude []string `json:"exclude"`
	}{Exclude: exclude})
	if err != nil {
		return SharedPublishResult{}, &Error{Code: "invalid_argument"}
	}
	var confirmed SharedPublishResult
	for _, delay := range [...]time.Duration{0, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second} {
		if delay != 0 {
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
				c.quality.Start().End("retry", "succeeded", 0)
			case <-ctx.Done():
				timer.Stop()
				return confirmed, ctx.Err()
			}
		}
		var snapshot SharedPublishResult
		snapshot, err = c.publishSharedOnce(ctx, path, anchor.DeliveryToken, body)
		if snapshot.Delivered != nil {
			confirmed = snapshot
		}
		if !canRetryShared(ctx, err) {
			break
		}
	}
	return confirmed, err
}

func (c *Client) postShared(ctx context.Context, path, token string, value, out any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return &Error{Code: "invalid_argument"}
	}
	// Retry the same bytes after an uncertain create response.
	return c.retryShared(ctx, func() error { return c.postSharedOnce(ctx, path, token, body, out) })
}

func (c *Client) retryShared(ctx context.Context, request func() error) error {
	err := request()
	if canRetryShared(ctx, err) {
		c.quality.Start().End("retry", "succeeded", 0)
		return request()
	}
	return err
}

func canRetryShared(ctx context.Context, err error) bool {
	var re *Error
	return ctx.Err() == nil && errors.As(err, &re) && (re.Status == 0 || re.Status >= 500)
}

func (c *Client) publishSharedOnce(ctx context.Context, path, token string, body []byte) (SharedPublishResult, error) {
	resp, err := c.sendSharedPost(ctx, path, token, body)
	if err != nil {
		return SharedPublishResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusServiceUnavailable {
		return SharedPublishResult{}, sharedHTTPError(resp)
	}
	var out struct {
		SharedPublishResult
		Error string `json:"error"`
	}
	decoded := json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&out) == nil
	valid := decoded && out.Delivered != nil && len(out.Delivered)+len(out.Rejected) <= relaycrypto.MaxSharedRecipients
	if resp.StatusCode == http.StatusServiceUnavailable {
		if valid && out.Error == "shared_publish_pending" {
			return out.SharedPublishResult, mapHTTPStatus(resp.StatusCode)
		}
		return SharedPublishResult{}, mapHTTPStatus(resp.StatusCode)
	}
	if !valid {
		return SharedPublishResult{}, &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	return out.SharedPublishResult, nil
}

func (c *Client) postSharedOnce(ctx context.Context, path, token string, body []byte, out any) error {
	resp, err := c.sendSharedPost(ctx, path, token, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return sharedHTTPError(resp)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(out); err != nil {
		return &Error{Code: "unavailable", diagnosticCode: "invalid_response"}
	}
	return nil
}

func (c *Client) sendSharedPost(ctx context.Context, path, token string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+path, bytes.NewReader(body))
	if err != nil {
		return nil, &Error{Code: "invalid_argument"}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	return c.do(req)
}

func sharedHTTPError(resp *http.Response) error {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return mapHTTPStatus(resp.StatusCode)
}
