package desktopui

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	"github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func settingsService(t *testing.T) (context.Context, *api.Client, string, func(string, func() bool)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	private, err := os.MkdirTemp("", "ext-settings-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(private); err != nil {
			t.Error(err)
		}
	})
	private, err = filepath.EvalSymlinks(private)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(private, "home")
	seed, err := engine.New(ctx, engine.Options{DataDir: home, MigrationMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(ctx); err != nil {
		t.Fatal(err)
	}
	config := "[telemetry]\nenabled=false\n[sync]\nenabled=false\n[external_api]\nlisten=\"" + addr + "\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	root := "../../../.."
	exe := filepath.Join(private, "unicd.exe")
	build := exec.CommandContext(ctx, "go", "build", "-o", exe, "./app/service/cmd/unicd")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build service: %v\n%s", err, out)
	}
	sock := filepath.Join(private, "unic.sock")
	env := slices.DeleteFunc(os.Environ(), func(value string) bool { return strings.HasPrefix(value, "UNIC_") })
	env = append(env, "UNIC_HOME="+home, "UNIC_SOCK="+sock, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
	cmd := exec.CommandContext(ctx, exe)
	cmd.Env = env
	log, err := os.Create(filepath.Join(os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"), "unicd.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	client := api.NewClient(sock)
	wait := func(label string, check func() bool) {
		t.Helper()
		until := time.Now().Add(15 * time.Second)
		for time.Now().Before(until) {
			if check() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timeout: %s", label)
	}
	wait("production service", func() bool { _, err := client.Config(ctx); return err == nil })
	return ctx, client, addr, wait
}

// Failure inventory: the settings page is missing, the default opens a port,
// a saved switch does not reach the listener, permission edits flicker or move
// other switches, a second click saves while busy, the old switch value appears
// after save, or the configured permissions are lost on reopen.
func scenarioSettingsExternalAPI(t *testing.T) {
	ctx, client, addr, wait := settingsService(t)
	portOpen := func() bool {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}
	if portOpen() {
		t.Fatal("default configuration opened the port")
	}
	desktop := fixtureDesktop(ctx, client)
	defer desktop.Close()
	d := desktop.d
	d.page = "settings"
	d.settings.Select("general")
	view := ui.NewTesterWith(func() { d.view() }, 1100, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	wait("settings loaded", func() bool { view.Frame(); return d.live.Browse.Loaded })
	if err := view.Click("外部接口"); err != nil {
		t.Fatal(err)
	}
	switchNode := func(label string) ui.AccessInfo {
		t.Helper()
		node, ok := view.AccessByRole(ui.RoleSwitch, label)
		if !ok || node.Offscreen || node.Bounds.W <= 0 {
			t.Fatalf("expected a visible switch for %q", label)
		}
		return node
	}
	clickSwitch := func(label string) {
		t.Helper()
		bounds := switchNode(label).Bounds
		view.Advance(500 * time.Millisecond)
		view.ClickAt(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2})
	}
	const enableLabel = "启用外部接口"
	const readLabel = "允许读取剪贴板"
	const writeLabel = "允许写入剪贴板"
	view.Frame()
	if switchNode(enableLabel).Checked {
		t.Fatal("external API switch defaults on")
	}
	clickSwitch(enableLabel)
	wait("listener starts from UI", func() bool {
		view.Frame()
		return !d.live.Busy && switchNode(enableLabel).Checked && portOpen()
	})
	if !view.HasText("http://"+addr) || !switchNode(readLabel).Checked || !switchNode(writeLabel).Checked {
		t.Fatal("enabled page is missing its address or expected permissions")
	}
	t.Run("permission-transition", func(t *testing.T) {
		defer e2eproof.Capture(t, view)
		gate := make(chan struct{})
		release := func() {
			select {
			case <-gate:
			default:
				close(gate)
			}
		}
		defer release()
		if !d.live.EnqueueWithin(func(ctx context.Context) func() {
			select {
			case <-ctx.Done():
			case <-gate:
			}
			return func() {}
		}, 10*time.Second) {
			t.Fatal("failed to hold the save worker")
		}
		view.Frame()
		before := switchNode(writeLabel)
		pixels := designspec.CloneRGBA(view.Image())
		clickSwitch(readLabel)
		d.live.BusySince = time.Now().Add(time.Second)
		view.Frame()
		after := switchNode(writeLabel)
		if !d.live.Busy || switchNode(readLabel).Checked || after.Disabled || after.Bounds != before.Bounds || !regionPixelsEqual(pixels, view.Image(), before.Bounds) {
			t.Fatal("read change failed to update immediately or disturbed the write switch")
		}
		clickSwitch(writeLabel)
		if !fixtureSession(d.live).Settings.Current().Config.ExternalAPI.AllowWrite {
			t.Fatal("concurrent write switch input escaped the busy guard")
		}
		release()
		wait("read permission saved", func() bool {
			view.Frame()
			if switchNode(readLabel).Checked {
				t.Fatal("old read switch value flashed after clicking")
			}
			return !d.live.Busy
		})
	})
	reopened := fixtureDesktop(ctx, client)
	defer reopened.Close()
	wait("reopened settings loaded", func() bool { reopened.d.live.advance(reopened.d); return reopened.d.live.Browse.Loaded })
	saved := fixtureSession(reopened.d.live).Settings.Current().Config.ExternalAPI
	if !saved.Enabled || saved.AllowRead || !saved.AllowWrite {
		t.Fatalf("unexpected saved permissions: %+v", saved)
	}
	clickSwitch(enableLabel)
	wait("listener closes from UI", func() bool {
		view.Frame()
		return !d.live.Busy && !switchNode(enableLabel).Checked && !portOpen()
	})
}
