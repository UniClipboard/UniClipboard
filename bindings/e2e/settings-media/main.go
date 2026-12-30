// Command settings-media exercises the mobile bridge against a disposable
// profile across independent processes.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/bindings/mobile"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/localcontent"
)

const payload = "Mobile file export fixture\n"
const heifPayload = "HEIF payload for the host decoder fixture\n"

type fixture struct {
	Received string          `json:"received"`
	Settings engine.Settings `json:"settings"`
	File     string          `json:"file"`
	Image    string          `json:"image"`
	PNGFile  string          `json:"png_file"`
	JPEGFile string          `json:"jpeg_file"`
	NextJPEG string          `json:"next_jpeg"`
	HEIFFile string          `json:"heif_file"`
	BadImage string          `json:"bad_image"`
	Folder   string          `json:"folder"`
	Text     string          `json:"text"`
	URL      string          `json:"url"`
}

type receipt struct {
	Checks            []string `json:"checks"`
	ImageSHA256       string   `json:"image_sha256"`
	FileSHA256        string   `json:"file_sha256"`
	HEIFSHA256        string   `json:"heif_sha256"`
	HEIFPreviewSHA256 string   `json:"heif_preview_sha256"`
}

type mediaFile struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type export struct {
	LeaseID   string      `json:"lease_id"`
	Directory string      `json:"directory"`
	Files     []mediaFile `json:"files"`
}

// fixtureFile uses the same streaming import interface as the native pickers.
type fixtureFile string

func (f fixtureFile) Size() int64     { return int64(len(f)) }
func (f fixtureFile) Version() string { return "fixture" }
func (f fixtureFile) Open() (mobile.FileStream, error) {
	return fixtureStream{strings.NewReader(string(f))}, nil
}

type fixtureStream struct{ *strings.Reader }

func (s fixtureStream) ReadChunk(maxBytes int) ([]byte, error) {
	chunk := make([]byte, min(maxBytes, s.Len()))
	if len(chunk) == 0 {
		return nil, nil
	}
	_, err := s.Read(chunk)
	return chunk, err
}

func (fixtureStream) Close() error { return nil }

// fixturePreview replaces only the native codec. The Go bridge keeps real
// history leases, file input, cache publication, and export.
type fixturePreview struct {
	output []byte
	calls  int
}

func (p *fixturePreview) EncodeImagePreview(sourcePath, destinationPath string, maxEdge int) error {
	p.calls++
	original, err := os.ReadFile(sourcePath)
	if err != nil {
		return err
	}
	require(string(original) == heifPayload, "the preview encoder did not get the original bytes")
	require(maxEdge > 0 && maxEdge <= 1024, "the preview encoder did not get a thumbnail size limit")
	if p.output == nil {
		return errors.New("fixture codec unavailable")
	}
	return os.WriteFile(destinationPath, p.output, 0o600)
}

func must[T any](result T, err error) T {
	check(err)
	return result
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func require(condition bool, message string) {
	if !condition {
		panic(message)
	}
}

func encode(value any) string { return string(must(json.Marshal(value))) }

func decode[T any](raw string) T {
	var result T
	check(json.Unmarshal([]byte(raw), &result))
	return result
}

func sha(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func pngFixture() []byte {
	var output bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	check(png.Encode(&output, img))
	return output.Bytes()
}

func jpegFixture(shade byte) []byte {
	var output bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 3, 2))
	for index := range img.Pix {
		img.Pix[index] = shade
	}
	check(jpeg.Encode(&output, img, nil))
	return output.Bytes()
}

func openMobile(dir string) *mobile.Engine {
	m := must(mobile.NewEngine(encode(map[string]string{
		"data_dir":  filepath.Join(dir, "profile"),
		"cache_dir": filepath.Join(dir, "cache"),
	})))
	check(m.Start(nil))
	return m
}

