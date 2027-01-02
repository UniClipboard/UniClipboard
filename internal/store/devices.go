package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uniclipboard/unic/engine/api"
)

// Device and binding errors.
var (
	ErrDeviceNotFound   = errors.New("store: no such device")
	ErrDeviceConflict   = errors.New("store: device revision mismatch")
	ErrIdentityConflict = errors.New("store: device id or key already registered with another key")
	ErrBindingNotFound  = errors.New("store: no such binding")
	ErrBindingConflict  = errors.New("store: binding revision mismatch")
	ErrChannelNotFound  = errors.New("store: no such channel")
	ErrChannelConflict  = errors.New("store: channel revision mismatch")
)

// Trust values of a device.
const (
	TrustPending = "pending" // known and verified, not yet trusted by the user
	TrustTrusted = "trusted"
	TrustRevoked = "revoked" // tombstone: keeps the key; coming back needs a new approval
)

// Binding states.
const (
	BindingPending    = "pending"
	BindingAuthorized = "authorized"
)

const deviceSchema = `CREATE TABLE devices (
  id            TEXT PRIMARY KEY,
  public_key    BLOB NOT NULL UNIQUE,
  name          TEXT NOT NULL DEFAULT '',   -- set by the user; never by discovery
  reported_name TEXT NOT NULL DEFAULT '',   -- what the device calls itself
  device_kind   TEXT NOT NULL DEFAULT '',   -- peer-reported category after approval (0041)
  device_os     TEXT NOT NULL DEFAULT '',   -- peer-reported OS after approval (0041)
  trust         TEXT NOT NULL,
  revision      INTEGER NOT NULL,
  created_ms    INTEGER NOT NULL,
  updated_ms    INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE device_bindings (
  id             TEXT PRIMARY KEY,
  device_id      TEXT NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
  instance_id    TEXT NOT NULL,
  remote_context BLOB NOT NULL DEFAULT x'',  -- repository/account/peer context the authorization was given for
  state          TEXT NOT NULL,
  sync_enabled   INTEGER NOT NULL DEFAULT 1,
  policy_text    TEXT NOT NULL DEFAULT 'bidirectional',
  policy_images  TEXT NOT NULL DEFAULT 'bidirectional',
  policy_files   TEXT NOT NULL DEFAULT 'bidirectional',
  auth_revision  INTEGER NOT NULL DEFAULT 1, -- incremented only on authorization/pause/context changes
  revision       INTEGER NOT NULL,
  created_ms     INTEGER NOT NULL,
  updated_ms     INTEGER NOT NULL,
  last_active_ms INTEGER NOT NULL DEFAULT 0,
  last_error     TEXT NOT NULL DEFAULT '',
  endpoint       BLOB NOT NULL DEFAULT x'',  -- how the backend reaches the device (a secret; routing only)
  ticket         INTEGER NOT NULL DEFAULT 0, -- the device proved it held a pairing ticket for this path
  UNIQUE (device_id, instance_id)
) WITHOUT ROWID;` + "\n" + channelsSchema

const channelsSchema = `CREATE TABLE IF NOT EXISTS channels (
  id             TEXT PRIMARY KEY,
  instance_id    TEXT NOT NULL,
  remote_context BLOB NOT NULL,              -- the group/account the channel was enabled for (a secret)
  name           TEXT NOT NULL DEFAULT '',   -- set by the user
  reported_name  TEXT NOT NULL DEFAULT '',   -- what the backend calls it
  enabled        INTEGER NOT NULL DEFAULT 1,
  auto_apply     INTEGER NOT NULL DEFAULT 1, -- received content is written to the clipboard
  revision       INTEGER NOT NULL,
  created_ms     INTEGER NOT NULL,
  updated_ms     INTEGER NOT NULL,
  last_active_ms INTEGER NOT NULL DEFAULT 0,
  last_error     TEXT NOT NULL DEFAULT '',
  UNIQUE (instance_id, remote_context)
) WITHOUT ROWID;`

