package nativeboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego/objc"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
)

const (
	changeInterval    = 25 * time.Millisecond
	activeInterval    = 12 * time.Millisecond
	activeWindow      = 2 * time.Second
	writeMarkerType   = "app.uniclipboard.image-write"
	maxRepresentation = 64 << 20
	// NSDataReadingMappedAlways, from Foundation's NSData.h.
	dataReadingMappedAlways = 1 << 3
	// NSPasteboardContentsCurrentHostOnly, from AppKit's NSPasteboard.h.
	currentHostOnly = 1 << 0
)

// Board accesses the system pasteboard without starting a graphical application.
type Board struct {
	name           string
	confirmedEmpty atomic.Pointer[string]
}

// ActiveConsoleUser reports whether the process owns the active macOS console.
func ActiveConsoleUser() bool {
	console, err := os.Stat("/dev/console")
	if err != nil {
		return false
	}
	owner, ok := console.Sys().(*syscall.Stat_t)
	return ok && owner.Uid != 0 && owner.Uid == uint32(os.Geteuid())
}

func New() (*Board, error) {
	if !ActiveConsoleUser() {
		return nil, errors.New("macOS desktop session is unavailable")
	}
	if !appKit() {
		return nil, errors.New("macOS pasteboard is unavailable")
	}
	return &Board{}, nil
}

func changeCount(board objc.ID) uint64 {
	return uint64(objc.Send[int64](board, objc.RegisterName("changeCount")))
}

// HasCopyID reports that Read binds the snapshot to a native generation.
func (*Board) HasCopyID() bool { return true }

func (*Board) SupportsOriginalImages() bool { return true }

func (b *Board) ClipboardGeneration() (generation string) {
	_ = b.use(func(board objc.ID) error {
		generation = strconv.FormatUint(changeCount(board), 10)
		return nil
	})
	return generation
}

// ClipboardChanges checks only changeCount. AppKit has no general pasteboard
// change notification. The first check covers changes since the baseline.
func (b *Board) ClipboardChanges(ctx context.Context) <-chan struct{} {
	changes := make(chan struct{}, 1)
	go func() {
		defer close(changes)
		ticker := time.NewTicker(changeInterval)
		defer ticker.Stop()
		var last string
		var activeUntil time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				generation := b.ClipboardGeneration()
				if generation != "" && generation != last {
					// The initial observation is a baseline, not a copy.
					if last != "" {
						if activeUntil.IsZero() {
							ticker.Reset(activeInterval)
						}
						activeUntil = now.Add(activeWindow)
					}
					last = generation
					select {
					case changes <- struct{}{}:
					default:
					}
				} else if !activeUntil.IsZero() && !now.Before(activeUntil) {
					ticker.Reset(changeInterval)
					activeUntil = time.Time{}
				}
			}
		}
	}()
	return changes
}

