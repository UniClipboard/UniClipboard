package store

import (
	"context"
	"database/sql"
	"errors"
)

// A missing reply cannot be distinguished from a lost commit by the
// sender. Keep the original identity until a definitive outcome, or until
// the owning history item is removed. There is no startup replay worker.
const lanFileSchema = `
CREATE TABLE IF NOT EXISTS lan_file_sends (
 history_id TEXT NOT NULL REFERENCES clip_items(id) ON DELETE CASCADE,
 peer TEXT NOT NULL,
 transfer TEXT NOT NULL,
 authority TEXT NOT NULL,
 manifest TEXT NOT NULL,
 PRIMARY KEY(history_id, peer)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS lan_file_receives (
 peer TEXT NOT NULL,
 transfer TEXT NOT NULL,
 authority TEXT NOT NULL,
 descriptor TEXT NOT NULL,
 started_ms INTEGER NOT NULL,
 resumable INTEGER NOT NULL,
 PRIMARY KEY(peer, transfer)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS lan_file_expiry ON lan_file_receives(started_ms);
`

type LANFileSend struct {
	Transfer, Authority, Manifest string
}

func (s *Store) PendingLANFile(ctx context.Context, history, peer string) (LANFileSend, error) {
	var r LANFileSend
	err := s.db.QueryRowContext(ctx, `SELECT transfer, authority, manifest FROM lan_file_sends WHERE history_id=? AND peer=?`, history, peer).Scan(&r.Transfer, &r.Authority, &r.Manifest)
	if errors.Is(err, sql.ErrNoRows) {
		return LANFileSend{}, nil
	}
	return r, err
}

// ReserveLANFile leaves any outstanding transfer available for an explicit retry.
func (s *Store) ReserveLANFile(ctx context.Context, history, peer string, r LANFileSend) (bool, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO lan_file_sends(history_id,peer,transfer,authority,manifest)
		VALUES(?,?,?,?,?) ON CONFLICT(history_id,peer) DO NOTHING`, history, peer, r.Transfer, r.Authority, r.Manifest)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// Only a fresh offer accepted by the receiver may replace a recovery entry.
// A late completion can only clear the transfer it belongs to.
func (s *Store) ReplaceLANFile(ctx context.Context, history, peer string, r LANFileSend) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO lan_file_sends(history_id,peer,transfer,authority,manifest)
		VALUES(?,?,?,?,?) ON CONFLICT(history_id,peer) DO UPDATE SET
		transfer=excluded.transfer,authority=excluded.authority,manifest=excluded.manifest`,
		history, peer, r.Transfer, r.Authority, r.Manifest)
	return err
}

func (s *Store) ForgetLANFile(history, peer, transfer string) error {
	_, err := s.db.Exec(`DELETE FROM lan_file_sends WHERE history_id=? AND peer=? AND transfer=?`, history, peer, transfer)
	return err
}

// StartLANReceive runs before acceptance. A subsequent body requires a
// fresh result query on the same stream, the original grant and matching
// offer metadata. Pruning an old record removes proof, never grants it.
func (s *Store) StartLANReceive(d Dedup, descriptor string, resume bool) (bool, error) {
	k := d.Key
	if resume {
		var match bool
		err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM lan_file_receives WHERE peer=? AND transfer=? AND authority=? AND descriptor=? AND resumable=1 AND started_ms>?)`,
			k.Source, k.Transfer, k.View, descriptor, d.NowMs-d.TTLMs).Scan(&match)
		return match, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM lan_file_receives WHERE started_ms<=?`, d.NowMs-d.TTLMs); err != nil {
		return false, err
	}
	added, err := lanRowChanged(tx.Exec(`INSERT INTO lan_file_receives(peer,transfer,authority,descriptor,started_ms,resumable) VALUES(?,?,?,?,?,1) ON CONFLICT(peer,transfer) DO NOTHING`,
		k.Source, k.Transfer, k.View, descriptor, d.NowMs))
	if err != nil || !added {
		return false, err
	}
	// A repeated offer at capacity must not evict its own publication fence.
	if d.Max > 0 {
		if _, err := tx.Exec(`DELETE FROM lan_file_receives WHERE (peer,transfer) IN (
			SELECT peer,transfer FROM lan_file_receives WHERE peer<>? OR transfer<>?
			ORDER BY started_ms DESC LIMIT -1 OFFSET ?)`, k.Source, k.Transfer, d.Max-1); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

func (s *Store) ResumableLANFile(d Dedup) bool {
	var yes bool
	k := d.Key
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM lan_file_receives WHERE peer=? AND transfer=? AND authority=? AND resumable=1 AND started_ms>?)`, k.Source, k.Transfer, k.View, d.NowMs-d.TTLMs).Scan(&yes)
	return err == nil && yes
}

// FenceLANFile must succeed before the very first exclusive rename. A
// crash after this point can only be resolved by a durable history receipt.
func (s *Store) FenceLANFile(k DedupKey) (bool, error) {
	return lanRowChanged(s.db.Exec(`UPDATE lan_file_receives SET resumable=0 WHERE peer=? AND transfer=? AND authority=? AND resumable=1`, k.Source, k.Transfer, k.View))
}

func lanRowChanged(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
