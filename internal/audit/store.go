package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/sqldb"
)

const auditSchema = `
CREATE TABLE IF NOT EXISTS audit_meta (
	k TEXT PRIMARY KEY,
	v TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_traces (
	trace_id TEXT PRIMARY KEY,
	generation INTEGER NOT NULL DEFAULT 1,
	kind TEXT NOT NULL,
	origin TEXT NOT NULL,
	entry_type TEXT NOT NULL DEFAULT '',
	history_id TEXT NOT NULL DEFAULT '',
	parent_trace_id TEXT NOT NULL DEFAULT '',
	request_id TEXT NOT NULL DEFAULT '',
	source_app_id TEXT NOT NULL DEFAULT '',
	source_app_name TEXT NOT NULL DEFAULT '',
	source_app_platform TEXT NOT NULL DEFAULT '',
	os_marker TEXT NOT NULL DEFAULT '',
	content_type TEXT NOT NULL DEFAULT '',
	size_bytes INTEGER NOT NULL DEFAULT -1,
	item_count INTEGER NOT NULL DEFAULT 0,
	impact TEXT NOT NULL DEFAULT 'local_only',
	primary_reason TEXT NOT NULL DEFAULT '',
	incomplete INTEGER NOT NULL DEFAULT 0,
	incomplete_reason TEXT NOT NULL DEFAULT '',
	created_ms INTEGER NOT NULL,
	updated_ms INTEGER NOT NULL,
	stage_capture TEXT NOT NULL DEFAULT 'unavailable',
	stage_processing TEXT NOT NULL DEFAULT 'unavailable',
	stage_commit TEXT NOT NULL DEFAULT 'unavailable',
	stage_sync TEXT NOT NULL DEFAULT 'unavailable',
	stage_use TEXT NOT NULL DEFAULT 'unavailable',
	stage_end TEXT NOT NULL DEFAULT 'unavailable',
	step_count INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_audit_traces_updated ON audit_traces(updated_ms DESC, trace_id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_traces_created ON audit_traces(created_ms DESC);
CREATE INDEX IF NOT EXISTS idx_audit_traces_history ON audit_traces(history_id) WHERE history_id != '';
CREATE INDEX IF NOT EXISTS idx_audit_traces_parent ON audit_traces(parent_trace_id) WHERE parent_trace_id != '';
CREATE INDEX IF NOT EXISTS idx_audit_traces_impact ON audit_traces(impact, updated_ms DESC);
CREATE INDEX IF NOT EXISTS idx_audit_traces_reason ON audit_traces(primary_reason, updated_ms DESC) WHERE primary_reason != '';

CREATE TABLE IF NOT EXISTS audit_steps (
	trace_id TEXT NOT NULL REFERENCES audit_traces(trace_id) ON DELETE CASCADE,
	seq INTEGER NOT NULL,
	stage TEXT NOT NULL,
	step_type TEXT NOT NULL,
	status TEXT NOT NULL,
	at_ms INTEGER NOT NULL,
	duration_ms INTEGER NOT NULL DEFAULT -1,
	actor_id TEXT NOT NULL DEFAULT '',
	attempt_id TEXT NOT NULL DEFAULT '',
	operation_id TEXT NOT NULL DEFAULT '',
	reason_code TEXT NOT NULL DEFAULT '',
	meta_json TEXT NOT NULL DEFAULT '{}',
	PRIMARY KEY (trace_id, seq)
);

CREATE TABLE IF NOT EXISTS audit_attempts (
	attempt_id TEXT PRIMARY KEY,
	trace_id TEXT NOT NULL REFERENCES audit_traces(trace_id) ON DELETE CASCADE,
	request_id TEXT NOT NULL DEFAULT '',
	operation_id TEXT NOT NULL DEFAULT '',
	trigger TEXT NOT NULL DEFAULT 'auto',
	disposition TEXT NOT NULL DEFAULT 'queued',
	reason_code TEXT NOT NULL DEFAULT '',
	started_ms INTEGER NOT NULL,
	finished_ms INTEGER NOT NULL DEFAULT 0,
	in_flight INTEGER NOT NULL DEFAULT 1
);

CREATE INDEX IF NOT EXISTS idx_audit_attempts_trace ON audit_attempts(trace_id, started_ms ASC);
CREATE INDEX IF NOT EXISTS idx_audit_attempts_op ON audit_attempts(operation_id) WHERE operation_id != '';

CREATE TABLE IF NOT EXISTS audit_targets (
	attempt_id TEXT NOT NULL REFERENCES audit_attempts(attempt_id) ON DELETE CASCADE,
	trace_id TEXT NOT NULL REFERENCES audit_traces(trace_id) ON DELETE CASCADE,
	target_id TEXT NOT NULL,
	target_kind TEXT NOT NULL DEFAULT 'device',
	backend_id TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'queued',
	receipt_stage TEXT NOT NULL DEFAULT '',
	p2p_outcome TEXT NOT NULL DEFAULT '',
	relay_outcome TEXT NOT NULL DEFAULT '',
	reason_code TEXT NOT NULL DEFAULT '',
	updated_ms INTEGER NOT NULL,
	PRIMARY KEY (attempt_id, target_id, backend_id)
);

CREATE INDEX IF NOT EXISTS idx_audit_targets_trace ON audit_targets(trace_id);
CREATE INDEX IF NOT EXISTS idx_audit_targets_target ON audit_targets(target_id, trace_id);

CREATE TABLE IF NOT EXISTS audit_gaps (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	started_ms INTEGER NOT NULL,
	ended_ms INTEGER NOT NULL,
	reason TEXT NOT NULL,
	dropped_count INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_audit_gaps_ended ON audit_gaps(ended_ms DESC);
`

