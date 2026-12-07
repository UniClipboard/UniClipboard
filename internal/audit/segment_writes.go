package audit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"
)

const (
	defaultSegmentBytes int64 = 16 << 20
	catalogReserveBytes int64 = 2 << 20
)

var errAuditDiskCap = errors.New("audit disk capacity reached")

func (s *segmentedStore) segmentLimit() int64 {
	return min(defaultSegmentBytes, s.maxDiskByte/4)
}

// applyBatch returns the committed prefix. A later failure must never cause an
// already committed step or gap to be retried against another file.
func (s *segmentedStore) applyBatch(ops []writeOp) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	readers := s.readers()
	var batch segmentBatch
	defer func() { batch.rollback() }()
	committed := 0
	for i, input := range ops {
		if input.generation != s.generation {
			continue
		}
		op := input
		dest, id, updatedCommitted, updatedReaders, err := s.resolveBatchDest(ctx, &batch, readers, &op, i, committed)
		committed, readers = updatedCommitted, updatedReaders
		if err != nil {
			return committed, err
		}
		if dest == nil {
			continue
		}
		if err := normalizeSegmentOp(ctx, readers, &op, id); err != nil {
			return committed, err
		}
		if dest != batch.file {
			if err := batch.commit(readers); err != nil {
				return committed, err
			}
			committed = i
			if err := batch.begin(ctx, s, dest, readers); err != nil {
				return committed, err
			}
		}
		if err := dest.applyOpTx(batch.tx, op); err != nil {
			return committed, err
		}
	}
	if err := batch.commit(readers); err != nil {
		return committed, err
	}
	return len(ops), nil
}

func (s *segmentedStore) resolveBatchDest(
	ctx context.Context,
	batch *segmentBatch,
	readers []segmentReader,
	op *writeOp,
	index int,
	committed int,
) (*store, string, int, []segmentReader, error) {
	if op.kind == opUpsertTrace && op.ensureHistory {
		_, existing, err := historySegment(ctx, readers, op.generation, op.trace.HistoryID)
		if err != nil || existing.id != "" {
			return nil, "", committed, readers, err
		}
	}
	id, owner, err := resolveSegmentReference(ctx, readers, op.generation, op.associatedTraceID())
	if err != nil {
		return nil, "", committed, readers, err
	}
	if owner != nil {
		return owner, id, committed, readers, nil
	}
	if op.kind != opUpsertTrace && op.kind != opRecordGap && op.kind != opPerfSample && op.kind != opPerfSession {
		return nil, "", committed, readers, nil
	}
	if batch.active == nil {
		// Open and publish new files outside an existing write transaction.
		if err := batch.commit(readers); err != nil {
			return nil, "", committed, readers, err
		}
		committed = index
		batch.active, err = s.writableSegment(time.Now())
		if err != nil {
			return nil, "", committed, readers, err
		}
		readers = s.readers()
	}
	return batch.active, id, committed, readers, nil
}

type segmentBatch struct {
	active *store
	file   *store
	conn   *sql.Conn
	tx     *sql.Tx
}

func (b *segmentBatch) begin(ctx context.Context, s *segmentedStore, file *store, readers []segmentReader) error {
	conn, err := s.reserveSegmentWrite(ctx, file)
	if err != nil {
		return err
	}
	b.conn = conn
	b.tx, err = conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	b.file = file
	for i := range readers {
		if readers[i].file == file {
			readers[i].db = b.tx
			break
		}
	}
	return nil
}

func (b *segmentBatch) commit(readers []segmentReader) error {
	if b.tx == nil {
		return nil
	}
	for i := range readers {
		if readers[i].file == b.file {
			readers[i].db = b.file.readDB
			break
		}
	}
	err := b.tx.Commit()
	_ = b.conn.Close()
	b.file, b.conn, b.tx = nil, nil, nil
	return err
}

func (b *segmentBatch) rollback() {
	if b.tx != nil {
		_ = b.tx.Rollback()
	}
	if b.conn != nil {
		_ = b.conn.Close()
	}
}

