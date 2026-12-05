//go:build !windows

package exttoken

import "os"

func privateFile(_ string, st os.FileInfo) bool { return st.Mode().Perm() == 0o600 }

// Set the exact private mode even when the caller uses a restrictive umask.
func protect(path string, directory bool) error {
	mode := os.FileMode(0o600)
	if directory {
		mode = 0o700
	}
	return os.Chmod(path, mode)
}
