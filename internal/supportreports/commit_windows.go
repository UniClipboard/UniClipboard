package supportreports

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Windows uses a write-through rename instead of syncing a directory handle.
// If removal is interrupted, the last durable state still suppresses sharing.
func syncDirectory(_ *os.Root) error { return nil }

func commitRecord(root *os.Root, tmp, name string) error {
	from, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), tmp))
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), name))
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH|windows.MOVEFILE_REPLACE_EXISTING)
}
