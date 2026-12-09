package pluginproc

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const maxImportParts = 4096
const maxImportPartBytes = 4 << 30

type importM struct{ p *Proxy }

type importCursorState struct {
	opened    bool
	total     int64
	count     int64
	next      string
	done      bool
	failed    bool
	seen      map[string]bool
	include   bool
	copyFiles bool
}

type importCollector struct {
	ctx     context.Context
	dir     string
	include bool
	mu      sync.Mutex
	streams map[uint64]*importStream
	total   uint64
}

type importStream struct {
	desc rpc.StreamDesc
	path string
	done chan struct{}
	err  error
}

func (m importM) OpenImport(ctx context.Context, in plugin.ImportOpen) (plugin.ImportPreview, error) {
	p := m.p
	p.importMu.Lock()
	defer p.importMu.Unlock()
	if p.importState.opened {
		return plugin.ImportPreview{}, rpc.NewError(rpc.CodeInvalidState)
	}
	if in.SourcePath == "" || in.WorkDir == "" || in.WorkDir != p.spec.Dir {
		return plugin.ImportPreview{}, rpc.NewError(rpc.CodeInvalidArgument)
	}
	s := p.current()
	if s == nil {
		return plugin.ImportPreview{}, ErrUnavailable
	}
	var out rpc.ImportPreview
	_, err := s.conn.Call(ctx, rpc.CallOptions{Method: rpc.MethodOpenImport, Timeout: p.callTimeout(ctx, 5*time.Minute), Params: rpc.ImportOpen(in)}, &out)
	if err != nil {
		return plugin.ImportPreview{}, err
	}
	if out.SourceID == "" || len(out.SourceID) > 256 || !utf8.ValidString(out.SourceID) || out.SchemaID == "" || len(out.SchemaID) > 128 || !utf8.ValidString(out.SchemaID) || out.Total >= 1<<63 {
		return plugin.ImportPreview{}, rpc.NewError(rpc.CodeInvalidState)
	}
	p.importState = importCursorState{opened: true, total: int64(out.Total), seen: map[string]bool{}}
	return plugin.ImportPreview{SourceID: out.SourceID, SchemaID: out.SchemaID, Total: int64(out.Total)}, nil
}

