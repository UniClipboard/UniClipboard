// Package downloadproxy routes plugin downloads, Desktop updates and support reports.
package downloadproxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Automatic = "auto"

var errInvalid = errors.New("invalid network proxy")

// Validate rejects credentials and URL components that are not an endpoint.
// Never include the supplied value in errors.
func Validate(value string) error {
	if value == "" || value == Automatic {
		return nil
	}
	_, err := endpoint(value)
	return err
}

func endpoint(value string) (*url.URL, error) {
	if len(value) > 512 || strings.ContainsAny(value, "?#%\\ \t\r\n") {
		return nil, errInvalid
	}
	u, err := url.Parse(value)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "http" && u.Scheme != "socks5") {
		return nil, errInvalid
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 {
		return nil, errInvalid
	}
	u.Path = ""
	return u, nil
}

// Windows uses WinHTTP for both marketplace and update traffic.
var automatic func(*http.Request) (*url.URL, error)

// Open selects the transport for one operation or support report request.
// Its owner closes idle connections after the operation, including retries.
func Open(value string) (http.RoundTripper, func(), error) {
	return open(value, automatic)
}

// OpenUpdate keeps desktop system discovery separate from marketplace routing.
func OpenUpdate(value string) (http.RoundTripper, func(), error) {
	resolve := updateResolver
	if resolve == nil || (value != "" && value != Automatic) {
		return Open(value)
	}
	ctx, cancel := context.WithCancel(context.Background())
	lookup := sharedRoutes(ctx, resolve)
	tr, closeIdle, err := open(value, func(req *http.Request) (*url.URL, error) {
		return updateProxy(req, lookup, http.ProxyFromEnvironment)
	})
	if err != nil {
		cancel()
		return nil, nil, err
	}
	return tr, func() { cancel(); closeIdle() }, nil
}

// ErrLookup reports resolver failure without exposing a destination or credentials.
var ErrLookup = errors.New("system proxy lookup failed")

var updateResolver routeLookup

// An empty successful result permits environment fallback. A failed lookup never does.
type routeLookup func(context.Context, *url.URL) ([]string, error)

// A probe may expire while another request still needs the same origin.
// The operation owns discovery, each request owns only its wait.
func sharedRoutes(owner context.Context, resolve routeLookup) routeLookup {
	type flight struct {
		done   chan struct{}
		routes []string
		err    error
	}
	var cache sync.Map
	return func(waiter context.Context, origin *url.URL) ([]string, error) {
		if err := waiter.Err(); err != nil {
			return nil, err
		}
		if err := owner.Err(); err != nil {
			return nil, err
		}
		entry, loaded := cache.LoadOrStore(*origin, &flight{done: make(chan struct{})})
		f := entry.(*flight)
		if !loaded {
			ctx, cancel := context.WithTimeout(owner, 5*time.Second)
			// Publish once, even if a native resolver returns after its deadline.
			var once sync.Once
			finish := func(routes []string, err error) {
				once.Do(func() {
					if cause := ctx.Err(); cause != nil {
						err = cause
					}
					f.err = err
					if f.err != nil {
						cache.Delete(*origin)
					} else {
						f.routes = routes
					}
					close(f.done)
				})
			}
			stop := context.AfterFunc(ctx, func() { finish(nil, ctx.Err()) })
			go func() {
				defer cancel()
				defer stop()
				finish(resolve(ctx, origin))
			}()
		}
		select {
		case <-waiter.Done():
			return nil, waiter.Err()
		case <-f.done:
			return f.routes, f.err
		}
	}
}

func updateProxy(req *http.Request, resolve routeLookup, fallback func(*http.Request) (*url.URL, error)) (*url.URL, error) {
	host := strings.ToLower(strings.TrimSuffix(req.URL.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || net.ParseIP(host).IsLoopback() {
		return nil, nil
	}
	// Only the origin may reach proxy auto-configuration scripts.
	routes, err := resolve(req.Context(), &url.URL{Scheme: req.URL.Scheme, Host: req.URL.Host, Path: "/"})
	if err != nil {
		return nil, err
	}
	if len(routes) == 0 {
		return fallback(req)
	}
	for _, route := range routes {
		if route == "direct://" {
			return nil, nil
		}
		u, err := url.Parse(route)
		if err != nil || u.Hostname() == "" {
			continue
		}
		switch u.Scheme {
		case "socks":
			u.Scheme = "socks5"
		case "http", "https", "socks5", "socks5h":
		default:
			continue
		}
		return &url.URL{Scheme: u.Scheme, Host: u.Host, User: u.User}, nil
	}
	return nil, errInvalid
}

func open(value string, selectProxy func(*http.Request) (*url.URL, error)) (http.RoundTripper, func(), error) {
	if value != "" && value != Automatic {
		u, err := endpoint(value)
		if err != nil {
			return nil, nil, err
		}
		selectProxy = http.ProxyURL(u)
	}
	base, ok := http.DefaultTransport.(*http.Transport)
	if selectProxy == nil || (!ok && (value == "" || value == Automatic)) {
		return http.DefaultTransport, func() {}, nil
	}
	if !ok {
		return nil, nil, errInvalid
	}
	tr := base.Clone()
	tr.Proxy = selectProxy
	return tr, tr.CloseIdleConnections, nil
}