func commit(m *mobile.Engine, request, handleJSON string) string {
	handle := decode[engineapi.ContentHandle](handleJSON)
	defer m.ReleaseContent(string(handle.LeaseID))
	result := decode[engine.SubmissionResult](must(m.CommitContent(nil, encode(map[string]string{
		"request_id": request, "lease_id": string(handle.LeaseID),
	}))))
	require(result.HistoryID != "", "commit did not create history")
	return string(result.HistoryID)
}

func observeClipboardFiles(m *mobile.Engine) (string, string) {
	const epoch = "mobile-clipboard-fixture"
	const version = "1234:1:sample"
	must(m.ObserveClipboard(encode(map[string]string{
		"epoch": epoch, "sequence": "1", "mode": "baseline",
	})))
	type observationOutput struct {
		Disposition engineapi.Disposition `json:"disposition"`
		HistoryID   string                `json:"history_id"`
	}
	observe := func(sequence string, data []byte) observationOutput {
		handle := decode[engineapi.ContentHandle](must(m.ImportBytes("image/jpeg", "sample.JPEG", data)))
		defer func() { _ = m.ReleaseContent(string(handle.LeaseID)) }()
		copyID := "android-image:" + sha([]byte(version+"\x00img:"+sha(data)))
		return decode[observationOutput](must(m.ObserveClipboard(encode(map[string]string{
			"epoch": epoch, "sequence": sequence, "mode": "change", "lease_id": string(handle.LeaseID), "copy_id": copyID,
		}))))
	}
	first, second := jpegFixture(32), jpegFixture(160)
	require(len(first) == len(second) && !bytes.Equal(first, second), "clipboard JPEG pair needs equal sizes and distinct bytes")
	original := observe("2", first)
	require(original.HistoryID != "", "clipboard upload did not retain the file")
	distinct := observe("3", second)
	require(distinct.HistoryID != "" && distinct.HistoryID != original.HistoryID, "clipboard upload dropped a different file with the same name and size")
	repeat := observe("4", second)
	require(repeat.Disposition == engineapi.DispUnchanged && repeat.HistoryID == "", "an unchanged clipboard upload created another record")
	return original.HistoryID, distinct.HistoryID
}

func writeProfile(dir string) {
	m := openMobile(dir)
	initial := decode[engine.State](must(m.GetState()))
	settings := initial.Settings.Value
	settings.DeviceName = "Mobile M2 Fixture"
	settings.RendezvousURL = "https://example.invalid"
	settings.History = engineapi.HistoryCleanupSettings{
		AutoCleanup: false, RetentionDays: 7, MaxItems: 99, ExcludedTags: []string{"pinned", "starred"},
	}
	settings.Sync.Enabled = false
	settings.Sync.Automatic = false
	settings.Sync.OnRestore = true
	settings.Sync.Files = false
	settings.Sync.Introductions = false
	settings.Sync.CrossNetworkFileMaxBytes = 8 << 20
	settings.FileCache.MaxBytes = 0

	request := map[string]any{"expected_revision": strconv.FormatUint(initial.Settings.Revision, 10), "value": settings}
	saved := decode[engine.SettingsState](must(m.UpdateSettings(encode(request))))
	_, err := m.UpdateSettings(encode(request))
	require(err != nil && strings.Contains(err.Error(), `"code":"conflict"`), "stale settings revision was accepted")
	require(reflect.DeepEqual(settings, saved.Value), "effective settings differ from saved settings")

	firstJPEG, nextJPEG := observeClipboardFiles(m)
	f := fixture{
		Settings: saved.Value,
		File:     commit(m, "m2-file", must(m.ImportBytes("text/plain", "report.txt", []byte(payload)))),
		Image:    commit(m, "m2-image", must(m.ImportBytes(engine.MimePNG, "", pngFixture()))),
		PNGFile:  commit(m, "m2-png-file", must(m.ImportBytes("application/octet-stream", "sample.png", pngFixture()))),
		JPEGFile: firstJPEG,
		NextJPEG: nextJPEG,
		HEIFFile: commit(m, "m2-heif-file", must(m.ImportFileSource("original.HEIC", "application/octet-stream", true, fixtureFile(heifPayload)))),
		BadImage: commit(m, "m2-bad-image", must(m.ImportBytes("image/png", "invalid.png", []byte(payload)))),
		Text:     commit(m, "m2-text", must(m.ImportText("Alpine meadow ribbon", "", ""))),
		URL:      commit(m, "m2-url", must(m.ImportText("https://example.com/?unic-m02=simulator", "", ""))),
	}
	jpegItem := decode[engineapi.HistoryItem](must(m.GetHistoryItem(f.JPEGFile)))
	must(m.UpdateHistoryItem(encode(map[string]any{
		"id": f.JPEGFile, "expected_revision": strconv.FormatUint(jpegItem.Revision, 10), "tags": []string{"pinned"},
	})))
	check(m.Close(nil))
	f.Folder, f.Received = seedFiles(dir)
	check(os.WriteFile(filepath.Join(dir, "fixture.json"), []byte(encode(f)), 0600))
}

