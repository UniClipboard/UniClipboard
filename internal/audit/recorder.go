package audit

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/engine/api"
)

type opKind uint8

const (
	opUpsertTrace opKind = iota + 1
	opUpdateTrace
	opAppendStep
	opUpsertAttempt
	opUpsertTarget
	opMarkIncomplete
	opRecordGap
	opFlush
	opPerfSample
	opPerfSession
)

type traceUpdate struct {
	TraceID string
	TraceUpdate
}

type stepInput struct {
	TraceID string
	StepRecord
}

type attemptInput struct {
	TraceID string
	AttemptRecord
}

type targetInput struct {
	AttemptID string
	TraceID   string
	TargetRecord
}

type writeOp struct {
	kind          opKind
	generation    int64
	ensureHistory bool
	trace         TraceSummary
	traceUpdate   traceUpdate
	step          stepInput
	attempt       attemptInput
	target        targetInput
	traceID       string
	reason        string
	atMs          int64
	gap           api.AuditGapWindow
	perfSample    perfSampleWrite
	perfSession   PerfSession
	flushDone     chan struct{}
}

func (op writeOp) associatedTraceID() string {
	switch op.kind {
	case opUpsertTrace:
		return op.trace.TraceID
	case opUpdateTrace:
		return op.traceUpdate.TraceID
	case opAppendStep:
		return op.step.TraceID
	case opUpsertAttempt:
		return op.attempt.TraceID
	case opUpsertTarget:
		return op.target.TraceID
	case opMarkIncomplete:
		return op.traceID
	default:
		return ""
	}
}

// Config configures a local audit Recorder. Zero values use 0047 defaults.
type Config struct {
	// DataDir contains the audit catalogue and data segments.
	DataDir string
	// MaxQueueLen defaults to DefaultMaxQueueLen (1024).
	MaxQueueLen int
	// MaxEventMetaBytes defaults to DefaultMaxEventMetaBytes (2048).
	MaxEventMetaBytes int
	// MaxStepsPerTrace defaults to DefaultMaxStepsPerTrace (128).
	MaxStepsPerTrace int
	// MaxDiskBytes defaults to DefaultMaxDiskBytes.
	MaxDiskBytes int64
	// Retention defaults to DefaultRetention (30 days).
	Retention time.Duration
	// OnChange is called non-blockingly after a batch commits.
	OnChange func()
	// BeforeWrite is an optional test hook invoked before each batch commit.
	// Returning an error simulates a write failure; blocking simulates a stalled writer.
	BeforeWrite func(ctx context.Context) error
}

// Recorder owns the single asynchronous audit writer and read-only query pool.
type Recorder struct {
	perfOpaqueIDPattern *regexp.Regexp
	perfIDPattern       *regexp.Regexp

	st          *segmentedStore
	ch          chan *writeOp
	management  chan func()
	queueCap    int
	retention   time.Duration
	generation  atomic.Int64
	maxDiskByte int64
	onChange    func()
	beforeWrite func(ctx context.Context) error

	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
	closed   atomic.Bool

	// Lightweight state for nonblocking overflow/error tracking.
	stateMu           sync.Mutex
	degraded          bool
	lastErrorReason   string
	droppedTotal      int64
	pendingGap        *api.AuditGapWindow
	pendingIncomplete map[string]string // traceID -> reason, bounded to 256
	writesSincePrune  int
}

