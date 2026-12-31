package devices

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	"golang.org/x/image/draw"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/identity/fingerprint"
)

func TestRenderCatImageDistinctSingleFeature(t *testing.T) {
	base := fingerprint.CatFeatures{Ears: 0, Eyes: 0, Mouth: 0, Tail: 0, Accessory: 0}
	baseImg := desktopkit.RenderFingerprintCat(base, 4)
	if baseImg.Bounds().Dx() == 0 || baseImg.Bounds().Dy() == 0 {
		t.Fatal("renderCatImage returned empty image")
	}

	variants := []fingerprint.CatFeatures{
		{Ears: 1, Eyes: 0, Mouth: 0, Tail: 0, Accessory: 0},
		{Ears: 0, Eyes: 1, Mouth: 0, Tail: 0, Accessory: 0},
		{Ears: 0, Eyes: 0, Mouth: 1, Tail: 0, Accessory: 0},
		{Ears: 0, Eyes: 0, Mouth: 0, Tail: 1, Accessory: 0},
		{Ears: 0, Eyes: 0, Mouth: 0, Tail: 0, Accessory: 1},
	}
	for i, v := range variants {
		img := desktopkit.RenderFingerprintCat(v, 4)
		if bytes.Equal(baseImg.Pix, img.Pix) {
			t.Fatalf("variant %d produced identical pixels to base", i)
		}
	}
}

func TestFingerprintPanelSwitchesModesAndChecksGroups(t *testing.T) {
	for _, selection := range []string{"linux", "pending:p1"} {
		t.Run(selection, func(t *testing.T) {
			d := newDeviceSurface(t, "light", nil)
			d.deviceList.Value = selection
			fp := d.pending[1].Fingerprint
			if peer := d.deviceByID(selection); peer != nil {
				fp = peer.fingerprint
			}
			features, err := fingerprint.CatFeaturesFromFingerprint(fp)
			if err != nil {
				t.Fatal(err)
			}
			tt := ui.NewTester(func() { d.view() }, 1120, 920)
			tt.Frame()
			if d.deviceByID(selection) != nil {
				if err := tt.Click("安全核对（设备指纹）"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			group := fp[:4]
			catName := d.catAccessibilityLabel(features)
			if cat, ok := tt.AccessByRole(ui.RoleImage, catName); !ok || cat.Offscreen || tt.HasText(group) {
				t.Fatal("the pairing cat must be visible before the hex grid is opened")
			}
			trait := "耳朵 · " + catEarNames[features.Ears]
			if err := tt.Click(trait); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click("核对猫码"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if qr, ok := tt.AccessByRole(ui.RoleImage, "指纹核验二维码"); !ok || qr.Offscreen || !tt.HasText("复制指纹") || tt.HasText(group) {
				t.Fatal("verification QR view did not render with the copy action")
			}
			if err := tt.Click("完整指纹"); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click(group); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("已核对 1/8 组") {
				t.Fatalf("checking %q did not update the progress", group)
			}
			if err := tt.Click("像素猫"); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click("完整指纹"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("已核对 1/8 组") {
				t.Fatal("progress was lost when switching modes")
			}
		})
	}
}

func TestFingerprintQRDecodesWithCenterCat(t *testing.T) {
	for _, fp := range []string{
		"8A42 7C91 2F60 B3D8 41E5 9A0C 7D12 5F3E",
		"0000 0000 0000 0000 0000 0000 0000 0000",
		"FFFF FFFF FFFF FFFF FFFF FFFF FFFF FFFF",
	} {
		f, err := fingerprint.CatFeaturesFromFingerprint(fp)
		if err != nil {
			t.Fatal(err)
		}
		img := fingerprintQRImage(fp, f)
		preview := image.NewNRGBA(image.Rect(0, 0, 164, 164))
		draw.NearestNeighbor.Scale(preview, preview.Bounds(), img, img.Bounds(), draw.Src, nil)
		bitmap, err := gozxing.NewBinaryBitmapFromImage(preview)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := qrcode.NewQRCodeReader().Decode(bitmap, nil)
		if err != nil {
			t.Fatalf("decode displayed QR for %s: %v", fp, err)
		}
		if got := fingerprint.VerifyQRPayload(decoded.GetText(), fp); got != fingerprint.VerificationMatch {
			t.Fatalf("decoded QR does not contain the matching fingerprint: %v", got)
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
	d := newDeviceSurface(t, "light", nil)
	d.deviceList.Value = "pending:p1"
	tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{})
	tt.Frame()
	save(tt, "desktop-pending-collapsed")

	// 2. Light: Pending approval with 8-group fingerprint expanded
	if err := tt.Click("完整指纹"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	save(tt, "desktop-pending-expanded")

	// 3. Light: Initiator waiting dialog
	dWait := newDeviceSurface(t, "light", nil)
	dWait.setDeviceTask("wait")
	ttWait := ui.NewTesterWith(func() { dWait.view() }, 1120, 760, ui.TesterOptions{})
	ttWait.Frame()
	save(ttWait, "desktop-wait-dialog")

	// 4. Dark: Trusted device detail with the default cat view
	dDark := newDeviceSurface(t, "dark", nil)
	for _, dev := range dDark.devices {
		if dev.id != "local" && dev.id != "work" && dev.fingerprint != "" {
			dDark.deviceList.Value = dev.id
			break
		}
	}
	ttDark := ui.NewTesterWith(func() { dDark.view() }, 1120, 760, ui.TesterOptions{Dark: true})
	ttDark.Frame()
	if err := ttDark.Click("安全核对（设备指纹）"); err != nil {
		t.Fatal(err)
	}
	ttDark.Frame()
	save(ttDark, "desktop-trusted-dark")
}
