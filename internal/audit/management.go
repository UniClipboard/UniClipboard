package audit

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"os"
	"strconv"
	"time"
)

// ErrGenerationChanged means an export's generation was cleared.
var ErrGenerationChanged = errors.New("audit generation changed")

func (r *Recorder) manage(ctx context.Context, run func() error) error {
	if r == nil || r.closed.Load() {
		return errors.New("audit recorder closed")
	}
	done := make(chan error, 1)
	select {
	case r.management <- func() {
		if err := ctx.Err(); err != nil {
			done <- err
			return
		}
		done <- run()
	}:
		// SQLite transactions use ctx. Once accepted, await the writer so the
		// response represents the actual commit or rollback.
		return <-done
	case <-r.stopCh:
		return errors.New("audit recorder closed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Clear removes records and collection gaps and writes one clear receipt.
func (r *Recorder) Clear(ctx context.Context) (TraceDetail, error) {
	var receipt TraceDetail
	err := r.manage(ctx, func() error {
		if r.beforeWrite != nil {
			if err := r.beforeWrite(ctx); err != nil {
				return err
			}
		}
		generation := r.Generation()
		cleared, err := r.st.clear(ctx, generation)
		if err != nil {
			return err
		}
		receipt = cleared
		r.stateMu.Lock()
		r.generation.Store(generation + 1)
		r.degraded = false
		r.lastErrorReason = ""
		r.droppedTotal = 0
		r.pendingGap = nil
		r.writesSincePrune = 0
		clear(r.pendingIncomplete)
		r.stateMu.Unlock()
		if r.onChange != nil {
			r.onChange()
		}
		return nil
	})
	return receipt, err
}

func (s *store) clear(ctx context.Context, generation int64) (TraceDetail, error) {
	conn, err := s.writeDB.Conn(ctx)
	if err != nil {
		return TraceDetail{}, err
	}
	defer conn.Close()
	if err := s.reserveClearSpace(ctx, conn); err != nil {
		return TraceDetail{}, err
	}
	var secureDelete, synchronous, cacheSpill int
	if err := conn.QueryRowContext(ctx, `PRAGMA secure_delete`).Scan(&secureDelete); err != nil {
		return TraceDetail{}, err
	}
	if err := conn.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&synchronous); err != nil {
		return TraceDetail{}, err
	}
	if err := conn.QueryRowContext(ctx, `PRAGMA cache_spill`).Scan(&cacheSpill); err != nil {
		return TraceDetail{}, err
	}
	defer func() {
		for _, query := range []string{
			`PRAGMA foreign_keys = ON`,
			`PRAGMA secure_delete = ` + strconv.Itoa(secureDelete),
			`PRAGMA synchronous = ` + strconv.Itoa(synchronous),
			`PRAGMA cache_spill = ` + strconv.Itoa(cacheSpill),
		} {
			if _, err := conn.ExecContext(context.Background(), query); err != nil {
				// Discard a connection whose normal write settings cannot be restored.
				_ = conn.Raw(func(any) error { return driver.ErrBadConn })
				return
			}
		}
	}()
	// Clear every child table explicitly. With foreign-key and secure-delete
	// processing off, SQLite can return whole trees to the freelist without
	// journaling every freed page. Disabling spill journals each changed page
	// once at commit. The receipt uses a durable commit.
	for _, query := range []string{
		`PRAGMA foreign_keys = OFF`, `PRAGMA secure_delete = OFF`,
		`PRAGMA cache_spill = OFF`, `PRAGMA synchronous = FULL`,
	} {
		if _, err := conn.ExecContext(ctx, query); err != nil {
			return TraceDetail{}, err
		}
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return TraceDetail{}, err
	}
	defer tx.Rollback()
	for _, query := range []string{
		`DELETE FROM audit_targets`, `DELETE FROM audit_attempts`, `DELETE FROM audit_steps`,
		`DELETE FROM audit_traces`, `DELETE FROM audit_gaps`,
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return TraceDetail{}, err
		}
	}
	next := generation + 1
	res, err := tx.ExecContext(ctx, `UPDATE audit_meta SET v = ? WHERE k = 'generation' AND v = ?`,
		strconv.FormatInt(next, 10), strconv.FormatInt(generation, 10))
	if err != nil {
		return TraceDetail{}, err
	}
	if updated, err := res.RowsAffected(); err != nil || updated != 1 {
		return TraceDetail{}, errors.New("could not advance audit generation")
	}
	now := time.Now().UnixMilli()
	receipt := TraceSummary{
		TraceID: NewID("trc_"), Generation: next, Kind: KindSystem, Origin: "system", EntryType: "audit.cleared",
		SizeBytes: -1, Impact: ImpactSystem, CreatedMs: now, UpdatedMs: now,
	}
	if err := s.applyOpTx(tx, writeOp{kind: opUpsertTrace, generation: next, trace: receipt}); err != nil {
		return TraceDetail{}, err
	}
	step := stepInput{TraceID: receipt.TraceID, Stage: StageSystem, Type: StepAuditCleared, Status: StepOK, AtMs: now}
	if err := s.applyOpTx(tx, writeOp{kind: opAppendStep, generation: next, step: step}); err != nil {
		return TraceDetail{}, err
	}
	detail, ok, err := s.getTrace(ctx, tx, receipt.TraceID)
	if err != nil {
		return TraceDetail{}, err
	}
	if !ok || len(detail.Steps) != 1 {
		return TraceDetail{}, errors.New("audit clear receipt missing")
	}
	if err := tx.Commit(); err != nil {
		return TraceDetail{}, err
	}
	return detail, nil
}

func (s *store) reserveClearSpace(ctx context.Context, conn *sql.Conn) error {
	var pageSize, pageCount, roots, autoVacuum int64
	var hasTriggers bool
	if err := conn.QueryRowContext(ctx, `SELECT page_size, page_count, auto_vacuum,
		(SELECT count(*) FROM sqlite_schema WHERE rootpage > 0),
		EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'trigger')
		FROM pragma_page_size(), pragma_page_count(), pragma_auto_vacuum()`).Scan(
		&pageSize, &pageCount, &autoVacuum, &roots, &hasTriggers); err != nil {
		return err
	}
	// A freelist trunk needs four bytes per freed page. Leave space for
	// SQLite's reserved page bytes, its freelist header, the receipt and meta
	// pages, and a pre-existing partially filled trunk. Other database modes
	// or triggers can dirty more pages, so allow for the full database there.
	const receiptPages = 16
	leavesPerTrunk := (pageSize-255)/4 - 8
	pages := roots + receiptPages + 2 + pageCount/leavesPerTrunk
	if hasTriggers || autoVacuum != 0 {
		pages = pageCount + receiptPages
	}
	// WAL frames have a 24-byte header. FULL sync may pad the commit up to
	// the next sector with duplicate frames. Allow an extra index region
	// at a boundary. SQLite WAL index regions hold roughly 4,000 frames.
	frameSize := pageSize + 24
	frames := pages + 1 + (64<<10)/frameSize
	reserve := 32 + frames*frameSize + (1+frames/4000)*(32<<10)
	projected, err := s.projectedClearDiskBytes(pageSize * pageCount)
	if err != nil {
		return err
	}
	if projected+reserve <= s.maxDiskByte {
		return nil
	}
	if projected > s.maxDiskByte {
		return errors.New("insufficient checkpoint space for audit clear")
	}
	if err := checkpointForClear(ctx, conn); err != nil {
		return err
	}
	projected, err = s.projectedClearDiskBytes(pageSize * pageCount)
	if err != nil {
		return err
	}
	if projected+reserve > s.maxDiskByte {
		return errors.New("insufficient journal space for audit clear")
	}
	return nil
}

func (s *store) projectedClearDiskBytes(logicalDatabaseBytes int64) (int64, error) {
	info, err := os.Stat(s.path)
	if err != nil {
		return 0, err
	}
	// A checkpoint can extend the main database before it truncates the WAL.
	return s.diskBytes() + max(0, logicalDatabaseBytes-info.Size()), nil
}

func checkpointForClear(ctx context.Context, conn *sql.Conn) (err error) {
	var timeout int
	if err := conn.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&timeout); err != nil {
		return err
	}
	defer func() {
		if _, restoreErr := conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA busy_timeout = `+strconv.Itoa(timeout)); restoreErr != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			err = errors.Join(err, restoreErr)
		}
	}()
	if _, err := conn.ExecContext(ctx, `PRAGMA busy_timeout = 0`); err != nil {
		return err
	}
	var busy, log, checkpointed int
	if err := conn.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &checkpointed); err != nil {
		return err
	}
	if busy != 0 {
		return errors.New("audit checkpoint is busy")
	}
	return nil
}

func validRetention(days int) bool {
	return days == 7 || days == 30 || days == 90
}

// SetRetention saves a supported retention period and prunes expired records.
func (r *Recorder) SetRetention(ctx context.Context, days int) error {
	if !validRetention(days) {
		return errors.New("invalid audit retention")
	}
	retention := time.Duration(days) * 24 * time.Hour
	return r.manage(ctx, func() error {
		if err := r.st.setRetention(ctx, days, time.Now().Add(-retention).UnixMilli()); err != nil {
			return err
		}
		r.stateMu.Lock()
		r.retention = retention
		r.stateMu.Unlock()
		if r.onChange != nil {
			r.onChange()
		}
		return nil
	})
}

func (s *store) setRetention(ctx context.Context, days int, cutoffMs int64) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_meta (k, v) VALUES ('retention_days', ?)
		ON CONFLICT(k) DO UPDATE SET v = excluded.v`, days); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM audit_traces WHERE created_ms < ?`, cutoffMs); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM audit_gaps WHERE ended_ms < ?`, cutoffMs); err != nil {
		return err
	}
	return tx.Commit()
}

