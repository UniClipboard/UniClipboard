package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/uniclipboard/unic/internal/sqldb"
)

// Freeze the SQLite layout after every step, including the effects of SQL
// constants and helpers shared by older steps.
func TestReleasedSchemaSteps(t *testing.T) {
	raw, err := os.ReadFile("testdata/released_schema_digests.json")
	if err != nil {
		t.Fatal(err)
	}
	var baseline struct {
		Release string   `json:"release"`
		Digests []string `json:"sha256_by_version"`
	}
	if err := json.Unmarshal(raw, &baseline); err != nil {
		t.Fatal(err)
	}
	if baseline.Release == "" || len(baseline.Digests) == 0 || len(baseline.Digests) > len(versioned) {
		t.Fatal("invalid schema baseline or missing migration steps")
	}
	db, err := sql.Open(sqldb.Driver, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys = ON;` + schema); err != nil {
		t.Fatal(err)
	}
	for i, step := range versioned {
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := step(tx); err != nil {
			_ = tx.Rollback()
			t.Fatalf("schema version %d: %v", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		got := releasedSchemaDigest(t, db)
		if i >= len(baseline.Digests) {
			t.Errorf("new schema version %d needs a fingerprint: %s", i+1, got)
		} else if want := baseline.Digests[i]; got != want {
			t.Errorf("schema version %d changed: got %s, want %s; append a migration", i+1, got, want)
		}
	}
}

func releasedSchemaDigest(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.Query(`SELECT type, name, tbl_name, sql FROM sqlite_schema
WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite_%' ORDER BY type, name, tbl_name`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	hash := sha256.New()
	for rows.Next() {
		var objectType, name, table, ddl string
		if err := rows.Scan(&objectType, &name, &table, &ddl); err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintf(hash, "%q %q %q %q\n", objectType, name, table, ddl)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}
