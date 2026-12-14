package observability

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/procmetrics"
	"github.com/uniclipboard/unic/plugin"
)

// AuditOptions configures the local audit recorder owned by Observability.
type AuditOptions struct {
	Disabled          bool
	MaxQueueLen       int
	MaxEventMetaBytes int
	MaxStepsPerTrace  int
	MaxDiskBytes      int64
	Retention         time.Duration
	BeforeWrite       func(ctx context.Context) error
}

// CaptureBlockReport records a content-free host pre-read capture block.
type CaptureBlockReport struct {
	SourceAppID       string
	SourceAppPlatform string
	OSMarker          string
	ReasonCode        string
	AtMs              int64
}

// Config configures the Observability service.
type Config struct {
	DataDir        string
	Audit          *AuditOptions
	Logger         *slog.Logger
	Diagnostics    func(context.Context, DiagnosticRecord)
	ProductEvents  func(context.Context, ProductEvent)
	Tracer         Tracer
	OnAuditChanged func()
}

type pluginExecStat struct {
	calls   uint64
	elapsed time.Duration
}

// Service is the single owner of audit persistence, performance sampling,
// diagnostics, product events, and tracing hooks.
type Service struct {
	recorder       *audit.Recorder
	perf           *PerfTracker
	log            *slog.Logger
	diagnostics    func(context.Context, DiagnosticRecord)
	productEvents  func(context.Context, ProductEvent)
	tracer         Tracer
	onAuditChanged func()
	changeWindow   AuditRefresh

	activityMu sync.Mutex
	activity   map[string]pluginExecStat

	probeMu         sync.RWMutex
	probePID        func(int) procmetrics.Snapshot
	snapshotPlugins func() map[string]plugin.Plugin

	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// Open constructs the Observability service and opens local audit storage when enabled.
func Open(cfg Config) (*Service, error) {
	s := &Service{
		log:            cfg.Logger,
		diagnostics:    cfg.Diagnostics,
		productEvents:  cfg.ProductEvents,
		tracer:         cfg.Tracer,
		onAuditChanged: cfg.OnAuditChanged,
		probePID:       procmetrics.ReadPIDPerformanceSnapshot,
		stopCh:         make(chan struct{}),
	}
	s.perf = NewPerfTracker(s.activitySnapshot)
	if cfg.Audit == nil || !cfg.Audit.Disabled {
		acfg := audit.Config{
			DataDir:  cfg.DataDir,
			OnChange: s.notifyAuditChanged,
		}
		if cfg.Audit != nil {
			acfg.MaxQueueLen = cfg.Audit.MaxQueueLen
			acfg.MaxEventMetaBytes = cfg.Audit.MaxEventMetaBytes
			acfg.MaxStepsPerTrace = cfg.Audit.MaxStepsPerTrace
			acfg.MaxDiskBytes = cfg.Audit.MaxDiskBytes
			acfg.Retention = cfg.Audit.Retention
			acfg.BeforeWrite = cfg.Audit.BeforeWrite
		}
		rec, err := audit.Open(acfg)
		if err != nil {
			return s, err
		}
		s.recorder = rec
	}
	return s, nil
}

func (s *Service) notifyAuditChanged() {
	if s.onAuditChanged != nil && s.changeWindow.Due(time.Now()) {
		s.onAuditChanged()
	}
}

// Start begins periodic performance sampling against the live plugin snapshot callback.
func (s *Service) Start(runID string, snapshot func() map[string]plugin.Plugin) {
	if s == nil {
		return
	}
	s.probeMu.Lock()
	s.snapshotPlugins = snapshot
	s.probeMu.Unlock()
	s.perf.Start(runID, s.recorder)
	s.SampleNow(time.Now(), true)
	s.wg.Go(func() {
		ticker := time.NewTicker(PerfInterval)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case now := <-ticker.C:
				s.SampleNow(now, true)
			}
		}
	})
}

