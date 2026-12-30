package mobile

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
)

// GetStorageUsage measures the profile and cache on demand. Native hosts add
// their app footprint. Reservations are promises, not files on disk.
func (m *Engine) GetStorageUsage() (string, error) {
	state, err := m.e.GetFileCacheState(context.Background())
	if err != nil {
		return "", wrapErr(err)
	}
	usage := map[string]int64{
		"stored_bytes": state.StoredBytes, "reserved_bytes": state.ReservedBytes,
		"total_bytes": 0, "received_bytes": 0, "cache_bytes": 0, "database_bytes": 0,
	}
	roots := []string{m.dataDir}
	if !inside(m.cacheDir, m.dataDir) {
		roots = append(roots, m.cacheDir)
	}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			usage["total_bytes"] += info.Size()
			switch {
			case inside(path, m.files.inbox):
				usage["received_bytes"] += info.Size()
			case inside(path, m.cacheDir):
				usage["cache_bytes"] += info.Size()
			case databaseFile(d.Name()):
				usage["database_bytes"] += info.Size()
			}
			return nil
		})
		if err != nil {
			return "", wrapErr(errMobileFileUnavailable)
		}
	}
	return marshalJSON(usage)
}

func inside(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

func databaseFile(name string) bool {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		name = strings.TrimSuffix(name, suffix)
	}
	switch filepath.Ext(name) {
	case ".db", ".sqlite", ".sqlite3":
		return true
	}
	return false
}