func (b *Board) use(work func(objc.ID) error) error {
	if !ActiveConsoleUser() {
		return errors.New("macOS desktop session is unavailable")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := send(send(objc.ID(objc.GetClass("NSAutoreleasePool")), "alloc"), "init")
	defer send(pool, "drain")
	var board objc.ID
	if b.name == "" {
		board = pasteboard()
	} else {
		board = send(objc.ID(objc.GetClass("NSPasteboard")), "pasteboardWithName:", nsString(b.name))
	}
	if board == 0 {
		return errors.New("macOS pasteboard is unavailable")
	}
	return work(board)
}

type clipboardFormat struct {
	format string
	types  []string
}

var contentTypes = []clipboardFormat{
	{clip.Text, []string{"public.utf8-plain-text", "public.utf16-plain-text", "public.utf16-external-plain-text", "NSStringPboardType"}},
	{clip.HTML, []string{"public.html", "NSHTMLPboardType"}},
	{clip.PNG, []string{"public.png"}},
	{clip.TIFF, []string{"public.tiff", "NSTIFFPboardType"}},
	{clip.JPEG, []string{"public.jpeg"}},
	{clip.WebP, []string{"org.webmproject.webp"}},
	{clip.GIF, []string{"com.compuserve.gif"}},
	{clip.HEIC, []string{"public.heic"}},
	{clip.HEIF, []string{"public.heif"}},
}

func nsBytes(data objc.ID) ([]byte, error) {
	return nsBytesWithin(data, maxRepresentation)
}

func nsBytesWithin(data objc.ID, limit uint64) ([]byte, error) {
	if data == 0 {
		return nil, nil
	}
	n := objc.Send[uint64](data, objc.RegisterName("length"))
	if n > limit {
		return nil, errors.New("pasteboard representation exceeds the size limit")
	}
	p := objc.Send[*byte](data, objc.RegisterName("bytes"))
	return append([]byte(nil), unsafe.Slice(p, int(n))...), nil
}

func stagePasteboardImage(format string, data objc.ID, size int64) (clip.Part, error) {
	file, err := os.CreateTemp("", "unic-clipboard-image-*")
	if err != nil {
		return clip.Part{}, errors.New("cannot stage pasteboard image")
	}
	path := file.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(path)
		}
	}()
	if err := file.Close(); err != nil ||
		!objc.Send[bool](data, objc.RegisterName("writeToFile:atomically:"), nsString(path), false) {
		return clip.Part{}, errors.New("cannot stage pasteboard image")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return clip.Part{}, errors.New("cannot verify staged pasteboard image")
	}
	staged, err := os.Open(path)
	if err != nil {
		return clip.Part{}, errors.New("cannot read staged pasteboard image")
	}
	defer func() { _ = staged.Close() }()
	hash := sha256.New()
	read, err := io.Copy(hash, io.LimitReader(staged, size+1))
	if err != nil || read != size {
		return clip.Part{}, errors.New("cannot verify staged pasteboard image")
	}
	keep = true
	return clip.Part{Format: format, Path: path, Size: size, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

func resolveFileURL(raw string) string {
	raw = strings.TrimRight(raw, "\x00")
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) {
		return ""
	}
	if strings.HasPrefix(u.Path, "/.file/") {
		// Finder writes file reference URLs (file:///.file/id=...) to public.file-url;
		// resolve them through NSURL.filePathURL instead of treating /.file/... as a POSIX path.
		nsu := send(objc.ID(objc.GetClass("NSURL")), "URLWithString:", nsString(raw))
		if nsu == 0 {
			return ""
		}
		resolved := send(nsu, "filePathURL")
		if resolved == 0 {
			return ""
		}
		path := goString(send(resolved, "path"))
		if filepath.IsAbs(path) {
			return path
		}
		return ""
	}
	if filepath.IsAbs(u.Path) {
		return u.Path
	}
	return ""
}

func filePaths(board objc.ID) []string {
	items := send(board, "pasteboardItems")
	var paths []string
	for i, count := uint64(0), objc.Send[uint64](items, objc.RegisterName("count")); i < count; i++ {
		item := send(items, "objectAtIndex:", i)
		value := goString(send(item, "stringForType:", nsString("public.file-url")))
		if path := resolveFileURL(value); path != "" {
			paths = append(paths, path)
		}
	}
	if len(paths) > 0 {
		return paths
	}
	legacy := send(board, "propertyListForType:", nsString("NSFilenamesPboardType"))
	for i, count := uint64(0), objc.Send[uint64](legacy, objc.RegisterName("count")); i < count; i++ {
		path := goString(send(legacy, "objectAtIndex:", i))
		if filepath.IsAbs(path) {
			paths = append(paths, path)
		}
	}
	return paths
}

func readFiles(board objc.ID) (files []clip.File, hasReadableFile bool) {
	for _, path := range filePaths(board) {
		path = filepath.Clean(path)
		file := clip.File{Name: filepath.Base(path), Path: path}
		if info, err := os.Stat(path); err == nil {
			file.Size, file.Directory = info.Size(), info.IsDir()
			if info.IsDir() {
				hasReadableFile = true
			} else if f, err := os.Open(path); err == nil {
				_ = f.Close()
				hasReadableFile = true
			}
		}
		files = append(files, file)
	}
	return files, hasReadableFile
}

