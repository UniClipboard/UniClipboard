package headless

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.design/x/clipboard"
	"golang.org/x/sys/windows"

	api "github.com/uniclipboard/unic/internal/localapi"
)

// A delayed-rendering owner advertises CF_UNICODETEXT without supplying it.
// Do not pump WM_RENDERFORMAT until the old reader has actually exited.
func blockClipboardReader(t *testing.T, process windows.Handle) time.Duration {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user := windows.NewLazySystemDLL("user32.dll")
	class, err := windows.UTF16PtrFromString("STATIC")
	need(t, err)
	hwnd, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer func() { _, _, _ = user.NewProc("DestroyWindow").Call(hwnd) }()
	open := user.NewProc("OpenClipboard")
	until(t, "open clipboard for delayed rendering", func() bool { ok, _, _ := open.Call(hwnd); return ok != 0 })
	empty, _, _ := user.NewProc("EmptyClipboard").Call()
	_, _, _ = user.NewProc("SetClipboardData").Call(13, 0)
	closed, _, _ := user.NewProc("CloseClipboard").Call()
	available, _, _ := user.NewProc("IsClipboardFormatAvailable").Call(13)
	if empty == 0 || closed == 0 || available == 0 {
		t.Fatal("could not advertise delayed text")
	}
	startAt := time.Now()
	wait, err := windows.WaitForSingleObject(process, 7000)
	need(t, err)
	elapsed := time.Since(startAt)
	if wait != windows.WAIT_OBJECT_0 || elapsed < 1500*time.Millisecond {
		t.Fatalf("blocked reader exit: wait=%d elapsed=%s", wait, elapsed)
	}
	return elapsed
}

func readerProcess(t *testing.T, parent int) (uint32, windows.Handle) {
	t.Helper()
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	need(t, err)
	defer func() { _ = windows.CloseHandle(snapshot) }()
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var pid uint32
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if int(entry.ParentProcessID) == parent && windows.UTF16ToString(entry.ExeFile[:]) == "unicd.exe" {
			if pid != 0 {
				t.Fatal("multiple active clipboard readers")
			}
			pid = entry.ProcessID
		}
	}
	if pid == 0 {
		t.Fatal("missing clipboard reader")
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	need(t, err)
	t.Cleanup(func() { _ = windows.CloseHandle(h) })
	return pid, h
}

func TestWindowsClipboardDelayedRender(t *testing.T) {
	if os.Getenv("UNIC_NATIVE_CLIPBOARD_E2E") != "1" {
		t.Skip("requires an isolated Windows desktop")
	}
	out := os.Getenv("UNIC_NATIVE_CLIPBOARD_ARTIFACTS")
	need(t, os.MkdirAll(out, 0o700))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dir := t.TempDir()
	socket := filepath.Join(dir, "u.sock")
	need(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[sync]\nenabled = false\n[telemetry]\nenabled = false\n"), 0o600))
	daemon := start(t, os.Getenv("UNIC_NATIVE_CLIPBOARD_DAEMON"), nil, append(os.Environ(), "UNIC_HOME="+dir, "UNIC_SOCK="+socket), filepath.Join(out, "delayed.log"))
	parent := daemon.cmd.Process.Pid
	client := api.NewClient(socket)
	live := func() bool { s, err := client.Service(ctx); return err == nil && s.PID == parent }
	until(t, "standalone daemon", live)
	need(t, clipboard.Init())
	_, err := clipboard.Write(ctx, clipboard.FmtText, []byte("initial baseline"))
	need(t, err)
	need(t, client.EnableDesktopClipboard(ctx))
	first, h := readerProcess(t, parent)
	elapsed := blockClipboardReader(t, h)
	const next = "first copy after delayed rendering"
	_, err = clipboard.Write(ctx, clipboard.FmtText, []byte(next))
	need(t, err)
	until(t, "first copy after timeout", func() bool {
		page, err := client.ListHistory(ctx, "", "")
		if err != nil || len(page.Items) != 1 {
			return false
		}
		preview, err := client.HistoryPreview(ctx, page.Items[0])
		return err == nil && preview == next
	})
	second, h2 := readerProcess(t, parent)
	if first == second || !live() {
		t.Fatal("expected a new reader with the original daemon")
	}
	daemon.stop()
	wait, err := windows.WaitForSingleObject(h2, 5000)
	need(t, err)
	if wait != windows.WAIT_OBJECT_0 {
		t.Fatal("reader survived daemon termination")
	}
	receipt := fmt.Sprintf("daemon=%d readers=%d,%d blocked_exit=%s history=1 child_exit=true\n", parent, first, second, elapsed)
	need(t, os.WriteFile(filepath.Join(out, "delayed.txt"), []byte(receipt), 0o600))
}
