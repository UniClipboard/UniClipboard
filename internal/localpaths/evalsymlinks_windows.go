//go:build windows

package paths

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// EvalSymlinks returns the path name after the evaluation of symbolic links and
// Windows directory junctions (IO_REPARSE_TAG_MOUNT_POINT).
//
// Starting in Go 1.23 (GODEBUG=winsymlink=1), os.Lstat reports directory
// junctions as ModeIrregular rather than ModeSymlink or ModeDir, which causes
// filepath.EvalSymlinks to fail with ENOTDIR when traversing a junction such as
// a redirected C:\Users\<name> profile directory. Resolving through
// GetFinalPathNameByHandleW follows both symlinks and junctions natively.
func EvalSymlinks(path string) (string, error) {
	if path == "" {
		return filepath.EvalSymlinks(path)
	}
	resolved, err := finalPathByHandle(path)
	if err == nil {
		return resolved, nil
	}
	if errors.Is(err, windows.ERROR_CANT_ACCESS_FILE) {
		// AF_UNIX sockets (such as unic.sock) are reparse points that cannot be
		// opened with CreateFile without FILE_FLAG_OPEN_REPARSE_POINT. Resolve
		// the parent directory and keep the socket entry name.
		if fi, lerr := os.Lstat(path); lerr == nil && fi.Mode()&os.ModeSocket != 0 {
			dir := filepath.Dir(path)
			if dir != path {
				if resolvedDir, derr := finalPathByHandle(dir); derr == nil {
					return filepath.Join(resolvedDir, filepath.Base(path)), nil
				}
			}
		}
	}
	return "", &os.PathError{Op: "evalsymlinks", Path: path, Err: err}
}

func finalPathByHandle(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(
		p,
		0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return "", err
	}
	defer func() { _ = windows.CloseHandle(h) }()

	const (
		fileNameNormalized = 0x0
		volumeNameDOS      = 0x0
	)

	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), fileNameNormalized|volumeNameDOS)
		if err != nil {
			// Volumes mounted without a DOS drive letter cannot use VOLUME_NAME_DOS;
			// fall back to stdlib EvalSymlinks before surfacing the error.
			if fallback, ferr := filepath.EvalSymlinks(path); ferr == nil {
				return fallback, nil
			}
			return "", err
		}
		if n == 0 {
			return "", windows.ERROR_INVALID_DATA
		}
		if int(n) < len(buf) {
			raw := windows.UTF16ToString(buf[:n])
			normalized, ok := normalizeWindowsFinalPath(raw)
			if !ok {
				if fallback, ferr := filepath.EvalSymlinks(path); ferr == nil {
					return fallback, nil
				}
				return filepath.Clean(raw), nil
			}
			return filepath.Clean(normalized), nil
		}
		buf = make([]uint16, n+1)
	}
}

func normalizeWindowsFinalPath(raw string) (string, bool) {
	if strings.HasPrefix(raw, `\\?\UNC\`) {
		return `\\` + raw[len(`\\?\UNC\`):], true
	}
	if strings.HasPrefix(raw, `\\?\`) {
		rest := raw[len(`\\?\`):]
		if len(rest) >= 2 && rest[1] == ':' {
			if rest[0] >= 'a' && rest[0] <= 'z' {
				rest = string(rest[0]-('a'-'A')) + rest[1:]
			}
			return rest, true
		}
		return "", false
	}
	if len(raw) >= 2 && raw[1] == ':' && raw[0] >= 'a' && raw[0] <= 'z' {
		raw = string(raw[0]-('a'-'A')) + raw[1:]
	}
	return raw, true
}
