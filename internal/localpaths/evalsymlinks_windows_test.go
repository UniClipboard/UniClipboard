//go:build windows

package paths

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestNormalizeWindowsFinalPath(t *testing.T) {
	tests := []struct {
		raw    string
		want   string
		wantOK bool
	}{
		{raw: `\\?\C:\Users\mark\AppData`, want: `C:\Users\mark\AppData`, wantOK: true},
		{raw: `\\?\c:\Users\mark`, want: `C:\Users\mark`, wantOK: true},
		{raw: `\\?\UNC\Mac\Home\work`, want: `\\Mac\Home\work`, wantOK: true},
		{raw: `\\?\Volume{1234-5678}\dir`, want: "", wantOK: false},
		{raw: `d:\data\unic`, want: `D:\data\unic`, wantOK: true},
	}
	for _, tc := range tests {
		got, ok := normalizeWindowsFinalPath(tc.raw)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("normalizeWindowsFinalPath(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestEvalSymlinksWindowsJunction(t *testing.T) {
	// Keep paths short so the AF_UNIX socket test stays well below Windows'
	// 108-byte sockaddr_un.sun_path limit.
	root, err := os.MkdirTemp("", "uj-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })

	realRoot, err := EvalSymlinks(root)
	if err != nil {
		t.Fatalf("EvalSymlinks(TempDir): %v", err)
	}

	targetUser := filepath.Join(realRoot, "real", "xx")
	targetAppData := filepath.Join(targetUser, "AppData", "Roaming")
	targetFile := filepath.Join(targetAppData, "sample.txt")
	if err := os.MkdirAll(targetAppData, 0o700); err != nil {
		t.Fatalf("MkdirAll target: %v", err)
	}
	if err := os.WriteFile(targetFile, []byte("ok"), 0o600); err != nil {
		t.Fatalf("WriteFile target: %v", err)
	}

	junctionParent := filepath.Join(realRoot, "j")
	if err := os.MkdirAll(junctionParent, 0o700); err != nil {
		t.Fatalf("MkdirAll junctionParent: %v", err)
	}
	junction := filepath.Join(junctionParent, "xx")
	cmd := exec.Command("cmd", "/c", "mklink", "/J", junction, targetUser)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mklink /J failed: %v: %s", err, string(out))
	}
	t.Cleanup(func() {
		_ = exec.Command("cmd", "/c", "rmdir", "/q", junction).Run()
	})

	// 1. Junction itself resolves to real target.
	gotJunction, err := EvalSymlinks(junction)
	if err != nil {
		t.Fatalf("EvalSymlinks(junction) failed: %v", err)
	}
	if gotJunction != targetUser {
		t.Fatalf("EvalSymlinks(junction) = %q, want %q", gotJunction, targetUser)
	}

	// 2. Subdirectory and file behind junction resolve to real target.
	throughDir := filepath.Join(junction, "AppData", "Roaming")
	gotDir, err := EvalSymlinks(throughDir)
	if err != nil {
		t.Fatalf("EvalSymlinks(throughDir) failed: %v", err)
	}
	if gotDir != targetAppData {
		t.Fatalf("EvalSymlinks(throughDir) = %q, want %q", gotDir, targetAppData)
	}

	throughFile := filepath.Join(throughDir, "sample.txt")
	gotFile, err := EvalSymlinks(throughFile)
	if err != nil {
		t.Fatalf("EvalSymlinks(throughFile) failed: %v", err)
	}
	if gotFile != targetFile {
		t.Fatalf("EvalSymlinks(throughFile) = %q, want %q", gotFile, targetFile)
	}

	// 3. Non-existent path behind junction reports os.ErrNotExist.
	missing := filepath.Join(throughDir, "does-not-exist")
	if _, err := EvalSymlinks(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("EvalSymlinks(missing) err = %v, want os.ErrNotExist", err)
	}

	// 4. AF_UNIX socket behind junction resolves to real target path.
	sockThrough := filepath.Join(junction, "u.sock")
	ln, err := net.Listen("unix", sockThrough)
	if err != nil {
		t.Fatalf("net.Listen(unix) failed: %v", err)
	}
	defer func() { _ = ln.Close() }()
	gotSock, err := EvalSymlinks(sockThrough)
	if err != nil {
		t.Fatalf("EvalSymlinks(sockThrough) failed: %v", err)
	}
	wantSock := filepath.Join(targetUser, "u.sock")
	if gotSock != wantSock {
		t.Fatalf("EvalSymlinks(sockThrough) = %q, want %q", gotSock, wantSock)
	}

	// 5. paths.Dir() succeeds when APPDATA traverses a junction.
	t.Setenv("UNIC_HOME", "")
	t.Setenv("UNIC_PROFILE", "")
	t.Setenv("APPDATA", throughDir)
	gotProfileDir, err := Dir()
	if err != nil {
		t.Fatalf("Dir() with junction APPDATA failed: %v", err)
	}
	wantProfileDir := filepath.Join(targetAppData, baseDirName())
	if gotProfileDir != wantProfileDir {
		t.Fatalf("Dir() = %q, want %q", gotProfileDir, wantProfileDir)
	}

	// 6. Broken junction fails with os.ErrNotExist.
	brokenTarget := filepath.Join(realRoot, "vanished_target")
	if err := os.MkdirAll(brokenTarget, 0o700); err != nil {
		t.Fatalf("MkdirAll brokenTarget: %v", err)
	}
	brokenJunction := filepath.Join(junctionParent, "broken")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", brokenJunction, brokenTarget).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J broken failed: %v: %s", err, string(out))
	}
	t.Cleanup(func() {
		_ = exec.Command("cmd", "/c", "rmdir", "/q", brokenJunction).Run()
	})
	if err := os.Remove(brokenTarget); err != nil {
		t.Fatalf("Remove brokenTarget: %v", err)
	}
	if _, err := EvalSymlinks(brokenJunction); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("EvalSymlinks(brokenJunction) err = %v, want os.ErrNotExist", err)
	}
}