// Open loads the audit catalogue and starts the single background writer.
func Open(cfg Config) (*Recorder, error) {
	if cfg.MaxQueueLen <= 0 {
		cfg.MaxQueueLen = DefaultMaxQueueLen
	}
	if cfg.MaxEventMetaBytes <= 0 {
		cfg.MaxEventMetaBytes = DefaultMaxEventMetaBytes
	}
	if cfg.MaxStepsPerTrace <= 0 {
		cfg.MaxStepsPerTrace = DefaultMaxStepsPerTrace
	}
	if cfg.MaxDiskBytes <= 0 {
		cfg.MaxDiskBytes = DefaultMaxDiskBytes
	}
	if cfg.Retention <= 0 {
		cfg.Retention = DefaultRetention
	}

	st, err := openSegmentedStore(cfg.DataDir, cfg.MaxStepsPerTrace, cfg.MaxEventMetaBytes, cfg.MaxDiskBytes)
	if err != nil {
		return nil, err
	}
	generation, retention, err := st.settings(cfg.Retention)
	if err != nil {
		_ = st.Close()
		return nil, err
	}

	r := &Recorder{
		perfOpaqueIDPattern: regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`),
		perfIDPattern:       regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-z][a-z0-9_-]*)+$`),

		st:                st,
		ch:                make(chan *writeOp, cfg.MaxQueueLen),
		management:        make(chan func()),
		queueCap:          cfg.MaxQueueLen,
		retention:         retention,
		maxDiskByte:       cfg.MaxDiskBytes,
		onChange:          cfg.OnChange,
		beforeWrite:       cfg.BeforeWrite,
		stopCh:            make(chan struct{}),
		doneCh:            make(chan struct{}),
		pendingIncomplete: make(map[string]string),
	}
	r.generation.Store(generation)
	go r.run()
	return r, nil
}

// Close stops the background writer (draining queued work briefly) and closes SQLite.
func (r *Recorder) Close() error {
	if r == nil {
		return nil
	}
	r.stopOnce.Do(func() {
		r.closed.Store(true)
		close(r.stopCh)
	})
	select {
	case <-r.doneCh:
	case <-time.After(3 * time.Second):
	}
	return r.st.Close()
}

// Flush waits until all previously enqueued operations have been processed by
// the writer goroutine, or until ctx is cancelled.
func (r *Recorder) Flush(ctx context.Context) error {
	if r == nil || r.closed.Load() {
		return nil
	}
	done := make(chan struct{})
	op := writeOp{kind: opFlush, flushDone: done}
	select {
	case r.ch <- &op:
	case <-r.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-done:
		return nil
	case <-r.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Recorder) enqueue(op writeOp) bool {
	if r == nil || r.closed.Load() {
		return false
	}
	refGeneration, _, _ := parseTraceRef(op.associatedTraceID())
	if refGeneration != 0 {
		op.generation = refGeneration
	}
	current := r.Generation()
	if op.generation == 0 {
		op.generation = current
	}
	if op.generation != current {
		return false
	}
	select {
	case r.ch <- &op:
		return true
	default:
		r.recordOverflow(op, time.Now().UnixMilli())
		return false
	}
}

func (r *Recorder) recordOverflow(op writeOp, nowMs int64) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if op.generation != r.Generation() {
		return
	}
	r.recordDroppedLocked([]writeOp{op}, nowMs, ReasonQueueOverflow)
}

func (r *Recorder) recordWriteFailure(ops []writeOp, nowMs int64, err error) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	reason := ReasonWriteError
	if errors.Is(err, errAuditDiskCap) {
		reason = ReasonDiskCap
	}
	r.recordDroppedLocked(ops, nowMs, reason)
}

func (r *Recorder) recordDroppedLocked(ops []writeOp, nowMs int64, reason string) {
	r.degraded = true
	r.lastErrorReason = reason
	var dropped int64
	for _, op := range ops {
		if op.kind == opFlush {
			continue
		}
		dropped++
		if tid := op.associatedTraceID(); tid != "" && len(r.pendingIncomplete) < 256 {
			if _, exists := r.pendingIncomplete[tid]; !exists {
				r.pendingIncomplete[tid] = reason
			}
		}
	}
	r.droppedTotal += dropped
	if r.pendingGap == nil {
		r.pendingGap = &api.AuditGapWindow{
			StartedMs:    nowMs,
			EndedMs:      nowMs,
			Reason:       reason,
			DroppedCount: dropped,
		}
	} else {
		r.pendingGap.EndedMs = nowMs
		r.pendingGap.DroppedCount += dropped
	}
}

