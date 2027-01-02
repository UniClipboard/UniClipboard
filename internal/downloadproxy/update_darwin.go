//go:build darwin && !ios && (amd64 || arm64)

// Adapted from MyGo v1.0.0-beta.11 netproxy under the MIT license.
// Copyright (c) 2026 MyGo contributors. See LICENSE.netproxy.
// Keep the headless daemon independent of the GUI module and distinguish
// a system bypass from missing configuration for environment fallback.
package downloadproxy

import (
	"context"
	"net"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// macOS asks CFNetwork, as Safari does: CFNetworkCopyProxiesForURL applies
// the settings of System Settings > Network > Proxies to the URL, with
// their exceptions, and names the setup script (PAC file) to run when
// there is one, which CFNetworkExecuteProxyAutoConfigurationURL runs on
// this thread's run loop.

// pacTimeout bounds fetching and running a setup script.
const pacTimeout = 5 * time.Second

const (
	cfStringEncodingUTF8 = 0x08000100
	cfNumberSInt32Type   = 3
	cfRunLoopRunFinished = 1
)

// CFStreamClientContext.
type streamClientContext struct {
	_    int // version 0
	info uintptr
	_    [3]uintptr // nil retain, release and copyDescription callbacks
}

type cfAPI struct {
	release        func(cf uintptr)
	typeID         func(cf uintptr) uint
	equal          func(a, b uintptr) bool
	stringTypeID   func() uint
	numberTypeID   func() uint
	dictTypeID     func() uint
	stringCreate   func(alloc uintptr, s string, encoding uint32) uintptr
	stringLength   func(s uintptr) int
	stringMaxSize  func(length int, encoding uint32) int
	stringGet      func(s uintptr, buf *byte, size int, encoding uint32) bool
	numberGet      func(n uintptr, typ int, value *int32) bool
	urlCreate      func(alloc, s, base uintptr) uintptr
	arrayCount     func(a uintptr) int
	arrayAt        func(a uintptr, i int) uintptr
	dictGet        func(d, key uintptr) uintptr
	runLoopCurrent func() uintptr
	addSource      func(rl, source, mode uintptr)
	removeSource   func(rl, source, mode uintptr)
	invalidate     func(source uintptr)
	runInMode      func(mode uintptr, seconds float64, returnAfterSourceHandled bool) int32
	stop           func(rl uintptr)

	copySettings func() uintptr
	copyProxies  func(url, settings uintptr) uintptr
	runPACURL    func(script, url, callback uintptr, ctx *streamClientContext) uintptr
	runPACScript func(script, url, callback uintptr, ctx *streamClientContext) uintptr

	poolPush, poolPop uintptr

	keyType, keyHost, keyPort, keyPACURL, keyPACScript                  uintptr
	typeNone, typeHTTP, typeHTTPS, typeSOCKS, typePACURL, typePACScript uintptr

	// mode is the private run loop mode setup scripts run in, and
	// callback their completion callback, made once.
	mode, callback uintptr
}

var cf func() *cfAPI

func loadCF() *cfAPI {
	open := func(path string) uintptr {
		h, _ := purego.Dlopen(path, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		return h
	}
	core := open("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
	network := open("/System/Library/Frameworks/CFNetwork.framework/CFNetwork")
	objc := open("/usr/lib/libobjc.A.dylib")
	if core == 0 || network == 0 || objc == 0 {
		return nil
	}
	a := &cfAPI{}
	for _, f := range []struct {
		lib  uintptr
		fn   any
		name string
	}{
		{core, &a.release, "CFRelease"},
		{core, &a.typeID, "CFGetTypeID"},
		{core, &a.equal, "CFEqual"},
		{core, &a.stringTypeID, "CFStringGetTypeID"},
		{core, &a.numberTypeID, "CFNumberGetTypeID"},
		{core, &a.dictTypeID, "CFDictionaryGetTypeID"},
		{core, &a.stringCreate, "CFStringCreateWithCString"},
		{core, &a.stringLength, "CFStringGetLength"},
		{core, &a.stringMaxSize, "CFStringGetMaximumSizeForEncoding"},
		{core, &a.stringGet, "CFStringGetCString"},
		{core, &a.numberGet, "CFNumberGetValue"},
		{core, &a.urlCreate, "CFURLCreateWithString"},
		{core, &a.arrayCount, "CFArrayGetCount"},
		{core, &a.arrayAt, "CFArrayGetValueAtIndex"},
		{core, &a.dictGet, "CFDictionaryGetValue"},
		{core, &a.runLoopCurrent, "CFRunLoopGetCurrent"},
		{core, &a.addSource, "CFRunLoopAddSource"},
		{core, &a.removeSource, "CFRunLoopRemoveSource"},
		{core, &a.invalidate, "CFRunLoopSourceInvalidate"},
		{core, &a.runInMode, "CFRunLoopRunInMode"},
		{core, &a.stop, "CFRunLoopStop"},
		{network, &a.copySettings, "CFNetworkCopySystemProxySettings"},
		{network, &a.copyProxies, "CFNetworkCopyProxiesForURL"},
		{network, &a.runPACURL, "CFNetworkExecuteProxyAutoConfigurationURL"},
		{network, &a.runPACScript, "CFNetworkExecuteProxyAutoConfigurationScript"},
	} {
		p, err := purego.Dlsym(f.lib, f.name)
		if err != nil || p == 0 {
			return nil
		}
		purego.RegisterFunc(f.fn, p)
	}
	var err error
	if a.poolPush, err = purego.Dlsym(objc, "objc_autoreleasePoolPush"); err != nil {
		return nil
	}
	if a.poolPop, err = purego.Dlsym(objc, "objc_autoreleasePoolPop"); err != nil {
		return nil
	}
	for _, c := range []struct {
		v    *uintptr
		name string
	}{
		{&a.keyType, "kCFProxyTypeKey"},
		{&a.keyHost, "kCFProxyHostNameKey"},
		{&a.keyPort, "kCFProxyPortNumberKey"},
		{&a.keyPACURL, "kCFProxyAutoConfigurationURLKey"},
		{&a.keyPACScript, "kCFProxyAutoConfigurationJavaScriptKey"},
		{&a.typeNone, "kCFProxyTypeNone"},
		{&a.typeHTTP, "kCFProxyTypeHTTP"},
		{&a.typeHTTPS, "kCFProxyTypeHTTPS"},
		{&a.typeSOCKS, "kCFProxyTypeSOCKS"},
		{&a.typePACURL, "kCFProxyTypeAutoConfigurationURL"},
		{&a.typePACScript, "kCFProxyTypeAutoConfigurationJavaScript"},
	} {
		p, err := purego.Dlsym(network, c.name)
		if err != nil || p == 0 {
			return nil
		}
		*c.v = **(**uintptr)(unsafe.Pointer(&p)) // a CFStringRef constant
	}
	if a.mode = a.stringCreate(0, "app.uniclipboard.update.proxy", cfStringEncodingUTF8); a.mode == 0 {
		return nil
	}
	a.callback = purego.NewCallback(pacDone)
	return a
}

func init() {
	cf = sync.OnceValue(loadCF)
	updateResolver = systemRoutes
}

func systemRoutes(_ context.Context, target *url.URL) ([]string, error) {
	a := cf()
	if a == nil {
		return nil, nil
	}
	// The autorelease pool and the run loop belong to this thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool, _, _ := purego.SyscallN(a.poolPush)
	defer purego.SyscallN(a.poolPop, pool)

	s := a.stringCreate(0, target.String(), cfStringEncodingUTF8)
	if s == 0 {
		return nil, ErrLookup
	}
	u := a.urlCreate(0, s, 0)
	a.release(s)
	if u == 0 {
		return nil, ErrLookup
	}
	defer a.release(u)
	settings := a.copySettings()
	if settings == 0 {
		return nil, nil
	}
	defer a.release(settings)
	list := a.copyProxies(u, settings)
	if list == 0 {
		return nil, ErrLookup
	}
	defer a.release(list)
	routes, err := a.proxies(list, u)
	// CFNetwork also returns DIRECT when no proxy is configured.
	if len(routes) == 1 && routes[0] == "direct://" && !a.configured(settings, target.Scheme) {
		return nil, nil
	}
	return routes, err
}

// proxies converts CFNetwork's list of proxies, an array of dictionaries,
// to URLs, running the setup scripts it names for target; with target 0,
// as for the list a script returns, it skips them.
func (a *cfAPI) proxies(list, target uintptr) ([]string, error) {
	var failed error
	var out []string
	for i := range a.arrayCount(list) {
		d := a.arrayAt(list, i)
		if d == 0 || a.typeID(d) != a.dictTypeID() {
			continue
		}
		typ := a.dictGet(d, a.keyType)
		switch {
		case typ == 0:
		case a.equal(typ, a.typeNone):
			out = append(out, "direct://")
		case a.equal(typ, a.typeHTTP), a.equal(typ, a.typeHTTPS), a.equal(typ, a.typeSOCKS):
			// HTTPS destinations use an HTTP CONNECT proxy.
			scheme := "http"
			if a.equal(typ, a.typeSOCKS) {
				scheme = "socks5"
			}
			if route := a.server(scheme, d); route != "" {
				out = append(out, route)
			} else {
				failed = ErrLookup
			}
		case target != 0 && (a.equal(typ, a.typePACURL) || a.equal(typ, a.typePACScript)):
			inline := a.equal(typ, a.typePACScript)
			key := a.keyPACURL
			if inline {
				key = a.keyPACScript
			}
			routes, err := a.runPAC(a.dictGet(d, key), target, inline)
			if err != nil {
				failed = err
			}
			out = append(out, routes...)
		}
	}
	// A separate proxy or DIRECT entry remains authoritative after a PAC failure.
	if len(out) == 0 {
		return nil, failed
	}
	return out, nil
}

// server returns the proxy of dictionary d as scheme://host:port, or ""
// without a host.
func (a *cfAPI) server(scheme string, d uintptr) string {
	host := a.goString(a.dictGet(d, a.keyHost))
	if host == "" {
		return ""
	}
	var port int32
	if n := a.dictGet(d, a.keyPort); n != 0 && a.typeID(n) == a.numberTypeID() {
		a.numberGet(n, cfNumberSInt32Type, &port)
	}
	if port > 0 {
		return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(int(port)))
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host
}

func (a *cfAPI) goString(s uintptr) string {
	if s == 0 || a.typeID(s) != a.stringTypeID() {
		return ""
	}
	n := a.stringMaxSize(a.stringLength(s), cfStringEncodingUTF8) + 1
	buf := make([]byte, n)
	if !a.stringGet(s, &buf[0], n, cfStringEncodingUTF8) {
		return ""
	}
	for i, c := range buf {
		if c == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}

// Setup scripts' results, by the info of their callback's context.
var pacs struct {
	sync.Mutex
	next    uintptr
	results map[uintptr]*pacResult
}

type pacResult struct {
	done    bool
	err     error
	proxies []string
}

// runPAC runs the setup script at the URL script, or the script itself,
// for target. A failed script cannot authorize environment fallback.
func (a *cfAPI) runPAC(script, target uintptr, isScript bool) ([]string, error) {
	if script == 0 {
		return nil, ErrLookup
	}
	res := &pacResult{}
	pacs.Lock()
	if pacs.results == nil {
		pacs.results = map[uintptr]*pacResult{}
	}
	pacs.next++
	id := pacs.next
	pacs.results[id] = res
	pacs.Unlock()
	defer func() {
		pacs.Lock()
		delete(pacs.results, id)
		pacs.Unlock()
	}()

	ctx := &streamClientContext{info: id}
	var source uintptr // owned, though its name says neither Create nor Copy
	if isScript {
		source = a.runPACScript(script, target, a.callback, ctx)
	} else {
		source = a.runPACURL(script, target, a.callback, ctx)
	}
	if source == 0 {
		return nil, ErrLookup
	}
	rl := a.runLoopCurrent()
	a.addSource(rl, source, a.mode)
	deadline := time.Now().Add(pacTimeout)
	for {
		pacs.Lock()
		done := res.done
		pacs.Unlock()
		left := time.Until(deadline)
		if done || left <= 0 {
			break
		}
		if a.runInMode(a.mode, left.Seconds(), false) == cfRunLoopRunFinished {
			break
		}
	}
	// Cancels a script that is still running.
	a.invalidate(source)
	a.removeSource(rl, source, a.mode)
	a.release(source)
	runtime.KeepAlive(ctx)
	pacs.Lock()
	defer pacs.Unlock()
	if !res.done {
		return nil, ErrLookup
	}
	return res.proxies, res.err
}

// pacDone is the callback of setup scripts, on the run loop of the thread
// that runs them. It owns neither the list nor the error.
func pacDone(info, list, cfErr uintptr) {
	a := cf()
	var proxies []string
	err := ErrLookup
	if cfErr == 0 && list != 0 {
		proxies, err = a.proxies(list, 0)
	}
	pacs.Lock()
	if res := pacs.results[info]; res != nil {
		res.done, res.proxies, res.err = true, proxies, err
	}
	pacs.Unlock()
	a.stop(a.runLoopCurrent())
}

// Preserve explicit bypasses (including PAC DIRECT) even when the
// process has inherited a proxy environment.
func (a *cfAPI) configured(settings uintptr, scheme string) bool {
	for _, name := range []string{strings.ToUpper(scheme) + "Enable", "SOCKSEnable", "ProxyAutoConfigEnable", "ProxyAutoDiscoveryEnable"} {
		key := a.stringCreate(0, name, cfStringEncodingUTF8)
		if key == 0 {
			continue
		}
		value := a.dictGet(settings, key)
		a.release(key)
		var enabled int32
		if value != 0 && a.typeID(value) == a.numberTypeID() && a.numberGet(value, cfNumberSInt32Type, &enabled) && enabled != 0 {
			return true
		}
	}
	return false
}
