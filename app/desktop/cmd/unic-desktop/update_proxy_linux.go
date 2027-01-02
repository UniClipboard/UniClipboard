//go:build linux && !android && (amd64 || arm64)

// Adapted from MyGo v1.0.0-beta.11 netproxy under the MIT license.
// Copyright (c) 2026 MyGo contributors. See internal/downloadproxy/LICENSE.netproxy.
// Keep the headless daemon independent of the GUI module and distinguish
// a system bypass from missing configuration for environment fallback.
package main

import (
	"context"
	"net/url"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/uniclipboard/unic/internal/downloadproxy"
)

// Linux asks GIO's default proxy resolver, as WebKitGTK does: GNOME's
// settings, KDE's and PAC files through libproxy, the desktop portal in a
// sandbox. Without GIO, use the HTTP environment.

type gioAPI struct {
	cancelNew    func() uintptr
	cancel       func(uintptr)
	settingsNew  func(string) uintptr
	settingsEnum func(uintptr, string) int32
	unref        func(uintptr)
	resolver     func() uintptr
	typeName     func(uintptr) string
	lookup       func(resolver uintptr, uri string, cancellable uintptr, err *uintptr) uintptr
	strfreev     func(v uintptr)
	errorFree    func(err uintptr)
}

var gio = sync.OnceValue(loadGIO)

func loadGIO() *gioAPI {
	lib, err := purego.Dlopen("libgio-2.0.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil
	}
	g := &gioAPI{}
	// GLib's functions are found through GIO, which links it.
	if !bind(lib, &g.cancelNew, "g_cancellable_new") ||
		!bind(lib, &g.cancel, "g_cancellable_cancel") ||
		!bind(lib, &g.settingsNew, "g_settings_new") ||
		!bind(lib, &g.settingsEnum, "g_settings_get_enum") ||
		!bind(lib, &g.unref, "g_object_unref") ||
		!bind(lib, &g.typeName, "g_type_name_from_instance") || !bind(lib, &g.resolver, "g_proxy_resolver_get_default") ||
		!bind(lib, &g.lookup, "g_proxy_resolver_lookup") ||
		!bind(lib, &g.strfreev, "g_strfreev") ||
		!bind(lib, &g.errorFree, "g_error_free") {
		return nil
	}
	return g
}

func bind(lib uintptr, fn any, name string) bool {
	p, err := purego.Dlsym(lib, name)
	if err != nil || p == 0 {
		return false
	}
	purego.RegisterFunc(fn, p)
	return true
}

func init() { downloadproxy.RegisterUpdateResolver(systemRoutes) }

func systemRoutes(ctx context.Context, target *url.URL) ([]string, error) {
	g := gio()
	if g == nil {
		return nil, nil
	}
	r := g.resolver() // not owned
	if r == 0 || !g.configured(r) {
		return nil, nil
	}
	return g.routes(ctx, r, target.String())
}

func (g *gioAPI) routes(ctx context.Context, r uintptr, origin string) ([]string, error) {
	c := g.cancelNew()
	defer g.unref(c)
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { g.cancel(c); close(stopped) })
	var gerr uintptr
	list := g.lookup(r, origin, c, &gerr)
	// Keep the native reference alive until a racing cancellation returns.
	if !stop() {
		<-stopped
	}
	if list == 0 {
		if gerr != 0 {
			g.errorFree(gerr)
			return nil, downloadproxy.ErrLookup
		}
		return nil, nil
	}
	defer g.strfreev(list)
	var proxies []string
	for p := *(*unsafe.Pointer)(unsafe.Pointer(&list)); *(*uintptr)(p) != 0; p = unsafe.Add(p, unsafe.Sizeof(uintptr(0))) {
		proxies = append(proxies, cString(*(*unsafe.Pointer)(p)))
	}
	return proxies, nil
}

func cString(p unsafe.Pointer) string {
	n := 0
	for *(*byte)(unsafe.Add(p, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(p), n))
}

// GNOME uses DIRECT for both an unset proxy and explicit bypasses. Only
// read its schema when the active resolver has already loaded that schema.
func (g *gioAPI) configured(r uintptr) bool {
	switch g.typeName(r) {
	case "GDummyProxyResolver":
		return false
	case "GProxyResolverGnome":
		settings := g.settingsNew("org.gnome.system.proxy")
		defer g.unref(settings)
		const modeNone = 0
		return g.settingsEnum(settings, "mode") != modeNone
	default:
		return true
	}
}
