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
	items, err := retryItems(s)
	if err != nil {
		return "", err
	}
	defer freeClipboardItems(items)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return b.publish(ctx, items, expected)
}

func retryItems(s clip.Snapshot) ([]clipboardItem, error) {
	var items []clipboardItem
	if len(s.Files) > 0 {
		paths := make([]string, len(s.Files))
		for i, f := range s.Files {
			paths[i] = f.Path
		}
		mem, err := fileDropMemory(paths)
		if err != nil {
			return nil, err
		}
		items = []clipboardItem{{format: cfHDrop, mem: mem}}
		s.Parts = nil // File drops take precedence over alternate representations.
	}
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
			var dib []byte
			dib, err = retryBitmap(part.Data)
			if err == nil {
				err = add(fileClipboardFormat("PNG"), part.Data)
			}
			if err == nil && dib != nil {
				err = add(17, dib)
			} // CF_DIBV5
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

// CF_DIBV5 with straight alpha and bottom-up BGRA rows for bitmap consumers.
func retryBitmap(data []byte) ([]byte, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	// Above the native bitmap read budget keep the encoded PNG available
	// without allocating a decoded bitmap we cannot read back.
	if cfg.Height > maxBitmapPixels/cfg.Width {
		return nil, nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	const header = 124
	stride := 4 * cfg.Width
	buf := make([]byte, header+stride*cfg.Height)
	put := binary.LittleEndian.PutUint32
	put(buf, header)
	put(buf[4:], uint32(cfg.Width))
	put(buf[8:], uint32(cfg.Height))
	put(buf[12:], 32<<16|1) // 32 bits per pixel, one plane
	put(buf[16:], 3)        // BI_BITFIELDS
	put(buf[20:], uint32(len(buf)-header))
	put(buf[40:], 0xff0000)
	put(buf[44:], 0xff00)
	put(buf[48:], 0xff)
	put(buf[52:], 0xff000000)
	put(buf[56:], 0x73524742) // LCS_sRGB
	row := image.NewNRGBA(image.Rect(0, 0, cfg.Width, 1))
	for y := 0; y < cfg.Height; y++ {
		draw.Draw(row, row.Bounds(), img, image.Pt(0, cfg.Height-1-y), draw.Src)
		dst := buf[header+y*stride:]
		for i := 0; i < stride; i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = row.Pix[i+2], row.Pix[i+1], row.Pix[i], row.Pix[i+3]
		}
	}
	return buf, nil
}
