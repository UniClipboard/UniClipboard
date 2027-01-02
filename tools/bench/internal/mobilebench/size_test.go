package mobilebench

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func packageFixture(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range entries {
		header := &zip.FileHeader{Name: name}
		header.SetMode(0o755)
		entry, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestDevicePackage(t *testing.T) {
	for _, platform := range []uint32{2, 7} {
		var image bytes.Buffer
		if err := binary.Write(&image, binary.LittleEndian, []uint32{0xfeedfacf, 0x100000c, 0, 2, 1, 24, 0, 0, 0x32, 24, platform, 0, 0, 0}); err != nil {
			t.Fatal(err)
		}
		data := packageFixture(t, map[string][]byte{"Payload/Unic.app/Unic": image.Bytes()})
		reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		if (PackageSize{Format: "ipa"}).matchesArchive(reader) != (platform == 2) {
			t.Fatal("wrong Mach-O platform", platform)
		}
	}
}

func TestPackageReceipt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "candidate.json")
	data := packageFixture(t, map[string][]byte{"AndroidManifest.xml": {1}, "lib/arm64-v8a/libgojni.so": {2}})
	item := PackageSize{Schema: 1, Platform: "android", Product: "android", Format: "apk", Arch: "arm64-v8a", Clean: true, Version: "1.2.3", Build: 1, App: "app.uniclipboard.android", Commit: strings.Repeat("a", 40), Date: "2026-01-01T00:00:00Z"}
	item.Artifact.Name = "unic-android-1.2.3-1-arm64-v8a.apk"
	item.Artifact.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	item.Artifact.Bytes = int64(len(data))
	file := filepath.Join(dir, item.Artifact.Name)
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := MeasurePackage(path)
	if err != nil || got.Delivery != nil || got.Artifact != item.Artifact || got.Comparable(item) {
		t.Fatal(got, err)
	}
	if err := os.WriteFile(file, bytes.Repeat([]byte{1}, len(data)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := MeasurePackage(path); err == nil {
		t.Fatal("accepted wrong digest")
	}
}

func TestDeliveryCompatibility(t *testing.T) {
	first := PackageSize{Format: "ipa", Build: 1, Commit: "old"}
	first.Artifact.SHA256 = "old"
	second := PackageSize{Format: "ipa", Build: 2, Commit: "new"}
	second.Artifact.SHA256 = "new"
	first.Delivery = &Delivery{Package: "old", Device: "iPhone16,1", OS: "iOS 26", Source: "app-thinning", Download: 10}
	if !first.Delivery.valid(first) || !first.Comparable(second) {
		t.Fatal("missing estimate should remain missing")
	}
	other := *first.Delivery
	other.Package = "new"
	second.Delivery = &other
	if !first.Comparable(second) {
		t.Fatal("matched devices rejected")
	}
	other.Device = "iPhone16,2"
	if first.Comparable(second) {
		t.Fatal("mixed devices")
	}
	other = *first.Delivery
	if other.valid(second) {
		t.Fatal("wrong build")
	}
	other.Source = "play-console"
	if other.valid(first) {
		t.Fatal("mixed stores")
	}
}