func (m importM) NextImport(ctx context.Context, in plugin.ImportNext) (plugin.ImportRecord, error) {
	p := m.p
	p.importMu.Lock()
	defer p.importMu.Unlock()
	state := &p.importState
	if err := state.prepare(in); err != nil {
		return plugin.ImportRecord{}, err
	}
	s := p.current()
	if s == nil {
		return plugin.ImportRecord{}, ErrUnavailable
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	col := &importCollector{ctx: callCtx, dir: p.spec.Dir, include: in.IncludeContent, streams: map[uint64]*importStream{}}
	var out rpc.ImportRecord
	id, err := s.conn.Call(callCtx, rpc.CallOptions{Method: rpc.MethodNextImport, Timeout: p.callTimeout(ctx, 10*time.Minute),
		Build: func(id uint64) (any, error) {
			s.imports.Store(id, col)
			return rpc.ImportNext(in), nil
		}}, &out)
	defer s.imports.Delete(id)
	defer s.conn.ReleaseRoot(id)
	if err != nil {
		state.failed = true
		cancel()
		col.cleanup()
		return plugin.ImportRecord{}, err
	}
	if err := validateImportResponse(in, out, col, state); err != nil {
		state.failed = true
		cancel()
		col.cleanup()
		return plugin.ImportRecord{}, err
	}
	result, err := materializeImportRecord(ctx, out, col)
	if err != nil {
		state.failed = true
		cancel()
		col.cleanup()
		return plugin.ImportRecord{}, err
	}
	state.next = out.NextCursor
	state.done = out.Done
	if !out.Done {
		state.count++
		state.seen[out.NextCursor] = true
	}
	return result, nil
}

func (state *importCursorState) prepare(in plugin.ImportNext) error {
	if !state.opened || state.failed || in.Cursor != state.next || len(in.Cursor) > 256 || !utf8.ValidString(in.Cursor) {
		return rpc.NewError(rpc.CodeInvalidArgument)
	}
	if state.done && in.Cursor != "" {
		return rpc.NewError(rpc.CodeInvalidState)
	}
	if in.Cursor == "" {
		if state.count > 0 && !state.done {
			return rpc.NewError(rpc.CodeInvalidState)
		}
		state.count, state.done, state.seen = 0, false, map[string]bool{}
		state.include, state.copyFiles = in.IncludeContent, in.CopyFiles
	} else if in.IncludeContent != state.include || in.CopyFiles != state.copyFiles {
		return rpc.NewError(rpc.CodeInvalidArgument)
	}
	return nil
}

func materializeImportRecord(ctx context.Context, out rpc.ImportRecord, col *importCollector) (record plugin.ImportRecord, err error) {
	record = plugin.ImportRecord{NextCursor: out.NextCursor, Done: out.Done, RecordID: out.RecordID,
		CreatedAtMs: int64(out.CreatedAtMs), UpdatedAtMs: int64(out.UpdatedAtMs), Tags: slices.Clone(out.Tags),
		SourceApplication: out.SourceApplication.Clone(), Status: out.Status}
	defer func() {
		if err != nil {
			for _, part := range record.Parts {
				if part.Reader != nil {
					_ = part.Reader.Close()
				}
			}
		}
	}()
	for _, part := range out.Parts {
		item := plugin.ImportPart{Kind: part.Kind, MIME: part.MIME, Name: part.Name, Size: int64(part.Size)}
		if part.Stream != nil {
			stream := col.get(uint64(part.Stream.StreamID))
			select {
			case <-stream.done:
			case <-ctx.Done():
				return record, ctx.Err()
			}
			if stream.err != nil {
				return record, rpc.NewError(rpc.CodeUnavailable)
			}
			f, openErr := os.Open(stream.path)
			if openErr != nil {
				return record, rpc.NewError(rpc.CodeUnavailable)
			}
			item.Reader = &importFile{File: f, path: stream.path}
		}
		record.Parts = append(record.Parts, item)
	}
	return record, nil
}

func (m importM) CloseImport(ctx context.Context) error {
	p := m.p
	p.importMu.Lock()
	defer p.importMu.Unlock()
	if !p.importState.opened {
		return nil
	}
	p.importState = importCursorState{}
	s := p.current()
	if s == nil {
		return ErrUnavailable
	}
	_, err := s.conn.Call(ctx, rpc.CallOptions{Method: rpc.MethodCloseImport, Timeout: p.callTimeout(ctx, p.opts.StopTimeout), Params: rpc.Empty{}}, nil)
	return err
}

func validateImportResponse(in plugin.ImportNext, out rpc.ImportRecord, col *importCollector, state *importCursorState) error {
	col.mu.Lock()
	defer col.mu.Unlock()
	if out.Done {
		if out.NextCursor != "" || out.RecordID != "" || out.CreatedAtMs != 0 || out.UpdatedAtMs != 0 ||
			len(out.Tags) != 0 || out.SourceApplication != nil || out.Status != "" || len(out.Parts) != 0 ||
			len(col.streams) != 0 || state.count != state.total {
			return rpc.NewError(rpc.CodeInvalidState)
		}
		return nil
	}
	if out.NextCursor == "" || out.NextCursor == in.Cursor || len(out.NextCursor) > 256 || !utf8.ValidString(out.NextCursor) || state.seen[out.NextCursor] ||
		out.RecordID == "" || len(out.RecordID) > 256 || !utf8.ValidString(out.RecordID) ||
		out.CreatedAtMs >= 1<<63 || out.UpdatedAtMs >= 1<<63 || out.UpdatedAtMs < out.CreatedAtMs ||
		out.SourceApplication.Validate() != nil || state.count >= state.total || len(out.Parts) > maxImportParts {
		return rpc.NewError(rpc.CodeInvalidState)
	}
	switch out.Status {
	case plugin.ImportReady:
		if len(out.Parts) == 0 {
			return rpc.NewError(rpc.CodeInvalidState)
		}
	case plugin.ImportUnsupported, plugin.ImportMissing, plugin.ImportOversized, plugin.ImportChanged:
		if len(out.Parts) != 0 {
			return rpc.NewError(rpc.CodeInvalidState)
		}
	default:
		return rpc.NewError(rpc.CodeInvalidState)
	}
	return validateImportParts(in, out, col)
}

func validateImportParts(in plugin.ImportNext, out rpc.ImportRecord, col *importCollector) error {
	if !in.IncludeContent && len(col.streams) != 0 || out.Status != plugin.ImportReady && len(col.streams) != 0 {
		return rpc.NewError(rpc.CodeInvalidState)
	}
	seenStreams := map[uint64]bool{}
	var total uint64
	for _, part := range out.Parts {
		if part.Kind != "rep" && part.Kind != "file" || part.Kind == "rep" && (part.Name != "" || part.Size == 0) ||
			part.Kind == "file" && (strings.TrimSpace(part.Name) == "" || strings.ContainsAny(part.Name, "/\\\x00") || part.Name == "." || part.Name == "..") ||
			part.MIME == "" || len(part.MIME) > 128 || !utf8.ValidString(part.MIME) ||
			len(part.Name) > 255 || !utf8.ValidString(part.Name) || part.Size > maxImportPartBytes {
			return rpc.NewError(rpc.CodeInvalidState)
		}
		total += uint64(part.Size)
		if total > maxImportPartBytes {
			return rpc.NewError(rpc.CodeLimitExceeded)
		}
		if in.IncludeContent {
			if part.Stream == nil || part.Stream.Purpose != rpc.PurposeImportPart || part.Stream.Size != part.Size ||
				seenStreams[uint64(part.Stream.StreamID)] || col.streams[uint64(part.Stream.StreamID)] == nil {
				return rpc.NewError(rpc.CodeInvalidState)
			}
			seenStreams[uint64(part.Stream.StreamID)] = true
		} else if part.Stream != nil {
			return rpc.NewError(rpc.CodeInvalidState)
		}
	}
	if len(seenStreams) != len(col.streams) {
		return rpc.NewError(rpc.CodeInvalidState)
	}
	return nil
}

func (p *Proxy) openImportStream(s *session, c *rpc.Call, d rpc.StreamDesc) (any, error) {
	v, ok := s.imports.Load(c.Parent)
	if !ok || d.Purpose != rpc.PurposeImportPart {
		return nil, rpc.NewError(rpc.CodePermission)
	}
	col := v.(*importCollector)
	col.mu.Lock()
	if !col.include || col.ctx.Err() != nil || len(col.streams) >= maxImportParts || uint64(d.Size) > maxImportPartBytes ||
		uint64(d.Size) > maxImportPartBytes-col.total || col.streams[uint64(d.StreamID)] != nil {
		col.mu.Unlock()
		return nil, rpc.NewError(rpc.CodeLimitExceeded)
	}
	f, err := os.CreateTemp(col.dir, "import-part-*")
	if err != nil {
		col.mu.Unlock()
		return nil, rpc.NewError(rpc.CodeUnavailable)
	}
	stream := &importStream{desc: d, path: f.Name(), done: make(chan struct{})}
	col.streams[uint64(d.StreamID)] = stream
	col.total += uint64(d.Size)
	col.mu.Unlock()
	rs, err := c.Conn.Expect(col.ctx, c.Parent, d, maxImportPartBytes)
	if err != nil {
		_ = f.Close()
		_ = os.Remove(stream.path)
		col.mu.Lock()
		delete(col.streams, uint64(d.StreamID))
		col.total -= uint64(d.Size)
		col.mu.Unlock()
		close(stream.done)
		return nil, err
	}
	go func() {
		n, copyErr := io.Copy(f, rs)
		closeErr := f.Close()
		_ = rs.Close()
		if copyErr != nil || closeErr != nil || uint64(n) != uint64(d.Size) {
			stream.err = errors.New("incomplete import stream")
			_ = os.Remove(stream.path)
		}
		close(stream.done)
	}()
	return rpc.Empty{}, nil
}

func (c *importCollector) get(id uint64) *importStream {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.streams[id]
}

func (c *importCollector) cleanup() {
	c.mu.Lock()
	streams := make([]*importStream, 0, len(c.streams))
	for _, stream := range c.streams {
		streams = append(streams, stream)
	}
	c.mu.Unlock()
	for _, stream := range streams {
		<-stream.done
		_ = os.Remove(stream.path)
	}
}

type importFile struct {
	*os.File
	path string
	once sync.Once
}

func (f *importFile) Close() error {
	var err error
	f.once.Do(func() { err = f.File.Close(); _ = os.Remove(f.path) })
	return err
}