type store struct {
	path        string
	writeDB     *sql.DB
	readDB      *sql.DB
	maxSteps    int
	maxMetaByte int
	maxDiskByte int64
	retention   time.Duration
}

func openStore(path string, maxSteps, maxMetaByte int, maxDiskByte int64, retention time.Duration) (*store, error) {
	wdb, err := sql.Open(sqldb.Driver, "file:"+path+sqldb.WriteOptions)
	if err != nil {
		return nil, err
	}
	wdb.SetMaxOpenConns(1)
	if _, err := wdb.Exec(auditSchema); err != nil {
		_ = wdb.Close()
		return nil, err
	}
	if _, err := wdb.Exec(`INSERT OR IGNORE INTO audit_meta(k, v) VALUES ('generation', '1'), ('schema_version', '1')`); err != nil {
		_ = wdb.Close()
		return nil, err
	}

	s := &store{
		path:        path,
		writeDB:     wdb,
		maxSteps:    maxSteps,
		maxMetaByte: maxMetaByte,
		maxDiskByte: maxDiskByte,
		retention:   retention,
	}
	if err := s.recoverInFlightOnRestart(time.Now().UnixMilli()); err != nil {
		_ = wdb.Close()
		return nil, err
	}

	rdb, err := sql.Open(sqldb.Driver, "file:"+path+sqldb.SearchOptions)
	if err != nil {
		_ = wdb.Close()
		return nil, err
	}
	rdb.SetMaxOpenConns(4)
	s.readDB = rdb
	return s, nil
}

func (s *store) Close() error {
	var err1, err2 error
	if s.readDB != nil {
		err1 = s.readDB.Close()
	}
	if s.writeDB != nil {
		err2 = s.writeDB.Close()
	}
	return errors.Join(err1, err2)
}

// recoverInFlightOnRestart transitions any persisted in-flight steps or attempts
// from a previous process lifetime to "unknown" and marks their traces incomplete.
func (s *store) recoverInFlightOnRestart(nowMs int64) error {
	tx, err := s.writeDB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Mark traces that have in-flight attempts or in-flight steps.
	if _, err := tx.Exec(`
		UPDATE audit_traces
		SET incomplete = 1,
		    incomplete_reason = CASE WHEN incomplete_reason = '' THEN 'service_restart' ELSE incomplete_reason END,
		    stage_sync = CASE WHEN stage_sync = 'pending' THEN 'unknown' ELSE stage_sync END,
		    impact = CASE WHEN impact = 'pending' THEN 'unknown' ELSE impact END,
		    updated_ms = CASE WHEN updated_ms < ? THEN ? ELSE updated_ms END
		WHERE trace_id IN (
			SELECT DISTINCT trace_id FROM audit_attempts WHERE in_flight = 1
			UNION
			SELECT DISTINCT trace_id FROM audit_steps WHERE status = 'in_flight'
		)
	`, nowMs, nowMs); err != nil {
		return err
	}

	if _, err := tx.Exec(`
		UPDATE audit_targets
		SET status = 'unknown', updated_ms = ?
		WHERE attempt_id IN (SELECT attempt_id FROM audit_attempts WHERE in_flight = 1)
		  AND status IN ('queued', 'sending')
	`, nowMs); err != nil {
		return err
	}

	if _, err := tx.Exec(`
		UPDATE audit_attempts
		SET in_flight = 0,
		    disposition = CASE WHEN disposition IN ('queued', '') THEN 'unknown' ELSE disposition END,
		    reason_code = CASE WHEN reason_code = '' THEN 'service_restart' ELSE reason_code END,
		    finished_ms = CASE WHEN finished_ms = 0 THEN ? ELSE finished_ms END
		WHERE in_flight = 1
	`, nowMs); err != nil {
		return err
	}

	if _, err := tx.Exec(`
		UPDATE audit_steps
		SET status = 'unknown',
		    reason_code = CASE WHEN reason_code = '' THEN 'service_restart' ELSE reason_code END
		WHERE status = 'in_flight'
	`); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *store) diskBytes() int64 {
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if fi, err := os.Stat(s.path + suffix); err == nil {
			total += fi.Size()
		}
	}
	return total
}