// Seed the post-publication reference in the writer. The reader exercises the
// mobile resolver after restart without a live peer or a real device.
type inboxSource struct{ localcontent.PathSource }

func (s inboxSource) PersistentRef() string { return "mobile-received:" + filepath.Base(s.Path) }

const receivedSize = 101 << 20

func seedFiles(dir string) (string, string) {
	ctx := context.Background()
	core := must(engine.New(ctx, engine.Options{
		DataDir:  filepath.Join(dir, "profile"),
		CacheDir: filepath.Join(dir, "cache"),
		Settings: engine.DefaultSettings(),
	}))
	defer core.Close(ctx)
	check(core.Start(ctx))
	manifest := encode(directory.Manifest{
		Roots: []directory.Root{{Name: "reports", Directory: true}},
		Entries: []directory.Entry{
			{Directory: true},
			{Path: "report.txt", Size: int64(len(payload)), SHA256: sha([]byte(payload))},
		},
	})
	handle := must(core.ImportContent(ctx, engineapi.ContentInput{
		Representations: []engineapi.RepresentationInput{{
			MIME: directory.MIME, Size: int64(len(manifest)), Reader: strings.NewReader(manifest),
		}},
		Files: []engineapi.FileInput{{
			Name: "report.txt", MIME: "text/plain", Size: int64(len(payload)), Reader: strings.NewReader(payload),
		}},
	}))
	defer core.ReleaseContent(ctx, handle.LeaseID)
	result := must(core.CommitContent(ctx, engineapi.CommitRequest{RequestID: "m2-folder", LeaseID: handle.LeaseID}))
	require(result.HistoryID != "", "folder fixture was not persisted")
	inbox := filepath.Join(dir, "profile", "received")
	check(os.MkdirAll(inbox, 0o700))
	path := filepath.Join(inbox, "batch.bin")
	file := must(os.Create(path))
	check(file.Truncate(receivedSize))
	_, err := file.WriteAt([]byte(payload), receivedSize-int64(len(payload)))
	check(err)
	check(file.Close())
	received := must(core.ImportContent(ctx, engineapi.ContentInput{Files: []engineapi.FileInput{{
		Name: "batch.bin", Size: receivedSize, Source: inboxSource{localcontent.PathSource{Path: path}},
	}}}))
	r := must(core.CommitContent(ctx, engineapi.CommitRequest{RequestID: "inbox", LeaseID: received.LeaseID, LocalOnly: true}))
	check(core.ReleaseContent(ctx, received.LeaseID))
	require(r.HistoryID != "", "private inbox fixture was not committed")
	return string(result.HistoryID), string(r.HistoryID)
}

