package relay

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

// CreateRejected distinguishes a definite refusal from an ambiguous create.
// A conflict can refer to an existing reservation that still needs cleanup.
func CreateRejected(err error) bool {
	var failure *relayclient.Error
	return errors.As(err, &failure) && failure.Status >= http.StatusBadRequest &&
		failure.Status < http.StatusInternalServerError && failure.Status != http.StatusConflict
}

// Upload binds the grants returned by a create request to its one destination.
// For a shared upload the destination is the original anchor until publication.
type Upload struct {
	client *relayclient.Client
	target relayclient.SharedDelivery
	grants map[int]*relayclient.ChunkUploadGrant
}

func NewUpload(client *relayclient.Client, target relayclient.SharedDelivery, grants []relayclient.ChunkUploadGrant) *Upload {
	u := &Upload{client: client, target: target, grants: make(map[int]*relayclient.ChunkUploadGrant, len(grants))}
	for i := range grants {
		u.grants[grants[i].Index] = &grants[i]
	}
	return u
}

func (u *Upload) shared() bool { return u.target.Envelope.V == relaycrypto.SharedVersion }

// Source reads immutable ciphertext. The caller keeps it alive until Run returns.
type Source interface {
	ReadChunk(index int) ([]byte, error)
}

func (u *Upload) put(ctx context.Context, chunks *Chunks, index int, src Source) error {
	data, err := src.ReadChunk(index)
	if err != nil {
		return err
	}
	d := u.target
	if u.shared() {
		// The shared protocol retries a lost commit reply without another PUT.
		return u.client.UploadSharedChunk(ctx, d, index, data, u.grants[index])
	}
	if err := u.client.PutChunk(ctx, d.MailboxID, d.DeliveryToken, d.Envelope.TransferID, index, data, u.grants[index]); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	chunks.committing(index)
	return u.client.CommitChunk(ctx, d.MailboxID, d.DeliveryToken, d.Envelope.TransferID, index)
}

const CleanupTimeout = 2 * time.Second

var ErrReservation = errors.New("invalid reserved Relay plan")

// Create chooses a negotiated wire format. Install the cancellation handle
// before issuing a reservation since a lost response may hide a live transfer.
func Create(ctx context.Context, cli *relayclient.Client, d relayclient.SharedDelivery, src Source, prep *relayclient.CreatePreparation, cleanup func(func()), hedged, text bool) (relayclient.CreateTransferResponse, error) {
	env := d.Envelope
	if hedged {
		if env.TotalChunks != 1 || cleanup == nil {
			return relayclient.CreateTransferResponse{}, ErrReservation
		}
		cleanup(func() {
			c, cancel := context.WithTimeout(context.Background(), CleanupTimeout)
			defer cancel()
			_ = cli.CancelReservedTransfer(c, d.MailboxID, d.DeliveryToken, env.TransferID)
		})
		resp, err := cli.CreateReservedTransfer(ctx, d.MailboxID, d.DeliveryToken, env, prep)
		if CreateRejected(err) {
			cleanup(nil)
		}
		return resp, err
	}
	if env.TotalChunks == 1 {
		inline, hasInline := cli.InlineMaxBytes()
		direct, hasDirect := cli.DirectMaxBytes()
		useInline := text && hasInline && inline > 0 && env.TotalCiphertextBytes <= inline
		if useInline || hasDirect && direct > 0 && env.TotalCiphertextBytes <= direct {
			data, err := src.ReadChunk(0)
			if err != nil {
				return relayclient.CreateTransferResponse{}, err
			}
			if useInline {
				return cli.CreateTransferInline(ctx, d.MailboxID, d.DeliveryToken, env, data, prep)
			}
			return cli.CreateTransferDirect(ctx, d.MailboxID, d.DeliveryToken, env, data, prep)
		}
	}
	return cli.CreateTransfer(ctx, d.MailboxID, d.DeliveryToken, env, prep)
}
