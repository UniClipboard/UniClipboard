package audit

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/uniclipboard/unic/engine/api"
)

// segmentReader pairs the shared query implementation with the connection or
// transaction for one file. The caller holds the catalogue read lock.
type segmentReader struct {
	file *store
	db   queryReader
}

func (s *segmentedStore) readers() []segmentReader {
	readers := make([]segmentReader, 0, len(s.segments)+1)
	readers = append(readers, segmentReader{file: s.catalog, db: s.catalog.readDB})
	for _, segment := range s.segments {
		readers = append(readers, segmentReader{file: segment.store, db: segment.readDB})
	}
	return readers
}

func beginSegmentReads(ctx context.Context, readers []segmentReader) ([]segmentReader, func(), error) {
	transactions := make([]*sql.Tx, 0, len(readers))
	closeReads := func() {
		for _, tx := range transactions {
			_ = tx.Rollback()
		}
	}
	for i := range readers {
		tx, err := readers[i].file.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			closeReads()
			return nil, nil, err
		}
		transactions = append(transactions, tx)
		readers[i].db = tx
	}
	return readers, closeReads, nil
}

func (s *segmentedStore) list(ctx context.Context, q ListQuery) ([]TraceSummary, string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return listSegmentPage(ctx, s.readers(), q, 0)
}

func listSegmentPage(ctx context.Context, readers []segmentReader, q ListQuery, generation int64) ([]TraceSummary, string, error) {
	limit := clampPageLimit(q.Limit)
	orderTime := func(trace TraceSummary) int64 {
		if generation > 0 {
			return trace.CreatedMs
		}
		return trace.UpdatedMs
	}
	traces := make([]TraceSummary, 0, limit)
	more := false
	for _, reader := range readers {
		part, next, err := reader.file.listTraces(ctx, reader.db, q, generation)
		if err != nil {
			return nil, "", err
		}
		traces = append(traces, part...)
		more = more || next != ""
	}
	slices.SortFunc(traces, func(a, b TraceSummary) int {
		if order := cmp.Compare(orderTime(b), orderTime(a)); order != 0 {
			return order
		}
		return cmp.Compare(b.TraceID, a.TraceID)
	})
	seen := make(map[string]struct{}, len(traces))
	unique := traces[:0]
	for _, trace := range traces {
		if _, exists := seen[trace.TraceID]; !exists {
			seen[trace.TraceID] = struct{}{}
			unique = append(unique, trace)
		}
	}
	more = more || len(unique) > limit
	if !more || len(unique) == 0 {
		return unique, "", nil
	}
	unique = unique[:min(limit, len(unique))]
	last := unique[len(unique)-1]
	return unique, formatCursor(orderTime(last), last.TraceID), nil
}

func (s *segmentedStore) detail(ctx context.Context, id string) (TraceDetail, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	readers, closeReads, err := beginSegmentReads(ctx, s.readers())
	if err != nil {
		return TraceDetail{}, false, err
	}
	defer closeReads()
	return readSegmentDetail(ctx, readers, id)
}

type segmentTraceKey struct {
	id      string
	created int64
}

func compareSegmentTraceKeys(a, b segmentTraceKey) int {
	if order := cmp.Compare(a.created, b.created); order != 0 {
		return order
	}
	return cmp.Compare(a.id, b.id)
}

