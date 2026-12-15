package servicebench

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/sqldb"
)

const (
	auditSegments     = 12
	samplesPerSegment = 5000
)

func markerID(segment int) string { return fmt.Sprintf("fixture.segment%d", segment) }

// Use a database created by the current recorder as the schema template.
// Populate closed files before starting unicd so seeding never warms its cache.
func seedAudit(ctx context.Context, home string) (total int64, err error) {
	if err := createAuditTemplate(ctx, home); err != nil {
		return 0, err
	}
	catalog, err := sql.Open(sqldb.Driver, "file:"+filepath.Join(home, "audit-catalog.sqlite")+sqldb.WriteOptions)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, catalog.Close()) }()

	var templateID string
	if err := catalog.QueryRowContext(ctx, "SELECT id FROM audit_segments").Scan(&templateID); err != nil {
		return 0, err
	}
	dir := filepath.Join(home, "audit-segments")
	templatePath := filepath.Join(dir, templateID+".sqlite")
	template, err := os.ReadFile(templatePath)
	if err != nil {
		return 0, err
	}
	if _, err := catalog.ExecContext(ctx, "DELETE FROM audit_segments WHERE id=?", templateID); err != nil {
		return 0, err
	}
	if err := os.Remove(templatePath); err != nil {
		return 0, err
	}

	now := time.Now()
	for segment := range auditSegments {
		id := fmt.Sprintf("seg_%024x", segment)
		path := filepath.Join(dir, id+".sqlite")
		if err := os.WriteFile(path, template, 0o600); err != nil {
			return 0, err
		}
		base := now.Add(-time.Duration(auditSegments-segment) * time.Hour).UnixMilli()
		if err := populateSegment(ctx, path, segment, base); err != nil {
			return 0, fmt.Errorf("populate audit segment %d: %w", segment, err)
		}
		if _, err := catalog.ExecContext(ctx,
			"INSERT INTO audit_segments(id,generation,created_ms) VALUES (?,1,?)", id, base); err != nil {
			return 0, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return 0, err
		}
		total += info.Size()
	}
	return total, nil
}

func createAuditTemplate(ctx context.Context, home string) (err error) {
	r, err := audit.Open(audit.Config{DataDir: home})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	now := time.Now().UnixMilli()
	r.UpsertTrace(audit.TraceSummary{
		TraceID: audit.NewID("trc_"), Generation: r.Generation(), Kind: audit.KindCopy,
		Origin: "local_system", Impact: audit.ImpactLocalOnly, CreatedMs: now, UpdatedMs: now,
	})
	return r.Flush(ctx)
}

func populateSegment(ctx context.Context, path string, segment int, base int64) (err error) {
	db, err := sql.Open(sqldb.Driver, "file:"+path+sqldb.WriteOptions)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "DELETE FROM audit_traces"); err != nil {
		return err
	}
	if err := seedPerfSamples(ctx, tx, segment, base); err != nil {
		return err
	}
	// Seed completed traces and steps as well, to exercise startup recovery on
	// both the trace tables and the persisted performance queries.
	if _, err := tx.ExecContext(ctx, `
		WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1500)
		INSERT INTO audit_traces(trace_id,kind,origin,created_ms,updated_ms)
		SELECT printf('trc_%024x',i+?), 'copy', 'local_system', ?+i, ?+i FROM n
	`, segment*1500, base, base); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<6)
		INSERT INTO audit_steps(trace_id,seq,stage,step_type,status,at_ms)
		SELECT trace_id,i,'commit','history','complete',created_ms FROM audit_traces CROSS JOIN n
	`); err != nil {
		return err
	}
	return tx.Commit()
}

func seedPerfSamples(ctx context.Context, tx *sql.Tx, segment int, base int64) error {
	// Keep the common samples compact. A distinct marker per segment makes
	// an empty or partial seven-day result fail instead of passing cheaply.
	entries := make([]map[string]any, 12)
	for i := range entries {
		entries[i] = map[string]any{"id": fmt.Sprintf("fixture.plugin%d", i), "runtime": "proc", "memory_bytes": 1000 + i}
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	entries[0] = map[string]any{"id": markerID(segment), "runtime": "proc", "running": true, "sampled": true, "cpu_valid": true, "cpu_percent": 1}
	marker, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
		INSERT INTO audit_perf_samples(generation,run_id,seq,at_ms,kind,entries_json)
		SELECT 1, ?, i, ?+80*i, 'tick', CASE WHEN i=? THEN ? ELSE ? END FROM n
	`, samplesPerSegment, fmt.Sprintf("fixture-%d", segment), base, samplesPerSegment, string(marker), string(raw))
	return err
}
