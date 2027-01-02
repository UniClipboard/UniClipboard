//go:build linux || windows || freebsd

package nativeboard

import (
	"os"
	"path/filepath"

	"github.com/uniclipboard/unic/internal/clip"
)

const maxRepresentation = 64 << 20

const writeMarkerFormat = "application/x-unic-image-write"

func clipboardFiles(paths []string) []clip.File {
	var files []clip.File
	for _, path := range paths {
		path = filepath.Clean(path)
		if !filepath.IsAbs(path) {
			continue
		}
		file := clip.File{Path: path, Name: filepath.Base(path)}
		if st, err := os.Stat(path); err == nil {
			file.Size, file.Directory = st.Size(), st.IsDir()
		}
		files = append(files, file)
	}
	return files
}