// ExportBatch reads one bounded input batch. The SQLite snapshot ends before
// the caller serializes the results or writes them to its destination.
func (r *Recorder) ExportBatch(ctx context.Context, generation int64, q ListQuery) ([]TraceDetail, string, error) {
	if generation == 0 || generation != r.Generation() {
		return nil, "", ErrGenerationChanged
	}
	details, next, err := r.st.exportBatch(ctx, generation, q)
	if generation != r.Generation() {
		return nil, "", ErrGenerationChanged
	}
	return details, next, err
}

func (s *store) exportBatch(ctx context.Context, generation int64, q ListQuery) ([]TraceDetail, string, error) {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	var actual int64
	if err := tx.QueryRowContext(ctx, `SELECT v FROM audit_meta WHERE k = 'generation'`).Scan(&actual); err != nil {
		return nil, "", err
	}
	if actual != generation {
		return nil, "", ErrGenerationChanged
	}
	q.Limit = 8
	traces, next, err := s.listTraces(ctx, tx, q, generation)
	if err != nil {
		return nil, "", err
	}
	details := make([]TraceDetail, 0, len(traces))
	for _, trace := range traces {
		detail, ok, err := s.getTrace(ctx, tx, trace.TraceID)
		if err != nil {
			return nil, "", err
		}
		if ok {
			details = append(details, detail)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	return details, next, nil
}