func advertisedImageData(board, items, typ objc.ID) objc.ID {
	count := objc.Send[uint64](items, objc.RegisterName("count"))
	for i := range count {
		item := send(items, "objectAtIndex:", i)
		if types := send(item, "types"); objc.Send[bool](types, objc.RegisterName("containsObject:"), typ) {
			if data := send(item, "dataForType:", typ); data != 0 {
				return data
			}
		}
	}
	// Legacy pasteboard producers might not expose NSPasteboardItems.
	if count == 0 && objc.Send[bool](send(board, "types"), objc.RegisterName("containsObject:"), typ) {
		return send(board, "dataForType:", typ)
	}
	return 0
}

func readParts(board objc.ID, imagesOnly, stageOriginals bool) ([]clip.Part, error) {
	var parts []clip.Part
	items := send(board, "pasteboardItems")
	if !imagesOnly {
		for _, format := range contentTypes[:2] {
			part, _, err := readPasteboardPart(board, items, format, false, false, 0)
			if err != nil {
				return parts, err
			}
			if part.Format != "" {
				parts = append(parts, part)
			}
		}
	}
	offers, owners := advertisedTypes(board, items)
	decision := imagecapture.Choose(imagecapture.Request{
		Offers: offers, Supported: []string{clip.PNG, clip.JPEG, clip.TIFF, clip.WebP, clip.GIF, clip.HEIC, clip.HEIF}, OwnerOrdered: true,
	})
	switch decision.Action {
	case imagecapture.None:
		return parts, nil
	case imagecapture.Reject:
		return parts, &imagecapture.Error{Code: decision.Code}
	case imagecapture.ReadEncoded:
		part, found, err := readPasteboardPart(board, items, clipboardFormat{format: decision.MIME, types: []string{decision.Token}}, true, stageOriginals, owners[decision.Rank])
		if err != nil {
			return parts, err
		}
		if !found {
			return parts, &imagecapture.Error{Code: imagecapture.Unavailable}
		}
		return append(parts, part), nil
	}
	return parts, &imagecapture.Error{Code: imagecapture.InvalidArgument}
}

func advertisedTypes(board, items objc.ID) ([]imagecapture.Offer, []objc.ID) {
	count := objc.Send[uint64](items, objc.RegisterName("count"))
	var offers []imagecapture.Offer
	var owners []objc.ID
	for i := range count {
		item := send(items, "objectAtIndex:", i)
		types := send(item, "types")
		for j, n := uint64(0), objc.Send[uint64](types, objc.RegisterName("count")); j < n; j++ {
			offers = append(offers, imagecapture.Offer{Token: goString(send(types, "objectAtIndex:", j))})
			owners = append(owners, item)
		}
	}
	if count == 0 {
		types := send(board, "types")
		for j, n := uint64(0), objc.Send[uint64](types, objc.RegisterName("count")); j < n; j++ {
			offers = append(offers, imagecapture.Offer{Token: goString(send(types, "objectAtIndex:", j))})
			owners = append(owners, 0)
		}
	}
	return offers, owners
}

func readPasteboardPart(board, items objc.ID, format clipboardFormat, image, stageOriginals bool, owner objc.ID) (clip.Part, bool, error) {
	if image {
		var data objc.ID
		if owner != 0 {
			data = send(owner, "dataForType:", nsString(format.types[0]))
		} else {
			data = advertisedImageData(board, items, nsString(format.types[0]))
		}
		if data == 0 {
			return clip.Part{}, false, nil
		}
		part, err := readImagePart(format.format, data, stageOriginals)
		return part, true, err
	}
	for i, name := range format.types {
		data := pasteboardData(board, items, nsString(name), false, format.format == clip.Text && i != 0)
		if data == 0 {
			continue
		}
		encoded, err := nsBytes(data)
		if err != nil {
			return clip.Part{}, true, err
		}
		if len(encoded) != 0 {
			return clip.Part{Format: format.format, Data: encoded}, true, nil
		}
	}
	return clip.Part{}, false, nil
}

