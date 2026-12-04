package builtinexport

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/uniclipboard/unic/plugin"
)

type fakeActionCtx struct {
	action string
	parts  []plugin.ActionPart
	data   [][]byte
	spec   *plugin.ExportFileSpec
}

func (f *fakeActionCtx) Action() string             { return f.action }
func (f *fakeActionCtx) Item() plugin.Item          { return plugin.Item{Type: "image"} }
func (f *fakeActionCtx) SetText(string) error       { return plugin.ErrInvalidArgument }
func (f *fakeActionCtx) OpenURL(string) error       { return plugin.ErrInvalidArgument }
func (f *fakeActionCtx) SetNotice(string) error     { return plugin.ErrInvalidArgument }
func (f *fakeActionCtx) Parts() []plugin.ActionPart { return f.parts }
func (f *fakeActionCtx) OpenPart(_ context.Context, i int) (io.ReadCloser, error) {
	if i < 0 || i >= len(f.data) {
		return nil, plugin.ErrInvalidArgument
	}
	return io.NopCloser(bytes.NewReader(f.data[i])), nil
}
func (f *fakeActionCtx) ExportFile(spec plugin.ExportFileSpec) error {
	cp := spec
	f.spec = &cp
	return nil
}

func TestExportImageActionSpec(t *testing.T) {
	p := New()
	spec := p.Spec()
	if spec.ID != ID {
		t.Fatalf("Spec.ID = %q, want %q", spec.ID, ID)
	}
	if len(spec.Actions) != 1 {
		t.Fatalf("len(Actions) = %d, want 1", len(spec.Actions))
	}
	a := spec.Actions[0]
	if a.ID != ActionExportImage || a.Effect != plugin.ActionEffectExportFile || a.Icon != "download" {
		t.Fatalf("unexpected action spec: %+v", a)
	}
}

func TestExportImageActionRun(t *testing.T) {
	fixedNow := time.Date(2026, 12, 4, 15, 30, 45, 0, time.UTC)
	p := &Plugin{now: func() time.Time { return fixedNow }}

	t.Run("uses MIME extension and timestamp when unnamed", func(t *testing.T) {
		ctx := &fakeActionCtx{
			action: ActionExportImage,
			parts:  []plugin.ActionPart{{MIME: "image/jpeg", Size: 128}},
		}
		if err := p.Run(context.Background(), ctx); err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if ctx.spec == nil {
			t.Fatal("expected ExportFile to be called")
		}
		if ctx.spec.PartIndex != 0 || ctx.spec.MIME != "image/jpeg" || ctx.spec.SuggestedName != "image-20261204-153045.jpg" {
			t.Fatalf("unexpected spec: %+v", *ctx.spec)
		}
	})

	t.Run("preserves safe source filename", func(t *testing.T) {
		ctx := &fakeActionCtx{
			action: ActionExportImage,
			parts:  []plugin.ActionPart{{MIME: "image/webp", Name: "diagram.webp", Size: 256}},
		}
		if err := p.Run(context.Background(), ctx); err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if ctx.spec.SuggestedName != "diagram.webp" || ctx.spec.MIME != "image/webp" {
			t.Fatalf("unexpected spec: %+v", *ctx.spec)
		}
	})

	t.Run("rejects unsafe filename and falls back to timestamp", func(t *testing.T) {
		ctx := &fakeActionCtx{
			action: ActionExportImage,
			parts:  []plugin.ActionPart{{MIME: "image/png", Name: "../evil.png", Size: 64}},
		}
		if err := p.Run(context.Background(), ctx); err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if ctx.spec.SuggestedName != "image-20261204-153045.png" {
			t.Fatalf("unexpected suggested name: %q", ctx.spec.SuggestedName)
		}
	})

	t.Run("sniffs PNG header when MIME is missing", func(t *testing.T) {
		pngHeader := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13}
		ctx := &fakeActionCtx{
			action: ActionExportImage,
			parts:  []plugin.ActionPart{{MIME: "application/octet-stream", Size: int64(len(pngHeader))}},
			data:   [][]byte{pngHeader},
		}
		if err := p.Run(context.Background(), ctx); err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if ctx.spec.MIME != "image/png" || ctx.spec.SuggestedName != "image-20261204-153045.png" {
			t.Fatalf("unexpected spec: %+v", *ctx.spec)
		}
	})
}
