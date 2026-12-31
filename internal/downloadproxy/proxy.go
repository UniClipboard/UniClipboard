// Package downloadproxy routes plugin downloads, Desktop updates and support reports.
package downloadproxy

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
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

// The Windows implementation replaces the selector at startup. Other
// platforms retain the standard environment behavior in automatic mode.
var automatic func(*http.Request) (*url.URL, error)

// Open selects the transport for one operation or support report request.
// Its owner closes idle connections after the operation, including retries.
func Open(value string) (http.RoundTripper, func(), error) {
	selectProxy := automatic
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
