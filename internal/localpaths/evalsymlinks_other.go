//go:build !windows

package paths

import "path/filepath"

// EvalSymlinks returns the path name after the evaluation of any symbolic links.
func EvalSymlinks(path string) (string, error) {
	return filepath.EvalSymlinks(path)
}