// Stop stops background sampling and seals live performance readings.
func (s *Service) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		close(s.stopCh)
		s.wg.Wait()
		s.perf.Stop()
	})
}

// Close stops performance sampling and closes the audit recorder.
func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	s.Stop()
	if s.recorder != nil {
		return s.recorder.Close()
	}
	return nil
}

func (s *Service) Recorder() *audit.Recorder {
	if s == nil {
		return nil
	}
	return s.recorder
}

func (s *Service) Generation() int64 {
	if s == nil || s.recorder == nil {
		return 0
	}
	return s.recorder.Generation()
}

func (s *Service) Perf() *PerfTracker {
	if s == nil {
		return nil
	}
	return s.perf
}

func (s *Service) Logger() *slog.Logger {
	if s == nil {
		return nil
	}
	return s.log
}

func (s *Service) SetPluginSnapshot(fn func() map[string]plugin.Plugin) {
	if s == nil {
		return
	}
	s.probeMu.Lock()
	s.snapshotPlugins = fn
	s.probeMu.Unlock()
}

func (s *Service) SetProbePID(fn func(int) procmetrics.Snapshot) {
	if s == nil || fn == nil {
		return
	}
	s.probeMu.Lock()
	s.probePID = fn
	s.probeMu.Unlock()
}

func (s *Service) probeFunc() func(int) procmetrics.Snapshot {
	s.probeMu.RLock()
	fn := s.probePID
	s.probeMu.RUnlock()
	return fn
}

