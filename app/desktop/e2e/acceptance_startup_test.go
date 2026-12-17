// Package e2e verifies desktop startup through real processes without opening a GUI.
package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

type child struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error
	log  string
}

func scenarioStartupProcesses(t *testing.T) {
	root, err := filepath.Abs("../../..")
	must(t, err)
	artifacts := os.Getenv("UNIC_DESKTOP_E2E_CASE_PRIVATE")
	if artifacts == "" {
		artifacts = t.TempDir()
	}
	artifacts, err = filepath.Abs(artifacts)
	must(t, err)
	must(t, os.MkdirAll(filepath.Join(artifacts, "bin"), 0700))
	checks := []string{}
	manifest := map[string]any{"status": "running", "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
		"gui_launched": false, "native_login_tested": false, "native_visual_tested": false,
		"normal_mode_host": "nonvisual executable using production lifecycle package", "login_host": "file-backed OS fixture", "race": true}
	source := sourceHashes(t, root)
	manifest["source_sha256"] = source
	binaries := map[string]string{}
	manifest["binary_sha256"] = binaries
	defer func() {
		manifest["checks"] = checks
		unchanged := reflect.DeepEqual(source, sourceHashes(t, root))
		manifest["source_unchanged"] = unchanged
		if !unchanged {
			t.Error("source changed during acceptance")
		}
		manifest["status"] = "passed"
		if t.Failed() {
			manifest["status"] = "failed"
		}
		raw, _ := json.MarshalIndent(manifest, "", "  ")
		must(t, os.WriteFile(filepath.Join(artifacts, "manifest.json"), raw, 0600))
	}()
	bin := filepath.Join(artifacts, "bin")
	maps.Copy(binaries, buildDesktopPair(t, root, bin, "", "unic_e2e", true))
	for _, target := range []struct{ name, source string }{
		{"unicd", "./app/service/cmd/unicd"}, {"unic", "./app/service/cmd/unic"},
		{"owner", "./app/desktop/internal/lifecycle/testdata/owner.go"},
	} {
		path := filepath.Join(bin, target.name)
		cmd := exec.Command("go", "build", "-race", "-tags", "unic_e2e", "-o", path, target.source)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("build %s: %v\n%s", target.name, err, out)
		}
		binaries[target.name] = hash(t, path)
	}
	base, err := os.MkdirTemp("", "uc-start-")
	must(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	base, err = filepath.EvalSymlinks(base)
	must(t, err)
	autostartRegistry := filepath.Join(base, "cli-login")
	envFor := func(home string) []string {
		env := []string{}
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, "UNIC_HOME=") && !strings.HasPrefix(entry, "UNIC_SOCK=") {
				env = append(env, entry)
			}
		}
		discovery := filepath.Join(base, "discovery")
		return append(env, "UNIC_HOME="+home, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1",
			"UNIC_E2E_SERVICE_AUTOSTART="+autostartRegistry,
			"HOME="+discovery, "USERPROFILE="+discovery, "APPDATA="+filepath.Join(discovery, "roaming"),
			"LOCALAPPDATA="+filepath.Join(discovery, "local"), "XDG_CONFIG_HOME="+filepath.Join(discovery, "config"),
			"XDG_DATA_HOME="+filepath.Join(discovery, "data"), "UC_PROFILE=")
	}
	launchCount := 0
	launch := func(home, name string, args ...string) *child {
		t.Helper()
		launchCount++
		logPath := filepath.Join(artifacts, fmt.Sprintf("%02d-%s.log", launchCount, name))
		log, err := os.Create(logPath)
		must(t, err)
		p := &child{cmd: exec.Command(filepath.Join(bin, name), args...), done: make(chan struct{}), log: logPath}
		p.cmd.Env = envFor(home)
		p.cmd.Stdout, p.cmd.Stderr = log, log
		must(t, p.cmd.Start())
		go func() { p.err = p.cmd.Wait(); _ = log.Close(); close(p.done) }()
		t.Cleanup(func() {
			_ = p.cmd.Process.Kill()
			select {
			case <-p.done:
			case <-time.After(5 * time.Second):
			}
		})
		return p
	}
	run := func(home, name string, args ...string) ([]byte, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(bin, name), args...)
		cmd.Env = envFor(home)
		return cmd.CombinedOutput()
	}
	success := func(home, name string, args ...string) []byte {
		t.Helper()
		out, err := run(home, name, args...)
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return out
	}
	home := filepath.Join(base, "a")
	other := filepath.Join(base, "b")
	for _, dir := range []string{home, other} {
		must(t, os.MkdirAll(dir, 0700))
		must(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[telemetry]\nenabled=false\n"), 0600))
		out, err := run(dir, "unic", "status", "--json")
		exit, ok := err.(*exec.ExitError)
		var refusal map[string]any
		if !ok || exit.ExitCode() != 6 || json.Unmarshal(out, &refusal) != nil || refusal["reason"] != "migration_required" {
			t.Fatalf("uninitialized lifecycle fixture did not refuse business work: %v %s", err, out)
		}
		for _, name := range []string{"unic.db", "unic.sock", "cli-migration.json"} {
			if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				t.Fatalf("migration refusal created %s", name)
			}
		}
		var initialized map[string]any
		must(t, json.Unmarshal(success(dir, "unic", "migrate", "--initialize-empty", "--json"), &initialized))
		if initialized["status"] != "complete" || initialized["outcome"] != "no_source" {
			t.Fatalf("lifecycle fixture initialization incomplete: %v", initialized)
		}
	}
	checks = append(checks, "two isolated lifecycle profiles refuse business work before explicit production CLI initialization")
	c := api.NewClient(filepath.Join(home, "unic.sock"))
	b := api.NewClient(filepath.Join(other, "unic.sock"))
	// Clean up services created by short-lived lightweight launchers even when an assertion fails.
	t.Cleanup(func() {
		for _, client := range []*api.Client{c, b} {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			v, err := client.Service(ctx)
			if err == nil && (v.Directory == home || v.Directory == other) {
				_ = client.StopService(ctx, v.ID)
				for ctx.Err() == nil {
					if _, err := os.Stat(client.Path); os.IsNotExist(err) {
						break
					}
					time.Sleep(50 * time.Millisecond)
				}
			}
			cancel()
		}
	})
	instance := func(c *api.Client, match func(servicelifecycle.Instance) bool) servicelifecycle.Instance {
		t.Helper()
		var result servicelifecycle.Instance
		eventually(t, func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			var err error
			result, err = c.Service(ctx)
			return err == nil && match(result)
		})
		return result
	}
	stopped := func(c *api.Client) {
		t.Helper()
		eventually(t, func() bool { _, err := os.Stat(c.Path); return os.IsNotExist(err) })
	}
	quit := func(p *child) {
		t.Helper()
		must(t, p.cmd.Process.Signal(os.Interrupt))
		select {
		case <-p.done:
			if p.err != nil {
				raw, _ := os.ReadFile(p.log)
				t.Fatalf("owner exited with %v\n%s", p.err, raw)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("owner failed to exit")
		}
	}
	// The exclusive owner pipe can release one existing generation without
	// restarting Engine. The same stdin EOF still protects crash shutdown.
	releaseHome := filepath.Join(base, "released")
	must(t, os.MkdirAll(releaseHome, 0700))
	must(t, os.WriteFile(filepath.Join(releaseHome, "config.toml"), []byte("[telemetry]\nenabled=false\n"), 0600))
	success(releaseHome, "unic", "migrate", "--initialize-empty", "--json")
	releaseClient := api.NewClient(filepath.Join(releaseHome, "unic.sock"))
	releaseRead, releaseWrite, err := os.Pipe()
	must(t, err)
	t.Cleanup(func() { _ = releaseRead.Close(); _ = releaseWrite.Close() })
	releaseLog, err := os.Create(filepath.Join(artifacts, "owner-release.log"))
	must(t, err)
	releaseChild := &child{cmd: exec.Command(filepath.Join(bin, "unicd"), "--desktop-owned"), done: make(chan struct{})}
	releaseChild.cmd.Env = envFor(releaseHome)
	releaseChild.cmd.Stdin = releaseRead
	releaseChild.cmd.Stdout = releaseLog
	releaseChild.cmd.Stderr = releaseLog
	must(t, releaseChild.cmd.Start())
	_ = releaseRead.Close()
	go func() { releaseChild.err = releaseChild.cmd.Wait(); _ = releaseLog.Close(); close(releaseChild.done) }()
	t.Cleanup(func() {
		_ = releaseChild.cmd.Process.Kill()
		select {
		case <-releaseChild.done:
		case <-time.After(5 * time.Second):
		}
	})
	releasedBefore := instance(releaseClient, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeDesktop })
	success(releaseHome, "unic", "send", "--to", "all", "--request-id", "release-e2e", "history survives owner release")
	var releaseSubmission engine.SubmissionResult
	must(t, json.Unmarshal(success(releaseHome, "unic", "dev", "submission", "release-e2e"), &releaseSubmission))
	if releaseSubmission.HistoryID == "" {
		t.Fatal("release submission did not commit history")
	}
	_, err = releaseWrite.Write([]byte("unic-desktop-release-standalone-v1\n"))
	must(t, err)
	must(t, releaseWrite.Close())
	releasedAfter := instance(releaseClient, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeStandalone })
	if releasedAfter.ID != releasedBefore.ID || releasedAfter.PID != releasedBefore.PID || releasedAfter.Directory != releasedBefore.Directory {
		t.Fatal("owner release replaced the service generation")
	}
	releaseHistory := success(releaseHome, "unic", "history", "show", string(releaseSubmission.HistoryID))
	if !bytes.Contains(releaseHistory, []byte("history survives owner release")) {
		t.Fatal("owner release lost durable history")
	}
	manifest["owner_release_before"] = releasedBefore
	manifest["owner_release_after"] = releasedAfter
	checks = append(checks, "exclusive owner release preserves service generation/PID and history after pipe EOF")
	ctxRelease, cancelRelease := context.WithTimeout(context.Background(), 5*time.Second)
	must(t, releaseClient.StopService(ctxRelease, releasedAfter.ID))
	cancelRelease()
	stopped(releaseClient)

	// Exercise the public owner handle, including repeated Detach and Stop
	// after acknowledgement. The fixture exits immediately after releasing.
	var detachedReceipt struct{ Before, After servicelifecycle.Instance }
	must(t, json.Unmarshal(success(releaseHome, "owner", "--detach"), &detachedReceipt))
	if detachedReceipt.Before.ID != detachedReceipt.After.ID || detachedReceipt.Before.PID != detachedReceipt.After.PID || detachedReceipt.Before.Directory != detachedReceipt.After.Directory || detachedReceipt.Before.Mode != servicelifecycle.ModeDesktop || detachedReceipt.After.Mode != servicelifecycle.ModeStandalone || detachedReceipt.After.Retiring {
		t.Fatal("Detach changed identity or failed standalone ownership")
	}
	instance(releaseClient, func(v servicelifecycle.Instance) bool {
		return v.ID == detachedReceipt.Before.ID && v.PID == detachedReceipt.Before.PID && v.Mode == servicelifecycle.ModeStandalone
	})
	manifest["process_detach"] = detachedReceipt
	checks = append(checks, "Process.Detach is one-way, repeatable by query, and Stop after detach never terminates the released generation")
	ctxRelease, cancelRelease = context.WithTimeout(context.Background(), 5*time.Second)
	must(t, releaseClient.StopService(ctxRelease, detachedReceipt.After.ID))
	cancelRelease()
	stopped(releaseClient)

	for _, badMarker := range []string{"wrong-marker", "unic-desktop-release-standalone-v1", "unic-desktop-release-standalone-v1\nextra"} {
		read, write, err := os.Pipe()
		must(t, err)
		rawOwner := exec.Command(filepath.Join(bin, "unicd"), "--desktop-owned")
		rawOwner.Env = envFor(releaseHome)
		rawOwner.Stdin = read
		must(t, rawOwner.Start())
		_ = read.Close()
		ended := make(chan error, 1)
		go func() { ended <- rawOwner.Wait() }()
		t.Cleanup(func() { _ = write.Close(); _ = rawOwner.Process.Kill() })
		original := instance(releaseClient, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeDesktop })
		_, writeErr := write.Write([]byte(badMarker))
		must(t, writeErr)
		must(t, write.Close())
		select {
		case err := <-ended:
			must(t, err)
		case <-time.After(15 * time.Second):
			_ = rawOwner.Process.Kill()
			t.Fatal("invalid release marker kept desktop-owned service alive")
		}
		stopped(releaseClient)
		exited(t, original.PID)
	}
	checks = append(checks, "wrong, truncated and extra-byte owner release markers still retire the owned service")

	launch(home, "unicd")
	old := instance(c, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeStandalone })
	launch(other, "unicd")
	unrelated := instance(b, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeStandalone })
	normal := launch(home, "owner")
	owned := instance(c, func(v servicelifecycle.Instance) bool {
		return v.Mode == servicelifecycle.ModeDesktop && v.ID != old.ID
	})
	manifest["normal_owner_pid"] = normal.cmd.Process.Pid
	manifest["normal_service_pid"] = owned.PID
	// Readiness must include working Engine operations, not only a process or socket.
	var submission engine.SubmissionResult
	success(home, "unic", "send", "--to", "all", "--request-id", "startup-e2e", "persist through mode switch")
	must(t, json.Unmarshal(success(home, "unic", "dev", "submission", "startup-e2e"), &submission))
	if submission.HistoryID == "" {
		t.Fatal("submission has no durable history identity")
	}
	success(home, "unic", "config", "set", "desktop.start_in_background", "true")
	success(home, "unic", "config", "set", "desktop.mode", `"lightweight"`)
	cfg := success(home, "unic", "config", "--json")
	if !bytes.Contains(cfg, []byte(`"start_in_background":true`)) && !bytes.Contains(cfg, []byte(`"start_in_background": true`)) {
		t.Fatalf("desktop settings missing: %s", cfg)
	}
	success(home, "unic", "config", "set", "desktop.launch_at_login", "true")
	if out, err := run(home, "unic", "config", "set", "desktop.mode", `"invalid"`); err == nil {
		t.Fatalf("invalid mode accepted: %s", out)
	}
	if out, err := run(home, "owner", "--lightweight"); err == nil {
		t.Fatalf("lightweight adopted a GUI-owned service: %s", out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	if err := c.StopService(ctx, old.ID); err == nil {
		t.Fatal("stale generation stopped replacement")
	}
	cancel()
	instance(c, func(v servicelifecycle.Instance) bool { return v.ID == owned.ID })
	checks = append(checks, "normal startup replaces existing service and admits Engine submissions", "strict desktop config persists through CLI; invalid mode rejected", "stale shutdown generation rejected", "lightweight refuses a live normal-mode owner")
	quit(normal)
	stopped(c)
	exited(t, owned.PID)
	instance(b, func(v servicelifecycle.Instance) bool { return v.ID == unrelated.ID })
	checks = append(checks, "normal owner signal stops owned service without touching another profile")

	success(home, "owner", "--lightweight") // Legacy service-only primitive fixture; new tray behavior is covered by desktop-processes.
	light := instance(c, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeStandalone })
	success(home, "owner", "--lightweight")
	instance(c, func(v servicelifecycle.Instance) bool { return v.ID == light.ID })
	history := success(home, "unic", "history", "show", string(submission.HistoryID))
	if !bytes.Contains(history, []byte("persist through mode switch")) {
		t.Fatal("history was lost across service replacement")
	}
	checks = append(checks, "legacy service-only lifecycle fixture exits and leaves one usable standalone service")

	normal = launch(home, "owner")
	owned = instance(c, func(v servicelifecycle.Instance) bool {
		return v.Mode == servicelifecycle.ModeDesktop && v.ID != light.ID
	})
	manifest["crash_service_pid"] = owned.PID
	must(t, normal.cmd.Process.Kill())
	<-normal.done
	stopped(c)
	exited(t, owned.PID)
	checks = append(checks, "abrupt normal owner death closes the parent pipe and stops unicd")
	normal = launch(home, "owner")
	owned = instance(c, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeDesktop })
	must(t, normal.cmd.Process.Kill())
	<-normal.done
	success(home, "owner", "--lightweight")
	instance(c, func(v servicelifecycle.Instance) bool {
		return v.Mode == servicelifecycle.ModeStandalone && v.ID != owned.ID
	})
	exited(t, owned.PID)
	checks = append(checks, "immediate lightweight restart after owner death waits for service retirement")

	// Standalone operation and configuration validation must not require a desktop.
	success(home, "owner", "--lightweight")
	light = instance(c, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeStandalone })
	raw, err := os.ReadFile(filepath.Join(home, "config.toml"))
	must(t, err)
	must(t, os.WriteFile(filepath.Join(home, "config.toml"), append(raw, []byte("\n[unexpected]\nkey = true\n")...), 0600))
	if out, err := run(home, "owner", "--lightweight"); err == nil {
		t.Fatalf("invalid config accepted: %s", out)
	}
	instance(c, func(v servicelifecycle.Instance) bool { return v.ID == light.ID })
	must(t, os.WriteFile(filepath.Join(home, "config.toml"), raw, 0600))
	checks = append(checks, "invalid startup config leaves an existing service untouched")
	// A service failure ends its normal owner; the owner does not reconnect to a new generation.
	normal = launch(home, "owner")
	owned = instance(c, func(v servicelifecycle.Instance) bool {
		return v.Mode == servicelifecycle.ModeDesktop && v.ID != light.ID
	})
	eventually(t, func() bool {
		raw, err := os.ReadFile(normal.log)
		return err == nil && bytes.Contains(raw, []byte("ready"))
	})
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	must(t, c.StopService(ctx, owned.ID))
	cancel()
	select {
	case <-normal.done:
		must(t, normal.err)
	case <-time.After(20 * time.Second):
		t.Fatal("normal owner outlived its service")
	}
	stopped(c)
	exited(t, owned.PID)
	success(home, "owner", "--lightweight")
	light = instance(c, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeStandalone })
	checks = append(checks, "normal owner exits when its service terminates")
	// A lightweight launcher must not adopt or replace a CLI-temporary generation (0021 C18b).
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	must(t, c.StopService(ctx, light.ID))
	cancel()
	stopped(c)
	exited(t, light.PID)
	watcher := launch(home, "unic", "dev", "watch")
	temporary := instance(c, func(v servicelifecycle.Instance) bool {
		return v.Mode == servicelifecycle.ModeCLITemporary && v.Leases == 1
	})
	refused, err := run(home, "owner", "--lightweight")
	if err == nil || !bytes.Contains(refused, []byte("temporary service")) {
		t.Fatalf("lightweight did not refuse a temporary generation: %v %s", err, refused)
	}
	instance(c, func(v servicelifecycle.Instance) bool { return v.ID == temporary.ID && v.Leases == 1 })
	must(t, watcher.cmd.Process.Signal(os.Interrupt))
	select {
	case <-watcher.done:
	case <-time.After(20 * time.Second):
		t.Fatal("watch outlived its interrupt")
	}
	stopped(c)
	exited(t, temporary.PID)
	success(home, "owner", "--lightweight")
	light = instance(c, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeStandalone })
	checks = append(checks, "lightweight launcher refuses a CLI-temporary generation and leaves it with its user")
	// Missing sibling must be detected before stopping an existing service.
	must(t, os.Rename(filepath.Join(bin, "unicd"), filepath.Join(bin, "unicd.saved")))
	if out, err := run(home, "owner"); err == nil {
		t.Fatalf("missing sibling accepted: %s", out)
	}
	must(t, os.Rename(filepath.Join(bin, "unicd.saved"), filepath.Join(bin, "unicd")))
	instance(c, func(v servicelifecycle.Instance) bool { return v.ID == light.ID })
	checks = append(checks, "missing sibling daemon does not stop the running service")
	// Validate the directory before allowing any shutdown through a socket override.
	mismatch := exec.Command(filepath.Join(bin, "owner"))
	mismatch.Env = append(envFor(other), "UNIC_SOCK="+c.Path)
	if out, err := mismatch.CombinedOutput(); err == nil {
		t.Fatalf("mismatched profile accepted: %s", out)
	}
	instance(c, func(v servicelifecycle.Instance) bool { return v.ID == light.ID })
	instance(b, func(v servicelifecycle.Instance) bool { return v.ID == unrelated.ID })
	checks = append(checks, "socket/profile mismatch cannot stop either service")

	// Separate processes exercise persistent intent, external disable and explicit retry.
	success(home, "owner", "--login", "--requested")
	must(t, os.Remove(filepath.Join(home, "native-login")))
	out := success(home, "owner", "--login", "--requested")
	if !bytes.Contains(out, []byte("enabled=false")) {
		t.Fatal("external disable was reversed")
	}
	success(home, "owner", "--login", "--requested", "--retry")
	success(home, "owner", "--login")
	if out, err := run(home, "owner", "--login", "--requested", "--fail"); err == nil {
		t.Fatalf("native error swallowed: %s", out)
	}
	success(home, "owner", "--login", "--requested")
	checks = append(checks, "file-backed login fixture: enable, external disable preserved, explicit retry, disable, failure and retry")

	for _, client := range []*api.Client{c, b} {
		v := instance(client, func(servicelifecycle.Instance) bool { return true })
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		must(t, client.StopService(ctx, v.ID))
		cancel()
		stopped(client)
	}
	checks = append(checks, "standalone service shuts down through generation-scoped IPC")

	cliAutostart := func(dir, action string) map[string]any {
		t.Helper()
		var state map[string]any
		must(t, json.Unmarshal(success(dir, "unic", "service", action, "--json"), &state))
		return state
	}
	for _, args := range [][]string{{"service", "--help"}, {"service", "enable", "--help"}, {"help", "service status"}} {
		if out := success(home, "unic", args...); !bytes.Contains(out, []byte("unic service enable")) {
			t.Fatalf("unexpected service help for %v: %s", args, out)
		}
	}
	stopService := func(client *api.Client, id string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		must(t, client.StopService(ctx, id))
		stopped(client)
	}
	if state := cliAutostart(home, "status"); state["registered"] != false || state["running"] != false {
		t.Fatalf("cold login status: %v", state)
	}
	uninitialized := filepath.Join(base, "uninitialized")
	if state := cliAutostart(uninitialized, "status"); state["registered"] != false || state["running"] != false {
		t.Fatalf("status in an uninitialized profile: %v", state)
	}
	cliAutostart(uninitialized, "disable")
	if out, err := run(uninitialized, "unic", "service", "enable"); err == nil {
		t.Fatalf("autostart enabled for an uninitialized profile: %s", out)
	}
	must(t, os.MkdirAll(autostartRegistry, 0700))
	rejectInstall := filepath.Join(autostartRegistry, "reject-install")
	must(t, os.WriteFile(rejectInstall, nil, 0600))
	if out, err := run(home, "unic", "service", "enable"); err == nil {
		t.Fatalf("OS registration rejection was swallowed: %s", out)
	}
	must(t, os.Remove(rejectInstall))
	if state := cliAutostart(home, "status"); state["registered"] != false {
		t.Fatalf("failed registration left an entry: %v", state)
	}
	rejectVerification := filepath.Join(autostartRegistry, "reject-verification")
	must(t, os.WriteFile(rejectVerification, nil, 0600))
	if out, err := run(home, "unic", "service", "enable"); err == nil {
		t.Fatalf("OS verification rejection was swallowed: %s", out)
	}
	must(t, os.Remove(rejectVerification))
	if state := cliAutostart(home, "status"); state["registered"] != false {
		t.Fatalf("failed verification left an entry: %v", state)
	}
	configPath := filepath.Join(home, "config.toml")
	validConfig, err := os.ReadFile(configPath)
	must(t, err)
	const privateValue = "/e2e-private-value"
	must(t, os.WriteFile(configPath, []byte("[desktop]\ntray_icon = \""+privateValue+"\"\n"), 0600))
	out, err = run(home, "unic", "service", "enable", "--json")
	must(t, os.WriteFile(configPath, validConfig, 0600))
	if err == nil || bytes.Contains(out, []byte(privateValue)) {
		t.Fatal("invalid configuration did not fail safely")
	}
	for _, dir := range []string{home, home, other} {
		state := cliAutostart(dir, "enable")
		if state["enabled"] != true || state["registered"] != true || state["running"] != false ||
			state["directory"] != dir || state["target"] != filepath.Join(bin, "unicd") {
			t.Fatalf("unexpected login registration: %v", state)
		}
	}
	entries, err := os.ReadDir(autostartRegistry)
	must(t, err)
	if len(entries) != 2 {
		t.Fatalf("expected one CLI entry per profile, got %d", len(entries))
	}
	moved := filepath.Join(artifacts, "install with spaces")
	must(t, os.MkdirAll(moved, 0700))
	for _, name := range []string{"unic", "unicd"} {
		must(t, os.Link(filepath.Join(bin, name), filepath.Join(moved, name)))
	}
	enableMoved := func() ([]byte, error) {
		movedCLI := exec.Command(filepath.Join(moved, "unic"), "service", "enable")
		movedCLI.Env = envFor(home)
		return movedCLI.CombinedOutput()
	}
	must(t, os.WriteFile(rejectVerification, []byte(filepath.Join(moved, "unicd")), 0600))
	if output, err := enableMoved(); err == nil {
		t.Fatalf("unverified installation move succeeded: %s", output)
	}
	must(t, os.Remove(rejectVerification))
	if state := cliAutostart(home, "status"); state["target"] != filepath.Join(bin, "unicd") || state["enabled"] != true {
		t.Fatalf("failed installation move did not restore the original entry: %v", state)
	}
	if output, err := enableMoved(); err != nil {
		t.Fatalf("enable from moved installation: %v\n%s", err, output)
	}
	if state := cliAutostart(home, "status"); state["target"] != filepath.Join(moved, "unicd") {
		t.Fatalf("old target survived registration update: %v", state)
	}
	cliAutostart(home, "enable")
	checks = append(checks, "CLI login registration is idempotent, profile-scoped, read-only on status, and fails without an entry")
	checks = append(checks, "enabling from a moved installation with spaces updates the registered binary path")

	loginResults := map[string]servicelifecycle.Instance{}
	manifest["cli_login_instances"] = loginResults
	for _, order := range []string{"cli-first", "desktop-first", "concurrent"} {
		var owner, loginJob *child
		var first servicelifecycle.Instance
		switch order {
		case "cli-first":
			loginJob = launch(other, "unicd", "--login", home)
			first = instance(c, func(v servicelifecycle.Instance) bool { return v.PID == loginJob.cmd.Process.Pid })
			owner = launch(home, "owner", "--acquire")
		case "desktop-first":
			owner = launch(home, "owner", "--acquire")
			first = instance(c, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeStandalone })
			loginJob = launch(other, "unicd", "--login", home)
		case "concurrent":
			owner = launch(home, "owner", "--acquire")
			loginJob = launch(other, "unicd", "--login", home)
		}
		eventually(t, func() bool {
			log, _ := os.ReadFile(owner.log)
			return bytes.Contains(log, []byte("owned=false"))
		})
		ready := instance(c, func(v servicelifecycle.Instance) bool {
			return v.Mode == servicelifecycle.ModeStandalone && v.Directory == home
		})
		if first.ID != "" && (ready.ID != first.ID || ready.PID != first.PID) {
			t.Fatalf("%s: second launch replaced the running service", order)
		}
		if ready.PID != loginJob.cmd.Process.Pid {
			select {
			case <-loginJob.done:
				must(t, loginJob.err)
			case <-time.After(10 * time.Second):
				t.Fatal("redundant login entry did not exit successfully")
			}
		}
		quit(owner)
		retained := instance(c, func(v servicelifecycle.Instance) bool { return v.ID == ready.ID && v.PID == ready.PID })
		success(home, "unic", "history", "list")
		if state := cliAutostart(home, "status"); state["running"] != true || state["enabled"] != true {
			t.Fatalf("service not available after Desktop exit: %v", state)
		}
		loginResults[order] = retained
		stopService(c, retained.ID)
	}
	checks = append(checks, "CLI-first, Desktop-first, and concurrent login launches retain one ready service generation after Desktop exits")

	badSocket, err := net.Listen("unix", c.Path)
	must(t, err)
	badService := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})}
	go func() { _ = badService.Serve(badSocket) }()
	t.Cleanup(func() { _ = badService.Close() })
	if state := cliAutostart(home, "status"); state["running"] != nil || state["runtime_error"] == nil || state["enabled"] != true {
		t.Fatalf("registration status depends on an unavailable service: %v", state)
	}
	if out, err := run(home, "unicd", "--login", home); err == nil {
		t.Fatalf("login launch accepted an unknown socket listener: %s", out)
	}
	state := cliAutostart(home, "disable")
	if state["running"] != nil || state["registered"] != false {
		t.Fatalf("unavailable service blocked disabling login startup: %v", state)
	}
	must(t, badService.Close())
	stopped(c)
	checks = append(checks, "status and disable work with an unavailable service while login leaves the unknown listener alone")
	for range 2 {
		if state := cliAutostart(home, "disable"); state["registered"] != false || state["enabled"] != false {
			t.Fatalf("entry survived disable: %v", state)
		}
	}
	if state := cliAutostart(other, "status"); state["registered"] != true || state["enabled"] != true {
		t.Fatalf("unrelated registration was changed: %v", state)
	}
	fallback := launch(home, "owner", "--acquire")
	desktopOwned := instance(c, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeDesktop })
	cliAutostart(home, "enable")
	success(home, "unicd", "--login", home)
	must(t, os.WriteFile(rejectVerification, nil, 0600))
	quit(fallback)
	must(t, os.Remove(rejectVerification))
	instance(c, func(v servicelifecycle.Instance) bool {
		return v.Mode == servicelifecycle.ModeStandalone && v.ID == desktopOwned.ID && v.PID == desktopOwned.PID
	})
	cliAutostart(home, "disable")
	stopService(c, desktopOwned.ID)
	checks = append(checks, "the login entry's reuse receipt retains the same Desktop-owned generation when registration cannot be inspected at Quit")
	fallback = launch(home, "owner", "--acquire")
	instance(c, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeDesktop })
	eventually(t, func() bool {
		log, _ := os.ReadFile(fallback.log)
		return bytes.Contains(log, []byte("owned=true"))
	})
	quit(fallback)
	stopped(c)
	checks = append(checks, "disabling CLI login leaves the other profile registered and restores Desktop-owned fallback lifetime")
	for _, dir := range []string{artifacts, home, other} {
		entries, err := os.ReadDir(dir)
		must(t, err)
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".log") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			must(t, err)
			if bytes.Contains(raw, []byte("DATA RACE")) {
				t.Fatalf("race in %s", entry.Name())
			}
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func eventually(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(35 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("process state did not converge")
}
func hash(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	must(t, err)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func sourceHashes(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	for _, dir := range []string{"app/desktop", "app/service", "engine", "internal", "plugin"} {
		must(t, filepath.WalkDir(filepath.Join(root, dir), func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			if filepath.Ext(path) != ".go" {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			result[filepath.ToSlash(rel)] = hash(t, path)
			return nil
		}))
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		result[name] = hash(t, filepath.Join(root, name))
	}
	return result
}

// Unix process state distinguishes an exited process from a removed socket.
func exited(t *testing.T, pid int) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	eventually(t, func() bool {
		out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "stat=").Output()
		return err != nil || strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
	})
}
