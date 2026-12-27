package store

import (
	"bytes"
	"database/sql"
	"errors"
	"time"

	"github.com/uniclipboard/unic/engine/api"
)

// One row per trusted relationship. An empty review suppresses repeat
// prompts but is never evidence of consent. No network addresses are saved.
const inviteSchema = `
CREATE TABLE IF NOT EXISTS lan_cards(
 peer TEXT PRIMARY KEY, token TEXT NOT NULL, refused INTEGER NOT NULL DEFAULT 0
);
CREATE TRIGGER IF NOT EXISTS clear_lan_card AFTER DELETE ON device_bindings
WHEN OLD.instance_id='builtin.tailcat' OR (OLD.instance_id='engine:lan' AND OLD.state='authorized')
BEGIN DELETE FROM lan_cards WHERE peer=OLD.device_id AND (refused=0 OR OLD.instance_id='builtin.tailcat'); END;
CREATE TRIGGER IF NOT EXISTS reset_lan_card AFTER UPDATE OF state,auth_revision ON device_bindings
WHEN OLD.instance_id IN ('builtin.tailcat','engine:lan') AND (NEW.state<>OLD.state OR NEW.auth_revision<>OLD.auth_revision)
BEGIN DELETE FROM lan_cards WHERE peer=OLD.device_id AND refused=0; END;
CREATE TABLE IF NOT EXISTS lan_restore(
 peer TEXT PRIMARY KEY, attempt TEXT NOT NULL, binding TEXT NOT NULL, blocked INTEGER NOT NULL
);
CREATE TRIGGER IF NOT EXISTS forget_restore AFTER DELETE ON device_bindings
WHEN OLD.instance_id IN ('builtin.tailcat','engine:lan')
BEGIN DELETE FROM lan_restore WHERE peer=OLD.device_id; END;
CREATE TABLE IF NOT EXISTS lan_reviews(
 peer TEXT PRIMARY KEY, review TEXT NOT NULL DEFAULT '', secret BLOB,
 created INTEGER, device_rev INTEGER, binding TEXT, binding_rev INTEGER,
 source TEXT, source_rev INTEGER
);
CREATE TRIGGER IF NOT EXISTS suppress_removed_lan AFTER DELETE ON device_bindings
WHEN OLD.instance_id='engine:lan' AND OLD.state='authorized'
BEGIN INSERT OR REPLACE INTO lan_reviews(peer) VALUES(OLD.device_id); END;
CREATE TRIGGER IF NOT EXISTS invalidate_lan_review AFTER DELETE ON device_bindings
WHEN OLD.instance_id='builtin.tailcat' OR OLD.instance_id='engine:lan'
BEGIN UPDATE lan_reviews SET review='',secret=NULL WHERE source=OLD.id OR binding=OLD.id; END;
`
const ReviewTTL = 10 * time.Minute

