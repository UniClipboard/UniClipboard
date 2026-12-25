package desktopupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
)

type signedManifest struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

type downloadSources struct {
	mirrorKey ed25519.PublicKey
	fallbacks []string
}

var errManifest = errors.New("invalid signed Desktop update manifest")

func readSigned(ctx context.Context, address string, limit int64) (signedManifest, error) {
	body, err := get(ctx, address)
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
func (m signedManifest) sources(key, version string, expected Artifact) (downloadSources, error) {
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
			Fallbacks []string `json:"fallbackUrls"`
		}
	}
	if json.Unmarshal(m.Payload, &data) != nil || data.Product != "desktop" || data.Version+"-build."+data.BuildNumber != version ||
		len(data.MirrorPublicKey) != ed25519.PublicKeySize || bytes.Equal(pub, data.MirrorPublicKey) {
		return downloadSources{}, errManifest
	}
	var urls []string
	for _, a := range data.Artifacts {
		if a.Platform != expected.Platform || !a.Updater {
			continue
		}
		if urls != nil || a.Artifact != expected || len(a.Fallbacks) < 1 || len(a.Fallbacks) > 2 {
			return downloadSources{}, errManifest
		}
		for i, u := range a.Fallbacks {
			if !allowedURL(u) || slices.Contains(a.Fallbacks[:i], u) || (strings.HasPrefix(a.DownloadURL, "https://") && !strings.HasPrefix(u, "https://")) {
				return downloadSources{}, errManifest
			}
		}
		urls = a.Fallbacks
	}
	if urls == nil {
		return downloadSources{}, errManifest
	}
	return downloadSources{mirrorKey: data.MirrorPublicKey, fallbacks: urls}, nil
}

func archiveFormat(target string) string {
	if strings.HasPrefix(target, "darwin-") {
		return "app.tar.gz"
	}
	return "update.tar.gz"
}