// Device is a stable device record. It holds the latest accepted compatibility
// observation for this peer across all authorized bindings.
type Device struct {
	ID                        string
	PublicKey                 []byte
	Name                      string
	ReportedName              string
	DeviceKind                string
	DeviceOS                  string
	PeerSyncCompatVersion     uint32 // zero when the report had no version
	PeerSyncVersionObservedMS int64  // zero when no report was accepted
	Trust                     string
	Revision                  int64
	CreatedMs                 int64
	UpdatedMs                 int64
}

// Binding links a device to one local backend instance.
type Binding struct {
	LANCardID     string
	LANRearmID    string // Populated only by device list/detail snapshots.
	ID            string
	DeviceID      string
	InstanceID    string
	RemoteContext []byte
	State         string
	SyncEnabled   bool
	Policy        api.BindingSyncPolicy
	AuthRevision  int64
	Revision      int64
	CreatedMs     int64
	UpdatedMs     int64
	LastActiveMs  int64
	LastError     string
	// Endpoint is how the backend reaches the device (for tailcat its address,
	// a secret). It is routing data, not authorization: changing it does not
	// change the revision.
	Endpoint []byte
	// Ticket is true once the device proved it holds a pairing ticket for this
	// path. It explains where a request came from; it never grants trust.
	Ticket bool
}

func migratePeerSyncCompatibility(tx *sql.Tx) error {
	if err := ensureColumn(tx, "devices", "peer_sync_compat_version", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	return ensureColumn(tx, "devices", "peer_sync_version_observed_ms", "INTEGER NOT NULL DEFAULT 0")
}

const deviceCols = `id, public_key, name, reported_name, device_kind, device_os, peer_sync_compat_version, peer_sync_version_observed_ms, trust, revision, created_ms, updated_ms`

func scanDevice(r interface{ Scan(...any) error }) (Device, error) {
	var d Device
	err := r.Scan(&d.ID, &d.PublicKey, &d.Name, &d.ReportedName, &d.DeviceKind, &d.DeviceOS,
		&d.PeerSyncCompatVersion, &d.PeerSyncVersionObservedMS, &d.Trust, &d.Revision, &d.CreatedMs, &d.UpdatedMs)
	return d, err
}

// AddDevice registers a verified device as pending. A known device is returned
// unchanged, except that a revoked one goes back to pending (it needs a new
// approval) and its reported name is refreshed. The same id with another key,
// or the same key under another id, is ErrIdentityConflict and changes nothing.
func (s *Store) AddDevice(id string, publicKey []byte, reportedName string) (Device, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Device{}, err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UnixMilli()
	d, err := scanDevice(tx.QueryRow(`SELECT `+deviceCols+` FROM devices WHERE id = ?`, id))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		var other string
		if e := tx.QueryRow(`SELECT id FROM devices WHERE public_key = ?`, publicKey).Scan(&other); e == nil {
			return Device{}, ErrIdentityConflict
		}
		d = Device{ID: id, PublicKey: publicKey, ReportedName: reportedName, Trust: TrustPending, Revision: 1, CreatedMs: now, UpdatedMs: now}
		if _, err := tx.Exec(`INSERT INTO devices (id, public_key, reported_name, trust, revision, created_ms, updated_ms) VALUES (?,?,?,?,?,?,?)`,
			d.ID, d.PublicKey, d.ReportedName, d.Trust, d.Revision, d.CreatedMs, d.UpdatedMs); err != nil {
			return Device{}, err
		}
	case err != nil:
		return Device{}, err
	default:
		if !bytes.Equal(d.PublicKey, publicKey) {
			return Device{}, ErrIdentityConflict
		}
		if d.Trust == TrustRevoked || d.ReportedName != reportedName {
			if d.Trust == TrustRevoked {
				d.Trust = TrustPending
				d.DeviceKind, d.DeviceOS = "", ""
				d.PeerSyncCompatVersion, d.PeerSyncVersionObservedMS = 0, 0
			}
			d.ReportedName, d.Revision, d.UpdatedMs = reportedName, d.Revision+1, now
			if _, err := tx.Exec(`UPDATE devices SET trust=?, reported_name=?, device_kind=?, device_os=?,
				peer_sync_compat_version=?, peer_sync_version_observed_ms=?, revision=?, updated_ms=? WHERE id=?`,
				d.Trust, d.ReportedName, d.DeviceKind, d.DeviceOS, d.PeerSyncCompatVersion, d.PeerSyncVersionObservedMS,
				d.Revision, d.UpdatedMs, d.ID); err != nil {
				return Device{}, err
			}
		}
	}
	return d, tx.Commit()
}

