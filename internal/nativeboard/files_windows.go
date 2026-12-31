package nativeboard

import (
	"context"
	"encoding/binary"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.design/x/clipboard"
	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/internal/clip"
)

const cfHDrop = 15

var (
	emptyClipboard   = sourceUser32.NewProc("EmptyClipboard")
	setClipboardData = sourceUser32.NewProc("SetClipboardData")
	dragQueryFile    = windows.NewLazySystemDLL("shell32.dll").NewProc("DragQueryFileW")
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	globalAlloc      = kernel32.NewProc("GlobalAlloc")
	globalFree       = kernel32.NewProc("GlobalFree")
	moveMemory       = kernel32.NewProc("RtlMoveMemory")
)

// The URI conversion in x/clipboard drops paths without a drive letter.
// Only read UNC paths from our own write. External clipboard data must
// not cause automatic filesystem access to arbitrary network shares.
type fileClipboard struct{ uncRevision atomic.Uint64 }

func (b *fileClipboard) writeFiles(ctx context.Context, paths []string, opts ...clipboard.Option) error {
	if !slices.ContainsFunc(paths, func(p string) bool { return strings.HasPrefix(filepath.ToSlash(p), "//") }) {
		_, err := clipboard.WriteFiles(ctx, paths, opts...)
		return err
	}
	mem, err := fileDropMemory(paths)
	if err != nil {
		return err
	}
	items := []clipboardItem{{format: cfHDrop, mem: mem}}
	defer freeClipboardItems(items)
	_, err = b.publish(ctx, items, "")
	return err
}

// Check the sequence after opening the clipboard, while other writers are
// excluded. A nonempty result on error means EmptyClipboard already succeeded.
func (b *fileClipboard) publish(ctx context.Context, items []clipboardItem, expected string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, err := createClipboardWindow.Call(0, uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, 0, 0)
	if hwnd == 0 {
		return "", err
	}
	defer destroyClipboardWindow.Call(hwnd)
	if err := openClipboardUntil(ctx, hwnd); err != nil {
		return "", err
	}
	closeOnce := sync.OnceFunc(func() { _, _, _ = closeClipboard.Call() })
	defer closeOnce()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if expected != "" && expected != strconv.FormatUint(ClipboardOwnerRevision(), 10) {
		return "", errors.New("clipboard changed before retry")
	}
	if ok, _, err := emptyClipboard.Call(); ok == 0 {
		return "", err
	}
	for i, item := range items {
		if ok, _, err := setClipboardData.Call(item.format, item.mem); ok == 0 {
			return strconv.FormatUint(ClipboardOwnerRevision(), 10), err
		}
		items[i].mem = 0 // Windows owns this handle.
	}
	revision := ClipboardOwnerRevision()
	// Closing adds the formats Windows derives from these, which changes the
	// sequence again. Keep the old one if another program has already copied.
	closeOnce()
	final := ClipboardOwnerRevision()
	if owner, _, _ := clipboardOwner.Call(); owner == hwnd {
		revision = final
	}
	if items[0].format == cfHDrop {
		b.uncRevision.Store(revision)
	}
	return strconv.FormatUint(revision, 10), nil
}

func openClipboardUntil(ctx context.Context, hwnd uintptr) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if ok, _, _ := openClipboard.Call(hwnd); ok != 0 {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func fileDropMemory(paths []string) (uintptr, error) {
	// DROPFILES is five DWORDs followed by a double-NUL-terminated UTF-16 list.
	data := make([]uint16, 10)
	data[0], data[8] = 20, 1
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return 0, errors.New("expected absolute clipboard path")
		}
		units, err := windows.UTF16FromString(path)
		if err != nil {
			return 0, err
		}
		data = append(data, units...)
	}
	data = append(data, 0)
	return clipboardMemory(unsafe.Slice((*byte)(unsafe.Pointer(&data[0])), len(data)*2))
}

func clipboardMemory(data []byte) (uintptr, error) {
	size := uintptr(len(data))
	mem, _, err := globalAlloc.Call(2, size) // GMEM_MOVEABLE
	if mem == 0 {
		return 0, err
	}
	ptr, _, err := globalLock.Call(mem)
	if ptr == 0 {
		globalFree.Call(mem)
		return 0, err
	}
	moveMemory.Call(ptr, uintptr(unsafe.Pointer(&data[0])), size)
	globalUnlock.Call(mem)
	return mem, nil
}

func (b *fileClipboard) readFiles(ctx context.Context, revision uint64) ([]string, error) {
	if revision == 0 || revision != b.uncRevision.Load() {
		return clipboard.ReadFiles(ctx)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := openClipboardUntil(ctx, 0); err != nil {
		return nil, err
	}
	defer closeClipboard.Call()
	if revision != ClipboardOwnerRevision() {
		return nil, errors.New("clipboard changed during read")
	}
	drop, _, err := getClipboardData.Call(cfHDrop)
	if drop == 0 {
		return nil, err
	}
	count, _, _ := dragQueryFile.Call(drop, 0xffffffff, 0, 0)
	paths := make([]string, 0, count)
	for i := range count {
		n, _, _ := dragQueryFile.Call(drop, i, 0, 0)
		buf := make([]uint16, n+1)
		if got, _, _ := dragQueryFile.Call(drop, i, uintptr(unsafe.Pointer(&buf[0])), n+1); got == 0 || got != n {
			return nil, errors.New("invalid clipboard file path")
		}
		paths = append(paths, windows.UTF16ToString(buf))
	}
	return paths, nil
}

// The reader already verifies the sequence around the entire snapshot.
// Treat unsupported OLE layouts as ordinary copies. Never activate an object
// or dereference the value supplied by another process.
func readOLEFileCopy(ctx context.Context, revision uint64) *clip.OLEFileCopy {
	if revision == 0 {
		return nil
	}
	// Check advertised formats without requesting data from non-OLE owners.
	for _, id := range []uintptr{olePrivateData(), oleDataObject()} {
		if ok, _, _ := isClipboardFormat.Call(id); id == 0 || ok == 0 {
			return nil
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if openClipboardUntil(ctx, 0) != nil {
		return nil
	}
	defer func() { _, _, _ = closeClipboard.Call() }()
	if ClipboardOwnerRevision() != revision {
		return nil
	}
	owner, _, _ := clipboardOwner.Call()
	data, err := readBoundedGlobal(oleDataObject(), 8)
	if err != nil || len(data) != 4 && len(data) != 8 {
		return nil
	}
	value := binary.LittleEndian.Uint32(data)
	if owner != 0 && value != 0 && value != uint32(owner) {
		return nil
	}
	return &clip.OLEFileCopy{Generation: uint32(revision), Owner: uint32(owner), Object: value}
}

var (
	olePrivateData = sync.OnceValue(func() uintptr { return fileClipboardFormat("Ole Private Data") })
	oleDataObject  = sync.OnceValue(func() uintptr { return fileClipboardFormat("DataObject") })
)

func fileClipboardFormat(name string) uintptr {
	ptr, _ := windows.UTF16PtrFromString(name)
	id, _, _ := registerClipboardFormat.Call(uintptr(unsafe.Pointer(ptr)))
	return id
}