func readImagePart(format string, data objc.ID, stageOriginals bool) (clip.Part, error) {
	if clip.IsOriginalImage(format) && stageOriginals {
		size := objc.Send[uint64](data, objc.RegisterName("length"))
		if size == 0 {
			return clip.Part{}, &imagecapture.Error{Code: imagecapture.InvalidArgument}
		}
		if size > clip.MaxOriginalImageBytes {
			return clip.Part{}, &imagecapture.Error{Code: imagecapture.LimitExceeded}
		}
		part, err := stagePasteboardImage(format, data, int64(size))
		if err != nil {
			return clip.Part{}, &imagecapture.Error{Code: imagecapture.Unavailable}
		}
		staged, err := os.Open(part.Path)
		if err != nil {
			_ = os.Remove(part.Path)
			return clip.Part{}, &imagecapture.Error{Code: imagecapture.Unavailable}
		}
		code := imagecapture.Validate(format, staged, int64(size))
		_ = staged.Close()
		if code != "" {
			_ = os.Remove(part.Path)
			return clip.Part{}, &imagecapture.Error{Code: code}
		}
		return part, nil
	}
	limit := uint64(maxRepresentation)
	if clip.IsOriginalImage(format) {
		limit = clip.MaxOriginalImageBytes
	}
	encoded, err := nsBytesWithin(data, limit)
	if err != nil {
		return clip.Part{}, &imagecapture.Error{Code: imagecapture.LimitExceeded}
	}
	if code := imagecapture.Validate(format, bytes.NewReader(encoded), int64(len(encoded))); code != "" {
		return clip.Part{}, &imagecapture.Error{Code: code}
	}
	return clip.Part{Format: format, Data: encoded}, nil
}

func pasteboardData(board, items, typ objc.ID, image, convertText bool) objc.ID {
	if image {
		// Asking AppKit for an unadvertised PNG can trigger a TIFF conversion.
		return advertisedImageData(board, items, typ)
	}
	data := send(board, "dataForType:", typ)
	if data != 0 && convertText {
		return send(send(board, "stringForType:", typ), "dataUsingEncoding:", uint64(4))
	}
	return data
}

func hasConcealedType(board objc.ID) bool {
	// A producer can add this type to the board itself after writing an item.
	return concealedTypes(send(board, "types"))
}

func concealedTypes(types objc.ID) bool {
	return objc.Send[bool](types, objc.RegisterName("containsObject:"), nsString("org.nspasteboard.ConcealedType"))
}

func (b *Board) Read() (clip.Snapshot, error) {
	snapshot, _, err := b.read(false)
	return snapshot, err
}

// ReadForCapture respects the source application's request to keep content out of history.
func (b *Board) ReadForCapture() (clip.Snapshot, string, error) {
	snapshot, marker, err := b.read(true)
	if err != nil || marker != "" || !snapshot.Empty() {
		return snapshot, marker, err
	}
	// prepareForNewContents can advance changeCount before writeObjects
	// publishes the payload. Confirm an empty generation once. A prewrite
	// check still reads the live contents and privacy markers above.
	if prior := b.confirmedEmpty.Load(); prior != nil && *prior == snapshot.CopyID {
		return snapshot, marker, nil
	}
	time.Sleep(changeInterval)
	next, nextMarker, nextErr := b.read(true)
	if nextErr == nil && nextMarker == "" && next.Empty() && next.CopyID == snapshot.CopyID {
		id := next.CopyID
		b.confirmedEmpty.Store(&id)
	}
	return next, nextMarker, nextErr
}

