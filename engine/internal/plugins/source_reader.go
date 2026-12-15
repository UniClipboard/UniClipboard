package plugins

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/plugin"
)

// InvocationSource serves bounded, revocable part reads to one action or
// enrichment call without retaining a reference to the running node.
type InvocationSource struct {
	Store  atomic.Pointer[content.Store]
	Ctx    context.Context
	Grants *Source
	Lease  api.LeaseID
	Meta   plugin.Item
	Desc   []api.PartDescriptor
	Enrich bool
}

func (c *InvocationSource) Item() plugin.Item { return c.Meta }

func (c *InvocationSource) Parts() []plugin.ActionPart {
	if c.Enrich && len(c.Desc) == 0 {
		return nil
	}
	out := make([]plugin.ActionPart, len(c.Desc))
	for i, p := range c.Desc {
		out[i] = plugin.ActionPart{MIME: p.MIME, File: p.Kind == api.PartFile, Name: p.Name, Size: p.Size}
	}
	return out
}

func mergeContexts(parent, caller context.Context) (context.Context, func()) {
	if caller == nil {
		return parent, func() {}
	}
	ctx, cancel := context.WithCancelCause(parent)
	stop := context.AfterFunc(caller, func() { cancel(context.Cause(caller)) })
	return ctx, func() { stop(); cancel(nil) }
}

// OpenPart reserves a slot before host I/O and ties reader lifetime to both contexts.
func (c *InvocationSource) OpenPart(ctx context.Context, index int) (io.ReadCloser, error) {
	cs := c.Store.Load()
	if err := c.Grants.Reserve(c.Ctx, index); err != nil {
		return nil, err
	}
	part := c.Desc[index]
	merged, stop := mergeContexts(c.Ctx, ctx)
	rc, err := cs.Read(merged, c.Lease, part.ID)
	if err != nil {
		c.Grants.Failed(content.SourceErr(c.Ctx, err))
		stop()
		c.Grants.Release()
		return nil, err
	}
	reader := &actionReader{Reader: rc, ctx: merged, remaining: part.Size}
	reader.record = func(err error) {
		if merged.Err() == nil {
			c.Grants.Failed(content.SourceErr(c.Ctx, err))
		}
	}
	reader.close = func() error {
		stop()
		defer c.Grants.Release()
		return rc.Close()
	}
	reader.unlink = context.AfterFunc(merged, reader.revoke)
	if c.Enrich && rc.CanReadAt() {
		return &actionReaderAt{actionReader: reader, cr: rc}, nil
	}
	return reader, nil
}

type actionReader struct {
	io.Reader
	readMu    sync.Mutex
	ctx       context.Context
	remaining int64
	record    func(error)
	close     func() error
	unlink    func() bool
	once      sync.Once
	err       error
}

func (r *actionReader) Read(b []byte) (int, error) {
	r.readMu.Lock()
	defer r.readMu.Unlock()
	n, err := r.Reader.Read(b)
	if err != nil && r.ctx.Err() != nil {
		return n, r.ctx.Err()
	}
	r.remaining -= int64(n)
	switch {
	case r.remaining < 0:
		r.record(fault.New(api.CodeSourceChanged, "source size changed"))
	case err == io.EOF && r.remaining != 0:
		r.record(io.ErrUnexpectedEOF)
	case err != nil && err != io.EOF:
		failure := content.SourceErr(r.ctx, err)
		r.record(failure)
		return n, failure
	}
	return n, err
}

func (r *actionReader) revoke() { r.once.Do(func() { r.err = r.close() }) }

func (r *actionReader) Close() error {
	if r.unlink != nil {
		r.unlink()
	}
	r.revoke()
	return r.err
}

type actionReaderAt struct {
	*actionReader
	cr *content.Reader
}

func (r *actionReaderAt) ReadAt(b []byte, off int64) (int, error) {
	r.readMu.Lock()
	defer r.readMu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.cr.ReadAt(b, off)
	if err != nil && r.ctx.Err() != nil {
		return n, r.ctx.Err()
	}
	if err != nil && !errors.Is(err, io.EOF) {
		failure := content.SourceErr(r.ctx, err)
		r.record(failure)
		return n, failure
	}
	return n, err
}
