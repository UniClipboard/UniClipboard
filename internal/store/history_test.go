package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/sqldb"
)

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

func item(id string, created int64, tags ...string) HistoryItem {
	return HistoryItem{ID: id, Kind: "text", OriginKind: "local_system", CreatedMs: created, TotalBytes: 5, Tags: tags,
		Parts: []HistoryPart{{Kind: "rep", MIME: "text/plain", Size: 5, Inline: []byte("hello")}}}
}

func TestHistoryRoundTripAndPersistence(t *testing.T) {
	s, path := openTemp(t)
	it := item("a", 100, "x", "y")
	it.Parts = append(it.Parts, HistoryPart{Kind: "file", Name: "f.bin", Size: 9, Blob: "b1"})
	it.BackendStates = map[string]BackendSync{"builtin.tailcat": {State: "pending", Disposition: "queued"}}
	seq, rev, err := s.InsertHistory(it)
	if err != nil || seq == 0 || rev != 1 {
		t.Fatal(seq, rev, err)
	}
	got, err := s.GetHistory("a", 0, true)
	if err != nil || got.Revision != 1 || string(got.Parts[0].Inline) != "hello" || got.Parts[1].Blob != "b1" || len(got.Tags) != 2 || got.BackendStates["builtin.tailcat"].Disposition != "queued" {
		t.Fatalf("%+v %v", got, err)
	}
	if meta, _ := s.GetHistory("a", 0, false); meta.Parts[0].Inline != nil {
		t.Fatal("metadata read returned inline data")
	}
	_ = s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	if r, _ := s2.HistoryRevision(); r != 1 {
		t.Fatalf("revision %d after reopen", r)
	}
	if _, err := s2.GetHistory("a", 0, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.GetHistory("missing", 0, false); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestHistoryListKeysetFilterAndNoSeqReuse(t *testing.T) {
	s, _ := openTemp(t)
	for i, id := range []string{"a", "b", "c", "d"} {
		it := item(id, 100) // same millisecond for all
		if i%2 == 0 {
			it.Tags = []string{"even"}
		}
		if _, _, err := s.InsertHistory(it); err != nil {
			t.Fatal(err)
		}
	}
	page, _, newest, err := s.ListHistory(HistoryQuery{Limit: 2})
	if err != nil || len(page) != 2 || page[0].ID != "d" || page[1].ID != "c" {
		t.Fatalf("%v %v", page, err)
	}
	if _, _, err := s.InsertHistory(item("e", 100)); err != nil { // after the pinned bound
		t.Fatal(err)
	}
	next, _, _, _ := s.ListHistory(HistoryQuery{Limit: 10, Upper: newest, After: page[1].Seq})
	if len(next) != 2 || next[0].ID != "b" || next[1].ID != "a" {
		t.Fatalf("%v", next)
	}
	even, _, _, _ := s.ListHistory(HistoryQuery{Limit: 10, Filter: HistoryFilter{Tags: []string{"even"}}})
	if len(even) != 2 || even[0].ID != "c" {
		t.Fatalf("%v", even)
	}
	e, _ := s.GetHistory("e", 0, false)
	if _, _, err := s.DeleteHistory("e", 0); err != nil {
		t.Fatal(err)
	}
	seq, _, _ := s.InsertHistory(item("f", 100))
	if seq <= e.Seq {
		t.Fatalf("seq reused: %d <= %d", seq, e.Seq)
	}
}

func TestHistoryUpdateDeleteExpiry(t *testing.T) {
	s, _ := openTemp(t)
	a := item("a", 100)
	a.Parts = []HistoryPart{{Kind: "file", Name: "n", Size: 5, Blob: "shared"}}
	b := item("b", 101)
	b.Parts = []HistoryPart{{Kind: "file", Name: "n", Size: 5, Blob: "shared"}}
	_, _, _ = s.InsertHistory(a)
	_, _, _ = s.InsertHistory(b)

	tags := []string{"t"}
	if _, _, _, err := s.UpdateHistory("a", 7, &tags, nil, 200); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	got, changed, rev, err := s.UpdateHistory("a", 1, &tags, nil, 200)
	if err != nil || !changed || got.Revision != 2 || rev != 3 {
		t.Fatal(got, changed, rev, err)
	}
	if _, changed, rev2, err := s.UpdateHistory("a", 2, &tags, nil, 300); err != nil || changed || rev2 != rev {
		t.Fatal("same values must be a silent no-op", changed, rev2, err)
	}
	exp := int64(500)
	if _, _, _, err := s.UpdateHistory("a", 2, nil, &exp, 300); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetHistory("a", 499, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetHistory("a", 500, false); !errors.Is(err, ErrNotFound) {
		t.Fatal("expired item still readable")
	}
	ids, blobs, _, err := s.ExpiredHistory(500)
	if err != nil || len(ids) != 1 || ids[0] != "a" || len(blobs) != 1 {
		t.Fatal(ids, blobs, err)
	}
	if in, _ := s.BlobInUse("shared"); !in {
		t.Fatal("shared blob is still referenced by b")
	}
	if _, _, err := s.DeleteHistory("b", 9); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, _, err := s.DeleteHistory("b", 1); err != nil {
		t.Fatal(err)
	}
	if in, _ := s.BlobInUse("shared"); in {
		t.Fatal("blob still referenced after both items are gone")
	}
	if n, by, _ := s.HistoryTotals(); n != 0 || by != 0 {
		t.Fatal(n, by)
	}
}

func TestSchemaVersionIsTrackedAndNewerRefused(t *testing.T) {
	s, path := openTemp(t)
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != len(versioned) {
		t.Fatal(v, err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if _, err := Open(path); err == nil {
		t.Fatal("a database from a newer version must be refused")
	}
}

func TestSyncSummaryAndRestartInterruption(t *testing.T) {
	s, path := openTemp(t)
	_, _, _ = s.InsertHistory(item("a", 100))
	_, _, _ = s.InsertHistory(item("b", 101))
	aTargets := []TargetSync{
		{BackendID: "x", TargetKind: "device", TargetID: "dev-1", State: "sending", ReceiptStage: "local_written", TransportRoute: "p2p", UpdatedMs: 200},
		{BackendID: "x", TargetKind: "device", TargetID: "dev-2", State: "sent", ReceiptStage: "remote_received", TransportRoute: "relay", UpdatedMs: 200},
	}
	bTargets := []TargetSync{
		{BackendID: "x", TargetKind: "device", TargetID: "dev-1", State: "sent", ReceiptStage: "remote_received", TransportRoute: "p2p", UpdatedMs: 200},
		{BackendID: "x", TargetKind: "device", TargetID: "dev-2", State: "failed", ErrorCode: "unavailable", UpdatedMs: 200},
	}
	if _, err := s.SetSyncState("a", "pending", map[string]BackendSync{"x": {State: "pending", Disposition: "queued"}, "y": {State: "failed", Disposition: "failed", ErrorCode: "unavailable"}}, aTargets, 200); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSyncState("b", "partial", map[string]BackendSync{"x": {State: "partial", Disposition: "queued"}}, bTargets, 200); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSyncState("nope", "sent", nil, nil, 200); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ids, err := s.InterruptPending(300)
	if err != nil || len(ids) != 1 || ids[0] != "a" {
		t.Fatal(ids, err)
	}
	a, _ := s.GetHistory("a", 0, false)
	if a.SyncState != "interrupted" || a.Revision != 3 || a.BackendStates["x"].State != "interrupted" || a.BackendStates["x"].Disposition != "queued" ||
		a.BackendStates["y"].State != "failed" || a.BackendStates["y"].ErrorCode != "unavailable" {
		t.Fatalf("%+v", a)
	}
	if len(a.SyncTargets) != 2 || a.SyncTargets[0].TargetID != "dev-1" || a.SyncTargets[0].State != "interrupted" ||
		a.SyncTargets[1].TargetID != "dev-2" || a.SyncTargets[1].State != "sent" || a.SyncTargets[1].ReceiptStage != "remote_received" {
		t.Fatalf("unexpected interrupted targets: %+v", a.SyncTargets)
	}
	b, _ := s.GetHistory("b", 0, false)
	if b.SyncState != "partial" || b.Revision != 2 || len(b.SyncTargets) != 2 || b.SyncTargets[0].ReceiptStage != "remote_received" || b.SyncTargets[1].ErrorCode != "unavailable" {
		t.Fatalf("a finished sync must be left alone: %+v", b)
	}
	// Upserting a retried target preserves previously persisted sibling targets.
	if _, err := s.SetSyncState("b", "sent", map[string]BackendSync{"x": {State: "sent", Disposition: "queued"}}, []TargetSync{
		{BackendID: "x", TargetKind: "device", TargetID: "dev-2", State: "sent", ReceiptStage: "remote_received", TransportRoute: "p2p", UpdatedMs: 350},
	}, 350); err != nil {
		t.Fatal(err)
	}
	b, _ = s.GetHistory("b", 0, false)
	if len(b.SyncTargets) != 2 || b.SyncTargets[0].TargetID != "dev-1" || b.SyncTargets[0].State != "sent" ||
		b.SyncTargets[1].TargetID != "dev-2" || b.SyncTargets[1].State != "sent" || b.SyncTargets[1].ReceiptStage != "remote_received" || b.SyncTargets[1].ErrorCode != "" {
		t.Fatalf("expected merged targets after retry: %+v", b.SyncTargets)
	}
	if ids, _ := s.InterruptPending(400); len(ids) != 0 {
		t.Fatal("second call changed things again")
	}
}

func TestDedupRecordsAreBoundedByAgeAndCount(t *testing.T) {
	s, _ := openTemp(t)
	k := func(n string) DedupKey { return DedupKey{Source: "dev", Transfer: n, View: "h"} }
	put := func(n string, now int64) {
		t.Helper()
		if err := s.PutDedup(Dedup{Key: k(n), NowMs: now, TTLMs: 1000, Max: 3}); err != nil {
			t.Fatal(err)
		}
	}
	has := func(n string, now int64) bool {
		ok, err := s.HasDedup(k(n), now, 1000)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	put("a", 100)
	put("a", 150) // writing again keeps the first record
	put("b", 200)
	put("c", 300)
	put("d", 400) // over capacity: the oldest goes
	if has("a", 400) || !has("b", 400) || !has("d", 400) {
		t.Fatal("capacity eviction wrong")
	}
	// A record older than the TTL no longer counts, even before it is pruned.
	if has("b", 1250) {
		t.Fatal("expired record still counted")
	}
	put("e", 5000) // pruning removes what has expired
	if n := count(t, s); n != 1 {
		t.Fatalf("%d records after pruning", n)
	}
	// Written in the same transaction as a history item.
	it := item("x", 1)
	if _, _, err := s.InsertHistoryDedup(it, &Dedup{Key: k("with-item"), NowMs: 5100, TTLMs: 1000, Max: 3}); err != nil {
		t.Fatal(err)
	}
	if !has("with-item", 5100) {
		t.Fatal("dedup record missing after commit")
	}
	if _, _, err := s.InsertHistoryDedup(it, &Dedup{Key: k("rolled-back"), NowMs: 5100, TTLMs: 1000, Max: 3}); err == nil {
		t.Fatal("duplicate item ID must fail")
	}
	if has("rolled-back", 5100) {
		t.Fatal("a failed insert left its dedup record")
	}
	if err := s.DeleteDedup(k("with-item")); err != nil || has("with-item", 5100) {
		t.Fatal("DeleteDedup")
	}
}

func count(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sync_dedup`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMigratePreEnricherAndPolicyV2Database(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-v2.db")
	rawDB, err := sql.Open(sqldb.Driver, "file:"+path+sqldb.WriteOptions)
	if err != nil {
		t.Fatal(err)
	}
	// Exact schema of a v2 database created before PR #2368 (enricher) and PR #2367 (binding policy).
	legacySQL := `
PRAGMA foreign_keys = ON;
CREATE TABLE history_state (id INTEGER PRIMARY KEY CHECK (id = 1), revision INTEGER NOT NULL);
INSERT INTO history_state (id, revision) VALUES (1, 1);
CREATE TABLE clip_items (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE, revision INTEGER NOT NULL,
  kind TEXT NOT NULL, origin_kind TEXT NOT NULL, device_id TEXT NOT NULL DEFAULT '',
  plugin_id TEXT NOT NULL DEFAULT '', source_application BLOB,
  created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL, expires_ms INTEGER NOT NULL DEFAULT 0,
  sync_allowed INTEGER NOT NULL DEFAULT 1, sync_state TEXT NOT NULL DEFAULT 'not_requested',
  total_bytes INTEGER NOT NULL
);
CREATE TABLE clip_item_parts (
  item_seq INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  ord INTEGER NOT NULL, kind TEXT NOT NULL, mime TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL, inline BLOB,
  blob TEXT NOT NULL DEFAULT '', ref TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (item_seq, ord)
);
CREATE TABLE clip_tags (
  item_seq INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  tag TEXT NOT NULL, PRIMARY KEY (item_seq, tag)
) WITHOUT ROWID;
CREATE TABLE clip_item_sync (
  item_seq INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  backend_id TEXT NOT NULL, state TEXT NOT NULL, disposition TEXT NOT NULL DEFAULT '',
  error_code TEXT NOT NULL DEFAULT '', PRIMARY KEY (item_seq, backend_id)
) WITHOUT ROWID;
CREATE TABLE sync_dedup (
  source TEXT NOT NULL, transfer_id TEXT NOT NULL, view_hash TEXT NOT NULL,
  created_ms INTEGER NOT NULL, PRIMARY KEY (source, transfer_id, view_hash)
) WITHOUT ROWID;
CREATE TABLE devices (
  id TEXT PRIMARY KEY, public_key BLOB NOT NULL UNIQUE, name TEXT NOT NULL DEFAULT '',
  reported_name TEXT NOT NULL DEFAULT '', trust TEXT NOT NULL, revision INTEGER NOT NULL,
  created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE device_bindings (
  id TEXT PRIMARY KEY, device_id TEXT NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
  instance_id TEXT NOT NULL, remote_context BLOB NOT NULL DEFAULT x'',
  state TEXT NOT NULL, sync_enabled INTEGER NOT NULL DEFAULT 1,
  revision INTEGER NOT NULL, created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL,
  last_active_ms INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT '',
  endpoint BLOB NOT NULL DEFAULT x'', ticket INTEGER NOT NULL DEFAULT 0,
  UNIQUE (device_id, instance_id)
) WITHOUT ROWID;
CREATE TABLE channels (
  id TEXT PRIMARY KEY, instance_id TEXT NOT NULL, remote_context BLOB NOT NULL,
  name TEXT NOT NULL DEFAULT '', reported_name TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1, auto_apply INTEGER NOT NULL DEFAULT 1,
  revision INTEGER NOT NULL, created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL,
  last_active_ms INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT '',
  UNIQUE (instance_id, remote_context)
) WITHOUT ROWID;
` + candidateSchema + `
CREATE TABLE history_search_totals(id INTEGER PRIMARY KEY CHECK(id=1),reserved INTEGER NOT NULL);
INSERT INTO history_search_totals VALUES(1,0);
CREATE TABLE history_search_state(item_seq INTEGER PRIMARY KEY REFERENCES clip_items(seq) ON DELETE CASCADE,ready INTEGER NOT NULL,reserved INTEGER NOT NULL);
CREATE TABLE history_search_docs(id INTEGER PRIMARY KEY,item_seq INTEGER NOT NULL REFERENCES clip_items(seq) ON DELETE CASCADE,body TEXT NOT NULL,folded TEXT NOT NULL,extension TEXT NOT NULL DEFAULT '');
CREATE INDEX history_search_item ON history_search_docs(item_seq);
CREATE INDEX history_search_extension ON history_search_docs(extension,item_seq);
CREATE VIRTUAL TABLE history_search_fts USING fts5(folded,content='history_search_docs',content_rowid='id',tokenize='trigram case_sensitive 1');
CREATE TRIGGER history_search_ai AFTER INSERT ON history_search_docs BEGIN INSERT INTO history_search_fts(rowid,folded) VALUES(new.id,new.folded); END;
CREATE TRIGGER history_search_ad AFTER DELETE ON history_search_docs BEGIN INSERT INTO history_search_fts(history_search_fts,rowid,folded) VALUES('delete',old.id,old.folded); END;
INSERT INTO clip_items(id,revision,kind,origin_kind,created_ms,updated_ms,total_bytes) VALUES('h1',1,'text','local_system',100,100,5);
INSERT INTO clip_item_parts(item_seq,ord,kind,mime,size,inline) VALUES(1,0,'rep','text/plain',5,CAST('hello' AS BLOB));
INSERT INTO history_search_state(item_seq,ready,reserved) VALUES(1,1,100);
INSERT INTO history_search_docs(item_seq,body,folded,extension) VALUES(1,'hello','hello','');
INSERT INTO devices(id,public_key,name,reported_name,trust,revision,created_ms,updated_ms) VALUES('dev1',X'0102','Mac','Mac','trusted',1,100,100);
INSERT INTO device_bindings(id,device_id,instance_id,state,sync_enabled,revision,created_ms,updated_ms) VALUES('bind1','dev1','builtin.tailcat','authorized',1,1,100,100);
PRAGMA user_version = 2;
`
	if _, err := rawDB.Exec(legacySQL); err != nil {
		_ = rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open legacy v2 db failed: %v", err)
	}
	defer func() { _ = s.Close() }()

	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != len(versioned) {
		t.Fatalf("user_version = %d, want %d (err=%v)", v, len(versioned), err)
	}
	if _, err := s.ReferencedBlobs(); err != nil {
		t.Fatalf("ReferencedBlobs after migration failed: %v", err)
	}
	b, err := s.InstanceBinding("dev1", "builtin.tailcat")
	if err != nil {
		t.Fatalf("InstanceBinding after migration failed: %v", err)
	}
	if b.Policy != (api.BindingSyncPolicy{}).Normalized() || b.AuthRevision != 1 {
		t.Fatalf("migrated binding policy/auth = %+v / %d", b.Policy, b.AuthRevision)
	}
	hits, _, _, _, err := s.SearchHistory(context.Background(), SearchRead{
		Filter: SearchFilter{Terms: []string{"hello"}},
		Limit:  10,
	})
	if err != nil || len(hits) != 1 || hits[0].Item.ID != "h1" {
		t.Fatalf("SearchHistory after migration = %+v, %v", hits, err)
	}

	// Re-running v2->v3 on a DB that already has the new columns/tables must also succeed (idempotent).
	if _, err := s.db.Exec(`PRAGMA user_version = 2`); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("idempotent re-migration failed: %v", err)
	}
	_ = s2.Close()
}

func TestOpenMigratesEarlyV2PreSourceApplicationDatabase(t *testing.T) {
	// Schema of an early v2 database created before sync_allowed (Nov 9),
	// clip_item_parts_ref (Nov 9), source_application (Nov 12), and channels (Nov 8).
	earlySQL := `
PRAGMA foreign_keys = ON;
CREATE TABLE history_state (id INTEGER PRIMARY KEY CHECK (id = 1), revision INTEGER NOT NULL);
INSERT INTO history_state (id, revision) VALUES (1, 1);
CREATE TABLE clip_items (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE, revision INTEGER NOT NULL,
  kind TEXT NOT NULL, origin_kind TEXT NOT NULL, device_id TEXT NOT NULL DEFAULT '',
  plugin_id TEXT NOT NULL DEFAULT '', source_app TEXT NOT NULL DEFAULT '',
  created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL, expires_ms INTEGER NOT NULL DEFAULT 0,
  sync_state TEXT NOT NULL DEFAULT 'not_requested', total_bytes INTEGER NOT NULL
);
CREATE INDEX clip_items_expires ON clip_items (expires_ms) WHERE expires_ms > 0;
CREATE INDEX clip_items_created ON clip_items (created_ms);
CREATE TABLE clip_item_parts (
  item_seq INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  ord INTEGER NOT NULL, kind TEXT NOT NULL, mime TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL, inline BLOB,
  blob TEXT NOT NULL DEFAULT '', ref TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (item_seq, ord)
);
CREATE INDEX clip_item_parts_blob ON clip_item_parts (blob) WHERE blob <> '';
CREATE TABLE clip_tags (
  item_seq INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  tag TEXT NOT NULL, PRIMARY KEY (item_seq, tag)
) WITHOUT ROWID;
CREATE INDEX clip_tags_tag ON clip_tags (tag);
CREATE TABLE clip_item_sync (
  item_seq INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  backend_id TEXT NOT NULL, state TEXT NOT NULL, disposition TEXT NOT NULL DEFAULT '',
  error_code TEXT NOT NULL DEFAULT '', PRIMARY KEY (item_seq, backend_id)
) WITHOUT ROWID;
CREATE TABLE sync_dedup (
  source TEXT NOT NULL, transfer_id TEXT NOT NULL, view_hash TEXT NOT NULL,
  created_ms INTEGER NOT NULL, PRIMARY KEY (source, transfer_id, view_hash)
) WITHOUT ROWID;
CREATE INDEX sync_dedup_created ON sync_dedup (created_ms);
CREATE TABLE devices (
  id TEXT PRIMARY KEY, public_key BLOB NOT NULL UNIQUE, name TEXT NOT NULL DEFAULT '',
  reported_name TEXT NOT NULL DEFAULT '', trust TEXT NOT NULL, revision INTEGER NOT NULL,
  created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE device_bindings (
  id TEXT PRIMARY KEY, device_id TEXT NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
  instance_id TEXT NOT NULL, remote_context BLOB NOT NULL DEFAULT x'',
  state TEXT NOT NULL, sync_enabled INTEGER NOT NULL DEFAULT 1,
  revision INTEGER NOT NULL, created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL,
  last_active_ms INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT '',
  UNIQUE (device_id, instance_id)
) WITHOUT ROWID;
INSERT INTO clip_items(id,revision,kind,origin_kind,source_app,created_ms,updated_ms,total_bytes) VALUES('h-early',1,'text','local_system','Safari',100,100,5);
INSERT INTO clip_item_parts(item_seq,ord,kind,mime,size,inline) VALUES(1,0,'rep','text/plain',5,CAST('hello' AS BLOB));
INSERT INTO devices(id,public_key,name,reported_name,trust,revision,created_ms,updated_ms) VALUES('dev1',X'0102','Mac','Mac','trusted',1,100,100);
INSERT INTO device_bindings(id,device_id,instance_id,state,sync_enabled,revision,created_ms,updated_ms) VALUES('bind1','dev1','builtin.tailcat','authorized',1,1,100,100);
`
	for _, tc := range []struct {
		name        string
		userVersion int
		extraSQL    string
	}{
		{name: "from_v1", userVersion: 1},
		{
			// Exact state left behind when v2.1.0-build.9 already ran migrations 2..7
			// on an early v2 database and then failed in history_open.
			name:        "already_bumped_to_v7",
			userVersion: 7,
			extraSQL: candidateSchema + "\n" + annotationSchema + "\n" + relaySchema + `
ALTER TABLE device_bindings ADD COLUMN policy_text TEXT NOT NULL DEFAULT 'bidirectional';
ALTER TABLE device_bindings ADD COLUMN policy_images TEXT NOT NULL DEFAULT 'bidirectional';
ALTER TABLE device_bindings ADD COLUMN policy_files TEXT NOT NULL DEFAULT 'bidirectional';
ALTER TABLE device_bindings ADD COLUMN auth_revision INTEGER NOT NULL DEFAULT 1;
ALTER TABLE devices ADD COLUMN device_kind TEXT NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN device_os TEXT NOT NULL DEFAULT '';
ALTER TABLE sync_dedup ADD COLUMN history_committed INTEGER NOT NULL DEFAULT 0 CHECK (history_committed IN (0, 1));
CREATE TABLE IF NOT EXISTS clip_item_sync_targets (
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
) WITHOUT ROWID;
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "early.db")
			rawDB, err := sql.Open(sqldb.Driver, "file:"+path+sqldb.WriteOptions)
			if err != nil {
				t.Fatal(err)
			}
			ddl := earlySQL + tc.extraSQL +
				fmt.Sprintf("\nPRAGMA user_version = %d;\n", tc.userVersion)
			if _, err := rawDB.Exec(ddl); err != nil {
				_ = rawDB.Close()
				t.Fatal(err)
			}
			if err := rawDB.Close(); err != nil {
				t.Fatal(err)
			}

			s, err := Open(path)
			if err != nil {
				t.Fatalf("Open early v2 db failed: %v", err)
			}
			defer func() { _ = s.Close() }()

			items, err := s.SearchUnready(0)
			if err != nil {
				t.Fatalf("SearchUnready after migration failed: %v", err)
			}
			if len(items) != 1 || items[0].ID != "h-early" || items[0].SyncBlocked {
				t.Fatalf("SearchUnready = %+v, want 1 unblocked item h-early", items)
			}
			if _, bytes, err := s.HistoryTotals(); err != nil || bytes != 5 {
				t.Fatalf("HistoryTotals = bytes %d, err %v", bytes, err)
			}
			if _, err := s.Channels(); err != nil {
				t.Fatalf("Channels after migration failed: %v", err)
			}
			if _, err := s.InstanceBinding("dev1", "builtin.tailcat"); err != nil {
				t.Fatalf("InstanceBinding after migration failed: %v", err)
			}
			// Verify new inserts work cleanly alongside the legacy source_app column.
			if _, _, err := s.InsertHistory(HistoryItem{
				ID: "h-new", Kind: "text", OriginKind: "local_system",
				CreatedMs: 200, UpdatedMs: 200, TotalBytes: 3,
				Parts: []HistoryPart{{Kind: "rep", MIME: "text/plain", Size: 3, Inline: []byte("abc")}},
			}); err != nil {
				t.Fatalf("InsertHistory after migration failed: %v", err)
			}
		})
	}
}
