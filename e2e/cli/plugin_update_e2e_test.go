package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"

	"github.com/uniclipboard/unic/e2e/downloadtest"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/localcontent"
)

func TestMarketplaceLivePluginUpdate(t *testing.T) { marketplaceUpdate(t, false) }
func TestMarketplaceDownloadProxy(t *testing.T)    { marketplaceUpdate(t, true) }

func marketplaceUpdate(t *testing.T, proxied bool) {
	if os.Getenv("UNIC_E2E") == "" {
		t.Skip("set UNIC_E2E=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	work := shortTemp(t)
	const (
		id       = "example.live-update"
		actionID = "example.action-update"
	)
	repository := "https://github.com/example/live-update"
	commits := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)}
	actionCommits := []string{strings.Repeat("d", 40), strings.Repeat("e", 40)}
	responses := make(map[string][]byte)
	var pluginIcons [3][]byte
	addVersion := func(index int, commit, repo, pluginID, capability, metadata string) {
		t.Helper()
		version := fmt.Sprintf("%d.0.0", index+1)
		schema := []byte(`{"$schema":"https://json-schema.org/draft/2020-12/schema","x-unic-settings-version":1,"type":"object","additionalProperties":false,"properties":{"marker":{"type":"string"}}}`)
		binaryPath := filepath.Join(work, "fixture-"+version)
		build := exec.CommandContext(ctx, "go", "build", "-ldflags", "-X main.barrier="+filepath.Join(work, "barrier")+" -X main.version="+version+" -X main.capability="+capability+fmt.Sprintf(" -X main.settingsHash=%x", sha256.Sum256(schema)), "-o", binaryPath, "./e2e/cli/fixtures/pluginupdate")
		build.Dir = root
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build fixture %s: %v\n%s", version, err, out)
		}
		binary, err := os.ReadFile(binaryPath)
		if err != nil {
			t.Fatal(err)
		}
		asset := pluginArchive(t, map[string][]byte{"plugin": binary})
		files := make(map[string][]byte)
		if pluginID == id {
			var encoded bytes.Buffer
			if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, index+1, index+1))); err != nil {
				t.Fatal(err)
			}
			pluginIcons[index] = encoded.Bytes()
			files["repo/icons/fixture.png"] = pluginIcons[index]

			files["repo/settings.schema.json"] = schema
			metadata += fmt.Sprintf("\nsettings_schema='settings.schema.json'\nsettings_sha256='%x'", sha256.Sum256(schema))
			metadata += "\nicon = \"icons/fixture.png\""
		}
		manifest := fmt.Sprintf(`manifest_version = 1
id = %q
version = %q
api_version = 1
kind = "go"
module = "example.com/live-update"
package = "."
capabilities = [%q]
%s
[[artifacts]]
goos = %q
goarch = %q
release = %q
asset = "plugin.tar.gz"
executable = "plugin"
sha256 = "%x"
`, pluginID, version, capability, strings.ReplaceAll(metadata, "<version>", version), runtime.GOOS, runtime.GOARCH, version, sha256.Sum256(asset))
		responses["/api.github.com/repos/example/"+repo+"/commits/"+commit] = fmt.Appendf(nil, `{"sha":%q}`, commit)
		files["repo/spec.toml"] = []byte(manifest)
		responses["/codeload.github.com/example/"+repo+"/tar.gz/"+commit] = pluginArchive(t, files)
		responses[path.Join("/github.com/example", repo, "releases/download", version, "plugin.tar.gz")] = asset
	}
	for index, commit := range commits {
		metadata := `external_channels = true
transport_kind = "object_store"`
		if index > 0 {
			metadata += "\nimage_files_as_images = true"
		}
		addVersion(index, commit, "live-update", id, "sync_backend", metadata)
	}
	for index, commit := range actionCommits {
		addVersion(index, commit, "action-update", actionID, "action", `[[actions]]
id = "show"
title = "Version <version>"
accepts = ["text"]
placements = ["history.item_menu"]
post_actions = ["none"]`)
	}
	blocked := strings.Repeat("f", 40)
	responses["/codeload.github.com/example/live-update/tar.gz/"+blocked] = pluginArchive(t, map[string][]byte{"repo/spec.toml": []byte(`manifest_version = 1
id = "example.live-update"
version = "4.0.0"
api_version = 1
kind = "go"
module = "example.com/live-update"
package = "."
capabilities = ["action"]
min_desktop_version = "2.7.0"`)})
	responses["/registry-v2.json"] = fmt.Appendf(nil, `{"version":2,"plugins":[
 {"id":"example.live-update","name":"Demo","author":"Demo","category":"share","summary":"Demo","repository":"https://github.com/example/live-update","version":"7.0.0","ref":"7777777777777777777777777777777777777777","platforms":["any"],"capabilities":["unsupported_future"]},
 {"id":%q,"name":"Demo","author":"Demo","category":"share","summary":"Demo","repository":%q,"version":"6.0.0","ref":%q,"platforms":["%s/%s"],"assets":{"%s/%s":{"runtime_libraries":["missing"]}}},
 {"id":%q,"name":"Demo","author":"Demo","category":"share","summary":"Demo","repository":%q,"version":"5.0.0","ref":%q,"platforms":["%s/%s"],"assets":{"%s/%s":{"minimum_os":"9999.1"}}},
 {"id":%q,"name":"Demo","author":"Demo","category":"share","summary":"Demo","repository":%q,"version":"4.0.0","ref":%q,"min_desktop_version":"2.7.0","platforms":["%s/%s"]},
 {"id":%q,"name":"Demo","author":"Demo","category":"share","summary":"Demo","repository":%q,"version":"2.0.0","ref":%q,"platforms":["%s/%s"]},
 {"id":%q,"name":"Demo","author":"Demo","category":"share","summary":"Demo","repository":%q,"version":"3.0.0","ref":%q,"platforms":["unknown/unknown"],"build_fallback":true},
 {"id":%q,"name":"Demo","author":"Demo","category":"share","summary":"Demo","repository":%q,"version":"1.0.0","ref":%q,"platforms":["%s/%s"]}]}`, id, repository, strings.Repeat("6", 40), runtime.GOOS, runtime.GOARCH, runtime.GOOS, runtime.GOARCH,
		id, repository, strings.Repeat("5", 40), runtime.GOOS, runtime.GOARCH, runtime.GOOS, runtime.GOARCH,
		id, repository, blocked, runtime.GOOS, runtime.GOARCH, id, repository, commits[1], runtime.GOOS, runtime.GOARCH, id, repository, commits[2], id, repository, commits[0], runtime.GOOS, runtime.GOARCH)
	var legacy atomic.Int32
	responses["/api.github.com/repos/example/live-update/commits/HEAD"] = fmt.Appendf(nil, `{"sha":%q}`, commits[0])
	responses["/api.github.com/repos/example/live-update/commits/v2"] = fmt.Appendf(nil, `{"sha":%q}`, commits[1])
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if legacy.Load() == -1 && r.URL.Path == "/registry-v2.json" {
			var cat api.PluginMarketplace
			_ = json.Unmarshal(responses[r.URL.Path], &cat)
			cat.Plugins = cat.Plugins[:1]
			_ = json.NewEncoder(w).Encode(cat)
			return
		}
		if i := legacy.Load(); i > 0 && r.URL.Path == "/registry-v2.json" {
			ref := ""
			if i == 2 {
				ref = "v2"
			}
			_ = json.NewEncoder(w).Encode(api.PluginMarketplace{Version: 1, Plugins: []api.MarketplaceEntry{{ID: id, Name: "Demo", Author: "Demo", Category: "share", Summary: "Demo", Repository: repository, Version: fmt.Sprintf("%d.0.0", i), Ref: ref}}})
			return
		}
		if data := responses[r.URL.Path]; data != nil {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer github.Close()
	t.Setenv("UNIC_E2E_GITHUB", github.URL)
	t.Setenv("UNIC_PLUGIN_REGISTRY_URL", github.URL+"/registry-v2.json")
	t.Setenv("UNIC_PLUGIN_MIRROR_URL", "off")
	var proxy *downloadtest.Proxy
	var proxyConfig string
	if proxied {
		// Use real HTTP transports for the proxy case, including a refused
		// CONNECT to GitHub. The default case retains the origin fixture.
		t.Setenv("UNIC_E2E_GITHUB", "")
		proxy = downloadtest.Start(t, github.Config.Handler)
		t.Setenv("UNIC_PLUGIN_REGISTRY_URL", proxy.Origin+"/registry-v2.json")
		t.Setenv("UNIC_PLUGIN_MIRROR_URL", proxy.Origin)
		proxyConfig = fmt.Sprintf("[desktop]\ndownload_proxy=%q\n", proxy.URL)
	}
	n := &node{home: filepath.Join(work, "home"), sock: filepath.Join(work, "u.sock")}
	if err := os.Mkdir(n.home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := initializeFixtureProfile(filepath.Join(binDir, "unic"), n.home, n.env()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(n.home, "config.toml"), []byte(proxyConfig+"[audit]\nenabled=true\n[telemetry]\nenabled=false\n[plugins.instances.\"builtin.tailcat\"]\nenabled=false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, filepath.Join(binDir, "unicd"))
	cmd.Env = slices.DeleteFunc(n.env(), func(value string) bool { return strings.HasPrefix(value, "UNIC_MOCK_CLIPBOARD_DIR=") })
	cmd.Env = append(cmd.Env, "PATH="+t.TempDir())
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	for deadline := time.Now().Add(10 * time.Second); !n.listening(); {
		if time.Now().After(deadline) {
			t.Fatal("service did not start")
		}
		time.Sleep(25 * time.Millisecond)
	}
	client := api.NewClient(n.sock)
	catalog, err := client.PluginMarketplace(ctx, true)
	if err != nil || catalog.Version != 2 || len(catalog.Plugins) != 1 || catalog.Plugins[0].Ref != commits[1] {
		t.Fatalf("expected only highest compatible platform pin, got %+v: %v", catalog, err)
	}
	entry := catalog.Plugins[0]
	if entry.LatestVersion != "7.0.0" || entry.LatestIncompatible != "unsupported capability" {
		t.Fatalf("missing latest capability rejection: %+v", entry)
	}
	legacy.Store(-1)
	unavailable, err := client.PluginMarketplace(ctx, true)
	if err != nil || len(unavailable.Plugins) != 1 || unavailable.Plugins[0].Incompatible != "unsupported capability" {
		t.Fatalf("expected disabled release: %+v %v", unavailable, err)
	}
	legacy.Store(0)
	selected := api.MarketplaceSelection{ID: entry.ID, Version: entry.Version, HostRequirements: entry.HostRequirements}
	if _, err := client.InstallPlugin(ctx, api.PluginInstallRequest{Repository: repository, Ref: commits[0], Selection: &selected}); err == nil || !strings.Contains(err.Error(), "does not match pinned manifest") {
		t.Fatalf("mismatched marketplace version was not rejected: %v", err)
	}
	var adapterSession string
	if err := client.AdapterCall(ctx, "", "register", api.AdapterRegistration{}, &adapterSession); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.AdapterCall(ctx, adapterSession, "close", nil, nil) }()
	adapter := &clipboardintegration.Remote{Client: client, Session: adapterSession}
	checkCapture := func(want bool) {
		t.Helper()
		got, err := adapter.WantsClipboardFileImage(ctx)
		if err != nil || got != want {
			t.Fatalf("capture interest: got %t, want %t: %v", got, want, err)
		}
	}
	checkCapture(false)
	install := func(index int) (api.PluginInfo, error) {
		req := api.PluginInstallRequest{Repository: repository, Ref: commits[index], Replace: true}
		if req.Ref == entry.Ref {
			req.Repository = entry.Repository
			req.Selection = &selected
		}
		return client.InstallPlugin(ctx, req)
	}
	for i := 1; i <= 2; i++ {
		legacy.Store(int32(i))
		v1, err := client.PluginMarketplace(ctx, true)
		if err != nil || v1.Version != 1 || len(v1.Plugins) != 1 {
			t.Fatalf("legacy catalog: %v", err)
		}
		row := v1.Plugins[0]
		info, err := client.InstallPlugin(ctx, api.PluginInstallRequest{Repository: repository, Ref: row.Ref, Replace: i == 2, Selection: &api.MarketplaceSelection{ID: id, Version: row.Version}})
		if err != nil || info.Commit != commits[i-1] {
			t.Fatalf("legacy install %d: %v", i, err)
		}
	}
	legacy.Store(0)
	if info, err := install(1); err != nil || info.Configured || info.RunningVersion != "" {
		t.Fatalf("expected a disabled installation with the capability: %+v: %v", info, err)
	}
	checkCapture(false)
	if _, stderr, err := n.unic("plugin", "install", repository, "--ref", blocked, "--replace", "--build"); err == nil || !strings.Contains(stderr, "Desktop") {
		t.Fatalf("manual install did not reject missing Desktop before build: %v %s", err, stderr)
	}
	if _, err := client.InstallPlugin(ctx, api.PluginInstallRequest{Repository: repository, Ref: blocked, Replace: true}); err == nil || !strings.Contains(err.Error(), "Desktop") {
		t.Fatalf("service accepted incompatible replacement: %v", err)
	}
	if list, err := client.Plugins(ctx); err != nil || len(list) != 1 || list[0].Commit != commits[1] {
		t.Fatalf("failed replacement mutated selection: %+v %v", list, err)
	}
	stale := api.PluginInstallRequest{Repository: repository, Ref: commits[0], Replace: true, Selection: &api.MarketplaceSelection{ID: id, Version: "1.0.0"}}
	if _, err := client.InstallPlugin(ctx, stale); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatalf("stale marketplace request: %v", err)
	}
	// Explicit manual replacement still permits this same version.
	if _, err := install(0); err != nil {
		t.Fatal(err)
	}
	checkCapture(false)
	// Reject the backend binding after the real start callback has written its configuration.
	db, err := sql.Open("sqlite", filepath.Join(n.home, "unic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err = db.Exec(`CREATE TRIGGER reject_binding BEFORE INSERT ON meta WHEN NEW.k LIKE 'backend.instance.example.live-update.%' BEGIN SELECT RAISE(ABORT,'fixture binding rejection'); END`); err != nil {
		t.Fatal(err)
	}
	before, err := client.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	barrier := filepath.Join(work, "barrier")
	if err := os.WriteFile(barrier, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	started := make(chan error, 1)
	go func() { _, startErr := client.StartPlugin(ctx, id); started <- startErr }()
	for i := 0; ; i++ {
		if _, err := os.Stat(barrier + ".ready"); err == nil {
			break
		}
		if i >= 200 {
			t.Fatal("plugin did not reach initialization")
		}
		time.Sleep(10 * time.Millisecond)
	}
	acquired := make(chan error, 1)
	go func() {
		unlock, lockErr := lockedfile.MutexAt(filepath.Join(n.home, "plugins", "installed", ".lock")).Lock()
		if lockErr == nil {
			unlock()
		}
		acquired <- lockErr
	}()
	select {
	case lockErr := <-acquired:
		_ = os.Remove(barrier)
		t.Fatalf("ownership barrier open during plugin initialization: %v", lockErr)
	case <-time.After(300 * time.Millisecond):
	}
	if err := os.Remove(barrier); err != nil {
		t.Fatal(err)
	}
	if lockErr := <-acquired; lockErr != nil {
		t.Fatal(lockErr)
	}
	if err = <-started; err == nil || !strings.Contains(err.Error(), "bind backend") {
		t.Fatalf("expected binding rejection: %v", err)
	}
	if after, err := client.Config(ctx); err != nil || before.Revision != after.Revision {
		t.Fatal("direct start changed configuration after rejected binding")
	}
	if _, err = client.SaveConfig(ctx, before.Revision, []byte(proxyConfig+"[audit]\nenabled=true\n[telemetry]\nenabled=false\n[plugins.instances.'builtin.tailcat']\nenabled=false\n[plugins]\norder=['example.live-update']\n")); err != nil {
		t.Fatal(err)
	}
	oldSettings, err := client.PluginSettings(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.SavePluginSettings(ctx, id, api.PluginSettingsEdit{Revision: oldSettings.Revision, Values: json.RawMessage(`{"marker":"changed"}`)}); err == nil || !strings.Contains(err.Error(), "bind backend") {
		t.Fatalf("settings binding rejection: %v", err)
	}
	if after, err := client.PluginSettings(ctx, id); err != nil || after.Revision != oldSettings.Revision {
		t.Fatal("settings survived rejected binding")
	}
	if _, err = db.Exec("DROP TRIGGER reject_binding"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.StartPlugin(ctx, id); err != nil {
		t.Fatal(err)
	}
	cfg, err := client.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	alias := id + ".alias"
	if info, err := client.CreatePluginInstance(ctx, api.PluginInstanceCreate{ID: alias, ImplementationID: id, Revision: cfg.Revision}); err != nil || !bytes.Equal(info.IconPNG, pluginIcons[0]) {
		t.Fatalf("new instance must share its implementation's PNG: %v", err)
	}
	if _, err := client.StartPlugin(ctx, alias); err != nil {
		t.Fatal(err)
	}
	channel, err := client.PairChannel(ctx, api.ChannelPairRequest{BackendID: id, Code: "012345"})
	if err != nil {
		t.Fatal(err)
	}
	aliasChannel, err := client.PairChannel(ctx, api.ChannelPairRequest{BackendID: alias, Code: "012345"})
	if err != nil {
		t.Fatal(err)
	}
	checkCapture(false)
	send := func(requestID string) string {
		t.Helper()
		result, err := client.Submit(ctx, api.SubmitInput{RequestID: requestID,
			Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte(requestID)}}},
		})
		if err != nil || result.OperationID == "" {
			t.Fatalf("send %s: %+v: %v", requestID, result, err)
		}
		return string(result.OperationID)
	}
	checkTargets := func(operationID string, want engineapi.TargetState) {
		t.Helper()
		op, err := client.Operation(ctx, operationID)
		if err != nil || len(op.Targets) != 2 {
			t.Fatalf("expected both targets: %+v: %v", op, err)
		}
		for _, target := range op.Targets {
			if target.State != want {
				t.Fatalf("target state after plugin update: got %s, want %s", target.State, want)
			}
		}
	}
	interrupted := send("send-before-update")
	checkTargets(interrupted, engineapi.TargetQueued)
	updated, err := install(1)
	if err != nil || updated.Commit != commits[1] || updated.RunningVersion != "2.0.0" || updated.Restart {
		t.Fatalf("expected live version 2.0.0, got %+v: %v", updated, err)
	}
	checkTargets(interrupted, engineapi.TargetFailed)
	checkTargets(send("send-after-update"), engineapi.TargetSent)
	checkCapture(true)
	caps := engineapi.HostCapabilities{Observe: engineapi.AbilityAvailable, ReadFiles: true}
	if err := client.AdapterCall(ctx, adapterSession, "capabilities", caps, nil); err != nil {
		t.Fatal(err)
	}
	const epoch = "image-file-capture"
	if err := client.AdapterCall(ctx, adapterSession, "observe", engineapi.Observation{Epoch: epoch, Sequence: 1, Mode: engineapi.ObserveBaseline}, nil); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(work, "original.png")
	if err := os.WriteFile(filePath, []byte("different backing bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	var pixels bytes.Buffer
	if err := png.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	input, err := localcontent.Input(clip.Snapshot{
		Files: []clip.File{{Name: filepath.Base(filePath), Path: filePath}}, FileImagePNG: pixels.Bytes(),
	})
	if err != nil {
		t.Fatal(err)
	}
	handle, err := adapter.ImportContent(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	var observed engineapi.ObservationResult
	if err := client.AdapterCall(ctx, adapterSession, "observe", engineapi.Observation{
		Epoch: epoch, Sequence: 2, Mode: engineapi.ObserveChange, LeaseID: handle.LeaseID,
	}, &observed); err != nil || observed.OperationID == "" {
		t.Fatalf("the adapter image did not reach the declared backend: %+v: %v", observed, err)
	}
	checkTargets(string(observed.OperationID), engineapi.TargetSent)
	checkRunning := func() {
		t.Helper()
		list, err := client.Plugins(ctx)
		if err != nil || len(list) != 2 {
			t.Fatalf("expected both running plugin instances: %+v: %v", list, err)
		}
		for _, info := range list {
			if info.Commit != commits[1] || info.RunningVersion != "2.0.0" || info.Restart || info.PreviousVersion != "1.0.0" {
				t.Fatalf("wrong installation or runtime for %s: %+v", info.ID, info)
			}
			if !bytes.Equal(info.IconPNG, pluginIcons[1]) {
				t.Fatalf("%s did not retain the selected version's icon", info.ID)
			}
		}
		status, err := client.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, existing := range []api.PeerStatus{channel, aliasChannel} {
			if !slices.ContainsFunc(status.Peers, func(p api.PeerStatus) bool { return p.ID == existing.ID }) {
				t.Fatal("update lost an existing channel")
			}
		}
	}
	checkRunning()
	if info, err := install(2); err == nil {
		t.Fatalf("candidate that failed startup was accepted: %+v", info)
	}
	checkRunning()
	checkCapture(true)
	for instance, existing := range map[string]api.PeerStatus{id: channel, alias: aliasChannel} {
		restored, err := client.PairChannel(ctx, api.ChannelPairRequest{BackendID: instance, Resume: true})
		if err != nil || restored.ID != existing.ID {
			t.Fatalf("restored process cannot resolve its existing channel: %v", err)
		}
	}
	for index, commit := range actionCommits {
		info, err := client.InstallPlugin(ctx, api.PluginInstallRequest{
			Repository: "https://github.com/example/action-update", Ref: commit, Replace: index > 0,
		})
		if err != nil {
			t.Fatal(err)
		}
		version := fmt.Sprintf("%d.0.0", index+1)
		if index == 0 {
			info, err = client.StartPlugin(ctx, actionID)
		}
		if err != nil || info.RunningVersion != version || info.Restart {
			t.Fatalf("unexpected action runtime: %+v: %v", info, err)
		}
		actions, err := client.Actions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, item := range actions {
			if item.Key == actionID+"/show" {
				titles = append(titles, item.Title)
			}
		}
		if !slices.Equal(titles, []string{"Version " + version}) {
			t.Fatalf("expected only the active action declaration, got %v", titles)
		}
	}
	if proxied {
		proxy.Refuse.Store(true)
		if _, _, err := n.unic("plugin", "install", repository, "--ref", commits[0], "--replace"); err == nil || proxy.Rejected.Load() < 2 {
			t.Fatal("CLI must keep both mirror and GitHub attempts on the rejecting proxy")
		}
		cached, err := client.PluginMarketplace(ctx, true)
		if err != nil || cached.Source != "cache" || cached.Warning == "" {
			t.Fatal("proxy failure must retain the cached catalog")
		}
	}
	channelAudit := verifyChannelAudit(ctx, t, client, channel)
	if dest := os.Getenv("UNIC_E2E_ARTIFACTS"); dest != "" {
		if err := os.MkdirAll(dest, 0700); err != nil {
			t.Fatal(err)
		}
		data, err := json.MarshalIndent(map[string]any{
			"latest_incompatible": entry.LatestIncompatible, "marketplace_selection": selected, "service_pid": cmd.Process.Pid, "installed_commit": updated.Commit, "instances": 2,
			"running_version": updated.RunningVersion, "channels_preserved": true,
			"failed_candidate_rejected": true, "action_replaced": true, "restart_required": false,
			"interrupted_transfers_resolved":   true,
			"capability_gated_clipboard_image": true,
			"channel_audit":                    channelAudit,
		}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		name := "marketplace-live-plugin-update.json"
		if proxied {
			name = "marketplace-download-proxy.json"
		}
		if err := os.WriteFile(filepath.Join(dest, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func verifyChannelAudit(ctx context.Context, t *testing.T, client *api.Client, channel api.PeerStatus) []engineapi.AuditTraceDetail {
	t.Helper()
	off := false
	paused, err := client.UpdateChannel(ctx, channel.ID, api.ChannelUpdate{Revision: channel.Revision, AutoApply: &off})
	if err != nil || paused.AutoApply {
		t.Fatalf("channel policy change: %+v: %v", paused, err)
	}
	if err := client.RemoveChannel(ctx, channel.ID, channel.Revision); api.ReasonOf(err) != "conflict" {
		t.Fatalf("stale channel removal: %v", err)
	}
	if err := client.RemoveChannel(ctx, channel.ID, paused.Revision); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		page, err := client.ListAuditTraces(ctx, engineapi.AuditListQuery{Kind: "system"})
		if err != nil {
			t.Fatal(err)
		}
		var details []engineapi.AuditTraceDetail
		var added, changed, removed int
		for _, summary := range page.Traces {
			detail, err := client.GetAuditTrace(ctx, summary.TraceID)
			if err != nil {
				t.Fatal(err)
			}
			for _, step := range detail.Steps {
				if step.Meta == nil || step.Meta.TargetID != channel.ID {
					continue
				}
				switch step.Type {
				case "channel.added":
					added++
				case "channel.auto_apply_disabled":
					changed++
				case "channel.removed":
					removed++
				default:
					continue
				}
				details = append(details, detail)
			}
		}
		if added == 1 && changed == 1 && removed == 1 {
			data, err := json.Marshal(details)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{`"012345"`, "synthetic-group", "Synthetic group"} {
				if bytes.Contains(data, []byte(secret)) {
					t.Fatal("channel audit contains provider metadata outside the allowlist")
				}
			}
			return details
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("channel audit did not contain one record per committed change")
	return nil
}
