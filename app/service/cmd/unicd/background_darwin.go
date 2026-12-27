package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/uniclipboard/unic/internal/nativeboard"
	"github.com/uniclipboard/unic/internal/servicelaunch/macagent"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

func init() {
	// An init-time lock keeps main on the process's initial OS thread.
	runtime.LockOSThread()
	runDaemonPlatform = runDarwinDaemon
	acceptLaunchAgent = func() (*os.File, func(), error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		agent, err := macagent.Accept(ctx)
		if err != nil {
			return nil, nil, err
		}
		return agent.Owner, agent.Close, nil
	}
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
		app := backgroundApplication()

		close(prepared)
		if app == 0 {
			return <-stopped
		}
		return serveAppEvents(app, stopped)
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

// Background registration alone leaves the WindowServer event queue unattended.
func backgroundApplication() objc.ID {
	_, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		logDaemonStderr("macOS AppKit is unavailable")
		return 0
	}
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	app := objc.ID(objc.GetClass("NSApplication")).Send(objc.RegisterName("sharedApplication"))
	const activationPolicyProhibited int64 = 2
	if app == 0 || !objc.Send[bool](app, objc.RegisterName("setActivationPolicy:"), activationPolicyProhibited) {
		logDaemonStderr("macOS background activation policy is unavailable")
	}
	return app
}

// Dispatch events without NSApplication.run, which installs its own quit handler.
// Bound the idle wait so Go can finish shutdown even when no events arrive.
func serveAppEvents(app objc.ID, stopped <-chan error) error {
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	mode := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), "kCFRunLoopDefaultMode")
	next := objc.RegisterName("nextEventMatchingMask:untilDate:inMode:dequeue:")
	send := objc.RegisterName("sendEvent:")
	for {
		select {
		case err := <-stopped:
			return err
		default:
		}
		eventPool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
		until := objc.ID(objc.GetClass("NSDate")).Send(objc.RegisterName("dateWithTimeIntervalSinceNow:"), float64(1))
		if event := app.Send(next, ^uintptr(0), until, mode, true); event != 0 {
			app.Send(send, event)
		}
		eventPool.Send(objc.RegisterName("drain"))
	}
}
