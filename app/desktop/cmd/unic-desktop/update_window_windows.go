package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
)

var updateWindowUser32 = windows.NewLazySystemDLL("user32.dll")
var updateForegroundWindow = updateWindowUser32.NewProc("GetForegroundWindow")
var updateSetWindowPos = updateWindowUser32.NewProc("SetWindowPos")

func (u *desktopUpdateWindow) raise() {
	if u.win == nil || !u.win.IsVisible() {
		return
	}
	hwnd := u.win.NativeHandle()
	go func() {
		ctx, cancel := context.WithTimeout(u.ctx, time.Second)
		defer cancel()
		err := desktopprocess.Call(ctx, u.dir, desktopprocess.GUI, "raise-update-window", hwnd, nil)
		if err != nil && !errors.Is(err, desktopprocess.ErrUnavailable) && ctx.Err() == nil {
			host.LogFailure()
		}
	}()
}

func raiseDesktopUpdateWindow(ctx context.Context, dir string, raw json.RawMessage) error {
	var hwnd uintptr
	if err := json.Unmarshal(raw, &hwnd); err != nil || hwnd == 0 {
		return errors.New("invalid update window")
	}
	update, err := desktopprocess.Probe(ctx, dir, desktopprocess.Update)
	if err != nil {
		return err
	}
	var pid uint32
	_, _ = windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid)
	if int(pid) != update.PID || !windows.IsWindowVisible(windows.HWND(hwnd)) {
		return nil
	}
	foreground, _, _ := updateForegroundWindow.Call()
	if foreground == 0 {
		return nil
	}
	_, _ = windows.GetWindowThreadProcessId(windows.HWND(foreground), &pid)
	if int(pid) != os.Getpid() {
		return nil
	}
	quickpanel.AllowForeground(update.PID)
	// The foreground GUI can raise this profile's window without activating
	// it, attaching its lifetime to the main window, or entering the topmost band.
	const hwndTop = 0
	const flags = 0x0001 | 0x0002 | 0x0010 | 0x0200 | 0x4000 // NOSIZE, NOMOVE, NOACTIVATE, NOOWNERZORDER, ASYNCWINDOWPOS
	result, _, err := updateSetWindowPos.Call(hwnd, hwndTop, 0, 0, 0, 0, flags)
	if result == 0 {
		return err
	}
	return nil
}

func updateWindowMainFocused(dir string, win *mygo.Window) {
	win.OnFocus(func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = desktopprocess.Call(ctx, dir, desktopprocess.Update, "raise", nil, nil)
		}()
	})
}
