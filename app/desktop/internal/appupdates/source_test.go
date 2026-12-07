package appupdates

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	paths "github.com/uniclipboard/unic/internal/localpaths"
)

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if resolved, err := paths.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return dir
}

func writeFakeBrew(t *testing.T, dir, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell fake brew script is POSIX-only")
	}
	path := filepath.Join(dir, "brew")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("write fake brew: %v", err)
	}
	return path
}

func TestHomebrewOwnerSkipsBrewWhenCaskMissing(t *testing.T) {
	root := canonicalTempDir(t)
	bundle := filepath.Join(root, "Applications", "Unic.app")
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	caskroom := filepath.Join(root, "homebrew", "Caskroom")
	if err := os.MkdirAll(caskroom, 0o755); err != nil {
		t.Fatal(err)
	}
	// Even a failing brew binary must not be invoked when Caskroom/uniclipboard is absent.
	brewPath := filepath.Join(root, "homebrew", "bin", "brew")
	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(filepath.Dir(brewPath), 0o755); err != nil {
			t.Fatal(err)
		}
		brewPath = writeFakeBrew(t, filepath.Dir(brewPath), "echo 'network error' >&2; exit 2")
	}

	got := homebrewOwnerWith(context.Background(), bundle, []homebrewPrefix{
		{caskroom: caskroom, brewPath: brewPath},
	})
	if got != "direct" {
		t.Fatalf("homebrewOwnerWith() = %q, want %q", got, "direct")
	}
}

func TestHomebrewOwnerMatchesCaskroomSymlinkWithoutBrew(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("macOS caskroom symlink test")
	}
	root := canonicalTempDir(t)
	bundle := filepath.Join(root, "Applications", "Unic.app")
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	caskroom := filepath.Join(root, "homebrew", "Caskroom")
	versionDir := filepath.Join(caskroom, homebrewCaskToken, "2.3.0,4")
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bundle, filepath.Join(versionDir, "Unic.app")); err != nil {
		t.Fatal(err)
	}
	// Broken brew binary proves ownership is resolved directly from Caskroom.
	binDir := filepath.Join(root, "homebrew", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	brewPath := writeFakeBrew(t, binDir, "exit 2")

	got := homebrewOwnerWith(context.Background(), bundle, []homebrewPrefix{
		{caskroom: caskroom, brewPath: brewPath},
	})
	if got != "Homebrew" {
		t.Fatalf("homebrewOwnerWith() = %q, want %q", got, "Homebrew")
	}
}

func TestHomebrewOwnerMatchesNestedCaskroomSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("macOS caskroom symlink test")
	}
	root := canonicalTempDir(t)
	bundle := filepath.Join(root, "Applications", "Unic.app")
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	caskroom := filepath.Join(root, "homebrew", "Caskroom")
	nestedDir := filepath.Join(caskroom, homebrewCaskToken, "2.3.0,4", "Unic-2.3.0")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bundle, filepath.Join(nestedDir, "Unic.app")); err != nil {
		t.Fatal(err)
	}

	got := homebrewOwnerWith(context.Background(), bundle, []homebrewPrefix{
		{caskroom: caskroom},
	})
	if got != "Homebrew" {
		t.Fatalf("homebrewOwnerWith() = %q, want %q", got, "Homebrew")
	}
}

func TestHomebrewOwnerFallsBackToOfflineBrewWhenCaskDirHasDifferentBundle(t *testing.T) {
	root := canonicalTempDir(t)
	otherBundle := filepath.Join(root, "Applications", "Unic.app")
	directBundle := filepath.Join(root, "Users", "demo", "Applications", "Unic.app")
	if err := os.MkdirAll(otherBundle, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(directBundle, 0o755); err != nil {
		t.Fatal(err)
	}
	caskroom := filepath.Join(root, "homebrew", "Caskroom")
	versionDir := filepath.Join(caskroom, homebrewCaskToken, "2.3.0,4")
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(otherBundle, filepath.Join(versionDir, "Unic.app")); err != nil {
			t.Fatal(err)
		}
	}
	binDir := filepath.Join(root, "homebrew", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	brewPath := writeFakeBrew(t, binDir, `
if [ "$HOMEBREW_NO_INSTALL_FROM_API" != "1" ]; then
  echo "missing HOMEBREW_NO_INSTALL_FROM_API=1" >&2
  exit 1
fi
printf "==> App\n%s (42 files, 10MB)\n" "`+otherBundle+`"
`)

	got := homebrewOwnerWith(context.Background(), directBundle, []homebrewPrefix{
		{caskroom: caskroom, brewPath: brewPath},
	})
	if got != "direct" {
		t.Fatalf("homebrewOwnerWith() = %q, want %q", got, "direct")
	}
}

func TestHomebrewOwnerFailsClosedOnUnexpectedBrewErrorWhenCaskExists(t *testing.T) {
	root := canonicalTempDir(t)
	bundle := filepath.Join(root, "Applications", "Unic.app")
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	caskroom := filepath.Join(root, "homebrew", "Caskroom")
	if err := os.MkdirAll(filepath.Join(caskroom, homebrewCaskToken, "2.3.0,4"), 0o755); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(root, "homebrew", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	brewPath := writeFakeBrew(t, binDir, "echo 'unexpected failure' >&2; exit 2")

	got := homebrewOwnerWith(context.Background(), bundle, []homebrewPrefix{
		{caskroom: caskroom, brewPath: brewPath},
	})
	if got != "" {
		t.Fatalf("homebrewOwnerWith() = %q, want empty string", got)
	}
}
