package desktopupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
)

type selectionManifest struct {
	Deltas     []deltaOffer   `json:"deltas,omitempty"`
	Signed     signedManifest `json:"signedManifest"`
	Notes      string         `json:"notes"`
	Version    string         `json:"version"`
	URL        string         `json:"url"`
	Size       int64          `json:"size"`
	SHA256     string         `json:"sha256"`
	Signature  string         `json:"signature"`
	Signature2 string         `json:"signature2"`
}

type signedManifest struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

type downloadSources struct {
	signature2 string
	mirrorKey  ed25519.PublicKey
	fallbacks  []string
	delta      *signedDelta
}

// A delta inherits its target platform and build from the signed archive record.
type signedDelta struct {
	Signature2 string        `json:"signature2"`
	Identity   deltaIdentity `json:"identity"`
	Artifact
	From      string   `json:"from"`
	Fallbacks []string `json:"fallbackUrls"`
}

func validSourceURL(primary, address string) bool {
	return allowedURL(address) && (!strings.HasPrefix(primary, "https://") || strings.HasPrefix(address, "https://"))
}

func validFallbacks(primary string, urls []string) bool {
	if len(urls) < 1 || len(urls) > 2 {
		return false
	}
	for i, u := range urls {
		if !validSourceURL(primary, u) || slices.Contains(urls[:i], u) {
			return false
		}
	}
	return true
}

// mygo verifies the signed statement against the downloaded file at installation.
func validFileSignature(encoded string) bool {
	sig, err := base64.StdEncoding.DecodeString(encoded)
	return err == nil && len(sig) == ed25519.SignatureSize
}

func (d signedDelta) valid(pub ed25519.PublicKey, full Artifact) bool {
	digest, err := hex.DecodeString(d.SHA256)
	if err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != d.SHA256 {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(d.Signature)
	return err == nil && ed25519.Verify(pub, digest, sig) && validFileSignature(d.Signature2) &&
		d.Platform == "" && !d.Updater && d.Format == "mygo.delta" && d.Size > 0 && d.Size < full.Size &&
		d.DownloadURL != full.DownloadURL && validSourceURL(full.DownloadURL, d.DownloadURL) &&
		validFallbacks(d.DownloadURL, d.Fallbacks)
}

var errManifest = errors.New("invalid signed Desktop update manifest")

func readSigned(ctx context.Context, client *http.Client, address string, limit int64) (signedManifest, error) {
	body, err := get(ctx, client, address)
	if err != nil {
		return signedManifest{}, err
	}
	defer func() { _ = body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	var signed signedManifest
	if err != nil || int64(len(raw)) > limit || json.Unmarshal(raw, &signed) != nil {
		return signedManifest{}, errManifest
	}
	return signed, nil
}

// Both unicd and Desktop validate the release authority and the independent
// mirror authority before accepting a selection from the channel or local IPC.
func (m signedManifest) sources(key, version, current string, expected Artifact) (downloadSources, error) {
	pub, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(pub) != ed25519.PublicKeySize || len(m.Payload) > 65536 ||
		!ed25519.Verify(pub, append([]byte("UniClipboard Desktop update v1\x00"), m.Payload...), m.Signature) {
		return downloadSources{}, errManifest
	}
	var data struct {
		Product, Version, BuildNumber string
		MirrorPublicKey               ed25519.PublicKey `json:"mirrorPublicKey"`
		Artifacts                     []struct {
			Artifact
			Signature2 string        `json:"signature2"`
			Fallbacks  []string      `json:"fallbackUrls"`
			Deltas     []signedDelta `json:"deltas"`
		}
	}
	if json.Unmarshal(m.Payload, &data) != nil || data.Product != "desktop" || data.Version+"-build."+data.BuildNumber != version ||
		len(data.MirrorPublicKey) != ed25519.PublicKeySize || bytes.Equal(pub, data.MirrorPublicKey) {
		return downloadSources{}, errManifest
	}
	var urls []string
	var signature2 string
	var delta *signedDelta
	installed, valid := ParseNumberedVersion(current)
	next, numbered := ParseNumberedVersion(version)
	// An older channel may still point at an immutable pre-beta.19 manifest.
	// Match mygo's no-update check without admitting an unsigned upgrade.
	noUpdate := valid && numbered && slices.Compare(installed[:], next[:]) >= 0
	for _, a := range data.Artifacts {
		if a.Platform != expected.Platform || !a.Updater {
			continue
		}
		if urls != nil || a.Artifact != expected || !validFallbacks(a.DownloadURL, a.Fallbacks) ||
			(!noUpdate && !validFileSignature(a.Signature2)) {
			return downloadSources{}, errManifest
		}
		for _, d := range a.Deltas {
			if d.From != current {
				continue
			}
			if !valid || !numbered || noUpdate || delta != nil || !d.valid(pub, expected) {
				return downloadSources{}, errManifest
			}
			d.Platform = expected.Platform
			delta = &d
		}
		urls = a.Fallbacks
		signature2 = a.Signature2
	}
	if urls == nil {
		return downloadSources{}, errManifest
	}
	return downloadSources{mirrorKey: data.MirrorPublicKey, fallbacks: urls, delta: delta, signature2: signature2}, nil
}

func archiveFormat(target string) string {
	if strings.HasPrefix(target, "darwin-") {
		return "app.tar.gz"
	}
	return "update.tar.gz"
}
