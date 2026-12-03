package builtinopen

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/uniclipboard/unic/plugin"
)

type stubActionCtx struct {
	action string
	item   plugin.Item
	got    *plugin.OpenTarget
}

func (s *stubActionCtx) Action() string       { return s.action }
func (s *stubActionCtx) Item() plugin.Item    { return s.item }
func (s *stubActionCtx) SetText(string) error { return plugin.ErrInvalidArgument }
func (s *stubActionCtx) Open(t plugin.OpenTarget) error {
	if err := plugin.ValidateOpenTarget(t); err != nil {
		return err
	}
	cp := t
	s.got = &cp
	return nil
}

func TestExtractFirstURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"https://example.com/a", "https://example.com/a", true},
		{"see (https://example.com/path_(1)).", "https://example.com/path_(1)", true},
		{"请看 https://example.com/doc，谢谢", "https://example.com/doc", true},
		{"javascript:alert(1) and ftp://a.com", "", false},
	}
	for _, tc := range cases {
		got, ok := ExtractFirstURL(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("ExtractFirstURL(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestBuiltinOpenActions(t *testing.T) {
	p := New()
	ctx := context.Background()

	// 1. Webpage URL
	ac := &stubActionCtx{action: ActionURL, item: plugin.Item{Type: "text", Text: "link https://unic.dev/docs."}}
	if err := p.Run(ctx, ac); err != nil || ac.got == nil || ac.got.Kind != plugin.OpenTargetURI || ac.got.Value != "https://unic.dev/docs" {
		t.Fatalf("ActionURL failed: err=%v got=%+v", err, ac.got)
	}

	// 2. App deep link
	ac = &stubActionCtx{action: ActionApp, item: plugin.Item{Type: "text", Text: "open vscode://file/tmp/a.go"}}
	if err := p.Run(ctx, ac); err != nil || ac.got == nil || ac.got.Kind != plugin.OpenTargetURI || ac.got.Value != "vscode://file/tmp/a.go" {
		t.Fatalf("ActionApp failed: err=%v got=%+v", err, ac.got)
	}

	// 3. Reveal item file / folder
	ac = &stubActionCtx{action: ActionReveal, item: plugin.Item{Type: "files"}}
	if err := p.Run(ctx, ac); err != nil || ac.got == nil || ac.got.Kind != plugin.OpenTargetItemReveal {
		t.Fatalf("ActionReveal failed: err=%v got=%+v", err, ac.got)
	}

	// 4. Open item file
	ac = &stubActionCtx{action: ActionFile, item: plugin.Item{Type: "files"}}
	if err := p.Run(ctx, ac); err != nil || ac.got == nil || ac.got.Kind != plugin.OpenTargetItemFile {
		t.Fatalf("ActionFile failed: err=%v got=%+v", err, ac.got)
	}

	// 5. Reveal existing local path text
	tmpFile := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(tmpFile, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	ac = &stubActionCtx{action: ActionRevealPath, item: plugin.Item{Type: "text", Text: `"` + tmpFile + `"`}}
	if err := p.Run(ctx, ac); err != nil || ac.got == nil || ac.got.Kind != plugin.OpenTargetPathReveal || ac.got.Value != tmpFile {
		t.Fatalf("ActionRevealPath failed: err=%v got=%+v", err, ac.got)
	}

	// 6. Email
	ac = &stubActionCtx{action: ActionEmail, item: plugin.Item{Type: "text", Text: "contact alice@example.com today"}}
	if err := p.Run(ctx, ac); err != nil || ac.got == nil || ac.got.Kind != plugin.OpenTargetURI || ac.got.Value != "mailto:alice@example.com" {
		t.Fatalf("ActionEmail failed: err=%v got=%+v", err, ac.got)
	}
}