func (s *Store) Device(id string) (Device, error) {
	return s.DeviceContext(context.Background(), id)
}

func (s *Store) DeviceContext(ctx context.Context, id string) (Device, error) {
	d, err := scanDevice(s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrDeviceNotFound
	}
	return d, err
}

// RevokedDevices lists the tombstones, by creation order.
func (s *Store) RevokedDevices() ([]Device, error) {
	rows, err := s.db.Query(`SELECT ` + deviceCols + ` FROM devices WHERE trust = 'revoked' ORDER BY created_ms, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Devices lists every device except revoked tombstones, by creation order.
func (s *Store) Devices() ([]Device, error) {
	return listDevices(context.Background(), s.db)
}

func listDevices(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) ([]Device, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE trust <> 'revoked' ORDER BY created_ms, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DevicesWithBindings reads the visible devices and their ordered bindings
// from one SQLite snapshot. listDevices closes the first cursor before reuse.
func (s *Store) DevicesWithBindings() ([]Device, map[string][]Binding, error) {
	return s.DevicesWithBindingsContext(context.Background())
}

func (s *Store) DevicesWithBindingsContext(ctx context.Context) ([]Device, map[string][]Binding, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	ds, err := listDevices(ctx, tx)
	if err != nil || len(ds) == 0 {
		return ds, nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+displayBindingCols+` FROM device_bindings
 WHERE device_id IN (SELECT id FROM devices WHERE trust <> 'revoked')
 ORDER BY device_id, created_ms, id`)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	byDevice := make(map[string][]Binding, len(ds))
	for rows.Next() {
		b, err := readBinding(rows, true)
		if err != nil {
			return nil, nil, err
		}
		byDevice[b.DeviceID] = append(byDevice[b.DeviceID], b)
	}
	return ds, byDevice, rows.Err()
}

func (s *Store) bumpDevice(id string, expected int64, set string, args ...any) (Device, error) {
	now := time.Now().UnixMilli()
	if set != "" {
		set += ", "
	}
	res, err := s.db.Exec(`UPDATE devices SET `+set+`revision = revision + 1, updated_ms = ? WHERE id = ? AND revision = ?`,
		append(args, now, id, expected)...)
	if err != nil {
		return Device{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Device(id); err != nil {
			return Device{}, err
		}
		return Device{}, ErrDeviceConflict
	}
	return s.Device(id)
}

// AdvanceDeviceRevision invalidates live sessions without changing any grants.
func (s *Store) AdvanceDeviceRevision(id string, expected int64) (Device, error) {
	return s.bumpDevice(id, expected, "")
}

// SetDeviceName sets the user's name for a device ("" clears it), by CAS.
func (s *Store) SetDeviceName(id string, expected int64, name string) (Device, error) {
	return s.bumpDevice(id, expected, `name = ?`, name)
}

// TrustDevice marks a pending device trusted, by CAS. A revoked device cannot
// be trusted; it must first come back as pending through AddDevice.
func (s *Store) TrustDevice(id string, expected int64) (Device, error) {
	d, err := s.Device(id)
	if err != nil {
		return Device{}, err
	}
	if d.Trust == TrustRevoked {
		return Device{}, ErrDeviceNotFound
	}
	return s.bumpDevice(id, expected, `trust = 'trusted'`)
}

// ApproveDevice trusts the device and authorizes exactly the pending paths the
// user reviewed. Any changed, added or removed pending path aborts the transaction.
func (s *Store) ApproveDevice(id string, expected int64, bindings map[string]int64) error {
	return s.ApprovePairing(id, expected, bindings, "", nil, false)
}

// ApprovePairing adds a LAN grant only in the first approval transaction
// for a single built-in peer path. Never replace a previous policy or grant.
func (s *Store) ApprovePairing(id string, expected int64, bindings map[string]int64, lanID string, grant []byte, lanOnly bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	d, err := scanDevice(tx.QueryRow(`SELECT `+deviceCols+` FROM devices WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) || d.Trust == TrustRevoked {
		return ErrDeviceNotFound
	}
	if err != nil {
		return err
	}
	if d.Revision != expected {
		return ErrDeviceConflict
	}
	rows, err := tx.Query(`SELECT id, revision, instance_id FROM device_bindings WHERE device_id=? AND state='pending'`, id)
	if err != nil {
		return err
	}
	count := 0
	for rows.Next() {
		var bid, instance string
		var rev int64
		if err := rows.Scan(&bid, &rev, &instance); err != nil {
			_ = rows.Close()
			return err
		}
		if instance == LANInstance || bindings[bid] != rev || (lanID != "" && instance != string(api.BackendTailcat)) {
			_ = rows.Close()
			return ErrBindingConflict
		}
		count++
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	if count != len(bindings) || count == 0 {
		return ErrBindingConflict
	}
	now := time.Now().UnixMilli()
	if lanID != "" {
		if count != 1 || d.Trust != TrustPending || len(grant) != 32 {
			return ErrBindingConflict
		}
		if _, err = insertBinding(tx, lanID, id, LANInstance, grant, now); err != nil {
			return err
		}
		if lanOnly {
			if _, err = tx.Exec(`UPDATE device_bindings SET sync_enabled=0 WHERE device_id=? AND instance_id=? AND state='pending'`, id, string(api.BackendTailcat)); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`UPDATE devices SET trust='trusted', revision=revision+1, updated_ms=? WHERE id=?`, now, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE device_bindings SET state='authorized', auth_revision=auth_revision+1, revision=revision+1, updated_ms=? WHERE device_id=? AND state='pending'`, now, id); err != nil {
		return err
	}
	return tx.Commit()
}

// RevokeDevice drops trust and every binding of the device in one transaction,
// by CAS, and leaves a tombstone so the key stays bound to the id.
func (s *Store) RevokeDevice(id string, expected int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`UPDATE devices SET trust='revoked', device_kind='', device_os='',
		peer_sync_compat_version=0, peer_sync_version_observed_ms=0, revision=revision+1, updated_ms=? WHERE id=? AND revision=?`,
		time.Now().UnixMilli(), id, expected)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var one int
		if e := tx.QueryRow(`SELECT 1 FROM devices WHERE id=?`, id).Scan(&one); e != nil {
			return ErrDeviceNotFound
		}
		return ErrDeviceConflict
	}
	if _, err := tx.Exec(`DELETE FROM device_bindings WHERE device_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM lan_restore WHERE peer=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM lan_reviews WHERE peer=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SetDeviceInfo atomically stores the new report when the device is trusted
// and the binding is authorized at expectedTrustRev. It returns whether the
// report was accepted without changing device or binding revisions.
func (s *Store) SetDeviceInfo(id, bindingID string, expectedTrustRev uint64, kind, os string, peerVersion uint32, observedMS int64) (bool, error) {
	res, err := s.db.Exec(`UPDATE devices
		SET device_kind = ?, device_os = ?, peer_sync_compat_version = ?, peer_sync_version_observed_ms = ?, updated_ms = ?
		WHERE id = ?
		  AND trust = 'trusted'
		  AND EXISTS (
		    SELECT 1 FROM device_bindings b
		    WHERE b.device_id = devices.id
		      AND b.id = ?
		      AND b.state = 'authorized'
		      AND (devices.revision + b.auth_revision) = ?
		  )`,
		kind, os, peerVersion, observedMS, observedMS, id, bindingID, expectedTrustRev)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

const bindingBase = `id, device_id, instance_id, remote_context, state, sync_enabled, policy_text, policy_images, policy_files, auth_revision, revision, created_ms, updated_ms, last_active_ms, last_error`
const bindingCols = bindingBase + `, endpoint, ticket`

const displayBindingCols = bindingCols + `, CASE WHEN instance_id='builtin.tailcat' THEN
 COALESCE((SELECT token FROM lan_cards WHERE peer=device_bindings.device_id AND refused=1),'') ELSE '' END,
 CASE WHEN instance_id='builtin.tailcat' THEN COALESCE((SELECT token FROM lan_cards WHERE peer=device_bindings.device_id AND refused=0),'') ELSE '' END`

func scanBinding(r interface{ Scan(...any) error }) (Binding, error) {
	return readBinding(r, false)
}
func readBinding(r interface{ Scan(...any) error }, display bool) (Binding, error) {
	var b Binding
	var en, tk int
	cols := []any{&b.ID, &b.DeviceID, &b.InstanceID, &b.RemoteContext, &b.State, &en,
		&b.Policy.Text, &b.Policy.Images, &b.Policy.Files, &b.AuthRevision,
		&b.Revision, &b.CreatedMs, &b.UpdatedMs, &b.LastActiveMs, &b.LastError, &b.Endpoint, &tk}
	if display {
		cols = append(cols, &b.LANRearmID, &b.LANCardID)
	}
	err := r.Scan(cols...)
	b.SyncEnabled, b.Ticket = en != 0, tk != 0
	b.Policy = b.Policy.Normalized()
	return b, err
}

// AddBinding creates a pending binding of a device to an instance. An existing
// binding for the pair is returned as is when its remote context is the same;
// a different context means the instance was redirected, so the old
// authorization is dropped and the binding restarts as pending.
func (s *Store) AddBinding(id, deviceID, instanceID string, remoteContext []byte) (Binding, error) {
	if instanceID == LANInstance {
		return Binding{}, ErrBindingConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Binding{}, err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UnixMilli()
	var one int
	if err := tx.QueryRow(`SELECT 1 FROM devices WHERE id=? AND trust <> 'revoked'`, deviceID).Scan(&one); err != nil {
		return Binding{}, ErrDeviceNotFound
	}
	b, err := scanBinding(tx.QueryRow(`SELECT `+bindingCols+` FROM device_bindings WHERE device_id=? AND instance_id=?`, deviceID, instanceID))
	defPol := (api.BindingSyncPolicy{}).Normalized()
	switch {
	case errors.Is(err, sql.ErrNoRows):
		b, err = insertBinding(tx, id, deviceID, instanceID, remoteContext, now)
		if err != nil {
			return Binding{}, err
		}
	case err != nil:
		return Binding{}, err
	case !bytes.Equal(b.RemoteContext, remoteContext):
		b.RemoteContext, b.State, b.SyncEnabled, b.Policy = remoteContext, BindingPending, true, defPol
		b.AuthRevision, b.Revision, b.UpdatedMs, b.LastError = b.AuthRevision+1, b.Revision+1, now, ""
		if _, err := tx.Exec(`UPDATE device_bindings SET remote_context=?, state=?, sync_enabled=1, policy_text=?, policy_images=?, policy_files=?, auth_revision=?, revision=?, updated_ms=?, last_error='', ticket=0 WHERE id=?`,
			b.RemoteContext, b.State, defPol.Text, defPol.Images, defPol.Files, b.AuthRevision, b.Revision, b.UpdatedMs, b.ID); err != nil {
			return Binding{}, err
		}
	}
	return b, tx.Commit()
}

func insertBinding(tx *sql.Tx, id, deviceID, instanceID string, remoteContext []byte, now int64) (Binding, error) {
	defPol := (api.BindingSyncPolicy{}).Normalized()
	b := Binding{ID: id, DeviceID: deviceID, InstanceID: instanceID, RemoteContext: remoteContext, State: BindingPending,
		SyncEnabled: true, Policy: defPol, AuthRevision: 1, Revision: 1, CreatedMs: now, UpdatedMs: now}
	if _, err := tx.Exec(`INSERT INTO device_bindings (`+bindingBase+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		b.ID, b.DeviceID, b.InstanceID, b.RemoteContext, b.State, 1,
		defPol.Text, defPol.Images, defPol.Files, b.AuthRevision,
		b.Revision, b.CreatedMs, b.UpdatedMs, 0, ""); err != nil {
		return Binding{}, err
	}
	return b, nil
}

func (s *Store) Binding(id string) (Binding, error) {
	b, err := scanBinding(s.db.QueryRow(`SELECT `+bindingCols+` FROM device_bindings WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Binding{}, ErrBindingNotFound
	}
	return b, err
}

// Bindings lists the bindings of one device.
func (s *Store) Bindings(deviceID string) ([]Binding, error) {
	return s.BindingsContext(context.Background(), deviceID)
}

func (s *Store) BindingsContext(ctx context.Context, deviceID string) ([]Binding, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+displayBindingCols+` FROM device_bindings WHERE device_id=? ORDER BY created_ms, id`, deviceID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Binding
	for rows.Next() {
		b, err := readBinding(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) bumpBinding(id string, expected int64, set string, args ...any) (Binding, error) {
	res, err := s.db.Exec(`UPDATE device_bindings SET `+set+`, revision = revision + 1, updated_ms = ? WHERE id = ? AND revision = ?`,
		append(args, time.Now().UnixMilli(), id, expected)...)
	if err != nil {
		return Binding{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Binding(id); err != nil {
			return Binding{}, err
		}
		return Binding{}, ErrBindingConflict
	}
	return s.Binding(id)
}

// AuthorizeBinding grants a pending binding, by CAS. It needs a trusted device.
func (s *Store) AuthorizeBinding(id string, expected int64) (Binding, error) {
	b, err := s.Binding(id)
	if err != nil {
		return Binding{}, err
	}
	if b.InstanceID == LANInstance {
		return Binding{}, ErrBindingConflict
	}
	d, err := s.Device(b.DeviceID)
	if err != nil || d.Trust != TrustTrusted {
		return Binding{}, fmt.Errorf("store: device is not trusted: %w", ErrDeviceNotFound)
	}
	return s.bumpBinding(id, expected, `state = 'authorized', auth_revision = auth_revision + 1`)
}

// SetBindingSync pauses or resumes content sync on one path, by CAS.
func (s *Store) SetBindingSync(id string, expected int64, enabled bool) (Binding, error) {
	v := 0
	if enabled {
		v = 1
	}
	return s.bumpBinding(id, expected, `sync_enabled = ?, auth_revision = auth_revision + 1`, v)
}

// SetBindingPolicy updates per-type sync directions on one path, by CAS.
// It does not bump auth_revision so existing live sessions and in-flight
// transfers remain undisturbed.
func (s *Store) SetBindingPolicy(id string, expected int64, p api.BindingSyncPolicy) (Binding, error) {
	if !p.Valid() {
		return Binding{}, fmt.Errorf("store: invalid binding policy")
	}
	return s.bumpBinding(id, expected, `policy_text = ?, policy_images = ?, policy_files = ?`, p.Text, p.Images, p.Files)
}

// UpdateBinding atomically updates sync_enabled and/or per-type policy by CAS.
// auth_revision is bumped only when enabled is supplied.
func (s *Store) UpdateBinding(id string, expected int64, enabled *bool, policy *api.BindingSyncPolicy) (Binding, error) {
	if enabled == nil && policy == nil {
		return Binding{}, fmt.Errorf("store: empty binding update")
	}
	if policy != nil && !policy.Valid() {
		return Binding{}, fmt.Errorf("store: invalid binding policy")
	}
	switch {
	case enabled != nil && policy != nil:
		v := 0
		if *enabled {
			v = 1
		}
		return s.bumpBinding(id, expected, `sync_enabled = ?, policy_text = ?, policy_images = ?, policy_files = ?, auth_revision = auth_revision + 1`,
			v, policy.Text, policy.Images, policy.Files)
	case enabled != nil:
		return s.SetBindingSync(id, expected, *enabled)
	default:
		return s.SetBindingPolicy(id, expected, *policy)
	}
}

// ReportBinding records activity and a stable, redacted error class. It is a
// status update, not an authorization change, so it takes no revision check
// and does not bump the revision.
func (s *Store) ReportBinding(id string, lastActiveMs int64, lastError string) error {
	res, err := s.db.Exec(`UPDATE device_bindings SET last_active_ms=?, last_error=? WHERE id=?`, lastActiveMs, lastError, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrBindingNotFound
	}
	return nil
}

// RemoveBinding revokes one path, by CAS. The device and its other paths stay.
func (s *Store) RemoveBinding(id string, expected int64) error {
	res, err := s.db.Exec(`DELETE FROM device_bindings WHERE id=? AND revision=?`, id, expected)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Binding(id); err != nil {
			return err
		}
		return ErrBindingConflict
	}
	return nil
}

// SetBindingEndpoint records how the backend reaches the device, and sticks
// the ticket mark when ticket is true. Neither is an authorization change.
func (s *Store) SetBindingEndpoint(id string, endpoint []byte, ticket bool) error {
	t := 0
	if ticket {
		t = 1
	}
	res, err := s.db.Exec(`UPDATE device_bindings SET endpoint=?, ticket = MAX(ticket, ?) WHERE id=? AND instance_id<>?`, endpoint, t, id, LANInstance)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrBindingNotFound
	}
	return nil
}

// InstanceBinding returns the binding of a device to an instance.
func (s *Store) InstanceBinding(deviceID, instanceID string) (Binding, error) {
	b, err := scanBinding(s.db.QueryRow(`SELECT `+bindingCols+` FROM device_bindings WHERE device_id=? AND instance_id=?`, deviceID, instanceID))
	if errors.Is(err, sql.ErrNoRows) {
		return Binding{}, ErrBindingNotFound
	}
	return b, err
}

// InstanceBindings lists every binding of one instance, oldest first.
func (s *Store) InstanceBindings(instanceID string) ([]Binding, error) {
	rows, err := s.db.Query(`SELECT `+bindingCols+` FROM device_bindings WHERE instance_id=? ORDER BY created_ms, id`, instanceID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Binding
	for rows.Next() {
		b, err := scanBinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// Channel is an external, non-device peer of one backend instance (decision
// 0009): no key, no fingerprint, authorized only by being enabled.
type Channel struct {
	ID            string
	InstanceID    string
	RemoteContext []byte
	Name          string
	ReportedName  string
	Enabled       bool
	AutoApply     bool
	Revision      int64
	CreatedMs     int64
	UpdatedMs     int64
	LastActiveMs  int64
	LastError     string
}

const channelCols = `id, instance_id, remote_context, name, reported_name, enabled, auto_apply, revision, created_ms, updated_ms, last_active_ms, last_error`

func scanChannel(r interface{ Scan(...any) error }) (Channel, error) {
	var c Channel
	var en, ap int
	err := r.Scan(&c.ID, &c.InstanceID, &c.RemoteContext, &c.Name, &c.ReportedName, &en, &ap, &c.Revision, &c.CreatedMs, &c.UpdatedMs, &c.LastActiveMs, &c.LastError)
	c.Enabled, c.AutoApply = en != 0, ap != 0
	return c, err
}

// AddChannel creates a channel, enabled and auto-applying. An existing channel
// for the same instance and remote context is returned unchanged.
func (s *Store) AddChannel(id, instanceID string, remoteContext []byte, reportedName string) (Channel, error) {
	now := time.Now().UnixMilli()
	_, err := s.db.Exec(`INSERT OR IGNORE INTO channels (id, instance_id, remote_context, reported_name, revision, created_ms, updated_ms) VALUES (?,?,?,?,1,?,?)`,
		id, instanceID, remoteContext, reportedName, now, now)
	if err != nil {
		return Channel{}, err
	}
	return s.ChannelByContext(instanceID, remoteContext)
}

// EnsureChannel is the automatic registration path. A remove decision and
// its channel deletion commit together, so a later ensure cannot resurrect it.
func (s *Store) EnsureChannel(id, instanceID string, remoteContext []byte, reportedName string) (Channel, error) {
	now := time.Now().UnixMilli()
	_, err := s.db.Exec(`INSERT OR IGNORE INTO channels (id, instance_id, remote_context, reported_name, revision, created_ms, updated_ms)
		SELECT ?,?,?,?,1,?,? WHERE NOT EXISTS (SELECT 1 FROM meta WHERE k=?)`,
		id, instanceID, remoteContext, reportedName, now, now, channelAutoregistrationBlock(instanceID, remoteContext))
	if err != nil {
		return Channel{}, err
	}
	c, err := s.ChannelByContext(instanceID, remoteContext)
	if errors.Is(err, ErrChannelNotFound) {
		return Channel{}, nil
	}
	return c, err
}

// Retain only a digest of the context, never its provider-specific bytes.
func channelAutoregistrationBlock(instanceID string, remoteContext []byte) string {
	return fmt.Sprintf("channel.autoregistration.blocked.%s.%x", instanceID, sha256.Sum256(remoteContext))
}

func (s *Store) ChannelByContext(instanceID string, remoteContext []byte) (Channel, error) {
	c, err := scanChannel(s.db.QueryRow(`SELECT `+channelCols+` FROM channels WHERE instance_id=? AND remote_context=?`, instanceID, remoteContext))
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, ErrChannelNotFound
	}
	return c, err
}

func (s *Store) Channel(id string) (Channel, error) {
	c, err := scanChannel(s.db.QueryRow(`SELECT `+channelCols+` FROM channels WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, ErrChannelNotFound
	}
	return c, err
}

// Channels lists every channel, oldest first.
func (s *Store) Channels() ([]Channel, error) {
	rows, err := s.db.Query(`SELECT ` + channelCols + ` FROM channels ORDER BY created_ms, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Channel
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) bumpChannel(id string, expected int64, set string, args ...any) (Channel, error) {
	res, err := s.db.Exec(`UPDATE channels SET `+set+`, revision = revision + 1, updated_ms = ? WHERE id = ? AND revision = ?`,
		append(args, time.Now().UnixMilli(), id, expected)...)
	if err != nil {
		return Channel{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Channel(id); err != nil {
			return Channel{}, err
		}
		return Channel{}, ErrChannelConflict
	}
	return s.Channel(id)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) SetChannelName(id string, expected int64, name string) (Channel, error) {
	return s.bumpChannel(id, expected, `name = ?`, name)
}

func (s *Store) SetChannelEnabled(id string, expected int64, enabled bool) (Channel, error) {
	return s.bumpChannel(id, expected, `enabled = ?`, b2i(enabled))
}

func (s *Store) SetChannelAutoApply(id string, expected int64, on bool) (Channel, error) {
	return s.bumpChannel(id, expected, `auto_apply = ?`, b2i(on))
}

// ReportChannel records activity and a stable, redacted error class; it is a
// status update and does not bump the revision.
func (s *Store) ReportChannel(id string, lastActiveMs int64, lastError string) error {
	res, err := s.db.Exec(`UPDATE channels SET last_active_ms=?, last_error=? WHERE id=?`, lastActiveMs, lastError, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrChannelNotFound
	}
	return nil
}

// RemoveChannel deletes the channel and its authorization, by CAS.
func (s *Store) RemoveChannel(id string, expected int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var instanceID string
	var remoteContext []byte
	err = tx.QueryRow(`DELETE FROM channels WHERE id=? AND revision=? RETURNING instance_id, remote_context`, id, expected).Scan(&instanceID, &remoteContext)
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		err = tx.QueryRow(`SELECT 1 FROM channels WHERE id=?`, id).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrChannelNotFound
		}
		if err != nil {
			return err
		}
		return ErrChannelConflict
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO meta (k, v) VALUES (?, x'01')`, channelAutoregistrationBlock(instanceID, remoteContext)); err != nil {
		return err
	}
	return tx.Commit()
}