func (s *store) generation(ctx context.Context) int64 {
	var v string
	if err := s.readDB.QueryRowContext(ctx, `SELECT v FROM audit_meta WHERE k = 'generation'`).Scan(&v); err != nil {
		return 1
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 {
		return 1
	}
	return n
}

func (s *store) applyBatch(ops []writeOp) error {
	if len(ops) == 0 {
		return nil
	}
	tx, err := s.writeDB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, op := range ops {
		if err := s.applyOpTx(tx, op); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *store) applyOpTx(tx *sql.Tx, op writeOp) error {
	switch op.kind {
	case opUpsertTrace:
		t := op.trace
		if t.TraceID == "" {
			return nil
		}
		_, err := tx.Exec(`
			INSERT INTO audit_traces (
				trace_id, generation, kind, origin, entry_type, history_id, parent_trace_id, request_id,
				source_app_id, source_app_name, source_app_platform, os_marker,
				content_type, size_bytes, item_count, impact, primary_reason,
				incomplete, incomplete_reason, created_ms, updated_ms,
				stage_capture, stage_processing, stage_commit, stage_sync, stage_use, stage_end, step_count
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
			ON CONFLICT(trace_id) DO UPDATE SET
				history_id = CASE WHEN excluded.history_id != '' THEN excluded.history_id ELSE audit_traces.history_id END,
				parent_trace_id = CASE WHEN excluded.parent_trace_id != '' THEN excluded.parent_trace_id ELSE audit_traces.parent_trace_id END,
				content_type = CASE WHEN excluded.content_type != '' THEN excluded.content_type ELSE audit_traces.content_type END,
				size_bytes = CASE WHEN excluded.size_bytes >= 0 THEN excluded.size_bytes ELSE audit_traces.size_bytes END,
				item_count = CASE WHEN excluded.item_count > 0 THEN excluded.item_count ELSE audit_traces.item_count END,
				impact = CASE WHEN excluded.impact != '' THEN excluded.impact ELSE audit_traces.impact END,
				primary_reason = CASE WHEN excluded.primary_reason != '' THEN excluded.primary_reason ELSE audit_traces.primary_reason END,
				updated_ms = MAX(audit_traces.updated_ms, excluded.updated_ms),
				stage_capture = CASE WHEN excluded.stage_capture != '' AND excluded.stage_capture != 'unavailable' THEN excluded.stage_capture ELSE audit_traces.stage_capture END,
				stage_processing = CASE WHEN excluded.stage_processing != '' AND excluded.stage_processing != 'unavailable' THEN excluded.stage_processing ELSE audit_traces.stage_processing END,
				stage_commit = CASE WHEN excluded.stage_commit != '' AND excluded.stage_commit != 'unavailable' THEN excluded.stage_commit ELSE audit_traces.stage_commit END,
				stage_sync = CASE WHEN excluded.stage_sync != '' AND excluded.stage_sync != 'unavailable' THEN excluded.stage_sync ELSE audit_traces.stage_sync END,
				stage_use = CASE WHEN excluded.stage_use != '' AND excluded.stage_use != 'unavailable' THEN excluded.stage_use ELSE audit_traces.stage_use END,
				stage_end = CASE WHEN excluded.stage_end != '' AND excluded.stage_end != 'unavailable' THEN excluded.stage_end ELSE audit_traces.stage_end END
		`,
			t.TraceID, 1, string(t.Kind), t.Origin, t.EntryType, t.HistoryID, t.ParentTraceID, t.RequestID,
			t.SourceAppID, t.SourceAppName, t.SourceAppPlatform, t.OSMarker,
			t.ContentType, t.SizeBytes, t.ItemCount, string(t.Impact), t.PrimaryReason,
			boolToInt(t.Incomplete), t.IncompleteReason, t.CreatedMs, t.UpdatedMs,
			stageOrUnavailable(t.Stages.Capture),
			stageOrUnavailable(t.Stages.Processing),
			stageOrUnavailable(t.Stages.Commit),
			stageOrUnavailable(t.Stages.Sync),
			stageOrUnavailable(t.Stages.Use),
			stageOrUnavailable(t.Stages.End),
		)
		return err

	case opUpdateTrace:
		u := op.traceUpdate
		if u.TraceID == "" {
			return nil
		}
		_, err := tx.Exec(`
			UPDATE audit_traces SET
				history_id = CASE WHEN ? != '' THEN ? ELSE history_id END,
				parent_trace_id = CASE WHEN ? != '' THEN ? ELSE parent_trace_id END,
				impact = CASE WHEN ? != '' THEN ? ELSE impact END,
				primary_reason = CASE WHEN ? != '' THEN ? ELSE primary_reason END,
				incomplete = CASE WHEN ? != 0 THEN 1 ELSE incomplete END,
				incomplete_reason = CASE WHEN ? != '' AND incomplete_reason = '' THEN ? ELSE incomplete_reason END,
				stage_capture = CASE WHEN ? != '' THEN ? ELSE stage_capture END,
				stage_processing = CASE WHEN ? != '' THEN ? ELSE stage_processing END,
				stage_commit = CASE WHEN ? != '' THEN ? ELSE stage_commit END,
				stage_sync = CASE WHEN ? != '' THEN ? ELSE stage_sync END,
				stage_use = CASE WHEN ? != '' THEN ? ELSE stage_use END,
				stage_end = CASE WHEN ? != '' THEN ? ELSE stage_end END,
				updated_ms = MAX(updated_ms, ?)
			WHERE trace_id = ?
		`,
			u.HistoryID, u.HistoryID,
			u.ParentTraceID, u.ParentTraceID,
			string(u.Impact), string(u.Impact),
			u.PrimaryReason, u.PrimaryReason,
			boolToInt(u.Incomplete),
			u.IncompleteReason, u.IncompleteReason,
			string(u.StageCapture), string(u.StageCapture),
			string(u.StageProcessing), string(u.StageProcessing),
			string(u.StageCommit), string(u.StageCommit),
			string(u.StageSync), string(u.StageSync),
			string(u.StageUse), string(u.StageUse),
			string(u.StageEnd), string(u.StageEnd),
			u.UpdatedMs,
			u.TraceID,
		)
		return err

	case opAppendStep:
		st := op.step
		if st.TraceID == "" {
			return nil
		}
		var count int
		err := tx.QueryRow(`SELECT step_count FROM audit_traces WHERE trace_id = ?`, st.TraceID).Scan(&count)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if count >= s.maxSteps {
			_, err = tx.Exec(`
				UPDATE audit_traces
				SET incomplete = 1,
				    incomplete_reason = CASE WHEN incomplete_reason = '' THEN 'step_limit' ELSE incomplete_reason END,
				    updated_ms = MAX(updated_ms, ?)
				WHERE trace_id = ?
			`, st.AtMs, st.TraceID)
			return err
		}
		metaJSON := "{}"
		truncated := false
		if st.Meta != nil {
			metaJSON, truncated = st.Meta.Encode(s.maxMetaByte)
		}
		nextSeq := count + 1
		if _, err := tx.Exec(`
			INSERT INTO audit_steps (
				trace_id, seq, stage, step_type, status, at_ms, duration_ms,
				actor_id, attempt_id, operation_id, reason_code, meta_json
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			st.TraceID, nextSeq, string(st.Stage), string(st.Type), string(st.Status),
			st.AtMs, st.DurationMs, st.ActorID, st.AttemptID, st.OperationID, st.ReasonCode, metaJSON,
		); err != nil {
			return err
		}
		incFlag := 0
		incReason := ""
		if truncated {
			incFlag = 1
			incReason = ReasonMetadataLimit
		}
		_, err = tx.Exec(`
			UPDATE audit_traces
			SET step_count = ?,
			    incomplete = CASE WHEN ? != 0 THEN 1 ELSE incomplete END,
			    incomplete_reason = CASE WHEN ? != '' AND incomplete_reason = '' THEN ? ELSE incomplete_reason END,
			    updated_ms = MAX(updated_ms, ?)
			WHERE trace_id = ?
		`, nextSeq, incFlag, incReason, incReason, st.AtMs, st.TraceID)
		return err

	case opUpsertAttempt:
		a := op.attempt
		if a.AttemptID == "" || a.TraceID == "" {
			return nil
		}
		_, err := tx.Exec(`
			INSERT INTO audit_attempts (
				attempt_id, trace_id, request_id, operation_id, trigger,
				disposition, reason_code, started_ms, finished_ms, in_flight
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(attempt_id) DO UPDATE SET
				operation_id = CASE WHEN excluded.operation_id != '' THEN excluded.operation_id ELSE audit_attempts.operation_id END,
				disposition = CASE WHEN excluded.disposition != '' THEN excluded.disposition ELSE audit_attempts.disposition END,
				reason_code = CASE WHEN excluded.reason_code != '' THEN excluded.reason_code ELSE audit_attempts.reason_code END,
				finished_ms = CASE WHEN excluded.finished_ms > 0 THEN excluded.finished_ms ELSE audit_attempts.finished_ms END,
				in_flight = excluded.in_flight
		`,
			a.AttemptID, a.TraceID, a.RequestID, a.OperationID, a.Trigger,
			a.Disposition, a.ReasonCode, a.StartedMs, a.FinishedMs, boolToInt(a.InFlight),
		)
		return err

	case opUpsertTarget:
		tg := op.target
		if tg.AttemptID == "" || tg.TraceID == "" || tg.TargetID == "" {
			return nil
		}
		// Preserve separate P2P and Relay route outcomes (never overwrite a confirmed
		// Relay upload when P2P later completes delivery) and retain highest verified
		// receipt stage.
		var curReceipt, curP2P, curRelay string
		err := tx.QueryRow(`
			SELECT receipt_stage, p2p_outcome, relay_outcome
			FROM audit_targets
			WHERE attempt_id = ? AND target_id = ? AND backend_id = ?
		`, tg.AttemptID, tg.TargetID, tg.BackendID).Scan(&curReceipt, &curP2P, &curRelay)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		mergedReceipt := mergeReceiptStage(ReceiptStage(curReceipt), tg.ReceiptStage)
		mergedP2P := mergeRouteOutcome(RouteOutcome(curP2P), tg.P2POutcome)
		mergedRelay := mergeRouteOutcome(RouteOutcome(curRelay), tg.RelayOutcome)

		_, err = tx.Exec(`
			INSERT INTO audit_targets (
				attempt_id, trace_id, target_id, target_kind, backend_id,
				status, receipt_stage, p2p_outcome, relay_outcome, reason_code, updated_ms
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(attempt_id, target_id, backend_id) DO UPDATE SET
				status = CASE WHEN excluded.status != '' THEN excluded.status ELSE audit_targets.status END,
				receipt_stage = ?,
				p2p_outcome = ?,
				relay_outcome = ?,
				reason_code = CASE WHEN excluded.reason_code != '' THEN excluded.reason_code ELSE audit_targets.reason_code END,
				updated_ms = MAX(audit_targets.updated_ms, excluded.updated_ms)
		`,
			tg.AttemptID, tg.TraceID, tg.TargetID, tg.TargetKind, tg.BackendID,
			tg.Status, string(mergedReceipt), string(mergedP2P), string(mergedRelay), tg.ReasonCode, tg.UpdatedMs,
			string(mergedReceipt), string(mergedP2P), string(mergedRelay),
		)
		return err

	case opMarkIncomplete:
		if op.traceID == "" {
			return nil
		}
		_, err := tx.Exec(`
			UPDATE audit_traces
			SET incomplete = 1,
			    incomplete_reason = CASE WHEN incomplete_reason = '' THEN ? ELSE incomplete_reason END,
			    updated_ms = MAX(updated_ms, ?)
			WHERE trace_id = ?
		`, NormalizeReason(op.reason), op.atMs, op.traceID)
		return err

	case opRecordGap:
		g := op.gap
		_, err := tx.Exec(`
			INSERT INTO audit_gaps (started_ms, ended_ms, reason, dropped_count)
			VALUES (?, ?, ?, ?)
		`, g.StartedMs, g.EndedMs, NormalizeReason(g.Reason), g.DroppedCount)
		return err
	}
	return nil
}

func receiptRank(r ReceiptStage) int {
	switch r {
	case ReceiptRemoteReceived, ReceiptRemoteDiscarded:
		return 3
	case ReceiptRelayStored:
		return 2
	case ReceiptLocalWritten:
		return 1
	default:
		return 0
	}
}

func mergeReceiptStage(cur, next ReceiptStage) ReceiptStage {
	if next == "" {
		return cur
	}
	if receiptRank(next) >= receiptRank(cur) {
		return next
	}
	return cur
}

func routeRank(r RouteOutcome) int {
	switch r {
	case RouteRemoteReceived, RouteRemoteDiscarded:
		return 4
	case RouteRelayStored:
		return 3
	case RouteLocalWritten:
		return 2
	case RouteFailed, RouteTimeout, RouteUnavailable, RouteCancelled:
		return 1
	case RouteAttempted:
		return 0
	default:
		return -1
	}
}

func mergeRouteOutcome(cur, next RouteOutcome) RouteOutcome {
	if next == "" {
		return cur
	}
	// Once relay_stored is confirmed, keep it visible unless upgraded to remote_received/remote_discarded.
	if cur == RouteRelayStored && routeRank(next) < routeRank(cur) {
		return cur
	}
	if routeRank(next) >= routeRank(cur) {
		return next
	}
	return cur
}

func (s *store) prune(now time.Time) (int64, error) {
	var deleted int64
	if s.retention > 0 {
		cutoffMs := now.Add(-s.retention).UnixMilli()
		res, err := s.writeDB.Exec(`DELETE FROM audit_traces WHERE created_ms < ?`, cutoffMs)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deleted += n
		}
		_, _ = s.writeDB.Exec(`DELETE FROM audit_gaps WHERE ended_ms < ?`, cutoffMs)
	}

	if s.maxDiskByte > 0 && s.diskBytes() > s.maxDiskByte {
		targetBytes := (s.maxDiskByte * 85) / 100
		for round := 0; round < 32 && s.diskBytes() > targetBytes; round++ {
			res, err := s.writeDB.Exec(`
				DELETE FROM audit_traces
				WHERE trace_id IN (
					SELECT trace_id FROM audit_traces ORDER BY updated_ms ASC, trace_id ASC LIMIT 256
				)
			`)
			if err != nil {
				return deleted, err
			}
			n, _ := res.RowsAffected()
			deleted += n
			if n == 0 {
				break
			}
			_, _ = s.writeDB.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		}
		if s.diskBytes() > s.maxDiskByte {
			_, _ = s.writeDB.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		}
	}
	return deleted, nil
}

func (s *store) findTraceByHistoryID(ctx context.Context, historyID string) (string, bool) {
	if historyID == "" {
		return "", false
	}
	var traceID string
	err := s.readDB.QueryRowContext(ctx, `
		SELECT trace_id FROM audit_traces
		WHERE history_id = ?
		ORDER BY created_ms ASC
		LIMIT 1
	`, historyID).Scan(&traceID)
	if err != nil {
		return "", false
	}
	return traceID, true
}

func (s *store) listGaps(ctx context.Context, limit int) ([]GapWindow, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT started_ms, ended_ms, reason, dropped_count
		FROM audit_gaps
		ORDER BY ended_ms DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []GapWindow
	for rows.Next() {
		var g GapWindow
		if err := rows.Scan(&g.StartedMs, &g.EndedMs, &g.Reason, &g.DroppedCount); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *store) listTraces(ctx context.Context, q ListQuery) ([]TraceSummary, string, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultPageLimit
	}
	if limit > MaxPageLimit {
		limit = MaxPageLimit
	}

	var where []string
	var args []any

	if q.SinceMs > 0 {
		where = append(where, "t.updated_ms >= ?")
		args = append(args, q.SinceMs)
	}
	if q.UntilMs > 0 {
		where = append(where, "t.updated_ms <= ?")
		args = append(args, q.UntilMs)
	}
	if q.Kind != "" {
		where = append(where, "t.kind = ?")
		args = append(args, string(q.Kind))
	}
	if q.TraceID != "" {
		where = append(where, "t.trace_id = ?")
		args = append(args, q.TraceID)
	}
	if q.HistoryID != "" {
		where = append(where, "t.history_id = ?")
		args = append(args, q.HistoryID)
	}
	if q.Origin != "" {
		where = append(where, "t.origin = ?")
		args = append(args, q.Origin)
	}
	if q.ContentType != "" {
		where = append(where, "t.content_type = ?")
		args = append(args, q.ContentType)
	}
	if q.Impact != "" {
		where = append(where, "t.impact = ?")
		args = append(args, string(q.Impact))
	}
	if q.ReasonCode != "" {
		where = append(where, "(t.primary_reason = ? OR EXISTS (SELECT 1 FROM audit_steps s WHERE s.trace_id = t.trace_id AND s.reason_code = ?))")
		args = append(args, q.ReasonCode, q.ReasonCode)
	}
	if q.TargetID != "" {
		where = append(where, "EXISTS (SELECT 1 FROM audit_targets tg WHERE tg.trace_id = t.trace_id AND tg.target_id = ?)")
		args = append(args, q.TargetID)
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		like := "%" + search + "%"
		where = append(where, `(
			t.trace_id LIKE ? OR
			t.history_id LIKE ? OR
			t.primary_reason LIKE ? OR
			t.source_app_id LIKE ? OR
			t.source_app_name LIKE ? OR
			EXISTS (SELECT 1 FROM audit_targets tg WHERE tg.trace_id = t.trace_id AND tg.target_id LIKE ?)
		)`)
		args = append(args, like, like, like, like, like, like)
	}
	if q.Cursor != "" {
		if cursorMs, cursorID, ok := parseCursor(q.Cursor); ok {
			where = append(where, "(t.updated_ms < ? OR (t.updated_ms = ? AND t.trace_id < ?))")
			args = append(args, cursorMs, cursorMs, cursorID)
		}
	}

	query := `
		SELECT
			t.trace_id, t.kind, t.origin, t.entry_type, t.history_id, t.parent_trace_id, t.request_id,
			t.source_app_id, t.source_app_name, t.source_app_platform, t.os_marker,
			t.content_type, t.size_bytes, t.item_count, t.impact, t.primary_reason,
			t.incomplete, t.incomplete_reason, t.created_ms, t.updated_ms,
			t.stage_capture, t.stage_processing, t.stage_commit, t.stage_sync, t.stage_use, t.stage_end,
			t.step_count,
			(SELECT COUNT(*) FROM audit_attempts a WHERE a.trace_id = t.trace_id)
		FROM audit_traces t
	`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY t.updated_ms DESC, t.trace_id DESC LIMIT ?"
	args = append(args, limit+1)

	rows, err := s.readDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = rows.Close() }()

	traces := make([]TraceSummary, 0, min(limit, 32))
	for rows.Next() {
		var tr TraceSummary
		var inc int
		if err := rows.Scan(
			&tr.TraceID, &tr.Kind, &tr.Origin, &tr.EntryType, &tr.HistoryID, &tr.ParentTraceID, &tr.RequestID,
			&tr.SourceAppID, &tr.SourceAppName, &tr.SourceAppPlatform, &tr.OSMarker,
			&tr.ContentType, &tr.SizeBytes, &tr.ItemCount, &tr.Impact, &tr.PrimaryReason,
			&inc, &tr.IncompleteReason, &tr.CreatedMs, &tr.UpdatedMs,
			&tr.Stages.Capture, &tr.Stages.Processing, &tr.Stages.Commit, &tr.Stages.Sync, &tr.Stages.Use, &tr.Stages.End,
			&tr.StepCount, &tr.AttemptCount,
		); err != nil {
			return nil, "", err
		}
		tr.Incomplete = inc != 0
		traces = append(traces, tr)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	var nextCursor string
	if len(traces) > limit {
		traces = traces[:limit]
		last := traces[len(traces)-1]
		nextCursor = formatCursor(last.UpdatedMs, last.TraceID)
	}

	// Populate distinct target IDs for the returned page in one bounded query.
	if len(traces) > 0 {
		if err := s.fillTargetIDs(ctx, traces); err != nil {
			return nil, "", err
		}
	}
	return traces, nextCursor, nil
}

func (s *store) fillTargetIDs(ctx context.Context, traces []TraceSummary) error {
	placeholders := make([]string, len(traces))
	args := make([]any, len(traces))
	index := make(map[string]int, len(traces))
	for i, tr := range traces {
		placeholders[i] = "?"
		args[i] = tr.TraceID
		index[tr.TraceID] = i
	}
	rows, err := s.readDB.QueryContext(ctx,
		`SELECT DISTINCT trace_id, target_id FROM audit_targets WHERE trace_id IN (`+strings.Join(placeholders, ",")+`) ORDER BY trace_id, target_id`,
		args...,
	)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var tid, targetID string
		if err := rows.Scan(&tid, &targetID); err != nil {
			return err
		}
		if idx, ok := index[tid]; ok {
			traces[idx].TargetIDs = append(traces[idx].TargetIDs, targetID)
		}
	}
	return rows.Err()
}

func (s *store) getTrace(ctx context.Context, traceID string) (TraceDetail, bool, error) {
	var tr TraceSummary
	var inc int
	err := s.readDB.QueryRowContext(ctx, `
		SELECT
			trace_id, kind, origin, entry_type, history_id, parent_trace_id, request_id,
			source_app_id, source_app_name, source_app_platform, os_marker,
			content_type, size_bytes, item_count, impact, primary_reason,
			incomplete, incomplete_reason, created_ms, updated_ms,
			stage_capture, stage_processing, stage_commit, stage_sync, stage_use, stage_end,
			step_count
		FROM audit_traces
		WHERE trace_id = ?
	`, traceID).Scan(
		&tr.TraceID, &tr.Kind, &tr.Origin, &tr.EntryType, &tr.HistoryID, &tr.ParentTraceID, &tr.RequestID,
		&tr.SourceAppID, &tr.SourceAppName, &tr.SourceAppPlatform, &tr.OSMarker,
		&tr.ContentType, &tr.SizeBytes, &tr.ItemCount, &tr.Impact, &tr.PrimaryReason,
		&inc, &tr.IncompleteReason, &tr.CreatedMs, &tr.UpdatedMs,
		&tr.Stages.Capture, &tr.Stages.Processing, &tr.Stages.Commit, &tr.Stages.Sync, &tr.Stages.Use, &tr.Stages.End,
		&tr.StepCount,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return TraceDetail{}, false, nil
	}
	if err != nil {
		return TraceDetail{}, false, err
	}
	tr.Incomplete = inc != 0

	// Steps (bounded by MaxStepsPerTrace).
	stepRows, err := s.readDB.QueryContext(ctx, `
		SELECT seq, stage, step_type, status, at_ms, duration_ms, actor_id, attempt_id, operation_id, reason_code, meta_json
		FROM audit_steps
		WHERE trace_id = ?
		ORDER BY seq ASC
		LIMIT ?
	`, traceID, s.maxSteps)
	if err != nil {
		return TraceDetail{}, false, err
	}
	defer func() { _ = stepRows.Close() }()

	steps := make([]StepRecord, 0, min(tr.StepCount, 16))
	for stepRows.Next() {
		var st StepRecord
		var metaJSON string
		if err := stepRows.Scan(
			&st.Seq, &st.Stage, &st.Type, &st.Status, &st.AtMs, &st.DurationMs,
			&st.ActorID, &st.AttemptID, &st.OperationID, &st.ReasonCode, &metaJSON,
		); err != nil {
			return TraceDetail{}, false, err
		}
		if metaJSON != "" && metaJSON != "{}" {
			var m StepMeta
			if json.Unmarshal([]byte(metaJSON), &m) == nil {
				st.Meta = &m
			}
		}
		steps = append(steps, st)
	}
	if err := stepRows.Err(); err != nil {
		return TraceDetail{}, false, err
	}

	// Attempts and per-target outcomes.
	attRows, err := s.readDB.QueryContext(ctx, `
		SELECT attempt_id, request_id, operation_id, trigger, disposition, reason_code, started_ms, finished_ms, in_flight
		FROM audit_attempts
		WHERE trace_id = ?
		ORDER BY started_ms ASC, attempt_id ASC
	`, traceID)
	if err != nil {
		return TraceDetail{}, false, err
	}
	defer func() { _ = attRows.Close() }()

	var attempts []AttemptRecord
	attIndex := make(map[string]int)
	for attRows.Next() {
		var a AttemptRecord
		var inFlight int
		if err := attRows.Scan(
			&a.AttemptID, &a.RequestID, &a.OperationID, &a.Trigger,
			&a.Disposition, &a.ReasonCode, &a.StartedMs, &a.FinishedMs, &inFlight,
		); err != nil {
			return TraceDetail{}, false, err
		}
		a.InFlight = inFlight != 0
		attIndex[a.AttemptID] = len(attempts)
		attempts = append(attempts, a)
	}
	if err := attRows.Err(); err != nil {
		return TraceDetail{}, false, err
	}
	tr.AttemptCount = len(attempts)

	if len(attempts) > 0 {
		tRows, err := s.readDB.QueryContext(ctx, `
			SELECT attempt_id, target_id, target_kind, backend_id, status, receipt_stage, p2p_outcome, relay_outcome, reason_code, updated_ms
			FROM audit_targets
			WHERE trace_id = ?
			ORDER BY target_id ASC, backend_id ASC
		`, traceID)
		if err != nil {
			return TraceDetail{}, false, err
		}
		defer func() { _ = tRows.Close() }()

		seenTargets := make(map[string]struct{})
		for tRows.Next() {
			var attID string
			var tg TargetRecord
			if err := tRows.Scan(
				&attID, &tg.TargetID, &tg.TargetKind, &tg.BackendID, &tg.Status,
				&tg.ReceiptStage, &tg.P2POutcome, &tg.RelayOutcome, &tg.ReasonCode, &tg.UpdatedMs,
			); err != nil {
				return TraceDetail{}, false, err
			}
			if idx, ok := attIndex[attID]; ok {
				attempts[idx].Targets = append(attempts[idx].Targets, tg)
			}
			if _, ok := seenTargets[tg.TargetID]; !ok {
				seenTargets[tg.TargetID] = struct{}{}
				tr.TargetIDs = append(tr.TargetIDs, tg.TargetID)
			}
		}
		if err := tRows.Err(); err != nil {
			return TraceDetail{}, false, err
		}
		slices.Sort(tr.TargetIDs)
	}

	// Child traces (e.g. Action results).
	var children []string
	cRows, err := s.readDB.QueryContext(ctx, `
		SELECT trace_id FROM audit_traces WHERE parent_trace_id = ? ORDER BY created_ms ASC LIMIT 64
	`, traceID)
	if err == nil {
		defer func() { _ = cRows.Close() }()
		for cRows.Next() {
			var cid string
			if cRows.Scan(&cid) == nil {
				children = append(children, cid)
			}
		}
	}

	return TraceDetail{
		Trace:         tr,
		Steps:         steps,
		Attempts:      attempts,
		ChildTraceIDs: children,
	}, true, nil
}

func formatCursor(updatedMs int64, traceID string) string {
	return fmt.Sprintf("%d:%s", updatedMs, traceID)
}

func parseCursor(c string) (int64, string, bool) {
	msStr, id, ok := strings.Cut(c, ":")
	if !ok || id == "" {
		return 0, "", false
	}
	ms, err := strconv.ParseInt(msStr, 10, 64)
	if err != nil {
		return 0, "", false
	}
	return ms, id, true
}

func stageOrUnavailable(s StageState) string {
	if s == "" {
		return string(StageUnavailable)
	}
	return string(s)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