func verifyInbox(dir string, m *mobile.Engine, id string) {
	before := decode[map[string]int64](must(m.GetStorageUsage()))
	require(before["received_bytes"] == receivedSize && before["database_bytes"] > 0 && before["total_bytes"] >= receivedSize+before["database_bytes"], "storage omitted the database or inbox")
	original := filepath.Join(dir, "profile", "received", "batch.bin")
	out := decode[export](must(m.PrepareHistorySave(id)))
	require(out.LeaseID != "" && len(out.Files) == 1 && out.Files[0].Path == original &&
		os.SameFile(must(os.Stat(original)), must(os.Stat(out.Files[0].Path))), "save copied the private payload")
	during := decode[map[string]int64](must(m.GetStorageUsage()))
	require(during["received_bytes"] == receivedSize && during["total_bytes"] < before["total_bytes"]+receivedSize &&
		during["cache_bytes"] < before["cache_bytes"]+receivedSize, "storage counted the save input twice")
	dest := filepath.Join(dir, "saved.bin")
	src := must(os.Open(out.Files[0].Path))
	save := must(os.Create(dest))
	require(must(io.Copy(save, src)) == receivedSize, "incomplete save")
	check(save.Close())
	check(src.Close())
	check(m.ReleaseContent(out.LeaseID))
	check(os.RemoveAll(out.Directory))
	item := decode[engineapi.HistoryItem](must(m.GetHistoryItem(id)))
	check(m.DeleteHistoryItem(id, strconv.FormatUint(item.Revision, 10)))
	after := decode[map[string]int64](must(m.GetStorageUsage()))
	require(after["received_bytes"] == 0 && os.IsNotExist(fileError(original)), "delete retained private payload")
	saved := must(os.Open(dest))
	buf := make([]byte, len(payload))
	must(saved.ReadAt(buf, receivedSize-int64(len(payload))))
	check(saved.Close())
	require(bytes.Equal(buf, []byte(payload)), "deleted or altered user copy")
}

