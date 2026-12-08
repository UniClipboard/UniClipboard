package builtinpreview

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/uniclipboard/unic/plugin"
)

type archiveTestSource struct {
	parts     []plugin.ActionPart
	data      [][]byte
	readerAt  bool
	openCount int
}

func (s *archiveTestSource) Parts() []plugin.ActionPart { return s.parts }
func (s *archiveTestSource) OpenPart(_ context.Context, idx int) (io.ReadCloser, error) {
	s.openCount++
	if s.readerAt {
		return struct {
			*bytes.Reader
			io.Closer
		}{bytes.NewReader(s.data[idx]), io.NopCloser(nil)}, nil
	}
	return io.NopCloser(bytes.NewReader(s.data[idx])), nil
}

func makeTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func makeTestTar(t *testing.T, files map[string]string, compress string) []byte {
	t.Helper()
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	for name, body := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o644,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header %s: %v", name, err)
		}
		if _, err := io.WriteString(tw, body); err != nil {
			t.Fatalf("tar write %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}

	switch compress {
	case "gz":
		var out bytes.Buffer
		gw := gzip.NewWriter(&out)
		_, _ = gw.Write(raw.Bytes())
		_ = gw.Close()
		return out.Bytes()
	case "zst":
		var out bytes.Buffer
		zw, err := zstd.NewWriter(&out)
		if err != nil {
			t.Fatalf("zstd writer: %v", err)
		}
		_, _ = zw.Write(raw.Bytes())
		_ = zw.Close()
		return out.Bytes()
	default:
		return raw.Bytes()
	}
}

func TestArchivePreviewZipTopLevel(t *testing.T) {
	payload := makeTestZip(t, map[string]string{
		"logs/unicd.log":        "line1\nline2\n",
		"logs/nested/trace.txt": "trace-data",
		"manifest.json":         `{"version":1}`,
		"__MACOSX/._manifest":   "junk",
		".DS_Store":             "junk",
	})

	for _, readerAt := range []bool{true, false} {
		src := &archiveTestSource{
			parts:    []plugin.ActionPart{{Name: "diag.zip", File: true, Size: int64(len(payload))}},
			data:     [][]byte{payload},
			readerAt: readerAt,
		}
		out, ok, err := (archivePreviewProvider{}).Enrich(
			context.Background(),
			plugin.Item{Type: "files"},
			src,
			Settings{}.resolve(),
			false,
		)
		if err != nil || !ok {
			t.Fatalf("readerAt=%v: Enrich err=%v ok=%v", readerAt, err, ok)
		}
		if out.annotation.Type != ArchiveAnnotation {
			t.Fatalf("annotation type = %q, want %q", out.annotation.Type, ArchiveAnnotation)
		}
		var ap ArchivePreview
		if err := json.Unmarshal(out.annotation.PayloadJSON, &ap); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if ap.Format != "ZIP" || ap.TotalDirs != 1 || ap.TotalFiles != 3 {
			t.Fatalf("unexpected summary: %+v", ap)
		}
		if len(ap.Entries) != 2 {
			t.Fatalf("top-level entries = %d, want 2: %+v", len(ap.Entries), ap.Entries)
		}
		if !ap.Entries[0].IsDir || ap.Entries[0].Name != "logs" || ap.Entries[0].ChildCount != 2 {
			t.Fatalf("first entry = %+v, want dir logs with 2 children", ap.Entries[0])
		}
		if ap.Entries[1].IsDir || ap.Entries[1].Name != "manifest.json" {
			t.Fatalf("second entry = %+v, want file manifest.json", ap.Entries[1])
		}
	}
}

func TestArchivePreviewTarVariants(t *testing.T) {
	files := map[string]string{
		"src/main.go": "package main",
		"README.md":   "# hello",
	}
	cases := []struct {
		name     string
		compress string
		wantFmt  string
	}{
		{"bundle.tar", "", "TAR"},
		{"bundle.tar.gz", "gz", "TAR.GZ"},
		{"bundle.tar.zst", "zst", "TAR.ZST"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := makeTestTar(t, files, tc.compress)
			src := &archiveTestSource{
				parts: []plugin.ActionPart{{Name: tc.name, File: true, Size: int64(len(data))}},
				data:  [][]byte{data},
			}
			out, ok, err := (archivePreviewProvider{}).Enrich(
				context.Background(),
				plugin.Item{Type: "files"},
				src,
				Settings{}.resolve(),
				false,
			)
			if err != nil || !ok {
				t.Fatalf("Enrich err=%v ok=%v", err, ok)
			}
			ap, ok := ParseArchivePreview(out.annotation.PayloadJSON)
			if !ok {
				t.Fatalf("ParseArchivePreview failed")
			}
			if ap.Format != tc.wantFmt || ap.TotalDirs != 1 || ap.TotalFiles != 2 {
				t.Fatalf("unexpected preview: %+v", ap)
			}
		})
	}
}

type mockEnrichCtx struct {
	item   plugin.Item
	parts  []plugin.ActionPart
	reader func(int) (io.ReadCloser, error)
	res    plugin.EnrichmentResult
}

func (m *mockEnrichCtx) Trigger() string            { return plugin.EnrichTriggerOnCommit }
func (m *mockEnrichCtx) Item() plugin.Item          { return m.item }
func (m *mockEnrichCtx) Parts() []plugin.ActionPart { return m.parts }
func (m *mockEnrichCtx) OpenPart(_ context.Context, idx int) (io.ReadCloser, error) {
	return m.reader(idx)
}
func (m *mockEnrichCtx) SetResult(res plugin.EnrichmentResult) error { m.res = res; return nil }

func TestArchivePreviewDisabledSkipsOpen(t *testing.T) {
	off := false
	p, err := New(Settings{ArchivePreview: &off})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	data := makeTestZip(t, map[string]string{"a.txt": "hello"})
	src := &archiveTestSource{
		parts: []plugin.ActionPart{{Name: "a.zip", File: true, Size: int64(len(data))}},
		data:  [][]byte{data},
	}
	ctx := &mockEnrichCtx{
		item:   plugin.Item{Type: "files"},
		parts:  src.parts,
		reader: func(_ int) (io.ReadCloser, error) { src.openCount++; return io.NopCloser(bytes.NewReader(data)), nil },
	}
	if err := p.Enrich(context.Background(), ctx); err != nil {
		t.Fatalf("Enrich: %v", err)
	}
	if src.openCount != 0 {
		t.Fatalf("openCount = %d, want 0 when ArchivePreview is disabled", src.openCount)
	}
	if ctx.res.Status != plugin.EnrichStatusSkipped {
		t.Fatalf("status = %q, want skipped", ctx.res.Status)
	}
}
