package nativeboard

import (
	"errors"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego/objc"

	"github.com/uniclipboard/unic/internal/clip"
)

const (
	maxRepresentation = 64 << 20
	// NSPasteboardContentsCurrentHostOnly, from AppKit's NSPasteboard.h.
	currentHostOnly = 1 << 0
)

// Board accesses the system pasteboard without starting a graphical application.
type Board struct{ name string }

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

func (b *Board) ClipboardGeneration() (generation string) {
	_ = b.use(func(board objc.ID) error {
		generation = strconv.FormatUint(changeCount(board), 10)
		return nil
	})
	return generation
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

var contentTypes = []struct {
	format string
	types  []string
}{
	{clip.Text, []string{"public.utf8-plain-text", "public.utf16-plain-text", "public.utf16-external-plain-text", "NSStringPboardType"}},
	{clip.HTML, []string{"public.html", "NSHTMLPboardType"}},
	{clip.PNG, []string{"public.png", "public.tiff", "NSTIFFPboardType", "public.jpeg"}},
}

func nsBytes(data objc.ID) ([]byte, error) {
	if data == 0 {
		return nil, nil
	}
	n := objc.Send[uint64](data, objc.RegisterName("length"))
	if n > maxRepresentation {
		return nil, errors.New("pasteboard representation exceeds the size limit")
	}
	p := objc.Send[*byte](data, objc.RegisterName("bytes"))
	return append([]byte(nil), unsafe.Slice(p, int(n))...), nil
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

func readParts(board objc.ID, imagesOnly bool) ([]clip.Part, error) {
	var parts []clip.Part
	for _, format := range contentTypes {
		if imagesOnly && format.format != clip.PNG {
			continue
		}
		for _, name := range format.types {
			typ := nsString(name)
			data := send(board, "dataForType:", typ)
			if data == 0 {
				continue
			}
			if format.format == clip.Text && name != format.types[0] {
				value := send(board, "stringForType:", typ)
				data = send(value, "dataUsingEncoding:", uint64(4))
			}
			if format.format == clip.PNG && name != format.types[0] {
				rep := send(objc.ID(objc.GetClass("NSBitmapImageRep")), "imageRepWithData:", data)
				data = send(rep, "representationUsingType:properties:", uint64(4), send(objc.ID(objc.GetClass("NSDictionary")), "dictionary"))
			}
			bytes, err := nsBytes(data)
			if err != nil {
				return parts, err
			}
			if len(bytes) > 0 {
				parts = append(parts, clip.Part{Format: format.format, Data: bytes})
				break
			}
		}
	}
	return parts, nil
}

func hasConcealedType(board objc.ID) bool {
	// A producer can add this type to the board itself after writing an item.
	types := send(board, "types")
	return objc.Send[bool](types, objc.RegisterName("containsObject:"), nsString("org.nspasteboard.ConcealedType"))
}

func (b *Board) Read() (clip.Snapshot, error) {
	snapshot, _, err := b.read(false)
	return snapshot, err
}

// ReadForCapture respects the source application's request to keep content out of history.
func (b *Board) ReadForCapture() (clip.Snapshot, string, error) {
	snapshot, marker, err := b.read(true)
	if err != nil {
		return clip.Snapshot{}, "", err
	}
	return snapshot, marker, nil
}

func (b *Board) read(filterConcealed bool) (snapshot clip.Snapshot, marker string, err error) {
	err = b.use(func(board objc.ID) error {
		token := changeCount(board)
		copyID := strconv.FormatUint(token, 10)
		snapshot.CopyID = copyID
		concealed := filterConcealed && hasConcealedType(board)
		if !concealed {
			files, hasReadableFile := readFiles(board)
			if hasReadableFile {
				snapshot.Files = files
			} else {
				// Sandboxed apps can place an inaccessible file URL alongside
				// image data. Read only the image when these are the only files.
				parts, err := readParts(board, len(files) > 0)
				snapshot.Parts = parts
				if err != nil {
					return err
				}
			}
			if b.name == "" && !snapshot.Empty() {
				_, snapshot.SourceApplication = pasteboardSource(board)
			}
		}
		if concealed || filterConcealed && hasConcealedType(board) {
			snapshot = clip.Snapshot{CopyID: copyID}
			marker = "concealed"
		}
		if changeCount(board) != token {
			return errors.New("clipboard changed during read")
		}
		return nil
	})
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

func preparePasteboardItems(snapshot clip.Snapshot) (objc.ID, error) {
	items := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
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
		if typ == "" || len(part.Data) > maxRepresentation {
			return 0, errors.New("unsupported pasteboard representation")
		}
		data := send(objc.ID(objc.GetClass("NSData")), "dataWithBytes:length:", unsafe.Pointer(unsafe.SliceData(part.Data)), uint64(len(part.Data)))
		runtime.KeepAlive(part.Data)
		if !objc.Send[bool](item, objc.RegisterName("setData:forType:"), data, nsString(typ)) {
			return 0, errors.New("could not prepare pasteboard representation")
		}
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
