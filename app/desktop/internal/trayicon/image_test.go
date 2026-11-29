package trayicon

import (
	"bytes"
	"crypto/sha256"
	"image/png"
	"runtime"
	"testing"

	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestRenderStyles(t *testing.T) {
	seen := map[[32]byte]string{}

	t.Run("glyph", func(t *testing.T) {
		raw, template, err := Render("glyph")
		if err != nil {
			t.Fatalf("Render(glyph): %v", err)
		}
		if want := runtime.GOOS != "linux"; template != want {
			t.Fatalf("glyph template = %v, want %v", template, want)
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("decode glyph PNG: %v", err)
		}
		if img.Bounds().Dx() < 16 || img.Bounds().Dx() != img.Bounds().Dy() {
			t.Fatalf("unexpected glyph dimensions: %v", img.Bounds())
		}
		seen[sha256.Sum256(raw)] = "glyph"
	})

	for _, style := range config.ValidTrayIcons {
		if style == "glyph" {
			continue
		}
		t.Run(style, func(t *testing.T) {
			raw, template, err := Render(style)
			if err != nil {
				t.Fatalf("Render(%s): %v", style, err)
			}
			if template {
				t.Fatalf("%s style must render as full-color non-template artwork", style)
			}
			img, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("decode %s PNG: %v", style, err)
			}
			b := img.Bounds()
			if b.Dx() < 16 || b.Dx() != b.Dy() {
				t.Fatalf("unexpected %s dimensions: %v", style, b)
			}
			var hasOpaque, hasTransparent bool
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					_, _, _, a := img.At(x, y).RGBA()
					if a == 0 {
						hasTransparent = true
					} else if a > 0xc000 {
						hasOpaque = true
					}
				}
			}
			if !hasTransparent || !hasOpaque {
				t.Fatalf("%s artwork missing expected alpha channels: transparent=%v opaque=%v", style, hasTransparent, hasOpaque)
			}
			sum := sha256.Sum256(raw)
			if prev, dup := seen[sum]; dup {
				t.Fatalf("%s rendered identical PNG to %s", style, prev)
			}
			seen[sum] = style
		})
	}

	t.Run("invalid", func(t *testing.T) {
		if _, _, err := Render("unknown"); err == nil {
			t.Fatal("expected error for invalid style")
		}
	})
}
