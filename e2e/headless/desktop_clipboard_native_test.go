//go:build windows || linux || freebsd

package headless

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"

	"golang.design/x/clipboard"

	api "github.com/uniclipboard/unic/internal/localapi"
)

var matchClipboardDuringHandoff = (*api.Client).MatchDesktopClipboard

func TestDaemonNativeDesktopClipboard(t *testing.T) {
	if os.Getenv("UNIC_NATIVE_CLIPBOARD_E2E") != "1" {
		t.Skip("requires an isolated interactive Windows, X11, or Wayland session")
	}
	binary := os.Getenv("UNIC_NATIVE_CLIPBOARD_DAEMON")
	outDir := os.Getenv("UNIC_NATIVE_CLIPBOARD_ARTIFACTS")
	if binary == "" || outDir == "" {
		t.Fatal("set UNIC_NATIVE_CLIPBOARD_DAEMON and UNIC_NATIVE_CLIPBOARD_ARTIFACTS")
	}
	wayland := os.Getenv("WAYLAND_DISPLAY") != ""
	xwayland := os.Getenv("UNIC_NATIVE_CLIPBOARD_XWAYLAND") == "1"
	if xwayland && (runtime.GOOS != "linux" || !wayland || os.Getenv("DISPLAY") == "") {
		t.Fatal("XWayland acceptance requires an isolated Linux Wayland session with XWayland")
	}
	need(t, os.MkdirAll(outDir, 0700))
	checks := []string{}
	t.Cleanup(func() {
		outcome := "pass"
		if t.Failed() {
			outcome = "fail"
		}
		data, err := json.MarshalIndent(map[string]any{
			"platform": runtime.GOOS, "arch": runtime.GOARCH,
			"wayland": wayland, "xwayland_fixture": xwayland, "status": outcome, "checks": checks,
		}, "", "  ")
		need(t, err)
		need(t, os.WriteFile(filepath.Join(outDir, "manifest.json"), data, 0600))
		need(t, os.WriteFile(filepath.Join(outDir, "SHA256SUMS"), fmt.Appendf(nil, "%x  manifest.json\n", sha256.Sum256(data)), 0o600))
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	dir := t.TempDir()
	socket := filepath.Join(dir, "u.sock")
	need(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[sync]\nenabled = false\n[telemetry]\nenabled = false\n"), 0o600))
	daemonEnv := append(os.Environ(), "UNIC_HOME="+dir, "UNIC_SOCK="+socket)
	cli := os.Getenv("UNIC_NATIVE_CLIPBOARD_CLI")
	if cli != "" {
		// The lab can use SSH to launch these isolated local display fixtures.
		for _, name := range []string{"SSH_TTY", "SSH_CONNECTION", "SSH_CLIENT"} {
			t.Setenv(name, "")
			daemonEnv = append(daemonEnv, name+"=")
		}
		initCmd := exec.CommandContext(ctx, cli, "init", "--fresh", "--json")
		initCmd.Env = daemonEnv
		need(t, initCmd.Run())
		testCLIClipboardPolicy(ctx, t, cli, socket, daemonEnv)
		checks = append(checks, "CLI default, restart, opt-out and SSH startup policy")
	}
	daemon := start(t, binary, nil, daemonEnv, filepath.Join(outDir, "unicd.log"))
	client := api.NewClient(socket)
	until(t, "standalone unicd", func() bool {
		s, err := client.Service(ctx)
		return err == nil && s.PID == daemon.cmd.Process.Pid
	})
	if _, err := client.Clipboard(ctx); err == nil {
		t.Fatal("standalone start enabled clipboard access")
	}
	checks = append(checks, "headless before desktop opt-in")
	if os.Getenv("UNIC_NATIVE_CLIPBOARD_EXPECT_UNSUPPORTED") == "1" {
		err := client.EnableDesktopClipboard(ctx)
		if api.ReasonOf(err) != "clipboard_unsupported" {
			t.Fatalf("unsupported desktop: %v", err)
		}
		if _, err := client.Clipboard(ctx); err == nil {
			t.Fatal("unsupported session acquired the adapter")
		}
		checks = append(checks, "unsupported session leaves daemon headless")
		return
	}
	if xwayland {
		// The fixture uses X11. The daemon keeps both display endpoints and
		// is responsible for selecting its backend.
		t.Setenv("WAYLAND_DISPLAY", "")
	}
	need(t, clipboard.Init())
	write := func(text string) {
		t.Helper()
		_, err := clipboard.Write(ctx, clipboard.FmtText, []byte(text))
		need(t, err)
	}
	write("unicd clipboard migration E2E startup baseline")
	if cli != "" {
		for _, env := range []string{"DISPLAY=", "DISPLAY=localhost:10.0", "DISPLAY=:1:2", "DISPLAY=:9876", "WAYLAND_DISPLAY=other", "SSH_TTY=/dev/pts/1", "SSH_CLIENT=fixture", "SSH_CONNECTION=fixture"} {
			cmd := exec.CommandContext(ctx, cli, "daemon", "start", "--json")
			cmd.Env = append(slices.Clone(daemonEnv), env)
			need(t, cmd.Run())
			if _, err := client.Clipboard(ctx); err == nil || errors.Is(err, api.ErrNoDaemon) {
				t.Fatal("CLI opened a clipboard outside the local session")
			}
		}
		checks = append(checks, "missing, forwarded, SSH and mismatched displays stay headless")
		for range 2 {
			cmd := exec.CommandContext(ctx, cli, "daemon", "start", "--json")
			cmd.Env = daemonEnv
			data, err := cmd.Output()
			need(t, err)
			var result struct {
				Started  bool `json:"started"`
				Instance struct {
					PID int `json:"pid"`
				} `json:"instance"`
			}
			need(t, json.Unmarshal(data, &result))
			if result.Started || result.Instance.PID != daemon.cmd.Process.Pid {
				t.Fatal("CLI replaced the existing standalone daemon")
			}
		}
		checks = append(checks, "CLI detects the existing local session twice")
	} else {
		if err := client.EnableDesktopClipboard(ctx); err != nil {
			t.Fatalf("enable desktop clipboard (reason %q): %v", api.ReasonOf(err), err)
		}
		need(t, client.EnableDesktopClipboard(ctx))
	}
	checks = append(checks, "one adapter after repeated enable")
	before, err := client.ListHistory(ctx, "", "")
	need(t, err)
	if len(before.Items) != 0 {
		t.Fatal("existing clipboard entered history on enable")
	}
	var pngBytes bytes.Buffer
	need(t, png.Encode(&pngBytes, image.NewNRGBA(image.Rect(0, 0, 4, 4))))
	text := "unicd clipboard migration E2E payload"
	_, err = clipboard.WriteAll(ctx,
		clipboard.Item{Format: clipboard.FmtText, Bytes: []byte(text)},
		clipboard.Item{Format: clipboard.Register("text/html"), Bytes: []byte("<b>" + text + "</b>")},
		clipboard.Item{Format: clipboard.FmtImage, Bytes: pngBytes.Bytes()},
	)
	need(t, err)
	var id string
	until(t, "desktop clipboard observed by unicd without a tray", func() bool {
		page, err := client.ListHistory(ctx, "", "")
		if err != nil || len(page.Items) != 1 || len(page.Items[0].Parts) != 3 {
			return false
		}
		id = page.Items[0].ID
		return true
	})
	checks = append(checks, "text HTML and PNG captured without a tray")
	if xwayland {
		item, err := client.GetHistory(ctx, id)
		need(t, err)
		if item.SourceApplication != nil {
			t.Fatal("XWayland clipboard entry attributed a source application")
		}
		checks = append(checks, "XWayland capture leaves source application unset")
	}
	path := filepath.Join(dir, "clipboard-e2e.txt")
	need(t, os.WriteFile(path, []byte("fixture"), 0o600))
	_, err = clipboard.WriteFiles(ctx, []string{path})
	need(t, err)
	until(t, "native files observed by unicd", func() bool {
		page, err := client.ListHistory(ctx, "", "")
		return err == nil && len(page.Items) == 2 && page.Items[0].Kind == "files"
	})
	out, err := client.ApplyDesktopClipboard(ctx, id, false)
	need(t, err)
	if out.Mark == "" || out.Failure != "" {
		t.Fatalf("apply history through daemon: %+v", out)
	}
	match, err := matchClipboardDuringHandoff(client, ctx, out.Mark)
	need(t, err)
	got, err := clipboard.Read(ctx, clipboard.FmtText)
	need(t, err)
	if !match || string(got) != text {
		t.Fatal("native clipboard did not match the applied item")
	}
	checks = append(checks, "file capture and verified apply through unicd")
	write("unicd clipboard migration E2E external replacement")
	match, err = client.MatchDesktopClipboard(ctx, out.Mark)
	need(t, err)
	if match {
		t.Fatal("clipboard replacement left the paste mark valid")
	}
	until(t, "external replacement observed without write-back echo", func() bool {
		page, err := client.ListHistory(ctx, "", "")
		return err == nil && len(page.Items) == 3
	})
	checks = append(checks, "replacement invalidates paste mark without observation echo")
	if (runtime.GOOS == "linux" || runtime.GOOS == "freebsd") && os.Getenv("UNIC_NATIVE_CLIPBOARD_X11_INCR") == "1" {
		var large bytes.Buffer
		pixels := image.NewNRGBA(image.Rect(0, 0, 512, 512))
		random := rand.NewChaCha8([32]byte{5})
		_, _ = random.Read(pixels.Pix)
		need(t, png.Encode(&large, pixels))
		cmd := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-target", "image/png", "-quiet")
		cmd.Stdin = bytes.NewReader(large.Bytes())
		cmd.Stderr = os.Stderr
		need(t, cmd.Start())
		defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
		var largeID string
		until(t, "X11 incrementally transferred image captured in full", func() bool {
			page, err := client.ListHistory(ctx, "", "")
			if err != nil || len(page.Items) != 4 || len(page.Items[0].Parts) != 1 || page.Items[0].Parts[0].Size != int64(large.Len()) {
				return false
			}
			largeID = page.Items[0].ID
			return true
		})
		out, err := client.ApplyDesktopClipboard(ctx, largeID, false)
		need(t, err)
		if out.Failure != "" {
			t.Fatalf("apply large X11 image: %s", out.Failure)
		}
		got, err := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-target", "image/png", "-out").Output()
		need(t, err)
		if !bytes.Equal(got, large.Bytes()) {
			t.Fatal("large X11 image was changed or truncated")
		}
		checks = append(checks, "large X11 image sent and received using INCR")
	}

	daemon.stop()
	daemon = start(t, binary, nil, daemonEnv, filepath.Join(outDir, "restart.log"))
	until(t, "restarted headless unicd", func() bool {
		s, err := client.Service(ctx)
		return err == nil && s.PID == daemon.cmd.Process.Pid
	})
	if _, err := client.Clipboard(ctx); err == nil || errors.Is(err, api.ErrNoDaemon) {
		t.Fatalf("expected clipboard disabled after restart, got %v", err)
	}
	checks = append(checks, "direct unicd restart stays headless")
	if second := os.Getenv("UNIC_NATIVE_CLIPBOARD_SECOND_DISPLAY"); second != "" {
		if cli == "" || second == os.Getenv("DISPLAY") {
			t.Fatal("two isolated X11 displays and the production CLI are required")
		}
		testX11Sync(ctx, t, cli, second)
		checks = append(checks, "cold CLI start and automatic text sync in both directions on separate X11 displays")
	}
	if runtime.GOOS == "windows" {
		const sentinel = "unicd-private-baseline-recopy"
		write(sentinel)
		need(t, client.EnableDesktopClipboard(ctx))
		page, err := client.ListHistory(ctx, "", "")
		need(t, err)
		if len(page.Items) != 3 {
			t.Fatal("startup baseline entered history")
		}
		write(sentinel)
		until(t, "identical text under a new Windows sequence", func() bool {
			page, err := client.ListHistory(ctx, "", "")
			return err == nil && len(page.Items) == 4 && page.Items[0].TotalBytes == int64(len(sentinel))
		})
		checks = append(checks, "repeat of baseline text captured on a new Windows sequence")
		_, err = clipboard.WriteAll(ctx, clipboard.Item{Format: clipboard.FmtText, Bytes: []byte(sentinel)}, clipboard.Item{Format: clipboard.Register("image/png"), Bytes: []byte("invalid-png")})
		need(t, err)
		until(t, "invalid mixed image reported without payload", func() bool {
			paths, err := filepath.Glob(filepath.Join(dir, "logs", "segment-*.jsonl"))
			need(t, err)
			found := false
			for _, path := range paths {
				data, err := os.ReadFile(path)
				need(t, err)
				if bytes.Contains(data, []byte(sentinel)) {
					t.Fatal("clipboard content in diagnostic log")
				}
				for line := range bytes.SplitSeq(data, []byte{'\n'}) {
					var event struct{ Msg, Phase, Result, Code string }
					if json.Unmarshal(line, &event) == nil && event.Msg == "desktop.clipboard_capture" && event.Phase == "image" && event.Result == "failed" && event.Code != "" {
						found = true
					}
				}
			}
			return found
		})
		write("unicd recovery after invalid mixed data")
		until(t, "resume capture without a partial history record", func() bool {
			page, err := client.ListHistory(ctx, "", "")
			return err == nil && len(page.Items) == 5 && page.Items[0].TotalBytes == int64(len("unicd recovery after invalid mixed data"))
		})
		checks = append(checks, "invalid mixed data logged without content and next copy recovered")
	}
}

// Shutdown can still flush logs after the stop response. Wait before TempDir cleanup.
func waitDaemonExit(t *testing.T, pid int) {
	t.Helper()
	process, err := os.FindProcess(pid)
	need(t, err)
	defer func() { _ = process.Release() }()
	until(t, "daemon exit", func() bool {
		err := process.Signal(syscall.Signal(0))
		return errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH)
	})
}

func testX11Sync(ctx context.Context, t *testing.T, cli, second string) {
	t.Helper()
	displays := []string{os.Getenv("DISPLAY"), second}
	var peers []*api.Client
	for _, display := range displays {
		dir := t.TempDir()
		socket := filepath.Join(dir, "u.sock")
		env := append(os.Environ(), "DISPLAY="+display, "UNIC_HOME="+dir, "UNIC_SOCK="+socket)
		need(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[telemetry]\nenabled=false\n[sync]\nenabled=true\n[sync.lan_direct]\nenabled=false\n"), 0o600))
		for _, args := range [][]string{{"init", "--fresh", "--json"}, {"daemon", "start", "--json"}} {
			cmd := exec.CommandContext(ctx, cli, args...)
			cmd.Env = env
			need(t, cmd.Run())
		}
		client := api.NewClient(socket)
		state, err := client.Service(ctx)
		need(t, err)
		t.Cleanup(func() {
			stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := client.StopService(stop, state.ID); err != nil {
				t.Error(err)
				return
			}
			waitDaemonExit(t, state.PID)
		})
		peers = append(peers, client)
	}
	pairHeadlessClients(ctx, t, peers[0], peers[1])
	for i, display := range displays {
		value := fmt.Sprintf("X11 automatic sync %d 中文", i)
		write := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-in", "-quiet")
		write.Env = append(os.Environ(), "DISPLAY="+display)
		write.Stdin = bytes.NewBufferString(value)
		need(t, write.Start())
		t.Cleanup(func() { _ = write.Process.Kill(); _ = write.Wait() })
		// Successful automatic application dismisses the receipt. Use durable
		// history to distinguish a missing capture from a failed delivery.
		for j, origin := range []string{"local_system", "remote_device"} {
			until(t, origin+" X11 history", func() bool {
				h, err := peers[(i+j)%2].ListHistory(ctx, "", "")
				return err == nil && len(h.Items) == i+1 && h.Items[0].Origin == origin && h.Items[0].TotalBytes == int64(len(value))
			})
		}
		until(t, "automatic X11 clipboard delivery", func() bool {
			read := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-out")
			read.Env = append(os.Environ(), "DISPLAY="+displays[1-i])
			data, err := read.Output()
			return err == nil && string(data) == value
		})
	}
}

func testCLIClipboardPolicy(ctx context.Context, t *testing.T, cli, socket string, env []string) {
	t.Helper()
	client := api.NewClient(socket)
	run := func(extra string, args ...string) error {
		cmd := exec.CommandContext(ctx, cli, append([]string{"daemon"}, args...)...)
		cmd.Env = env
		if extra != "" {
			cmd.Env = append(slices.Clone(env), extra)
		}
		return cmd.Run()
	}
	check := func(want bool) {
		t.Helper()
		caps, err := client.Capabilities(ctx)
		need(t, err)
		if (caps.Host.Observe == "available") != want || (caps.Host.Apply == "available") != want {
			t.Fatalf("unexpected clipboard capabilities, want enabled=%t", want)
		}
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		state, err := client.Service(stop)
		if errors.Is(err, api.ErrNoDaemon) {
			return
		}
		if err == nil {
			err = client.StopService(stop, state.ID)
		}
		if err != nil {
			t.Errorf("clean up CLI daemon: %v", err)
			return
		}
		waitDaemonExit(t, state.PID)
	}()
	if run("", "start", "--clipboard") == nil {
		t.Fatal("removed clipboard option still accepted")
	}
	need(t, run("", "start", "--no-clipboard"))
	check(false)
	need(t, run("", "start", "--no-clipboard"))
	check(false)
	need(t, run("DISPLAY=unix"+api.X11Display(), "start"))
	check(true)
	need(t, run("", "restart"))
	check(true)
	if run("", "start", "--no-clipboard") == nil {
		t.Fatal("active adapter reported as disabled")
	}
	check(true)
	need(t, run("", "restart", "--no-clipboard"))
	check(false)
	need(t, run("SSH_CONNECTION=fixture", "restart"))
	check(false)
	need(t, run("DISPLAY=:9876", "restart"))
	check(false)
	state, err := client.Service(ctx)
	need(t, err)
	need(t, run("", "stop"))
	waitDaemonExit(t, state.PID)
}
