package audit

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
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
)

type traceUpdate struct {
	TraceID          string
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

type stepInput struct {
	TraceID     string
	Stage       Stage
	Type        StepType
	Status      StepStatus
	AtMs        int64
	DurationMs  int64
	ActorID     string
	AttemptID   string
	OperationID string
	ReasonCode  string
	Meta        *StepMeta
}

type attemptInput struct {
	AttemptID   string
	TraceID     string
	RequestID   string
	OperationID string
	Trigger     string
	Disposition string
	ReasonCode  string
	StartedMs   int64
	FinishedMs  int64
	InFlight    bool
}

type targetInput struct {
	AttemptID    string
	TraceID      string
	TargetID     string
	TargetKind   string
	BackendID    string
	Status       string
	ReceiptStage ReceiptStage
	P2POutcome   RouteOutcome
	RelayOutcome RouteOutcome
	ReasonCode   string
	UpdatedMs    int64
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
	gap           GapWindow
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

// Config configures a local audit Recorder. Zero values use 0045 defaults.
type Config struct {
	// Path is the SQLite file path. If empty, DataDir/audit.sqlite is used.
	Path string
	// DataDir is used when Path is empty.
	DataDir string
	// MaxQueueLen defaults to DefaultMaxQueueLen (1024).
	MaxQueueLen int
	// MaxEventMetaBytes defaults to DefaultMaxEventMetaBytes (2048).
	MaxEventMetaBytes int
	// MaxStepsPerTrace defaults to DefaultMaxStepsPerTrace (128).
	MaxStepsPerTrace int
	// MaxDiskBytes defaults to DefaultMaxDiskBytes (256 MiB).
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
	st          *store
	ch          chan writeOp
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
	pendingGap        *GapWindow
	pendingIncomplete map[string]string // traceID -> reason, bounded to 256
	writesSincePrune  int
}

// Open creates or opens audit.sqlite and starts the single background writer.
func Open(cfg Config) (*Recorder, error) {
	path := cfg.Path
	if path == "" && cfg.DataDir != "" {
		path = filepath.Join(cfg.DataDir, "audit.sqlite")
	}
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

	st, err := openStore(path, cfg.MaxStepsPerTrace, cfg.MaxEventMetaBytes, cfg.MaxDiskBytes)
	if err != nil {
		return nil, err
	}
	generation, retention, err := st.settings(cfg.Retention)
	if err != nil {
		_ = st.Close()
		return nil, err
	}

	r := &Recorder{
		st:                st,
		ch:                make(chan writeOp, cfg.MaxQueueLen),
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
	case r.ch <- op:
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

func (r *Recorder) enqueue(op writeOp) {
	if r == nil || r.closed.Load() {
		return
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
		return
	}
	select {
	case r.ch <- op:
	default:
		r.recordOverflow(op, time.Now().UnixMilli())
	}
}

func (r *Recorder) recordOverflow(op writeOp, nowMs int64) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if op.generation != r.Generation() {
		return
	}
	r.droppedTotal++
	r.degraded = true
	r.lastErrorReason = ReasonQueueOverflow
	if r.pendingGap == nil {
		r.pendingGap = &GapWindow{
			StartedMs:    nowMs,
			EndedMs:      nowMs,
			Reason:       ReasonQueueOverflow,
			DroppedCount: 1,
		}
	} else {
		r.pendingGap.EndedMs = nowMs
		r.pendingGap.DroppedCount++
	}
	if traceID := op.associatedTraceID(); traceID != "" && len(r.pendingIncomplete) < 256 {
		if _, exists := r.pendingIncomplete[traceID]; !exists {
			r.pendingIncomplete[traceID] = ReasonQueueOverflow
		}
	}
}

func (r *Recorder) recordWriteFailure(ops []writeOp, nowMs int64) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	r.degraded = true
	r.lastErrorReason = ReasonWriteError
	dropped := int64(0)
	for _, op := range ops {
		if op.kind == opFlush {
			continue
		}
		dropped++
		if tid := op.associatedTraceID(); tid != "" && len(r.pendingIncomplete) < 256 {
			if _, exists := r.pendingIncomplete[tid]; !exists {
				r.pendingIncomplete[tid] = ReasonWriteError
			}
		}
	}
	r.droppedTotal += dropped
	if r.pendingGap == nil {
		r.pendingGap = &GapWindow{
			StartedMs:    nowMs,
			EndedMs:      nowMs,
			Reason:       ReasonWriteError,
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
	batch := make([]writeOp, 0, maxBatch)
	var flushes []chan struct{}

	flushBatch := func() {
		generation := r.Generation()
		current := batch[:0]
		for _, op := range batch {
			if op.generation == generation {
				current = append(current, op)
			}
		}
		batch = current
		nowMs := time.Now().UnixMilli()
		recovery := r.drainRecoveryOps(nowMs)
		if len(batch) == 0 && len(recovery) == 0 {
			for _, ch := range flushes {
				close(ch)
			}
			flushes = flushes[:0]
			return
		}

		combined := make([]writeOp, 0, len(recovery)+len(batch))
		combined = append(combined, recovery...)
		combined = append(combined, batch...)

		var writeErr error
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
			writeErr = r.st.applyBatch(combined)
		}

		if writeErr != nil {
			r.restoreRecoveryOps(recovery)
			r.recordWriteFailure(batch, nowMs)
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
			if r.onChange != nil && len(batch) > 0 {
				r.onChange()
			}
		}

		for _, ch := range flushes {
			close(ch)
		}
		flushes = flushes[:0]
		batch = batch[:0]
	}

	drainAvailable := func(first writeOp) {
		if first.kind == opFlush {
			flushes = append(flushes, first.flushDone)
		} else {
			batch = append(batch, first)
		}
		for len(batch) < maxBatch {
			select {
			case op := <-r.ch:
				if op.kind == opFlush {
					flushes = append(flushes, op.flushDone)
				} else {
					batch = append(batch, op)
				}
			default:
				return
			}
		}
	}

	for {
		select {
		case op := <-r.ch:
			drainAvailable(op)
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
					if op.kind == opFlush {
						flushes = append(flushes, op.flushDone)
					} else {
						batch = append(batch, op)
					}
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
	if tr.Generation == 0 {
		tr.Generation = r.Generation()
	}
	if tr.Generation != r.Generation() {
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
	tr.ContentType = sanitizeOptionalContentType(tr.ContentType)
	if tr.PrimaryReason != "" {
		tr.PrimaryReason = NormalizeReason(tr.PrimaryReason)
	}
	if tr.IncompleteReason != "" {
		tr.IncompleteReason = NormalizeReason(tr.IncompleteReason)
	}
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
	generation := r.Generation()
	var pub TraceUpdate
	fn(&pub)
	u := traceUpdate{
		TraceID:         sanitizeTraceRef(traceID),
		HistoryID:       SanitizeToken(pub.HistoryID, MaxIDBytes),
		ParentTraceID:   sanitizeTraceRef(pub.ParentTraceID),
		Impact:          pub.Impact,
		Incomplete:      pub.Incomplete,
		StageCapture:    pub.StageCapture,
		StageProcessing: pub.StageProcessing,
		StageCommit:     pub.StageCommit,
		StageSync:       pub.StageSync,
		StageUse:        pub.StageUse,
		StageEnd:        pub.StageEnd,
		UpdatedMs:       pub.UpdatedMs,
	}
	if pub.PrimaryReason != "" {
		u.PrimaryReason = NormalizeReason(pub.PrimaryReason)
	}
	if pub.IncompleteReason != "" {
		u.IncompleteReason = NormalizeReason(pub.IncompleteReason)
	}
	if u.UpdatedMs == 0 {
		u.UpdatedMs = time.Now().UnixMilli()
	}
	r.enqueue(writeOp{kind: opUpdateTrace, generation: generation, traceUpdate: u})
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
	atMs := st.AtMs
	if atMs == 0 {
		atMs = time.Now().UnixMilli()
	}
	reason := ""
	if st.ReasonCode != "" {
		reason = NormalizeReason(st.ReasonCode)
	}
	r.enqueue(writeOp{
		kind: opAppendStep,
		step: stepInput{
			TraceID:     sanitizeTraceRef(traceID),
			Stage:       st.Stage,
			Type:        st.Type,
			Status:      st.Status,
			AtMs:        atMs,
			DurationMs:  st.DurationMs,
			ActorID:     SanitizeToken(st.ActorID, MaxIDBytes),
			AttemptID:   SanitizeToken(st.AttemptID, MaxIDBytes),
			OperationID: SanitizeToken(st.OperationID, MaxIDBytes),
			ReasonCode:  reason,
			Meta:        st.Meta,
		},
	})
}

// UpsertAttempt enqueues creation or update of a send attempt.
func (r *Recorder) UpsertAttempt(traceID string, a AttemptRecord) {
	if r == nil || traceID == "" || a.AttemptID == "" {
		return
	}
	startedMs := a.StartedMs
	if startedMs == 0 {
		startedMs = time.Now().UnixMilli()
	}
	reason := ""
	if a.ReasonCode != "" {
		reason = NormalizeReason(a.ReasonCode)
	}
	r.enqueue(writeOp{
		kind: opUpsertAttempt,
		attempt: attemptInput{
			AttemptID:   SanitizeToken(a.AttemptID, MaxIDBytes),
			TraceID:     sanitizeTraceRef(traceID),
			OperationID: SanitizeToken(a.OperationID, MaxIDBytes),
			Trigger:     sanitizeEnum(a.Trigger, "auto", "explicit", "retry", "restore", "history_send"),
			Disposition: SanitizeToken(a.Disposition, 32),
			ReasonCode:  reason,
			StartedMs:   startedMs,
			FinishedMs:  a.FinishedMs,
			InFlight:    a.InFlight,
		},
	})
}

// UpsertTarget enqueues a per-target route/receipt update for a send attempt.
func (r *Recorder) UpsertTarget(traceID, attemptID string, tg TargetRecord) {
	if r == nil || traceID == "" || attemptID == "" || tg.TargetID == "" {
		return
	}
	updatedMs := tg.UpdatedMs
	if updatedMs == 0 {
		updatedMs = time.Now().UnixMilli()
	}
	reason := ""
	if tg.ReasonCode != "" {
		reason = NormalizeReason(tg.ReasonCode)
	}
	kind := sanitizeEnum(tg.TargetKind, "device", "channel")
	if kind == "" {
		kind = "device"
	}
	r.enqueue(writeOp{
		kind: opUpsertTarget,
		target: targetInput{
			AttemptID:    SanitizeToken(attemptID, MaxIDBytes),
			TraceID:      sanitizeTraceRef(traceID),
			TargetID:     SanitizeToken(tg.TargetID, MaxIDBytes),
			TargetKind:   kind,
			BackendID:    SanitizeToken(tg.BackendID, MaxIDBytes),
			Status:       SanitizeToken(tg.Status, 32),
			ReceiptStage: tg.ReceiptStage,
			P2POutcome:   tg.P2POutcome,
			RelayOutcome: tg.RelayOutcome,
			ReasonCode:   reason,
			UpdatedMs:    updatedMs,
		},
	})
}

// FindTraceByHistoryID returns the primary trace associated with historyID.
func (r *Recorder) FindTraceByHistoryID(ctx context.Context, historyID string) (string, bool) {
	if r == nil || historyID == "" {
		return "", false
	}
	generation := r.Generation()
	tid, ok := r.st.findTraceByHistoryID(ctx, historyID)
	if generation != r.Generation() {
		return "", false
	}
	return tid, ok
}

// Availability returns current audit collection health and known gap windows.
func (r *Recorder) Availability(ctx context.Context) Availability {
	if r == nil {
		return Availability{Status: "unavailable"}
	}
	r.stateMu.Lock()
	degraded := r.degraded
	dropped := r.droppedTotal
	lastErr := r.lastErrorReason
	retentionDays := int(r.retention / (24 * time.Hour))
	var pendingGap *GapWindow
	if r.pendingGap != nil {
		g := *r.pendingGap
		pendingGap = &g
	}
	r.stateMu.Unlock()

	gaps, _ := r.st.listGaps(ctx, 20)
	if pendingGap != nil {
		gaps = append([]GapWindow{*pendingGap}, gaps...)
	}

	status := "healthy"
	if degraded || len(gaps) > 0 && dropped > 0 {
		status = "degraded"
	}
	return Availability{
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
			Availability: Availability{Status: "unavailable"},
		}, nil
	}
	traces, next, err := r.st.listTraces(ctx, r.st.readDB, q, 0)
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
	tx, err := r.st.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return TraceDetail{}, false, err
	}
	defer tx.Rollback()
	detail, ok, err := r.st.getTrace(ctx, tx, traceID)
	if err != nil || !ok {
		return TraceDetail{}, false, err
	}
	return detail, true, tx.Commit()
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
