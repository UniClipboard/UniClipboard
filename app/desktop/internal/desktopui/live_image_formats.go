package desktopui

import (
	"image"
	"io"

	"github.com/gen2brain/h265/heic"
	animatedwebp "github.com/gen2brain/vpx/webp"
	"golang.org/x/image/riff"
	"golang.org/x/image/vp8"
	"golang.org/x/image/vp8l"
	"golang.org/x/image/webp"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagepreview"
)

type previewReadMode uint8

const (
	previewUnsupported previewReadMode = iota
	previewStream
	previewStage
)

type previewFormat struct {
	mode   previewReadMode
	config func(io.Reader) (image.Config, error)
	decode func(io.Reader) (image.Image, error)
}

func formatFor(mime string, file bool, prefix []byte) previewFormat {
	fileMode := previewStage
	if file {
		fileMode = previewStream
	}
	switch mime {
	case clip.PNG, clip.GIF, "image/bmp":
		return previewFormat{mode: previewStream}
	case clip.JPEG, clip.TIFF:
		return previewFormat{mode: fileMode}
	case clip.HEIC, clip.HEIF:
		return previewFormat{previewStage, heic.DecodeConfig, func(r io.Reader) (image.Image, error) {
			return heic.Decode(r, heic.Options{AutoRotate: true, FrameSizeLimit: imagepreview.MaxPixels, Threads: 1})
		}}
	case clip.WebP:
		// The animation flag is bit 1 of the VP8X feature byte.
		if len(prefix) >= 21 && string(prefix[12:16]) == "VP8X" && prefix[20]&0x02 != 0 {
			return previewFormat{previewStage, animatedwebp.DecodeConfig, func(r io.Reader) (image.Image, error) {
				return animatedwebp.Decode(r, animatedwebp.Options{AutoRotate: true, FrameSizeLimit: imagepreview.MaxPixels, Threads: 1})
			}}
		}
		return previewFormat{fileMode, webp.DecodeConfig, webp.Decode}
	default:
		return previewFormat{}
	}
}

// stillWebPFrameMatches checks the coded frame before a bitmap keeps the
// original WebP for reconstruction. DecodeConfig can return the VP8X canvas
// dimensions without inspecting the VP8 or VP8L frame header.
func stillWebPFrameMatches(r io.Reader, canvas image.Config) bool {
	form, chunks, err := riff.NewReader(r)
	if err != nil || string(form[:]) != "WEBP" {
		return false
	}
	for {
		id, size, payload, err := chunks.Next()
		if err != nil {
			return false
		}
		switch string(id[:]) {
		case "VP8 ":
			decoder := vp8.NewDecoder()
			decoder.Init(payload, int(size))
			frame, err := decoder.DecodeFrameHeader()
			return err == nil && frame.KeyFrame && frame.Width == canvas.Width && frame.Height == canvas.Height
		case "VP8L":
			frame, err := vp8l.DecodeConfig(payload)
			return err == nil && frame.Width == canvas.Width && frame.Height == canvas.Height
		case "ANIM", "ANMF":
			return false
		}
	}
}
