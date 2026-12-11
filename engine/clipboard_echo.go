package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/disintegration/imaging"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
)

const (
	clipboardEchoHold         = 500 * time.Millisecond
	clipboardEchoWindow       = 3 * time.Second
	clipboardEchoReceiptLimit = 32
	clipboardEchoReadTimeout  = 150 * time.Millisecond
	clipboardEchoFileLimit    = 16 << 20
	clipboardEchoImageLimit   = 8 << 20
	clipboardEchoPixelLimit   = 2_000_000
)

type clipboardEchoDigest [sha256.Size]byte

type clipboardEchoFingerprint struct {
	exact         clipboardEchoDigest
	pixels        clipboardEchoDigest
	plain         clipboardEchoDigest
	size          int64
	plainSize     int64
	plainOnlyText bool
}

type clipboardEchoReceipt struct {
	at       time.Time
	peer     DeviceID
	revision int64
	kind     DiagnosticContentKind
	files    clipboardEchoDigest
	keys     []clipboardEchoFingerprint
}

func trustedClipboardPeer(d store.Device) bool {
	return d.Trust == store.TrustTrusted
}

func (e *Engine) clipboardEchoFromPeer(ctx context.Context, c *contentObj, peer DeviceID, ephemeral bool) clipboardEchoReceipt {
	if ephemeral || peer == "" {
		return clipboardEchoReceipt{}
	}
	d, err := e.st.Device(string(peer))
	if err != nil || !trustedClipboardPeer(d) {
		return clipboardEchoReceipt{}
	}
	kind, parts := clipboardEchoParts(c)
	keys := e.clipboardEchoFingerprints(ctx, kind, parts)
	return clipboardEchoReceipt{peer: peer, revision: d.Revision, kind: kind, files: clipboardEchoFileMetadata(kind, parts), keys: keys}
}

func (e *Engine) rememberClipboardEchoLocked(receipt clipboardEchoReceipt, now time.Time) {
	if len(receipt.keys) == 0 {
		return
	}
	e.clipboardEcho = slices.DeleteFunc(e.clipboardEcho, func(previous clipboardEchoReceipt) bool {
		return now.Sub(previous.at) > clipboardEchoWindow
	})
	if len(e.clipboardEcho) == clipboardEchoReceiptLimit {
		e.clipboardEcho = slices.Delete(e.clipboardEcho, 0, 1)
	}
	receipt.at = now
	e.clipboardEcho = append(e.clipboardEcho, receipt)
}

func (e *Engine) suppressClipboardEcho(ctx context.Context, c *contentObj, observedAt time.Time) bool {
	if ctx.Err() != nil {
		return false
	}
	kind, parts := clipboardEchoParts(c)
	if len(parts) == 0 {
		return false
	}
	e.mu.Lock()
	syncOn := e.settings.Value.Sync.Enabled && e.settings.Value.Sync.Automatic
	e.mu.Unlock()
	if !syncOn {
		return false
	}

	files := clipboardEchoFileMetadata(kind, parts)
	textMeta := clipboardEchoTextMeta{}
	if kind == "text" {
		textMeta = clipboardEchoTextMetadata(c.total, parts)
	}
	keys := sync.OnceValue(func() []clipboardEchoFingerprint {
		return e.clipboardEchoFingerprints(ctx, kind, parts)
	})
	matches := func() bool {
		return e.hasMatchingClipboardEcho(ctx, kind, files, textMeta, observedAt, keys)
	}
	if matches() {
		return true
	}
	deadline := observedAt.Add(clipboardEchoHold)
	if !time.Now().Before(deadline) {
		return false
	}
	devices, err := e.st.Devices()
	if err != nil || !slices.ContainsFunc(devices, trustedClipboardPeer) {
		return false
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return matches()
	}
}

type clipboardEchoTextMeta struct {
	totalSize     int64
	plainSize     int64
	plainOnlyText bool
}

func clipboardEchoTextMetadata(total int64, parts []*partRec) clipboardEchoTextMeta {
	meta := clipboardEchoTextMeta{totalSize: total}
	plainCount := 0
	hasHTML := false
	for _, part := range parts {
		switch part.desc.MIME {
		case clip.Text:
			plainCount++
			meta.plainSize = int64(len(part.data))
		case clip.HTML:
			hasHTML = true
		}
	}
	if plainCount != 1 {
		meta.plainSize = 0
	} else {
		meta.plainOnlyText = !hasHTML
	}
	return meta
}

func clipboardEchoTextMetaMatches(receipt clipboardEchoFingerprint, local clipboardEchoTextMeta) bool {
	if receipt.size == local.totalSize {
		return true
	}
	return local.plainSize > 0 && receipt.plainSize == local.plainSize && receipt.plainOnlyText != local.plainOnlyText
}

