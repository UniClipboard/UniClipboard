// Package derpurl validates the optional relay map without starting a transport.
package derpurl

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
)

// ValidateDERPMapURL validates an optional DERP map URL override.
// Empty input returns ("", nil). Plain http:// is restricted to loopback and
// RFC1918/private network addresses.
func ValidateDERPMapURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("invalid derp_map_url")
	}
	switch u.Scheme {
	case "https":
		return raw, nil
	case "http":
		host := u.Hostname()
		if strings.EqualFold(host, "localhost") {
			return raw, nil
		}
		ip, err := netip.ParseAddr(host)
		if err != nil || (!ip.IsLoopback() && !ip.IsPrivate()) {
			return "", errors.New("derp_map_url http:// URL must target a loopback or private IP")
		}
		return raw, nil
	default:
		return "", errors.New("derp_map_url must use https:// or private http://")
	}
}
