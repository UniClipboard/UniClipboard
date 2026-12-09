package localcontent

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func openSourceFile(path string) (*os.File, error) {
	name, err := sourceFileName(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	handle, err := windows.CreateFile(
		name,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

func sourceFileName(path string) (*uint16, error) {
	if len(path) < 248 && filepath.IsAbs(path) {
		return windows.UTF16PtrFromString(path)
	}
	fullPath, err := windows.FullPath(path)
	if err != nil {
		return nil, err
	}
	if len(fullPath) >= 248 {
		switch {
		case strings.HasPrefix(fullPath, `\\?\`), strings.HasPrefix(fullPath, `\\.\`), strings.HasPrefix(fullPath, `\??\`):
		case strings.HasPrefix(fullPath, `\\`):
			fullPath = `\\?\UNC\` + fullPath[2:]
		default:
			fullPath = `\\?\` + fullPath
		}
	}
	return windows.UTF16PtrFromString(fullPath)
}
