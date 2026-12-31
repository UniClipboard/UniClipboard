package localcontent

import (
	"context"
	"io"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
)

// OpenReceived resolves the receipt again at download time. Both HTTP
// interfaces must reject a dismissed receipt even if its content still exists.
func OpenReceived(ctx context.Context, e *engine.Engine, id api.ReceiptID, part int) (api.PartDescriptor, io.ReadCloser, error) {
	receipts, err := e.ListReceived(ctx)
	if err != nil {
		return api.PartDescriptor{}, nil, err
	}
	for _, r := range receipts {
		if r.ReceiptID != id {
			continue
		}
		if part < 0 || part >= len(r.Content.Parts) {
			return api.PartDescriptor{}, nil, &engine.Error{Code: api.CodeNotFound, Message: "no such part"}
		}
		held, err := e.RetainContent(ctx, r.Content.ID)
		if err != nil {
			return api.PartDescriptor{}, nil, err
		}
		p := held.Content.Parts[part]
		release := func() { _ = e.ReleaseContent(context.Background(), held.LeaseID) }
		reader, err := e.ReadContent(ctx, held.LeaseID, p.ID)
		if err != nil {
			release()
			return api.PartDescriptor{}, nil, err
		}
		return p, Releasing{reader, release}, nil
	}
	return api.PartDescriptor{}, nil, &engine.Error{Code: api.CodeNotFound, Message: "receipt expired or absent"}
}

// Releasing closes the stream before releasing its backing lease.
type Releasing struct {
	io.ReadCloser
	Release func()
}

func (r Releasing) Close() error {
	err := r.ReadCloser.Close()
	r.Release()
	return err
}