func (b *Board) read(filterConcealed bool) (snapshot clip.Snapshot, marker string, err error) {
	err = b.use(func(board objc.ID) error {
		token := changeCount(board)
		copyID := strconv.FormatUint(token, 10)
		snapshot.CopyID = copyID
		types := send(board, "types")
		concealed := filterConcealed && concealedTypes(types)
		if !concealed {
			// Undocumented Universal Clipboard hint. Inspect presence only.
			snapshot.AppleHandoff = objc.Send[bool](types, objc.RegisterName("containsObject:"), nsString("com.apple.is-remote-clipboard"))
			files, hasReadableFile := readFiles(board)
			if hasReadableFile {
				snapshot.Files = files
			} else {
				// Sandboxed apps can place an inaccessible file URL alongside
				// image data. Read only the image when these are the only files.
				parts, err := readParts(board, len(files) > 0, filterConcealed)
				snapshot.Parts = parts
				if err != nil {
					return err
				}
			}
			if snapshot.ImageCandidate() {
				data, _ := nsBytesWithin(send(board, "dataForType:", nsString(writeMarkerType)), clip.WriteMarkerSize)
				if len(data) == clip.WriteMarkerSize {
					snapshot.WriteMarker = string(data)
				}
			}
			if b.name == "" && !snapshot.Empty() && !snapshot.AppleHandoff {
				_, snapshot.SourceApplication = pasteboardSource(board)
			}
		}
		if concealed || filterConcealed && hasConcealedType(board) {
			snapshot.ReleaseOriginalImages()
			snapshot = clip.Snapshot{CopyID: copyID}
			marker = "concealed"
		}
		if changeCount(board) != token {
			return errors.New("clipboard changed during read")
		}
		return nil
	})
	if err != nil {
		snapshot.ReleaseOriginalImages()
		snapshot = clip.Snapshot{}
	}
	return
}

// ReadFileImage reads an image alternate for the unchanged single file copy.
func (b *Board) ReadFileImage(copyID string) (png []byte) {
	c := objc.RegisterName("count")
	length := objc.RegisterName("length")
	_ = b.use(func(board objc.ID) error {
		token := changeCount(board)
		if strconv.FormatUint(token, 10) != copyID || hasConcealedType(board) {
			return nil
		}
		paths := filePaths(board)
		items := send(board, "pasteboardItems")
		if len(paths) != 1 || objc.Send[uint64](items, c) != 1 ||
			!strings.HasPrefix(mime.TypeByExtension(strings.ToLower(filepath.Ext(paths[0]))), "image/") {
			return nil
		}
		item := send(items, "objectAtIndex:", uint64(0))
		for _, name := range []string{"public.png", "public.tiff", "NSTIFFPboardType"} {
			data := send(item, "dataForType:", nsString(name))
			if data == 0 || objc.Send[uint64](data, length) > maxRepresentation {
				continue
			}
			if name != "public.png" {
				rep := send(objc.ID(objc.GetClass("NSBitmapImageRep")), "imageRepWithData:", data)
				data = send(rep, "representationUsingType:properties:", uint64(4), send(objc.ID(objc.GetClass("NSDictionary")), "dictionary"))
			}
			if data == 0 || objc.Send[uint64](data, length) > clip.MaxFileImageBytes {
				continue
			}
			value, err := nsBytes(data)
			if err == nil && len(value) > 0 && !hasConcealedType(board) && changeCount(board) == token {
				png = value
				break
			}
		}
		return nil
	})
	return png
}

func (b *Board) Write(snapshot clip.Snapshot) error {
	_, err := b.WriteWithCopyID(snapshot, "")
	return err
}

func addWriteMarker(item objc.ID, marker string) error {
	if marker != "" && !objc.Send[bool](item, objc.RegisterName("setString:forType:"), nsString(marker), nsString(writeMarkerType)) {
		return errors.New("could not prepare pasteboard marker")
	}
	return nil
}

