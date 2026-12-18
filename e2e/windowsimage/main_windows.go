//go:build windows

// Command windowsimage checks real Win32 clipboard image offers in an
// interactive, disposable Windows session. It uses only synthetic content.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.design/x/clipboard"
	"golang.org/x/image/tiff"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/imagecapture"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/nativeboard"
)

type result struct {
	Name         string `json:"name"`
	MIME         string `json:"mime,omitempty"`
	SourceSHA256 string `json:"source_sha256,omitempty"`
	BoardSHA256  string `json:"board_sha256,omitempty"`
	EngineSHA256 string `json:"engine_sha256,omitempty"`
	PartKind     string `json:"part_kind,omitempty"`
	Derived      bool   `json:"derived,omitempty"`
	ErrorCode    string `json:"error_code,omitempty"`
	Status       string `json:"status"`
}

type receipt struct {
	Fixture       string   `json:"fixture"`
	BinarySHA256  string   `json:"binary_sha256"`
	DaemonSHA256  string   `json:"daemon_sha256,omitempty"`
	ReadFormats   []string `json:"read_formats,omitempty"`
	DerivePNGFrom []string `json:"derive_png_from,omitempty"`
	WriteFormats  []string `json:"write_formats,omitempty"`
	Cases         []result `json:"cases"`
	Failure       string   `json:"failure,omitempty"`
}

func main() {
	fixtureDir := flag.String("fixtures", "", "directory with original-image-v2 fixtures")
	daemon := flag.String("daemon", "", "isolated unicd executable for native host capability acceptance")
	copyOnly := flag.String("copy-image", "", "publish one fixture under its registered image MIME for a paired mobile receiver")
	flag.Parse()
	if *copyOnly != "" {
		if err := copyFixture(*copyOnly); err != nil {
			os.Exit(1)
		}
		return
	}
	out := receipt{Fixture: "windows_native_registered_mime"}
	self, err := os.Executable()
	if err == nil {
		var body []byte
		body, err = os.ReadFile(self)
		if err == nil {
			out.BinarySHA256 = digest(body)
		}
	}
	if err != nil {
		out.Failure = fmt.Sprintf("hash fixture executable: %v", err)
		write(out)
		os.Exit(2)
	}
	if *fixtureDir == "" {
		out.Failure = "fixtures directory is required"
		write(out)
		os.Exit(2)
	}
	if err := run(*fixtureDir, *daemon, &out); err != nil {
		out.Failure = err.Error()
		write(out)
		os.Exit(1)
	}
	write(out)
}

