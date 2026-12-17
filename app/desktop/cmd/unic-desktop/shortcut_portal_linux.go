package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ebitengine/purego"

	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
)

const linuxDesktopAppID = "app.uniclipboard.Unic"

func resolvePortalDesktopAppID(getenv func(string) string) string {
	id := linuxDesktopAppID
	for _, variable := range []string{"GIO_LAUNCHED_DESKTOP_FILE", "BAMF_DESKTOP_FILE_HINT"} {
		if name, ok := strings.CutSuffix(filepath.Base(getenv(variable)), ".desktop"); ok && name != "" {
			id = name
			break
		}
	}
	return id
}

func alignPortalDesktopEntryEnv(id string, getenv func(string) string, setenv func(string, string) error) {
	if id == "" || getenv("GIO_LAUNCHED_DESKTOP_FILE") != "" || getenv("BAMF_DESKTOP_FILE_HINT") != "" {
		return
	}
	_ = setenv("GIO_LAUNCHED_DESKTOP_FILE", id+".desktop")
}

// GTK reads portal settings during initialization. Register on GIO's shared
// session connection first, and hold it alive until the tray exits so GTK and
// MyGo use the same D-Bus identity. Sandboxed apps get their ID from the portal.
func prepareShortcutPortal() (bool, func()) {
	if os.Getenv("WAYLAND_DISPLAY") == "" && !strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") {
		return false, nil
	}
	lib, err := purego.Dlopen("libgio-2.0.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return false, nil
	}
	var (
		getBus       func(int32, uintptr, uintptr) uintptr
		unrefObject  func(uintptr)
		parseVariant func(uintptr, string, uintptr, uintptr, uintptr) uintptr
		unrefVariant func(uintptr)
		call         func(uintptr, string, string, string, string, uintptr, uintptr, uint32, int32, uintptr, uintptr) uintptr
	)
	for _, symbol := range []struct {
		name string
		fn   any
	}{
		{"g_bus_get_sync", &getBus},
		{"g_object_unref", &unrefObject},
		{"g_variant_parse", &parseVariant},
		{"g_variant_unref", &unrefVariant},
		{"g_dbus_connection_call_sync", &call},
	} {
		address, err := purego.Dlsym(lib, symbol.name)
		if err != nil {
			_ = purego.Dlclose(lib)
			return false, nil
		}
		purego.RegisterFunc(symbol.fn, address)
	}
	const sessionBus = 2
	bus := getBus(sessionBus, 0, 0)
	if bus == 0 {
		_ = purego.Dlclose(lib)
		return false, nil
	}
	release := func() {
		unrefObject(bus)
		_ = purego.Dlclose(lib)
	}
	callPortal := func(iface, method, arguments string) bool {
		params := parseVariant(0, arguments, 0, 0, 0)
		if params == 0 {
			return false
		}
		defer unrefVariant(params)
		const timeoutMilliseconds = 1500
		result := call(bus, "org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop",
			iface, method, params, 0, 0, timeoutMilliseconds, 0, 0)
		if result == 0 {
			return false
		}
		unrefVariant(result)
		return true
	}
	if os.Getenv("SNAP_NAME") == "" && os.Getenv("FLATPAK_ID") == "" {
		id := resolvePortalDesktopAppID(os.Getenv)
		alignPortalDesktopEntryEnv(id, os.Getenv, os.Setenv)
		callPortal("org.freedesktop.host.portal.Registry", "Register", "("+strconv.Quote(id)+", @a{sv} {})")
	}
	available := callPortal("org.freedesktop.DBus.Properties", "Get", `('org.freedesktop.portal.GlobalShortcuts', 'version')`)
	return available, release
}

func waylandDisplay() bool { return windowchrome.DetectDisplay("linux") == windowchrome.DisplayWayland }
