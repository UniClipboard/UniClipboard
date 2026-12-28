package e2e

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Failure inventory is in docs/exec/desktop-process-failures.md. These commands
// drive native application windows with app-scoped input and a directory board.
// IPC activation does not establish tray clicks or global shortcut delivery.
func nativeProcessCommands() map[string]func(*desktopScenario, []string) error {
	return map[string]func(*desktopScenario, []string) error{
		"windows-frame": func(s *desktopScenario, args []string) error {
			if runtime.GOOS != "windows" || len(args) < 2 || len(args) > 3 || filepath.Base(args[0]) != args[0] {
				return errors.New("windows-frame name custom|system [action] requires Windows")
			}
			raw, err := s.roleCommand("gui", "probe")
			if err != nil {
				return err
			}
			var owner desktopRoleIdentity
			if err := json.Unmarshal(raw, &owner); err != nil {
				return err
			}
			action := "capture"
			if len(args) == 3 {
				action = args[2]
			}
			if action == "drag-resize" && os.Getenv("UNIC_DESKTOP_E2E_GUEST") == "" {
				return errors.New("physical input requires an explicitly authorized disposable guest")
			}
			if action != "capture" && action != "maximized" && action != "restored" && action != "minimized" && action != "drag-resize" {
				return errors.New("unknown owned-window action")
			}
			if action != "minimized" {
				if err := s.call(s.ctx, "idle", map[string]any{"window": s.window, "timeout": 2000}, nil); err != nil {
					return err
				}
			}
			captureCtx, cancelCapture := context.WithTimeout(s.ctx, 30*time.Second)
			defer cancelCapture()
			cmd := exec.CommandContext(captureCtx, "powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(s.root, "app", "desktop", "e2e", "windows_chrome.ps1"), "-OwnedProcessId", fmt.Sprint(owner.PID), "-OwnedBinary", owner.BinaryPath, "-Mode", args[1], "-OutputBase", filepath.Join(s.out, args[0]), "-Action", action)
			s.captureMu.Lock()
			if action == "minimized" {
				node, findErr := s.find("button", "最小化")
				if findErr != nil {
					s.captureMu.Unlock()
					return findErr
				}
				if inputErr := s.call(s.ctx, "input", map[string]any{"window": s.window, "events": []any{map[string]any{"type": "click", "x": node.Bounds.X + node.Bounds.Width/2, "y": node.Bounds.Y + node.Bounds.Height/2}}}, nil); inputErr != nil {
					s.captureMu.Unlock()
					return inputErr
				}
			}
			output, err := cmd.CombinedOutput()
			s.captureMu.Unlock()
			if err != nil {
				return fmt.Errorf("owned Windows frame: %w: %s", err, output)
			}
			nodes, err := s.tree()
			if err != nil {
				return err
			}
			var toolbar *desktopNode
			captions := map[string]desktopNode{}
			for i := range nodes {
				n := nodes[i]
				if n.Role == "toolbar" && (n.Label == "全部" || n.Label == "通用" || n.Label == "插件") {
					toolbar = &nodes[i]
				}
				if n.Role == "button" && (n.Label == "最小化" || n.Label == "最大化" || n.Label == "还原" || n.Label == "关闭") {
					captions[n.Label] = n
				}
			}
			if args[1] == "system" && len(captions) != 0 {
				return errors.New("system mode contains duplicate custom caption controls")
			}
			if args[1] == "custom" {
				if len(captions) != 3 {
					return fmt.Errorf("custom caption controls=%d, want 3", len(captions))
				}
				if toolbar != nil {
					b := toolbar.Bounds
					if b.Y != 0 || b.Height != 48 {
						return fmt.Errorf("extra native application caption row: %+v", b)
					}
					for label, n := range captions {
						r := n.Bounds
						if r.X < b.X || r.X+r.Width > b.X+b.Width+.1 || r.Y < b.Y || r.Y+r.Height > b.Y+b.Height+.1 {
							return fmt.Errorf("native caption %s outside shared toolbar: %+v", label, r)
						}
					}
					first := captions["最小化"].Bounds.X
					for _, n := range nodes {
						if n.Role != "search" && n.Label != "发送到设备" && n.Label != "切换收藏" && n.Label != "更多操作" {
							continue
						}
						r := n.Bounds
						if r.Y < b.Y+b.Height && (r.Width <= 0 || r.X+r.Width > first+.1) {
							return fmt.Errorf("native history command overlaps caption: %s %+v", n.Label, r)
						}
					}
				}
			}
			treeData, err := json.MarshalIndent(nodes, "", "  ")
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(s.out, args[0]+"-tree.json"), treeData, 0600); err != nil {
				return err
			}
			s.result.Screenshots = append(s.result.Screenshots, args[0]+".png")
			s.result.Assertions = append(s.result.Assertions, "OS frame geometry and exact-window capture: "+args[0]+"; action="+action)
			return nil
		},
		"role-queue-cue": func(s *desktopScenario, args []string) error {
			if len(args) != 0 || s.name != "desktop-native-processes" || s.systemClipboard {
				return errors.New("role-queue-cue requires the isolated native role profile")
			}
			return s.queueNativeCue()
		},
		"role-dismiss-cue": func(s *desktopScenario, args []string) error {
			if len(args) != 0 || s.queuedCue == "" {
				return errors.New("role-dismiss-cue requires a queued Cue")
			}
			return s.dismissNativeCue()
		},
		"role-checkpoint": func(s *desktopScenario, args []string) error {
			if len(args) < 1 || len(args) > 2 || filepath.Base(args[0]) != args[0] ||
				(len(args) == 2 && args[1] != "panel-absent") {
				return errors.New("role-checkpoint name [panel-absent]")
			}
			return s.nativeRoleCheckpoint(args[0], len(args) == 2)
		},
		"role-open-panel": func(s *desktopScenario, args []string) error {
			if len(args) != 0 {
				return errors.New("role-open-panel takes no arguments")
			}
			if _, err := s.roleCommand("helper", "open-quick-panel"); err != nil {
				return err
			}
			if err := s.selectNativeRole("quick-panel"); err != nil {
				return err
			}
			return s.nativeRoleCheckpoint("panel-open", false)
		},
		"role-panel-copy": func(s *desktopScenario, args []string) error {
			if len(args) != 0 || s.automation != filepath.Join(s.home, "automation-panel.sock") {
				return errors.New("role-panel-copy requires the independent panel window")
			}
			// Copy closes the panel. Pause recording before that known window gap.
			s.captureMu.Lock()
			s.capturePaused = true
			s.captureMu.Unlock()
			if err := s.call(s.ctx, "input", map[string]any{"window": s.window, "events": []any{map[string]any{"type": "key", "key": "CmdOrCtrl+C"}}}, nil); err != nil {
				return err
			}
			s.result.Assertions = append(s.result.Assertions, "app-scoped Copy shortcut was delivered to the independent native panel; exact board bytes are asserted separately")
			return nil
		},
		"role-panel-preview": func(s *desktopScenario, args []string) error {
			if len(args) != 0 {
				return errors.New("role-panel-preview takes no arguments")
			}
			var preview int
			if err := s.wait(func() bool {
				var out struct {
					Windows []struct {
						ID      int
						Visible bool
					}
				}
				if s.call(s.ctx, "windows", nil, &out) != nil {
					return false
				}
				preview = 0
				for _, window := range out.Windows {
					if window.Visible && window.ID != s.window {
						if preview != 0 {
							return false
						}
						preview = window.ID
					}
				}
				return preview != 0
			}); err != nil {
				return fmt.Errorf("native satellite did not appear: %w", err)
			}
			s.captureMu.Lock()
			defer s.captureMu.Unlock()
			var frame struct{ PNG string }
			if err := s.call(s.ctx, "capture", map[string]any{"window": preview}, &frame); err != nil {
				return err
			}
			data, err := base64.StdEncoding.DecodeString(frame.PNG)
			if err != nil {
				return err
			}
			config, err := png.DecodeConfig(bytes.NewReader(data))
			if err != nil || config.Width < 100 || config.Height < 100 {
				return errors.New("invalid native satellite frame")
			}
			file := fmt.Sprintf("%02d-satellite.png", len(s.result.Screenshots)+1)
			if err = os.WriteFile(filepath.Join(s.out, file), data, 0600); err != nil {
				return err
			}
			s.result.Screenshots = append(s.result.Screenshots, file)
			s.result.Assertions = append(s.result.Assertions, "native satellite rendered before Copy")
			return nil
		},
		"role-panel-query": func(s *desktopScenario, args []string) error {
			if len(args) != 1 {
				return errors.New("role-panel-query expects query")
			}
			var tree struct {
				Nodes []struct{ Role, Value string }
			}
			if err := s.call(s.ctx, "tree", map[string]any{"window": s.window}, &tree); err != nil {
				return err
			}
			for _, node := range tree.Nodes {
				if node.Role == "textField" && node.Value == args[0] {
					s.result.Assertions = append(s.result.Assertions, "panel search survives hide/reopen")
					return nil
				}
			}
			return errors.New("panel search was lost during hide/reopen")
		},
		"role-panel-hidden": func(s *desktopScenario, args []string) error {
			if len(args) != 0 {
				return errors.New("role-panel-hidden takes no arguments")
			}
			var before desktopRoleIdentity
			if err := s.wait(func() bool {
				raw, err := s.roleCommand("quick-panel", "probe")
				return err == nil && json.Unmarshal(raw, &before) == nil && before.PID > 0
			}); err != nil {
				return err
			}
			endpoint := filepath.Join(s.home, "automation-panel.sock")
			if err := s.wait(func() bool {
				var out struct {
					Windows []json.RawMessage
				}
				return s.callAt(s.ctx, endpoint, "windows", nil, &out) == nil && len(out.Windows) == 0
			}); err != nil {
				return fmt.Errorf("panel kept windows in standby: %w", err)
			}
			raw, err := s.roleCommand("quick-panel", "probe")
			if err != nil {
				return err
			}
			var after desktopRoleIdentity
			if err = json.Unmarshal(raw, &after); err != nil {
				return err
			}
			if after.PID != before.PID || after.StartedAt != before.StartedAt {
				return errors.New("hiding replaced the panel process")
			}
			s.result.Assertions = append(s.result.Assertions, "panel standby has no windows and preserves the role PID")
			return nil
		},
		"role-select-gui": func(s *desktopScenario, args []string) error {
			if len(args) != 0 {
				return errors.New("role-select-gui takes no arguments")
			}
			if _, err := s.roleCommand("gui", "activate"); err != nil {
				return err
			}
			return s.selectNativeRole("gui")
		},
		"role-open-settings": func(s *desktopScenario, args []string) error {
			if len(args) != 0 {
				return errors.New("role-open-settings takes no arguments")
			}
			if _, err := s.roleCommandWithPayload("helper", "open-gui", `"settings:workspace"`); err != nil {
				return err
			}
			if err := s.selectNativeRole("gui"); err != nil {
				return err
			}
			return s.checkNativeBackground()
		},
		"role-close-gui": func(s *desktopScenario, args []string) error {
			if len(args) > 1 || (len(args) == 1 && args[0] != "caption") {
				return errors.New("role-close-gui [caption]")
			}
			if s.nativeRoleBaseline == nil {
				return errors.New("role-checkpoint must precede GUI close")
			}
			raw, err := s.roleCommand("gui", "probe")
			if err != nil {
				return err
			}
			var current desktopRoleIdentity
			if err = json.Unmarshal(raw, &current); err != nil {
				return err
			}
			wait, release, err := observeProcessExit(current.PID)
			if err != nil {
				return err
			}
			defer release()
			s.captureMu.Lock()
			s.capturePaused = true
			s.captureMu.Unlock()
			if len(args) == 1 {
				node, err := s.find("button", "关闭")
				if err != nil {
					return err
				}
				err = s.call(s.ctx, "input", map[string]any{"window": s.window, "events": []any{map[string]any{"type": "click", "x": node.Bounds.X + node.Bounds.Width/2, "y": node.Bounds.Y + node.Bounds.Height/2}}}, nil)
				if err != nil {
					return err
				}
			} else if _, err := s.roleCommand("gui", "close"); err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
			defer cancel()
			if err := wait(ctx); err != nil {
				return err
			}
			if _, err := s.roleCommand("gui", "probe"); err == nil {
				return errors.New("GUI role endpoint outlived its closed process")
			}
			if err := s.checkNativeBackground(); err != nil {
				return err
			}
			s.result.Assertions = append(s.result.Assertions, fmt.Sprintf("GUI PID %d exited after close %v; tray and service retained identities", current.PID, args))
			return s.nativeRoleCheckpoint("gui-closed", false)
		},
		"role-reopen-gui": func(s *desktopScenario, args []string) error {
			if len(args) != 0 {
				return errors.New("role-reopen-gui takes no arguments")
			}
			old, ok := s.nativeRoleBaseline["gui"]
			if !ok {
				return errors.New("GUI baseline identity is missing")
			}
			if _, err := s.roleCommand("helper", "open-gui"); err != nil {
				return err
			}
			if err := s.selectNativeRole("gui"); err != nil {
				return err
			}
			raw, err := s.roleCommand("gui", "probe")
			if err != nil {
				return err
			}
			var current desktopRoleIdentity
			if err = json.Unmarshal(raw, &current); err != nil {
				return err
			}
			if current.PID == old.PID {
				return errors.New("tray activation retained the closed GUI process")
			}
			if err = s.checkNativeBackground(); err != nil {
				return err
			}
			s.result.Assertions = append(s.result.Assertions, fmt.Sprintf("tray IPC recreated native GUI PID %d after old GUI PID %d exited", current.PID, old.PID))
			return s.nativeRoleCheckpoint("gui-reopened", false)
		},
		"start-standalone-service": func(s *desktopScenario, args []string) error {
			if len(args) != 0 {
				return errors.New("start-standalone-service takes no arguments")
			}
			s.home = filepath.Join(s.private, "profile")
			if err := os.MkdirAll(s.home, 0700); err != nil {
				return err
			}
			var err error
			s.home, err = filepath.EvalSymlinks(s.home)
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(s.home, "e2e-owner"), []byte("desktop-e2e"), 0600); err != nil {
				return err
			}
			cfg := "[history]\nauto_cleanup=false\n[telemetry]\nenabled=false\n[sync]\nenabled=false\n[desktop]\nmode='normal'\nlaunch_at_login=false\nstart_in_background=false\nquick_panel_shortcut=''\n"
			if err := os.WriteFile(filepath.Join(s.home, "config.toml"), []byte(cfg), 0600); err != nil {
				return err
			}
			flow, err := setupflow.Open(s.home)
			if err != nil {
				return err
			}
			if err := flow.Complete(s.ctx, false); err != nil {
				return err
			}
			unicdBin := filepath.Join(os.Getenv("UNIC_DESKTOP_E2E_BIN"), "unicd")
			if os.PathSeparator == '\\' {
				unicdBin += ".exe"
			}
			cmd := exec.Command(unicdBin)
			for _, env := range os.Environ() {
				if !strings.HasPrefix(env, "UNIC_") && !strings.HasPrefix(env, "MYGO_AUTOMATION=") {
					cmd.Env = append(cmd.Env, env)
				}
			}
			cmd.Env = append(cmd.Env, "UNIC_HOME="+s.home, "UNIC_SOCK="+filepath.Join(s.home, "unic.sock"), "UNIC_DESKTOP_E2E_PROFILE="+s.home, "MYGO_AUTOMATION=", "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
			logFile, err := os.OpenFile(filepath.Join(s.private, "unicd.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				return err
			}
			cmd.Stdout = logFile
			cmd.Stderr = logFile
			if err := cmd.Start(); err != nil {
				_ = logFile.Close()
				return err
			}
			s.standaloneDaemon = cmd
			s.standaloneDaemonDone = make(chan error, 1)
			go func() { err := cmd.Wait(); _ = logFile.Close(); s.standaloneDaemonDone <- err }()
			s.client = api.NewClient(filepath.Join(s.home, "unic.sock"))
			if err := s.wait(func() bool {
				v, err := s.client.Service(s.ctx)
				if err != nil || v.Directory != s.home {
					return false
				}
				s.nativeServiceID = v.ID
				return true
			}); err != nil {
				return fmt.Errorf("standalone unicd readiness: %w", err)
			}
			s.result.Assertions = append(s.result.Assertions, "standalone unicd started without tray or GUI")
			return nil
		},
		"submit-image": func(s *desktopScenario, args []string) error {
			if len(args) != 1 {
				return errors.New("submit-image id")
			}
			raw, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=")
			if err != nil {
				return err
			}
			_, err = s.client.Submit(s.ctx, api.SubmitInput{RequestID: args[0], Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: raw}}}})
			return err
		},
		"submit-file": func(s *desktopScenario, args []string) error {
			if len(args) != 3 {
				return errors.New("submit-file id filename body")
			}
			p := filepath.Join(s.private, filepath.Base(args[1]))
			if err := os.WriteFile(p, []byte(args[2]), 0600); err != nil {
				return err
			}
			_, err := s.client.Submit(s.ctx, api.SubmitInput{RequestID: args[0], Snapshot: clip.Snapshot{Files: []clip.File{{Name: filepath.Base(args[1]), Path: p, Size: int64(len(args[2]))}}}})
			return err
		},
		"public-open-panel": func(s *desktopScenario, args []string) error {
			if len(args) != 0 {
				return errors.New("public-open-panel takes no arguments")
			}
			binPath := filepath.Join(os.Getenv("UNIC_DESKTOP_E2E_BIN"), "unic-desktop")
			if os.PathSeparator == '\\' {
				binPath += ".exe"
			}
			cmd := exec.CommandContext(s.ctx, binPath, "--quick-panel")
			cmd.Env = append([]string(nil), s.standaloneDaemon.Env...)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("unic-desktop --quick-panel: %w: %s", err, out)
			}
			if err := s.selectNativeRole("quick-panel"); err != nil {
				return err
			}
			if s.media == nil {
				s.media = newDesktopRecording(s)
			}
			s.result.Assertions = append(s.result.Assertions, "public unic-desktop --quick-panel opened native Quick Panel window")
			return nil
		},
		"public-open-panel-refocus": func(s *desktopScenario, args []string) error {
			if len(args) != 0 {
				return errors.New("public-open-panel-refocus takes no arguments")
			}
			beforeRaw, err := s.roleCommand("quick-panel", "probe")
			if err != nil {
				return err
			}
			var before desktopRoleIdentity
			if err := json.Unmarshal(beforeRaw, &before); err != nil {
				return err
			}
			binPath := filepath.Join(os.Getenv("UNIC_DESKTOP_E2E_BIN"), "unic-desktop")
			if os.PathSeparator == '\\' {
				binPath += ".exe"
			}
			cmd := exec.CommandContext(s.ctx, binPath, "--quick-panel")
			cmd.Env = append([]string(nil), s.standaloneDaemon.Env...)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("repeat unic-desktop --quick-panel: %w: %s", err, out)
			}
			if err := s.selectNativeRole("quick-panel"); err != nil {
				return fmt.Errorf("repeat --quick-panel hid visible panel: %w", err)
			}
			afterRaw, err := s.roleCommand("quick-panel", "probe")
			if err != nil {
				return err
			}
			var after desktopRoleIdentity
			if err := json.Unmarshal(afterRaw, &after); err != nil {
				return err
			}
			if after.PID != before.PID {
				return fmt.Errorf("repeat --quick-panel changed PID %d -> %d", before.PID, after.PID)
			}
			s.result.Assertions = append(s.result.Assertions, "repeat --quick-panel focused visible panel without hiding or replacing PID")
			return nil
		},
		"standalone-panel-only-check": func(s *desktopScenario, args []string) error {
			if len(args) != 0 {
				return errors.New("standalone-panel-only-check takes no arguments")
			}
			if _, err := s.roleCommand("helper", "probe"); err == nil {
				return errors.New("helper role unexpectedly running in standalone panel scenario")
			}
			if _, err := s.roleCommand("gui", "probe"); err == nil {
				return errors.New("gui role unexpectedly running in standalone panel scenario")
			}
			raw, err := s.roleCommand("quick-panel", "probe")
			if err != nil {
				return fmt.Errorf("quick-panel probe failed: %w", err)
			}
			var panel desktopRoleIdentity
			if err := json.Unmarshal(raw, &panel); err != nil {
				return err
			}
			svc, err := s.client.Service(s.ctx)
			if err != nil {
				return err
			}
			if svc.ID != s.nativeServiceID || svc.PID == panel.PID {
				return fmt.Errorf("unexpected standalone service state: svc=%+v panel=%+v", svc, panel)
			}
			s.result.Assertions = append(s.result.Assertions, fmt.Sprintf("standalone inventory verified: only unicd PID %d and quick-panel PID %d running", svc.PID, panel.PID))
			return nil
		},
	}
}

