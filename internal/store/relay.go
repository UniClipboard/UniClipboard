package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"
)

const relaySchema = `
CREATE TABLE IF NOT EXISTS device_relay_routes (
  device_id      TEXT PRIMARY KEY REFERENCES devices (id) ON DELETE CASCADE,
  relay_origin   TEXT NOT NULL,
  mailbox_id     TEXT NOT NULL,
  delivery_token TEXT NOT NULL,
  max_bytes      INTEGER NOT NULL DEFAULT 0,
  epoch          INTEGER NOT NULL DEFAULT 1,
  updated_ms     INTEGER NOT NULL
) WITHOUT ROWID;` + "\n" + relayOriginalImagesSchema + `
CREATE TABLE IF NOT EXISTS device_relay_tokens (
  device_id      TEXT PRIMARY KEY REFERENCES devices (id) ON DELETE CASCADE,
  relay_origin   TEXT NOT NULL,
  delivery_token TEXT NOT NULL,
  token_hash     TEXT NOT NULL,
  epoch          INTEGER NOT NULL DEFAULT 1,
  created_ms     INTEGER NOT NULL
) WITHOUT ROWID;
`

const relayOriginalImagesSchema = `CREATE TABLE IF NOT EXISTS device_relay_original_images (
  device_id TEXT PRIMARY KEY REFERENCES device_relay_routes (device_id) ON DELETE CASCADE
) WITHOUT ROWID;`

const relaySharedKeyPrefix = "relay.shared."

const relayFleetSchema = `
ALTER TABLE device_relay_tokens RENAME TO device_relay_tokens_single_origin;
CREATE TABLE device_relay_tokens (
  device_id      TEXT NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
  relay_origin   TEXT NOT NULL,
  delivery_token TEXT NOT NULL,
  token_hash     TEXT NOT NULL,
  epoch          INTEGER NOT NULL DEFAULT 1,
  created_ms     INTEGER NOT NULL,
  PRIMARY KEY (device_id, relay_origin)
) WITHOUT ROWID;
INSERT INTO device_relay_tokens SELECT * FROM device_relay_tokens_single_origin;
DROP TABLE device_relay_tokens_single_origin;
CREATE TABLE relay_official_mailboxes (
  origin TEXT PRIMARY KEY,
  stop_after_ms INTEGER NOT NULL
) WITHOUT ROWID;
`

