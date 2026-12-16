package observability

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/procmetrics"
	"github.com/uniclipboard/unic/plugin"
)

// Config configures the Observability service.
type Config struct {
	DataDir        string
	Audit          *api.AuditOptions
	Logger         *slog.Logger
	Diagnostics    func(context.Context, api.DiagnosticRecord)
	ProductEvents  func(context.Context, api.ProductEvent)
	Tracer         api.Tracer
	OnAuditChanged func()
}

type pluginExecStat struct {
	calls   uint64
	elapsed time.Duration
}

// Service is the single owner of audit persistence, performance sampling,
// diagnostics, product events, and tracing hooks.
type Service struct {
	// Producers only load the current session. Configuration and database
	// queries serialize with shutdown so no reader can reopen a closed segment.
	auditMu       sync.RWMutex
	active        atomic.Pointer[localAudit]
	auditConfig   audit.Config
	prohibited    bool
	changed       func()
	log           *slog.Logger
	diagnostics   func(context.Context, api.DiagnosticRecord)
	productEvents func(context.Context, api.ProductEvent)
	tracer        api.Tracer
}

// localAudit owns all collection state, including the sampling worker.
type localAudit struct {
	recorder       *audit.Recorder
	perf           *PerfTracker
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
		log:           cfg.Logger,
		diagnostics:   cfg.Diagnostics,
		productEvents: cfg.ProductEvents,
		tracer:        cfg.Tracer,
	}
	var a api.AuditOptions
	if cfg.Audit != nil {
		a = *cfg.Audit
	}
	s.prohibited = a.Disabled
	s.changed = cfg.OnAuditChanged
	s.auditConfig = audit.Config{
		DataDir: cfg.DataDir, MaxQueueLen: a.MaxQueueLen, MaxEventMetaBytes: a.MaxEventMetaBytes,
		MaxStepsPerTrace: a.MaxStepsPerTrace, MaxDiskBytes: a.MaxDiskBytes,
		Retention: a.Retention, BeforeWrite: a.BeforeWrite,
	}
	if !a.Enabled || a.Disabled {
		return s, nil
	}
	local, err := s.openAudit()
	s.active.Store(local)
	return s, err
}

func (s *Service) openAudit() (*localAudit, error) {
	local := &localAudit{onAuditChanged: s.changed}
	cfg := s.auditConfig
	cfg.OnChange = local.notifyAuditChanged
	rec, err := audit.Open(cfg)
	if err != nil {
		return nil, err
	}
	local.recorder = rec
	local.activity = make(map[string]pluginExecStat)
	local.probePID = procmetrics.ReadPIDPerformanceSnapshot
	local.stopCh = make(chan struct{})
	local.perf = NewPerfTracker(local.activitySnapshot)
	return local, nil
}

// SetAuditEnabled starts a fresh sample sequence or drains and closes the current session.
func (s *Service) SetAuditEnabled(enabled bool, snapshot func() map[string]plugin.Plugin) error {
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	if enabled == (s.active.Load() != nil) {
		return nil
	}
	if !enabled {
		if err := s.closeAudit(); err != nil {
			return fault.New(api.CodeUnavailable, "audit shutdown failed")
		}
		return nil
	}
	if s.prohibited {
		return fault.New(api.CodeUnavailable, "audit disabled by host")
	}
	local, err := s.openAudit()
	if err != nil {
		return fault.New(api.CodeUnavailable, "audit storage unavailable")
	}
	local.start(audit.NewID("run_"), snapshot)
	s.active.Store(local)
	return nil
}

func (s *localAudit) notifyAuditChanged() {
	if s.onAuditChanged != nil && s.changeWindow.Due(time.Now()) {
		s.onAuditChanged()
	}
}

// Start begins periodic performance sampling against the live plugin snapshot callback.
func (s *Service) Start(runID string, snapshot func() map[string]plugin.Plugin) {
	if local := s.active.Load(); local != nil {
		local.start(runID, snapshot)
	}
}

