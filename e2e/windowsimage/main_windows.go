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
	"path/filepath"
	"time"

	"golang.design/x/clipboard"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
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
	Fixture string   `json:"fixture"`
	Cases   []result `json:"cases"`
	Failure string   `json:"failure,omitempty"`
}

func main() {
	fixtureDir := flag.String("fixtures", "", "directory with original-image-v2 fixtures")
	flag.Parse()
	out := receipt{Fixture: "windows_native_registered_mime"}
	if *fixtureDir == "" {
		out.Failure = "fixtures directory is required"
		write(out)
		os.Exit(2)
	}
	if err := run(*fixtureDir, &out); err != nil {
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

func run(fixtures string, out *receipt) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	board, err := nativeboard.New()
	if err != nil {
		return fmt.Errorf("interactive native board unavailable: %w", err)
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
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 0, 0}
	for _, test := range []struct {
		name, mime string
		data       []byte
	}{
		{"png", clip.PNG, pngBytes}, {"jpeg", clip.JPEG, jpegData.Bytes()},
		{"tiff", clip.TIFF, tiff}, {"webp", clip.WebP, webp},
		{"gif", clip.GIF, gif}, {"heic", clip.HEIC, heic}, {"heif", clip.HEIF, heif},
	} {
		if err := checkImage(ctx, board, eng, test.name, test.mime, test.data, out); err != nil {
			return err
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
	if err := board.Write(clip.Snapshot{Parts: []clip.Part{{Format: clip.WebP, Data: webp}}}); err == nil || !hasCode(err, imagecapture.Unsupported) {
		return fmt.Errorf("unsupported native write: %w", err)
	}
	out.Cases = append(out.Cases, result{Name: "unsupported_write", ErrorCode: string(imagecapture.Unsupported), Status: "PASS"})
	if err := checkBitmap(ctx, board, eng, pngBytes, out); err != nil {
		return err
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
	h, err := eng.ImportContent(ctx, engine.ContentInput{Representations: []engine.RepresentationInput{{MIME: clip.PNG, Size: int64(len(data)), Reader: bytes.NewReader(data)}}})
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
	h, err := eng.ImportContent(ctx, engine.ContentInput{Representations: []engine.RepresentationInput{{MIME: mime, Size: int64(len(body)), Reader: bytes.NewReader(snapshot.Parts[0].Data)}}})
	if err != nil {
		return fmt.Errorf("%s engine import: %w", name, err)
	}
	defer func() { _ = eng.ReleaseContent(ctx, h.LeaseID) }()
	if len(h.Content.Parts) != 1 || h.Content.Parts[0].Kind != engine.PartRepresentation || h.Content.Parts[0].MIME != mime {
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
