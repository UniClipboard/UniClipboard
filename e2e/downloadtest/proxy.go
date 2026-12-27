// Package downloadtest provides an isolated HTTP proxy and a reachable bypass detector.
package downloadtest

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Proxy serves only the supplied fixture. It never forwards to external hosts.
type Proxy struct {
	URL, Origin                string
	Requests, Rejected, Bypass atomic.Int32
	Refuse                     atomic.Bool
}

func Start(t *testing.T, fixture http.Handler) *Proxy {
	t.Helper()
	t.Setenv("NO_PROXY", "*")
	p := new(Proxy)
	decoy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.Bypass.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(decoy.Close)
	p.Origin = decoy.URL
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A 502 at the mirror allows one GitHub attempt. Reject CONNECT
		// with 407 so a tunnel can never reach a public endpoint.
		if r.Method == http.MethodConnect {
			p.Rejected.Add(1)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if p.Refuse.Load() {
			p.Rejected.Add(1)
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if !r.URL.IsAbs() || "http://"+r.Host != decoy.URL {
			t.Error("unexpected proxy request")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		p.Requests.Add(1)
		fixture.ServeHTTP(w, r)
	}))
	p.URL = server.URL
	t.Cleanup(func() {
		server.Close()
		t.Logf("download proxy accepted=%d rejected=%d bypass=%d", p.Requests.Load(), p.Rejected.Load(), p.Bypass.Load())
		if p.Requests.Load() == 0 || p.Bypass.Load() != 0 {
			t.Error("download route was not confined to proxy")
		}
	})
	return p
}
