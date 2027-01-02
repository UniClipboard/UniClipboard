package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/uniclipboard/unic/e2e/mobile/d5"
	"github.com/uniclipboard/unic/internal/sqldb"
)

func TestD5DelayedAudit(t *testing.T) {
	var reads int
	event, err := awaitAudit(t.Context(), func() (d5.Delivery, error) {
		reads++
		if reads == 1 {
			return d5.Delivery{}, errAuditPending
		}
		return d5.Delivery{Path: "derp"}, nil
	})
	if err != nil || reads != 2 || event.Path != "derp" {
		t.Fatal("did not wait for the audit result")
	}
	_, err = awaitAudit(t.Context(), func() (d5.Delivery, error) {
		reads++
		return d5.Delivery{}, errors.New("duplicate route result")
	})
	if err == nil || reads != 3 {
		t.Fatal("retried a terminal audit failure")
	}
}

func TestD5AuditSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "segment.sqlite")
	db, err := sql.Open(sqldb.Driver, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`CREATE TABLE audit_steps(trace_id,attempt_id,operation_id,status,meta_json,step_type,at_ms,seq);
CREATE TABLE audit_targets(trace_id,attempt_id,status,target_id,receipt_stage);`); err != nil {
		t.Fatal(err)
	}
	const meta = `{"target_id":"private-peer","target_kind":"device","route":"p2p","receipt_stage":"remote_received","transport_path":"direct"}`
	for index := range 9 {
		if _, err := db.Exec(`INSERT INTO audit_steps VALUES(?,?,?,'ok',?,'sync.target_result',?,1)`, index, index, index, meta, index); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO audit_targets VALUES(?,?,'sent','private-peer','remote_received')`, index, index); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	if err := exportAudit(t.Context(), path, json.NewEncoder(&output)); err != nil {
		t.Fatal(err)
	}
	var results []d5.Delivery
	if json.Unmarshal(output.Bytes(), &results) != nil || len(results) != 9 || results[0].Path != "direct" ||
		results[0].Target != d5.Digest([]byte("private-peer")) || bytes.Contains(output.Bytes(), []byte("private-peer")) {
		t.Fatal("incorrect or unredacted sender evidence")
	}
	if _, err := db.Exec(`UPDATE audit_steps SET operation_id=1`); err != nil {
		t.Fatal(err)
	}
	if exportAudit(t.Context(), path, json.NewEncoder(&output)) == nil {
		t.Fatal("accepted repeated operation")
	}
}
