//go:build darwin && !ios && (amd64 || arm64)

// Adapted from MyGo netproxy. See LICENSE.netproxy.
package downloadproxy

import (
	"net/url"
	"runtime"
	"slices"
	"testing"
)

// TestSystemDarwin asks CFNetwork for the proxy of a URL: whatever the
// machine's settings, the answer is a proxy Go can use or none.
func TestSystemDarwin(t *testing.T) {
	if cf() == nil {
		t.Fatal("CFNetwork did not load")
	}
	_, _ = systemRoutes(t.Context(), &url.URL{Scheme: "https", Host: "example.com", Path: "/"})
}

// TestPACScript runs a setup script on this thread's run loop and reads
// the proxies it chose.
func TestPACScript(t *testing.T) {
	a := cf()
	if a == nil {
		t.Fatal("CFNetwork did not load")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	script := a.stringCreate(0, `function FindProxyForURL(url, host) { return "PROXY p.example:8080; SOCKS s.example:1080; DIRECT"; }`, cfStringEncodingUTF8)
	defer a.release(script)
	s := a.stringCreate(0, "https://example.com/", cfStringEncodingUTF8)
	defer a.release(s)
	target := a.urlCreate(0, s, 0)
	defer a.release(target)
	got, err := a.runPAC(script, target, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"http://p.example:8080", "socks5://s.example:1080", "direct://"}
	if !slices.Equal(got, want) {
		t.Errorf("runPAC = %q, want %q", got, want)
	}
}

func TestFailedPACDoesNotSelectEnvironment(t *testing.T) {
	a := cf()
	if a == nil {
		t.Fatal("CFNetwork did not load")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	script := a.stringCreate(0, `function FindProxyForURL(url,host){ throw new Error("failed"); }`, cfStringEncodingUTF8)
	defer a.release(script)
	s := a.stringCreate(0, "https://example.org/", cfStringEncodingUTF8)
	defer a.release(s)
	target := a.urlCreate(0, s, 0)
	defer a.release(target)
	routes, err := a.runPAC(script, target, true)
	checkFailedDiscovery(t, routes, err)
}

func TestPACFailurePreservesSeparateDirectEntry(t *testing.T) {
	// The first dictionary names a missing PAC script. The second is DIRECT.
	a := cfAPI{
		typePACScript: 1, typeNone: 2, keyType: 3,
		arrayCount: func(list uintptr) int { return int(list) },
		arrayAt:    func(_ uintptr, i int) uintptr { return uintptr(i + 1) },
		typeID:     func(uintptr) uint { return 1 },
		dictTypeID: func() uint { return 1 },
		dictGet: func(d, key uintptr) uintptr {
			if key == 3 {
				return d
			}
			return 0
		},
		equal: func(a, b uintptr) bool { return a == b },
	}
	routes, err := a.proxies(1, 1)
	checkFailedDiscovery(t, routes, err)
	routes, err = a.proxies(2, 1)
	if err != nil || !slices.Equal(routes, []string{"direct://"}) {
		t.Fatal("lost explicit DIRECT after a failed PAC")
	}
}
