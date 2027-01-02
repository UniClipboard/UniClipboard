package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity"
)

// LANInstance is reserved for Engine. The colon is outside the plugin ID grammar.
const LANInstance = api.LANInstance

var ErrPendingLimit = errors.New("store: too many pending devices")

// StageLANBinding records a proven peer and its pending LAN path together.
// Only pass expected=0 for a new peer in a user-opened pairing window.
// A verified key is not evidence of permission. Never redirect an existing
// binding or replace the durable context of an authorized peer.
func (s *Store) StageLANBinding(bindingID, id string, key []byte, expected int64, pendingLimit int) (Binding, error) {
	return s.stageLANBinding(bindingID, id, key, expected, pendingLimit, false)
}

// StageAutomaticLAN claims the single prompt in the same transaction as
// the pending binding. A crash cannot leave a pending path without a claim.
func (s *Store) StageAutomaticLAN(bindingID, id string, key []byte, expected int64) (Binding, error) {
	return s.stageLANBinding(bindingID, id, key, expected, 0, true)
}

func (s *Store) stageLANBinding(bindingID, id string, key []byte, expected int64, pendingLimit int, automatic bool) (Binding, error) {
	if automatic && expected == 0 {
		return Binding{}, ErrDeviceConflict
	}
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
	if automatic {
		if d.Trust != TrustTrusted || !errors.Is(err, sql.ErrNoRows) {
			return Binding{}, ErrBindingConflict
		}
		res, claimErr := tx.Exec(`INSERT INTO lan_reviews(peer) SELECT device_id FROM device_bindings
        WHERE device_id=? AND instance_id='builtin.tailcat' AND state='authorized' AND sync_enabled=1
        ON CONFLICT(peer) DO NOTHING`, id)
		if claimErr != nil {
			return Binding{}, claimErr
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return Binding{}, ErrBindingConflict
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		b, err = insertBinding(tx, bindingID, id, LANInstance, []byte{}, time.Now().UnixMilli())
	}
	if err != nil {
		return Binding{}, err
	}
	if b.State != BindingPending && (b.State != BindingAuthorized || d.Trust != TrustTrusted || !b.SyncEnabled) {
		return Binding{}, ErrBindingConflict
	}
	return b, tx.Commit()
}

// ApproveLANSelection validates every selected revision, including selections
// absent from the peer's vote. Only the intersection is written. Pairing is
// the transcript of this authorization, never an endpoint or a bearer token.
func (s *Store) ApproveLANSelection(peer Device, selected []Binding, common byte, pairing [32]byte, proposalID string) error {
	if common == 0 || common > 3 || pairing == [32]byte{} {
		return ErrBindingConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	d, err := scanDevice(tx.QueryRow(`SELECT `+deviceCols+` FROM devices WHERE id=?`, peer.ID))
	if err != nil {
		return err
	}
	if d.Revision != peer.Revision || d.Trust != peer.Trust || !bytes.Equal(d.PublicKey, peer.PublicKey) {
		return ErrDeviceConflict
	}
	now := time.Now().UnixMilli()
	if d.Trust == TrustRevoked && common&1 == 0 {
		return ErrDeviceConflict
	}
	var seen byte
	for _, b := range selected {
		bit := LANSelectionBit(b.InstanceID)
		if bit == 0 || seen&bit != 0 {
			return ErrBindingConflict
		}
		seen |= bit
		if err := approveSelectedBinding(tx, d, b, common, bit, pairing, proposalID, now); err != nil {
			return err
		}
	}
	if seen&common != common {
		return ErrBindingConflict
	}
	if d.Trust == TrustPending || d.Trust == TrustRevoked {
		if _, err := tx.Exec(`UPDATE devices SET trust='trusted', reported_name=?, revision=revision+1,updated_ms=? WHERE id=?`, peer.ReportedName, now, d.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func approveSelectedBinding(tx *sql.Tx, d Device, b Binding, common, bit byte, pairing [32]byte, proposalID string, now int64) error {
	proposed := proposalID != "" && b.ID == proposalID
	if proposed || (d.Trust == TrustRevoked && b.InstanceID == LANInstance) {
		if b.Revision != 1 || b.DeviceID != d.ID || (proposed && (bit != 2 || common&1 == 0)) {
			return ErrBindingConflict
		}
		if common&bit == 0 {
			return nil
		}
		if _, err := insertBinding(tx, b.ID, d.ID, b.InstanceID, []byte{}, now); err != nil {
			return err
		}
	}
	current, err := loadLANSelection(tx, d.ID, &b)
	if err != nil {
		return err
	}
	if common&bit == 0 {
		return nil
	}
	var remote, endpoint []byte
	if current.InstanceID == LANInstance {
		remote = pairing[:]
	} else if proposed {
		if len(b.Endpoint) == 0 {
			return ErrBindingConflict
		}
		endpoint = b.Endpoint
	}
	if _, err := tx.Exec(`UPDATE device_bindings SET state='authorized', remote_context=COALESCE(?, remote_context), endpoint=COALESCE(?, endpoint), auth_revision=auth_revision+1, revision=revision+1, updated_ms=? WHERE id=?`, remote, endpoint, now, b.ID); err != nil {
		return err
	}
	return nil
}

func loadLANSelection(tx *sql.Tx, deviceID string, selected *Binding) (Binding, error) {
	current, err := scanBinding(tx.QueryRow(`SELECT `+bindingCols+` FROM device_bindings WHERE id=?`, selected.ID))
	if err != nil {
		return Binding{}, err
	}
	if current.DeviceID != deviceID || current.InstanceID != selected.InstanceID || current.Revision != selected.Revision {
		return Binding{}, ErrBindingConflict
	}
	// Only an enabled LAN path may renew an existing authorization.
	if current.State == BindingPending || (current.InstanceID == LANInstance && current.State == BindingAuthorized && current.SyncEnabled) {
		return current, nil
	}
	return Binding{}, ErrBindingConflict
}

// LANSelectionBit includes only paths with a shared meaning on both peers.
// A local third-party instance ID cannot be compared across devices.
func LANSelectionBit(instance string) byte {
	switch instance {
	case LANInstance:
		return 1
	case string(api.BackendTailcat):
		return 2
	}
	return 0
}

// DiscardPendingLAN retires only the staged path. A failed first contact
// without other bindings must not consume a pending device slot forever.
func (s *Store) DiscardPendingLAN(bindingID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var device string
	err = tx.QueryRow(`DELETE FROM device_bindings WHERE id=? AND instance_id=? AND state='pending' RETURNING device_id`, bindingID, LANInstance).Scan(&device)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM devices WHERE id=? AND trust='pending' AND NOT EXISTS (SELECT 1 FROM device_bindings WHERE device_id=?)`, device, device); err != nil {
		return err
	}
	return tx.Commit()
}

// Check both generations in one SQLite snapshot without loading private keys.
const lanGrantQuery = `SELECT EXISTS(
 SELECT 1 FROM device_bindings b JOIN devices d ON d.id=b.device_id
 WHERE b.id=? AND b.device_id=? AND b.instance_id=?
 AND d.trust='trusted' AND b.state='authorized' AND b.sync_enabled=1
 AND b.auth_revision=? AND d.revision+b.auth_revision=?)`

func (s *Store) LANGrantCurrent(binding Binding, revision uint64) bool {
	var current bool
	err := s.db.QueryRow(lanGrantQuery, binding.ID, binding.DeviceID, LANInstance, binding.AuthRevision, revision).Scan(&current)
	return err == nil && current
}

// ProbeLANGrant includes the wait for the shared connection in the readiness budget.
func (s *Store) ProbeLANGrant(ctx context.Context, binding Binding, revision uint64) (bool, time.Duration) {
	start := time.Now()
	conn, err := s.db.Conn(ctx)
	wait := time.Since(start)
	if err != nil {
		return false, wait
	}
	defer func() { _ = conn.Close() }()
	var current bool
	err = conn.QueryRowContext(ctx, lanGrantQuery, binding.ID, binding.DeviceID, LANInstance, binding.AuthRevision, revision).Scan(&current)
	return err == nil && current, wait
}
