package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/cliinstall"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/commands"
)

// Exercise the installed commands in a temporary home through the same
// installer used by the settings screen. Never change the live Windows PATH.
func scenarioCLIInstall(t *testing.T) {
	var checks []string
	defer func() {
		out := os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT")
		if out == "" {
			return
		}
		data, err := json.MarshalIndent(map[string]any{
			"platform": runtime.GOOS, "checks": checks, "passed": !t.Failed(), "native_window": false,
		}, "", "  ")
		if err == nil {
			err = os.WriteFile(out, append(data, '\n'), 0600)
		}
		if err != nil {
			t.Error(err)
		}
	}()

	root := t.TempDir()
	buildEnv := os.Environ()
	goProgram, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	desktop := filepath.Join(root, "Desktop Package", "unic-desktop")
	if err := os.MkdirAll(filepath.Dir(desktop), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(desktop, nil, 0700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		installer := cliinstall.New(desktop)
		if _, err := installer.Install(); !errors.Is(err, commands.ErrMissingBundle) {
			t.Fatalf("missing CLI must fail before touching Windows PATH: %v", err)
		}
		checks = append(checks, "missing bundle refused before registry access", "Windows link and PATH integration NOT_RUN")
		return
	}

	home := filepath.Join(root, "user")
	bin := filepath.Join(home, ".local", "bin")
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	t.Setenv("APPIMAGE", "")
	t.Setenv("APPDIR", "")
	t.Setenv("FLATPAK_ID", "")
	t.Setenv("SNAP", "")
	t.Setenv("UNIC_INSTALL_FORMAT", "")
	installer := cliinstall.New(desktop)
	if _, err := installer.Install(); !errors.Is(err, commands.ErrMissingBundle) {
		t.Fatalf("missing CLI must fail before creating bin: %v", err)
	}
	if _, err := os.Stat(bin); !os.IsNotExist(err) {
		t.Fatalf("bin was touched with incomplete package: %v", err)
	}
	checks = append(checks, "missing bundle left bin untouched")

	build := exec.CommandContext(t.Context(), goProgram, "build", "-buildvcs=false", "-o", filepath.Dir(desktop)+string(os.PathSeparator), "./app/service/cmd/unic", "./app/service/cmd/unicd")
	build.Dir, build.Env = "../../../..", buildEnv
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build packaged CLI pair: %v, %s", err, out)
	}
	profile, err := os.MkdirTemp("/tmp", "ucli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(profile); err != nil {
			t.Error(err)
		}
	})
	t.Setenv("UNIC_HOME", profile)
	t.Setenv("UNIC_SOCK", filepath.Join(profile, "unic.sock"))
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	unic, alias := filepath.Join(bin, "unic"), filepath.Join(bin, "uniclip")
	foreign := filepath.Join(root, "missing-external-cli")
	if err := os.Symlink(foreign, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := installer.Install(); !errors.Is(err, commands.ErrConflict) {
		t.Fatalf("dangling alias must conflict: %v", err)
	} else if strings.Contains(err.Error(), root) {
		t.Fatal("conflict error exposed a private path outside its detail field")
	}
	if _, err := os.Lstat(unic); !os.IsNotExist(err) {
		t.Fatalf("install wrote unic beside a conflict: %v", err)
	}
	if target, err := os.Readlink(alias); err != nil || target != foreign {
		t.Fatalf("install changed an unrelated alias: %q, %v", target, err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	checks = append(checks, "dangling alias blocked install and remained intact")
	external := filepath.Join(root, "existing-cli")
	if err := os.Mkdir(external, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(filepath.Dir(desktop), "unic"), filepath.Join(external, "unic")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", external+string(os.PathListSeparator)+bin)
	if _, err := installer.Install(); !errors.Is(err, commands.ErrConflict) {
		t.Fatalf("command on PATH must conflict: %v", err)
	}
	if _, err := os.Lstat(unic); !os.IsNotExist(err) {
		t.Fatalf("conflicting PATH command did not prevent install: %v", err)
	}
	t.Setenv("PATH", bin)
	checks = append(checks, "CLI already on PATH blocked the install")
	manualTarget, err := filepath.EvalSymlinks(filepath.Join(filepath.Dir(desktop), "unic"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(manualTarget, unic); err != nil {
		t.Fatal(err)
	}
	if status, err := installer.Status(); !errors.Is(err, commands.ErrConflict) || status.Installed {
		t.Fatalf("registered a link created outside Desktop: %+v, %v", status, err)
	}
	if _, err := installer.Remove(); !errors.Is(err, commands.ErrConflict) {
		t.Fatalf("unregistered link must conflict: %v", err)
	}
	if target, err := os.Readlink(unic); err != nil || target != manualTarget {
		t.Fatalf("unregistered link was not preserved: %s, %v", target, err)
	}
	if err := os.Remove(unic); err != nil {
		t.Fatal(err)
	}
	checks = append(checks, "manually created link to the same bundled CLI was preserved")

	for i := 0; i < 2; i++ {
		if _, err := installer.Install(); err != nil {
			t.Fatal(err)
		}
	}
	if status, err := installer.Status(); err != nil || !status.Installed || !status.Complete || status.Bin != bin {
		t.Fatalf("unexpected installed status: %+v, %v", status, err)
	}
	companion, err := filepath.EvalSymlinks(filepath.Join(filepath.Dir(desktop), "unicd"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"unic", "uniclip"} {
		out, err := exec.CommandContext(t.Context(), name, "doctor", "--json").Output()
		var report struct {
			Checks []struct{ Name, Status, Detail string }
		}
		if err != nil || json.Unmarshal(out, &report) != nil {
			t.Fatalf("call %s through PATH: %v, %q", name, err, out)
		}
		found := false
		for _, check := range report.Checks {
			found = found || (check.Name == "binary" && check.Status == "ok" && check.Detail == companion)
		}
		if !found {
			t.Fatalf("%s did not find its bundled unicd: %s", name, out)
		}
	}
	checks = append(checks, "both installed commands resolved their original unicd through PATH after repeat install")

	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(alias, []byte("unrelated replacement"), 0700); err != nil {
		t.Fatal(err)
	}
	if status, err := installer.Remove(); !errors.Is(err, commands.ErrConflict) || status.Installed {
		t.Fatalf("remove must report the preserved alias and clear the owned installation: %+v, %v", status, err)
	}
	if data, err := os.ReadFile(alias); err != nil || string(data) != "unrelated replacement" {
		t.Fatalf("remove changed an unrelated alias: %q, %v", data, err)
	}
	if _, err := os.Lstat(unic); !os.IsNotExist(err) {
		t.Fatalf("managed link remained beside an unrelated alias: %v", err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := installer.Remove(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(unic); !os.IsNotExist(err) {
		t.Fatalf("managed link remained after removal: %v", err)
	}
	if status, err := installer.Status(); err != nil || status.Installed || status.Complete {
		t.Fatalf("unexpected status after removal: %+v, %v", status, err)
	}
	checks = append(checks, "removal preserved the replaced alias and removed the owned command")
	if _, err := installer.Install(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(manualTarget, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := installer.Remove(); !errors.Is(err, commands.ErrConflict) {
		t.Fatalf("manually recreated alias must conflict: %v", err)
	}
	if target, err := os.Readlink(alias); err != nil || target != manualTarget {
		t.Fatalf("remove changed the manually recreated alias: %q, %v", target, err)
	}
	if _, err := os.Lstat(unic); !os.IsNotExist(err) {
		t.Fatalf("managed link remained beside the recreated alias: %v", err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	checks = append(checks, "removal preserved a manually recreated alias with the same target")

	if runtime.GOOS == "linux" {
		for _, name := range []string{"APPIMAGE", "FLATPAK_ID", "SNAP", "UNIC_INSTALL_FORMAT"} {
			t.Run(name, func(t *testing.T) {
				t.Setenv(name, "appimage")
				if _, err := cliinstall.New(desktop).Install(); !errors.Is(err, commands.ErrManagedPackage) {
					t.Fatalf("managed package must fail before installation: %v", err)
				}
				checks = append(checks, name+" left bin untouched")
			})
		}
	}
	blockedHome := filepath.Join(root, "blocked-home")
	if err := os.WriteFile(blockedHome, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", blockedHome)
	if _, err := installer.Install(); err == nil {
		t.Fatal("install accepted a non-directory home")
	}
	checks = append(checks, "unusable home produced an install error")
}
