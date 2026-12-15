package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/uniclipboard/unic/internal/nativeboard"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

func init() {
	// An init-time lock keeps main on the process's initial OS thread.
	runtime.LockOSThread()
	runDaemonPlatform = runDarwinDaemon
}

func runDarwinDaemon(mode servicelifecycle.Mode, login bool) error {
	if mode == servicelifecycle.ModeCLITemporary || !inDarwinAppBundle() {
		runtime.UnlockOSThread()
		return runDaemon(mode, login)
	}
	defer runtime.UnlockOSThread()

	requested := make(chan struct{})
	prepared := make(chan struct{})
	stopped := make(chan error, 1)
	prepareDesktopClipboard = func(ctx context.Context) bool {
		if !nativeboard.ActiveConsoleUser() || ctx.Err() != nil {
			return false
		}
		select {
		case <-prepared:
			return ctx.Err() == nil
		case requested <- struct{}{}:
		case <-ctx.Done():
			return false
		}
		// Once admitted, wait until the main thread has set the policy before
		// the request can touch the pasteboard.
		<-prepared
		return ctx.Err() == nil
	}
	go func() { stopped <- runDaemon(mode, login) }()
	select {
	case err := <-stopped:
		return err
	case <-requested:
		if !setBackgroundActivationPolicy() {
			logDaemonStderr("macOS background activation policy is unavailable")
		}
		close(prepared)
		return <-stopped
	}
}

func inDarwinAppBundle() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	macOS := filepath.Dir(exe)
	contents := filepath.Dir(macOS)
	return filepath.Base(macOS) == "MacOS" && filepath.Base(contents) == "Contents" &&
		filepath.Ext(filepath.Dir(contents)) == ".app"
}

func setBackgroundActivationPolicy() bool {
	// Use the process policy directly. Creating an NSApplication for this
	// single request keeps its UI state alive for the life of the daemon.
	lib, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err == nil {
		var transform func(*[2]uint32, uint32) int32
		if symbol, lookupErr := purego.Dlsym(lib, "TransformProcessType"); lookupErr == nil {
			purego.RegisterFunc(&transform, symbol)
			const currentProcess = 2
			const backgroundApplication = 2
			psn := [2]uint32{0, currentProcess}
			if transform(&psn, backgroundApplication) == 0 {
				return true
			}
		}
	}
	return setAppKitBackgroundPolicy()
}

func setAppKitBackgroundPolicy() bool {
	_, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return false
	}
	pool := objc.Send[objc.ID](objc.ID(objc.GetClass("NSAutoreleasePool")), objc.RegisterName("new"))
	defer objc.Send[objc.ID](pool, objc.RegisterName("drain"))
	app := objc.Send[objc.ID](objc.ID(objc.GetClass("NSApplication")), objc.RegisterName("sharedApplication"))
	const activationPolicyProhibited int64 = 2
	return objc.Send[bool](app, objc.RegisterName("setActivationPolicy:"), activationPolicyProhibited)
}