func (r *Recorder) drainRecoveryOps(nowMs int64) []writeOp {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if r.pendingGap == nil && len(r.pendingIncomplete) == 0 {
		return nil
	}
	out := make([]writeOp, 0, len(r.pendingIncomplete)+1)
	if r.pendingGap != nil {
		out = append(out, writeOp{kind: opRecordGap, generation: r.Generation(), gap: *r.pendingGap})
		r.pendingGap = nil
	}
	for tid, reason := range r.pendingIncomplete {
		out = append(out, writeOp{kind: opMarkIncomplete, generation: r.Generation(), traceID: tid, reason: reason, atMs: nowMs})
	}
	clear(r.pendingIncomplete)
	return out
}

func (r *Recorder) restoreRecoveryOps(ops []writeOp) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	for _, op := range ops {
		switch op.kind {
		case opRecordGap:
			if r.pendingGap == nil {
				g := op.gap
				r.pendingGap = &g
			} else {
				if op.gap.StartedMs < r.pendingGap.StartedMs {
					r.pendingGap.StartedMs = op.gap.StartedMs
				}
				if op.gap.EndedMs > r.pendingGap.EndedMs {
					r.pendingGap.EndedMs = op.gap.EndedMs
				}
				r.pendingGap.DroppedCount += op.gap.DroppedCount
			}
		case opMarkIncomplete:
			if op.traceID != "" && len(r.pendingIncomplete) < 256 {
				r.pendingIncomplete[op.traceID] = op.reason
			}
		}
	}
}

func (r *Recorder) run() {
	defer close(r.doneCh)

	pruneTicker := time.NewTicker(5 * time.Minute)
	defer pruneTicker.Stop()

	const maxBatch = 64
	var batch []writeOp
	var flushes []chan struct{}

	addOp := func(op writeOp) {
		if op.kind == opFlush {
			flushes = append(flushes, op.flushDone)
		} else {
			batch = append(batch, op)
		}
	}

	flushBatch := func() {
		defer func() {
			for _, ch := range flushes {
				close(ch)
			}
			clear(flushes)
			flushes = flushes[:0]
			clear(batch)
			batch = batch[:0]
		}()

		generation := r.Generation()
		current := batch[:0]
		for _, op := range batch {
			if op.generation == generation {
				current = append(current, op)
			}
		}
		clear(batch[len(current):])
		batch = current
		nowMs := time.Now().UnixMilli()
		recovery := r.drainRecoveryOps(nowMs)
		if len(batch) == 0 && len(recovery) == 0 {
			return
		}

		combined := batch
		if len(recovery) != 0 {
			combined = recovery
			combined = append(combined, batch...)
		}

		var writeErr error
		committed := 0
		if r.beforeWrite != nil {
			ctx, cancel := context.WithCancel(context.Background())
			go func() {
				select {
				case <-r.stopCh:
					cancel()
				case <-ctx.Done():
				}
			}()
			writeErr = r.beforeWrite(ctx)
			cancel()
		}
		if writeErr == nil {
			committed, writeErr = r.st.applyBatch(combined)
		}

		if writeErr != nil {
			r.restoreRecoveryOps(recovery[min(committed, len(recovery)):])
			r.recordWriteFailure(batch[max(0, committed-len(recovery)):], nowMs, writeErr)
		} else {
			r.stateMu.Lock()
			if r.pendingGap == nil && len(r.pendingIncomplete) == 0 {
				r.degraded = false
			}
			r.writesSincePrune += len(batch)
			shouldPrune := r.writesSincePrune >= 256
			if shouldPrune {
				r.writesSincePrune = 0
			}
			r.stateMu.Unlock()

			if shouldPrune {
				_, _ = r.st.prune(time.Now(), r.retention)
			}
			if r.onChange != nil {
				notify := len(recovery) > 0
				for _, op := range batch {
					if op.kind != opPerfSample && op.kind != opPerfSession {
						notify = true
						break
					}
				}
				if notify {
					r.onChange()
				}
			}
		}
	}

	drainAvailable := func(first writeOp) {
		addOp(first)
		for len(batch) < maxBatch {
			select {
			case op := <-r.ch:
				addOp(*op)
			default:
				return
			}
		}
	}

	for {
		select {
		case op := <-r.ch:
			drainAvailable(*op)
			flushBatch()
		case manage := <-r.management:
			manage()
		case <-pruneTicker.C:
			_, _ = r.st.prune(time.Now(), r.retention)
		case <-r.stopCh:
			// Drain remaining queued items before exit.
			for {
				select {
				case op := <-r.ch:
					addOp(*op)
					if len(batch) >= maxBatch {
						flushBatch()
					}
				default:
					flushBatch()
					return
				}
			}
		}
	}
}

