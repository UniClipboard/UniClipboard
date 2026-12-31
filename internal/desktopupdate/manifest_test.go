package desktopupdate

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
)

func TestSignedSelectionRequiresFileSignatureForUpgrade(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	mirror, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(pub)
	full := Artifact{Platform: "linux-amd64", Updater: true, DownloadURL: "https://example.org/archive"}
	for _, tc := range []struct {
		name, current, signature string
		accept                   bool
	}{
		{"old channel", "1.0.0-build.3", "", true},
		{"same build", "1.0.0-build.2", "", true},
		{"upgrade", "1.0.0-build.1", "", false},
		{"unknown installation", "", "", false},
		{"truncated signature", "1.0.0-build.1", "AAAA", false},
		{"signed selection", "1.0.0-build.1", base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte("fixture"))), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := struct {
				Artifact
				Signature2 string   `json:"signature2,omitempty"`
				Fallbacks  []string `json:"fallbackUrls"`
			}{full, tc.signature, []string{full.DownloadURL}}
			payload, err := json.Marshal(map[string]any{
				"product": "desktop", "version": "1.0.0", "buildNumber": "2",
				"mirrorPublicKey": mirror, "artifacts": []any{entry},
			})
			if err != nil {
				t.Fatal(err)
			}
			m := signedManifest{Payload: payload, Signature: ed25519.Sign(priv, append([]byte("UniClipboard Desktop update v1\x00"), payload...))}
			got, err := m.sources(key, "1.0.0-build.2", tc.current, full)
			if tc.accept {
				if err != nil || got.signature2 != tc.signature {
					t.Fatalf("failed to recover signed file metadata: %v", err)
				}
			} else if !errors.Is(err, errManifest) {
				t.Fatalf("want invalid manifest, got %v", err)
			}
		})
	}
}
