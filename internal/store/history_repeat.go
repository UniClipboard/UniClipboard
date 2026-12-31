package store

import (
	"context"
	"database/sql"
	"errors"
)

func migrateHistoryOccurrences(tx *sql.Tx) error {
	if err := ensureColumn(tx, "clip_items", "last_seen_ms", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := ensureColumn(tx, "clip_items", "content_key", "BLOB"); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE clip_items SET last_seen_ms=created_ms WHERE last_seen_ms=0;
INSERT OR IGNORE INTO clip_item_order(item_seq,order_ms) SELECT seq,created_ms FROM clip_items;
CREATE INDEX IF NOT EXISTS clip_items_seen ON clip_items(last_seen_ms);
CREATE INDEX IF NOT EXISTS clip_items_content ON clip_items(content_key, last_seen_ms, seq) WHERE content_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS clip_items_unkeyed ON clip_items(kind, total_bytes, seq) WHERE content_key IS NULL;`)
	return err
}

// HasUnkeyedHistory checks the partial index once at startup. Only records
// created before the occurrence migration can have a NULL content key.
func (s *Store) HasUnkeyedHistory() (bool, error) {
	var found bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM clip_items WHERE content_key IS NULL)`).Scan(&found)
	return found, err
}

// HistoryContentKey returns the private snapshot identity for a held record.
// Ordinary history listing and metadata reads never need it.
func (s *Store) HistoryContentKey(ctx context.Context, seq int64) ([]byte, error) {
	var key []byte
	err := s.db.QueryRowContext(ctx, "SELECT content_key FROM clip_items WHERE seq=?", seq).Scan(&key)
	return key, err
}

const matchColumns = `SELECT seq, id, last_seen_ms, expires_ms, origin_kind, source_application, content_key, device_id, plugin_id FROM clip_items `

func (s *Store) MatchHistory(key []byte, now, beforeTime, beforeSeq int64, withInline bool) (HistoryItem, error) {
	const live = ` AND (expires_ms=0 OR expires_ms>?) AND (last_seen_ms,seq)<(?,?)
ORDER BY last_seen_ms DESC,seq DESC LIMIT 1`
	return s.readMatch(s.db.QueryRow(matchColumns+"WHERE content_key=?"+live, key, now, beforeTime, beforeSeq), withInline)
}

// MatchEcho resolves only the original receipt's immutable row. Deleting and
// re-copying the same rich text cannot redirect an older observation.
func (s *Store) MatchEcho(id string, now int64, withInline bool) (HistoryItem, error) {
	return s.readMatch(s.db.QueryRow(matchColumns+"WHERE id=? AND (expires_ms=0 OR expires_ms>?)", id, now), withInline)
}

func (s *Store) readMatch(row *sql.Row, withInline bool) (HistoryItem, error) {
	var it HistoryItem
	err := row.Scan(&it.Seq, &it.ID, &it.LastSeenMs, &it.ExpiresMs, &it.OriginKind, &it.SourceApplication, &it.ContentKey, &it.DeviceID, &it.PluginID)
	if errors.Is(err, sql.ErrNoRows) {
		return HistoryItem{}, nil
	}
	if err != nil {
		return HistoryItem{}, err
	}
	err = fillPartsAndTags(s.db, &it, withInline)
	return it, err
}

// UnkeyedHistory limits lazy upgrades to snapshots with a plausible size.
// Reading one at a time bounds memory even on a large pre-upgrade database.
func (s *Store) UnkeyedHistory(ctx context.Context, kind string, size, before, now int64) (HistoryItem, error) {
	it, err := scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM clip_items
WHERE content_key IS NULL AND kind=? AND total_bytes=? AND seq<?
AND origin_kind IN ('local_system','remote_device','external','explicit')
AND (expires_ms=0 OR expires_ms>?) ORDER BY seq DESC LIMIT 1`, kind, size, before, now))
	if errors.Is(err, sql.ErrNoRows) {
		return HistoryItem{}, nil
	}
	if err != nil {
		return HistoryItem{}, err
	}
	err = fillPartsAndTags(s.db, &it, true)
	return it, err
}

// The private index has no effect on item or collection revisions. Payloads
// are immutable and sequence numbers cannot be reused after deletion.
func (s *Store) IndexHistoryContent(ctx context.Context, seq int64, key []byte) error {
	_, err := s.db.ExecContext(ctx, `UPDATE clip_items SET content_key=COALESCE(?,X'') WHERE seq=? AND content_key IS NULL`, key, seq)
	return err
}

func refreshHistory(tx *sql.Tx, it HistoryItem) error {
	// Keep the first creation, explicit use, labels, annotations, parts and
	// search postings. A repeat cannot lengthen an expiry or lift a sync ban.
	result, err := tx.Exec(`UPDATE clip_items SET
revision=revision+1, origin_kind=?, device_id=?, plugin_id=?, source_application=?,
last_seen_ms=MAX(last_seen_ms,?), updated_ms=MAX(updated_ms,?),
sync_allowed=sync_allowed AND ?,
expires_ms=CASE WHEN expires_ms=0 THEN ? WHEN ?=0 THEN expires_ms ELSE MIN(expires_ms,?) END
WHERE seq=? AND id=? AND content_key=? AND (expires_ms=0 OR expires_ms>?)`,
		it.OriginKind, it.DeviceID, it.PluginID, it.SourceApplication,
		it.LastSeenMs, it.LastSeenMs, !it.SyncBlocked, it.ExpiresMs, it.ExpiresMs, it.ExpiresMs,
		it.Seq, it.ID, it.ContentKey, it.LastSeenMs)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrNotFound
	}
	// An older seq cannot win a same-millisecond tie. Advance only the
	// private order key, leaving both public timestamps on the wall clock.
	_, err = tx.Exec(`UPDATE clip_item_order SET order_ms=MAX(?,
(SELECT MAX(order_ms) FROM clip_item_order)+1,
(SELECT MAX(last_used_ms) FROM clip_items)+1) WHERE item_seq=?`, it.LastSeenMs, it.Seq)
	return err
}
