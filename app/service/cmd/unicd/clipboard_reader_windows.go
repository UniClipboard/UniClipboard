package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/nativeboard"
	"github.com/uniclipboard/unic/internal/winjob"
)

// Keep notifications, sequence probes and writes with the daemon. Restarting
// the reader must never reset the adapter's observation epoch.
type windowsBoard struct {
	*nativeboard.Board
	clipboardReader
}

func (b *windowsBoard) Read() (clip.Snapshot, error) {
	snap, err := b.read(b.LastUNCWrite())
	if err == nil && snap.CopyID != b.ClipboardGeneration() {
		return clip.Snapshot{}, errors.New("clipboard changed during transfer")
	}
	return snap, err
}

var openWindowsBoard = nativeboard.New

func init() {
	openDesktopBoard = func() (clipboardintegration.Board, error) {
		b, err := openWindowsBoard()
		if err != nil {
			return nil, err
		}
		return &windowsBoard{Board: b}, nil
	}
	runClipboardReader = func() error {
		if !readerParent() {
			return os.ErrPermission
		}
		b, err := openWindowsBoard()
		if err != nil {
			return err
		}
		return serveClipboardReader(b.ReadForService)
	}
}

func configureReader(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

func attachReader(cmd *exec.Cmd) (func(), error) {
	job, err := winjob.Attach(cmd.Process.Pid)
	if err != nil {
		return nil, err
	}
	return func() { _ = windows.CloseHandle(job) }, nil
}

// The internal role is not a standalone CLI clipboard command.
func readerParent() bool {
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		typ, err := windows.GetFileType(windows.Handle(f.Fd()))
		if err != nil || typ != windows.FILE_TYPE_PIPE {
			return false
		}
	}
	pid := os.Getppid()
	if pid <= 0 {
		return false
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(process) }()
	var path [32768]uint16
	size := uint32(len(path))
	if windows.QueryFullProcessImageName(process, 0, &path[0], &size) != nil {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	self, err := os.Stat(exe)
	if err != nil {
		return false
	}
	parent, err := os.Stat(windows.UTF16ToString(path[:size]))
	return err == nil && os.SameFile(self, parent)
}
