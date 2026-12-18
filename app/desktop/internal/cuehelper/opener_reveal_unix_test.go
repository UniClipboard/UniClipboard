//go:build darwin || linux

package cuehelper

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestRevealCommandOpensFileLocation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Received files")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	document := filepath.Join(dir, "a report.pdf")
	if err := os.WriteFile(document, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "a script.sh")
	if err := os.WriteFile(script, nil, 0o700); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, path, linuxLocation string
	}{
		{name: "document", path: document, linuxLocation: dir},
		{name: "executable", path: script, linuxLocation: dir},
		{name: "directory", path: dir, linuxLocation: dir + string(os.PathSeparator)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := []string{"xdg-open", tc.linuxLocation}
			if runtime.GOOS == "darwin" {
				want = []string{"open", "-R", tc.path}
			}
			if got := revealCommand(tc.path).Args; !slices.Equal(got, want) {
				t.Fatalf("reveal command = %q, want %q", got, want)
			}
		})
	}
}
