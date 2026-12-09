//go:build !windows

package localcontent

import "os"

func openSourceFile(path string) (*os.File, error) {
	return os.Open(path)
}
