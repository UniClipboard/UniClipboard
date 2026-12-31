//go:build linux || windows

package nativeboard

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.design/x/clipboard"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
)

const writeMarkerFormat = "application/x-unic-image-write"

func markerOptions(s clip.Snapshot) []clipboard.Option {
	if s.WriteMarker == "" {
		return nil
	}
	return []clipboard.Option{clipboard.Item{Format: clipboard.Register(writeMarkerFormat), Bytes: []byte(s.WriteMarker)}}
}

const maxRepresentation = 64 << 20

// Board uses the native clipboard of the daemon's interactive desktop.
type Board struct {
	fileClipboard
	read              func() (clip.Snapshot, error)
	write             func(clip.Snapshot) error
	generation        func() (string, error)
	verifiedImageRead bool
}

func (b *Board) SupportsOriginalImageRead() bool { return b != nil && b.verifiedImageRead }

func (b *Board) Read() (clip.Snapshot, error) {
	if b.read != nil {
		return b.read()
	}
	ctx, cancel := context.WithTimeout(context.Background(), desktopReadTimeout)
	defer cancel()
	revision, app := ClipboardSource()
	generation := b.ClipboardGeneration()
	if b.generation != nil && generation == "" {
		return clip.Snapshot{}, errors.New("clipboard selection unavailable")
	}
	out := clip.Snapshot{CopyID: generation, SourceApplication: app}
	paths, err := b.readFiles(ctx, revision)
	if err != nil && !errors.Is(err, clipboard.ErrNoData) {
		return clip.Snapshot{}, err
	}
	out.Files = clipboardFiles(paths)
	if len(out.Files) > 0 {
		out.OLEFile = readOLEFileCopy(ctx, revision)
	} else {
		out.Parts, err = readDesktopParts(ctx)
		if err != nil {
			return clip.Snapshot{}, err
		}
	}
	if out.ImageCandidate() {
		if data := readWriteMarker(ctx); len(data) == clip.WriteMarkerSize {
			out.WriteMarker = string(data)
		}
	}
	if revision != ClipboardOwnerRevision() || generation != b.ClipboardGeneration() {
		return clip.Snapshot{}, errors.New("clipboard changed during read")
	}
	return out, nil
}

func readDesktopParts(ctx context.Context) ([]clip.Part, error) {
	var parts []clip.Part
	for _, spec := range desktopFormats {
		if spec.mime == clip.PNG {
			continue
		}
		data, err := spec.read(ctx)
		if errors.Is(err, clipboard.ErrNoData) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(data) > 0 && len(data) <= maxRepresentation {
			parts = append(parts, clip.Part{Format: spec.mime, Data: data})
		}
	}
	image, err := readDesktopImagePart(ctx)
	if err != nil {
		return nil, err
	}
	if image != nil {
		parts = append(parts, *image)
	}
	return parts, nil
}

func readDesktopImagePart(ctx context.Context) (*clip.Part, error) {
	if image, handled, err := readNativeDesktopImage(ctx); handled {
		return image, err
	}
	formats, err := clipboard.Formats(ctx)
	if err != nil {
		return nil, err
	}
	offers := make([]imagecapture.Offer, 0, len(formats))
	encoded := make([]clipboard.Format, 0, len(formats))
	for _, format := range formats {
		if token := desktopEncodedOffer(format); token != "" {
			offers = append(offers, imagecapture.Offer{Token: token})
			encoded = append(encoded, format)
		}
	}
	decision := imagecapture.Choose(imagecapture.Request{
		Offers: offers, Supported: desktopImageFormats(),
		BitmapAvailable: desktopBitmapAvailable(formats),
	})
	if decision.Action == imagecapture.Reject {
		return nil, &imagecapture.Error{Code: decision.Code}
	}
	if decision.Action == imagecapture.None {
		return nil, nil
	}
	format := clipboard.FmtImage
	if decision.Action == imagecapture.ReadEncoded {
		format = encoded[decision.Rank]
	}
	data, err := desktopReadImage(ctx, format, decision.MaxBytes)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > decision.MaxBytes {
		return nil, &imagecapture.Error{Code: imagecapture.LimitExceeded}
	}
	if code := imagecapture.ValidateComplete(decision.MIME, bytes.NewReader(data), int64(len(data))); code != "" {
		return nil, &imagecapture.Error{Code: code}
	}
	return &clip.Part{Format: decision.MIME, Data: data}, nil
}

func clipboardFiles(paths []string) []clip.File {
	var files []clip.File
	for _, path := range paths {
		path = filepath.Clean(path)
		if !filepath.IsAbs(path) {
			continue
		}
		file := clip.File{Path: path, Name: filepath.Base(path)}
		if st, err := os.Stat(path); err == nil {
			file.Size, file.Directory = st.Size(), st.IsDir()
		}
		files = append(files, file)
	}
	return files
}

func (b *Board) Write(s clip.Snapshot) error {
	if b.write != nil {
		return b.write(s)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if len(s.Files) > 0 {
		paths := make([]string, 0, len(s.Files))
		for _, f := range s.Files {
			paths = append(paths, f.Path)
		}
		return b.writeFiles(ctx, paths, markerOptions(s)...)
	}
	return b.writeParts(ctx, s)
}

func writeAllParts(ctx context.Context, s clip.Snapshot) error {
	options := make([]clipboard.Option, 0, len(s.Parts))
	for _, part := range s.Parts {
		matched := false
		for _, spec := range desktopFormats {
			if part.Format == spec.mime {
				options = spec.appendItems(options, part.Data)
				matched = true
				break
			}
		}
		if !matched {
			return &imagecapture.Error{Code: imagecapture.Unsupported}
		}
	}
	_, err := clipboard.WriteAll(ctx, append(options, markerOptions(s)...)...)
	return err
}

type desktopFormat struct {
	mime      string
	format    clipboard.Format
	alternate clipboard.Format
	decode    func([]byte) []byte
	encode    func([]byte) []byte
}

func (f desktopFormat) read(ctx context.Context) ([]byte, error) {
	data, err := clipboard.Read(ctx, f.format)
	if f.alternate != 0 && errors.Is(err, clipboard.ErrNoData) {
		return clipboard.Read(ctx, f.alternate)
	}
	if err == nil && f.decode != nil {
		data = f.decode(data)
	}
	return data, err
}

func (f desktopFormat) appendItems(items []clipboard.Option, data []byte) []clipboard.Option {
	if f.encode != nil {
		data = f.encode(data)
	}
	items = append(items, clipboard.Item{Format: f.format, Bytes: data})
	if f.mime == clip.PNG && f.alternate != 0 {
		items = append(items, clipboard.Item{Format: f.alternate, Bytes: data})
	}
	return items
}