func (e *Engine) hasMatchingClipboardEcho(ctx context.Context, kind DiagnosticContentKind, files clipboardEchoDigest, textMeta clipboardEchoTextMeta, observedAt time.Time, fingerprints func() []clipboardEchoFingerprint) bool {
	e.mu.Lock()
	recent := slices.Clone(e.clipboardEcho)
	e.mu.Unlock()
	for _, receipt := range recent {
		if receipt.kind != kind || receipt.files != files ||
			receipt.at.Before(observedAt.Add(-clipboardEchoWindow)) || receipt.at.After(observedAt.Add(clipboardEchoHold)) {
			continue
		}
		if kind == "text" && !clipboardEchoTextMetaMatches(receipt.keys[0], textMeta) {
			continue
		}
		if !clipboardEchoMatches(fingerprints(), receipt.keys) {
			continue
		}
		d, err := e.st.Device(string(receipt.peer))
		if err == nil && d.Revision == receipt.revision && trustedClipboardPeer(d) {
			return ctx.Err() == nil
		}
	}
	return false
}

func clipboardEchoMatches(local, remote []clipboardEchoFingerprint) bool {
	for _, l := range local {
		for _, r := range remote {
			if (l.size == r.size && l.exact == r.exact) ||
				(l.pixels != (clipboardEchoDigest{}) && l.pixels == r.pixels) ||
				clipboardEchoPlainProjectionMatches(l, r) {
				return true
			}
		}
	}
	return false
}

func clipboardEchoPlainProjectionMatches(a, b clipboardEchoFingerprint) bool {
	return a.plainSize > 0 && a.plainSize == b.plainSize &&
		a.plain == b.plain && a.plainOnlyText != b.plainOnlyText
}

func clipboardEchoParts(c *contentObj) (DiagnosticContentKind, []*partRec) {
	kind := diagnosticKind(c)
	switch kind {
	case "text":
		for _, p := range c.parts {
			if (p.desc.MIME != clip.Text && p.desc.MIME != clip.HTML) || len(p.data) == 0 {
				return "", nil
			}
		}
		return kind, c.parts
	case "image":
		return kind, c.parts
	case "files":
		if directoryReference(c) || len(c.parts) > 32 || c.total > clipboardEchoFileLimit {
			break
		}
		for _, p := range c.parts {
			if p.desc.Kind != PartFile {
				return "", nil
			}
		}
		return kind, c.parts
	}
	return "", nil
}

func (e *Engine) clipboardEchoFingerprints(ctx context.Context, kind DiagnosticContentKind, parts []*partRec) []clipboardEchoFingerprint {
	ctx, cancel := context.WithTimeout(ctx, clipboardEchoReadTimeout)
	defer cancel()
	switch kind {
	case "text":
		return []clipboardEchoFingerprint{clipboardEchoTextFingerprint(parts)}
	case "files":
		if key, ok := e.clipboardEchoFileFingerprint(ctx, parts); ok {
			return []clipboardEchoFingerprint{key}
		}
	case "image":
		var keys []clipboardEchoFingerprint
		for _, part := range parts {
			if ctx.Err() != nil {
				break
			}
			if (part.desc.MIME == clip.PNG || clip.IsOriginalImage(part.desc.MIME)) && (len(part.data) > 0 || part.sha256 != "") {
				keys = append(keys, e.clipboardEchoImageFingerprint(ctx, part))
			}
		}
		return keys
	}
	return nil
}

func clipboardEchoTextFingerprint(parts []*partRec) clipboardEchoFingerprint {
	sorted := slices.Clone(parts)
	slices.SortFunc(sorted, func(a, b *partRec) int { return strings.Compare(a.desc.MIME, b.desc.MIME) })
	h := sha256.New()
	var key clipboardEchoFingerprint
	var plainPart *partRec
	plainCount := 0
	hasHTML := false
	for _, part := range sorted {
		_, _ = fmt.Fprintf(h, "%s:%d:", part.desc.MIME, len(part.data))
		_, _ = h.Write(part.data)
		key.size += int64(len(part.data))
		switch part.desc.MIME {
		case clip.Text:
			plainCount++
			plainPart = part
		case clip.HTML:
			hasHTML = true
		}
	}
	h.Sum(key.exact[:0])
	if plainCount == 1 && plainPart != nil {
		key.plain = sha256.Sum256(plainPart.data)
		key.plainSize = int64(len(plainPart.data))
		key.plainOnlyText = !hasHTML
	}
	return key
}

func clipboardEchoFileMetadata(kind DiagnosticContentKind, parts []*partRec) clipboardEchoDigest {
	if kind != "files" {
		return clipboardEchoDigest{}
	}
	names := make([]string, 0, len(parts))
	for _, p := range parts {
		names = append(names, fmt.Sprintf("%d:%s:%d:", len(p.desc.Name), p.desc.Name, p.desc.Size))
	}
	slices.Sort(names)
	h := sha256.New()
	for _, name := range names {
		_, _ = io.WriteString(h, name)
	}
	var key clipboardEchoDigest
	h.Sum(key[:0])
	return key
}

