package plugin

import (
	"context"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin/rpc"
)

const maxImportParts = 4096
const maxImportPartBytes = 4 << 30

func (s *server) importer() (Importer, error) {
	p, ok := s.p.(Importer)
	if !ok || !slices.Equal(s.spec.Capabilities, []string{CapHistoryImporter}) {
		return nil, rpc.NewError(rpc.CodeUnsupported)
	}
	return p, nil
}

func (s *server) openImport(ctx context.Context, c *rpc.Call) (any, error) {
	p, err := s.importer()
	if err != nil {
		return nil, err
	}
	var in rpc.ImportOpen
	if rpc.Decode(c.Params, &in) != nil || in.SourcePath == "" || in.WorkDir == "" {
		return nil, rpc.NewError(rpc.CodeInvalidArgument)
	}
	if err := s.started(); err != nil {
		return nil, err
	}
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.leave()
	if s.importOpen {
		return nil, rpc.NewError(rpc.CodeInvalidState)
	}
	var preview ImportPreview
	if err := safely(func() error { var e error; preview, e = p.OpenImport(ctx, ImportOpen(in)); return e }); err != nil {
		return nil, err
	}
	if preview.SourceID == "" || len(preview.SourceID) > 256 || !utf8.ValidString(preview.SourceID) ||
		preview.SchemaID == "" || len(preview.SchemaID) > 128 || !utf8.ValidString(preview.SchemaID) || preview.Total < 0 {
		_ = safely(func() error { return p.CloseImport(ctx) })
		return nil, rpc.NewError(rpc.CodeInvalidArgument)
	}
	s.importOpen = true
	return rpc.ImportPreview{SourceID: preview.SourceID, SchemaID: preview.SchemaID, Total: rpc.U64(preview.Total)}, nil
}

func (s *server) nextImport(ctx context.Context, c *rpc.Call) (any, error) {
	p, err := s.importer()
	if err != nil {
		return nil, err
	}
	var in rpc.ImportNext
	if rpc.Decode(c.Params, &in) != nil || len(in.Cursor) > 256 || !utf8.ValidString(in.Cursor) {
		return nil, rpc.NewError(rpc.CodeInvalidArgument)
	}
	if err := s.started(); err != nil {
		return nil, err
	}
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.leave()
	if !s.importOpen {
		return nil, rpc.NewError(rpc.CodeInvalidState)
	}
	var record ImportRecord
	if err := safely(func() error { var e error; record, e = p.NextImport(ctx, ImportNext(in)); return e }); err != nil {
		return nil, err
	}
	defer closeImportParts(record.Parts)
	if err := validateImportRecord(in, record); err != nil {
		return nil, err
	}
	out := rpc.ImportRecord{
		NextCursor: record.NextCursor, Done: record.Done, RecordID: record.RecordID,
		CreatedAtMs: rpc.U64(record.CreatedAtMs), UpdatedAtMs: rpc.U64(record.UpdatedAtMs),
		Tags: slices.Clone(record.Tags), SourceApplication: record.SourceApplication.Clone(), Status: record.Status,
	}
	for _, part := range record.Parts {
		item := rpc.ImportPart{Kind: part.Kind, MIME: part.MIME, Name: part.Name, Size: rpc.U64(part.Size)}
		if in.IncludeContent {
			ss, desc, err := c.Conn.NewSend(ctx, c.ID, rpc.PurposeImportPart, uint64(part.Size))
			if err != nil {
				return nil, err
			}
			if _, err := c.Conn.Call(ctx, rpc.CallOptions{Method: rpc.MethodStream, Parent: c.ID, Timeout: 5 * time.Second, Params: desc}, nil); err != nil {
				return nil, err
			}
			if n, err := io.CopyN(ss, part.Reader, part.Size); err != nil || n != part.Size {
				_ = c.Conn.Close()
				return nil, rpc.NewError(rpc.CodeUnavailable)
			}
			var one [1]byte
			if n, err := io.ReadFull(part.Reader, one[:]); n != 0 || err != io.EOF {
				_ = c.Conn.Close()
				return nil, rpc.NewError(rpc.CodeInvalidArgument)
			}
			if err := ss.Close(); err != nil {
				return nil, err
			}
			item.Stream = &desc
		}
		out.Parts = append(out.Parts, item)
	}
	return out, nil
}

func (s *server) closeImport(ctx context.Context) (any, error) {
	p, err := s.importer()
	if err != nil {
		return nil, err
	}
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.leave()
	if !s.importOpen {
		return rpc.Empty{}, nil
	}
	s.importOpen = false
	return rpc.Empty{}, safely(func() error { return p.CloseImport(ctx) })
}

func validateImportRecord(in rpc.ImportNext, r ImportRecord) error {
	if r.Done {
		if r.NextCursor != "" || r.RecordID != "" || r.CreatedAtMs != 0 || r.UpdatedAtMs != 0 ||
			len(r.Tags) != 0 || r.SourceApplication != nil || r.Status != "" || len(r.Parts) != 0 {
			return rpc.NewError(rpc.CodeInvalidArgument)
		}
		return nil
	}
	if r.RecordID == "" || len(r.RecordID) > 256 || !utf8.ValidString(r.RecordID) ||
		r.NextCursor == "" || r.NextCursor == in.Cursor || len(r.NextCursor) > 256 || !utf8.ValidString(r.NextCursor) ||
		r.CreatedAtMs < 0 || r.UpdatedAtMs < r.CreatedAtMs ||
		r.SourceApplication.Validate() != nil || len(r.Parts) > maxImportParts {
		return rpc.NewError(rpc.CodeInvalidArgument)
	}
	switch r.Status {
	case ImportReady:
		if len(r.Parts) == 0 {
			return rpc.NewError(rpc.CodeInvalidArgument)
		}
	case ImportUnsupported, ImportMissing, ImportOversized, ImportChanged:
		if len(r.Parts) != 0 {
			return rpc.NewError(rpc.CodeInvalidArgument)
		}
	default:
		return rpc.NewError(rpc.CodeInvalidArgument)
	}
	var total int64
	for _, part := range r.Parts {
		if part.Kind != "rep" && part.Kind != "file" || part.Kind == "rep" && (part.Name != "" || part.Size == 0) ||
			part.Kind == "file" && (strings.TrimSpace(part.Name) == "" || strings.ContainsAny(part.Name, "/\\\x00") || part.Name == "." || part.Name == "..") ||
			part.MIME == "" || len(part.MIME) > 128 || !utf8.ValidString(part.MIME) ||
			len(part.Name) > 255 || !utf8.ValidString(part.Name) || part.Size < 0 || part.Size > maxImportPartBytes ||
			in.IncludeContent && part.Reader == nil || !in.IncludeContent && part.Reader != nil {
			return rpc.NewError(rpc.CodeInvalidArgument)
		}
		total += part.Size
		if total > maxImportPartBytes {
			return rpc.NewError(rpc.CodeLimitExceeded)
		}
	}
	return nil
}

func closeImportParts(parts []ImportPart) {
	for _, part := range parts {
		if part.Reader != nil {
			_ = part.Reader.Close()
		}
	}
}
