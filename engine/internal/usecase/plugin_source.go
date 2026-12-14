package usecase

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/plugin"
)

// Both actions and enrichments receive the same invocation-scoped source.
// A retained callback can still read the immutable public metadata but cannot
// keep the node alive or acquire another reader after the result is sealed.
type pluginSource struct {
	engine         atomic.Pointer[Node]
	ctx            context.Context
	grants         *plugins.Source
	lease          content.LeaseID
	item           pipelineItem
	parts          []content.PartDescriptor
	originalImages bool
	enrich         bool
}

func (c *pluginSource) Item() plugin.Item { return pluginItem(c.item, c.originalImages) }

func (c *pluginSource) Parts() []plugin.ActionPart {
	if c.enrich && len(c.parts) == 0 {
		return nil
	}
	out := make([]plugin.ActionPart, len(c.parts))
	for i, p := range c.parts {
		out[i] = plugin.ActionPart{MIME: p.MIME, File: p.Kind == content.PartFile, Name: p.Name, Size: p.Size}
	}
	return out
}

// Reserve before opening so no plugin lock spans host file I/O. Closing the
// reader, ending the invocation and cancelling a read all release the same slot.
func (c *pluginSource) OpenPart(ctx context.Context, index int) (io.ReadCloser, error) {
	// The owner detaches the engine only after sealing the source.
	e := c.engine.Load()
	if err := c.grants.Reserve(c.ctx, index); err != nil {
		return nil, err
	}
	part := c.parts[index]
	merged, stop := submissionContext(c.ctx, ctx)
	rc, err := e.ReadContent(merged, c.lease, part.ID)
	if err != nil {
		c.grants.Failed(content.SourceErr(c.ctx, err))
		stop()
		c.grants.Release()
		return nil, err
	}
	reader := &actionReader{Reader: rc, ctx: merged, remaining: part.Size}
	reader.record = func(err error) {
		if merged.Err() == nil {
			c.grants.Failed(content.SourceErr(c.ctx, err))
		}
	}
	reader.close = func() error {
		stop()
		defer c.grants.Release()
		return rc.Close()
	}
	reader.unlink = context.AfterFunc(merged, reader.revoke)
	if c.enrich && rc.CanReadAt() {
		return &actionReaderAt{actionReader: reader, cr: rc}, nil
	}
	return reader, nil
}

// actionReader revokes a reader with its invocation context.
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
		r.record(fault.New(fault.SourceChanged, "source size changed"))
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

// actionReaderAt exposes io.ReaderAt for in-process enrichers when the backing
// ContentReader supports random access (e.g., local files or in-memory blobs).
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
