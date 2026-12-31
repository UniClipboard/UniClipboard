package nativeboard

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.design/x/clipboard"
	"golang.org/x/image/bmp"
	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
)

var desktopFormats = []desktopFormat{
	{mime: clip.Text, format: clipboard.FmtText},
	{mime: clip.HTML, format: clipboard.Register("HTML Format"), alternate: clipboard.Register(clip.HTML), decode: decodeClipboardHTML, encode: encodeClipboardHTML},
	{mime: clip.PNG, format: clipboard.Register(clip.PNG), alternate: clipboard.FmtImage},
}

const desktopReadTimeout = 2 * time.Second

func desktopImageFormats() []string {
	return []string{clip.PNG, clip.JPEG, clip.TIFF, clip.WebP, clip.GIF, clip.HEIC, clip.HEIF}
}

func readNativeDesktopImage(context.Context) (*clip.Part, bool, error) {
	return nil, false, nil
}

// FmtImage reads a Win32 bitmap and synthesizes PNG bytes. Only registered
// image MIME formats can be treated as encoded clipboard representations.
func desktopEncodedOffer(format clipboard.Format) string {
	if format == clipboard.FmtImage {
		return ""
	}
	return format.MIME()
}

func desktopBitmapAvailable(formats []clipboard.Format) bool {
	return slices.Contains(formats, clipboard.FmtImage)
}

var (
	getProcessWindowStation = sourceUser32.NewProc("GetProcessWindowStation")
	getUserObjectInfo       = sourceUser32.NewProc("GetUserObjectInformationW")
	createClipboardWindow   = sourceUser32.NewProc("CreateWindowExW")
	destroyClipboardWindow  = sourceUser32.NewProc("DestroyWindow")
	addClipboardListener    = sourceUser32.NewProc("AddClipboardFormatListener")
	removeClipboardListener = sourceUser32.NewProc("RemoveClipboardFormatListener")
	getClipboardMessage     = sourceUser32.NewProc("GetMessageW")
	postClipboardMessage    = sourceUser32.NewProc("PostMessageW")
	openClipboard           = sourceUser32.NewProc("OpenClipboard")
	closeClipboard          = sourceUser32.NewProc("CloseClipboard")
	registerClipboardFormat = sourceUser32.NewProc("RegisterClipboardFormatW")
	isClipboardFormat       = sourceUser32.NewProc("IsClipboardFormatAvailable")
	getClipboardData        = sourceUser32.NewProc("GetClipboardData")
	globalSize              = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalSize")
	globalLock              = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalLock")
	globalUnlock            = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalUnlock")
)

// GetClipboardData can transiently report ERROR_CLIPBOARD_NOT_OPEN even
// after a successful open. Do not mark the generation as a terminal image
// failure until we have bytes to validate or know the size is over budget.
var errImageUnavailable = errors.New("clipboard image unavailable")

