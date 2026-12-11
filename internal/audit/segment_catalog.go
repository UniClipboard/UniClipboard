package audit

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	auditSegmentPrefix = "seg_"
	auditSegmentExt    = ".sqlite"
)

const auditSegmentCatalogSchema = `
CREATE TABLE IF NOT EXISTS audit_segments (
	id TEXT PRIMARY KEY,
	generation INTEGER NOT NULL,
	created_ms INTEGER NOT NULL
);
`

var auditFileSuffixes = []string{"", "-wal", "-shm", "-journal"}

type auditSegment struct {
	id        string
	createdMs int64
	*store
}

type segmentedStore struct {
	mu          sync.RWMutex
	catalog     *store
	segments    []*auditSegment // Oldest registration first. Membership changes hold mu.
	generation  int64
	segmentDir  string
	maxSteps    int
	maxMetaByte int
	maxDiskByte int64
}

func openSegmentedStore(profileDir string, maxSteps, maxMetaByte int, maxDiskByte int64) (_ *segmentedStore, err error) {
	if profileDir == "" {
		return nil, errors.New("missing audit profile directory")
	}
	catalogPath := filepath.Join(profileDir, "audit-catalog.sqlite")
	s := &segmentedStore{
		segmentDir: filepath.Join(profileDir, "audit-segments"),
		maxSteps:   maxSteps, maxMetaByte: maxMetaByte, maxDiskByte: maxDiskByte,
	}
	if err := s.prepareCatalogLayout(profileDir, catalogPath); err != nil {
		return nil, err
	}
	s.catalog, err = openStore(catalogPath, maxSteps, maxMetaByte)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = s.Close()
		}
	}()
	if _, err := s.catalog.writeDB.Exec(`PRAGMA synchronous = FULL`); err != nil {
		return nil, err
	}
	if _, err := s.catalog.writeDB.Exec(auditSegmentCatalogSchema); err != nil {
		return nil, err
	}
	s.generation, _, err = s.catalog.settings(DefaultRetention)
	if err != nil {
		return nil, err
	}
	active, err := s.catalogSegments()
	if err != nil {
		return nil, err
	}
	_ = s.cleanupOrphans()
	if err := s.openActiveSegments(active); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *segmentedStore) prepareCatalogLayout(profileDir, catalogPath string) error {
	dirCreated := false
	if err := os.Mkdir(s.segmentDir, 0o700); err == nil {
		dirCreated = true
	} else if !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := os.Lstat(s.segmentDir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("invalid audit segment directory")
	}
	if err := auditRegularFiles(catalogPath); err != nil {
		return err
	}
	catalogCreated := false
	if _, err := os.Lstat(catalogPath); errors.Is(err, fs.ErrNotExist) {
		files, err := os.ReadDir(s.segmentDir)
		if err != nil {
			return err
		}
		for _, file := range files {
			if _, ok := auditSegmentFileID(file.Name()); ok {
				return errors.New("existing audit segments have no catalog")
			}
		}
		if err := createAuditFile(catalogPath); err != nil {
			return err
		}
		catalogCreated = true
	} else if err != nil {
		return err
	}
	if dirCreated || catalogCreated {
		return syncAuditDir(profileDir)
	}
	return nil
}

func (s *segmentedStore) openActiveSegments(active []*auditSegment) error {
	for i, entry := range active {
		path := s.segmentPath(entry.id)
		if err := auditRegularFiles(path); err != nil {
			return err
		}
		if _, err := os.Lstat(path); err != nil {
			return err
		}
		var err error
		entry.store, err = openStore(path, s.maxSteps, s.maxMetaByte)
		if err != nil {
			return err
		}
		s.segments = append(s.segments, entry)
		if generation, _, err := entry.settings(DefaultRetention); err != nil || generation != s.generation {
			return errors.Join(errors.New("audit segment generation does not match its registration"), err)
		}
		if runtime.GOOS == "darwin" && i < len(active)-1 {
			entry.releaseIdleConnections()
		}
	}
	return nil
}