func (s *localAudit) start(runID string, snapshot func() map[string]plugin.Plugin) {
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
	if local := s.active.Load(); local != nil {
		local.stop()
	}
}

func (s *localAudit) stop() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		s.wg.Wait()
		s.perf.Stop()
	})
}

// Close stops performance sampling and closes the audit recorder.
func (s *Service) Close() error {
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	return s.closeAudit()
}

func (s *Service) closeAudit() error {
	if local := s.active.Swap(nil); local != nil {
		local.stop()
		return local.recorder.Close()
	}
	return nil
}

func (s *Service) Recorder() *audit.Recorder {
	if s != nil {
		if local := s.active.Load(); local != nil {
			return local.recorder
		}
	}
	return nil
}

func (s *Service) Generation() int64 {
	if rec := s.Recorder(); rec != nil {
		return rec.Generation()
	}
	return 0
}

func (s *Service) Logger() *slog.Logger {
	if s == nil {
		return nil
	}
	return s.log
}

func (s *localAudit) probeFunc() func(int) procmetrics.Snapshot {
	s.probeMu.RLock()
	fn := s.probePID
	s.probeMu.RUnlock()
	return fn
}

func (s *localAudit) pluginsSnapshot() map[string]plugin.Plugin {
	s.probeMu.RLock()
	fn := s.snapshotPlugins
	s.probeMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

func (s *localAudit) SampleNow(now time.Time, tick bool) {
	SamplePerf(s.perf, s.pluginsSnapshot(), s.probeFunc(), now, tick)
}

func (s *Service) RecordPluginExec(id string, elapsed time.Duration) {
	if s == nil || id == "" {
		return
	}
	local := s.active.Load()
	if local == nil {
		return
	}
	local.activityMu.Lock()
	defer local.activityMu.Unlock()
	v := local.activity[id]
	v.calls++
	v.elapsed += max(0, elapsed)
	local.activity[id] = v
}

func (s *localAudit) activitySnapshot(id string) (uint64, time.Duration) {
	s.activityMu.Lock()
	defer s.activityMu.Unlock()
	v := s.activity[id]
	return v.calls, v.elapsed
}

// RegisterHostProcess registers or removes a Desktop role PID.
func (s *Service) RegisterHostProcess(role string, pid int) bool {
	s.auditMu.RLock()
	defer s.auditMu.RUnlock()
	local := s.active.Load()
	if local == nil {
		return perfRole(role) != ""
	}
	return local.perf.SetHost(role, pid, 0, local.probeFunc())
}

// UnregisterHostProcess captures a final sample before removing a Desktop role PID.
func (s *Service) UnregisterHostProcess(role string, expectedPID int) bool {
	s.auditMu.RLock()
	defer s.auditMu.RUnlock()
	local := s.active.Load()
	if local == nil {
		return perfRole(role) != "" && expectedPID >= 0
	}
	return local.perf.SetHost(role, 0, expectedPID, local.probeFunc())
}

// ListAuditTraces queries allowlisted local audit traces and collection availability.
func (s *Service) ListAuditTraces(ctx context.Context, q audit.ListQuery) (audit.ListResult, error) {
	s.auditMu.RLock()
	defer s.auditMu.RUnlock()
	local := s.active.Load()
	if local == nil {
		return audit.ListResult{
			Traces:       []audit.TraceSummary{},
			Availability: api.AuditAvailability{Status: "unavailable"},
		}, nil
	}
	res, err := local.recorder.ListTraces(ctx, q)
	if err != nil {
		return audit.ListResult{
			Traces:       []audit.TraceSummary{},
			Availability: res.Availability,
		}, fault.New(api.CodeUnavailable, "audit query failed")
	}
	return res, nil
}

// GetAuditTrace returns one allowlisted audit trace detail.
func (s *Service) GetAuditTrace(ctx context.Context, traceID string) (audit.TraceDetail, bool, error) {
	s.auditMu.RLock()
	defer s.auditMu.RUnlock()
	local := s.active.Load()
	if local == nil {
		return audit.TraceDetail{}, false, nil
	}
	detail, ok, err := local.recorder.GetTrace(ctx, traceID)
	if err != nil {
		return audit.TraceDetail{}, false, fault.New(api.CodeUnavailable, "audit detail query failed")
	}
	return detail, ok, nil
}

// RecordCaptureBlock records a content-free host pre-read capture block.
func (s *Service) RecordCaptureBlock(rep api.CaptureBlockReport) string {
	local := s.active.Load()
	if local == nil {
		return ""
	}
	header := audit.TraceSummary{
		Generation: local.recorder.Generation(), Origin: "host_block", EntryType: "capture_block",
		SizeBytes: -1,
		OSMarker:  rep.OSMarker, PrimaryReason: rep.ReasonCode, CreatedMs: rep.AtMs,
	}
	header.SourceAppID, header.SourceAppPlatform = SourceAppIDs(rep.SourceApplication)
	return Block(local.recorder, &header, audit.StepRecord{Type: audit.StepCaptureBlocked})
}

// FlushAudit waits until all previously enqueued audit records are processed.
func (s *Service) FlushAudit(ctx context.Context) error {
	s.auditMu.RLock()
	defer s.auditMu.RUnlock()
	local := s.active.Load()
	if local == nil {
		return nil
	}
	return local.recorder.Flush(ctx)
}

// ClearAudit atomically replaces local audit data with a durable clear receipt.
func (s *Service) ClearAudit(ctx context.Context) (audit.TraceDetail, error) {
	s.auditMu.RLock()
	defer s.auditMu.RUnlock()
	local := s.active.Load()
	if local == nil {
		return audit.TraceDetail{}, fault.New(api.CodeUnavailable, "audit collection is unavailable")
	}
	receipt, err := local.recorder.Clear(ctx)
	if err != nil {
		return audit.TraceDetail{}, auditManagementError(err)
	}
	local.perf.Clear(local.recorder.Generation())
	local.notifyAuditChanged()
	return receipt, nil
}

// SetAuditRetention persists the selected retention period and prunes old records.
func (s *Service) SetAuditRetention(ctx context.Context, days int) error {
	s.auditMu.RLock()
	defer s.auditMu.RUnlock()
	if days != 7 && days != 30 && days != 90 {
		return fault.New(api.CodeInvalidArgument, "audit retention must be 7, 30, or 90 days")
	}
	local := s.active.Load()
	if local == nil {
		return fault.New(api.CodeUnavailable, "audit collection is unavailable")
	}
	if err := local.recorder.SetRetention(ctx, days); err != nil {
		return auditManagementError(err)
	}
	local.notifyAuditChanged()
	return nil
}

func perfQueryError(err error, message string) error {
	if errors.Is(err, ErrPerfDisabled) {
		message = ErrPerfDisabled.Error()
	}
	return fault.New(api.CodeUnavailable, message)
}

// GetAuditPluginPerf returns per-plugin CPU/memory statistics and optional availability.
func (s *Service) GetAuditPluginPerf(ctx context.Context, window, runtime string, sinceMs, untilMs int64) (PerfReport, *api.AuditAvailability, error) {
	s.auditMu.RLock()
	defer s.auditMu.RUnlock()
	if !ValidPerfRange(sinceMs, untilMs) {
		return PerfReport{}, nil, fault.New(api.CodeInvalidArgument, "invalid performance time range")
	}
	local := s.active.Load()
	if local == nil {
		return PerfReport{}, nil, fault.New(api.CodeUnavailable, "performance collection is unavailable")
	}
	if local.perf.Due() {
		local.SampleNow(time.Now(), false)
	}
	report, err := local.perf.Report(ctx, window, runtime, sinceMs, untilMs)
	if err != nil {
		return PerfReport{}, nil, perfQueryError(err, "performance history is unavailable")
	}
	a := local.recorder.Availability(ctx)
	return report, &a, nil
}

// GetAuditBackgroundPerf returns stored GUI-free performance intervals and summaries.
func (s *Service) GetAuditBackgroundPerf(ctx context.Context, sinceMs, untilMs int64, limit int) (api.AuditBackgroundPerfResult, error) {
	s.auditMu.RLock()
	defer s.auditMu.RUnlock()
	if limit < 0 || limit > PerfSessionLimit {
		return api.AuditBackgroundPerfResult{}, fault.New(api.CodeInvalidArgument, "invalid background performance limit")
	}
	if !ValidPerfRange(sinceMs, untilMs) {
		return api.AuditBackgroundPerfResult{}, fault.New(api.CodeInvalidArgument, "invalid performance time range")
	}
	local := s.active.Load()
	if local == nil {
		return api.AuditBackgroundPerfResult{}, fault.New(api.CodeUnavailable, "performance collection is unavailable")
	}
	bg, err := local.perf.Background(ctx, sinceMs, untilMs, limit)
	if err != nil {
		return api.AuditBackgroundPerfResult{}, perfQueryError(err, "background performance history is unavailable")
	}
	return bg, nil
}

// Diagnostic forwards one bounded business-stage record to the host hook.
func (s *Service) Diagnostic(ctx context.Context, r api.DiagnosticRecord) {
	if s == nil || s.diagnostics == nil {
		return
	}
	defer IsolatePanic()
	s.diagnostics(ctx, r)
}

// ProductEvent forwards one finite completed-action record to the host hook.
func (s *Service) ProductEvent(ctx context.Context, event api.ProductEvent) {
	if s == nil || s.productEvents == nil {
		return
	}
	defer IsolatePanic()
	s.productEvents(ctx, event)
}

// StartSpan starts a bounded traced span via the optional host tracer.
func (s *Service) StartSpan(ctx context.Context, spec api.TraceSpanSpec) (outCtx context.Context, end func(api.TraceSpanFinish)) {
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
		end = func(f api.TraceSpanFinish) {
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

func (s *Service) LogPipelineFailure(ctx context.Context, stage api.DiagnosticStage, result api.DiagnosticResult, backend api.DiagnosticBackend, kind api.DiagnosticContentKind, code api.Code) {
	if s == nil || s.log == nil {
		return
	}
	s.log.WarnContext(ctx, "pipeline.failed",
		"stage", string(stage),
		"result", string(result),
		"backend", string(backend),
		"content_kind", string(kind),
		"code", string(cmp.Or(code, api.CodeInternal)),
	)
}

func (s *Service) LogReconnectCatchup(result string, elapsed time.Duration) {
	result = audit.ReconnectCatchupResult(result)
	if s == nil || s.log == nil || result == "" {
		return
	}
	s.log.Debug("sync.reconnect_catchup", "result", result, "duration_ms", max(0, elapsed.Milliseconds()))
}

func (s *Service) NewPeerSendLog(backend api.DiagnosticBackend, kind api.DiagnosticContentKind) *PeerSendLog {
	return NewPeerSendLog(s.Logger(), backend, kind, time.Now())
}

// ---- internal audit recording helpers ----

func (s *Service) RecordSystem(generation int64, tp audit.StepType, actor, reason string, meta *api.AuditStepMeta) {
	System(s.Recorder(), generation, audit.StepRecord{
		Type: tp, Status: audit.StepOK, ActorID: actor, ReasonCode: reason, Meta: meta,
	})
}

func (s *Service) RecordDeviceChange(generation int64, step audit.StepType, deviceID, bindingID, backendID string) {
	if generation == 0 {
		return
	}
	s.RecordSystem(generation, step, deviceID, "", &api.AuditStepMeta{
		TargetID: deviceID, TargetKind: "device", BindingID: bindingID, BackendID: backendID,
	})
}

func (s *Service) RecordChannelChange(generation int64, step audit.StepType, channelID, backendID string) {
	if generation == 0 {
		return
	}
	s.RecordSystem(generation, step, channelID, "", &api.AuditStepMeta{
		TargetID: channelID, TargetKind: "channel", BackendID: backendID,
	})
}

func (s *Service) RecordHistoryRemoval(traceID, reason string) {
	rec := s.Recorder()
	if traceID == "" || rec == nil {
		return
	}
	tp, stage := audit.StepEndHistoryDeleted, audit.StageDeleted
	if reason == audit.ReasonHistoryRetention {
		tp, stage = audit.StepEndHistoryExpired, audit.StageExpired
	}
	rec.AppendStep(traceID, audit.StepRecord{
		Stage: audit.StageEnd, Type: tp, Status: audit.StepOK, ReasonCode: reason,
	})
	rec.UpdateTrace(traceID, func(u *audit.TraceUpdate) { u.StageEnd = stage })
}

func (s *Service) RecordHistoryCleanup(generation int64, removed int, reason string) {
	if generation != 0 && removed > 0 {
		s.RecordSystem(generation, audit.StepHistoryCleanup, "", reason, &api.AuditStepMeta{RemovedCount: &removed})
	}
}

func (s *Service) RecordExpiredHistory(generation int64, historyIDs []string) {
	rec := s.Recorder()
	if generation == 0 || rec == nil {
		return
	}
	for _, id := range historyIDs {
		s.RecordHistoryRemoval(rec.HistoryRef(generation, id), audit.ReasonHistoryRetention)
	}
	s.RecordHistoryCleanup(generation, len(historyIDs), audit.ReasonHistoryRetention)
}

func (s *Service) RecordEnrichment(generation int64, historyID, pluginID string, durationMs int64, err error) {
	rec := s.Recorder()
	if rec == nil {
		return
	}
	traceID := rec.HistoryRef(generation, historyID)
	if traceID == "" {
		return
	}
	st := audit.StepRecord{
		Stage: audit.StageProcessing, Type: audit.StepEnrichCompleted, Status: audit.StepOK,
		AtMs: time.Now().UnixMilli(), DurationMs: durationMs, ActorID: pluginID,
		Meta: &api.AuditStepMeta{ProcessorStage: "enricher"},
	}
	if err != nil {
		st.Type, st.Status, st.ReasonCode = audit.StepEnrichFailed, audit.StepFailed, audit.ReasonPluginError
	}
	rec.AppendStep(traceID, st)
}

func (s *Service) RecordCatchupDecision(peerID, result string) string {
	return Catchup(s.Recorder(), peerID, result)
}

func (s *Service) RecordCatchupReceiveDedup(traceID string) {
	rec := s.Recorder()
	if traceID == "" || rec == nil {
		return
	}
	rec.AppendStep(traceID, audit.StepRecord{
		Stage: audit.StageCapture, Type: audit.StepReceiveDedup, Status: audit.StepSkipped,
		ReasonCode: audit.ReasonDeduplicated, Meta: &api.AuditStepMeta{Trigger: audit.TriggerReconnectCatchup},
	})
}

func (s *Service) RecordCatchupApplyDeferred(traceID, reason string) {
	DeferCatchup(s.Recorder(), traceID, reason)
}

func (s *Service) RecordReceiveRejected(peer, backend, route string, kind api.DiagnosticContentKind, size int64, fileCount int, reason string) {
	gen := s.Generation()
	if gen == 0 {
		return
	}
	Block(s.Recorder(), &audit.TraceSummary{
		Generation: gen, Origin: "remote", EntryType: "receive", ContentType: string(kind),
		SizeBytes: size, ItemCount: fileCount, PrimaryReason: reason,
	}, audit.StepRecord{
		Type: audit.StepReceiveRejected, ActorID: peer,
		Meta: &api.AuditStepMeta{BackendID: backend, Route: route},
	})
}
