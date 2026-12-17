package store

import (
	"bytes"
	"database/sql"
	"errors"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
)

// LANInstance is reserved for Engine. The colon is outside the plugin ID grammar.
const LANInstance = "engine:lan"

var ErrPendingLimit = errors.New("store: too many pending devices")

// StageLANBinding records a proven peer and its pending LAN path together.
// Only pass expected=0 for a new peer in a user-opened pairing window.
// A verified key is not evidence of permission. Never redirect an existing
// binding or replace the durable context of an authorized peer.
func (s *Store) StageLANBinding(bindingID, id string, key []byte, expected int64, pendingLimit int) (Binding, error) {
	if identity.CheckID(id, key) != nil {
		return Binding{}, ErrIdentityConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Binding{}, err
	}
	defer func() { _ = tx.Rollback() }()
	d, err := scanDevice(tx.QueryRow(`SELECT `+deviceCols+` FROM devices WHERE id=?`, id))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if expected != 0 {
			return Binding{}, ErrDeviceConflict
		}
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM devices WHERE trust='pending'`).Scan(&n); err != nil {
			return Binding{}, err
		}
		if n >= pendingLimit {
			return Binding{}, ErrPendingLimit
		}
		now := time.Now().UnixMilli()
		if _, err = tx.Exec(`INSERT INTO devices(id,public_key,trust,revision,created_ms,updated_ms) VALUES(?,?,'pending',1,?,?)`, id, key, now, now); err != nil {
			return Binding{}, err
		}
	case err != nil:
		return Binding{}, err
	case !bytes.Equal(d.PublicKey, key):
		return Binding{}, ErrIdentityConflict
	case d.Trust == TrustRevoked || (expected != d.Revision && (expected != 0 || d.Trust != TrustPending || d.Revision != 1)):
		return Binding{}, ErrDeviceConflict
	}
	b, err := scanBinding(tx.QueryRow(`SELECT `+bindingCols+` FROM device_bindings WHERE device_id=? AND instance_id=?`, id, LANInstance))
	if errors.Is(err, sql.ErrNoRows) {
		b, err = insertBinding(tx, bindingID, id, LANInstance, []byte{}, time.Now().UnixMilli())
	}
	if err != nil {
		return Binding{}, err
	}
	if b.State != BindingPending {
		return Binding{}, ErrBindingConflict
	}
	return b, tx.Commit()
}
