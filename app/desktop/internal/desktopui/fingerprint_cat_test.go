package desktopui

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/internal/identity"
)

func TestRenderCatImageDistinctSingleFeature(t *testing.T) {
	base := identity.CatFeatures{Ears: 0, Eyes: 0, Mouth: 0, Tail: 0, Accessory: 0}
	baseImg := renderCatImage(base, 4)
	if baseImg.Bounds().Dx() == 0 || baseImg.Bounds().Dy() == 0 {
		t.Fatal("renderCatImage returned empty image")
	}

	variants := []identity.CatFeatures{
		{Ears: 1, Eyes: 0, Mouth: 0, Tail: 0, Accessory: 0},
		{Ears: 0, Eyes: 1, Mouth: 0, Tail: 0, Accessory: 0},
		{Ears: 0, Eyes: 0, Mouth: 1, Tail: 0, Accessory: 0},
		{Ears: 0, Eyes: 0, Mouth: 0, Tail: 1, Accessory: 0},
		{Ears: 0, Eyes: 0, Mouth: 0, Tail: 0, Accessory: 1},
	}
	for i, v := range variants {
		img := renderCatImage(v, 4)
		if bytes.Equal(baseImg.Pix, img.Pix) {
			t.Fatalf("variant %d produced identical pixels to base", i)
		}
	}
}

func TestCaptureFingerprintCatScreenshots(t *testing.T) {
	outDir := os.Getenv("UNIC_CAPTURE_CAT_SCREENSHOTS")
	if outDir == "" {
		return
	}
	if err := boardui.LoadFonts(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(tt *ui.Tester, name string) {
		t.Helper()
		f, err := os.Create(filepath.Join(outDir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Light: Pending approval in inspector (collapsed — cat only)
	d := newDemo("devices", "light")
	tt := ui.NewTesterWith(d.view, 1120, 760, ui.TesterOptions{})
	tt.Frame()
	save(tt, "desktop-pending-collapsed")

	// 2. Light: Pending approval with 8-group fingerprint expanded
	if err := tt.Click("完整指纹"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	save(tt, "desktop-pending-expanded")

	// 3. Light: Initiator waiting dialog
	dWait := newDemo("devices", "light")
	dWait.setDeviceTask("wait")
	ttWait := ui.NewTesterWith(dWait.view, 1120, 760, ui.TesterOptions{})
	ttWait.Frame()
	save(ttWait, "desktop-wait-dialog")

	// 4. Dark: Trusted device inspector (cat + 8-group fingerprint)
	dDark := newDemo("devices", "dark")
	for _, dev := range dDark.devices {
		if dev.id != "local" && dev.id != "work" && dev.fingerprint != "" {
			dDark.selected = dev.id
			break
		}
	}
	ttDark := ui.NewTesterWith(dDark.view, 1120, 760, ui.TesterOptions{Dark: true})
	ttDark.Frame()
	save(ttDark, "desktop-trusted-dark")
}
