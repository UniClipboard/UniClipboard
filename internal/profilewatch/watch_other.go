//go:build !darwin

package profilewatch

import (
	"path/filepath"

	"github.com/fsnotify/fsnotify"
)

type FileWatcher = fsnotify.Watcher

// WatchFile watches the parent so atomic replacement remains visible.
func WatchFile(name string) (*FileWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	if err = w.Add(filepath.Dir(name)); err != nil {
		_ = w.Close()
		return nil, err
	}
	return w, nil
}