func migrateRelayFleet(tx *sql.Tx) error {
	exists, err := tableExists(tx, "relay_official_mailboxes")
	if err != nil || exists {
		return err
	}
	if err := ensureColumn(tx, "device_relay_routes", "multi_origin", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	_, err = tx.Exec(relayFleetSchema)
	return err
}

var (
	ErrRelayRouteNotFound = errors.New("store: no relay route for device")
	ErrRelayTokenNotFound = errors.New("store: no relay token for device")
)

// RelayRoute is the secret routing information a peer advertised so this device
// can upload E2EE transfers to its mailbox while P2P is offline.
type RelayRoute struct {
	DeviceID         string
	RelayOrigin      string
	MailboxID        string
	DeliveryToken    string
	MaxBytes         int64
	Epoch            uint64
	UpdatedMs        int64
	OriginalImages   bool
	OriginalImagesV2 bool
	MultiOrigin      bool
	Shared           bool
}

// RelayToken is the per-peer delivery token this device issued for its own mailbox.
type RelayToken struct {
	DeviceID      string
	RelayOrigin   string
	DeliveryToken string
	TokenHash     string
	Epoch         uint64
	CreatedMs     int64
}

func (s *Store) UpsertRelayRoute(r RelayRoute) error {
	if r.OriginalImagesV2 && !r.OriginalImages {
		return errors.New("store: original_images_v2 requires original_images")
	}
	if r.UpdatedMs <= 0 {
		r.UpdatedMs = time.Now().UnixMilli()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.Exec(`INSERT INTO device_relay_routes (device_id, relay_origin, mailbox_id, delivery_token, max_bytes, epoch, updated_ms, multi_origin)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			relay_origin = excluded.relay_origin,
			mailbox_id = excluded.mailbox_id,
			delivery_token = excluded.delivery_token,
			max_bytes = excluded.max_bytes,
			epoch = excluded.epoch,
			updated_ms = excluded.updated_ms,
			multi_origin = excluded.multi_origin
		WHERE excluded.updated_ms >= device_relay_routes.updated_ms`,
		r.DeviceID, r.RelayOrigin, r.MailboxID, r.DeliveryToken, r.MaxBytes, r.Epoch, r.UpdatedMs, r.MultiOrigin)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return tx.Commit()
	}
	if r.OriginalImages {
		_, err = tx.Exec(`INSERT OR IGNORE INTO device_relay_original_images (device_id) VALUES (?)`, r.DeviceID)
	} else {
		_, err = tx.Exec(`DELETE FROM device_relay_original_images WHERE device_id = ?`, r.DeviceID)
	}
	if err != nil {
		return err
	}
	if r.OriginalImagesV2 {
		_, err = tx.Exec(`INSERT OR IGNORE INTO device_relay_original_images_v2 (device_id) VALUES (?)`, r.DeviceID)
	} else {
		_, err = tx.Exec(`DELETE FROM device_relay_original_images_v2 WHERE device_id = ?`, r.DeviceID)
	}
	if err != nil {
		return err
	}
	if r.Shared {
		// Bind the capability to this profile revision. An older binary can
		// open the same database and refresh the route without this metadata.
		_, err = tx.Exec(setMetaSQL, relaySharedKeyPrefix+r.DeviceID, strconv.AppendInt(nil, r.UpdatedMs, 10))
	} else {
		_, err = tx.Exec(`DELETE FROM meta WHERE k = ?`, relaySharedKeyPrefix+r.DeviceID)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RelayRoute(deviceID string) (RelayRoute, error) {
	var r RelayRoute
	err := s.db.QueryRow(`SELECT route.device_id, relay_origin, mailbox_id, delivery_token, max_bytes, epoch, updated_ms, multi_origin,
		EXISTS (SELECT 1 FROM device_relay_original_images AS i WHERE i.device_id = route.device_id),
		EXISTS (SELECT 1 FROM device_relay_original_images_v2 AS i WHERE i.device_id = route.device_id),
		EXISTS (SELECT 1 FROM meta WHERE k = ? AND v = CAST(route.updated_ms AS BLOB))
		FROM device_relay_routes AS route WHERE route.device_id = ?`, relaySharedKeyPrefix+deviceID, deviceID).
		Scan(&r.DeviceID, &r.RelayOrigin, &r.MailboxID, &r.DeliveryToken, &r.MaxBytes, &r.Epoch, &r.UpdatedMs, &r.MultiOrigin, &r.OriginalImages, &r.OriginalImagesV2, &r.Shared)
	if errors.Is(err, sql.ErrNoRows) {
		return RelayRoute{}, ErrRelayRouteNotFound
	}
	return r, err
}

func (s *Store) DeleteRelayRoute(deviceID string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.Exec(`DELETE FROM device_relay_routes WHERE device_id = ?`, deviceID)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(`DELETE FROM meta WHERE k = ?`, relaySharedKeyPrefix+deviceID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return count != 0, nil
}

func (s *Store) UpsertRelayToken(t RelayToken) error {
	if t.CreatedMs <= 0 {
		t.CreatedMs = time.Now().UnixMilli()
	}
	_, err := s.db.Exec(`INSERT INTO device_relay_tokens (device_id, relay_origin, delivery_token, token_hash, epoch, created_ms)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(device_id, relay_origin) DO NOTHING`,
		t.DeviceID, t.RelayOrigin, t.DeliveryToken, t.TokenHash, t.Epoch, t.CreatedMs)
	return err
}

func (s *Store) RelayToken(deviceID, origin string) (RelayToken, error) {
	var t RelayToken
	err := s.db.QueryRow(`SELECT device_id, relay_origin, delivery_token, token_hash, epoch, created_ms
		FROM device_relay_tokens WHERE device_id = ? AND relay_origin = ?`, deviceID, origin).
		Scan(&t.DeviceID, &t.RelayOrigin, &t.DeliveryToken, &t.TokenHash, &t.Epoch, &t.CreatedMs)
	if errors.Is(err, sql.ErrNoRows) {
		return RelayToken{}, ErrRelayTokenNotFound
	}
	return t, err
}

func (s *Store) DeleteRelayTokens(deviceID string) ([]RelayToken, error) {
	return scanRelayTokens(s.db.Query(`DELETE FROM device_relay_tokens WHERE device_id = ?
		RETURNING device_id, relay_origin, delivery_token, token_hash, epoch, created_ms`, deviceID))
}

func (s *Store) RelayTokens() ([]RelayToken, error) {
	return scanRelayTokens(s.db.Query(`SELECT device_id, relay_origin, delivery_token, token_hash, epoch, created_ms FROM device_relay_tokens`))
}

func scanRelayTokens(rows *sql.Rows, err error) ([]RelayToken, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []RelayToken
	for rows.Next() {
		var t RelayToken
		if err := rows.Scan(&t.DeviceID, &t.RelayOrigin, &t.DeliveryToken, &t.TokenHash, &t.Epoch, &t.CreatedMs); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) RelayMailboxDrain(origin string, stopAfterMs int64) (int64, error) {
	var deadline int64
	err := s.db.QueryRow(`UPDATE relay_official_mailboxes SET stop_after_ms = CASE WHEN stop_after_ms = 0 THEN ? ELSE stop_after_ms END
		WHERE origin = ? RETURNING stop_after_ms`, stopAfterMs, origin).Scan(&deadline)
	return deadline, err
}

func (s *Store) RememberOfficialRelayMailbox(origin string) error {
	_, err := s.db.Exec(`INSERT INTO relay_official_mailboxes (origin, stop_after_ms) VALUES (?, 0)
		ON CONFLICT(origin) DO UPDATE SET stop_after_ms = 0 WHERE stop_after_ms != 0`, origin)
	return err
}

func (s *Store) OfficialRelayMailboxes() (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT origin, stop_after_ms FROM relay_official_mailboxes`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := make(map[string]int64)
	for rows.Next() {
		var origin string
		var deadline int64
		if err := rows.Scan(&origin, &deadline); err != nil {
			return nil, err
		}
		result[origin] = deadline
	}
	return result, rows.Err()
}

const relaySkippedBacklogKey = "relay.skipped_backlog"

// RelaySkippedBacklog loads the persisted choice to skip older Relay items.
func (s *Store) RelaySkippedBacklog() ([]byte, error) {
	return s.Meta(relaySkippedBacklogKey)
}

// SetRelaySkippedBacklog makes the choice durable before a newer item is accepted.
func (s *Store) SetRelaySkippedBacklog(ctx context.Context, value []byte) error {
	return s.SetMetaDurable(ctx, relaySkippedBacklogKey, value)
}