func (s *desktopScenario) selectNativeRole(role string) error {
	endpoint := filepath.Join(s.home, "automation.sock")
	if role == "quick-panel" {
		endpoint = filepath.Join(s.home, "automation-panel.sock")
	}
	return s.wait(func() bool {
		var out struct {
			Windows []struct {
				ID      int
				Kind    string
				Visible bool
			}
		}
		if s.callAt(s.ctx, endpoint, "windows", nil, &out) != nil {
			return false
		}
		for _, window := range out.Windows {
			if window.Kind == "content" && window.Visible {
				s.captureMu.Lock()
				s.automation = endpoint
				s.window = window.ID
				s.capturePaused = false
				if role == "gui" {
					s.mainWindow = window.ID
				}
				s.captureMu.Unlock()
				return true
			}
		}
		return false
	})
}

func (s *desktopScenario) checkNativeBackground() error {
	raw, err := s.roleCommand("helper", "probe")
	if err != nil {
		return err
	}
	var helper desktopRoleIdentity
	if err = json.Unmarshal(raw, &helper); err != nil {
		return err
	}
	if baseline, ok := s.nativeRoleBaseline["helper"]; !ok || helper.PID != baseline.PID || helper.StartedAt != baseline.StartedAt {
		return errors.New("GUI lifecycle changed the helper identity")
	}
	service, err := s.client.Service(s.ctx)
	if err != nil {
		return err
	}
	if service.ID != s.nativeServiceID {
		return errors.New("GUI lifecycle changed the service generation")
	}
	return nil
}