func (s *Service) pluginsSnapshot() map[string]plugin.Plugin {
	s.probeMu.RLock()
	fn := s.snapshotPlugins
	s.probeMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

func (s *Service) SampleNow(now time.Time, tick bool) {
	if s == nil || s.perf == nil {
		return
	}
	SamplePerf(s.perf, s.pluginsSnapshot(), s.probeFunc(), now, tick)
}

func (s *Service) RecordPluginExec(id string, elapsed time.Duration) {
	if s == nil || id == "" {
		return
	}
	s.activityMu.Lock()
	defer s.activityMu.Unlock()
	if s.activity == nil {
		s.activity = make(map[string]pluginExecStat)
	}
	v := s.activity[id]
	v.calls++
	v.elapsed += max(0, elapsed)
	s.activity[id] = v
}

func (s *Service) activitySnapshot(id string) (uint64, time.Duration) {
	s.activityMu.Lock()
	defer s.activityMu.Unlock()
	v := s.activity[id]
	return v.calls, v.elapsed
}

// RegisterHostProcess registers or removes a Desktop role PID.
func (s *Service) RegisterHostProcess(role string, pid int) bool {
	return s != nil && s.perf != nil && s.perf.SetHost(role, pid, 0, s.probeFunc())
}

// UnregisterHostProcess captures a final sample before removing a Desktop role PID.
func (s *Service) UnregisterHostProcess(role string, expectedPID int) bool {
	return s != nil && s.perf != nil && s.perf.SetHost(role, 0, expectedPID, s.probeFunc())
}

// ListAuditTraces queries allowlisted local audit traces and collection availability.
func (s *Service) ListAuditTraces(ctx context.Context, q audit.ListQuery) (audit.ListResult, error) {
	if s == nil || s.recorder == nil {
		return audit.ListResult{
			Traces:       []audit.TraceSummary{},
			Availability: audit.Availability{Status: "unavailable"},
		}, nil
	}
	res, err := s.recorder.ListTraces(ctx, q)
	if err != nil {
		return audit.ListResult{
			Traces:       []audit.TraceSummary{},
			Availability: res.Availability,
		}, fault.New(fault.Unavailable, "audit query failed")
	}
	return res, nil
}

// GetAuditTrace returns one allowlisted audit trace detail.
func (s *Service) GetAuditTrace(ctx context.Context, traceID string) (audit.TraceDetail, bool, error) {
	if s == nil || s.recorder == nil {
		return audit.TraceDetail{}, false, nil
	}
	detail, ok, err := s.recorder.GetTrace(ctx, traceID)
	if err != nil {
		return audit.TraceDetail{}, false, fault.New(fault.Unavailable, "audit detail query failed")
	}
	return detail, ok, nil
}

// RecordCaptureBlock records a content-free host pre-read capture block.
func (s *Service) RecordCaptureBlock(rep CaptureBlockReport) string {
	if s == nil || s.recorder == nil {
		return ""
	}
	header := audit.TraceSummary{
		Generation: s.Generation(), Origin: "host_block", EntryType: "capture_block",
		SizeBytes: -1, SourceAppID: rep.SourceAppID, SourceAppPlatform: rep.SourceAppPlatform,
		OSMarker: rep.OSMarker, PrimaryReason: rep.ReasonCode, CreatedMs: rep.AtMs,
	}
	return Block(s.recorder, &header, audit.StepRecord{Type: audit.StepCaptureBlocked})
}

// FlushAudit waits until all previously enqueued audit records are processed.
func (s *Service) FlushAudit(ctx context.Context) error {
	if s == nil || s.recorder == nil {
		return nil
	}
	return s.recorder.Flush(ctx)
}

// ClearAudit atomically replaces local audit data with a durable clear receipt.
func (s *Service) ClearAudit(ctx context.Context) (audit.TraceDetail, error) {
	if s == nil || s.recorder == nil {
		return audit.TraceDetail{}, fault.New(fault.Unavailable, "audit collection is unavailable")
	}
	receipt, err := s.recorder.Clear(ctx)
	if err != nil {
		return audit.TraceDetail{}, auditManagementError(err)
	}
	if s.perf != nil {
		s.perf.Clear(s.Generation())
	}
	if s.onAuditChanged != nil {
		s.onAuditChanged()
	}
	return receipt, nil
}

// SetAuditRetention persists the selected retention period and prunes old records.
func (s *Service) SetAuditRetention(ctx context.Context, days int) error {
	if days != 7 && days != 30 && days != 90 {
		return fault.New(fault.InvalidArgument, "audit retention must be 7, 30, or 90 days")
	}
	if s == nil || s.recorder == nil {
		return fault.New(fault.Unavailable, "audit collection is unavailable")
	}
	if err := s.recorder.SetRetention(ctx, days); err != nil {
		return auditManagementError(err)
	}
	if s.onAuditChanged != nil {
		s.onAuditChanged()
	}
	return nil
}

func perfQueryError(err error, message string) error {
	if errors.Is(err, ErrPerfDisabled) {
		message = ErrPerfDisabled.Error()
	}
	return fault.New(fault.Unavailable, message)
}

// GetAuditPluginPerf returns per-plugin CPU/memory statistics and optional availability.
func (s *Service) GetAuditPluginPerf(ctx context.Context, window, runtime string, sinceMs, untilMs int64) (PerfReport, *audit.Availability, error) {
	if !ValidPerfRange(sinceMs, untilMs) {
		return PerfReport{}, nil, fault.New(fault.InvalidArgument, "invalid performance time range")
	}
	p := s.Perf()
	if p != nil && p.Due() {
		s.SampleNow(time.Now(), false)
	}
	report, err := p.Report(ctx, window, runtime, sinceMs, untilMs)
	if err != nil {
		return PerfReport{}, nil, perfQueryError(err, "performance history is unavailable")
	}
	var avail *audit.Availability
	if s != nil && s.recorder != nil && p != nil {
		a := s.recorder.Availability(ctx)
		avail = &a
	}
	return report, avail, nil
}

// GetAuditBackgroundPerf returns stored GUI-free performance intervals and summaries.
func (s *Service) GetAuditBackgroundPerf(ctx context.Context, sinceMs, untilMs int64, limit int) (PerfBackgroundResult, error) {
	if limit < 0 || limit > PerfSessionLimit {
		return PerfBackgroundResult{}, fault.New(fault.InvalidArgument, "invalid background performance limit")
	}
	if !ValidPerfRange(sinceMs, untilMs) {
		return PerfBackgroundResult{}, fault.New(fault.InvalidArgument, "invalid performance time range")
	}
	bg, err := s.Perf().Background(ctx, sinceMs, untilMs, limit)
	if err != nil {
		return PerfBackgroundResult{}, perfQueryError(err, "background performance history is unavailable")
	}
	return bg, nil
}

// Diagnostic forwards one bounded business-stage record to the host hook.
func (s *Service) Diagnostic(ctx context.Context, r DiagnosticRecord) {
	if s == nil || s.diagnostics == nil {
		return
	}
	defer IsolatePanic()
	s.diagnostics(ctx, r)
}

// ProductEvent forwards one finite completed-action record to the host hook.
func (s *Service) ProductEvent(ctx context.Context, event ProductEvent) {
	if s == nil || s.productEvents == nil {
		return
	}
	defer IsolatePanic()
	s.productEvents(ctx, event)
}

// StartSpan starts a bounded traced span via the optional host tracer.
func (s *Service) StartSpan(ctx context.Context, spec TraceSpanSpec) (outCtx context.Context, end func(TraceSpanFinish)) {
	if s == nil || s.tracer == nil {
		return ctx, NoopTraceEnd
	}
	outCtx, end = ctx, NoopTraceEnd
	defer IsolatePanic()
	next, finish := s.tracer.StartSpan(ctx, spec)
	if next != nil {
		outCtx = next
	}
	if finish != nil {
		end = func(f TraceSpanFinish) {
			defer IsolatePanic()
			finish(f)
		}
	}
	return outCtx, end
}

// InheritTrace copies trace correlation from src onto dst via the optional host tracer.
func (s *Service) InheritTrace(dst, src context.Context) (out context.Context) {
	if s == nil || s.tracer == nil || src == nil {
		return dst
	}
	out = dst
	defer IsolatePanic()
	if next := s.tracer.InheritTrace(dst, src); next != nil {
		out = next
	}
	return out
}

// TraceParent formats the W3C traceparent for ctx via the optional host tracer.
func (s *Service) TraceParent(ctx context.Context) (tp string) {
	if s == nil || s.tracer == nil || ctx == nil {
		return ""
	}
	defer IsolatePanic()
	return s.tracer.TraceParent(ctx)
}

func (s *Service) LogPipelineFailure(ctx context.Context, stage DiagnosticStage, result DiagnosticResult, backend DiagnosticBackend, kind DiagnosticContentKind, code fault.Code) {
	if s == nil || s.log == nil {
		return
	}
	if code == "" {
		code = fault.Internal
	}
	s.log.WarnContext(ctx, "pipeline.failed",
		"stage", string(stage),
		"result", string(result),
		"backend", string(backend),
		"content_kind", string(kind),
		"code", string(code),
	)
}

func (s *Service) LogReconnectCatchup(result string, elapsed time.Duration) {
	result = audit.ReconnectCatchupResult(result)
	if s == nil || s.log == nil || result == "" {
		return
	}
	s.log.Debug("sync.reconnect_catchup", "result", result, "duration_ms", max(0, elapsed.Milliseconds()))
}

func (s *Service) NewPeerSendLog(backend DiagnosticBackend, kind DiagnosticContentKind) *PeerSendLog {
	return NewPeerSendLog(s.Logger(), backend, kind, time.Now())
}

// ---- internal audit recording helpers ----

func (s *Service) RecordSystem(generation int64, tp audit.StepType, actor, reason string, meta *audit.StepMeta) {
	System(s.Recorder(), generation, audit.StepRecord{
		Type: tp, Status: audit.StepOK, ActorID: actor, ReasonCode: reason, Meta: meta,
	})
}

func (s *Service) RecordDeviceChange(generation int64, step audit.StepType, deviceID, bindingID, backendID string) {
	s.RecordSystem(generation, step, deviceID, "", &audit.StepMeta{
		TargetID: deviceID, TargetKind: "device", BindingID: bindingID, BackendID: backendID,
	})
}

func (s *Service) RecordChannelChange(generation int64, step audit.StepType, channelID, backendID string) {
	s.RecordSystem(generation, step, channelID, "", &audit.StepMeta{
		TargetID: channelID, TargetKind: "channel", BackendID: backendID,
	})
}

func (s *Service) RecordHistoryRemoval(traceID, reason string) {
	if traceID == "" || s.Recorder() == nil {
		return
	}
	tp, stage := audit.StepEndHistoryDeleted, audit.StageDeleted
	if reason == audit.ReasonHistoryRetention {
		tp, stage = audit.StepEndHistoryExpired, audit.StageExpired
	}
	s.recorder.AppendStep(traceID, audit.StepRecord{
		Stage: audit.StageEnd, Type: tp, Status: audit.StepOK, ReasonCode: reason,
	})
	s.recorder.UpdateTrace(traceID, func(u *audit.TraceUpdate) { u.StageEnd = stage })
}

func (s *Service) RecordHistoryCleanup(generation int64, removed int, reason string) {
	if removed > 0 {
		s.RecordSystem(generation, audit.StepHistoryCleanup, "", reason, &audit.StepMeta{RemovedCount: &removed})
	}
}

func (s *Service) RecordExpiredHistory(generation int64, historyIDs []string) {
	if generation == 0 || s.Recorder() == nil {
		return
	}
	for _, id := range historyIDs {
		s.RecordHistoryRemoval(s.recorder.HistoryRef(generation, id), audit.ReasonHistoryRetention)
	}
	s.RecordHistoryCleanup(generation, len(historyIDs), audit.ReasonHistoryRetention)
}

func (s *Service) RecordEnrichment(generation int64, historyID, pluginID string, durationMs int64, err error) {
	if s.Recorder() == nil {
		return
	}
	traceID := s.recorder.HistoryRef(generation, historyID)
	if traceID == "" {
		return
	}
	st := audit.StepRecord{
		Stage: audit.StageProcessing, Type: audit.StepEnrichCompleted, Status: audit.StepOK,
		AtMs: time.Now().UnixMilli(), DurationMs: durationMs, ActorID: pluginID,
		Meta: &audit.StepMeta{ProcessorStage: "enricher"},
	}
	if err != nil {
		st.Type, st.Status, st.ReasonCode = audit.StepEnrichFailed, audit.StepFailed, audit.ReasonPluginError
	}
	s.recorder.AppendStep(traceID, st)
}

func (s *Service) RecordCatchupDecision(peerID, result string) string {
	return Catchup(s.Recorder(), peerID, result)
}

func (s *Service) RecordCatchupReceiveDedup(traceID string) {
	if traceID == "" || s.Recorder() == nil {
		return
	}
	s.recorder.AppendStep(traceID, audit.StepRecord{
		Stage: audit.StageCapture, Type: audit.StepReceiveDedup, Status: audit.StepSkipped,
		ReasonCode: audit.ReasonDeduplicated, Meta: &audit.StepMeta{Trigger: audit.TriggerReconnectCatchup},
	})
}

func (s *Service) RecordCatchupApplyDeferred(traceID, reason string) {
	DeferCatchup(s.Recorder(), traceID, reason)
}

func (s *Service) RecordReceiveRejected(peer, backend, route string, kind DiagnosticContentKind, size int64, fileCount int, reason string) {
	gen := s.Generation()
	if gen == 0 {
		return
	}
	Block(s.Recorder(), &audit.TraceSummary{
		Generation: gen, Origin: "remote", EntryType: "receive", ContentType: string(kind),
		SizeBytes: size, ItemCount: fileCount, PrimaryReason: reason,
	}, audit.StepRecord{
		Type: audit.StepReceiveRejected, ActorID: peer,
		Meta: &audit.StepMeta{BackendID: backend, Route: route},
	})
}