func preparePasteboardItems(snapshot clip.Snapshot) (objc.ID, error) {
	items := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
	if len(snapshot.Files) == 1 && snapshot.WriteMarker != "" {
		fileURL := send(objc.ID(objc.GetClass("NSURL")), "fileURLWithPath:", nsString(snapshot.Files[0].Path))
		item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
		defer send(item, "release")
		if !objc.Send[bool](item, objc.RegisterName("setString:forType:"), send(fileURL, "absoluteString"), nsString("public.file-url")) {
			return 0, errors.New("could not prepare pasteboard URL")
		}
		if err := addWriteMarker(item, snapshot.WriteMarker); err != nil {
			return 0, err
		}
		send(items, "addObject:", item)
		return items, nil
	}
	if len(snapshot.Files) > 0 {
		for _, file := range snapshot.Files {
			item := send(objc.ID(objc.GetClass("NSURL")), "fileURLWithPath:", nsString(file.Path))
			send(items, "addObject:", item)
		}
		return items, nil
	}
	if len(snapshot.Parts) == 0 {
		return items, nil
	}
	item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
	defer send(item, "release")
	for _, part := range snapshot.Parts {
		var typ string
		for _, format := range contentTypes {
			if format.format == part.Format {
				typ = format.types[0]
				break
			}
		}
		limit := maxRepresentation
		if clip.IsOriginalImage(part.Format) {
			limit = clip.MaxOriginalImageBytes
		}
		if typ == "" || len(part.Data) > limit {
			return 0, errors.New("unsupported pasteboard representation")
		}
		var data objc.ID
		if part.Path != "" {
			if len(part.Data) != 0 || !clip.IsOriginalImage(part.Format) || part.Size <= 0 || part.Size > int64(limit) {
				return 0, errors.New("unsupported staged pasteboard representation")
			}
			data = send(objc.ID(objc.GetClass("NSData")), "dataWithContentsOfFile:options:error:", nsString(part.Path), uint64(dataReadingMappedAlways), uintptr(0))
			if objc.Send[uint64](data, objc.RegisterName("length")) != uint64(part.Size) {
				return 0, errors.New("cannot read staged pasteboard image")
			}
		} else {
			data = send(objc.ID(objc.GetClass("NSData")), "dataWithBytes:length:", unsafe.Pointer(unsafe.SliceData(part.Data)), uint64(len(part.Data)))
			runtime.KeepAlive(part.Data)
		}
		if data == 0 || !objc.Send[bool](item, objc.RegisterName("setData:forType:"), data, nsString(typ)) {
			return 0, errors.New("could not prepare pasteboard representation")
		}
	}
	if err := addWriteMarker(item, snapshot.WriteMarker); err != nil {
		return 0, err
	}
	send(items, "addObject:", item)
	return items, nil
}

// WriteWithCopyID returns the generation assigned by AppKit when the write
// starts. A nonempty ID with an error means the pasteboard may have changed.
func (b *Board) WriteWithCopyID(snapshot clip.Snapshot, expected string) (copyID string, err error) {
	err = b.use(func(board objc.ID) error {
		prepare := objc.RegisterName("prepareForNewContentsWithOptions:")
		if !objc.Send[bool](board, objc.RegisterName("respondsToSelector:"), prepare) {
			return errors.New("local-only pasteboard writing is unavailable")
		}
		items, err := preparePasteboardItems(snapshot)
		if err != nil {
			return err
		}
		before := changeCount(board)
		if expected != "" && strconv.FormatUint(before, 10) != expected {
			return errors.New("clipboard changed before write")
		}
		generation := uint64(objc.Send[int64](board, prepare, uint64(currentHostOnly)))
		copyID = strconv.FormatUint(generation, 10)
		if generation == before || changeCount(board) != generation {
			return errors.New("clipboard changed before writing prepared contents")
		}
		if !snapshot.Empty() && !objc.Send[bool](board, objc.RegisterName("writeObjects:"), items) {
			return errors.New("could not write pasteboard")
		}
		if changeCount(board) != generation {
			return errors.New("clipboard changed during write")
		}
		return nil
	})
	return copyID, err
}
