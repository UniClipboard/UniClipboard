package audit

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	maxPerfEntries   = 1024
	maxPerfJSONBytes = 128 << 10
	maxPerfPage      = 2048
)

var (
	perfIDPattern       = regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-z][a-z0-9_-]*)+$`)
	perfOpaqueIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	// ErrPerfCursorExpired means the segment referenced by a page cursor was retired.
	ErrPerfCursorExpired = errors.New("performance page cursor expired")
)

// PerfEntry is one process or plugin reading. Name is intentionally never
// persisted: plugin display names are not part of the audit privacy allowlist.
type PerfEntry struct {
	ID              string  `json:"id"`
	Name            string  `json:"-"`
	Runtime         string  `json:"runtime"`
	PID             int     `json:"pid,omitempty"`
	Running         bool    `json:"running"`
	Sampled         bool    `json:"sampled"`
	CPUValid        bool    `json:"cpu_valid"`
	CPUPercent      float64 `json:"cpu_percent"`
	MemorySupported bool    `json:"memory_supported"`
	MemoryBytes     uint64  `json:"memory_bytes"`
	MemoryBasis     string  `json:"memory_basis,omitempty"`
	Calls           uint64  `json:"calls,omitempty"`
}

// PerfSample is one retained sampling or lifecycle event from an Engine run.
// ElapsedNs is the platform boot elapsed clock, or zero when unavailable.
type PerfSample struct {
	Generation          int64       `json:"-"`
	RunID               string      `json:"run_id"`
	Seq                 uint64      `json:"seq"`
	AtMs                int64       `json:"at_ms"`
	ElapsedNs           int64       `json:"elapsed_ns"`
	GoElapsedNs         int64       `json:"go_elapsed_ns"`
	Kind                string      `json:"kind"`
	GUIAbsent           bool        `json:"gui_absent"`
	BackgroundSessionID string      `json:"background_session_id,omitempty"`
	Entries             []PerfEntry `json:"entries"`
}

// PerfSession is an immutable start or end marker for one GUI-free interval.
// QueryPerfSessions returns the latest marker for each retained session.
type PerfSession struct {
	Generation       int64  `json:"-"`
	SessionID        string `json:"session_id"`
	RunID            string `json:"run_id"`
	Status           string `json:"status"`
	StartedAtMs      int64  `json:"started_at_ms"`
	EndedAtMs        int64  `json:"ended_at_ms"`
	DurationMs       int64  `json:"duration_ms"`
	StartedElapsedNs int64  `json:"started_elapsed_ns"`
	EndedElapsedNs   int64  `json:"ended_elapsed_ns"`
	RecordedAtMs     int64  `json:"-"`
}

type perfSampleWrite struct {
	PerfSample
	entriesJSON string
}

func applyPerfOpTx(tx *sql.Tx, op writeOp) error {
	if op.kind == opPerfSample {
		p := op.perfSample
		_, err := tx.Exec(`INSERT OR IGNORE INTO audit_perf_samples
			(generation, run_id, seq, at_ms, elapsed_ns, go_elapsed_ns, kind, gui_absent, background_session_id, entries_json)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, op.generation, p.RunID, p.Seq,
			p.AtMs, p.ElapsedNs, p.GoElapsedNs, p.Kind, boolToInt(p.GUIAbsent), p.BackgroundSessionID, p.entriesJSON)
		return err
	}
	p := op.perfSession
	atMs := p.StartedAtMs
	if p.Status != "active" {
		atMs = p.EndedAtMs
	}
	if p.RecordedAtMs > 0 {
		atMs = p.RecordedAtMs
	}
	_, err := tx.Exec(`INSERT INTO audit_perf_sessions
		(generation, session_id, run_id, status, started_ms, ended_ms, duration_ms,
		 started_elapsed_ns, ended_elapsed_ns, at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, op.generation, p.SessionID, p.RunID,
		p.Status, p.StartedAtMs, p.EndedAtMs, p.DurationMs,
		p.StartedElapsedNs, p.EndedElapsedNs, atMs)
	return err
}

func sanitizePerfID(id string) string {
	id = SanitizeToken(id, 128)
	if !perfIDPattern.MatchString(id) {
		return ""
	}
	return id
}

func (r *Recorder) rejectPerfMetadata() bool {
	if r == nil {
		return false
	}
	r.stateMu.Lock()
	r.recordDroppedLocked([]writeOp{{kind: opPerfSample, generation: r.Generation()}}, time.Now().UnixMilli(), ReasonMetadataLimit)
	r.stateMu.Unlock()
	return false
}

// RecordPerfSample enqueues a bounded raw sample without blocking the caller.
// False means the sample was invalid, the queue was full, or the recorder closed.
func (r *Recorder) RecordPerfSample(sample PerfSample) bool {
	if r == nil || sample.AtMs <= 0 || sample.RunID == "" || sample.Seq == 0 || len(sample.Entries) > maxPerfEntries {
		return r.rejectPerfMetadata()
	}
	sample.RunID = SanitizeToken(sample.RunID, 64)
	sample.BackgroundSessionID = SanitizeToken(sample.BackgroundSessionID, 64)
	if !perfOpaqueIDPattern.MatchString(sample.RunID) ||
		sample.BackgroundSessionID != "" && !perfOpaqueIDPattern.MatchString(sample.BackgroundSessionID) {
		return r.rejectPerfMetadata()
	}
	sample.Kind = sanitizeEnum(sample.Kind, "tick", "start", "stop", "boundary")
	if sample.Kind == "" {
		sample.Kind = "tick"
	}
	if sample.ElapsedNs < 0 {
		sample.ElapsedNs = 0
	}
	if sample.GoElapsedNs < 0 {
		sample.GoElapsedNs = 0
	}
	entries := make([]PerfEntry, 0, len(sample.Entries))
	for _, entry := range sample.Entries {
		entry.ID = sanitizePerfID(entry.ID)
		entry.Runtime = sanitizeEnum(entry.Runtime, "core", "proc", "lua", "builtin")
		if entry.MemoryBasis != "" {
			entry.MemoryBasis = sanitizeEnum(entry.MemoryBasis, "private_working_set", "phys_footprint", "pss")
		}
		entry.Name = ""
		if entry.ID == "" || entry.Runtime == "" {
			return r.rejectPerfMetadata()
		}
		if entry.PID < 0 {
			entry.PID = 0
		}
		if math.IsNaN(entry.CPUPercent) || math.IsInf(entry.CPUPercent, 0) || entry.CPUPercent < 0 {
			entry.CPUPercent = 0
			entry.CPUValid = false
		}
		entries = append(entries, entry)
	}
	encoded, err := json.Marshal(entries)
	if err != nil || len(encoded) > maxPerfJSONBytes {
		return r.rejectPerfMetadata()
	}
	sample.Entries = nil
	return r.enqueue(writeOp{
		kind: opPerfSample, generation: sample.Generation,
		perfSample: perfSampleWrite{PerfSample: sample, entriesJSON: string(encoded)},
	})
}

// RecordPerfSession enqueues a GUI-free interval marker.
func (r *Recorder) RecordPerfSession(session PerfSession) bool {
	if r == nil || session.SessionID == "" || session.RunID == "" || session.StartedAtMs <= 0 {
		return r.rejectPerfMetadata()
	}
	session.SessionID = SanitizeToken(session.SessionID, 64)
	session.RunID = SanitizeToken(session.RunID, 64)
	if !perfOpaqueIDPattern.MatchString(session.SessionID) || !perfOpaqueIDPattern.MatchString(session.RunID) {
		return r.rejectPerfMetadata()
	}
	session.Status = sanitizeEnum(session.Status, "active", "completed", "interrupted")
	if session.Status == "" {
		return r.rejectPerfMetadata()
	}
	if session.Status == "active" {
		session.EndedAtMs = 0
		session.DurationMs = 0
		session.EndedElapsedNs = 0
	} else {
		if session.EndedAtMs < session.StartedAtMs {
			session.EndedAtMs = session.StartedAtMs
		}
		if session.DurationMs < 0 {
			session.DurationMs = 0
		}
	}
	if session.StartedElapsedNs < 0 {
		session.StartedElapsedNs = 0
	}
	if session.EndedElapsedNs < 0 {
		session.EndedElapsedNs = 0
	}
	return r.enqueue(writeOp{kind: opPerfSession, generation: session.Generation, perfSession: session})
}

type perfCursor struct {
	SegmentID string `json:"s"`
	RowID     int64  `json:"r"`
}

func encodePerfCursor(c perfCursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodePerfCursor(raw string) (perfCursor, error) {
	if raw == "" {
		return perfCursor{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(b) > 256 {
		return perfCursor{}, ErrPerfCursorExpired
	}
	var c perfCursor
	if json.Unmarshal(b, &c) != nil || c.SegmentID == "" || c.RowID < 1 {
		return perfCursor{}, ErrPerfCursorExpired
	}
	return c, nil
}

// QueryPerfSamples returns raw samples in durable insertion order. Time
// filtering is inclusive; insertion order preserves same-ms events and
// per-run sequence even if the system wall clock moved backward.
func (r *Recorder) QueryPerfSamples(ctx context.Context, sinceMs, untilMs int64, afterCursor string, limit int) ([]PerfSample, string, error) {
	out := make([]PerfSample, 0, min(max(1, limit), maxPerfPage))
	next, err := r.VisitPerfSamplePage(ctx, sinceMs, untilMs, afterCursor, limit, func(sample PerfSample) error {
		sample.Entries = slices.Clone(sample.Entries)
		out = append(out, sample)
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return out, next, nil
}

// VisitPerfSamplePage decodes one sample at a time in durable insertion order.
// The visitor runs while the page holds a segment read lock. It must not call
// the recorder. Entries may be reused as soon as the visitor returns.
func (r *Recorder) VisitPerfSamplePage(ctx context.Context, sinceMs, untilMs int64, afterCursor string, limit int, visit func(PerfSample) error) (string, error) {
	if r == nil || sinceMs < 0 || untilMs < sinceMs {
		return "", errors.New("invalid performance sample query")
	}
	cursor, err := decodePerfCursor(afterCursor)
	if err != nil {
		return "", err
	}
	limit = min(max(1, limit), maxPerfPage)
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	segmentIndex := 0
	if cursor.SegmentID != "" {
		segmentIndex = -1
		for i, segment := range r.st.segments {
			if segment.id == cursor.SegmentID {
				segmentIndex = i
				break
			}
		}
		if segmentIndex < 0 {
			return "", ErrPerfCursorExpired
		}
	}
	var count int
	var last perfCursor
	for i := segmentIndex; i < len(r.st.segments) && count < limit; i++ {
		segment := r.st.segments[i]
		afterID := int64(0)
		if segment.id == cursor.SegmentID {
			afterID = cursor.RowID
		}
		err := readPerfSegmentPage(ctx, segment.readDB, r.st.generation,
			sinceMs, untilMs, afterID, limit-count, func(row storedPerfSample) error {
				count++
				last = perfCursor{SegmentID: segment.id, RowID: row.id}
				return visit(row.sample)
			})
		if err != nil {
			return "", err
		}
	}
	if count == limit {
		return encodePerfCursor(last), nil
	}
	return "", nil
}

type storedPerfSample struct {
	id     int64
	sample PerfSample
}

type perfRowScanner interface {
	Scan(...any) error
}

func scanPerfSample(scanner perfRowScanner, entries []PerfEntry) (storedPerfSample, error) {
	var row storedPerfSample
	var guiAbsent int
	var payload string
	sample := &row.sample
	if err := scanner.Scan(&row.id, &sample.RunID, &sample.Seq, &sample.AtMs,
		&sample.ElapsedNs, &sample.GoElapsedNs, &sample.Kind, &guiAbsent, &sample.BackgroundSessionID, &payload); err != nil {
		return storedPerfSample{}, err
	}
	sample.GUIAbsent = guiAbsent != 0
	clear(entries[:cap(entries)])
	sample.Entries = entries[:0]
	if err := json.Unmarshal([]byte(payload), &sample.Entries); err != nil {
		return storedPerfSample{}, err
	}
	return row, nil
}

func readPerfSegmentPage(ctx context.Context, db *sql.DB, generation, sinceMs, untilMs, afterID int64, limit int, visit func(storedPerfSample) error) (err error) {
	rows, err := db.QueryContext(ctx, `SELECT id, run_id, seq, at_ms, elapsed_ns, go_elapsed_ns,
		kind, gui_absent, background_session_id, entries_json FROM audit_perf_samples
		WHERE generation = ? AND at_ms >= ? AND at_ms <= ? AND id > ?
		ORDER BY id LIMIT ?`, generation, sinceMs, untilMs, afterID, limit)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var entries []PerfEntry
	for rows.Next() {
		row, err := scanPerfSample(rows, entries)
		if err != nil {
			return err
		}
		if err := visit(row); err != nil {
			return err
		}
		entries = row.sample.Entries
	}
	return rows.Err()
}

// QueryPerfSampleBefore returns the retained sample with the latest stored
// timestamp strictly before beforeMs. A tied timestamp picks the last
// insertion, including when its segment rotated.
func (r *Recorder) QueryPerfSampleBefore(ctx context.Context, beforeMs int64) (PerfSample, bool, error) {
	if r == nil || beforeMs < 0 {
		return PerfSample{}, false, errors.New("invalid performance baseline query")
	}
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	var latest storedPerfSample
	found := false
	for _, segment := range r.st.segments {
		row := segment.readDB.QueryRowContext(ctx, `SELECT id, run_id, seq, at_ms, elapsed_ns, go_elapsed_ns,
			kind, gui_absent, background_session_id, entries_json FROM audit_perf_samples
			WHERE generation = ? AND at_ms < ?
			ORDER BY at_ms DESC, id DESC LIMIT 1`, r.st.generation, beforeMs)
		candidate, err := scanPerfSample(row, nil)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return PerfSample{}, false, err
		}
		if !found || candidate.sample.AtMs >= latest.sample.AtMs {
			latest, found = candidate, true
		}
	}
	if !found {
		return PerfSample{}, false, nil
	}
	return latest.sample, true, nil
}

// QueryPerfRunSampleBeforeElapsed finds the latest retained sample from one
// Engine run before the selected monotonic position. It is independent of
// wall-clock corrections within that run.
func (r *Recorder) QueryPerfRunSampleBeforeElapsed(ctx context.Context, runID string, elapsedNs int64, useBoot bool) (PerfSample, bool, error) {
	if r == nil || runID == "" || elapsedNs < 0 {
		return PerfSample{}, false, errors.New("invalid performance run baseline query")
	}
	clockColumn := "go_elapsed_ns"
	if useBoot {
		clockColumn = "elapsed_ns"
	}
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	for _, segment := range slices.Backward(r.st.segments) {
		row := segment.readDB.QueryRowContext(ctx, `SELECT id, run_id, seq, at_ms, elapsed_ns, go_elapsed_ns,
			kind, gui_absent, background_session_id, entries_json FROM audit_perf_samples
			WHERE generation = ? AND run_id = ? AND `+clockColumn+` <= ?
			ORDER BY seq DESC LIMIT 1`, r.st.generation, runID, elapsedNs)
		candidate, err := scanPerfSample(row, nil)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return PerfSample{}, false, err
		}
		return candidate.sample, true, nil
	}
	return PerfSample{}, false, nil
}

// QueryPerfSessions returns retained GUI-free sessions that overlap the range.
// Startup recovery changes unmatched active markers to interrupted.
func (r *Recorder) QueryPerfSessions(ctx context.Context, sinceMs, untilMs int64, limit int) ([]PerfSession, error) {
	if r == nil || sinceMs < 0 || untilMs < sinceMs || limit < 0 {
		return nil, errors.New("invalid performance session query")
	}
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	latest, err := r.st.queryPerfSessionMarkers(ctx, untilMs)
	if err != nil {
		return nil, err
	}
	out := make([]PerfSession, 0, len(latest))
	for _, session := range latest {
		if session.EndedAtMs == 0 {
			session, err = r.st.finishOpenPerfSession(ctx, session, untilMs)
			if err != nil {
				return nil, err
			}
		}
		if min(session.EndedAtMs, untilMs) < sinceMs {
			continue
		}
		out = append(out, session)
	}
	slices.SortFunc(out, func(a, b PerfSession) int {
		if order := cmp.Compare(b.StartedAtMs, a.StartedAtMs); order != 0 {
			return order
		}
		return strings.Compare(b.SessionID, a.SessionID)
	})
	if limit > 0 {
		return out[:min(limit, len(out))], nil
	}
	return out, nil
}

func (s *segmentedStore) finishOpenPerfSession(ctx context.Context, session PerfSession, untilMs int64) (PerfSession, error) {
	if session.Status != "interrupted" {
		session.EndedAtMs = untilMs
		return session, nil
	}
	endAt, endElapsed, err := s.interruptedPerfSessionEnd(ctx, session)
	if err != nil {
		return PerfSession{}, err
	}
	session.EndedAtMs = endAt
	session.EndedElapsedNs = endElapsed
	session.DurationMs = max(0, endAt-session.StartedAtMs)
	if session.StartedElapsedNs > 0 && endElapsed >= session.StartedElapsedNs {
		session.DurationMs = (endElapsed - session.StartedElapsedNs) / 1e6
	}
	return session, nil
}

func (s *segmentedStore) queryPerfSessionMarkers(ctx context.Context, untilMs int64) (map[string]PerfSession, error) {
	latest := make(map[string]PerfSession)
	for _, segment := range s.segments {
		markers, err := readPerfSessionMarkers(ctx, segment.readDB, s.generation, untilMs)
		if err != nil {
			return nil, err
		}
		for _, marker := range markers {
			latest[marker.SessionID] = marker
		}
	}
	return latest, nil
}

func readPerfSessionMarkers(ctx context.Context, db *sql.DB, generation, untilMs int64) (_ []PerfSession, err error) {
	// Resolve each session's final status before clipping it to the requested
	// range. A completed marker may have been written after untilMs.
	rows, err := db.QueryContext(ctx, `SELECT session_id, run_id, status,
		started_ms, ended_ms, duration_ms, started_elapsed_ns, ended_elapsed_ns FROM audit_perf_sessions
		WHERE generation = ? AND started_ms <= ?
		ORDER BY id`, generation, untilMs)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var out []PerfSession
	for rows.Next() {
		var item PerfSession
		if err := rows.Scan(&item.SessionID, &item.RunID, &item.Status,
			&item.StartedAtMs, &item.EndedAtMs, &item.DurationMs,
			&item.StartedElapsedNs, &item.EndedElapsedNs); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *segmentedStore) interruptedPerfSessionEnd(ctx context.Context, session PerfSession) (int64, int64, error) {
	end := session.StartedAtMs
	var elapsed int64
	for _, segment := range s.segments {
		var lastAt, lastElapsed sql.NullInt64
		if err := segment.readDB.QueryRowContext(ctx,
			`SELECT at_ms, elapsed_ns FROM audit_perf_samples
			 WHERE background_session_id = ? ORDER BY id DESC LIMIT 1`,
			session.SessionID).Scan(&lastAt, &lastElapsed); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return 0, 0, err
		}
		if lastAt.Valid && lastElapsed.Valid {
			end = max(session.StartedAtMs, lastAt.Int64)
			elapsed = max(elapsed, lastElapsed.Int64)
		}
	}
	return end, elapsed, nil
}

// PerfPageSize is the largest supported raw-sample query page.
func PerfPageSize() int { return maxPerfPage }