func write(v receipt) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func run(fixtures, daemon string, out *receipt) error {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	board, err := nativeboard.New()
	if err != nil {
		return fmt.Errorf("interactive native board unavailable: %w", err)
	}
	if daemon != "" {
		if err := checkCapabilities(ctx, daemon, out); err != nil {
			return err
		}
	}
	dataDir, err := os.MkdirTemp("", "unic-2738-windows-image-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dataDir) }()
	eng, err := engine.New(ctx, engine.Options{DataDir: dataDir, Settings: engine.DefaultSettings()})
	if err != nil {
		return fmt.Errorf("engine new: %w", err)
	}
	defer func() { _ = eng.Close(context.Background()) }()

	fixture := func(name string) ([]byte, error) { return os.ReadFile(filepath.Join(fixtures, name)) }
	pngBytes, err := fixture("source.png")
	if err != nil {
		return err
	}
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		return err
	}
	webp, err := fixture("animation.webp")
	if err != nil {
		return err
	}
	gif, err := fixture("animation.gif")
	if err != nil {
		return err
	}
	heic, err := fixture("still.heic")
	if err != nil {
		return err
	}
	heif, err := fixture("still.heif")
	if err != nil {
		return err
	}
	var tif bytes.Buffer
	if err := tiff.Encode(&tif, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		return err
	}
	if err := eng.Start(ctx); err != nil {
		return err
	}
	if err := eng.UpdateHostCapabilities(ctx, engineapi.HostCapabilities{Apply: engineapi.AbilityAvailable, Observe: engineapi.AbilityAvailable, ReadFormats: out.ReadFormats, WriteFormats: out.WriteFormats, DerivePNGFrom: out.DerivePNGFrom}); err != nil {
		return err
	}
	host := clipboardintegration.New(clipboardintegration.Local{Engine: eng}, board, 0, nil)
	for _, test := range []struct {
		name, mime string
		data       []byte
	}{
		{"png", clip.PNG, pngBytes}, {"jpeg", clip.JPEG, jpegData.Bytes()},
		{"tiff", clip.TIFF, tif.Bytes()}, {"webp", clip.WebP, webp},
		{"gif", clip.GIF, gif}, {"heic", clip.HEIC, heic}, {"heif", clip.HEIF, heif},
	} {
		if err := checkImage(ctx, board, eng, test.name, test.mime, test.data, out); err != nil {
			return err
		}
		if daemon != "" {
			host.Initialize(ctx)
			if err := checkPaste(ctx, host, eng, test.mime, test.data, out); err != nil {
				return fmt.Errorf("%s paste: %w", test.name, err)
			}
		}

	}
	if err := checkSelected(ctx, board, eng, "multi_gif_png", []clipboard.Item{
		{Format: clipboard.Register(clip.PNG), Bytes: pngBytes},
		{Format: clipboard.Register(clip.GIF), Bytes: gif},
	}, clip.GIF, gif, out); err != nil {
		return err
	}
	if err := checkInvalid(ctx, board, "wrong_gif_container", []clipboard.Item{
		{Format: clipboard.Register(clip.GIF), Bytes: pngBytes},
		{Format: clipboard.Register(clip.PNG), Bytes: pngBytes},
	}, imagecapture.InvalidArgument, out); err != nil {
		return err
	}
	if err := checkInvalid(ctx, board, "png_over_limit", []clipboard.Item{
		{Format: clipboard.Register(clip.PNG), Bytes: make([]byte, (64<<20)+1)},
	}, imagecapture.LimitExceeded, out); err != nil {
		return err
	}
	if err := board.Write(clip.Snapshot{WriteMarker: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Parts: []clip.Part{{Format: clip.PNG, Data: pngBytes}}}); err != nil {
		return err
	}
	marked, err := board.Read()
	if err != nil || marked.WriteMarker != "ABCDEFGHIJKLMNOPQRSTUVWXYZ" || len(marked.Parts) != 1 || marked.Parts[0].Format != clip.PNG {
		return errors.New("native write marker did not survive PNG read-back")
	}
	out.Cases = append(out.Cases, result{Name: "native_write_marker", MIME: clip.PNG, Status: "PASS"})
	if err := board.Write(clip.Snapshot{Parts: []clip.Part{{Format: clip.WebP, Data: webp}}}); err == nil || !hasCode(err, imagecapture.Unsupported) {
		return fmt.Errorf("unsupported native write: %w", err)
	}
	out.Cases = append(out.Cases, result{Name: "unsupported_write", ErrorCode: string(imagecapture.Unsupported), Status: "PASS"})
	if err := checkBitmap(ctx, board, eng, pngBytes, out); err != nil {
		return err
	}
	return nil
}

