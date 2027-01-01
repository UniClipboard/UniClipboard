package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestSignedFileStatements(t *testing.T) {
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	for target, app := range map[string]string{
		"darwin-arm64":  "app.uniclipboard.desktop",
		"linux-amd64":   "UniClipboard",
		"windows-amd64": "UniClipboard",
	} {
		t.Run(target, func(t *testing.T) {
			full, patch := sha256.Sum256([]byte("archive")), sha256.Sum256([]byte("patch"))
			input := fmt.Appendf(nil, `{"version":"2.0.0","buildNumber":"8","mirrorPublicKey":"mirror",
				"artifacts":[{"platform":%q,"sha256":"%x","signature":"original","fallbackUrls":["origin"],
				"deltas":[{"from":"2.0.0-build.7","sha256":"%x","identity":{"path":"release-identity.json"}}]}]}`, target, full, patch)
			raw, err := signFiles(key, input)
			if err != nil {
				t.Fatal(err)
			}
			again, err := signFiles(key, raw)
			if err != nil || !bytes.Equal(raw, again) {
				t.Fatalf("retry changed the signed selection: %v", err)
			}
			var got struct {
				MirrorPublicKey string
				Artifacts       []struct {
					Signature    string
					Signature2   []byte
					FallbackURLs []string
					Deltas       []struct {
						Signature2 []byte
						Identity   struct{ Path string }
					}
				}
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			a := got.Artifacts[0]
			d := a.Deltas[0]
			if got.MirrorPublicKey != "mirror" || a.Signature != "original" || a.FallbackURLs[0] != "origin" || d.Identity.Path != "release-identity.json" {
				t.Fatal("lost authenticated metadata")
			}
			header := "mygo-update-file-2\napp " + app + "\nkind "
			version := "\ntarget " + target + "\nversion 2.0.0-build.8\nfrom "
			archive := header + "archive" + version + fmt.Sprintf("\nsha256 %x\n", full)
			delta := header + "delta" + version + fmt.Sprintf("2.0.0-build.7\nsha256 %x\n", patch)
			if !ed25519.Verify(public, []byte(archive), a.Signature2) || !ed25519.Verify(public, []byte(delta), d.Signature2) {
				t.Fatal("invalid mygo file signature")
			}
			for _, field := range []string{app, "delta", target, "build.8", "build.7", fmt.Sprintf("%x", patch)} {
				if ed25519.Verify(public, []byte(strings.Replace(delta, field, "changed", 1)), d.Signature2) {
					t.Fatalf("accepted modified %s", field)
				}
			}
		})
	}
}