// UpsertTrace enqueues creation or update of a trace header.
func (r *Recorder) UpsertTrace(tr TraceSummary) {
	r.upsertTrace(tr, false)
}

// Generation returns the current audit generation for binding newly accepted work.
func (r *Recorder) Generation() int64 {
	if r == nil {
		return 0
	}
	return r.generation.Load()
}

// ResolveHistory enqueues association with the retained primary trace, or creates
// the supplied fallback when history predates its audit evidence. The returned
// reference is private to the recorder and can be used without SQLite reads.
func (r *Recorder) ResolveHistory(generation int64, fallback TraceSummary) string {
	ref := r.HistoryRef(generation, fallback.HistoryID)
	if ref == "" {
		return ""
	}
	fallback.Generation = generation
	fallback.TraceID = NewID("trc_")
	r.upsertTrace(fallback, true)
	return ref
}

// HistoryRef returns a generation-qualified reference to a retained primary trace.
// Operations addressed to a missing trace do not create a replacement.
func (r *Recorder) HistoryRef(generation int64, historyID string) string {
	return r.traceRef(generation, historyID, "@history:")
}

// TraceRef ties operations on a known trace ID to the generation that accepted it.
func (r *Recorder) TraceRef(generation int64, traceID string) string {
	return r.traceRef(generation, traceID, "@trace:")
}

func (r *Recorder) traceRef(generation int64, id, prefix string) string {
	id = SanitizeToken(id, MaxIDBytes)
	if generation == 0 || generation != r.Generation() || id == "" {
		return ""
	}
	return prefix + strconv.FormatInt(generation, 10) + ":" + id
}

func parseTraceRef(ref string) (int64, string, string) {
	prefix, rest, ok := strings.Cut(ref, ":")
	if !ok || prefix != "@history" && prefix != "@trace" {
		return 0, "", ""
	}
	gen, id, _ := strings.Cut(rest, ":")
	n, _ := strconv.ParseInt(gen, 10, 64)
	return n, id, prefix
}

func sanitizeTraceRef(ref string) string {
	if generation, id, prefix := parseTraceRef(ref); generation > 0 && id != "" {
		return prefix + ":" + strconv.FormatInt(generation, 10) + ":" + SanitizeToken(id, MaxIDBytes)
	}
	return SanitizeToken(ref, MaxIDBytes)
}

func (r *Recorder) upsertTrace(tr TraceSummary, ensureHistory bool) {
	if r == nil || tr.TraceID == "" {
		return
	}
	nowMs := time.Now().UnixMilli()
	if tr.CreatedMs == 0 {
		tr.CreatedMs = nowMs
	}
	if tr.UpdatedMs == 0 {
		tr.UpdatedMs = tr.CreatedMs
	}
	if tr.Kind == "" {
		tr.Kind = KindCopy
	}
	tr.TraceID = SanitizeToken(tr.TraceID, MaxIDBytes)
	tr.Origin = NormalizeOrigin(tr.Origin)
	tr.EntryType = SanitizeToken(tr.EntryType, 32)
	tr.HistoryID = SanitizeToken(tr.HistoryID, MaxIDBytes)
	tr.ParentTraceID = sanitizeTraceRef(tr.ParentTraceID)
	tr.RequestID = ""
	tr.SourceAppID = sourceAppID(tr.SourceAppID)
	tr.SourceAppName = ""
	tr.SourceAppPlatform = sanitizeEnum(tr.SourceAppPlatform, "darwin", "macos", "windows", "linux", "android", "ios")
	tr.OSMarker = NormalizeOSMarker(tr.OSMarker)
	tr.ContentType = NormalizeContentType(tr.ContentType)
	tr.PrimaryReason = NormalizeReason(tr.PrimaryReason)
	tr.IncompleteReason = NormalizeReason(tr.IncompleteReason)
	if tr.Impact == "" {
		tr.Impact = ImpactLocalOnly
	}
	r.enqueue(writeOp{kind: opUpsertTrace, generation: tr.Generation, trace: tr, ensureHistory: ensureHistory})
}