func checkCapabilities(ctx context.Context, daemon string, out *receipt) error {
	body, err := os.ReadFile(daemon)
	if err != nil {
		return fmt.Errorf("read daemon: %w", err)
	}
	out.DaemonSHA256 = digest(body)
	root, err := os.MkdirTemp("", "unic2738-win-caps-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(root) }()
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte("[sync]\nenabled = false\n[telemetry]\nenabled = false\n"), 0o600); err != nil {
		return err
	}
	socket := filepath.Join(root, "u.sock")
	log, err := os.Create(filepath.Join(root, "unicd.log"))
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	cmd := exec.CommandContext(ctx, daemon)
	cmd.Env = append(os.Environ(), "UNIC_HOME="+root, "UNIC_SOCK="+socket)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start isolated daemon: %w", err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	client := api.NewClient(socket)
	var ready bool
	for range 100 {
		request, cancel := context.WithTimeout(ctx, time.Second)
		_, err = client.Service(request)
		cancel()
		if err == nil {
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		return fmt.Errorf("isolated daemon did not start: %w", err)
	}
	request, cancel := context.WithTimeout(ctx, 20*time.Second)
	err = client.EnableDesktopClipboard(request)
	cancel()
	if err != nil {
		return fmt.Errorf("enable native clipboard adapter: %w", err)
	}
	request, cancel = context.WithTimeout(ctx, 5*time.Second)
	caps, err := client.Capabilities(request)
	cancel()
	if err != nil {
		return fmt.Errorf("read native capabilities: %w", err)
	}
	out.DerivePNGFrom = caps.Host.DerivePNGFrom
	out.ReadFormats, out.WriteFormats = caps.Host.ReadFormats, caps.Host.WriteFormats
	for _, mime := range []string{clip.PNG, clip.JPEG, clip.TIFF, clip.WebP, clip.GIF, clip.HEIC, clip.HEIF} {
		if !slices.Contains(out.ReadFormats, mime) {
			return fmt.Errorf("native read capability missing: %s", mime)
		}
		if mime != clip.PNG && slices.Contains(out.WriteFormats, mime) {
			return fmt.Errorf("unverified native write capability claimed: %s", mime)
		}
	}
	if !slices.Contains(out.WriteFormats, clip.PNG) {
		return errors.New("native PNG write capability missing")
	}
	return nil
}

func checkBitmap(ctx context.Context, board *nativeboard.Board, eng *engine.Engine, source []byte, out *receipt) error {
	if _, err := clipboard.WriteAll(ctx, clipboard.Item{Format: clipboard.FmtImage, Bytes: source}); err != nil {
		return fmt.Errorf("bitmap write: %w", err)
	}
	snapshot, err := board.Read()
	if err != nil {
		return fmt.Errorf("bitmap native read: %w", err)
	}
	if len(snapshot.Parts) != 1 || snapshot.Parts[0].Format != clip.PNG || len(snapshot.Files) != 0 {
		return fmt.Errorf("bitmap native format mismatch: parts=%d files=%d", len(snapshot.Parts), len(snapshot.Files))
	}
	originalImage, err := png.Decode(bytes.NewReader(source))
	if err != nil {
		return fmt.Errorf("bitmap original decode: %w", err)
	}
	derivedImage, err := png.Decode(bytes.NewReader(snapshot.Parts[0].Data))
	if err != nil {
		return fmt.Errorf("bitmap derived decode: %w", err)
	}
	if !originalImage.Bounds().Eq(derivedImage.Bounds()) {
		return errors.New("bitmap dimensions changed")
	}
	data := snapshot.Parts[0].Data
	h, err := eng.ImportContent(ctx, engineapi.ContentInput{Representations: []engineapi.RepresentationInput{{MIME: clip.PNG, Size: int64(len(data)), Reader: bytes.NewReader(data)}}})
	if err != nil {
		return fmt.Errorf("bitmap engine import: %w", err)
	}
	defer func() { _ = eng.ReleaseContent(ctx, h.LeaseID) }()
	r, err := eng.ReadContent(ctx, h.LeaseID, h.Content.Parts[0].ID)
	if err != nil {
		return fmt.Errorf("bitmap engine export open: %w", err)
	}
	exported, readErr := io.ReadAll(r)
	closeErr := r.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return fmt.Errorf("bitmap engine export read: %w", err)
	}
	if !bytes.Equal(exported, data) {
		return errors.New("bitmap derived bytes changed in Engine")
	}
	out.Cases = append(out.Cases, result{Name: "bitmap_derived_png", MIME: clip.PNG, SourceSHA256: digest(source), BoardSHA256: digest(data), EngineSHA256: digest(exported), PartKind: string(h.Content.Parts[0].Kind), Derived: true, Status: "PASS"})
	return nil
}

func checkImage(ctx context.Context, board *nativeboard.Board, eng *engine.Engine, name, mime string, body []byte, out *receipt) error {
	return checkSelected(ctx, board, eng, name, []clipboard.Item{{Format: clipboard.Register(mime), Bytes: body}}, mime, body, out)
}