func (s *segmentedStore) catalogSegments() ([]*auditSegment, error) {
	rows, err := s.catalog.readDB.Query(`SELECT id, generation, created_ms FROM audit_segments ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var active []*auditSegment
	for rows.Next() {
		entry := &auditSegment{}
		var generation int64
		if err := rows.Scan(&entry.id, &generation, &entry.createdMs); err != nil {
			return nil, err
		}
		if !validAuditSegmentID(entry.id) {
			return nil, errors.New("invalid audit segment ID")
		}
		if generation != s.generation {
			return nil, errors.New("invalid audit segment generation")
		}
		active = append(active, entry)
	}
	return active, rows.Err()
}

func (s *segmentedStore) createSegment(now time.Time) (_ *auditSegment, err error) {
	entry := &auditSegment{id: NewID(auditSegmentPrefix), createdMs: now.UnixMilli()}
	path := s.segmentPath(entry.id)
	if err := createAuditFile(path); err != nil {
		return nil, err
	}
	publishAttempted := false
	defer func() {
		if err != nil {
			if entry.store != nil {
				_ = entry.Close()
			}
			if !publishAttempted {
				_ = removeAuditFiles(path)
			}
		}
	}()
	entry.store, err = openStore(path, s.maxSteps, s.maxMetaByte)
	if err != nil {
		return nil, err
	}
	if _, err := entry.writeDB.Exec(`PRAGMA synchronous = FULL`); err != nil {
		return nil, err
	}
	if _, err := entry.writeDB.Exec(`UPDATE audit_meta SET v = ? WHERE k = 'generation'`, s.generation); err != nil {
		return nil, err
	}
	var busy, log, checkpointed int
	if err := entry.writeDB.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &checkpointed); err != nil {
		return nil, err
	}
	if busy != 0 {
		return nil, errors.New("initial audit segment checkpoint is busy")
	}
	if err := syncAuditDir(s.segmentDir); err != nil {
		return nil, err
	}
	// If publication reports an I/O failure, let startup reconcile the file
	// against the durable catalog instead of deleting a potentially live segment.
	publishAttempted = true
	if _, err := s.catalog.writeDB.Exec(`INSERT INTO audit_segments (id, generation, created_ms) VALUES (?, ?, ?)`, entry.id, s.generation, entry.createdMs); err != nil {
		return nil, err
	}
	if runtime.GOOS == "darwin" && len(s.segments) > 0 {
		s.segments[len(s.segments)-1].releaseIdleConnections()
	}
	s.segments = append(s.segments, entry)
	return entry, nil
}

func (s *segmentedStore) retireSegments(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.catalog.writeDB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM audit_segments WHERE id = ? AND generation = ?`, id, s.generation); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return errors.Join(s.detachSegments(ids), s.cleanupOrphans())
}

func (s *segmentedStore) detachSegments(ids []string) error {
	retired := make(map[string]bool, len(ids))
	for _, id := range ids {
		retired[id] = true
	}
	var err error
	active := s.segments[:0]
	for _, entry := range s.segments {
		if retired[entry.id] {
			err = errors.Join(err, entry.Close())
			continue
		}
		active = append(active, entry)
	}
	clear(s.segments[len(active):])
	s.segments = active
	return err
}

func (s *segmentedStore) cleanupOrphans() error {
	// Use durable membership. A failed publication may have reached disk even
	// when the corresponding segment is absent from the in-memory slice.
	active, err := s.catalogSegments()
	if err != nil {
		return err
	}
	known := make(map[string]struct{}, len(active))
	for _, segment := range active {
		known[segment.id] = struct{}{}
	}
	files, err := os.ReadDir(s.segmentDir)
	if err != nil {
		return err
	}
	var cleanupErr error
	for _, file := range files {
		id, ok := auditSegmentFileID(file.Name())
		if !ok {
			continue
		}
		if _, registered := known[id]; !registered {
			cleanupErr = errors.Join(cleanupErr, removeAuditFiles(s.segmentPath(id)))
			known[id] = struct{}{}
		}
	}
	return cleanupErr
}

func (s *segmentedStore) segmentPath(id string) string {
	return filepath.Join(s.segmentDir, id+auditSegmentExt)
}

func (s *segmentedStore) settings(retention time.Duration) (int64, time.Duration, error) {
	return s.catalog.settings(retention)
}

// Disk accounting reads only fixed paths, including unpublished and retired files.
// It can also be called while the caller holds mu.
func (s *segmentedStore) diskBytes() int64 {
	total, err := s.measureDiskBytes()
	if err != nil {
		return max(total, s.maxDiskByte)
	}
	return total
}

func (s *segmentedStore) measureDiskBytes() (int64, error) {
	var total int64
	for _, suffix := range auditFileSuffixes {
		size, err := auditFileBytes(s.catalog.path + suffix)
		if err != nil {
			return total, err
		}
		total += size
	}
	files, err := os.ReadDir(s.segmentDir)
	if err != nil {
		return total, err
	}
	for _, file := range files {
		if _, ok := auditSegmentFileID(file.Name()); !ok {
			continue
		}
		size, err := auditFileBytes(filepath.Join(s.segmentDir, file.Name()))
		if err != nil {
			return total, err
		}
		total += size
	}
	return total, nil
}

func (s *segmentedStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	for _, entry := range s.segments {
		err = errors.Join(err, entry.Close())
	}
	s.segments = nil
	if s.catalog != nil {
		err = errors.Join(err, s.catalog.Close())
	}
	return err
}

func validAuditSegmentID(id string) bool {
	value, ok := strings.CutPrefix(id, auditSegmentPrefix)
	if !ok || len(value) != 24 || strings.ToLower(value) != value {
		return false
	}
	var decoded [12]byte
	_, err := hex.Decode(decoded[:], []byte(value))
	return err == nil
}

func auditSegmentFileID(name string) (string, bool) {
	id, suffix, found := strings.Cut(name, auditSegmentExt)
	if !found || !validAuditSegmentID(id) || !slices.Contains(auditFileSuffixes, suffix) {
		return "", false
	}
	return id, true
}

func auditFileBytes(path string) (int64, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errors.New("invalid audit database file")
	}
	return info.Size(), nil
}

func auditRegularFiles(path string) error {
	for _, suffix := range auditFileSuffixes {
		if _, err := auditFileBytes(path + suffix); err != nil {
			return err
		}
	}
	return nil
}

func createAuditFile(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func syncAuditDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func removeAuditFiles(path string) error {
	if err := auditRegularFiles(path); err != nil {
		return err
	}
	for _, suffix := range slices.Backward(auditFileSuffixes) {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove retired audit file: %w", err)
		}
	}
	return nil
}
