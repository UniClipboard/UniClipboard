package paths

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ResolveReceiveDirectory checks that a custom receive directory exists and
// returns its canonical path and identity.
func ResolveReceiveDirectory(directory, dataDir string) (string, os.FileInfo, error) {
	if !filepath.IsAbs(directory) {
		return "", nil, errors.New("invalid custom receive directory")
	}
	resolved, err := EvalSymlinks(directory)
	if err != nil {
		return "", nil, errors.New("custom receive directory is unavailable")
	}
	if err := CheckReceiveDirectory(resolved, dataDir); err != nil {
		return "", nil, err
	}
	identity, err := os.Stat(resolved)
	if err != nil || !identity.IsDir() {
		return "", nil, errors.New("custom receive directory is unavailable")
	}
	return resolved, identity, nil
}

// CheckReceiveDirectory keeps a resolved receive directory disjoint from the profile.
func CheckReceiveDirectory(directory, dataDir string) error {
	internal, err := filepath.Abs(dataDir)
	if err != nil {
		return errors.New("application storage directory is unavailable")
	}
	if resolved, err := EvalSymlinks(internal); err == nil {
		internal = resolved
	}
	contains := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
	}
	if contains(internal, directory) || contains(directory, internal) {
		return errors.New("receive directory must be outside application storage")
	}
	return nil
}