func readSegmentDetail(ctx context.Context, readers []segmentReader, id string) (TraceDetail, bool, error) {
	var detail TraceDetail
	var found bool
	for _, reader := range readers {
		record, ok, err := reader.file.getTrace(ctx, reader.db, id)
		if err != nil {
			return TraceDetail{}, false, err
		}
		if ok {
			detail, found = record, true
			break
		}
	}
	if !found {
		return TraceDetail{}, false, nil
	}
	var children []segmentTraceKey
	for _, reader := range readers {
		if detail.Trace.ParentTraceID != "" && !detail.ParentTraceAvailable {
			err := reader.db.QueryRowContext(ctx,
				`SELECT EXISTS(SELECT 1 FROM audit_traces WHERE trace_id = ?)`, detail.Trace.ParentTraceID,
			).Scan(&detail.ParentTraceAvailable)
			if err != nil {
				return TraceDetail{}, false, err
			}
		}
		part, err := readSegmentChildren(ctx, reader.db, id)
		if err != nil {
			return TraceDetail{}, false, err
		}
		children = append(children, part...)
	}
	slices.SortFunc(children, compareSegmentTraceKeys)
	seen := make(map[string]struct{}, len(children))
	for _, child := range children {
		if _, exists := seen[child.id]; exists {
			continue
		}
		if len(detail.ChildTraceIDs) == maxDetailChildren {
			markDetailLimit(&detail.Trace)
			break
		}
		seen[child.id] = struct{}{}
		detail.ChildTraceIDs = append(detail.ChildTraceIDs, child.id)
	}
	return detail, true, nil
}

func readSegmentChildren(ctx context.Context, db queryReader, id string) ([]segmentTraceKey, error) {
	rows, err := db.QueryContext(ctx, `SELECT trace_id, created_ms FROM audit_traces
		WHERE parent_trace_id = ? AND parent_trace_id != ''
		ORDER BY created_ms ASC, trace_id ASC LIMIT ?`, id, maxDetailChildren+1)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var children []segmentTraceKey
	for rows.Next() {
		var child segmentTraceKey
		if err := rows.Scan(&child.id, &child.created); err != nil {
			return nil, err
		}
		children = append(children, child)
	}
	return children, rows.Err()
}

func (s *segmentedStore) export(ctx context.Context, generation int64, q ListQuery) ([]TraceDetail, string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if generation != s.generation {
		return nil, "", ErrGenerationChanged
	}
	readers, closeReads, err := beginSegmentReads(ctx, s.readers())
	if err != nil {
		return nil, "", err
	}
	defer closeReads()
	q.Limit = 8
	traces, next, err := listSegmentPage(ctx, readers, q, generation)
	if err != nil {
		return nil, "", err
	}
	details := make([]TraceDetail, 0, len(traces))
	for _, trace := range traces {
		detail, ok, err := readSegmentDetail(ctx, readers, trace.TraceID)
		if err != nil {
			return nil, "", err
		}
		if ok {
			details = append(details, detail)
		}
	}
	return details, next, nil
}

func (s *segmentedStore) gaps(ctx context.Context, limit int) ([]api.AuditGapWindow, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 {
		limit = 20
	}
	var gaps []api.AuditGapWindow
	for _, reader := range s.readers() {
		part, err := reader.file.listGaps(ctx, limit)
		if err != nil {
			return nil, err
		}
		gaps = append(gaps, part...)
	}
	slices.SortStableFunc(gaps, func(a, b api.AuditGapWindow) int { return cmp.Compare(b.EndedMs, a.EndedMs) })
	return gaps[:min(limit, len(gaps))], nil
}

func (s *segmentedStore) findHistory(ctx context.Context, id string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, trace, err := historySegment(ctx, s.readers(), s.generation, id)
	return trace.id, err == nil && trace.id != ""
}

func historySegment(ctx context.Context, readers []segmentReader, generation int64, id string) (*store, segmentTraceKey, error) {
	var owner *store
	var earliest segmentTraceKey
	for _, reader := range readers {
		var current segmentTraceKey
		err := reader.db.QueryRowContext(ctx, `SELECT trace_id, created_ms FROM audit_traces
			WHERE history_id = ? AND history_id != '' AND generation = ?
			ORDER BY created_ms ASC, trace_id ASC LIMIT 1`, id, generation).Scan(&current.id, &current.created)
		if err == nil {
			if earliest.id == "" || compareSegmentTraceKeys(current, earliest) < 0 {
				owner, earliest = reader.file, current
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, segmentTraceKey{}, err
		}
	}
	return owner, earliest, nil
}
