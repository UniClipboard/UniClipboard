package mobilebench

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/macho"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type PackageSize struct {
	Schema   int    `json:"schema"`
	Platform string `json:"platform"`
	Product  string `json:"product"`
	App      string `json:"application_id"`
	Format   string `json:"format"`
	Arch     string `json:"architecture"`
	Version  string `json:"version"`
	Build    int    `json:"build_number"`
	Commit   string `json:"source_sha"`
	Clean    bool   `json:"source_clean"`
	Date     string `json:"published_at"`
	Artifact struct {
		Name   string `json:"name"`
		Bytes  int64  `json:"bytes"`
		SHA256 string `json:"sha256"`
	} `json:"artifact"`
	ReceiptSHA256 string    `json:"receipt_sha256"`
	Delivery      *Delivery `json:"delivery,omitempty"`
}

type Delivery struct {
	SourceSHA256 string `json:"source_sha256"`
	Source       string `json:"source"`
	Package      string `json:"package_sha256"`
	Device       string `json:"device"`
	OS           string `json:"os"`
	Install      int64  `json:"install_bytes,omitempty"`
	Download     int64  `json:"download_bytes,omitempty"`
}

var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
var devicePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9., -]{0,60}$`)

func (size PackageSize) valid() bool {
	_, err := time.Parse(time.RFC3339, size.Date)
	if err != nil || !size.Clean || size.Schema != 1 || size.Platform != size.Product || size.Build <= 0 ||
		!versionPattern.MatchString(size.Version) || !commitPattern.MatchString(size.Commit) {
		return false
	}
	if size.Platform == "ios" {
		return size.App == "app.uniclipboard.UniClipboard" && size.Format == "ipa" && size.Arch == "arm64" && size.Artifact.Name == "UniClipboard.ipa"
	}
	if size.Platform != "android" || size.App != "app.uniclipboard.android" {
		return false
	}
	prefix := fmt.Sprintf("unic-android-%s-%d", size.Version, size.Build)
	if size.Format == "aab" {
		return size.Arch == "universal" && size.Artifact.Name == prefix+".aab"
	}
	return size.Format == "apk" && slices.Contains([]string{"arm64-v8a", "armeabi-v7a", "x86_64"}, size.Arch) &&
		size.Artifact.Name == prefix+"-"+size.Arch+".apk"
}

func MeasurePackage(path string) (PackageSize, error) {
	var size PackageSize
	data, err := os.ReadFile(path)
	if err != nil {
		return size, err
	}
	if json.Unmarshal(data, &size) != nil || size.Delivery != nil || !size.valid() {
		return size, errors.New("invalid release candidate receipt")
	}
	size.ReceiptSHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	file, err := os.Open(filepath.Join(filepath.Dir(path), size.Artifact.Name))
	if err != nil {
		return size, err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	count, err := io.Copy(hash, file)
	if err != nil || count != size.Artifact.Bytes || hex.EncodeToString(hash.Sum(nil)) != size.Artifact.SHA256 {
		return size, errors.New("package bytes or SHA-256 mismatch")
	}
	archive, err := zip.NewReader(file, count)
	if err != nil || !size.matchesArchive(archive) {
		return size, errors.New("wrong release archive or architecture")
	}
	data, err = os.ReadFile(path + ".delivery.json")
	if errors.Is(err, os.ErrNotExist) {
		return size, nil
	}
	if err != nil {
		return size, err
	}
	var delivery Delivery
	if json.Unmarshal(data, &delivery) != nil || !delivery.valid(size) {
		return size, errors.New("invalid device size estimate")
	}
	source, err := os.ReadFile(path + ".delivery.source")
	if err != nil || len(source) == 0 || fmt.Sprintf("%x", sha256.Sum256(source)) != delivery.SourceSHA256 {
		return size, errors.New("missing or altered device size source")
	}
	size.Delivery = &delivery
	return size, nil
}

func (size PackageSize) matchesArchive(archive *zip.Reader) bool {
	if size.Format == "ipa" {
		for _, entry := range archive.File {
			if strings.HasPrefix(entry.Name, "Payload/") && strings.Count(entry.Name, "/") == 2 && deviceExecutable(entry) {
				return true
			}
		}
		return false
	}
	required := []string{"AndroidManifest.xml", "lib/" + size.Arch + "/libgojni.so"}
	if size.Format == "aab" {
		required = []string{"BundleConfig.pb", "base/manifest/AndroidManifest.xml", "base/lib/arm64-v8a/libgojni.so", "base/lib/x86_64/libgojni.so"}
	}
	seen := map[string]bool{}
	for _, entry := range archive.File {
		if seen[entry.Name] {
			return false
		}
		seen[entry.Name] = entry.UncompressedSize64 > 0
		if strings.HasSuffix(entry.Name, ".so") && !slices.Contains(required, filepath.ToSlash(filepath.Dir(entry.Name))+"/libgojni.so") {
			return false
		}
	}
	return !slices.ContainsFunc(required, func(name string) bool { return !seen[name] })
}

func deviceExecutable(entry *zip.File) bool {
	if entry.Mode()&0o111 == 0 {
		return false
	}
	reader, err := entry.Open()
	if err != nil {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(reader, 256<<20))
	if closeErr := reader.Close(); err != nil || closeErr != nil {
		return false
	}
	image, err := macho.NewFile(bytes.NewReader(data))
	if err != nil || image.Type != macho.TypeExec || image.Cpu != macho.CpuArm64 {
		return false
	}
	for _, load := range image.Loads {
		raw := load.Raw()
		if len(raw) >= 24 && image.ByteOrder.Uint32(raw) == 0x32 {
			return image.ByteOrder.Uint32(raw[8:]) == 2
		}
	}
	return false
}

func (delivery Delivery) valid(size PackageSize) bool {
	source := size.Format == "ipa" && (delivery.Source == "app-store-connect" || delivery.Source == "app-thinning") ||
		size.Format == "aab" && (delivery.Source == "play-console" || delivery.Source == "bundletool" && delivery.Install == 0)
	return source && delivery.Package == size.Artifact.SHA256 && devicePattern.MatchString(delivery.Device) &&
		devicePattern.MatchString(delivery.OS) && delivery.Install >= 0 && delivery.Download >= 0 &&
		(delivery.Install > 0 || delivery.Download > 0)
}

func (size PackageSize) Comparable(other PackageSize) bool {
	if size.Platform != other.Platform || size.Format != other.Format || size.Arch != other.Arch ||
		size.Build == other.Build || size.Commit == other.Commit || size.Artifact.SHA256 == other.Artifact.SHA256 {
		return false
	}
	first, second := size.Delivery, other.Delivery
	return first == nil || second == nil || first.Device == second.Device && first.OS == second.OS && first.Source == second.Source
}
