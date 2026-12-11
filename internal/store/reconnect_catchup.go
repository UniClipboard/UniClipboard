package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
)

const reconnectCatchupSchema = `
CREATE INDEX IF NOT EXISTS sync_dedup_send_seq_view ON sync_dedup (source, send_seq, send_view) WHERE send_seq IS NOT NULL;
CREATE TABLE IF NOT EXISTS reconnect_candidate (
  singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
  item_seq INTEGER REFERENCES clip_items (seq) ON DELETE SET NULL,
  candidate_id TEXT NOT NULL,
  send_seq BLOB NOT NULL CHECK (length(send_seq) = 8)
);
CREATE TABLE IF NOT EXISTS reconnect_candidate_bindings (
  binding_id TEXT PRIMARY KEY REFERENCES device_bindings (id) ON DELETE CASCADE,
  auth_revision INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS reconnect_receive_sequence (
  source TEXT PRIMARY KEY REFERENCES devices (id) ON DELETE CASCADE,
  send_seq BLOB NOT NULL CHECK (length(send_seq) = 8)
) WITHOUT ROWID;`

func migrateReconnectCatchup(tx *sql.Tx) error {
	if err := ensureColumn(tx, "sync_dedup", "send_seq", "BLOB"); err != nil {
		return err
	}
	if err := ensureColumn(tx, "sync_dedup", "send_view", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	_, err := tx.Exec(reconnectCatchupSchema)
	return err
}

// CatchupCandidate identifies the latest committed eligible clipboard item.
// Sequence orders it against live sends from this device, irrespective of route.
type CatchupCandidate struct {
	HistoryID string
	ID        string
	Sequence  uint64
}

func putCatchupCandidate(tx *sql.Tx, itemSeq int64, c CatchupCandidate, instance string) error {
	seq := binary.BigEndian.AppendUint64(nil, c.Sequence)
	result, err := tx.Exec(`INSERT INTO reconnect_candidate(singleton, item_seq, candidate_id, send_seq) VALUES (1, ?, ?, ?)
ON CONFLICT(singleton) DO UPDATE SET item_seq=excluded.item_seq, candidate_id=excluded.candidate_id, send_seq=excluded.send_seq
WHERE reconnect_candidate.send_seq < excluded.send_seq`, itemSeq, c.ID, seq)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM reconnect_candidate_bindings`); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO reconnect_candidate_bindings(binding_id, auth_revision)
SELECT b.id, b.auth_revision FROM device_bindings b JOIN devices d ON d.id = b.device_id
WHERE b.instance_id = ? AND b.state = 'authorized' AND b.sync_enabled = 1
AND b.policy_text IN ('bidirectional', 'send_only') AND d.trust = 'trusted'`, instance)
	return err
}

// CatchupCandidate selects only a candidate whose original authorization still
// holds. The singleton retains its sequence even when its history is removed.
func (s *Store) CatchupCandidate(ctx context.Context, b Binding, nowMs int64) (CatchupCandidate, error) {
	var candidate CatchupCandidate
	var seq []byte
	err := s.db.QueryRowContext(ctx, `SELECT i.id, c.candidate_id, c.send_seq
FROM reconnect_candidate c JOIN clip_items i ON i.seq = c.item_seq
JOIN reconnect_candidate_bindings a ON a.binding_id = ? AND a.auth_revision = ?
JOIN device_bindings b ON b.id = a.binding_id AND b.auth_revision = a.auth_revision
JOIN devices d ON d.id = b.device_id
WHERE c.singleton = 1 AND i.sync_allowed = 1 AND (i.expires_ms = 0 OR i.expires_ms > ?)
AND b.state = 'authorized' AND b.sync_enabled = 1
AND b.policy_text IN ('bidirectional', 'send_only') AND d.trust = 'trusted'`, b.ID, b.AuthRevision, nowMs).
		Scan(&candidate.HistoryID, &candidate.ID, &seq)
	if errors.Is(err, sql.ErrNoRows) {
		return CatchupCandidate{}, nil
	}
	if err != nil {
		return CatchupCandidate{}, err
	}
	candidate.Sequence, err = decodeReceiveSequence(seq)
	return candidate, err
}

func decodeReceiveSequence(seq []byte) (uint64, error) {
	switch len(seq) {
	case 0:
		return 0, nil
	case 8:
		return binary.BigEndian.Uint64(seq), nil
	default:
		return 0, errors.New("invalid stored peer sequence")
	}
}

// PeerReceiveSequence includes the latest finalized receive and any newer
// durable receive whose publication was interrupted by process shutdown.
func (s *Store) PeerReceiveSequence(source string) (uint64, error) {
	var seq []byte
	if err := s.db.QueryRow(`SELECT MAX(send_seq) FROM (
SELECT send_seq FROM reconnect_receive_sequence WHERE source = ?
UNION ALL SELECT MAX(send_seq) AS send_seq FROM sync_dedup WHERE source = ? AND send_seq IS NOT NULL)`, source, source).Scan(&seq); err != nil {
		return 0, err
	}
	return decodeReceiveSequence(seq)
}

// PeerReceivedSequence looks up an exact logical delivery in the bounded
// receive ledger. A later, unrelated dispatch cannot hide an unseen receipt.
func (s *Store) PeerReceivedSequence(source string, seq uint64, view string) (bool, error) {
	var seen bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sync_dedup WHERE source = ? AND send_seq = ? AND send_view = ?)`,
		source, binary.BigEndian.AppendUint64(nil, seq), view).Scan(&seen)
	return seen, err
}

// ConfirmPeerReceiveSequence preserves a successful peer receive's high-water
// mark independently of the transfer deduplication history's age and limits.
func (s *Store) ConfirmPeerReceiveSequence(source string, seq uint64) error {
	if seq == 0 {
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO reconnect_receive_sequence(source, send_seq) VALUES (?, ?)
ON CONFLICT(source) DO UPDATE SET send_seq = excluded.send_seq WHERE reconnect_receive_sequence.send_seq < excluded.send_seq`,
		source, binary.BigEndian.AppendUint64(nil, seq))
	return err
}