// UpdateTrace enqueues a partial update to an existing trace header.
func (r *Recorder) UpdateTrace(traceID string, fn func(*TraceUpdate)) {
	if r == nil || traceID == "" || fn == nil {
		return
	}
	var pub TraceUpdate
	fn(&pub)
	pub.HistoryID = SanitizeToken(pub.HistoryID, MaxIDBytes)
	pub.ParentTraceID = sanitizeTraceRef(pub.ParentTraceID)
	pub.PrimaryReason = NormalizeReason(pub.PrimaryReason)
	pub.IncompleteReason = NormalizeReason(pub.IncompleteReason)
	if pub.UpdatedMs == 0 {
		pub.UpdatedMs = time.Now().UnixMilli()
	}
	r.enqueue(writeOp{
		kind:        opUpdateTrace,
		traceUpdate: traceUpdate{TraceID: sanitizeTraceRef(traceID), TraceUpdate: pub},
	})
}

// TraceUpdate carries fields to merge onto an existing trace header.
type TraceUpdate struct {
	HistoryID        string
	ParentTraceID    string
	Impact           Impact
	PrimaryReason    string
	Incomplete       bool
	IncompleteReason string
	StageCapture     StageState
	StageProcessing  StageState
	StageCommit      StageState
	StageSync        StageState
	StageUse         StageState
	StageEnd         StageState
	UpdatedMs        int64
}

// AppendStep enqueues an allowlisted step onto a trace.
func (r *Recorder) AppendStep(traceID string, st StepRecord) {
	if r == nil || traceID == "" {
		return
	}
	if st.AtMs == 0 {
		st.AtMs = time.Now().UnixMilli()
	}
	st.ActorID = SanitizeToken(st.ActorID, MaxIDBytes)
	st.AttemptID = SanitizeToken(st.AttemptID, MaxIDBytes)
	st.OperationID = SanitizeToken(st.OperationID, MaxIDBytes)
	st.ReasonCode = NormalizeReason(st.ReasonCode)
	r.enqueue(writeOp{
		kind: opAppendStep,
		step: stepInput{TraceID: sanitizeTraceRef(traceID), StepRecord: st},
	})
}

// UpsertAttempt enqueues creation or update of a send attempt.
func (r *Recorder) UpsertAttempt(traceID string, a AttemptRecord) {
	if r == nil || traceID == "" || a.AttemptID == "" {
		return
	}
	if a.StartedMs == 0 {
		a.StartedMs = time.Now().UnixMilli()
	}
	a.AttemptID = SanitizeToken(a.AttemptID, MaxIDBytes)
	a.RequestID = ""
	a.OperationID = SanitizeToken(a.OperationID, MaxIDBytes)
	a.Trigger = normalizeTrigger(a.Trigger)
	a.Disposition = SanitizeToken(a.Disposition, 32)
	a.ReasonCode = NormalizeReason(a.ReasonCode)
	r.enqueue(writeOp{
		kind:    opUpsertAttempt,
		attempt: attemptInput{TraceID: sanitizeTraceRef(traceID), AttemptRecord: a},
	})
}

