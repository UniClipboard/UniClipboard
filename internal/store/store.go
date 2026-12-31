// Package store persists the device identity and the paired peers in SQLite.
package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"errors"
	"runtime"
	"strconv"
	"sync"

	"github.com/uniclipboard/unic/internal/sqldb"
)

type Store struct {
	db, search *sql.DB
	sendSeqMu  sync.Mutex
}

const schema = `
CREATE TABLE IF NOT EXISTS file_cache (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, size INTEGER NOT NULL,
 completed_ms INTEGER NOT NULL, available INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS history_imports (
 source TEXT NOT NULL, record_id TEXT NOT NULL, history_id TEXT NOT NULL,
 PRIMARY KEY(source, record_id)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS history_labels (name TEXT PRIMARY KEY) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS clip_item_order (
 item_seq INTEGER PRIMARY KEY REFERENCES clip_items(seq) ON DELETE CASCADE,
 order_ms INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS clip_item_order_time ON clip_item_order(order_ms, item_seq);
CREATE TABLE IF NOT EXISTS history_import_limits (
 id INTEGER PRIMARY KEY CHECK(id=1), max_items INTEGER NOT NULL,
 max_bytes INTEGER NOT NULL, max_stored_bytes INTEGER NOT NULL
);
`

// The writer and the independent history reader each retain a page cache.
func storeOptions(options string) string {
	switch runtime.GOOS {
	case "darwin":
		return options + "&_pragma=cache_size(-64)&_pragma=mmap_size(33554432)"
	case "windows":
		return options + "&_pragma=cache_size(-128)"
	}
	return options
}

func Open(path string) (*Store, error) {
	// A single connection serializes access; the load is tiny.
	db, err := sql.Open(sqldb.Driver, "file:"+path+storeOptions(sqldb.WriteOptions))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	// LAN recovery is additive, like the search index. Install it after the
	// frozen history steps so the previous daemon can still open the profile.
	if _, err := db.Exec(lanFileSchema + ";" + inviteSchema); err != nil {
		_ = db.Close()
		return nil, err
	}
	reader, err := openSearch(db, path)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db, search: reader}, nil
}

func (s *Store) Close() error { return errors.Join(s.search.Close(), s.db.Close()) }

// Meta returns the stored value, or nil if the key is absent.
func (s *Store) Meta(k string) ([]byte, error) {
	var v []byte
	err := s.db.QueryRow(`SELECT v FROM meta WHERE k = ?`, k).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

const setMetaSQL = `INSERT INTO meta (k, v) VALUES (?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v`

func (s *Store) SetMeta(k string, v []byte) error {
	_, err := s.db.Exec(setMetaSQL, k, v)
	return err
}

// NextSendSequence allocates a sequence before any route can publish a send.
// The Engine holds the exclusive data-directory lock for this store.
func (s *Store) NextSendSequence(ctx context.Context) (uint64, error) {
	const key = "sync.send_sequence"
	s.sendSeqMu.Lock()
	defer s.sendSeqMu.Unlock()

	raw, err := s.Meta(key)
	if err != nil {
		return 0, err
	}
	seq := uint64(1)
	if raw != nil {
		if len(raw) != 8 {
			return 0, errors.New("invalid stored send sequence")
		}
		seq = binary.BigEndian.Uint64(raw) + 1
		if seq <= 1 {
			return 0, errors.New("invalid or exhausted send sequence")
		}
	}
	if err := s.SetMetaDurable(ctx, key, binary.BigEndian.AppendUint64(nil, seq)); err != nil {
		return 0, err
	}
	return seq, nil
}

// SetMetaDurable commits a value with at least FULL synchronous mode on the
// writer connection, then restores the usual mode before returning it.
func (s *Store) SetMetaDurable(ctx context.Context, k string, v []byte) (err error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	var mode int
	if err := conn.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&mode); err != nil {
		return err
	}
	if mode < 2 { // FULL is 2, EXTRA is 3.
		defer func() {
			_, restoreErr := conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA synchronous="+strconv.Itoa(mode))
			if restoreErr != nil {
				// Do not return a connection with uncertain settings to the pool.
				_ = conn.Raw(func(any) error { return driver.ErrBadConn })
				err = errors.Join(err, restoreErr)
			}
		}()
		if _, err := conn.ExecContext(ctx, "PRAGMA synchronous=FULL"); err != nil {
			return err
		}
	}
	_, err = conn.ExecContext(ctx, setMetaSQL, k, v)
	return err
}
