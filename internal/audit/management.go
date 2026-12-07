package audit

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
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

func (s *segmentedStore) clear(ctx context.Context, generation int64) (TraceDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.generation {
		return TraceDetail{}, ErrGenerationChanged
	}
	conn, err := s.reserveSegmentWrite(ctx, s.catalog)
	if err != nil {
		return TraceDetail{}, err
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, `PRAGMA synchronous = FULL`); err != nil {
		return TraceDetail{}, err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return TraceDetail{}, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, query := range []string{
		`DELETE FROM audit_traces`, `DELETE FROM audit_gaps`,
		`DELETE FROM audit_perf_samples`, `DELETE FROM audit_perf_sessions`,
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return TraceDetail{}, err
		}
	}
	next := generation + 1
	res, err := tx.ExecContext(ctx, `UPDATE audit_meta SET v = ? WHERE k = 'generation' AND v = ?`, next, generation)
	if err != nil {
		return TraceDetail{}, err
	}
	if updated, err := res.RowsAffected(); err != nil || updated != 1 {
		return TraceDetail{}, ErrGenerationChanged
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM audit_segments WHERE generation = ?`, generation); err != nil {
		return TraceDetail{}, err
	}
	now := time.Now().UnixMilli()
	receipt := TraceSummary{
		TraceID: NewID("trc_"), Generation: next, Kind: KindSystem, Origin: "system", EntryType: "audit.cleared",
		SizeBytes: -1, Impact: ImpactSystem, CreatedMs: now, UpdatedMs: now,
	}
	if err := s.catalog.applyOpTx(tx, writeOp{kind: opUpsertTrace, generation: next, trace: receipt}); err != nil {
		return TraceDetail{}, err
	}
	step := stepInput{TraceID: receipt.TraceID, Stage: StageSystem, Type: StepAuditCleared, Status: StepOK, AtMs: now}
	if err := s.catalog.applyOpTx(tx, writeOp{kind: opAppendStep, generation: next, step: step}); err != nil {
		return TraceDetail{}, err
	}
	detail, ok, err := s.catalog.getTrace(ctx, tx, receipt.TraceID)
	if err != nil {
		return TraceDetail{}, err
	}
	if !ok || len(detail.Steps) != 1 {
		return TraceDetail{}, errors.New("audit clear receipt missing")
	}
	if err := tx.Commit(); err != nil {
		return TraceDetail{}, err
	}
	// The committed catalogue remains authoritative if closing or unlinking
	// a retired file fails. A later prune or reopen retries the cleanup.
	s.generation = next
	ids := make([]string, 0, len(s.segments))
	for _, segment := range s.segments {
		ids = append(ids, segment.id)
	}
	_ = s.detachSegments(ids)
	_ = conn.Close()
	_ = s.cleanupOrphans()
	return detail, nil
}

func checkpointSegment(ctx context.Context, conn *sql.Conn) (err error) {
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

func (s *segmentedStore) setRetention(ctx context.Context, days int, cutoff int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.pruneBefore(ctx, cutoff); err != nil {
		return err
	}
	conn, err := s.reserveSegmentWrite(ctx, s.catalog)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_, err = conn.ExecContext(ctx, `INSERT INTO audit_meta (k, v) VALUES ('retention_days', ?)
		ON CONFLICT(k) DO UPDATE SET v = excluded.v`, days)
	return err
}

func (s *segmentedStore) prune(now time.Time, retention time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pruneBefore(context.Background(), now.Add(-retention).UnixMilli())
}

func (s *segmentedStore) pruneBefore(ctx context.Context, cutoff int64) (int64, error) {
	var deleted int64
	var retired []string
	var partial []*store
	for _, segment := range s.segments {
		var first, last, gapLast, perfFirst, perfLast, sessionFirst, sessionLast sql.NullInt64
		if err := segment.readDB.QueryRowContext(ctx, `SELECT
			(SELECT MIN(created_ms) FROM audit_traces), (SELECT MAX(created_ms) FROM audit_traces),
			(SELECT MAX(ended_ms) FROM audit_gaps),
			(SELECT MIN(at_ms) FROM audit_perf_samples), (SELECT MAX(at_ms) FROM audit_perf_samples),
			(SELECT MIN(at_ms) FROM audit_perf_sessions), (SELECT MAX(at_ms) FROM audit_perf_sessions)`,
		).Scan(&first, &last, &gapLast, &perfFirst, &perfLast, &sessionFirst, &sessionLast); err != nil {
			return 0, err
		}
		fullyExpired := (!last.Valid || last.Int64 < cutoff) && (!gapLast.Valid || gapLast.Int64 < cutoff) &&
			(!perfLast.Valid || perfLast.Int64 < cutoff) && (!sessionLast.Valid || sessionLast.Int64 < cutoff)
		if fullyExpired && (last.Valid || gapLast.Valid || perfLast.Valid || sessionLast.Valid || segment != s.segments[len(s.segments)-1]) {
			var traces int64
			if err := segment.readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_traces`).Scan(&traces); err != nil {
				return 0, err
			}
			retired = append(retired, segment.id)
			deleted += traces
		} else if first.Valid && first.Int64 < cutoff || gapLast.Valid ||
			perfFirst.Valid && perfFirst.Int64 < cutoff || sessionFirst.Valid && sessionFirst.Int64 < cutoff {
			partial = append(partial, segment.store)
		}
	}
	if err := s.retireSegments(retired); err != nil {
		return deleted, err
	}
	for _, file := range partial {
		count, err := s.prunePartial(ctx, file, cutoff)
		deleted += count
		if err != nil {
			return deleted, err
		}
	}
	count, err := s.prunePartial(ctx, s.catalog, cutoff)
	if len(retired) == 0 {
		err = errors.Join(err, s.cleanupOrphans())
	}
	return deleted + count, err
}

