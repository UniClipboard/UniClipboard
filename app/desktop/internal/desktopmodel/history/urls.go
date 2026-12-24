package history

import (
	"net/netip"
	"net/url"
	"strings"
)

const MaxActionQRURLBytes = 1024

// HTTPURL returns a trimmed single-line http(s) URL, or "" if raw is not one.
func HTTPURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\r\n\t ") {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return s
}

// QRScannableURL returns a trimmed http(s) URL suitable for a phone-scannable
// QR code, or "" when raw is not a valid non-loopback URL within length bounds.
func QRScannableURL(raw string) string {
	target := HTTPURL(raw)
	if target == "" || len(target) > MaxActionQRURLBytes {
		return ""
	}
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ""
	}
	if addr, err := netip.ParseAddr(host); err == nil && (addr.IsLoopback() || addr.IsUnspecified()) {
		return ""
	}
	return target
}