func resolveSegmentReference(ctx context.Context, readers []segmentReader, generation int64, ref string) (string, *store, error) {
	if ref == "" {
		return "", nil, nil
	}
	refGen, id, kind := parseTraceRef(ref)
	if refGen != 0 && refGen != generation {
		return "", nil, nil
	}
	if kind == "@history" {
		owner, trace, err := historySegment(ctx, readers, generation, id)
		return trace.id, owner, err
	}
	if refGen == 0 {
		id = ref
	}
	for _, reader := range slices.Backward(readers) {
		var found bool
		err := reader.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit_traces
			WHERE trace_id = ? AND generation = ?)`, id, generation).Scan(&found)
		if err != nil || found {
			return id, reader.file, err
		}
	}
	return id, nil, nil
}

func normalizeSegmentOp(ctx context.Context, readers []segmentReader, op *writeOp, id string) error {
	parent := func(ref *string) error {
		// Direct IDs remain weak links even after their segment expires.
		if generation, _, _ := parseTraceRef(*ref); generation == 0 {
			return nil
		}
		value, _, err := resolveSegmentReference(ctx, readers, op.generation, *ref)
		*ref = value
		return err
	}
	switch op.kind {
	case opUpsertTrace:
		return parent(&op.trace.ParentTraceID)
	case opUpdateTrace:
		op.traceUpdate.TraceID = id
		return parent(&op.traceUpdate.ParentTraceID)
	case opAppendStep:
		op.step.TraceID = id
		if op.step.Meta != nil {
			meta := *op.step.Meta
			if err := parent(&meta.ParentTraceID); err != nil {
				return err
			}
			if err := parent(&meta.ChildTraceID); err != nil {
				return err
			}
			op.step.Meta = &meta
		}
	case opUpsertAttempt:
		op.attempt.TraceID = id
	case opUpsertTarget:
		op.target.TraceID = id
	case opMarkIncomplete:
		op.traceID = id
	}
	return nil
}

func (s *segmentedStore) reuseLatestSegment(now time.Time) (*store, bool, error) {
	if len(s.segments) == 0 {
		return nil, false, nil
	}
	latest := s.segments[len(s.segments)-1]
	latestDay := time.UnixMilli(latest.createdMs).UTC().Truncate(24 * time.Hour)
	if !latestDay.Equal(now.UTC().Truncate(24 * time.Hour)) {
		return nil, false, nil
	}
	threshold := s.segmentLimit() * 3 / 4
	if latest.diskBytes() < threshold {
		return latest.store, true, nil
	}
	// A growing WAL is not itself a reason to create a new file if
	// the existing segment can checkpoint and keep admitting writes.
	var logical int64
	if err := latest.readDB.QueryRow(`SELECT page_size * page_count FROM pragma_page_size(), pragma_page_count()`).Scan(&logical); err != nil {
		return nil, false, err
	}
	if logical >= threshold {
		return nil, false, nil
	}
	conn, err := s.reserveSegmentWrite(context.Background(), latest.store)
	if err != nil {
		return nil, false, err
	}
	err = checkpointSegment(context.Background(), conn)
	_ = conn.Close()
	if err != nil {
		return nil, false, errors.Join(errAuditDiskCap, err)
	}
	return latest.store, true, nil
}

func (s *segmentedStore) writableSegment(now time.Time) (*store, error) {
	if reused, ok, err := s.reuseLatestSegment(now); err != nil || ok {
		return reused, err
	}
	// Reserve one active segment and one full-segment journal before admitting
	// a new file. Retiring oldest files also keeps the catalogue scan bounded.
	for {
		bytes, err := s.measureDiskBytes()
		if err != nil {
			return nil, err
		}
		if len(s.segments) < 128 && bytes+2*s.segmentLimit()+catalogReserveBytes <= s.maxDiskByte {
			break
		}
		if len(s.segments) == 0 {
			return nil, errAuditDiskCap
		}
		if err := s.retireSegments([]string{s.segments[0].id}); err != nil {
			return nil, err
		}
	}
	segment, err := s.createSegment(now)
	if err != nil {
		return nil, err
	}
	return segment.store, nil
}

// reserveSegmentWrite bounds dirty pages using a per-file main page ceiling.
// With spilling disabled, a WAL commit writes each changed page at most once.
// Reserve checkpoint expansion before counting space for those frames.
func (s *segmentedStore) reserveSegmentWrite(ctx context.Context, file *store) (*sql.Conn, error) {
	conn, err := file.writeDB.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.prepareSegmentWrite(ctx, file, conn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func (s *segmentedStore) prepareSegmentWrite(ctx context.Context, file *store, conn *sql.Conn) error {
	var pageSize, pageCount int64
	if err := conn.QueryRowContext(ctx, `SELECT page_size, page_count FROM pragma_page_size(), pragma_page_count()`).Scan(&pageSize, &pageCount); err != nil {
		return err
	}
	pageCeiling := max(pageCount, s.segmentLimit()/pageSize)
	if file == s.catalog {
		pageCeiling = max(pageCount, catalogReserveBytes/(4*pageSize))
	}
	var actualCeiling int64
	if err := conn.QueryRowContext(ctx, `PRAGMA max_page_count = `+strconv.FormatInt(pageCeiling, 10)).Scan(&actualCeiling); err != nil {
		return err
	}
	if actualCeiling != pageCeiling {
		return fmt.Errorf("could not set audit segment page ceiling to %d", pageCeiling)
	}
	for _, query := range []string{`PRAGMA cache_spill = OFF`, `PRAGMA temp_store = MEMORY`} {
		if _, err := conn.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	frameSize := pageSize + 24
	frames := pageCeiling + 1 + (64<<10)/frameSize
	reserve := 32 + frames*frameSize + (1+frames/4000)*(32<<10)
	projected := func(mainBytes int64) (int64, error) {
		total, err := s.measureDiskBytes()
		if err != nil {
			return 0, err
		}
		physicalMainBytes, err := auditFileBytes(file.path)
		// A checkpoint can extend the main file before it truncates the WAL.
		return total + max(0, mainBytes-physicalMainBytes), err
	}
	limit := s.maxDiskByte
	if file != s.catalog {
		limit -= catalogReserveBytes
	}
	before, err := projected(pageCeiling * pageSize)
	if err != nil {
		return err
	}
	if before+reserve <= limit {
		return nil
	}
	checkpointBytes, err := projected(pageCount * pageSize)
	if err != nil {
		return err
	}
	if checkpointBytes > limit {
		return errAuditDiskCap
	}
	if err := checkpointSegment(ctx, conn); err != nil {
		return errors.Join(errAuditDiskCap, err)
	}
	after, err := projected(pageCeiling * pageSize)
	if err != nil {
		return err
	}
	if after+reserve > limit {
		return errAuditDiskCap
	}
	return nil
}