func (s *desktopScenario) nativeRoleCheckpoint(name string, expectPanelAbsent bool) error {
	if s.result.Mode != "native" || s.systemClipboard {
		return errors.New("native role checkpoint requires isolated native directory-board acceptance")
	}
	roles := map[string]desktopRoleIdentity{}
	for _, role := range []string{"helper", "gui", "quick-panel"} {
		raw, err := s.roleCommand(role, "probe")
		if role == "quick-panel" && expectPanelAbsent {
			if err == nil {
				return errors.New("Quick Panel started before the first activation or local copy")
			}
			if !bytes.Contains(raw, []byte("unic-desktop: desktop role unavailable:")) {
				return fmt.Errorf("cannot verify absent Quick Panel: %w: %s", err, raw)
			}
			s.result.Assertions = append(s.result.Assertions, "Quick Panel is absent before the first activation or local copy")
			continue
		}
		if err != nil {
			if role == "helper" {
				return err
			}
			continue
		}
		var identity desktopRoleIdentity
		if err = json.Unmarshal(raw, &identity); err != nil {
			return err
		}
		if identity.PID <= 0 || identity.Role != role || identity.Profile != s.home {
			return errors.New("native role identity did not match its profile")
		}
		roles[role] = identity
	}
	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
	defer cancel()
	service, err := s.client.Service(ctx)
	if err != nil {
		return err
	}
	seen := map[int]string{service.PID: "unicd"}
	for role, identity := range roles {
		if other, ok := seen[identity.PID]; ok {
			return fmt.Errorf("native roles %s and %s share PID %d", role, other, identity.PID)
		}
		seen[identity.PID] = role
	}
	if s.nativeRoleBaseline == nil {
		s.nativeRoleBaseline = roles
		s.nativeServiceID = service.ID
	}
	receipt := map[string]any{"at": time.Now().UTC(), "roles": roles, "service": service, "selected_automation_endpoint": s.automation, "selected_window_id": s.window, "activation": "private role IPC; not a tray click or global shortcut", "input": "application-scoped automation; not physical input", "clipboard": "directory fixture; not system clipboard", "role_start_time_semantics": "role-acquisition timestamp; not kernel creation time"}
	raw, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(s.out, fmt.Sprintf("roles-%02d-%s.json", len(s.result.Steps), name)), raw, 0600); err != nil {
		return err
	}
	s.result.Assertions = append(s.result.Assertions, "native role checkpoint "+name+" verified distinct OS PIDs and private profile identity")
	return nil
}

