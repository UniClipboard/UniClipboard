package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// Low-level history persistence (0004 P2). This file knows rows, not rules:
// limits, eviction policy, IDs and blob files belong to the engine. Every
// visible change bumps the persisted history revision in the same transaction.

var (
	ErrNotFound = errors.New("store: no such history item")
	ErrConflict = errors.New("store: history item revision mismatch")
)

type schemaStep func(*sql.Tx) error

func execStep(ddl string) schemaStep {
	return func(tx *sql.Tx) error {
		_, err := tx.Exec(ddl)
		return err
	}
}

// versioned holds schema steps tracked by PRAGMA user_version. Append new steps
// rather than editing shipped ones in place so existing databases migrate cleanly.
var versioned = []schemaStep{
	execStep(`CREATE TABLE history_state (id INTEGER PRIMARY KEY CHECK (id = 1), revision INTEGER NOT NULL);
INSERT INTO history_state (id, revision) VALUES (1, 0);
-- seq is the private, never reused commit order (AUTOINCREMENT); id is public.
CREATE TABLE clip_items (
  seq         INTEGER PRIMARY KEY AUTOINCREMENT,
  id          TEXT NOT NULL UNIQUE,
  revision    INTEGER NOT NULL,
  kind        TEXT NOT NULL,
  origin_kind TEXT NOT NULL,
  device_id   TEXT NOT NULL DEFAULT '',
  plugin_id   TEXT NOT NULL DEFAULT '',
  source_application BLOB,
  created_ms  INTEGER NOT NULL,
  updated_ms  INTEGER NOT NULL,
  expires_ms  INTEGER NOT NULL DEFAULT 0,
  sync_allowed INTEGER NOT NULL DEFAULT 1,
  sync_state  TEXT NOT NULL DEFAULT 'not_requested',
  total_bytes INTEGER NOT NULL
);
CREATE INDEX clip_items_expires ON clip_items (expires_ms) WHERE expires_ms > 0;
CREATE INDEX clip_items_created ON clip_items (created_ms);
-- One row per part, in order. Small data is inline, the rest a blob name.
CREATE TABLE clip_item_parts (
  item_seq INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  ord      INTEGER NOT NULL,
  kind     TEXT NOT NULL,          -- 'rep' or 'file'
  mime     TEXT NOT NULL DEFAULT '',
  name     TEXT NOT NULL DEFAULT '', -- file name; files only
  size     INTEGER NOT NULL,
  inline   BLOB,
  blob     TEXT NOT NULL DEFAULT '',
  ref      TEXT NOT NULL DEFAULT '',      -- opaque host reference of a file kept in place; nothing is copied
  version  TEXT NOT NULL DEFAULT '',      -- size/version seen at commit
  PRIMARY KEY (item_seq, ord)
);
CREATE INDEX clip_item_parts_blob ON clip_item_parts (blob) WHERE blob <> '';
CREATE INDEX clip_item_parts_ref ON clip_item_parts (ref) WHERE ref <> '';
CREATE TABLE clip_tags (
  item_seq INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  tag      TEXT NOT NULL,
  PRIMARY KEY (item_seq, tag)
) WITHOUT ROWID;
CREATE INDEX clip_tags_tag ON clip_tags (tag);
CREATE TABLE clip_item_sync (
  item_seq   INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  backend_id TEXT NOT NULL,
  state      TEXT NOT NULL,
  disposition TEXT NOT NULL DEFAULT '',   -- the first commit decision
  error_code TEXT NOT NULL DEFAULT '',    -- a stable error class
  PRIMARY KEY (item_seq, backend_id)
) WITHOUT ROWID;
-- Received transfers already committed, so the same transfer arriving through
-- another backend is dropped. Bounded by age and count.
CREATE TABLE sync_dedup (
  source      TEXT NOT NULL,
  transfer_id TEXT NOT NULL,
  view_hash   TEXT NOT NULL,
  created_ms  INTEGER NOT NULL,
  PRIMARY KEY (source, transfer_id, view_hash)
) WITHOUT ROWID;
CREATE INDEX sync_dedup_created ON sync_dedup (created_ms);
` + "\n" + annotationSchema + "\n" + deviceSchema), // unified devices and their per-backend-instance bindings (docs/architecture/identity-and-trust.md)
	execStep(candidateSchema), // devices a peer vouched for (see docs/architecture/identity-and-trust.md)
	migrateEnricherAndBindingPolicy,
	execStep(relaySchema), // hybrid E2EE relay routes and per-peer delivery tokens (0036)
	migrateDeviceInfo,     // peer device_kind and device_os columns (0041)
	migrateDedupHistoryCommit,
	execStep(`CREATE TABLE IF NOT EXISTS clip_item_sync_targets (
  item_seq        INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  backend_id      TEXT NOT NULL,
  target_kind     TEXT NOT NULL,
  target_id       TEXT NOT NULL,
  state           TEXT NOT NULL,
  receipt_stage   TEXT NOT NULL DEFAULT '',
  transport_route TEXT NOT NULL DEFAULT '',
  error_code      TEXT NOT NULL DEFAULT '',
  updated_ms      INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (item_seq, backend_id, target_kind, target_id)
) WITHOUT ROWID;`),
	migrateEarlyV2Schema,
	func(tx *sql.Tx) error {
		return ensureColumn(tx, "sync_dedup", "relay_signature", "TEXT NOT NULL DEFAULT ''")
	},
	execStep(`CREATE TABLE IF NOT EXISTS device_relay_original_images_v2 (
  device_id TEXT PRIMARY KEY REFERENCES device_relay_routes (device_id) ON DELETE CASCADE
) WITHOUT ROWID;`), // v2 original-image capability on saved Relay routes (0054)
	execStep(relayOriginalImagesSchema), // repair profiles that ran step 4 before the capability table was added
	migrateRelayFleet,
	func(tx *sql.Tx) error {
		if err := ensureColumn(tx, "clip_items", "last_used_ms", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS clip_items_last_used ON clip_items (last_used_ms)`)
		return err
	},
	migrateReconnectCatchup,
	migratePeerSyncCompatibility,
	migrateHistoryOccurrences,
	execStep(`CREATE TABLE IF NOT EXISTS history_images (
 item_seq INTEGER PRIMARY KEY REFERENCES clip_items(seq) ON DELETE CASCADE,
 width INTEGER NOT NULL, height INTEGER NOT NULL, bytes INTEGER NOT NULL,
 first_ms INTEGER NOT NULL, source TEXT NOT NULL, group_id TEXT
);
CREATE INDEX IF NOT EXISTS history_image_match ON history_images(width,height,bytes,first_ms,item_seq);
CREATE INDEX IF NOT EXISTS history_image_members ON history_images(group_id,source) WHERE group_id IS NOT NULL;`),
}

func tableExists(tx *sql.Tx, table string) (bool, error) {
	var ok int
	err := tx.QueryRow(`SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func ensureColumn(tx *sql.Tx, table, column, definition string) error {
	rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var (
			cid, notNull, pk int
			name, ctype      string
			dflt             sql.NullString
		)
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		if name == column {
			found = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = tx.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + definition)
	return err
}

// migrateEnricherAndBindingPolicy upgrades v2 databases created before PR #2368
// (enricher annotations + isolated search doc columns) and PR #2367 (per-binding
// sync direction policies) idempotently to schema version 3.
func migrateEnricherAndBindingPolicy(tx *sql.Tx) error {
	if _, err := tx.Exec(annotationSchema); err != nil {
		return err
	}
	bindingCols := [][2]string{
		{"policy_text", "TEXT NOT NULL DEFAULT 'bidirectional'"},
		{"policy_images", "TEXT NOT NULL DEFAULT 'bidirectional'"},
		{"policy_files", "TEXT NOT NULL DEFAULT 'bidirectional'"},
		{"auth_revision", "INTEGER NOT NULL DEFAULT 1"},
	}
	for _, col := range bindingCols {
		if err := ensureColumn(tx, "device_bindings", col[0], col[1]); err != nil {
			return err
		}
	}
	hasSearchDocs, err := tableExists(tx, "history_search_docs")
	if err != nil {
		return err
	}
	if hasSearchDocs {
		searchCols := [][2]string{
			{"source", "TEXT NOT NULL DEFAULT 'base'"},
			{"doc_kind", "TEXT NOT NULL DEFAULT 'text'"},
		}
		for _, col := range searchCols {
			if err := ensureColumn(tx, "history_search_docs", col[0], col[1]); err != nil {
				return err
			}
		}
	}
	return nil
}

func migrateDeviceInfo(tx *sql.Tx) error {
	if err := ensureColumn(tx, "devices", "device_kind", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	return ensureColumn(tx, "devices", "device_os", "TEXT NOT NULL DEFAULT ''")
}

func migrateDedupHistoryCommit(tx *sql.Tx) error {
	return ensureColumn(tx, "sync_dedup", "history_committed", "INTEGER NOT NULL DEFAULT 0 CHECK (history_committed IN (0, 1))")
}

// migrateEarlyV2Schema idempotently adds columns, indexes, and tables that were
// edited into versioned[0] before v2.0.0 shipped (e.g. Nov 8–12 early v2
// databases whose user_version may already have been bumped to 7 by newer
// releases before failing in history_open).
func migrateEarlyV2Schema(tx *sql.Tx) error {
	for _, col := range [][3]string{
		{"clip_items", "source_application", "BLOB"},
		{"clip_items", "sync_allowed", "INTEGER NOT NULL DEFAULT 1"},
		{"clip_item_parts", "ref", "TEXT NOT NULL DEFAULT ''"},
		{"clip_item_parts", "version", "TEXT NOT NULL DEFAULT ''"},
		{"clip_item_sync", "disposition", "TEXT NOT NULL DEFAULT ''"},
		{"clip_item_sync", "error_code", "TEXT NOT NULL DEFAULT ''"},
		{"device_bindings", "endpoint", "BLOB NOT NULL DEFAULT x''"},
		{"device_bindings", "ticket", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := ensureColumn(tx, col[0], col[1], col[2]); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS clip_item_parts_ref ON clip_item_parts (ref) WHERE ref <> '';` + "\n" + channelsSchema); err != nil {
		return err
	}
	return nil
}

func migrate(db *sql.DB) error {
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		return err
	}
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(versioned) {
		return fmt.Errorf("store: database schema %d is newer than this version supports (%d)", v, len(versioned))
	}
	for ; v < len(versioned); v++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if err := versioned[v](tx); err != nil {
			_ = tx.Rollback()
			return err
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// HistoryPart is one stored part. Inline and Blob are exclusive; reads of
// metadata leave Inline nil.
type HistoryPart struct {
	Kind    string // "rep" or "file"
	MIME    string
	Name    string
	Size    int64
	Inline  []byte
	Blob    string
	Ref     string // opaque host reference of a file kept in place; no blob
	Version string // source version for files or original content digest for TIFF and JPEG
}

// BackendSync is what is remembered of one backend's part in a commit.
type BackendSync struct {
	State       string
	Disposition string
	ErrorCode   string
}

// TargetSync is what is remembered of one target device or channel in a commit.
type TargetSync struct {
	BackendID      string
	TargetKind     string
	TargetID       string
	State          string
	ReceiptStage   string
	TransportRoute string
	ErrorCode      string
	UpdatedMs      int64
}

// HistoryItem is a stored record. Seq is private commit order.
type HistoryItem struct {
	// Input to display grouping only. Never used for payload identity.
	ImageWidth, ImageHeight int
	ImageChannel            string
	ImageDecision           *ImageDecision // optional output for a single publication

	SearchDocs        []SearchDocument
	SearchReady       bool
	SearchBudget      int64
	SyncBlocked       bool
	Seq               int64
	OrderMs           int64
	ID                string
	Revision          uint64
	Kind              string
	OriginKind        string
	DeviceID          string
	PluginID          string
	SourceApplication []byte
	CreatedMs         int64
	LastSeenMs        int64
	ContentKey        []byte // Private identity of the processed snapshot, never projected.
	UpdatedMs         int64
	LastUsedMs        int64
	ExpiresMs         int64
	SyncState         string
	TotalBytes        int64
	Tags              []string // sorted by UTF-8 bytes
	Parts             []HistoryPart
	BackendStates     map[string]BackendSync
	SyncTargets       []TargetSync
	ImportSource      string // offline import only; not part of public metadata
	ImportRecord      string
	CatchupCandidate  CatchupCandidate // optional, written only as part of this item's commit
	CatchupInstance   string
}

// HistoryFilter: fields AND together; Kinds/OriginKinds match any of their
// values, Tags must all match. Zero values mean no constraint.
type HistoryFilter struct {
	Kinds       []string
	OriginKinds []string
	Tags        []string
	DeviceID    string
	FromMs      int64
	BeforeMs    int64
}

type HistoryQuery struct {
	Filter    HistoryFilter
	Upper     int64 // only seq <= Upper; 0 = current newest (fixed by the first page)
	After     int64 // only seq < After; 0 = from the top
	AfterTime int64 // stable chronological order paired with After
	Limit     int
	NowMs     int64 // rows with 0 < expires_ms <= NowMs are hidden; 0 disables
}

// HistoryRevision returns the persisted collection revision.
func (s *Store) HistoryRevision() (uint64, error) {
	return s.HistoryRevisionContext(context.Background())
}

func (s *Store) HistoryRevisionContext(ctx context.Context) (uint64, error) {
	var r uint64
	err := s.db.QueryRowContext(ctx, `SELECT revision FROM history_state WHERE id = 1`).Scan(&r)
	return r, err
}

func bump(tx *sql.Tx) (uint64, error) {
	var r uint64
	if err := tx.QueryRow(`UPDATE history_state SET revision = revision + 1 WHERE id = 1 RETURNING revision`).Scan(&r); err != nil {
		return 0, err
	}
	return r, nil
}

// InsertHistory stores a new item with revision 1 and returns its seq and the
// new history revision. Tags must already be validated and unique.
func (s *Store) InsertHistory(it HistoryItem) (seq int64, rev uint64, err error) {
	return s.InsertHistoryDedup(it, nil)
}

// InsertHistoryDedup stores a new item and, in the same transaction, the
// dedup record of the transfer it came from.
func (s *Store) InsertHistoryDedup(it HistoryItem, d *Dedup) (seq int64, rev uint64, err error) {
	seq, rev, _, err = s.CommitHistory(context.Background(), it, d, nil)
	return
}

// CommitHistory installs an item, its receive evidence and selected evictions atomically.
func (s *Store) CommitHistory(ctx context.Context, it HistoryItem, d *Dedup, evictions []int64) (seq int64, rev uint64, blobs []string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if it.Seq != 0 {
		seq = it.Seq
		err = refreshHistory(tx, it)
	} else {
		seq, err = insertHistory(tx, it)
	}
	if err != nil {
		return 0, 0, nil, err
	}
	if d != nil {
		if err := putDedup(tx, *d, true); err != nil {
			return 0, 0, nil, err
		}
	}
	if it.CatchupCandidate.Sequence != 0 {
		err = putCatchupCandidate(tx, seq, it.CatchupCandidate, it.CatchupInstance)
	} else if it.Seq != 0 {
		// Do not replay a previous local occurrence after its origin changes.
		_, err = tx.Exec(`UPDATE reconnect_candidate SET item_seq=NULL WHERE item_seq=?`, seq)
	}
	if err != nil {
		return 0, 0, nil, err
	}
	blobs, err = deleteSeqs(tx, evictions)
	if err == nil && it.ImageWidth > 0 && it.ImageHeight > 0 && it.TotalBytes > 0 {
		err = groupImage(tx, seq, &it)
	}
	if err != nil {
		return 0, 0, nil, err
	}
	if rev, err = bump(tx); err != nil {
		return 0, 0, nil, err
	}
	return seq, rev, blobs, tx.Commit()
}

func insertHistory(tx *sql.Tx, it HistoryItem) (seq int64, err error) {
	r, err := tx.Exec(`INSERT INTO clip_items (id, revision, kind, origin_kind, device_id, plugin_id, source_application,
created_ms, updated_ms, expires_ms, sync_state, total_bytes, sync_allowed, last_seen_ms, content_key) VALUES (?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, COALESCE(?,X''))`,
		it.ID, it.Kind, it.OriginKind, it.DeviceID, it.PluginID, it.SourceApplication,
		it.CreatedMs, max(it.CreatedMs, it.UpdatedMs), it.ExpiresMs, nonEmpty(it.SyncState, "not_requested"), it.TotalBytes, !it.SyncBlocked, it.CreatedMs, it.ContentKey)
	if err != nil {
		return 0, err
	}
	if seq, err = r.LastInsertId(); err != nil {
		return 0, err
	}
	orderMs := it.CreatedMs
	if it.ImportSource == "" {
		// Normal commits remain monotonic even when the wall clock goes back.
		var last int64
		if err := tx.QueryRow(`SELECT COALESCE(MAX(order_ms), 0) FROM clip_item_order`).Scan(&last); err != nil {
			return 0, err
		}
		orderMs = max(orderMs, last)
	}
	if _, err := tx.Exec(`INSERT INTO clip_item_order(item_seq,order_ms) VALUES(?,?)`, seq, orderMs); err != nil {
		return 0, err
	}
	for i, p := range it.Parts {
		if _, err := tx.Exec(`INSERT INTO clip_item_parts (item_seq, ord, kind, mime, name, size, inline, blob, ref, version) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			seq, i, p.Kind, p.MIME, p.Name, p.Size, p.Inline, p.Blob, p.Ref, p.Version); err != nil {
			return 0, err
		}
	}
	for _, t := range it.Tags {
		if _, err := tx.Exec(`INSERT INTO clip_tags (item_seq, tag) VALUES (?, ?)`, seq, t); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO history_labels(name) VALUES(?)`, t); err != nil {
			return 0, err
		}
	}
	if err := insertSearch(tx, seq, it.SearchDocs, it.SearchReady, it.SearchBudget); err != nil {
		return 0, err
	}

	for b, st := range it.BackendStates {
		if err := insertBackendSync(tx, seq, b, st); err != nil {
			return 0, err
		}
	}
	for _, t := range it.SyncTargets {
		if err := upsertTargetSync(tx, seq, t); err != nil {
			return 0, err
		}
	}
	if it.ImportSource != "" {
		return seq, recordHistoryImport(tx, it)
	}
	return seq, nil
}

func recordHistoryImport(tx *sql.Tx, it HistoryItem) error {
	if _, err := tx.Exec(`INSERT INTO history_imports(source,record_id,history_id) VALUES(?,?,?)`,
		it.ImportSource, it.ImportRecord, it.ID); err != nil {
		return err
	}
	// Persistent floors leave room for normal capture after a large import.
	_, err := tx.Exec(`INSERT INTO history_import_limits(id,max_items,max_bytes,max_stored_bytes)
SELECT 1,COUNT(*)+1000,COALESCE(SUM(total_bytes),0)+1073741824,COALESCE(SUM(total_bytes),0)+8589934592 FROM clip_items WHERE 1
ON CONFLICT(id) DO UPDATE SET max_items=MAX(max_items,excluded.max_items),
 max_bytes=MAX(max_bytes,excluded.max_bytes), max_stored_bytes=MAX(max_stored_bytes,excluded.max_stored_bytes)`)
	return err
}

func nonEmpty(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

const orderExpr = `COALESCE((SELECT order_ms FROM clip_item_order WHERE item_seq=clip_items.seq),created_ms)`
const recentUseOrderExpr = `CASE WHEN last_used_ms > 0 THEN MAX(last_used_ms,` + orderExpr + `) ELSE ` + orderExpr + ` END`
const itemCols = `seq, id, revision, kind, origin_kind, device_id, plugin_id, source_application, created_ms, last_seen_ms, updated_ms, last_used_ms, expires_ms, sync_state, total_bytes, ` + orderExpr + `, NOT sync_allowed`

// RecentUseOrderMs returns the effective timestamp used when ordering by recent use.
func (it HistoryItem) RecentUseOrderMs() int64 {
	if it.LastUsedMs > 0 {
		return max(it.LastUsedMs, it.OrderMs)
	}
	return it.OrderMs
}

type queryer interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

func scanItem(sc interface{ Scan(...any) error }) (HistoryItem, error) {
	var it HistoryItem
	err := sc.Scan(&it.Seq, &it.ID, &it.Revision, &it.Kind, &it.OriginKind, &it.DeviceID, &it.PluginID, &it.SourceApplication,
		&it.CreatedMs, &it.LastSeenMs, &it.UpdatedMs, &it.LastUsedMs, &it.ExpiresMs, &it.SyncState, &it.TotalBytes, &it.OrderMs, &it.SyncBlocked)
	return it, err
}

// History matching needs tags and parts without delivery summaries.
func fillPartsAndTags(q queryer, it *HistoryItem, withInline bool) error {
	rows, err := q.Query(`SELECT tag FROM clip_tags WHERE item_seq = ? ORDER BY CAST(tag AS BLOB)`, it.Seq)
	if err != nil {
		return err
	}
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			_ = rows.Close()
			return err
		}
		it.Tags = append(it.Tags, t)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	col := "NULL"
	if withInline {
		col = "inline"
	}
	rows, err = q.Query(`SELECT kind, mime, name, size, `+col+`, blob, ref, version FROM clip_item_parts WHERE item_seq = ? ORDER BY ord`, it.Seq)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p HistoryPart
		if err := rows.Scan(&p.Kind, &p.MIME, &p.Name, &p.Size, &p.Inline, &p.Blob, &p.Ref, &p.Version); err != nil {
			_ = rows.Close()
			return err
		}
		it.Parts = append(it.Parts, p)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	return nil
}

func fill(q queryer, it *HistoryItem, withInline bool) error {
	if err := fillPartsAndTags(q, it, withInline); err != nil {
		return err
	}
	rows, err := q.Query(`SELECT backend_id, state, disposition, error_code FROM clip_item_sync WHERE item_seq = ?`, it.Seq)
	if err != nil {
		return err
	}
	for rows.Next() {
		var b string
		var st BackendSync
		if err := rows.Scan(&b, &st.State, &st.Disposition, &st.ErrorCode); err != nil {
			_ = rows.Close()
			return err
		}
		if it.BackendStates == nil {
			it.BackendStates = map[string]BackendSync{}
		}
		it.BackendStates[b] = st
	}
	if err := rows.Close(); err != nil {
		return err
	}
	rows, err = q.Query(`SELECT backend_id, target_kind, target_id, state, receipt_stage, transport_route, error_code, updated_ms FROM clip_item_sync_targets WHERE item_seq = ? ORDER BY backend_id, target_kind, target_id`, it.Seq)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var t TargetSync
		if err := rows.Scan(&t.BackendID, &t.TargetKind, &t.TargetID, &t.State, &t.ReceiptStage, &t.TransportRoute, &t.ErrorCode, &t.UpdatedMs); err != nil {
			return err
		}
		it.SyncTargets = append(it.SyncTargets, t)
	}
	return rows.Err()
}

// GetHistory returns one item. Expired items (0 < expires <= nowMs) are not
// found when nowMs > 0. withInline loads inline part data.
func (s *Store) GetHistory(id string, nowMs int64, withInline bool) (HistoryItem, error) {
	it, err := scanItem(s.db.QueryRow(`SELECT `+itemCols+` FROM clip_items WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && nowMs > 0 && it.ExpiresMs > 0 && it.ExpiresMs <= nowMs) {
		return HistoryItem{}, ErrNotFound
	}
	if err != nil {
		return HistoryItem{}, err
	}
	return it, fill(s.db, &it, withInline)
}

// ListHistory returns one page, newest commit first, with the revision and the
// newest seq at read time, all from one read transaction.
func (s *Store) ListHistory(q HistoryQuery) (items []HistoryItem, rev uint64, newest int64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRow(`SELECT revision FROM history_state WHERE id = 1`).Scan(&rev); err != nil {
		return nil, 0, 0, err
	}
	if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM clip_items`).Scan(&newest); err != nil {
		return nil, 0, 0, err
	}
	if q.After > 0 && q.AfterTime == 0 {
		_ = tx.QueryRow(`SELECT `+orderExpr+` FROM clip_items WHERE seq=?`, q.After).Scan(&q.AfterTime)
	}
	where, args := historyPredicate(q)

	sqlText := `SELECT ` + itemCols + ` FROM clip_items`
	if len(where) > 0 {
		sqlText += ` WHERE ` + strings.Join(where, " AND ")
	}
	sqlText += ` ORDER BY ` + orderExpr + ` DESC, seq DESC LIMIT ?`
	args = append(args, q.Limit)
	rows, err := tx.Query(sqlText, args...)
	if err != nil {
		return nil, 0, 0, err
	}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			_ = rows.Close()
			return nil, 0, 0, err
		}
		items = append(items, it)
	}
	if err := rows.Close(); err != nil {
		return nil, 0, 0, err
	}
	for i := range items {
		if err := fill(tx, &items[i], false); err != nil {
			return nil, 0, 0, err
		}
	}
	return items, rev, newest, nil
}

func anys(vs []string) []any {
	out := make([]any, len(vs))
	for i, v := range vs {
		out[i] = v
	}
	return out
}

// TouchHistoryLastUsed records the most recent local apply timestamp for id and
// bumps the collection revision without modifying the item's metadata revision.
// It guarantees monotonic recent-use ordering even when multiple operations
// occur within the same millisecond or when the wall clock steps backward.
func (s *Store) TouchHistoryLastUsed(id string, usedMs int64) (bool, uint64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var seq, prev int64
	if err := tx.QueryRow(`SELECT seq, last_used_ms FROM clip_items WHERE id = ?`, id).Scan(&seq, &prev); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, 0, ErrNotFound
		}
		return false, 0, err
	}
	var maxOther int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(`+recentUseOrderExpr+`), 0) FROM clip_items WHERE seq <> ?`, seq).Scan(&maxOther); err != nil {
		return false, 0, err
	}
	nextUsed := usedMs
	if nextUsed <= maxOther {
		nextUsed = maxOther + 1
	}
	if nextUsed <= prev {
		nextUsed = prev + 1
	}
	if _, err := tx.Exec(`UPDATE clip_items SET last_used_ms = ? WHERE seq = ?`, nextUsed, seq); err != nil {
		return false, 0, err
	}
	rev, err := bump(tx)
	if err != nil {
		return false, 0, err
	}
	if err := tx.Commit(); err != nil {
		return false, 0, err
	}
	return true, rev, nil
}

// UpdateHistory replaces tags and/or sets the expiry (0 clears) when the
// revision matches. If nothing changes it is a no-op: no revision bump.
func (s *Store) UpdateHistory(id string, expected uint64, tags *[]string, expiresMs *int64, nowMs int64) (it HistoryItem, changed bool, rev uint64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return it, false, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	it, err = scanItem(tx.QueryRow(`SELECT `+itemCols+` FROM clip_items WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && it.ExpiresMs > 0 && it.ExpiresMs <= nowMs) {
		return it, false, 0, ErrNotFound
	}
	if err != nil {
		return it, false, 0, err
	}
	if it.Revision != expected {
		return it, false, 0, ErrConflict
	}
	if err := fill(tx, &it, false); err != nil {
		return it, false, 0, err
	}
	if tags != nil && !sameStrings(it.Tags, *tags) {
		if _, err := tx.Exec(`DELETE FROM clip_tags WHERE item_seq = ?`, it.Seq); err != nil {
			return it, false, 0, err
		}
		for _, t := range *tags {
			if _, err := tx.Exec(`INSERT INTO clip_tags (item_seq, tag) VALUES (?, ?)`, it.Seq, t); err != nil {
				return it, false, 0, err
			}
		}
		it.Tags, changed = append([]string(nil), *tags...), true
	}
	if expiresMs != nil && *expiresMs != it.ExpiresMs {
		it.ExpiresMs, changed = *expiresMs, true
	}
	if !changed {
		err = tx.QueryRow(`SELECT revision FROM history_state WHERE id = 1`).Scan(&rev)
		return it, false, rev, err
	}
	it.Revision++
	it.UpdatedMs = nowMs
	if _, err := tx.Exec(`UPDATE clip_items SET revision = ?, updated_ms = ?, expires_ms = ? WHERE seq = ?`,
		it.Revision, it.UpdatedMs, it.ExpiresMs, it.Seq); err != nil {
		return it, false, 0, err
	}
	if rev, err = bump(tx); err != nil {
		return it, false, 0, err
	}
	return it, true, rev, tx.Commit()
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// SetSyncState records the aggregate, per-backend, and per-target sync summary.
func (s *Store) SetSyncState(id, state string, backends map[string]BackendSync, targets []TargetSync, nowMs int64) (rev uint64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var seq int64
	if err := tx.QueryRow(`SELECT seq FROM clip_items WHERE id = ?`, id).Scan(&seq); errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	} else if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM clip_item_sync WHERE item_seq = ?`, seq); err != nil {
		return 0, err
	}
	for b, st := range backends {
		if err := insertBackendSync(tx, seq, b, st); err != nil {
			return 0, err
		}
	}
	for _, t := range targets {
		if err := upsertTargetSync(tx, seq, t); err != nil {
			return 0, err
		}
	}
	if _, err := tx.Exec(`UPDATE clip_items SET sync_state = ?, revision = revision + 1, updated_ms = ? WHERE seq = ?`, state, nowMs, seq); err != nil {
		return 0, err
	}
	if rev, err = bump(tx); err != nil {
		return 0, err
	}
	return rev, tx.Commit()
}

// DeleteHistory removes one item (expected 0 skips the revision check, for
// expiry and eviction) and returns the blobs it referenced.
func (s *Store) DeleteHistory(id string, expected uint64) (blobs []string, rev uint64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var seq int64
	var cur uint64
	if err := tx.QueryRow(`SELECT seq, revision FROM clip_items WHERE id = ?`, id).Scan(&seq, &cur); errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	} else if err != nil {
		return nil, 0, err
	}
	if expected != 0 && cur != expected {
		return nil, 0, ErrConflict
	}
	if blobs, err = deleteSeqs(tx, []int64{seq}); err != nil {
		return nil, 0, err
	}
	if rev, err = bump(tx); err != nil {
		return nil, 0, err
	}
	return blobs, rev, tx.Commit()
}

// ExpiredHistory deletes every item with 0 < expires <= nowMs. It returns the
// IDs removed and the blobs they referenced (which may still be shared).
func (s *Store) ExpiredHistory(nowMs int64) (ids, blobs []string, rev uint64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(`SELECT seq, id FROM clip_items WHERE expires_ms > 0 AND expires_ms <= ?`, nowMs)
	if err != nil {
		return nil, nil, 0, err
	}
	var seqs []int64
	for rows.Next() {
		var q int64
		var id string
		if err := rows.Scan(&q, &id); err != nil {
			_ = rows.Close()
			return nil, nil, 0, err
		}
		seqs, ids = append(seqs, q), append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, nil, 0, err
	}
	if len(seqs) == 0 {
		err = tx.QueryRow(`SELECT revision FROM history_state WHERE id = 1`).Scan(&rev)
		return nil, nil, rev, err
	}
	if blobs, err = deleteSeqs(tx, seqs); err != nil {
		return nil, nil, 0, err
	}
	if rev, err = bump(tx); err != nil {
		return nil, nil, 0, err
	}
	return ids, blobs, rev, tx.Commit()
}

func deleteSeqs(tx *sql.Tx, seqs []int64) (blobs []string, err error) {
	for _, q := range seqs {
		rows, err := tx.Query(`
SELECT blob FROM clip_item_parts WHERE item_seq = ? AND blob <> ''
UNION ALL
SELECT a.blob FROM history_annotation_assets a JOIN history_annotations h ON h.id = a.annotation_id WHERE h.item_seq = ? AND a.blob <> ''`, q, q)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var b string
			if err := rows.Scan(&b); err != nil {
				_ = rows.Close()
				return nil, err
			}
			blobs = append(blobs, b)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM clip_items WHERE seq = ?`, q); err != nil { // cascades
			return nil, err
		}
	}
	return blobs, nil
}

// HistoryTotals returns the item count and the bytes history itself stores
// (inline data, blobs, annotations and annotation assets). Files kept in place by reference cost nothing.
func (s *Store) HistoryTotals() (items int, bytes int64, err error) {
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM clip_items`).Scan(&items); err != nil {
		return
	}
	err = s.db.QueryRow(`SELECT (SELECT COALESCE(SUM(size),0) FROM clip_item_parts WHERE kind <> 'file' OR ref = '') + (SELECT COALESCE(SUM(length(source_application)),0) FROM clip_items) + (SELECT COALESCE(SUM(byte_size),0) FROM history_annotations) + (SELECT COALESCE(SUM(byte_size),0) FROM history_annotation_assets)`).Scan(&bytes)
	return
}

func cleanupSeqs(items []CleanupCandidate) []any {
	args := make([]any, len(items))
	for i, item := range items {
		args[i] = item.Seq
	}
	return args
}

// CacheReferences returns distinct item counts for unprotected cache files.
// Restrict the keys to this page, but count and check tags across all pages.
func (s *Store) CacheReferences(items []CleanupCandidate, excluded []string) (map[int64]map[string]int, error) {
	args := cleanupSeqs(items)
	protection := ""
	if len(excluded) > 0 {
		protection = ` HAVING NOT EXISTS (
 SELECT 1 FROM clip_item_parts x JOIN clip_tags t ON t.item_seq=x.item_seq
 WHERE x.ref=p.ref AND x.ref<>'' AND t.tag IN (` + placeholders(len(excluded)) + `))`
		for _, tag := range excluded {
			args = append(args, tag)
		}
	}
	rows, err := s.db.Query(`WITH page AS (
 SELECT DISTINCT item_seq,ref FROM clip_item_parts
 WHERE item_seq IN (`+placeholders(len(items))+`) AND ref GLOB 'cache:*'
), totals AS (
 SELECT p.ref,COUNT(DISTINCT p.item_seq) AS n FROM clip_item_parts p
 WHERE p.ref<>'' AND p.ref IN (SELECT ref FROM page)
 GROUP BY p.ref`+protection+`
)
SELECT page.item_seq,f.id,totals.n FROM page
JOIN totals ON totals.ref=page.ref
JOIN file_cache f ON f.id=substr(page.ref,7)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	refs := make(map[int64]map[string]int)
	for rows.Next() {
		var seq int64
		var id string
		var count int
		if err := rows.Scan(&seq, &id, &count); err != nil {
			return nil, err
		}
		if refs[seq] == nil {
			refs[seq] = make(map[string]int)
		}
		refs[seq][id] = count
	}
	return refs, rows.Err()
}

// HistoryBlobSizes groups part and annotation payloads by record for live hold checks.
func (s *Store) HistoryBlobSizes(items []CleanupCandidate) (map[int64]map[string]int64, error) {
	args := cleanupSeqs(items)
	marks := placeholders(len(items))
	rows, err := s.db.Query(`
SELECT item_seq,blob,size FROM clip_item_parts WHERE item_seq IN (`+marks+`) AND blob<>''
UNION ALL
SELECT h.item_seq,a.blob,a.byte_size FROM history_annotation_assets a
JOIN history_annotations h ON h.id=a.annotation_id WHERE h.item_seq IN (`+marks+`) AND a.blob<>''`, append(args, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	sizes := make(map[int64]map[string]int64)
	for rows.Next() {
		var seq, size int64
		var name string
		if err := rows.Scan(&seq, &name, &size); err != nil {
			return nil, err
		}
		if size > sizes[seq][name] {
			if sizes[seq] == nil {
				sizes[seq] = make(map[string]int64)
			}
			sizes[seq][name] = size
		}
	}
	return sizes, rows.Err()
}

// BlobInUse reports whether any item or annotation asset still references the blob.
func (s *Store) BlobInUse(name string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM clip_item_parts WHERE blob = ?) + (SELECT COUNT(*) FROM history_annotation_assets WHERE blob = ?)`, name, name).Scan(&n)
	return n > 0, err
}

// ReferencedBlobs lists every blob name referenced, for orphan cleanup.
func (s *Store) ReferencedBlobs() (map[string]bool, error) {
	rows, err := s.db.Query(`
SELECT DISTINCT blob FROM clip_item_parts WHERE blob <> ''
UNION
SELECT DISTINCT blob FROM history_annotation_assets WHERE blob <> ''`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		out[b] = true
	}
	return out, rows.Err()
}

func insertBackendSync(tx *sql.Tx, seq int64, backend string, st BackendSync) error {
	_, err := tx.Exec(`INSERT INTO clip_item_sync (item_seq, backend_id, state, disposition, error_code) VALUES (?, ?, ?, ?, ?)`,
		seq, backend, st.State, st.Disposition, st.ErrorCode)
	return err
}

func upsertTargetSync(tx *sql.Tx, seq int64, t TargetSync) error {
	_, err := tx.Exec(`INSERT INTO clip_item_sync_targets (item_seq, backend_id, target_kind, target_id, state, receipt_stage, transport_route, error_code, updated_ms)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(item_seq, backend_id, target_kind, target_id) DO UPDATE SET
  state = excluded.state,
  receipt_stage = excluded.receipt_stage,
  transport_route = excluded.transport_route,
  error_code = excluded.error_code,
  updated_ms = excluded.updated_ms`,
		seq, t.BackendID, t.TargetKind, t.TargetID, t.State, t.ReceiptStage, t.TransportRoute, t.ErrorCode, t.UpdatedMs)
	return err
}

// InterruptPending marks every sync still pending as interrupted. Called once
// at startup: nothing resumes or resends an unfinished transfer, so the
// summary must stop claiming it is in progress. It returns the IDs changed.
func (s *Store) InterruptPending(nowMs int64) (ids []string, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(`SELECT id FROM clip_items WHERE sync_state = 'pending'`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := tx.Exec(`UPDATE clip_item_sync SET state = 'interrupted' WHERE state = 'pending'`); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE clip_item_sync_targets SET state = 'interrupted', updated_ms = ? WHERE state IN ('queued', 'sending')`, nowMs); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE clip_items SET sync_state = 'interrupted', revision = revision + 1, updated_ms = ? WHERE sync_state = 'pending'`, nowMs); err != nil {
		return nil, err
	}
	if _, err := bump(tx); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}

// DedupKey names one received view of one transfer. Source must be the
// authenticated sender, never a value the peer merely claims.
type DedupKey struct{ Source, Transfer, View string }

// Dedup is a terminal receive record plus the bounds applied when it is written.
type Dedup struct {
	Key            DedupKey
	RelaySignature string // verified signed envelope, empty for other receipts
	SendSeq        uint64 // set only for a verified, sequenced built-in peer receipt
	SendView       string // authenticated payload view before route-specific decoration
	NowMs          int64
	TTLMs          int64
	Max            int
}

func putDedup(tx *sql.Tx, d Dedup, historyCommitted bool) error {
	var seq []byte
	if d.SendSeq != 0 {
		seq = binary.BigEndian.AppendUint64(nil, d.SendSeq)
		if err := confirmPeerReceiveSequence(tx, d.Key.Source, seq); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO sync_dedup (source, transfer_id, view_hash, created_ms, history_committed, relay_signature, send_seq, send_view) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(source, transfer_id, view_hash) DO UPDATE SET created_ms = excluded.created_ms, history_committed = excluded.history_committed, relay_signature = excluded.relay_signature, send_seq = excluded.send_seq, send_view = excluded.send_view
WHERE sync_dedup.created_ms <= ? OR (sync_dedup.history_committed = 0 AND excluded.history_committed = 1)`,
		d.Key.Source, d.Key.Transfer, d.Key.View, d.NowMs, historyCommitted, d.RelaySignature, seq, d.SendView, d.NowMs-d.TTLMs); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sync_dedup WHERE created_ms <= ?`, d.NowMs-d.TTLMs); err != nil {
		return err
	}
	// Under capacity pressure the oldest records go first.
	_, err := tx.Exec(`DELETE FROM sync_dedup WHERE (source, transfer_id, view_hash) IN (
SELECT source, transfer_id, view_hash FROM sync_dedup ORDER BY created_ms DESC, source, transfer_id, view_hash LIMIT -1 OFFSET ?)`, d.Max)
	return err
}

// PutDedup records a successful receive that left no history record.
func (s *Store) PutDedup(d Dedup) error {
	return s.CommitReceive(context.Background(), d)
}

// CommitReceive records a successful temporary receipt and its source sequence.
func (s *Store) CommitReceive(ctx context.Context, d Dedup) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := putDedup(tx, d, false); err != nil {
		return err
	}
	return tx.Commit()
}

// HasDedup reports whether a committed receive of this view is still remembered.
func (s *Store) HasDedup(k DedupKey, nowMs, ttlMs int64) (bool, error) {
	seen, _, err := s.LookupDedup(k, nowMs, ttlMs)
	return seen, err
}

// RelayReceipt is the terminal result of one authenticated Relay envelope.
type RelayReceipt int

const (
	RelayReceiptUnknown RelayReceipt = iota
	RelayReceiptConflict
	RelayReceiptDiscarded
	RelayReceiptTemporary
	RelayReceiptHistory
)

const relayDiscardViewPrefix = "relay-discard:"

// RelayDiscardKey identifies the explicit discard of one envelope.
func RelayDiscardKey(sender, transfer, signature string) DedupKey {
	return DedupKey{Source: sender, Transfer: transfer, View: relayDiscardViewPrefix + signature}
}

// LookupRelayReceipt binds the result to the exact signed envelope.
// Older dedup entries without a signature still deduplicate normal receives.
func (s *Store) LookupRelayReceipt(sender, transfer, signature string, nowMs, ttlMs int64) (RelayReceipt, error) {
	var receipt RelayReceipt
	err := s.db.QueryRow(`SELECT COALESCE(MAX(CASE
		WHEN relay_signature <> ? THEN ?
		WHEN view_hash = ? THEN ?
		WHEN history_committed = 1 THEN ?
		ELSE ? END), ?)
		FROM sync_dedup WHERE source = ? AND transfer_id = ? AND created_ms > ? AND relay_signature <> ''`,
		signature, RelayReceiptConflict, relayDiscardViewPrefix+signature, RelayReceiptDiscarded,
		RelayReceiptHistory, RelayReceiptTemporary, RelayReceiptUnknown, sender, transfer, nowMs-ttlMs).Scan(&receipt)
	return receipt, err
}

// LookupDedup distinguishes a known history commit from a temporary receive or
// a record written before history provenance was stored.
func (s *Store) LookupDedup(k DedupKey, nowMs, ttlMs int64) (seen, historyCommitted bool, err error) {
	err = s.db.QueryRow(`SELECT history_committed FROM sync_dedup WHERE source = ? AND transfer_id = ? AND view_hash = ? AND created_ms > ?`,
		k.Source, k.Transfer, k.View, nowMs-ttlMs).Scan(&historyCommitted)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return err == nil, historyCommitted, err
}

// DeleteDedup forgets a record (the receive it vouched for was rolled back).
func (s *Store) DeleteDedup(k DedupKey) error {
	_, err := s.db.Exec(deleteDedupSQL, k.Source, k.Transfer, k.View)
	return err
}

const deleteDedupSQL = `DELETE FROM sync_dedup WHERE source = ? AND transfer_id = ? AND view_hash = ?`

// CleanupCandidate is the order key and identity needed for eviction. Paging
// must not materialize clipboard data or source metadata.
type CleanupCandidate struct {
	OwnedBytes int64 // Only computed under storage pressure.
	ID         string
	Seq        int64
	OrderMs    int64
	LastSeenMs int64
	ExpiresMs  int64
}

// HistoryCleanupCandidates reads the next page while History serializes
// changes to the records and tags. The sequence disambiguates equal clocks.
func (s *Store) HistoryCleanupCandidates(excluded []string, keep int64, after CleanupCandidate, limit int, payloadOnly, withBytes bool) ([]CleanupCandidate, error) {
	where, args := cleanupWhere(excluded)
	if keep != 0 {
		where += " AND seq<>?"
		args = append(args, keep)
	}
	if after.Seq != 0 {
		where += " AND (last_seen_ms,order_ms,item_seq) > (?,?,?)"
		args = append(args, after.LastSeenMs, after.OrderMs, after.Seq)
	}
	if payloadOnly {
		where += ` AND (length(source_application)>0 OR EXISTS (
			SELECT 1 FROM clip_item_parts p WHERE p.item_seq=clip_items.seq
			AND (p.kind<>'file' OR p.ref='' OR p.ref LIKE 'cache:%')
		) OR EXISTS (SELECT 1 FROM history_annotations a WHERE a.item_seq=clip_items.seq))`
	}
	args = append(args, limit)
	owned := "0"
	if withBytes {
		owned = `COALESCE(length(source_application),0)
	+ (SELECT COALESCE(SUM(size),0) FROM clip_item_parts WHERE item_seq=clip_items.seq AND (kind <> 'file' OR ref=''))
	+ (SELECT COALESCE(SUM(byte_size),0) FROM history_annotations WHERE item_seq=clip_items.seq)
	+ (SELECT COALESCE(SUM(a.byte_size),0) FROM history_annotation_assets a JOIN history_annotations h ON h.id=a.annotation_id WHERE h.item_seq=clip_items.seq)`
	}
	rows, err := s.db.Query(`SELECT id,seq,order_ms,last_seen_ms,expires_ms,`+owned+` FROM clip_items JOIN clip_item_order ON seq=item_seq WHERE `+where+` ORDER BY last_seen_ms,order_ms,item_seq LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CleanupCandidate
	for rows.Next() {
		var it CleanupCandidate
		if err := rows.Scan(&it.ID, &it.Seq, &it.OrderMs, &it.LastSeenMs, &it.ExpiresMs, &it.OwnedBytes); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func cleanupWhere(excluded []string) (string, []any) {
	if len(excluded) == 0 {
		return "1=1", nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(excluded)), ",")
	args := make([]any, len(excluded))
	for i, t := range excluded {
		args[i] = t
	}
	return `NOT EXISTS (SELECT 1 FROM clip_tags t WHERE t.item_seq=clip_items.seq AND t.tag IN (` + marks + `))`, args
}

func (s *Store) CleanupHistoryCount(excluded []string) (int, error) {
	where, args := cleanupWhere(excluded)
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM clip_items WHERE `+where, args...).Scan(&n)
	return n, err
}

func (s *Store) CachedFileReferenced(id string) (bool, error) {
	return s.FileReferenced("cache:" + id)
}

func (s *Store) FileReferenced(ref string) (bool, error) {
	var used bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM clip_item_parts WHERE ref<>'' AND ref=?)`, ref).Scan(&used)
	return used, err
}

// ReferencedFiles reads only the indexed references, once per removal batch.
func (s *Store) ReferencedFiles(prefix string) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT DISTINCT ref FROM clip_item_parts WHERE ref<>'' AND ref GLOB ?`, prefix+"*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	refs := make(map[string]bool)
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return nil, err
		}
		refs[ref] = true
	}
	return refs, rows.Err()
}

