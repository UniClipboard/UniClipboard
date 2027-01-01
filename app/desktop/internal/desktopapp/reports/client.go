// Package reports adapts Desktop profile and proxy settings to the shared client.
package reports

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"

	"github.com/uniclipboard/unic/internal/downloadproxy"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/logarchive"
	"github.com/uniclipboard/unic/internal/releaseinfo"
	"github.com/uniclipboard/unic/internal/supportreports"
)

type proxySettings struct {
	profile string
	lookup  chan struct{}
}

func New(profile string, transport http.RoundTripper) *supportreports.Client {
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	open := proxySettings{profile, make(chan struct{}, 1)}.open
	if transport != nil {
		open = func() (http.RoundTripper, func(), error) { return transport, func() {}, nil }
	}
	app := supportreports.App{Platform: platform, Version: releaseinfo.Version, Build: releaseinfo.BuildNumber}
	return supportreports.New(logarchive.Profile(profile).ReadSegments, profile, app, open)
}

// Read the saved profile for every request, including after a startup
// failure when unicd is unavailable. Never assume auto on a read error.
func (p proxySettings) open() (http.RoundTripper, func(), error) {
	raw, err := os.ReadFile(filepath.Join(p.profile, "config.toml"))
	if err != nil {
		return nil, nil, err
	}
	cfg, err := config.Parse(raw)
	if err != nil {
		return nil, nil, err
	}
	value := cfg.Desktop.DownloadProxy
	transport, closeIdle, err := downloadproxy.Open(value)
	if err != nil || (value != "" && value != downloadproxy.Automatic) {
		return transport, closeIdle, err
	}
	tr, ok := transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		return transport, closeIdle, nil
	}
	if tr == http.DefaultTransport {
		tr = tr.Clone()
		closeIdle = tr.CloseIdleConnections
	}
	selectProxy := tr.Proxy
	tr.Proxy = func(req *http.Request) (*url.URL, error) {
		return lookupProxy(req, selectProxy, p.lookup)
	}
	return tr, closeIdle, nil
}

// WinHTTP PAC discovery is synchronous. Allow at most one outstanding
// lookup per client, and never give it a report body or an owner key.
func lookupProxy(req *http.Request, resolve func(*http.Request) (*url.URL, error), slot chan struct{}) (*url.URL, error) {
	ctx := req.Context()
	select {
	case slot <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-slot
			return nil, err
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	origin := &http.Request{URL: &url.URL{Scheme: req.URL.Scheme, Host: req.URL.Host}}
	type result struct {
		proxy *url.URL
		err   error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-slot }()
		proxy, err := resolve(origin)
		done <- result{proxy, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-done:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return r.proxy, r.err
	}
}
