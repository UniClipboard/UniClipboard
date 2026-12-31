package headless

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/e2e/downloadtest"
	"github.com/uniclipboard/unic/internal/desktopupdate"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestMacOSDaemonUpdate(t *testing.T) {
	artifacts := os.Getenv("UNIC_MACOS_UPDATE_ARTIFACTS")
	if artifacts == "" {
		t.Skip("set UNIC_MACOS_UPDATE_ARTIFACTS to a receipt directory")
	}
	need(t, os.MkdirAll(artifacts, 0700))
	root, err := filepath.Abs("../..")
	need(t, err)
	sourceHashes, err := sourceHashes(root)
	need(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	profile, err := os.MkdirTemp("/private/tmp", "uc-update-")
	need(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(profile) })
	binary := filepath.Join(profile, "unicd")
	build := exec.CommandContext(ctx, "go", "build", "-tags", "unic_e2e", "-o", binary, "./app/service/cmd/unicd")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build unicd: %v\n%s", err, output)
	}
	executable, err := os.ReadFile(binary)
	need(t, err)
	checks := []string{}
	defer func() {
		data, err := json.MarshalIndent(map[string]any{
			"passed": !t.Failed(), "checks": checks, "source": sourceHashes,
			"binary_sha256": fmt.Sprintf("%x", sha256.Sum256(executable)),
		}, "", "  ")
		need(t, err)
		need(t, os.WriteFile(filepath.Join(artifacts, "receipt.json"), data, 0600))
	}()
	target := "darwin-" + runtime.GOARCH
	identity := fmt.Appendf(nil, `{"product":"desktop","version":"2.0.0","build_number":7,"target":%q}`, target)
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	archive := tar.NewWriter(gz)
	need(t, archive.WriteHeader(&tar.Header{Name: "UniClipboard.app/Contents/Resources/release-identity.json", Mode: 0600, Size: int64(len(identity))}))
	_, err = archive.Write(identity)
	need(t, err)
	need(t, archive.Close())
	need(t, gz.Close())
	validBytes := compressed.Bytes()
	corruptBytes := bytes.Clone(validBytes)
	corruptBytes[len(corruptBytes)/2] ^= 1
	public, private, err := ed25519.GenerateKey(rand.Reader)
	need(t, err)
	mirrorPublic, mirrorPrivate, err := ed25519.GenerateKey(rand.Reader)
	need(t, err)
	var mirrorMode, previousList atomic.Value
	mirrorMode.Store("disabled")
	var lookups, mirrorHits, mirrorDownloads atomic.Int32
	digest := sha256.Sum256(validBytes)
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(private, digest[:]))
	key := base64.StdEncoding.EncodeToString(public)
	patch := []byte("signed patch transport fixture")
	patchHash := sha256.Sum256(patch)
	patchDigest := hex.EncodeToString(patchHash[:])
	var patchLookups atomic.Int32
	const desktopVersion = "2.0.0-build.6"
	signFile := func(kind, from string, sum [sha256.Size]byte) []byte {
		statement := fmt.Sprintf("mygo-update-file-2\napp app.uniclipboard.desktop\nkind %s\ntarget %s\nversion 2.0.0-build.7\nfrom %s\nsha256 %x\n", kind, target, from, sum)
		return ed25519.Sign(private, []byte(statement))
	}
	var signedSelection atomic.Bool
	var corrupt atomic.Bool
	var feedChecks atomic.Int32
	var archiveRequests atomic.Int32
	var resumedAtExpectedOffset atomic.Bool
	cut := len(validBytes) / 2
	firstCheckStarted := make(chan struct{})
	releaseFirstCheck := make(chan struct{})
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		address := "http://" + r.Host + "/archive"
		item := desktopupdate.Artifact{Platform: target, Format: "app.tar.gz", DownloadURL: address,
			Size: int64(len(validBytes)), SHA256: fmt.Sprintf("%x", digest), Signature: signature, Updater: true}
		switch r.URL.Path {
		case "/v1/desktop/alpha.json":
			if feedChecks.Add(1) == 1 {
				close(firstCheckStarted)
				select {
				case <-releaseFirstCheck:
				case <-r.Context().Done():
					return
				}
			}
			signedSelection.Store(r.URL.Query().Get("from") == desktopVersion)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"product": "desktop", "version": "2.0.0", "buildNumber": "7", "notes": "English\n<!-- zh -->\n中文",
				"artifacts": []desktopupdate.Artifact{item},
			})
		case "/patch":
			_, _ = w.Write(patch)
		case "/artifacts/desktop/2.0.0/build.7/desktop-update-v1.json":
			patchURL := "http://" + r.Host + "/patch"
			delta := map[string]any{"from": desktopVersion, "format": "mygo.delta", "downloadUrl": patchURL,
				"signature2": signFile("delta", desktopVersion, patchHash),
				"size":       len(patch), "sha256": patchDigest, "signature": ed25519.Sign(private, patchHash[:]), "fallbackUrls": []string{patchURL}}
			payload, _ := json.Marshal(map[string]any{
				"product": "desktop", "version": "2.0.0", "buildNumber": "7",
				"mirrorPublicKey": mirrorPublic,
				"artifacts": []struct {
					desktopupdate.Artifact
					Signature2 []byte           `json:"signature2"`
					Fallbacks  []string         `json:"fallbackUrls"`
					Deltas     []map[string]any `json:"deltas"`
				}{{item, signFile("archive", "", digest), []string{address}, []map[string]any{delta}}},
			})
			_ = json.NewEncoder(w).Encode(map[string][]byte{
				"payload": payload, "signature": ed25519.Sign(private, append([]byte("UniClipboard Desktop update v1\x00"), payload...)),
			})
		case "/v1/desktop/mirrors.json":
			q := r.URL.Query()
			if q.Get("sha256") == patchDigest {
				patchLookups.Add(1)
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			lookups.Add(1)
			raw, err := hex.DecodeString(q.Get("nonce"))
			if err != nil || len(raw) != 16 || q.Get("platform") != target || q.Get("sha256") != item.SHA256 ||
				q.Get("version") != "2.0.0" || q.Get("buildNumber") != "7" {
				t.Error("invalid mirror lookup identity")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			now := time.Now().Unix()
			list := map[string]any{"product": "desktop", "version": "2.0.0", "buildNumber": "7",
				"platform": target, "sha256": item.SHA256, "nonce": q.Get("nonce"),
				"issuedAt": now, "expiresAt": now + 300, "urls": []string{"http://" + r.Host + "/regional"}}
			signingKey := mirrorPrivate
			mode := mirrorMode.Load()
			switch mode {
			case "disabled":
				list["urls"] = []string{}
			case "expired":
				list["issuedAt"], list["expiresAt"] = now-301, now-1
			case "wrong key":
				signingKey = private
			case "private host":
				list["urls"] = []string{"http://" + r.Host + "/regional", "https://127.0.0.1/archive"}
			case "other artifact":
				list["sha256"] = strings.Repeat("0", 64)
			case "replay":
				_, _ = w.Write(previousList.Load().([]byte))
				return
			}
			payload, _ := json.Marshal(list)
			sig := ed25519.Sign(signingKey, append([]byte("UniClipboard Desktop mirrors v1\x00"), payload...))
			if mode == "tampered" {
				sig[0] ^= 1
			}
			envelope, _ := json.Marshal(map[string][]byte{"payload": payload, "signature": sig})
			if mode == "enabled" {
				previousList.Store(envelope)
			}
			_, _ = w.Write(envelope)
		case "/regional":
			mirrorHits.Add(1)
			if r.Header.Get("Range") == "" {
				mirrorDownloads.Add(1)
			}
			http.ServeContent(w, r, "update.tar.gz", time.Time{}, bytes.NewReader(validBytes))
		case "/archive":
			if r.Header.Get("Range") == "bytes=0-65535" {
				time.Sleep(100 * time.Millisecond)
				http.ServeContent(w, r, "update.tar.gz", time.Time{}, bytes.NewReader(validBytes))
				return
			}
			if corrupt.Load() {
				_, _ = w.Write(corruptBytes)
				return
			}
			if archiveRequests.Add(1) == 1 {
				w.Header().Set("Content-Length", fmt.Sprint(len(validBytes)))
				w.Header().Set("Connection", "close")
				_, _ = w.Write(validBytes[:cut])
				return
			}
			resumedAtExpectedOffset.Store(r.Header.Get("Range") == fmt.Sprintf("bytes=%d-", cut))
			http.ServeContent(w, r, "update.tar.gz", time.Time{}, bytes.NewReader(validBytes))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(feed.Close)
	proxy := downloadtest.Start(t, feed.Config.Handler)
	feedURL := proxy.Origin
	need(t, os.WriteFile(filepath.Join(profile, "config.toml"),
		[]byte(fmt.Sprintf("[sync]\nenabled = false\n[telemetry]\nenabled = false\n[desktop]\nupdate_channel = \"alpha\"\nlanguage = \"zh-CN\"\ndownload_proxy = %q\n", proxy.URL)), 0o600))
	need(t, os.WriteFile(filepath.Join(profile, "updater.json"), []byte(`{"automaticChecks":false,"automaticDownloads":true,"skippedVersion":"2.0.0-build.5"}`), 0600))
	// Record the daemon's Desktop handoff without starting a native application.
	shim := `#!/bin/sh
set -e
ps -o pgid= -p "$PPID" > "$UNIC_HOME/daemon.pgid"
ps -o pgid= -p "$$" > "$UNIC_HOME/update.pgid"
printf '%s\n' "$@" "$UNIC_HOME" "$UNIC_SOCK" "$UNIC_DESKTOP_PROFILE_KIND" > "$UNIC_HOME/update-handoff.txt"
`
	need(t, os.WriteFile(filepath.Join(profile, "unic-desktop"), []byte(shim), 0700))
	socket := filepath.Join(profile, "u.sock")
	env := append(os.Environ(), "UNIC_HOME="+profile, "UNIC_SOCK="+socket, "UNIC_DESKTOP_PROFILE_KIND=custom", "UNIC_E2E_DESKTOP_UPDATE_FEED="+feedURL)
	proc := start(t, binary, nil, env, filepath.Join(artifacts, "daemon.log"))
	client := api.NewClient(socket)
	until(t, "daemon readiness", func() bool {
		service, err := client.Service(ctx)
		return err == nil && proc.cmd.Process.Pid == service.PID
	})
	request := api.DesktopUpdateRequest{CurrentVersion: desktopVersion, PublicKey: key}
	registered, err := client.RegisterDesktopUpdate(ctx, request)
	need(t, err)
	if registered.AutoCheckUpdate || !registered.AutoDownloadUpdate {
		t.Fatalf("legacy update preferences were not preserved: %+v", registered)
	}
	time.Sleep(500 * time.Millisecond)
	if checks := feedChecks.Load(); checks != 0 {
		t.Fatalf("disabled automatic checks made %d requests", checks)
	}
	checks = append(checks, "daemon preserves and honors legacy update preferences")
	enable := true
	_, err = client.SetDesktopUpdatePreferences(ctx, api.DesktopUpdatePreferences{AutoCheckUpdate: &enable})
	need(t, err)
	_, err = client.RegisterDesktopUpdate(ctx, request)
	need(t, err)
	select {
	case <-firstCheckStarted:
	case <-ctx.Done():
		t.Fatal("scheduled check did not request the release feed")
	}
	manual := make(chan error, 1)
	go func() {
		_, err := client.CheckDesktopUpdate(ctx, request)
		manual <- err
	}()
	select {
	case err := <-manual:
		close(releaseFirstCheck)
		t.Fatalf("manual check returned before the concurrent scheduled check: %v", err)
	case <-time.After(100 * time.Millisecond):
		close(releaseFirstCheck)
	}
	need(t, <-manual)
	until(t, "scheduled daemon update", func() bool {
		status, err := client.DesktopUpdateStatus(ctx)
		return err == nil && status.AvailableVersion == "2.0.0-build.7"
	})
	for range 2 {
		candidate, err := client.DesktopUpdateCandidate(ctx, request)
		need(t, err)
		if candidate.Token == "" || !strings.Contains(string(candidate.Manifest), "中文") {
			t.Fatal("the daemon did not preserve the scheduled candidate")
		}
	}
	if checks := feedChecks.Load(); checks != 1 {
		t.Fatalf("scheduled and cached checks made %d requests, want one", checks)
	}
	checks = append(checks, "daemon schedules one check without a desktop process and serves its cached candidate")
	checks = append(checks, "manual and automatic checks share an in-flight selection")
	handoff := strings.Join([]string{"--role", "update", "--background", profile, socket, "custom", ""}, "\n")
	until(t, "daemon hands off the candidate to its sibling updater", func() bool {
		actual, err := os.ReadFile(filepath.Join(profile, "update-handoff.txt"))
		return err == nil && string(actual) == handoff
	})
	checks = append(checks, "daemon launches only its sibling update role with the resolved profile")
	daemonGroup, err := os.ReadFile(filepath.Join(profile, "daemon.pgid"))
	need(t, err)
	updateGroup, err := os.ReadFile(filepath.Join(profile, "update.pgid"))
	need(t, err)
	if bytes.Equal(bytes.TrimSpace(daemonGroup), bytes.TrimSpace(updateGroup)) {
		t.Fatal("launchd can terminate the background updater when unicd exits")
	}
	checks = append(checks, "background updater runs outside the daemon process group")
	source := &desktopupdate.DaemonSource{DownloadProxy: func() (string, error) { return proxy.URL, nil }, Client: client, Key: key, CurrentVersion: desktopVersion}
	if _, err := client.OpenDesktopUpdate(ctx, "unknown", nil); err == nil {
		t.Fatal("an unselected archive was served")
	}
	checks = append(checks, "unselected archive refused")
	manifest, err := source.Manifest(ctx, false)
	need(t, err)
	manifestBytes, err := io.ReadAll(manifest)
	need(t, err)
	need(t, manifest.Close())
	if !signedSelection.Load() || !strings.Contains(string(manifestBytes), "中文") {
		t.Fatal("daemon did not use the configured channel, locale and Desktop version")
	}
	checks = append(checks, "daemon selects feed and localized notes")
	if _, err := source.Open(ctx, feedURL+"/other"); err == nil {
		t.Fatal("desktop was allowed to replace the selected archive URL")
	}
	if lookups.Load() != 0 {
		t.Fatal("metadata checks must not probe mirrors")
	}
	if _, err := client.OpenDesktopDelta(ctx, "unknown", nil); err == nil {
		t.Fatal("invalid delta token accepted")
	}
	var patchDone, partial, archiveDone atomic.Bool
	progressCtx := desktopupdate.WithProgress(ctx, func(n, total int64) {
		switch total {
		case int64(len(patch)):
			if n == total {
				patchDone.Store(true)
			}
		case int64(len(validBytes)):
			if n > 0 && n <= int64(cut) {
				partial.Store(true)
			}
			if n == total {
				archiveDone.Store(true)
			}
		}
	})
	deltaFile, err := source.OpenDelta(progressCtx)
	need(t, err)
	deltaBytes, err := io.ReadAll(deltaFile)
	need(t, err)
	need(t, deltaFile.Close())
	if !patchDone.Load() || !bytes.Equal(deltaBytes, patch) || patchLookups.Load() != 1 {
		t.Fatal("wrong patch or digest lookup")
	}
	checks = append(checks, "daemon serves only the signed patch for this selection")
	corrupt.Store(true)
	if _, err := source.Open(ctx, feedURL+"/archive"); err == nil {
		t.Fatal("corrupt archive passed daemon verification")
	}
	checks = append(checks, "unselected URL and tampered archive refused")
	corrupt.Store(false)
	download, err := source.Open(progressCtx, feedURL+"/archive")
	need(t, err)
	defer func() { _ = download.Close() }()
	if !partial.Load() || !archiveDone.Load() {
		t.Fatal("missing intermediate or final archive progress")
	}
	checks = append(checks, "patch and resumed archive report retained bytes through IPC")
	if archiveRequests.Load() != 2 || !resumedAtExpectedOffset.Load() {
		t.Fatalf("daemon made %d archive requests without resuming at offset %d", archiveRequests.Load(), cut)
	}
	checks = append(checks, "daemon resumes the interrupted upstream archive before serving it over local IPC")
	initialChecks := feedChecks.Load()
	for _, mode := range []string{"enabled", "replay", "disabled", "expired", "wrong key", "tampered", "other artifact", "private host"} {
		before, requests := mirrorHits.Load(), lookups.Load()
		mirrorMode.Store(mode)
		file, err := source.Open(ctx, feedURL+"/archive")
		need(t, err)
		got, err := io.ReadAll(file)
		need(t, err)
		need(t, file.Close())
		if !bytes.Equal(got, validBytes) || feedChecks.Load() != initialChecks || lookups.Load() != requests+1 {
			t.Fatalf("%s: expected a fresh mirror lookup under one unchanged selection", mode)
		}
		if mode == "enabled" {
			if mirrorDownloads.Load() != 1 || mirrorHits.Load() != before+2 {
				t.Fatal("enabled mirror must be probed and selected")
			}
		} else if mirrorHits.Load() != before {
			t.Fatalf("%s: unauthorized mirror was contacted", mode)
		}
		checks = append(checks, "cached selection with mirror list: "+mode)
	}
	disable := false
	_, err = client.SetDesktopUpdatePreferences(ctx, api.DesktopUpdatePreferences{AutoCheckUpdate: &disable, SkipVersion: "2.0.0-build.7"})
	need(t, err)
	proc.stop()
	fallback, err := source.OpenFallback(ctx, feedURL+"/archive")
	need(t, err)
	fallbackBytes, err := io.ReadAll(fallback)
	need(t, err)
	need(t, fallback.Close())
	if !bytes.Equal(fallbackBytes, validBytes) {
		t.Fatal("post-daemon full fallback differs")
	}
	proxy.Refuse.Store(true)
	before := proxy.Rejected.Load()
	if f, err := source.OpenFallback(ctx, feedURL+"/archive"); err == nil {
		_ = f.Close()
		t.Fatal("download bypassed rejecting proxy")
	}
	if proxy.Rejected.Load() <= before || proxy.Bypass.Load() != 0 {
		t.Fatal("fallback escaped selected proxy")
	}
	checks = append(checks, "feed, metadata, probes, patch, resume and full fallback via proxy; proxy refusal prevents direct retry")
	actual, err := io.ReadAll(download)
	need(t, err)
	if !bytes.Equal(actual, validBytes) {
		t.Fatal("verified desktop archive changed after daemon retirement")
	}
	checks = append(checks, "verified archive remains readable after daemon retirement")
	restarted := start(t, binary, nil, env, filepath.Join(artifacts, "daemon-restarted.log"))
	until(t, "new daemon generation", func() bool {
		service, err := client.Service(ctx)
		return err == nil && restarted.cmd.Process.Pid == service.PID
	})
	status, err := client.RegisterDesktopUpdate(ctx, request)
	need(t, err)
	if status.AutoCheckUpdate || !status.AutoDownloadUpdate {
		t.Fatalf("daemon did not reload persisted preferences: %+v", status)
	}
	var persisted struct {
		SkippedVersion string    `json:"skippedVersion"`
		LastCheck      time.Time `json:"lastCheck"`
	}
	data, err := os.ReadFile(filepath.Join(profile, "updater.json"))
	need(t, err)
	need(t, json.Unmarshal(data, &persisted))
	if persisted.SkippedVersion != "2.0.0-build.7" || persisted.LastCheck.IsZero() {
		t.Fatalf("daemon did not preserve the skipped version and check time: %+v", persisted)
	}
	checks = append(checks, "daemon persists update preferences, skipped version and check time across restart")
}