// AutoLANState returns add, recover (sealed), answer (already committed), or
// an empty purpose. A storage error never makes a peer eligible.
func (s *Store) AutoLANState(peer string) (string, string) {
	var id string
	var created sql.NullInt64
	err := s.db.QueryRow(`SELECT review,created FROM lan_reviews WHERE peer=?`, peer).Scan(&id, &created)
	b, be := s.InstanceBinding(peer, LANInstance)
	if errors.Is(err, sql.ErrNoRows) && errors.Is(be, ErrBindingNotFound) {
		var eligible bool
		if s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM devices d JOIN device_bindings t ON t.device_id=d.id
 WHERE d.id=? AND d.trust='trusted' AND t.instance_id='builtin.tailcat' AND t.state='authorized' AND t.sync_enabled=1)`, peer).Scan(&eligible) == nil && eligible {
			return "add", ""
		}
		return "", ""
	}
	if err != nil || id == "" || be != nil {
		return "", ""
	}
	if age := time.Since(time.UnixMilli(created.Int64)); age < 0 || age >= ReviewTTL {
		_, _ = s.db.Exec(`UPDATE lan_reviews SET review='',secret=NULL WHERE peer=? AND review=?`, peer, id)
		return "", ""
	}
	if _, err := s.ReviewSecret(peer, id, false); err != nil {
		return "", ""
	}
	if b.State == BindingPending {
		return "recover", id
	}
	if b.State == BindingAuthorized && b.SyncEnabled {
		return "answer", id
	}
	return "", ""
}

func (s *Store) CancelSeal(peer, id string) error {
	_, err := s.db.Exec(`UPDATE lan_reviews SET review='',secret=NULL WHERE peer=? AND review=?`, peer, id)
	return err
}

// SaveLANReview records the first endpoint's seal BEFORE final, or
// atomically commits the second endpoint's receipt and grant AFTER final.
func (s *Store) SaveLANReview(peer Device, b, src Binding, id string, key [32]byte, commit bool, until time.Time) error {
	if id == "" || key == [32]byte{} || b.InstanceID != LANInstance || src.InstanceID != string(api.BackendTailcat) {
		return ErrBindingConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UnixMilli()
	current, err := loadLANSelection(tx, peer.ID, &b)
	if err != nil {
		return ErrBindingConflict
	}
	if current.State == BindingAuthorized {
		if !commit {
			return ErrBindingConflict
		}
		// Only the live retained-side review may replace an existing grant.
		res, e := tx.Exec(`UPDATE lan_restore SET blocked=0 WHERE peer=? AND binding=? AND attempt=? AND blocked=1 AND EXISTS(SELECT 1 FROM lan_cards c WHERE c.peer=lan_restore.peer AND c.refused=0)`, peer.ID, b.ID, id)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrBindingConflict
		}
		if _, e = tx.Exec(`UPDATE lan_reviews SET review='',secret=NULL WHERE peer=?`, peer.ID); e != nil {
			return e
		}
	} else if current.State != BindingPending {
		return ErrBindingConflict
	}
	if commit {
		if err := approveSelectedBinding(tx, peer, b, 1, 1, key, "", now); err != nil {
			return err
		}
		b.Revision++
	}
	res, err := tx.Exec(`UPDATE lan_reviews SET review=?,secret=?,created=?,device_rev=?,binding=?,binding_rev=?,source=?,source_rev=?
 WHERE peer=? AND review='' AND EXISTS (SELECT 1 FROM devices d JOIN device_bindings t ON t.device_id=d.id
 WHERE d.id=? AND d.trust='trusted' AND d.revision=? AND d.public_key=? AND t.id=? AND t.instance_id=? AND t.state='authorized' AND t.sync_enabled=1 AND t.auth_revision=?)`,
		id, key[:], now, peer.Revision, b.ID, b.Revision, src.ID, src.AuthRevision, peer.ID, peer.ID, peer.Revision, peer.PublicKey, src.ID, src.InstanceID, src.AuthRevision)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrDeviceConflict
	}
	if _, err = tx.Exec(`DELETE FROM lan_cards WHERE peer=?`, peer.ID); err != nil {
		return err
	}
	if !time.Now().Before(until) {
		return ErrBindingConflict
	}
	return tx.Commit()
}

// ReviewSecret checks both current authorizations and the original binding
// snapshot again in the transaction that promotes a seal.
func (s *Store) ReviewSecret(peer, id string, promote bool) ([32]byte, error) {
	var k [32]byte
	tx, err := s.db.Begin()
	if err != nil {
		return k, err
	}
	defer func() { _ = tx.Rollback() }()
	var raw []byte
	now := time.Now().UnixMilli()
	b, err := scanBinding(tx.QueryRow(`SELECT `+bindingCols+` FROM device_bindings WHERE device_id=? AND instance_id=?`, peer, LANInstance))
	if err != nil {
		return k, err
	}
	err = tx.QueryRow(`SELECT r.secret FROM lan_reviews r JOIN devices d ON r.peer=d.id JOIN device_bindings t ON t.id=r.source
 WHERE r.peer=? AND r.review=? AND r.review<>'' AND r.created<=? AND r.created>? AND r.binding=? AND r.binding_rev=?
 AND d.trust='trusted' AND d.revision=r.device_rev AND t.device_id=d.id AND t.auth_revision=r.source_rev AND t.state='authorized' AND t.sync_enabled=1`, peer, id, now, now-ReviewTTL.Milliseconds(), b.ID, b.Revision).Scan(&raw)
	if err != nil || len(raw) != 32 {
		return k, ErrBindingConflict
	}
	copy(k[:], raw)
	if b.State == BindingAuthorized {
		if promote || !b.SyncEnabled || !bytes.Equal(raw, b.RemoteContext) {
			return k, ErrBindingConflict
		}
	} else if b.State != BindingPending {
		return k, ErrBindingConflict
	} else if promote {
		if err := approveSelectedBinding(tx, Device{ID: peer}, b, 1, 1, k, "", now); err != nil {
			return k, err
		}
		if _, err = tx.Exec(`UPDATE lan_reviews SET review='',secret=NULL WHERE peer=?`, peer); err != nil {
			return k, err
		}
	}
	return k, tx.Commit()
}

// RequestLANRestore reserves an automatic attempt without voting. A deleted or replaced binding
// invalidates the attempt via forget_restore. No approval survives a new ID.
func (s *Store) RequestLANRestore(peer string, rev int64, attempt string) error {
	if attempt == "" || rev <= 0 {
		return ErrDeviceConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var ok bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM devices d JOIN device_bindings t ON d.id=t.device_id
 WHERE d.id=? AND d.revision=? AND d.trust='trusted' AND t.instance_id='builtin.tailcat' AND t.state='authorized' AND t.sync_enabled=1
 AND NOT EXISTS(SELECT 1 FROM device_bindings WHERE device_id=d.id AND instance_id='engine:lan' AND state<>'pending')
 AND NOT EXISTS(SELECT 1 FROM lan_cards WHERE peer=d.id AND refused=1)
 AND NOT EXISTS(SELECT 1 FROM lan_reviews WHERE peer=d.id AND review<>'' AND created>?))`, peer, rev, time.Now().Add(-ReviewTTL).UnixMilli()).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrDeviceConflict
	}
	// Unsealed pending rows left by a crash cannot stand in for a new vote.
	if _, err = tx.Exec(`DELETE FROM device_bindings WHERE device_id=? AND instance_id='engine:lan' AND state='pending'`, peer); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT OR REPLACE INTO lan_restore VALUES(?,?,'',0)`, peer, attempt); err != nil {
		return err
	}
	return tx.Commit()
}

// LANRearmID is a local CAS token. Exposing it never grants permission.
func (s *Store) LANRearmID(peer string) string {
	var id string
	if s.db.QueryRow(`SELECT token FROM lan_cards WHERE peer=? AND refused=1`, peer).Scan(&id) != nil {
		return ""
	}
	return id
}

func (s *Store) RearmLAN(peer string, rev int64, attempt string) error {
	r, err := s.db.Exec(`DELETE FROM lan_cards WHERE peer=? AND token=? AND refused=1 AND EXISTS
 (SELECT 1 FROM devices WHERE id=? AND revision=? AND trust='trusted')`, peer, attempt, peer, rev)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return ErrDeviceConflict
	}
	return nil
}

// StageLANRestore consumes the automatic attempt or updates the single card
// on the retained path. Do not touch its context, policy or current receipt.
func (s *Store) StageLANRestore(peer Device, attempt string, initiator bool, bindingID, cardToken string) (Binding, error) {
	if attempt == "" || cardToken == "" || peer.Trust != TrustTrusted {
		return Binding{}, ErrDeviceConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Binding{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var current bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM devices d JOIN device_bindings t ON d.id=t.device_id
 WHERE d.id=? AND d.revision=? AND d.public_key=? AND d.trust='trusted' AND t.instance_id='builtin.tailcat' AND t.state='authorized' AND t.sync_enabled=1)`, peer.ID, peer.Revision, peer.PublicKey).Scan(&current)
	if err != nil || !current {
		return Binding{}, ErrDeviceConflict
	}
	var b Binding
	var r sql.Result
	if initiator {
		r, err = tx.Exec(`DELETE FROM lan_restore WHERE peer=? AND attempt=? AND binding=''`, peer.ID, attempt)
	} else {
		b, err = scanBinding(tx.QueryRow(`SELECT `+bindingCols+` FROM device_bindings WHERE device_id=? AND instance_id=?`, peer.ID, LANInstance))
		if err != nil || b.State != BindingAuthorized || !b.SyncEnabled {
			return Binding{}, ErrBindingConflict
		}
		r, err = tx.Exec(`INSERT INTO lan_restore VALUES(?,?,?,1) ON CONFLICT(peer) DO UPDATE SET attempt=excluded.attempt,binding=excluded.binding,blocked=1
 WHERE attempt<>excluded.attempt`, peer.ID, attempt, b.ID)
	}
	if err != nil {
		return Binding{}, err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return Binding{}, ErrBindingConflict
	}
	if _, err = tx.Exec(`INSERT OR IGNORE INTO lan_reviews(peer) VALUES(?)`, peer.ID); err != nil {
		return Binding{}, err
	}
	if initiator {
		b, err = insertBinding(tx, bindingID, peer.ID, LANInstance, []byte{}, time.Now().UnixMilli())
		if err != nil {
			return Binding{}, err
		}
	}
	r, err = tx.Exec(`INSERT INTO lan_cards(peer,token) VALUES(?,?) ON CONFLICT(peer) DO UPDATE SET token=excluded.token WHERE refused=0`, peer.ID, cardToken)
	if err != nil {
		return Binding{}, err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return Binding{}, ErrDeviceConflict
	}
	return b, tx.Commit()
}

