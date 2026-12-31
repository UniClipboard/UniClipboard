package nativeboard

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
)

type clipboardItem struct{ format, mem uintptr }

func freeClipboardItems(items []clipboardItem) {
	for _, item := range items {
		if item.mem != 0 {
			_, _, _ = globalFree.Call(item.mem)
		}
	}
}

// RetryWrite prepares all formats before taking the clipboard lock. The normal
// WriteAll API cannot compare the original sequence inside its transaction.
func (b *Board) RetryWrite(ctx context.Context, s clip.Snapshot, expected string) (string, error) {
	if expected == "" || expected != b.ClipboardGeneration() {
		return "", errors.New("clipboard changed before retry")
	}
	items, err := clipboardItems(s, clip.PNG)
	if err != nil {
		return "", err
	}
	defer freeClipboardItems(items)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	revision, err := b.publish(ctx, items, expected)
	if err == nil {
		releaseImageBuffers(s)
	}
	return revision, err
}

// Use the same native handles as conditional writes for a single PNG. Keep
// the ordinary writer's registered PNG name and support for larger images.
func (b *Board) writeParts(ctx context.Context, s clip.Snapshot) error {
	var err error
	if len(s.Parts) == 1 && s.Parts[0].Format == clip.PNG {
		var items []clipboardItem
		items, err = clipboardItems(s, "PNG")
		if err == nil {
			defer freeClipboardItems(items)
			_, err = b.publish(ctx, items, "")
		} else if e, ok := errors.AsType[*imagecapture.Error](err); ok && e.Code == imagecapture.LimitExceeded {
			err = writeAllParts(ctx, s)
		}
	} else {
		err = writeAllParts(ctx, s)
	}
	if err == nil {
		releaseImageBuffers(s)
	}
	return err
}

func clipboardItems(s clip.Snapshot, pngName string) ([]clipboardItem, error) {
	if len(s.Files) > 0 {
		paths := make([]string, len(s.Files))
		for i, f := range s.Files {
			paths[i] = f.Path
		}
		mem, err := fileDropMemory(paths)
		if err != nil {
			return nil, err
		}
		return []clipboardItem{{format: cfHDrop, mem: mem}}, nil
	}
	var items []clipboardItem
	add := func(format uintptr, data []byte) error {
		if format == 0 || len(data) == 0 {
			return errors.New("unavailable clipboard representation")
		}
		mem, err := clipboardMemory(data)
		if err == nil {
			items = append(items, clipboardItem{format: format, mem: mem})
		}
		return err
	}
	for _, part := range s.Parts {
		var err error
		switch part.Format {
		case clip.Text:
			var units []uint16
			units, err = windows.UTF16FromString(string(part.Data))
			if err == nil {
				err = add(13, unsafe.Slice((*byte)(unsafe.Pointer(&units[0])), 2*len(units)))
			} // CF_UNICODETEXT
		case clip.HTML:
			err = add(fileClipboardFormat("HTML Format"), encodeClipboardHTML(part.Data))
		case clip.PNG:
			var dib uintptr
			dib, err = bitmapMemory(part.Data)
			if err == nil {
				err = add(fileClipboardFormat(pngName), part.Data)
				if err != nil {
					_, _, _ = globalFree.Call(dib)
				} else {
					items = append(items, clipboardItem{format: 17, mem: dib}) // CF_DIBV5
				}
			}
		default:
			err = &imagecapture.Error{Code: imagecapture.Unsupported}
		}
		if err != nil {
			freeClipboardItems(items)
			return nil, err
		}
	}
	if len(items) == 0 {
		return nil, errors.New("empty clipboard retry")
	}
	if s.WriteMarker != "" {
		if err := add(fileClipboardFormat(writeMarkerFormat), []byte(s.WriteMarker)); err != nil {
			freeClipboardItems(items)
			return nil, err
		}
	}
	return items, nil
}

// maxBitmapPixels allows for 1 GiB of pixels. A small PNG can claim any size, and
// the Engine does not limit it.
const maxBitmapPixels = 1 << 28

// CF_DIBV5 with straight alpha and bottom-up BGRA rows for bitmap consumers.
func bitmapMemory(data []byte) (uintptr, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Height > maxBitmapPixels/cfg.Width {
		return 0, &imagecapture.Error{Code: imagecapture.LimitExceeded}
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	// Render directly into the movable handle. Zero the reserved header fields.
	size := 124 + 4*cfg.Width*cfg.Height
	mem, _, err := globalAlloc.Call(0x42, uintptr(size)) // GMEM_MOVEABLE | GMEM_ZEROINIT
	if mem == 0 {
		return 0, err
	}
	buf, err := lockClipboardMemory(mem, size)
	if err != nil {
		_, _, _ = globalFree.Call(mem)
		return 0, err
	}
	defer func() { _, _, _ = globalUnlock.Call(mem) }()
	fillBitmap(buf, img)
	return mem, nil
}

func fillBitmap(buf []byte, img image.Image) {
	cfg := img.Bounds().Size()
	const header = 124
	stride := 4 * cfg.X
	put := binary.LittleEndian.PutUint32
	put(buf, header)
	put(buf[4:], uint32(cfg.X))
	put(buf[8:], uint32(cfg.Y))
	put(buf[12:], 32<<16|1) // 32 bits per pixel, one plane
	put(buf[16:], 3)        // BI_BITFIELDS
	put(buf[20:], uint32(len(buf)-header))
	put(buf[40:], 0xff0000)
	put(buf[44:], 0xff00)
	put(buf[48:], 0xff)
	put(buf[52:], 0xff000000)
	put(buf[56:], 0x73524742) // LCS_sRGB
	row := image.NewNRGBA(image.Rect(0, 0, cfg.X, 1))
	for y := 0; y < cfg.Y; y++ {
		draw.Draw(row, row.Bounds(), img, image.Pt(0, cfg.Y-1-y), draw.Src)
		dst := buf[header+y*stride:]
		for i := 0; i < stride; i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = row.Pix[i+2], row.Pix[i+1], row.Pix[i], row.Pix[i+3]
		}
	}
}
