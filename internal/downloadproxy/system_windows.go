package downloadproxy

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winHTTP      = windows.NewLazySystemDLL("winhttp.dll")
	userConfig   = winHTTP.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	openSession  = winHTTP.NewProc("WinHttpOpen")
	closeSession = winHTTP.NewProc("WinHttpCloseHandle")
	resolveProxy = winHTTP.NewProc("WinHttpGetProxyForUrl")
	globalFree   = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
)

func init() { automatic = systemProxy }

// WinHTTP owns discovery for the current user's active connection. Only
// automatic proxy selection uses these calls. Never change the system settings.
func systemProxy(r *http.Request) (*url.URL, error) {
	host := strings.ToLower(r.URL.Hostname())
	if host == "localhost" || net.ParseIP(host).IsLoopback() {
		return nil, nil
	}
	var cfg struct { // WINHTTP_CURRENT_USER_IE_PROXY_CONFIG
		detect                 uint32
		script, server, bypass *uint16
	}
	ok, _, err := userConfig.Call(uintptr(unsafe.Pointer(&cfg)))
	if ok == 0 {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return http.ProxyFromEnvironment(r)
		}
		return nil, errInvalid
	}
	defer release(cfg.script, cfg.server, cfg.bypass)
	if cfg.script != nil || cfg.detect != 0 && cfg.server == nil {
		proxy, found, err := discover(r, cfg.script)
		if found || err != nil {
			return proxy, err
		}
	}
	if cfg.server == nil {
		return http.ProxyFromEnvironment(r)
	}
	return selectSystemProxy(r.URL, windows.UTF16PtrToString(cfg.server), windows.UTF16PtrToString(cfg.bypass))
}

func release(fields ...*uint16) {
	for _, field := range fields {
		if field != nil {
			_, _, _ = globalFree.Call(uintptr(unsafe.Pointer(field)))
		}
	}
}

// Use the destination origin only. Signed URL parameters must not be
// exposed to PAC scripts. Do not send default credentials to the proxy.
func discover(r *http.Request, script *uint16) (*url.URL, bool, error) {
	const (
		noProxy     = 1
		detect      = 1
		configURL   = 2
		dhcpAndDNS  = 3
		notDetected = windows.Errno(12180)
	)
	session, _, _ := openSession.Call(0, noProxy, 0, 0, 0)
	if session == 0 {
		return nil, false, errInvalid
	}
	defer func() { _, _, _ = closeSession.Call(session) }()
	var opts struct { // WINHTTP_AUTOPROXY_OPTIONS
		flags, methods     uint32
		script             *uint16
		reserved           uintptr
		padding, autoLogon uint32
	}
	if script != nil {
		opts.flags, opts.script = configURL, script
	} else {
		opts.flags, opts.methods = detect, dhcpAndDNS
	}
	var info struct { // WINHTTP_PROXY_INFO
		access         uint32
		server, bypass *uint16
	}
	target, err := windows.UTF16PtrFromString(r.URL.Scheme + "://" + r.URL.Host + "/")
	if err != nil {
		return nil, false, errInvalid
	}
	ok, _, callErr := resolveProxy.Call(session, uintptr(unsafe.Pointer(target)), uintptr(unsafe.Pointer(&opts)), uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		if script == nil && errors.Is(callErr, notDetected) {
			return nil, false, nil
		}
		return nil, false, errInvalid
	}
	defer release(info.server, info.bypass)
	if info.access == noProxy {
		return nil, true, nil
	}
	if info.server == nil {
		return nil, false, errInvalid
	}
	u, err := selectSystemProxy(r.URL, windows.UTF16PtrToString(info.server), windows.UTF16PtrToString(info.bypass))
	return u, true, err
}

func selectSystemProxy(target *url.URL, servers, bypass string) (*url.URL, error) {
	host := strings.ToLower(target.Hostname())
	for rule := range strings.FieldsSeq(strings.ReplaceAll(strings.ToLower(bypass), ";", " ")) {
		if rule == "<local>" && !strings.ContainsAny(host, ".:") {
			return nil, nil
		}
		if match, _ := path.Match(rule, host); match {
			return nil, nil
		}
	}
	for entry := range strings.FieldsSeq(strings.ReplaceAll(servers, ";", " ")) {
		scheme, server, byScheme := strings.Cut(entry, "=")
		if byScheme && !strings.EqualFold(scheme, target.Scheme) {
			continue
		}
		if !byScheme {
			server = entry
		}
		if !strings.Contains(server, "://") {
			server = "http://" + server
		}
		return endpoint(server)
	}
	return nil, nil
}
