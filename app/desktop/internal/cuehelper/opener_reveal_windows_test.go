package cuehelper

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/uniclipboard/unic/internal/quickopen"
)

// TestWindowsFolderHandler uses an isolated classes root in a dedicated test
// process. Never replace the user's folder association.
func TestWindowsFolderHandler(t *testing.T) {
	if os.Getenv("UNIC_E2E") != "1" {
		t.Skip("requires isolated Windows process")
	}
	if len(os.Args) > 2 && os.Args[len(os.Args)-2] == "--" {
		f, err := os.OpenFile(os.Getenv("UNIC_REVEAL_RESULT"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if _, err = f.WriteString(os.Args[len(os.Args)-1]); err != nil {
			t.Fatal(err)
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "Received files & 中文, 1")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "a report, 1.exe")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(root, "result")
	t.Setenv("UNIC_REVEAL_RESULT", result)
	installFolderHandler(t, exe)
	if ExecuteOpenEffect(quickopen.TargetReveal, file+".missing") == nil {
		t.Fatal("missing file accepted")
	}
	start := time.Now()
	if err := ExecuteOpenEffect(quickopen.TargetReveal, file); err != nil {
		t.Fatal(err)
	}
	t.Logf("dispatch %s", time.Since(start))
	for time.Since(start) < 10*time.Second {
		if got, err := os.ReadFile(result); err == nil && len(got) > 0 {
			time.Sleep(300 * time.Millisecond)
			got, err = os.ReadFile(result)
			if err != nil || string(got) != dir {
				t.Fatal("expected exactly one invocation with the parent directory")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("configured folder handler was not invoked")
}

func installFolderHandler(t *testing.T, exe string) {
	t.Helper()
	name := fmt.Sprintf("Software\\UnicReveal-%d", os.Getpid())
	classes, existing, err := registry.CreateKey(registry.CURRENT_USER, name, registry.ALL_ACCESS)
	if err != nil || existing {
		t.Fatal("cannot isolate classes")
	}
	t.Cleanup(func() {
		if err := registry.DeleteKey(registry.CURRENT_USER, name); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(func() { _ = classes.Close() })
	for _, key := range []string{`Folder`, `Folder\shell`, `Folder\shell\custom`, `Folder\shell\custom\command`} {
		k, _, err := registry.CreateKey(classes, key, registry.ALL_ACCESS)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := registry.DeleteKey(classes, key); err != nil {
				t.Error(err)
			}
		})
		t.Cleanup(func() { _ = k.Close() })
		switch key {
		case `Folder\shell`:
			err = k.SetStringValue("", "custom")
		case `Folder\shell\custom\command`:
			err = k.SetStringValue("", `"`+exe+`" -test.run=^TestWindowsFolderHandler$ -- "%1"`)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	rootID := int32(-2147483648) // Win32 sign-extends HKEY_CLASSES_ROOT on 64-bit systems.
	classesRoot := uintptr(rootID)
	override := windows.NewLazySystemDLL("advapi32.dll").NewProc("RegOverridePredefKey")
	if code, _, _ := override.Call(classesRoot, uintptr(classes)); code != 0 {
		t.Fatalf("override failed: %d", code)
	}
	t.Cleanup(func() {
		if code, _, _ := override.Call(classesRoot, 0); code != 0 {
			t.Errorf("restore classes: %d", code)
		}
	})
}
