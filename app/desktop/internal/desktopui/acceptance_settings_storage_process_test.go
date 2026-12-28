package desktopui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Failure inventory: ledger inventory confused with disk usage; custom files
// counted or deleted; failed refresh reported as fresh; duplicate reads queued;
// native callback failure leaks private paths; reading mutates configuration;
// canceled or failed selection writes config; a saved or reset destination is
// lost on restart or takes effect in the current daemon generation.
// This scenario is specified before its production settings implementation.
func scenarioSettingsStorageProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	private, err := os.MkdirTemp("/tmp", "unic-storage-settings-")
	if err != nil {
		t.Fatal(err)
	}
	private, err = filepath.EvalSymlinks(private)
	if err != nil {
		t.Fatal(err)
	}
	checks := []string{}
	receipt := map[string]any{"native_ui": false, "renderer": false, "system_clipboard": false, "file_manager": false}
	defer func() {
		receipt["cleanup_passed"] = os.RemoveAll(private) == nil
		if receipt["cleanup_passed"] != true {
			t.Error("private state cleanup failed")
		}
		receipt["passed"] = !t.Failed()
		receipt["checks"] = checks
		if p := os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT"); p != "" {
			b, e := json.MarshalIndent(receipt, "", "  ")
			if e != nil {
				t.Error(e)
				return
			}
			if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
				t.Error(e)
				return
			}
			if e = os.WriteFile(p, b, 0600); e != nil {
				t.Error(e)
			}
		}
	}()
	exe := filepath.Join(private, "unicd")
	build := exec.CommandContext(ctx, "go", "build", "-race", "-tags", "unic_e2e", "-o", exe, "./app/service/cmd/unicd")
	build.Dir = root
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("production daemon build: %v\n%s", e, out)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(binary)
	receipt["unicd_sha256"] = hex.EncodeToString(hash[:])
	home := filepath.Join(private, "home")
	initial, err := engine.New(ctx, engine.Options{DataDir: home, MigrationMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = initial.Close(ctx); err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(home, "inbox", "file-cache", "user-owned-unknown")
	if err = os.MkdirAll(filepath.Dir(unknown), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(unknown, []byte("not a ledger payload"), 0600); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(private, "custom-inbox")
	if err = os.MkdirAll(custom, 0700); err != nil {
		t.Fatal(err)
	}
	customFile := filepath.Join(custom, "user-original")
	if err = os.WriteFile(customFile, []byte("preserve custom bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(home, "config.toml")
	downloads := filepath.Join(private, "Downloads")
	if err = os.Mkdir(downloads, 0o700); err != nil {
		t.Fatal(err)
	}
	configText := "[telemetry]\nenabled=false\n[sync]\nenabled=false\n[history]\nauto_cleanup=false\n"
	if err = os.WriteFile(configPath, []byte(configText), 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{}
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "UNIC_") {
			env = append(env, value)
		}
	}
	env = append(env, "UNIC_HOME="+home, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1", "UNIC_E2E_DOWNLOADS_DIR="+downloads)
	var proc *exec.Cmd
	var logs bytes.Buffer
	stop := func() {
		if proc == nil {
			return
		}
		if e := proc.Process.Signal(os.Interrupt); e != nil {
			t.Error("cannot signal owned service")
		}
		done := make(chan error, 1)
		go func() { done <- proc.Wait() }()
		var waitErr error
		forcedKill := false
		select {
		case waitErr = <-done:
		case <-time.After(10 * time.Second):
			t.Error("owned service shutdown exceeded budget")
			if killErr := proc.Process.Kill(); killErr != nil {
				if !errors.Is(killErr, os.ErrProcessDone) {
					t.Errorf("cannot force-stop owned service: %v", killErr)
				}
			} else {
				forcedKill = true
			}
			waitErr = <-done
		}
		if waitErr != nil {
			var exitErr *exec.ExitError
			if !forcedKill || !errors.As(waitErr, &exitErr) {
				t.Errorf("owned service shutdown failed: %v", waitErr)
			}
		}
		proc = nil
	}
	defer stop()
	client := api.NewClient(filepath.Join(home, "unic.sock"))
	start := func() {
		t.Helper()
		logs.Reset()
		proc = exec.CommandContext(ctx, exe)
		proc.Env = env
		proc.Stdout, proc.Stderr = &logs, &logs
		if e := proc.Start(); e != nil {
			t.Fatal(e)
		}
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if _, e := client.Status(ctx); e == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("owned service did not become ready")
	}
	start()
	desktop := fixtureDesktop(ctx, client)
	defer desktop.Close()
	d := desktop.d
	drain := func(ready func() bool) {
		t.Helper()
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for !ready() {
			select {
			case apply := <-fixtureSession(d.live).Results:
				apply()
			case <-deadline.C:
				t.Fatal("storage completion timed out")
			}
		}
	}
	d.settings.RefreshStorageUsage()
	d.settings.RefreshStorageUsage()
	drain(func() bool { return !d.live.Storage.Loading })
	if !d.live.Storage.Loaded || d.live.Storage.Failed || d.live.Storage.StoredBytes != 0 || d.live.Storage.ReservedBytes != 0 || d.live.Storage.FileCount != 0 {
		t.Fatal("initial cache inventory differs from the empty ledger")
	}
	state, err := client.Config(ctx)
	if err != nil || state.Config.Storage.Inbox != "" || state.ResolvedInbox != downloads {
		t.Fatalf("default downloads directory was not resolved: %v", err)
	}
	checks = append(checks, "real-service default downloads resolution, legacy cache ledger read and duplicate refresh coalescing")
	if got, e := os.ReadFile(unknown); e != nil || string(got) != "not a ledger payload" {
		t.Fatal("unknown user file changed")
	}
	if got, e := os.ReadFile(configPath); e != nil || string(got) != configText {
		t.Fatal("inventory changed configuration")
	}
	checks = append(checks, "unknown files ignored and preserved; read leaves config bytes intact")
	opened := 0
	desktop.SetStorageDirectoryOpener(func() error { opened++; return nil })
	d.settings.OpenStorageDirectory()
	drain(func() bool { return !d.live.Storage.Opening })
	if opened != 1 || d.live.Toasts.Has("storage-open") {
		t.Fatal("directory action did not invoke the host callback")
	}
	failure := &privateHostError{}
	desktop.SetStorageDirectoryOpener(func() error { return failure })
	d.settings.OpenStorageDirectory()
	drain(func() bool { return !d.live.Storage.Opening })
	if !d.live.Toasts.Has("storage-open") || failure.formatted.Load() {
		t.Fatal("directory failure missing or leaked private error")
	}
	checks = append(checks, "directory host callback and sanitized failure without file-manager launch")
	fixtureSession(d.live).Settings.Observe(state)
	d.live.Browse.Loaded = true
	for _, pickErr := range []error{nil, errors.New("private picker error")} {
		desktop.SetReceiveDirectoryPicker(func(string, string) (string, error) { return "", pickErr })
		d.settings.ChooseReceiveDirectory()
		drain(func() bool { return !d.live.Storage.Picking && !d.live.Busy })
		current, e := client.Config(ctx)
		if e != nil || current.Revision != state.Revision {
			t.Fatalf("canceled or failed selection changed configuration: %v", e)
		}
	}
	var pickerStart string
	desktop.SetReceiveDirectoryPicker(func(_, start string) (string, error) {
		pickerStart = start
		return custom, nil
	})
	d.settings.ChooseReceiveDirectory()
	drain(func() bool { return !d.live.Storage.Picking && !d.live.Busy })
	if pickerStart != state.ResolvedInbox {
		t.Fatal("picker did not use the active destination")
	}
	if saved := fixtureSession(d.live).Settings.Current(); saved.Config.Storage.Inbox != custom || saved.ResolvedInbox != state.ResolvedInbox || !slices.Contains(saved.RestartRequired, "storage.inbox") {
		t.Fatal("desktop did not publish the saved destination with restart pending")
	}
	stop()
	start()
	d.settings.RefreshStorageUsage()
	drain(func() bool { return !d.live.Storage.Loading })
	if !d.live.Storage.Loaded || d.live.Storage.StoredBytes != 0 || d.live.Storage.FileCount != 0 {
		t.Fatal("custom destination was counted as managed cache")
	}
	state, err = client.Config(ctx)
	if err != nil || filepath.Clean(state.ResolvedInbox) != custom {
		t.Fatalf("custom downloads directory was not resolved: %v", err)
	}
	if got, e := os.ReadFile(customFile); e != nil || string(got) != "preserve custom bytes" {
		t.Fatal("custom user file changed")
	}
	checks = append(checks, "directory selection saves the custom destination for the next service generation; cancellation and picker failure do not write")
	fixtureSession(d.live).Settings.Observe(state)
	d.settings.SetReceiveDirectory("")
	drain(func() bool { return !d.live.Busy })
	if saved := fixtureSession(d.live).Settings.Current(); saved.Config.Storage.Inbox != "" || saved.ResolvedInbox != custom || !slices.Contains(saved.RestartRequired, "storage.inbox") {
		t.Fatal("desktop did not save the default destination with restart pending")
	}
	stop()
	start()
	state, err = client.Config(ctx)
	if err != nil || state.Config.Storage.Inbox != "" || state.ResolvedInbox != downloads || len(state.RestartRequired) != 0 {
		t.Fatalf("default destination was not restored after restart: %v", err)
	}
	checks = append(checks, "reset restores the default destination after real service restart")
	// Failure inventory: a visible-page-only clear leaves older records; image
	// blobs or file references survive record removal; source/custom files are
	// unlinked; a completed clear reports success before the service is empty.
	for n := range 201 {
		_, e := client.Submit(ctx, api.SubmitInput{RequestID: "clear-history-text-" + strconv.Itoa(n), Snapshot: clip.Snapshot{
			Parts: []clip.Part{{Format: clip.Text, Data: []byte("clear history fixture " + strconv.Itoa(n))}},
		}})
		if e != nil {
			t.Fatal(e)
		}
	}
	var imageBytes bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 600, 600))
	seed := uint32(1)
	for y := range 600 {
		for x := range 600 {
			seed = seed*1664525 + 1013904223
			img.Set(x, y, color.RGBA{R: byte(seed >> 24), G: byte(seed >> 16), B: byte(seed >> 8), A: 255})
		}
	}
	if e := png.Encode(&imageBytes, img); e != nil {
		t.Fatal(e)
	}
	if imageBytes.Len() <= 256<<10 {
		t.Fatal("image fixture did not require an owned blob")
	}
	for _, input := range []api.SubmitInput{
		{RequestID: "clear-history-image", Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: imageBytes.Bytes()}}}},
		{RequestID: "clear-history-file", Snapshot: clip.Snapshot{Files: []clip.File{{Name: "user-original", Path: customFile, Size: int64(len("preserve custom bytes"))}}}},
	} {
		if _, e := client.Submit(ctx, input); e != nil {
			t.Fatal(e)
		}
	}
	page, err := client.QueryHistory(ctx, api.HistoryQuery{Limit: 200})
	if err != nil || len(page.Items) != 200 || page.NextCursor == "" {
		t.Fatalf("expected a full first page before clear, got %d: %v", len(page.Items), err)
	}
	blobsBefore, err := os.ReadDir(filepath.Join(home, "history"))
	if err != nil || len(blobsBefore) == 0 {
		t.Fatalf("expected app-owned history blob before clear: %v", err)
	}
	deleted, total, err := historyapp.ClearSnapshot(ctx, client)
	if err != nil || deleted != 203 || total != 203 {
		t.Fatalf("clear result deleted=%d total=%d err=%v", deleted, total, err)
	}
	page, err = client.QueryHistory(ctx, api.HistoryQuery{Limit: 200})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("history remains after clear: %d, %v", len(page.Items), err)
	}
	blobsAfter, err := os.ReadDir(filepath.Join(home, "history"))
	if err != nil || len(blobsAfter) != 0 {
		t.Fatalf("owned history blob remains after clear: %d, %v", len(blobsAfter), err)
	}
	if got, e := os.ReadFile(customFile); e != nil || string(got) != "preserve custom bytes" {
		t.Fatal("clear changed a user-owned file")
	}
	checks = append(checks, "all text, image and file-reference history removed; owned image blob reclaimed; custom source preserved")
	stop()
	d.settings.RefreshStorageUsage()
	drain(func() bool { return !d.live.Storage.Loading })
	if !d.live.Storage.Failed || !d.live.Storage.Loaded {
		t.Fatal("failed refresh lost prior sample or reported fresh success")
	}
	checks = append(checks, "unavailable service exposes refresh failure with previous sample retained")
}
