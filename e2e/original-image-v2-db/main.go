package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/uniclipboard/unic/internal/sqldb"
	"github.com/uniclipboard/unic/internal/store"
)

// This fixture simulates an existing database at the last released schema
// version and verifies that opening it adds the v2 Relay capability table.
func main() {
	dir, err := os.MkdirTemp("", "unic-original-image-v2-db-")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "unic.db")
	s, err := store.Open(path)
	if err != nil {
		panic(err)
	}
	if err := s.Close(); err != nil {
		panic(err)
	}
	db, err := sql.Open(sqldb.Driver, "file:"+path+sqldb.WriteOptions)
	if err != nil {
		panic(err)
	}
	var current int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&current); err != nil {
		panic(err)
	}
	if current != 10 {
		panic(fmt.Errorf("unexpected current schema version %d", current))
	}
	if _, err := db.Exec(`DROP TABLE device_relay_original_images_v2; PRAGMA user_version = 9`); err != nil {
		panic(err)
	}
	if err := db.Close(); err != nil {
		panic(err)
	}
	s, err = store.Open(path)
	if err != nil {
		panic(err)
	}
	if _, err := s.RelayRoute("missing-device"); !errors.Is(err, store.ErrRelayRouteNotFound) {
		panic(fmt.Errorf("v2 Relay route query failed after upgrade: %w", err))
	}
	if err := s.Close(); err != nil {
		panic(err)
	}
	db, err = sql.Open(sqldb.Driver, "file:"+path+sqldb.WriteOptions)
	if err != nil {
		panic(err)
	}
	defer func() { _ = db.Close() }()
	var upgraded int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&upgraded); err != nil {
		panic(err)
	}
	if upgraded != current {
		panic(fmt.Errorf("schema version after upgrade = %d, want %d", upgraded, current))
	}
	receipt := map[string]any{"previous_version": current - 1, "upgraded_version": upgraded, "relay_route_query": "not_found"}
	raw, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		panic(err)
	}
	raw = append(raw, '\n')
	if out := os.Getenv("UNIC_ORIGINAL_IMAGE_V2_DB_RECEIPT"); out != "" {
		if err := os.WriteFile(out, raw, 0o600); err != nil {
			panic(err)
		}
	}
	_, _ = os.Stdout.Write(raw)
}