func verifyProfile(dir string) {
	f := decode[fixture](string(must(os.ReadFile(filepath.Join(dir, "fixture.json")))))
	m := openMobile(dir)
	defer m.Close(nil)
	current := decode[engine.State](must(m.GetState()))
	require(reflect.DeepEqual(current.Settings.Value, f.Settings), "settings changed after process restart")
	require(current.Capabilities.Effective.Observe == engineapi.AbilityUnavailable, "clipboard capability was not reported")
	cache := decode[engineapi.FileCacheState](must(m.GetFileCacheState()))
	require(cache.StoredBytes == 0 && cache.ReservedBytes == 0, "fixture unexpectedly uses received file cache")
	verifyInbox(dir, m, f.Received)

	meta := decode[[]engineapi.PartDescriptor](must(m.HistoryFileMetadata(f.File)))
	require(len(meta) == 1 && meta[0].Name == "report.txt" && meta[0].MIME == "text/plain" &&
		meta[0].Size == int64(len(payload)), "file metadata differs from original")
	file := decode[export](must(m.StageHistoryExport(f.File, false)))
	require(len(file.Files) == 1 && file.Files[0].Name == "report.txt", "export did not preserve the filename")
	fileBytes := must(os.ReadFile(file.Files[0].Path))
	require(bytes.Equal(fileBytes, []byte(payload)), "file export bytes changed")

	img := decode[export](must(m.StageHistoryExport(f.Image, true)))
	require(len(img.Files) == 1 && filepath.Ext(img.Files[0].Name) == ".png", "photo export did not preserve PNG format")
	imgBytes := must(os.ReadFile(img.Files[0].Path))
	require(bytes.Equal(imgBytes, pngFixture()), "photo export bytes changed")

	type folderListing struct {
		Entries []struct {
			Path      string `json:"path"`
			Directory bool   `json:"directory"`
			Size      int64  `json:"size"`
		}
		Truncated bool
	}
	folder := decode[folderListing](must(m.ListHistoryFolder(f.Folder, 200)))
	require(len(folder.Entries) == 2 && folder.Entries[0].Directory && !folder.Truncated &&
		folder.Entries[1].Path == "reports/report.txt" && folder.Entries[1].Size == int64(len(payload)),
		"folder listing did not preserve nested path and size")
	bounded := decode[folderListing](must(m.ListHistoryFolder(f.Folder, 1)))
	require(len(bounded.Entries) == 1 && bounded.Truncated, "folder limit did not indicate truncation")

	preview := decode[mediaFile](must(m.ExportHistoryImagePreview(f.Image)))
	require(filepath.Ext(preview.Path) == ".png", "preview lacks its media extension")
	for _, fixture := range []struct {
		id, name, extension string
		data                []byte
	}{
		{f.PNGFile, "sample.png", ".png", pngFixture()},
		{f.JPEGFile, "sample.JPEG", ".jpg", jpegFixture(32)},
		{f.NextJPEG, "sample.JPEG", ".jpg", jpegFixture(160)},
	} {
		item := decode[engineapi.HistoryItem](must(m.GetHistoryItem(fixture.id)))
		require(item.Kind == engineapi.HistoryFiles, "preview changed the history kind")
		path := decode[mediaFile](must(m.ExportHistoryImagePreview(fixture.id))).Path
		require(filepath.Ext(path) == fixture.extension && bytes.Equal(must(os.ReadFile(path)), fixture.data),
			"file preview changed its format or bytes")
		original := decode[export](must(m.StageHistoryExport(fixture.id, false)))
		require(len(original.Files) == 1 && original.Files[0].Name == fixture.name &&
			bytes.Equal(must(os.ReadFile(original.Files[0].Path)), fixture.data), "file export changed its name or bytes")
	}
	for _, id := range []string{f.BadImage, f.File, f.Folder} {
		_, err := m.ExportHistoryImagePreview(id)
		require(err != nil, "ineligible file produced an image preview")
	}
	candidates := decode[engineapi.HistoryPage](must(m.ListKeyboardHistory(50, false)))
	seen := make(map[string]bool)
	for _, item := range candidates.Items {
		seen[string(item.ID)] = true
	}
	require(seen[f.PNGFile] && seen[f.JPEGFile] && seen[f.Image] && seen[f.Text] && !seen[f.File] && !seen[f.Folder],
		"keyboard candidates did not include image files alongside existing text and images")
	ordered := decode[engineapi.HistoryPage](must(m.ListHistory(`{"limit":50}`)))
	matched := 0
	for _, item := range ordered.Items {
		if seen[string(item.ID)] {
			require(matched < len(candidates.Items) && candidates.Items[matched].ID == item.ID,
				"keyboard candidates changed the Engine history order")
			matched++
		}
	}
	require(matched == len(candidates.Items), "missing or duplicate keyboard candidate")
	boundedCandidates := decode[engineapi.HistoryPage](must(m.ListKeyboardHistory(1, false)))
	require(len(boundedCandidates.Items) == 2 && string(boundedCandidates.Items[0].ID) == f.URL &&
		boundedCandidates.Items[1].Kind == engineapi.HistoryFiles && boundedCandidates.NextCursor == "",
		"keyboard image files displaced the regular window")
	pinned := decode[engineapi.HistoryPage](must(m.ListKeyboardHistory(25, true)))
	require(len(pinned.Items) == 1 && string(pinned.Items[0].ID) == f.JPEGFile,
		"keyboard pinned candidates did not retain the pinned JPEG")
	check(m.ClearHistoryPreviews())
	require(os.IsNotExist(fileError(preview.Path)), "preview was not cleared")
	preview = decode[mediaFile](must(m.ExportHistoryImagePreview(f.Image)))
	item := decode[engineapi.HistoryItem](must(m.GetHistoryItem(f.Image)))
	check(m.DeleteHistoryItem(f.Image, strconv.FormatUint(item.Revision, 10)))
	check(m.ReconcileHistoryPreviews())
	require(os.IsNotExist(fileError(preview.Path)), "deleted history left an orphaned preview")

	heifHash, heifPreviewHash := verifyHEIFPreview(m, f.HEIFFile)
	fmt.Println(encode(receipt{
		Checks: []string{"settings-conflict", "settings-process-restart", "capabilities", "file-cache-usage",
			"private-inbox-101MiB", "storage-breakdown", "save-same-file", "release-private-keep-saved",
			"file-metadata", "file-export-bytes", "photo-export-bytes", "folder-listing", "folder-limit", "preview-cleanup",
			"image-file-previews", "image-file-originals", "ineligible-preview-fallback", "keyboard-image-file-candidates",
			"keyboard-history-order", "keyboard-pinned-image-file", "heif-preview-bounds", "heif-preview-cache", "heif-original-file",
			"clipboard-original-file-bytes", "clipboard-same-name-and-size", "clipboard-original-file-deduplication"},
		FileSHA256: sha(fileBytes), ImageSHA256: sha(imgBytes), HEIFSHA256: heifHash, HEIFPreviewSHA256: heifPreviewHash,
	}))
}