// Publish through the existing development endpoint on the isolated socket.
// This path exercises the service slot and real panel visibility handoff.
func (s *desktopScenario) queueNativeCue() error {
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", s.client.Path)
	}}
	defer transport.CloseIdleConnections()
	const payload = `{"text":"Synthetic action","actions":[{"key":"e2e.inspect","kind":"plugin_action","title":"Inspect","icon":"text"}]}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/v1/dev/cue", strings.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := transport.RoundTrip(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	var state api.CueState
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&state) != nil || state.Slot == nil || state.Slot.CueID == "" {
		return errors.New("service did not publish a synthetic Cue")
	}
	s.queuedCue = state.Slot.CueID
	raw, err := s.roleCommand("helper", "cue-status")
	if err != nil {
		return err
	}
	var frame cuemodel.Status
	if err := json.Unmarshal(raw, &frame); err != nil {
		return fmt.Errorf("decode Cue status: %w", err)
	}
	if frame.Visible || frame.CueID != "" {
		return errors.New("a Cue overlapped Quick Panel")
	}
	s.result.Assertions = append(s.result.Assertions, "Quick Panel suppressed the queued action")
	return nil
}

func (s *desktopScenario) dismissNativeCue() error {
	waitFrame := func(id string) error {
		return s.waitFor(5*time.Second, func() bool {
			raw, err := s.roleCommand("helper", "cue-status")
			var frame cuemodel.Status
			return err == nil && json.Unmarshal(raw, &frame) == nil && frame.Visible == (id != "") && frame.CueID == id
		})
	}
	if err := waitFrame(s.queuedCue); err != nil {
		return fmt.Errorf("Helper did not present the queued Cue: %w", err)
	}
	if _, err := s.roleCommand("cue", "probe"); err == nil {
		return errors.New("Helper started a second Cue process")
	}
	if err := s.checkNativeBackground(); err != nil {
		return err
	}
	if err := s.client.DismissCue(s.ctx, s.queuedCue); err != nil {
		return err
	}
	if err := waitFrame(""); err != nil {
		return fmt.Errorf("Helper kept a dismissed Cue: %w", err)
	}
	s.queuedCue = ""
	s.result.Assertions = append(s.result.Assertions, "The original Helper presented and released the same service slot without a Cue process")
	return nil
}
