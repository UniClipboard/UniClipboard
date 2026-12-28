package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.design/x/clipboard"
	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/nativeboard"
)

// The test worker owns a disposable window station. Never open an interactive
// clipboard, even when the opt-in variable was accidentally inherited.
func TestWindowsFileCopyEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_WINDOWS_FILE_E2E") != "1" {
		t.Skip("requires a Windows session 0 lab")
	}
	var sid uint32
	if windows.ProcessIdToSessionId(uint32(os.Getpid()), &sid) != nil || sid != 0 {
		t.Fatal("requires session 0")
	}
	if os.Getenv("UNIC_FILE_WORKER") != "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		exe, err := os.Executable()
		if err != nil {
			t.Fatal("test executable")
		}
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWindowsFileCopyEndToEnd$", "-test.v")
		cmd.Env = append(os.Environ(), "UNIC_FILE_WORKER=1")
		data, err := cmd.CombinedOutput()
		t.Log(string(data))
		if t.ArtifactDir() != "" {
			if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "windows-file-copy.log"), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err != nil {
			t.Fatalf("isolated worker failed: %T", err)
		}
		return
	}
	runtime.LockOSThread()
	// Leave the native thread locked until the disposable process exits.
	user := windows.NewLazySystemDLL("user32.dll")
	name, err := windows.UTF16PtrFromString("UnicFiles-" + rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	ws, _, _ := user.NewProc("CreateWindowStationW").Call(uintptr(unsafe.Pointer(name)), 0, 0x37f, 0)
	if ws == 0 {
		t.Fatal("private station creation")
	}
	ok, _, _ := user.NewProc("SetProcessWindowStation").Call(ws)
	current, _, _ := user.NewProc("GetProcessWindowStation").Call()
	if ok == 0 || current != ws {
		t.Fatal("station isolation")
	}
	deskName, _ := windows.UTF16PtrFromString("Test")
	desktop, _, _ := user.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(deskName)), 0, 0, 0, windows.GENERIC_ALL, 0)
	ok, _, _ = user.NewProc("SetThreadDesktop").Call(desktop)
	if desktop == 0 || ok == 0 || nativeboard.ClipboardOwnerRevision() != 0 {
		t.Fatal("desktop isolation")
	}
	if err := clipboard.Init(); err != nil {
		t.Fatal("clipboard initialization")
	}
	runWindowsFileCopies(t, user)
}

// Exercise the exact private reader encoding between native capture and
// the tracked board. The session-0 fixture has no interactive desktop adapter.
type fileReaderLab struct {
	*nativeboard.Board
	reads chan string
}

func (b *fileReaderLab) Read() (clip.Snapshot, error) {
	s, err := b.ReadForService(0)
	var pipe bytes.Buffer
	if err := sendReaderReply(&pipe, s, err); err != nil {
		return clip.Snapshot{}, err
	}
	var r readerReply
	if err := r.receive(&pipe); err != nil {
		return clip.Snapshot{}, err
	}
	out, err := r.snapshot()
	if err == nil && len(out.Files) > 0 {
		select {
		case b.reads <- out.CopyID:
		default:
		}
	}
	return out, err
}

type fileObserverLab struct {
	clipboardintegration.Local
	changes atomic.Int32
}

func (o *fileObserverLab) ObserveClipboard(ctx context.Context, in api.Observation) (api.ObservationResult, error) {
	if in.Mode == api.ObserveChange && in.LeaseID != "" {
		o.changes.Add(1)
	}
	return o.Local.ObserveClipboard(ctx, in)
}