func checkSelected(ctx context.Context, board *nativeboard.Board, eng *engine.Engine, name string, items []clipboard.Item, mime string, body []byte, out *receipt) error {
	opts := make([]clipboard.Option, len(items))
	for i := range items {
		opts[i] = items[i]
	}
	if _, err := clipboard.WriteAll(ctx, opts...); err != nil {
		return fmt.Errorf("%s write: %w", name, err)
	}
	snapshot, err := board.Read()
	if err != nil {
		return fmt.Errorf("%s native read: %w", name, err)
	}
	if len(snapshot.Files) != 0 || len(snapshot.Parts) != 1 || snapshot.Parts[0].Format != mime || !bytes.Equal(snapshot.Parts[0].Data, body) {
		return fmt.Errorf("%s native MIME or bytes mismatch: parts=%d files=%d", name, len(snapshot.Parts), len(snapshot.Files))
	}
	h, err := eng.ImportContent(ctx, engineapi.ContentInput{Representations: []engineapi.RepresentationInput{{MIME: mime, Size: int64(len(body)), Reader: bytes.NewReader(snapshot.Parts[0].Data)}}})
	if err != nil {
		return fmt.Errorf("%s engine import: %w", name, err)
	}
	defer func() { _ = eng.ReleaseContent(ctx, h.LeaseID) }()
	if len(h.Content.Parts) != 1 || h.Content.Parts[0].Kind != engineapi.PartRepresentation || h.Content.Parts[0].MIME != mime {
		return fmt.Errorf("%s engine descriptor mismatch", name)
	}
	r, err := eng.ReadContent(ctx, h.LeaseID, h.Content.Parts[0].ID)
	if err != nil {
		return fmt.Errorf("%s engine export open: %w", name, err)
	}
	exported, readErr := io.ReadAll(r)
	closeErr := r.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return fmt.Errorf("%s engine export read: %w", name, err)
	}
	if !bytes.Equal(exported, body) {
		return fmt.Errorf("%s engine export byte mismatch", name)
	}
	out.Cases = append(out.Cases, result{Name: name, MIME: mime, SourceSHA256: digest(body), BoardSHA256: digest(snapshot.Parts[0].Data), EngineSHA256: digest(exported), PartKind: string(h.Content.Parts[0].Kind), Status: "PASS"})
	return nil
}

func checkInvalid(ctx context.Context, board *nativeboard.Board, name string, items []clipboard.Item, code imagecapture.Code, out *receipt) error {
	opts := make([]clipboard.Option, len(items))
	for i := range items {
		opts[i] = items[i]
	}
	if _, err := clipboard.WriteAll(ctx, opts...); err != nil {
		return fmt.Errorf("%s write: %w", name, err)
	}
	_, err := board.Read()
	if !hasCode(err, code) {
		return fmt.Errorf("%s native read code: got %w, want %s", name, err, code)
	}
	out.Cases = append(out.Cases, result{Name: name, ErrorCode: string(code), Status: "PASS"})
	return nil
}

func hasCode(err error, code imagecapture.Code) bool {
	var imageErr *imagecapture.Error
	return errors.As(err, &imageErr) && imageErr.Code == code
}

func digest(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

// checkPaste requires both a verified native PNG and a consumable Win32 bitmap.
func checkPaste(ctx context.Context, host *clipboardintegration.Clipboard, eng *engine.Engine, mime string, data []byte, out *receipt) error {
	h, err := eng.ImportContent(ctx, engineapi.ContentInput{Representations: []engineapi.RepresentationInput{{MIME: mime, Size: int64(len(data)), Reader: bytes.NewReader(data)}}})
	if err != nil {
		return err
	}
	defer func() { _ = eng.ReleaseContent(ctx, h.LeaseID) }()
	commit, err := eng.CommitContent(ctx, engineapi.CommitRequest{RequestID: engineapi.RequestID("paste-" + filepath.Base(mime)), LeaseID: h.LeaseID, LocalOnly: true})
	if err != nil {
		return err
	}
	if err = host.UseHistory(ctx, commit.HistoryID); err != nil {
		return err
	}
	bitmap, err := clipboard.Read(ctx, clipboard.FmtImage)
	if err != nil {
		return err
	}
	if _, err = png.Decode(bytes.NewReader(bitmap)); err != nil {
		return err
	}
	out.Cases = append(out.Cases, result{Name: "paste_" + filepath.Base(mime), MIME: mime, Derived: mime != clip.PNG, SourceSHA256: digest(data), BoardSHA256: digest(bitmap), Status: "PASS"})
	return nil
}

// copyFixture is an independent clipboard producer. Never submit content to
// Engine here: the running Windows adapter must observe the OS clipboard.
func copyFixture(path string) error {
	mime := "image/" + strings.TrimPrefix(filepath.Ext(path), ".")
	if !clip.IsOriginalImage(mime) && mime != clip.PNG {
		return errors.New("unsupported fixture")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	board, err := nativeboard.New()
	if err != nil {
		return err
	}
	before := board.ClipboardGeneration()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err = clipboard.WriteAll(ctx, clipboard.Item{Format: clipboard.Register(mime), Bytes: data}); err != nil {
		return err
	}
	snapshot, err := board.Read()
	if err != nil {
		return err
	}
	if before == board.ClipboardGeneration() || len(snapshot.Files) != 0 || len(snapshot.Parts) != 1 || snapshot.Parts[0].Format != mime || !bytes.Equal(data, snapshot.Parts[0].Data) {
		return errors.New("native clipboard mismatch")
	}
	fmt.Println(digest(data))
	return nil
}
