package devices

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestDeviceMapArtTemplates(t *testing.T) {
	var art deviceMapArtState
	rendered := make(map[[32]byte]mapArtLook)
	check := func(look mapArtLook) {
		t.Helper()
		img := art.image(look, engineapi.DeviceOSUnknown)
		if img != art.image(look, engineapi.DeviceOSUnknown) || len(img.Unsupported()) != 0 {
			t.Fatalf("%v: expected cached, supported template, unsupported=%v", look, img.Unsupported())
		}
		pixels := img.Image(100, 66, nil).Pix
		if bytes.Equal(pixels, make([]byte, len(pixels))) {
			t.Fatalf("%v: empty template", look)
		}
		hash := sha256.Sum256(pixels)
		if prev, ok := rendered[hash]; ok {
			t.Fatalf("%v has the same illustration as %v", look, prev)
		}
		rendered[hash] = look
	}
	for _, shape := range mapArtShapes {
		for _, tone := range mapArtTones {
			check(mapArtLook{shape.id, tone.id})
		}
	}
	check(mapArtLook{Shape: "channel"})
	if len(rendered) != 43 {
		t.Fatal("expected six templates in seven colors and one channel")
	}
	pc := mapArtLook{"pc", "blue"}
	for _, platform := range []engineapi.DeviceOS{engineapi.DeviceOSLinux, engineapi.DeviceOSMacOS, engineapi.DeviceOSAndroid} {
		img := art.image(pc, platform)
		hash := sha256.Sum256(img.Image(100, 66, nil).Pix)
		if _, duplicate := rendered[hash]; duplicate || len(img.Unsupported()) > 0 {
			t.Fatalf("missing or unsupported wallpaper for %s: %v", platform, img.Unsupported())
		}
		rendered[hash] = pc
	}
}

func TestDeviceMapArtAutomatic(t *testing.T) {
	for kind, want := range map[engineapi.DeviceKind]string{
		engineapi.DeviceKindComputer: "pc",
		engineapi.DeviceKindPhone:    "phone",
		engineapi.DeviceKindTablet:   "tablet",
		engineapi.DeviceKindUnknown:  "generic",
	} {
		v := device{id: "peer", name: "Before", deviceInfo: &engineapi.DeviceInfo{Kind: kind}}
		look := autoMapArt(v.id, v.deviceInfo.Kind)
		v.name, v.bindings = "After", []deviceBinding{{connection: "connected"}}
		if !look.valid() || look.Shape != want || look != autoMapArt(v.id, v.deviceInfo.Kind) {
			t.Errorf("unexpected or unstable auto appearance for %s: %v", kind, look)
		}
	}
}

func TestDeviceMapArtProfile(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
	d.devices = []device{{id: "local"}, {id: "peer", name: "Secret name"}}
	var profile string
	d.host.AppearancePath = func() string { return profile }
	profile = filepath.Join(t.TempDir(), "desktop-device-appearance.json")
	d.openMapAppearance("peer")
	choice := mapArtLook{"mini", "silver"}
	d.mapArt.draft["peer"] = choice
	if err := d.mapArt.save(); err != nil {
		t.Fatal(err)
	}
	path := d.mapArt.path
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte(d.devices[1].name)) {
		t.Fatalf("expected private ID-only overrides, read error=%v", err)
	}
	d.mapArt = deviceMapArtState{}
	d.loadMapArt()
	if d.mapArt.saved["peer"] != choice {
		t.Fatalf("failed to restore saved appearance")
	}
	profile = filepath.Join(t.TempDir(), "desktop-device-appearance.json")
	d.loadMapArt()
	if len(d.mapArt.saved) != 0 {
		t.Fatal("device appearances leaked to another profile")
	}
	if err := os.WriteFile(d.mapArt.path, []byte(`{"peer":{"shape":"../../invalid","tone":"silver"},"local":{"shape":"pc","tone":"invalid"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d.mapArt = deviceMapArtState{}
	d.loadMapArt()
	if len(d.mapArt.saved) != 0 {
		t.Fatal("accepted unknown template or color")
	}
	d.openMapAppearance("peer")
	d.mapArt.path = filepath.Join(t.TempDir(), "missing", "appearance.json")
	d.mapArt.draft["peer"] = choice
	if err := d.mapArt.save(); err == nil || len(d.mapArt.saved) != 0 {
		t.Fatal("failed persistence must not silently apply appearance")
	}
}

func TestDeviceMapArtSheet(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
	d.devices = []device{
		{id: "local", name: "Home"},
		{id: "peer", name: "Phone", deviceInfo: &engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSiOS}},
	}
	tt := ui.NewTester(func() {
		k := desktopkit.For(false)
		k.Apply()
		d.mapAppearanceSheet(k)
	}, 800, 640)
	t.Cleanup(tt.Close)
	settle := func() {
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	d.openMapAppearance("local")
	settle()
	click("笔记本")
	click("薄荷绿")
	want := mapArtLook{"laptop", "mint"}
	if d.mapArt.draft["local"] != want || len(d.mapArt.saved) != 0 {
		t.Fatalf("editing did not stage a local-only draft")
	}
	click("选择设备")
	settle()
	click("Phone")
	settle()
	click("台式电脑")
	if d.mapArt.draft["peer"].Shape != "pc" || d.mapArt.draft["local"] != want {
		t.Fatal("changing selected device must retain independent drafts")
	}
	click("取消")
	settle()
	if len(d.mapArt.saved) != 0 || d.mapArt.target != "" {
		t.Fatal("cancel did not discard staged settings")
	}
	d.openMapAppearance("peer")
	settle()
	click("笔记本")
	click("薄荷绿")
	click("应用")
	settle()
	if d.mapArt.saved["peer"] != want || len(d.mapArt.saved) != 1 || d.devices[1].deviceInfo.Kind != engineapi.DeviceKindPhone {
		t.Fatal("expected only the selected illustration to change")
	}
	d.openMapAppearance("peer")
	settle()
	click("恢复自动")
	click("应用")
	settle()
	if len(d.mapArt.saved) != 0 {
		t.Fatal("expected automatic appearance to clear the override")
	}
}