func runWindowsFileCopies(t *testing.T, user *windows.LazyDLL) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	caps := clipboardintegration.DesktopWriteCapabilities()
	caps.ReadFiles = true
	caps.ReadFormats = caps.WriteFormats
	caps.Observe = api.AbilityAvailable
	e, err := engine.New(ctx, engine.Options{DataDir: t.TempDir(), Settings: engine.DefaultSettings(), HostCapabilities: caps})
	if err != nil {
		t.Fatal("engine init")
	}
	defer func() { _ = e.Close(context.Background()) }()
	if e.Start(ctx) != nil {
		t.Fatal("engine start")
	}
	b := &fileReaderLab{Board: &nativeboard.Board{}, reads: make(chan string, 16)}
	observer := &fileObserverLab{}
	observer.Engine = e
	adapter := clipboardintegration.New(observer, clipboardintegration.NewTrackedBoard(b), 40*time.Millisecond, nil)
	adapter.Initialize(ctx)
	if !adapter.Ready() {
		t.Fatal("baseline")
	}
	done := make(chan struct{})
	go func() { defer close(done); adapter.Run(ctx) }()
	defer func() { cancel(); <-done }()
	path := filepath.Join(t.TempDir(), "fixture.bin")
	if os.WriteFile(path, bytes.Repeat([]byte{1}, 4096), 0o600) != nil {
		t.Fatal("fixture")
	}
	ole := windows.NewLazySystemDLL("ole32.dll")
	// Keep the OLE apartment dispatching delayed CF_HDROP requests while
	// waiting for the actual capture loop to consume each generation.
	pump := func() {
		var msg [8]uintptr
		peek := user.NewProc("PeekMessageW")
		for {
			ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
			if ok == 0 {
				break
			}
			_, _, _ = user.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
		}
		time.Sleep(time.Millisecond)
	}
	check := func(phase string, want int) {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		seen := false
		for time.Now().Before(until) {
			pump()
			select {
			case id := <-b.reads:
				seen = id == b.ClipboardGeneration()
			default:
			}
			if seen {
				break
			}
		}
		if !seen {
			t.Fatal(phase, "no stable file observation")
		}
		for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
			pump()
		}
		page, err := e.ListHistory(ctx, api.ListHistoryRequest{})
		if err != nil {
			t.Fatal("history")
		}
		for _, x := range page.Items {
			if x.Kind != "files" || x.TotalBytes != 4096 {
				t.Fatal("unexpected content")
			}
		}
		data, _ := json.Marshal(map[string]any{"phase": phase, "rows": len(page.Items), "observations": observer.changes.Load(), "want": want})
		t.Log(string(data))
		if len(page.Items) != want || int(observer.changes.Load()) != want {
			t.Errorf("%s: history count = %d want %d", phase, len(page.Items), want)
		}
	}
	for _, mode := range []string{"flush", "repeat", "combined"} {
		hr, _, _ := ole.NewProc("OleInitialize").Call(0)
		if int32(hr) < 0 {
			t.Fatal("OLE init")
		}
		itemID, _ := windows.GUIDFromString("{43826d1e-e718-42ee-bc55-a1e261c37bfe}")
		handler, _ := windows.GUIDFromString("{b8c0bd9f-ed24-455c-83e6-d5390c4fe8c4}")
		dataID, _ := windows.GUIDFromString("{0000010e-0000-0000-c000-000000000046}")
		type object struct{ vtable *[4]uintptr }
		var item, data *object
		fileName, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		hr, _, _ = windows.NewLazySystemDLL("shell32.dll").NewProc("SHCreateItemFromParsingName").Call(uintptr(unsafe.Pointer(fileName)), 0, uintptr(unsafe.Pointer(&itemID)), uintptr(unsafe.Pointer(&item)))
		if int32(hr) < 0 || item == nil {
			t.Fatal("shell item")
		}
		hr, _, _ = syscall.SyscallN(item.vtable[3], uintptr(unsafe.Pointer(item)), 0, uintptr(unsafe.Pointer(&handler)), uintptr(unsafe.Pointer(&dataID)), uintptr(unsafe.Pointer(&data)))
		if int32(hr) < 0 || data == nil {
			t.Fatal("file data object")
		}
		copyFile := func() {
			t.Helper()
			hr, _, _ := ole.NewProc("OleSetClipboard").Call(uintptr(unsafe.Pointer(data)))
			if int32(hr) < 0 {
				t.Fatal("copy")
			}
		}
		copyFile()
		switch mode {
		case "flush":
			check("one copy", 1)
		case "repeat":
			check("new copy after release", 2)
			copyFile()
			check("same file copied again by same owner", 3)
		case "combined":
			check("new copy before coalesced notifications", 4)
		}
		if mode != "repeat" {
			hr, _, _ = ole.NewProc("OleFlushClipboard").Call()
			if int32(hr) < 0 {
				t.Fatal("flush")
			}
			if mode == "flush" {
				check("flush", 1)
			}
		}
		_, _, _ = syscall.SyscallN(data.vtable[2], uintptr(unsafe.Pointer(data)))
		_, _, _ = syscall.SyscallN(item.vtable[2], uintptr(unsafe.Pointer(item)))
		_, _, _ = ole.NewProc("OleUninitialize").Call()
		switch mode {
		case "flush":
			check("release after flush", 1)
		case "repeat":
			check("release without flush", 3)
		case "combined":
			check("flush and release", 4)
		}
	}
}