// HasOtherDedupView reports recent reuse of a sender's transfer identity with
// a different immutable view. The caller serializes claims of the identity.
func (s *Store) HasOtherDedupView(k DedupKey, alternate string, nowMs, ttlMs int64) (bool, error) {
	var seen bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sync_dedup WHERE source=? AND transfer_id=? AND created_ms>? AND view_hash NOT IN (?,?))`,
		k.Source, k.Transfer, nowMs-ttlMs, k.View, alternate).Scan(&seen)
	return seen, err
}

// LookupOrdinaryReceiveDedup also blocks an unmarked replay of a hedged
// identity. Only an exact ordinary history commit permits an ordinary ACK.
func (s *Store) LookupOrdinaryReceiveDedup(k DedupKey, nowMs, ttlMs int64) (seen, historyCommitted, conflictingHedge bool, err error) {
	var status int
	err = s.db.QueryRow(`SELECT COALESCE(MAX(CASE WHEN view_hash=? THEN history_committed + 1 ELSE 0 END), -1)
		FROM sync_dedup WHERE source=? AND transfer_id=? AND created_ms>?
		AND (view_hash=? OR view_hash LIKE 'hedge:%' OR view_hash LIKE 'hedge-discard:%')`,
		k.View, k.Source, k.Transfer, nowMs-ttlMs, k.View).Scan(&status)
	return status >= 1, status == 2, status == 0, err
}