// UpsertTarget enqueues a per-target route/receipt update for a send attempt.
func (r *Recorder) UpsertTarget(traceID, attemptID string, tg TargetRecord) {
	if r == nil || traceID == "" || attemptID == "" || tg.TargetID == "" {
		return
	}
	if tg.UpdatedMs == 0 {
		tg.UpdatedMs = time.Now().UnixMilli()
	}
	tg.TargetID = SanitizeToken(tg.TargetID, MaxIDBytes)
	tg.TargetKind = sanitizeEnum(tg.TargetKind, "device", "channel")
	if tg.TargetKind == "" {
		tg.TargetKind = "device"
	}
	tg.BackendID = SanitizeToken(tg.BackendID, MaxIDBytes)
	tg.Status = SanitizeToken(tg.Status, 32)
	tg.ReasonCode = NormalizeReason(tg.ReasonCode)
	r.enqueue(writeOp{
		kind: opUpsertTarget,
		target: targetInput{
			AttemptID:    SanitizeToken(attemptID, MaxIDBytes),
			TraceID:      sanitizeTraceRef(traceID),
			TargetRecord: tg,
		},
	})
}

// FindTraceByHistoryID returns the primary trace associated with historyID.
func (r *Recorder) FindTraceByHistoryID(ctx context.Context, historyID string) (string, bool) {
	if r == nil || historyID == "" {
		return "", false
	}
	generation := r.Generation()
	tid, ok := r.st.findHistory(ctx, historyID)
	if generation != r.Generation() {
		return "", false
	}
	return tid, ok
}

// Availability returns current audit collection health and known gap windows.
func (r *Recorder) Availability(ctx context.Context) api.AuditAvailability {
	if r == nil {
		return api.AuditAvailability{Status: "unavailable"}
	}
	r.stateMu.Lock()
	degraded := r.degraded
	dropped := r.droppedTotal
	lastErr := r.lastErrorReason
	retentionDays := int(r.retention / (24 * time.Hour))
	var pendingGap *api.AuditGapWindow
	if r.pendingGap != nil {
		g := *r.pendingGap
		pendingGap = &g
	}
	r.stateMu.Unlock()

	gaps, _ := r.st.gaps(ctx, 20)
	if pendingGap != nil {
		gaps = append([]api.AuditGapWindow{*pendingGap}, gaps...)
	}

	status := "healthy"
	if degraded || len(gaps) > 0 && dropped > 0 {
		status = "degraded"
	}
	return api.AuditAvailability{
		Status:          status,
		Degraded:        degraded,
		DroppedCount:    dropped,
		QueueDepth:      len(r.ch),
		QueueCapacity:   r.queueCap,
		RetentionDays:   retentionDays,
		DiskBytes:       r.st.diskBytes(),
		DiskLimitBytes:  r.maxDiskByte,
		LastErrorReason: lastErr,
		Gaps:            gaps,
	}
}

// ListTraces returns a paginated list of allowlisted traces plus current availability.
func (r *Recorder) ListTraces(ctx context.Context, q ListQuery) (ListResult, error) {
	if r == nil {
		return ListResult{
			Traces:       []TraceSummary{},
			Availability: api.AuditAvailability{Status: "unavailable"},
		}, nil
	}
	traces, next, err := r.st.list(ctx, q)
	if err != nil {
		return ListResult{
			Traces:       []TraceSummary{},
			Availability: r.Availability(ctx),
		}, err
	}
	if traces == nil {
		traces = []TraceSummary{}
	}
	return ListResult{
		Traces:       traces,
		NextCursor:   next,
		Availability: r.Availability(ctx),
	}, nil
}

// GetTrace returns the full detail of a single trace by ID.
func (r *Recorder) GetTrace(ctx context.Context, traceID string) (TraceDetail, bool, error) {
	if r == nil || traceID == "" {
		return TraceDetail{}, false, nil
	}
	return r.st.detail(ctx, traceID)
}

// PruneNow triggers immediate retention and disk-cap pruning (primarily for tests).
func (r *Recorder) PruneNow(now time.Time) (int64, error) {
	if r == nil {
		return 0, nil
	}
	var deleted int64
	err := r.manage(context.Background(), func() error {
		var err error
		deleted, err = r.st.prune(now, r.retention)
		return err
	})
	return deleted, err
}
