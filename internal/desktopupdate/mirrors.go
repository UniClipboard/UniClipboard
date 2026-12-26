package desktopupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Resolve at download time, including for cached update selections. No
// mirror service failure can suppress the release-signed official sources.
func (s downloadSources) resolve(ctx context.Context, client *http.Client, base, version string, build int, a Artifact) []string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var challenge [16]byte
	rand.Read(challenge[:])
	nonce := hex.EncodeToString(challenge[:])
	number := strconv.Itoa(build)
	query := url.Values{
		"version": {version}, "buildNumber": {number}, "platform": {a.Platform},
		"sha256": {a.SHA256}, "nonce": {nonce},
	}
	address := strings.TrimRight(base, "/") + "/v1/desktop/mirrors.json?" + query.Encode()
	signed, err := readSigned(ctx, client, address, 32<<10)
	if err != nil || !ed25519.Verify(s.mirrorKey, append([]byte("UniClipboard Desktop mirrors v1\x00"), signed.Payload...), signed.Signature) {
		return s.fallbacks
	}
	var list struct {
		Product, Version, BuildNumber, Platform, SHA256, Nonce string
		IssuedAt, ExpiresAt                                    int64
		URLs                                                   []string
	}
	now := time.Now().Unix()
	if json.Unmarshal(signed.Payload, &list) != nil || list.Product != "desktop" || list.Version != version ||
		list.BuildNumber != number || list.Platform != a.Platform || list.SHA256 != a.SHA256 || list.Nonce != nonce ||
		list.IssuedAt > now+30 || list.ExpiresAt <= now || list.ExpiresAt <= list.IssuedAt ||
		list.IssuedAt < list.ExpiresAt-300 || len(list.URLs) > 4 {
		return s.fallbacks
	}
	for i, u := range list.URLs {
		if len(u) > 4096 || !allowedURL(u) || strings.ContainsAny(u, "?#") || slices.Contains(list.URLs[:i], u) ||
			slices.Contains(s.fallbacks, u) || (strings.HasPrefix(base, "https://") && !strings.HasPrefix(u, "https://")) {
			return s.fallbacks
		}
	}
	return append(list.URLs, s.fallbacks...)
}