func (e *Engine) clipboardEchoFileFingerprint(ctx context.Context, parts []*partRec) (clipboardEchoFingerprint, bool) {
	files := make([]clipboardEchoDigest, 0, len(parts))
	var total int64
	for _, part := range parts {
		r, err := e.openPart(ctx, part)
		if err != nil {
			return clipboardEchoFingerprint{}, false
		}
		h := sha256.New()
		_, _ = fmt.Fprintf(h, "%d:%s:%d:", len(part.desc.Name), part.desc.Name, part.desc.Size)
		_, readErr := io.CopyN(h, ctxReader{ctx, r}, part.desc.Size)
		extraErr := expectEOF(ctx, r)
		closeErr := r.Close()
		if readErr != nil || extraErr != nil || closeErr != nil {
			return clipboardEchoFingerprint{}, false
		}
		var key clipboardEchoDigest
		h.Sum(key[:0])
		files = append(files, key)
		total += part.desc.Size
	}
	slices.SortFunc(files, func(a, b clipboardEchoDigest) int { return bytes.Compare(a[:], b[:]) })
	h := sha256.New()
	for _, file := range files {
		_, _ = h.Write(file[:])
	}
	var key clipboardEchoFingerprint
	h.Sum(key.exact[:0])
	key.size = total
	return key, true
}

func (e *Engine) clipboardEchoImageFingerprint(ctx context.Context, part *partRec) clipboardEchoFingerprint {
	key := clipboardEchoFingerprint{exact: clip.ImageDigest(part.data, part.sha256), size: part.desc.Size}
	if part.desc.Size > clipboardEchoImageLimit || (part.desc.MIME != clip.PNG && part.desc.MIME != clip.JPEG) {
		return key
	}
	data := part.data
	if data == nil {
		r, err := e.openPart(ctx, part)
		if err != nil {
			return key
		}
		var readErr error
		data, readErr = io.ReadAll(io.LimitReader(ctxReader{ctx, r}, part.desc.Size+1))
		_ = r.Close()
		if readErr != nil {
			return key
		}
	}
	if int64(len(data)) == key.size && ctx.Err() == nil {
		key.pixels = clipboardEchoPixels(ctx, part.desc.MIME, data)
	}
	return key
}

// Pixel comparison covers single-frame PNG and JPEG. PNGs carrying an
// animation or EXIF orientation still have an exact encoded fingerprint.
func clipboardEchoPixels(ctx context.Context, mime string, data []byte) clipboardEchoDigest {
	readConfig, decode := png.DecodeConfig, png.Decode
	if mime == clip.JPEG {
		if bytes.Contains(data, []byte("ICC_PROFILE\x00")) || bytes.Contains(data, []byte("MPF\x00")) {
			return clipboardEchoDigest{}
		}
		readConfig = jpeg.DecodeConfig
		decode = func(r io.Reader) (image.Image, error) { return imaging.Decode(r, imaging.AutoOrientation(true)) }
	} else if !plainClipboardPNG(data) {
		return clipboardEchoDigest{}
	}
	cfg, err := readConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > clipboardEchoPixelLimit/cfg.Height {
		return clipboardEchoDigest{}
	}
	img, err := decode(ctxReader{ctx, bytes.NewReader(data)})
	if err != nil || ctx.Err() != nil {
		return clipboardEchoDigest{}
	}
	size := img.Bounds().Size()
	pixels := image.NewNRGBA64(image.Rectangle{Max: size})
	draw.Draw(pixels, pixels.Bounds(), img, img.Bounds().Min, draw.Src)

	var dimensions [8]byte
	binary.BigEndian.PutUint32(dimensions[:4], uint32(size.X))
	binary.BigEndian.PutUint32(dimensions[4:], uint32(size.Y))
	h := sha256.New()
	_, _ = h.Write(dimensions[:])
	_, _ = h.Write(pixels.Pix)
	var key clipboardEchoDigest
	h.Sum(key[:0])
	return key
}

func plainClipboardPNG(data []byte) bool {
	if len(data) < 8 {
		return false
	}
	for chunks := data[8:]; len(chunks) >= 12; {
		size := uint64(binary.BigEndian.Uint32(chunks[:4]))
		if size > uint64(len(chunks)-12) {
			return false
		}
		switch string(chunks[4:8]) {
		case "acTL", "eXIf", "iCCP", "cICP", "gAMA", "cHRM":
			return false
		case "IEND":
			return true
		}
		chunks = chunks[size+12:]
	}
	return false
}
