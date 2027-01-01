//go:build !windows

package supportreports

import "os"

func syncDirectory(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync()
}

func commitRecord(root *os.Root, tmp, name string) error {
	if err := root.Rename(tmp, name); err != nil {
		return err
	}
	return syncDirectory(root)
}
