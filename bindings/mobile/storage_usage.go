package mobile

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
)

type storageCharge struct {
	category string
	size     int64
}

// A save URL can name the same file as an inbox root. Charge the inbox
// first regardless of walk order. After unlink, only the cache owns it.
func (m *Engine) countFile(usage map[string]int64, links storageLinks, path string, info fs.FileInfo) {
	category := ""
	switch {
	case inside(path, m.files.inbox):
		category = "received_bytes"
	case inside(path, m.cacheDir):
		category = "cache_bytes"
	case databaseFile(info.Name()):
		category = "database_bytes"
	}
	size := info.Size()
	if prior := links.charge(info); prior != nil {
		if prior.size != 0 {
			if prior.category != "cache_bytes" || category == "cache_bytes" {
				return
			}
			usage["cache_bytes"] -= prior.size
			usage["total_bytes"] -= prior.size
		}
		*prior = storageCharge{category, size}
	}
	usage["total_bytes"] += size
	if category != "" {
		usage[category] += size
	}
}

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
	links := make(storageLinks)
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
			m.countFile(usage, links, path, info)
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