// Windows can keep the published PNG and DIBV5 in the writer's working set
// until that process next opens the clipboard. Give it one chance to release
// those copies without fetching data or waiting for another clipboard user.
func releaseImageBuffers(s clip.Snapshot) {
	if len(s.Files) != 0 || !s.ImageCandidate() {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, _ := openClipboard.Call(0); ok != 0 {
		_, _, _ = closeClipboard.Call()
	}
}

func desktopReadImage(ctx context.Context, format clipboard.Format, limit int64) ([]byte, error) {
	if format == clipboard.FmtImage {
		img, err := prepareBitmap(ctx, limit)
		if err != nil {
			return nil, err
		}
		if img != nil {
			var out bytes.Buffer
			if err := png.Encode(&out, img); err != nil {
				return nil, err
			}
			return out.Bytes(), nil
		}
		// FmtImage is the explicitly chosen bitmap-derived PNG path.
		return clipboard.Read(ctx, format)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := openClipboardUntil(ctx, 0); err != nil {
		return nil, err
	}
	defer func() { _, _, _ = closeClipboard.Call() }()
	names := []string{format.MIME()}
	if format.MIME() == clip.PNG {
		names = []string{"PNG", clip.PNG}
	}
	for _, name := range names {
		ptr, err := windows.UTF16PtrFromString(name)
		if err != nil {
			return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
		}
		id, _, _ := registerClipboardFormat.Call(uintptr(unsafe.Pointer(ptr)))
		if id == 0 {
			return nil, errImageUnavailable
		}
		available, _, _ := isClipboardFormat.Call(id)
		if available == 0 {
			continue
		}
		return readBoundedGlobal(id, limit)
	}
	return nil, errImageUnavailable
}

func readWriteMarker(ctx context.Context) []byte {
	name, _ := windows.UTF16PtrFromString(writeMarkerFormat)
	id, _, _ := registerClipboardFormat.Call(uintptr(unsafe.Pointer(name)))
	if ok, _, _ := isClipboardFormat.Call(id); id == 0 || ok == 0 {
		return nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if openClipboardUntil(ctx, 0) != nil {
		return nil
	}
	defer func() { _, _, _ = closeClipboard.Call() }()
	// GlobalSize can include allocator padding.
	data, _ := readBoundedGlobal(id, 64)
	if len(data) < clip.WriteMarkerSize {
		return nil
	}
	return data[:clip.WriteMarkerSize]
}

// lockClipboardMemory returns a view of a Win32 movable block. The caller
// bounds size by GlobalSize or its own allocation and must call GlobalUnlock
// after the last access. The slice cannot outlive the lock.
func lockClipboardMemory(handle uintptr, size int) ([]byte, error) {
	ptr, _, err := globalLock.Call(handle)
	if ptr == 0 {
		return nil, err
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(ptr)), size), nil //nolint:govet // GlobalLock returns a process pointer as uintptr.
}

func readBoundedGlobal(id uintptr, limit int64) ([]byte, error) {
	handle, _, _ := getClipboardData.Call(id)
	if handle == 0 {
		return nil, errImageUnavailable
	}
	size, _, _ := globalSize.Call(handle)
	if size == 0 {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	if uint64(size) > uint64(limit) {
		return nil, &imagecapture.Error{Code: imagecapture.LimitExceeded}
	}
	data, err := lockClipboardMemory(handle, int(size))
	if err != nil {
		return nil, errImageUnavailable
	}
	defer func() { _, _, _ = globalUnlock.Call(handle) }()
	return bytes.Clone(data), nil
}

func prepareBitmap(ctx context.Context, limit int64) (image.Image, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := openClipboardUntil(ctx, 0); err != nil {
		return nil, err
	}
	defer func() { _, _, _ = closeClipboard.Call() }()
	for _, id := range []uintptr{17, 8} { // CF_DIBV5, CF_DIB
		available, _, _ := isClipboardFormat.Call(id)
		if available == 0 {
			continue
		}
		img, err := readBitmap(ctx, id, limit)
		if errors.Is(err, errTryDIB) {
			continue
		}
		if id == 17 && errors.Is(err, errImageUnavailable) {
			return readUnconvertedDIB(ctx, limit)
		}
		return img, err
	}
	return nil, errImageUnavailable
}

// A non-32-bit CF_DIBV5 falls through to CF_DIB in the clipboard library.
var errTryDIB = errors.New("use CF_DIB")

func readBitmap(ctx context.Context, id uintptr, limit int64) (image.Image, error) {
	handle, _, _ := getClipboardData.Call(id)
	if handle == 0 {
		return nil, errImageUnavailable
	}
	size, _, _ := globalSize.Call(handle)
	if size == 0 {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	if uint64(size) > uint64(limit) {
		return nil, &imagecapture.Error{Code: imagecapture.LimitExceeded}
	}
	data, err := lockClipboardMemory(handle, int(size))
	if err != nil {
		return nil, errImageUnavailable
	}
	defer func() { _, _, _ = globalUnlock.Call(handle) }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return inspectBitmap(id, data)
}

func inspectBitmap(id uintptr, data []byte) (image.Image, error) {
	size := len(data)
	if size < 16 {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	infoSize := binary.LittleEndian.Uint32(data[:4])
	width := int64(int32(binary.LittleEndian.Uint32(data[4:8])))
	height := int64(int32(binary.LittleEndian.Uint32(data[8:12])))
	bitCount := binary.LittleEndian.Uint16(data[14:16])
	if infoSize < 40 || uint64(infoSize) > uint64(size) || width <= 0 || height == 0 {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	if height < 0 {
		height = -height
	}
	if width > 16<<20 || height > (16<<20)/width {
		return nil, &imagecapture.Error{Code: imagecapture.LimitExceeded}
	}
	if id == 17 && (infoSize < 124 || (bitCount == 32 &&
		uint64(size)-uint64(infoSize) < uint64(width*height*4))) {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	if id == 17 && bitCount != 32 {
		return nil, errTryDIB
	}
	compression := binary.LittleEndian.Uint32(data[16:20])
	// A 24-bit image can have suggested colors before its pixels.
	suggested := bitCount == 24 && compression == 0 && binary.LittleEndian.Uint32(data[32:36]) != 0
	if id == 8 && (infoSize > 40 || suggested) {
		return decodeDIB(data)
	}
	if id != 8 || infoSize != 40 || bitCount != 24 || compression != 0 {
		return nil, nil
	}
	// Only the BMP file header is missing from the locked CF_DIB. Decode
	// straight into owned pixels, then release the clipboard before PNG encoding.
	stride := (width*3 + 3) &^ 3
	if int64(len(data)) < 40+stride*height {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	var file [14]byte
	copy(file[:], "BM")
	binary.LittleEndian.PutUint32(file[2:], uint32(len(data)+14))
	binary.LittleEndian.PutUint32(file[10:], 54)
	return bmp.Decode(io.MultiReader(bytes.NewReader(file[:]), bytes.NewReader(data)))
}

func checkDesktopSession() error {
	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil || session == 0 {
		return ErrDesktopClipboardUnsupported
	}
	station, _, _ := getProcessWindowStation.Call()
	// USEROBJECTFLAGS contains two BOOLs and a DWORD; WSF_VISIBLE is bit 0.
	var flags [3]uint32
	var needed uint32
	ok, _, _ := getUserObjectInfo.Call(station, 1, uintptr(unsafe.Pointer(&flags[0])),
		unsafe.Sizeof(flags), uintptr(unsafe.Pointer(&needed)))
	if ok == 0 || flags[2]&1 == 0 {
		return ErrDesktopClipboardUnsupported
	}
	return nil
}

// A stable sequence identifies a read. It cannot certify ownership of a write.
func (*Board) HasCopyID() bool { return true }

func (*Board) ClipboardGeneration() string {
	revision := ClipboardOwnerRevision()
	if revision == 0 {
		return ""
	}
	return strconv.FormatUint(revision, 10)
}

// ClipboardAvailable checks and releases the system lock before dispatch of a
// native paste. The sequence is checked again by the caller after the probe.
func (*Board) ClipboardAvailable() bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	deadline := time.Now().Add(200 * time.Millisecond)
	for {
		ok, _, _ := openClipboard.Call(0)
		if ok != 0 {
			closed, _, _ := closeClipboard.Call()
			return closed != 0
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type clipboardMSG struct {
	window  uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	x, y    int32
	private uint32
}

const (
	clipboardUpdateMessage = 0x031d
	closeListenerMessage   = 0x0010
)

// ClipboardChanges sends a notification without opening the clipboard. The
// adapter compares the native generation before reading any representation.
func (*Board) ClipboardChanges(ctx context.Context) <-chan struct{} {
	changes := make(chan struct{}, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(changes)
		name, _ := windows.UTF16PtrFromString("STATIC")
		hwnd, _, _ := createClipboardWindow.Call(0, uintptr(unsafe.Pointer(name)), 0, 0,
			0, 0, 0, 0, ^uintptr(2), 0, 0, 0) // HWND_MESSAGE
		if hwnd == 0 {
			return
		}
		defer func() { _, _, _ = destroyClipboardWindow.Call(hwnd) }()
		ok, _, _ := addClipboardListener.Call(hwnd)
		if ok == 0 {
			return
		}
		defer func() { _, _, _ = removeClipboardListener.Call(hwnd) }()
		done := make(chan struct{})
		stop := make(chan struct{})
		defer func() { close(stop); <-done }()
		go func() {
			defer close(done)
			select {
			case <-ctx.Done():
				_, _, _ = postClipboardMessage.Call(hwnd, closeListenerMessage, 0, 0)
			case <-stop:
			}
		}()
		for ctx.Err() == nil {
			var message clipboardMSG
			ok, _, _ = getClipboardMessage.Call(uintptr(unsafe.Pointer(&message)), hwnd, 0, 0)
			if int32(ok) <= 0 || message.message == closeListenerMessage {
				return
			}
			if message.message == clipboardUpdateMessage {
				select {
				case changes <- struct{}{}:
				default:
				}
			}
		}
	}()
	return changes
}

func decodeClipboardHTML(data []byte) []byte {
	data = bytes.TrimRight(data, "\x00")
	header := string(data[:min(len(data), 4096)])
	offset := func(key string) int {
		_, value, ok := strings.Cut(header, key+":")
		if !ok {
			return -1
		}
		line, _, _ := strings.Cut(value, "\n")
		n, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil {
			return -1
		}
		return n
	}
	start, end := offset("StartFragment"), offset("EndFragment")
	if start < 0 || end < start || end > len(data) {
		return nil
	}
	return data[start:end]
}

func encodeClipboardHTML(data []byte) []byte {
	const header = "Version:0.9\r\nStartHTML:%010d\r\nEndHTML:%010d\r\nStartFragment:%010d\r\nEndFragment:%010d\r\n"
	const prefix = "<html><body><!--StartFragment-->"
	const suffix = "<!--EndFragment--></body></html>"
	html := len(fmt.Sprintf(header, 0, 0, 0, 0))
	start := html + len(prefix)
	end := start + len(data)
	return fmt.Appendf(nil, header+"%s%s%s%c", html, end+len(suffix), start, end, prefix, data, suffix, 0)
}

func New() (*Board, error) {
	if err := checkDesktopSession(); err != nil {
		return nil, err
	}
	if err := clipboard.Init(); err != nil {
		return nil, ErrDesktopClipboardUnsupported
	}
	return &Board{verifiedImageRead: true}, nil
}

// LastUNCWrite identifies the only file drop allowed to resolve UNC paths.
func (b *Board) LastUNCWrite() uint64 { return b.uncRevision.Load() }

// ReadForService preserves the writer's UNC policy across the process boundary.
func (b *Board) ReadForService(lastUNCWrite uint64) (clip.Snapshot, error) {
	b.uncRevision.Store(lastUNCWrite)
	return b.Read()
}