func (s *segmentedStore) prunePartial(ctx context.Context, file *store, cutoff int64) (int64, error) {
	var expired bool
	if err := file.readDB.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM audit_traces WHERE created_ms < ?) OR
		EXISTS(SELECT 1 FROM audit_gaps WHERE ended_ms < ?) OR
		EXISTS(SELECT 1 FROM audit_perf_samples WHERE at_ms < ?) OR
		EXISTS(SELECT 1 FROM audit_perf_sessions WHERE at_ms < ?)`,
		cutoff, cutoff, cutoff, cutoff).Scan(&expired); err != nil || !expired {
		return 0, err
	}
	var deleted int64
	const batchSize = 64
	for _, query := range []string{
		`DELETE FROM audit_traces WHERE trace_id IN (SELECT trace_id FROM audit_traces WHERE created_ms < ? ORDER BY created_ms LIMIT ?)`,
		`DELETE FROM audit_gaps WHERE id IN (SELECT id FROM audit_gaps WHERE ended_ms < ? ORDER BY ended_ms LIMIT ?)`,
		`DELETE FROM audit_perf_samples WHERE id IN (SELECT id FROM audit_perf_samples WHERE at_ms < ? ORDER BY at_ms LIMIT ?)`,
		`DELETE FROM audit_perf_sessions WHERE id IN (SELECT id FROM audit_perf_sessions WHERE at_ms < ? ORDER BY at_ms LIMIT ?)`,
	} {
		for {
			conn, err := s.reserveSegmentWrite(ctx, file)
			if err != nil {
				return deleted, err
			}
			res, err := conn.ExecContext(ctx, query, cutoff, batchSize)
			_ = conn.Close()
			if err != nil {
				return deleted, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return deleted, err
			}
			deleted += n
			if n < batchSize {
				break
			}
		}
	}
	return deleted, nil
}

// ExportBatch reads one bounded input batch. The SQLite snapshot ends before
// the caller serializes the results or writes them to its destination.
func (r *Recorder) ExportBatch(ctx context.Context, generation int64, q ListQuery) ([]TraceDetail, string, error) {
	if generation == 0 || generation != r.Generation() {
		return nil, "", ErrGenerationChanged
	}
	details, next, err := r.st.export(ctx, generation, q)
	if generation != r.Generation() {
		return nil, "", ErrGenerationChanged
	}
	return details, next, err
}