// RefuseLAN binds rejection to this exact displayed generation. Neither
// the remote peer nor a late UI callback can clear a newer local decision.
func (s *Store) RefuseLAN(peer string, rev int64, token string) error {
	r, err := s.db.Exec(`UPDATE lan_cards SET refused=1 WHERE peer=? AND token=? AND refused=0 AND EXISTS(SELECT 1 FROM devices WHERE id=? AND revision=? AND trust='trusted')`, peer, token, peer, rev)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return ErrDeviceConflict
	}
	return nil
}

func (s *Store) RemoteLANRefused(peer string) bool {
	r, err := s.db.Exec(`DELETE FROM lan_cards WHERE peer=? AND refused=0`, peer)
	if err != nil {
		return false
	}
	n, _ := r.RowsAffected()
	return n == 1
}

// RestoreStatus only discloses eligibility over the current Tailcat link.
// A pending seal takes priority over a new approval round.
func (s *Store) RestoreStatus(peer string) string {
	var status string
	err := s.db.QueryRow(`SELECT CASE
 WHEN EXISTS(SELECT 1 FROM lan_cards WHERE peer=?1 AND refused=1) THEN 'quiet'
 WHEN EXISTS(SELECT 1 FROM device_bindings WHERE device_id=?1 AND instance_id='engine:lan' AND state='authorized' AND sync_enabled=1) THEN 'retained'
 WHEN EXISTS(SELECT 1 FROM lan_reviews WHERE peer=?1 AND review='')
 AND NOT EXISTS(SELECT 1 FROM device_bindings WHERE device_id=?1 AND instance_id='engine:lan' AND state<>'pending') THEN 'scan'
 ELSE '' END`, peer).Scan(&status)
	if err != nil {
		return ""
	}
	return status
}