func verifyHEIFPreview(m *mobile.Engine, id string) (string, string) {
	item := decode[engineapi.HistoryItem](must(m.GetHistoryItem(id)))
	require(item.Kind == engineapi.HistoryFiles && len(item.Parts) == 1, "the original photo did not remain a file")

	encoder := &fixturePreview{}
	_, err := m.ExportHistoryImagePreviewWithEncoder(id, encoder)
	require(err != nil && !strings.Contains(err.Error(), "fixture codec"), "codec failure was missing or leaked")
	var oversized bytes.Buffer
	check(png.Encode(&oversized, image.NewGray(image.Rect(0, 0, 1025, 1))))
	encoder.output = oversized.Bytes()
	_, err = m.ExportHistoryImagePreviewWithEncoder(id, encoder)
	require(err != nil, "an oversized thumbnail was published")

	encoder.output = pngFixture()
	preview := decode[mediaFile](must(m.ExportHistoryImagePreviewWithEncoder(id, encoder)))
	previewBytes := must(os.ReadFile(preview.Path))
	require(filepath.Ext(preview.Path) == ".png" && bytes.Equal(previewBytes, encoder.output), "invalid derived preview")
	cached := decode[mediaFile](must(m.ExportHistoryImagePreviewWithEncoder(id, encoder)))
	require(cached.Path == preview.Path && encoder.calls == 3, "cached preview was regenerated")

	check(m.ClearHistoryPreviews())
	require(os.IsNotExist(fileError(preview.Path)), "clearing previews left the derived PNG")
	original := decode[export](must(m.StageHistoryExport(id, false)))
	require(len(original.Files) == 1 && original.Files[0].Name == "original.HEIC", "the original filename changed")
	originalBytes := must(os.ReadFile(original.Files[0].Path))
	require(string(originalBytes) == heifPayload, "the original photo bytes changed")
	return sha(originalBytes), sha(previewBytes)
}

func fileError(path string) error {
	_, err := os.Stat(path)
	return err
}

func main() {
	if len(os.Args) == 3 {
		if os.Args[1] == "write" {
			writeProfile(os.Args[2])
		} else {
			verifyProfile(os.Args[2])
		}
		return
	}
	dir := must(os.MkdirTemp("", "unic-mobile-m2-"))
	defer os.RemoveAll(dir)
	dir = must(filepath.EvalSymlinks(dir))
	binary := must(os.Executable())
	for _, phase := range []string{"write", "read"} {
		command := exec.Command(binary, phase, dir)
		command.Stdout, command.Stderr = os.Stdout, os.Stderr
		check(command.Run())
	}
}
