package usecase

import (
	"os"
	"path/filepath"
	"testing"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

func TestInstanceDirPrivateAndLocked(t *testing.T) {
	dir := t.TempDir()
	d, l, err := lifecycle.OpenInstanceDir(dir, "x")
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(d); fi.Mode().Perm() != 0o700 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if _, _, err := lifecycle.OpenInstanceDir(dir, "x"); err == nil {
		t.Fatal("second lock must fail")
	}
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	if _, l2, err := lifecycle.OpenInstanceDir(dir, "x"); err != nil {
		t.Fatal(err)
	} else if err := l2.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestInstanceDirRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	out := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "plugin-data"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, filepath.Join(dir, "plugin-data", "x")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := lifecycle.OpenInstanceDir(dir, "x"); err == nil {
		t.Fatal("symlink must be refused")
	}
}
