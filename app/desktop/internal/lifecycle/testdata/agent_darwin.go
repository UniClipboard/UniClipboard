// Only linked into the signed macOS test owner. Cleanup must run inside
// the very same bundle that registered the disposable user agent.
package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

func init() {
	if len(os.Args) != 2 || os.Args[1] != "--unregister-lab" {
		return
	}
	runtime.LockOSThread()
	if _, err := purego.Dlopen("/System/Library/Frameworks/ServiceManagement.framework/ServiceManagement", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		panic(err)
	}
	sel := objc.RegisterName
	app := objc.ID(objc.GetClass("NSBundle")).Send(sel("mainBundle"))
	id := objc.Send[string](app.Send(sel("bundleIdentifier")), sel("UTF8String"))
	if !strings.HasPrefix(id, "app.uniclipboard.desktop.lab.") {
		panic("expected disposable application")
	}
	plist := objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), id+".unicd.plist")
	svc := objc.ID(objc.GetClass("SMAppService")).Send(sel("agentServiceWithPlistName:"), plist)
	if svc == 0 {
		panic("missing agent")
	}
	status := svc.Send(sel("status"))
	if status == 1 || status == 2 {
		var cause objc.ID
		if !objc.Send[bool](svc, sel("unregisterAndReturnError:"), &cause) {
			panic("unregister failed")
		}
	}
	fmt.Println("unregistered")
	os.Exit(0)
}
