// Package audit implements the local-only clipboard lifecycle audit log backed
// by private SQLite segments with a single non-blocking writer,
// hard resource bounds, and a strict typed field allowlist.
package audit

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Hard resource limits defined by decision 0047.
const (
	DefaultMaxQueueLen       = 1024
	DefaultMaxEventMetaBytes = 2048
	DefaultMaxStepsPerTrace  = 128
	DefaultMaxDiskBytes      = 512 << 20 // 512 MiB
	DefaultRetention         = 30 * 24 * time.Hour
	DefaultPageLimit         = 50
	MaxPageLimit             = 200
	MaxIDBytes               = 128
	MaxSourceAppIDBytes      = 256
)

// TraceKind distinguishes clipboard lifecycle traces from system events.
type TraceKind string

const (
	KindCopy   TraceKind = "copy"
	KindSystem TraceKind = "system"
)

// Stage names for the 6-stage clipboard lifecycle plus system events.
type Stage string

const (
	StageCapture    Stage = "capture"
	StageProcessing Stage = "processing"
	StageCommit     Stage = "commit"
	StageSync       Stage = "sync"
	StageUse        Stage = "use"
	StageEnd        Stage = "end"
	StageSystem     Stage = "system"
)

// StageState summarizes the verified outcome of one lifecycle stage.
type StageState string

const (
	StageOK          StageState = "ok"
	StageBlocked     StageState = "blocked"
	StageWarn        StageState = "warn"
	StageDedup       StageState = "dedup"
	StageSkipped     StageState = "skipped"
	StagePending     StageState = "pending"
	StagePartial     StageState = "partial"
	StageFailed      StageState = "failed"
	StageActive      StageState = "active"
	StageDeleted     StageState = "deleted"
	StageExpired     StageState = "expired"
	StageTerminated  StageState = "terminated"
	StageUnknown     StageState = "unknown"
	StageUnavailable StageState = "unavailable"
)

// StepStatus is the verified status of an individual audit step.
type StepStatus string

const (
	StepOK          StepStatus = "ok"
	StepBlocked     StepStatus = "blocked"
	StepSkipped     StepStatus = "skipped"
	StepPending     StepStatus = "pending"
	StepInFlight    StepStatus = "in_flight"
	StepFailed      StepStatus = "failed"
	StepUnknown     StepStatus = "unknown"
	StepUnavailable StepStatus = "unavailable"
)

// Impact summarizes the overall local/network effect of a trace for filtering.
type Impact string

const (
	ImpactBlocked   Impact = "blocked"
	ImpactLocalOnly Impact = "local_only"
	ImpactSynced    Impact = "synced"
	ImpactPartial   Impact = "partial"
	ImpactPending   Impact = "pending"
	ImpactFailed    Impact = "failed"
	ImpactUnknown   Impact = "unknown"
	ImpactReceived  Impact = "received"
	ImpactSystem    Impact = "system"
)

// ReceiptStage records the highest verified delivery evidence for a target.
type ReceiptStage string

const (
	ReceiptNone            ReceiptStage = ""
	ReceiptLocalWritten    ReceiptStage = "local_written"
	ReceiptRelayStored     ReceiptStage = "relay_stored"
	ReceiptRemoteReceived  ReceiptStage = "remote_received"
	ReceiptRemoteDiscarded ReceiptStage = "remote_discarded"
)

// RouteOutcome records observed evidence for one transport route (P2P or Relay).
type RouteOutcome string

const (
	RouteNone            RouteOutcome = ""
	RouteAttempted       RouteOutcome = "attempted"
	RouteLocalWritten    RouteOutcome = "local_written"
	RouteRelayStored     RouteOutcome = "relay_stored"
	RouteRemoteReceived  RouteOutcome = "remote_received"
	RouteRemoteDiscarded RouteOutcome = "remote_discarded"
	RouteFailed          RouteOutcome = "failed"
	RouteTimeout         RouteOutcome = "timeout"
	RouteUnavailable     RouteOutcome = "unavailable"
	RouteCancelled       RouteOutcome = "cancelled"
)

// StepType is the fixed enumeration of audit step types.
type StepType string

const (
	StepCaptureAdmitted   StepType = "capture.admitted"
	StepCaptureBlocked    StepType = "capture.blocked"
	StepReceiveAdmitted   StepType = "receive.admitted"
	StepReceiveRejected   StepType = "receive.rejected"
	StepReceiveDedup      StepType = "receive.dedup"
	StepProcessorGuard    StepType = "processor.guard"
	StepProcessorAnnotate StepType = "processor.annotate"
	StepEnrichCompleted   StepType = "enrich.completed"
	StepEnrichFailed      StepType = "enrich.failed"
	StepCommitStored      StepType = "commit.stored"
	StepCommitDedup       StepType = "commit.dedup"
	StepCommitSkipped     StepType = "commit.skipped"
	StepCommitFailed      StepType = "commit.failed"
	StepSyncSkipped       StepType = "sync.skipped"
	StepSyncAttemptStart  StepType = "sync.attempt_started"
	StepSyncTargetRoute   StepType = "sync.target_route"
	StepSyncTargetResult  StepType = "sync.target_result"
	StepSyncAttemptFinish StepType = "sync.attempt_finished"
	StepReconnectCatchup  StepType = "sync.reconnect_catchup"
	StepUseApplied        StepType = "use.applied"
	StepUseActionInvoked  StepType = "use.action_invoked"
	StepUseActionFinished StepType = "use.action_finished"
	StepEndTerminated     StepType = "end.terminated"
	StepEndHistoryDeleted StepType = "end.history_deleted"
	StepEndHistoryExpired StepType = "end.history_expired"
	StepSystemEvent       StepType = "system.event"
	StepAuditCleared      StepType = "audit.cleared"
)

// Fixed allowlisted reason codes (never raw OS/plugin errors or user patterns).
const (
	ReasonNone                  = ""
	ReasonBlockedApp            = "blocked_app"
	ReasonConcealedType         = "concealed_type"
	ReasonTransientType         = "transient_type"
	ReasonAutoGenerated         = "auto_generated"
	ReasonPasswordManager       = "password_manager"
	ReasonPrivateKey            = "private_key"
	ReasonAPIToken              = "api_token"
	ReasonConnectionString      = "connection_string"
	ReasonCredential            = "credential"
	ReasonSensitiveFile         = "sensitive_file"
	ReasonCustomPattern         = "custom_pattern"
	ReasonCustomKeyword         = "custom_keyword"
	ReasonPolicyBlocked         = "policy_blocked"
	ReasonPolicyFiltered        = "policy_filtered"
	ReasonSyncDisabled          = "sync_disabled"
	ReasonAutoSyncDisabled      = "auto_sync_disabled"
	ReasonNoTargets             = "no_targets"
	ReasonNoBackend             = "no_backend"
	ReasonSizeLimit             = "size_limit"
	ReasonFilePolicy            = "file_policy"
	ReasonTimeout               = "timeout"
	ReasonPluginError           = "plugin_error"
	ReasonCancelled             = "cancelled"
	ReasonDeduplicated          = "deduplicated"
	ReasonNotPersisted          = "not_persisted"
	ReasonStorageError          = "storage_error"
	ReasonTransportError        = "transport_error"
	ReasonPeerDisconnected      = "peer_disconnected"
	ReasonPeerRejected          = "peer_rejected"
	ReasonRelayError            = "relay_error"
	ReasonRelayUnconfirmed      = "relay_unconfirmed"
	ReasonRemoteDiscarded       = "remote_discarded"
	ReasonSourceChanged         = "source_changed"
	ReasonStepLimit             = "step_limit"
	ReasonQueueOverflow         = "queue_overflow"
	ReasonWriteError            = "write_error"
	ReasonCatchupWriteFailed    = "write_failed"
	ReasonMetadataLimit         = "metadata_limit"
	ReasonDiskCap               = "disk_cap"
	ReasonServiceRestart        = "service_restart"
	ReasonHistoryRetention      = "history_retention"
	ReasonHistoryCountLimit     = "history_count_limit"
	ReasonHistoryStorageLimit   = "history_storage_limit"
	ReasonHistoryFileCacheLimit = "history_file_cache_limit"
	ReasonClipboardConflict     = "clipboard_conflict"
	ReasonClipboardPermission   = "clipboard_permission"
	ReasonClipboardBaseline     = "clipboard_baseline_unavailable"
	ReasonLocalClipboardChanged = "local_clipboard_changed"
	ReasonSuperseded            = "superseded"
	ReasonCandidateUnavailable  = "candidate_unavailable"
	ReasonDetailLimit           = "detail_limit"
	ReasonTargetIDUnavailable   = "target_identity_unavailable"
	ReasonUnknown               = "unknown"

	ReasonLargeFileAutoSyncBlocked = "large_file_auto_sync_blocked"
)

var allowedReasons = map[string]struct{}{
	ReasonNone:                  {},
	ReasonBlockedApp:            {},
	ReasonConcealedType:         {},
	ReasonTransientType:         {},
	ReasonAutoGenerated:         {},
	ReasonPasswordManager:       {},
	ReasonPrivateKey:            {},
	ReasonAPIToken:              {},
	ReasonConnectionString:      {},
	ReasonCredential:            {},
	ReasonSensitiveFile:         {},
	ReasonCustomPattern:         {},
	ReasonCustomKeyword:         {},
	ReasonPolicyBlocked:         {},
	ReasonPolicyFiltered:        {},
	ReasonSyncDisabled:          {},
	ReasonAutoSyncDisabled:      {},
	ReasonNoTargets:             {},
	ReasonNoBackend:             {},
	ReasonSizeLimit:             {},
	ReasonFilePolicy:            {},
	ReasonTimeout:               {},
	ReasonPluginError:           {},
	ReasonCancelled:             {},
	ReasonDeduplicated:          {},
	ReasonNotPersisted:          {},
	ReasonStorageError:          {},
	ReasonTransportError:        {},
	ReasonPeerDisconnected:      {},
	ReasonPeerRejected:          {},
	ReasonRelayError:            {},
	ReasonRelayUnconfirmed:      {},
	ReasonRemoteDiscarded:       {},
	ReasonSourceChanged:         {},
	ReasonStepLimit:             {},
	ReasonQueueOverflow:         {},
	ReasonWriteError:            {},
	ReasonCatchupWriteFailed:    {},
	ReasonMetadataLimit:         {},
	ReasonDiskCap:               {},
	ReasonServiceRestart:        {},
	ReasonHistoryRetention:      {},
	ReasonHistoryCountLimit:     {},
	ReasonHistoryStorageLimit:   {},
	ReasonHistoryFileCacheLimit: {},
	ReasonClipboardConflict:     {},
	ReasonClipboardPermission:   {},
	ReasonClipboardBaseline:     {},
	ReasonLocalClipboardChanged: {},
	ReasonSuperseded:            {},
	ReasonCandidateUnavailable:  {},
	ReasonDetailLimit:           {},
	ReasonTargetIDUnavailable:   {},
	ReasonUnknown:               {},

	ReasonLargeFileAutoSyncBlocked: {},
}

const TriggerReconnectCatchup = "reconnect_catchup"

func normalizeTrigger(trigger string) string {
	return sanitizeEnum(trigger, "auto", "explicit", "retry", "restore", "history_send", TriggerReconnectCatchup)
}

// ReconnectCatchupResult accepts only finite outcomes safe for local evidence.
func ReconnectCatchupResult(result string) string {
	return sanitizeEnum(result, "requested", "accepted", "unsupported", "no_candidate", "already_received", "superseded",
		"sync_disabled", "policy_blocked", "permission_denied", "candidate_unavailable", "duplicate", "timeout", "session_ended", "write_failed", "failed")
}

// NormalizeReason maps any string to an allowlisted reason code. Unknown inputs
// collapse to ReasonUnknown so raw error strings can never enter audit storage.
func NormalizeReason(code string) string {
	code = strings.TrimSpace(strings.ToLower(code))
	if _, ok := allowedReasons[code]; ok {
		return code
	}
	if code == "token" {
		return ReasonAPIToken
	}
	return ReasonUnknown
}

var allowedOSMarkers = map[string]struct{}{
	"":                 {},
	"concealed":        {},
	"transient":        {},
	"auto_generated":   {},
	"password_manager": {},
	"blocked_app":      {},
}

// NormalizeOSMarker validates fixed OS clipboard marker types.
func NormalizeOSMarker(marker string) string {
	marker = strings.TrimSpace(strings.ToLower(marker))
	if _, ok := allowedOSMarkers[marker]; ok {
		return marker
	}
	return ""
}

var allowedOrigins = map[string]struct{}{
	"local_system":   {},
	"explicit":       {},
	"action":         {},
	"remote":         {},
	"external":       {},
	"host_block":     {},
	"legacy_history": {},
	"system":         {},
}

// NormalizeOrigin validates fixed trace origin values.
func NormalizeOrigin(origin string) string {
	origin = strings.TrimSpace(strings.ToLower(origin))
	if _, ok := allowedOrigins[origin]; ok {
		return origin
	}
	return "local_system"
}

var allowedContentTypes = map[string]struct{}{
	"":          {},
	"text":      {},
	"image":     {},
	"files":     {},
	"directory": {},
	"mixed":     {},
	"unknown":   {},
}

// NormalizeContentType validates fixed content type labels.
func NormalizeContentType(ct string) string {
	ct = strings.TrimSpace(strings.ToLower(ct))
	if _, ok := allowedContentTypes[ct]; ok {
		return ct
	}
	return "unknown"
}

// NewID generates a random opaque audit identifier with the given prefix.
func NewID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// SanitizeToken bounds an opaque identifier and strips control characters.
func SanitizeToken(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if s == "" || maxBytes <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(s), maxBytes))
	for _, r := range s {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			continue
		}
		n := utf8.RuneLen(r)
		if n < 0 || b.Len()+n > maxBytes {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ReceivePath records the payload credited to one contributing route.
type ReceivePath struct {
	Chunks        *int   `json:"chunks,omitempty"`
	Bytes         int64  `json:"bytes"`
	DurationMs    *int64 `json:"duration_ms,omitempty"`
	TransportPath string `json:"transport_path,omitempty"` // direct | derp | peer_relay | unknown (P2P only)
}

// ReceiveTransfer records the payload paths observed by the local receiver.
type ReceiveTransfer struct {
	Route        string       `json:"route"`
	DeliveryMode string       `json:"delivery_mode,omitempty"`
	P2P          *ReceivePath `json:"p2p,omitempty"`
	Relay        *ReceivePath `json:"relay,omitempty"`
}

func (t *ReceiveTransfer) sanitized() *ReceiveTransfer {
	if t == nil {
		return nil
	}
	clean := *t
	clean.Route = sanitizeEnum(t.Route, "p2p", "relay", "hybrid", "lan_direct")
	clean.DeliveryMode = sanitizeEnum(t.DeliveryMode, "live", "catchup")
	if clean.Route == "" {
		return nil
	}
	if t.P2P != nil {
		p := *t.P2P
		p.TransportPath = sanitizeEnum(p.TransportPath, "direct", "derp", "peer_relay", "unknown")
		clean.P2P = &p
	}
	if t.Relay != nil {
		r := *t.Relay
		r.TransportPath = ""
		clean.Relay = &r
	}
	return &clean
}

// StepMeta is the strictly typed, allowlisted metadata payload for an audit step.
// No arbitrary map or free-form error text is permitted.
type StepMeta struct {
	ProcessorStage   string           `json:"processor_stage,omitempty"` // guard | annotate | enricher
	Persist          *bool            `json:"persist,omitempty"`
	Sync             *bool            `json:"sync,omitempty"`
	ExpireSeconds    *int64           `json:"expire_seconds,omitempty"`
	AddedTags        []string         `json:"added_tags,omitempty"`
	OnErrorPolicy    string           `json:"on_error_policy,omitempty"` // continue | block_sync
	Deduplicated     *bool            `json:"deduplicated,omitempty"`
	TargetID         string           `json:"target_id,omitempty"`
	TargetKind       string           `json:"target_kind,omitempty"` // device | channel | repository | provider
	BackendID        string           `json:"backend_id,omitempty"`
	BindingID        string           `json:"binding_id,omitempty"`
	Route            string           `json:"route,omitempty"`          // p2p | relay | channel
	TransportPath    string           `json:"transport_path,omitempty"` // direct | derp | peer_relay | unknown
	RouteOutcome     string           `json:"route_outcome,omitempty"`
	ReceiptStage     string           `json:"receipt_stage,omitempty"`
	Disposition      string           `json:"disposition,omitempty"`
	Trigger          string           `json:"trigger,omitempty"`
	Replayed         *bool            `json:"replayed,omitempty"`
	ActionKey        string           `json:"action_key,omitempty"`
	ExternalEffect   string           `json:"external_effect,omitempty"` // none | confirmed | unknown
	ChildTraceID     string           `json:"child_trace_id,omitempty"`
	ParentTraceID    string           `json:"parent_trace_id,omitempty"`
	OSMarker         string           `json:"os_marker,omitempty"`
	SourceAppID      string           `json:"source_app_id,omitempty"`
	SourceAppName    string           `json:"source_app_name,omitempty"`
	ContentType      string           `json:"content_type,omitempty"`
	SizeBytes        *int64           `json:"size_bytes,omitempty"`
	ItemCount        *int             `json:"item_count,omitempty"`
	TargetCount      *int             `json:"target_count,omitempty"`
	ConfirmedCount   *int             `json:"confirmed_count,omitempty"`
	RelayStoredCount *int             `json:"relay_stored_count,omitempty"`
	FailedCount      *int             `json:"failed_count,omitempty"`
	RemovedCount     *int             `json:"removed_count,omitempty"`
	ReceiveTransfer  *ReceiveTransfer `json:"receive_transfer,omitempty"`
}

// Encode sanitizes StepMeta into bounded allowlisted JSON. If the encoded JSON
// exceeds maxBytes, it falls back to a minimal object and returns truncated=true.
func (m StepMeta) Encode(maxBytes int) (encoded string, truncated bool) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxEventMetaBytes
	}
	clean := StepMeta{
		ProcessorStage:   sanitizeEnum(m.ProcessorStage, "guard", "annotate", "enricher"),
		Persist:          m.Persist,
		Sync:             m.Sync,
		ExpireSeconds:    m.ExpireSeconds,
		OnErrorPolicy:    sanitizeEnum(m.OnErrorPolicy, "continue", "block_sync"),
		Deduplicated:     m.Deduplicated,
		TargetID:         SanitizeToken(m.TargetID, MaxIDBytes),
		TargetKind:       sanitizeEnum(m.TargetKind, "device", "channel", "repository", "provider"),
		BackendID:        SanitizeToken(m.BackendID, MaxIDBytes),
		BindingID:        SanitizeToken(m.BindingID, MaxIDBytes),
		Route:            sanitizeEnum(m.Route, "p2p", "relay", "channel", "lan_direct"),
		TransportPath:    sanitizeEnum(m.TransportPath, "direct", "derp", "peer_relay", "unknown"),
		RouteOutcome:     SanitizeToken(m.RouteOutcome, 32),
		ReceiptStage:     SanitizeToken(m.ReceiptStage, 32),
		Disposition:      SanitizeToken(m.Disposition, 32),
		Trigger:          normalizeTrigger(m.Trigger),
		Replayed:         m.Replayed,
		ActionKey:        safeActionKey(m.ActionKey),
		ExternalEffect:   sanitizeEnum(m.ExternalEffect, "none", "confirmed", "unknown"),
		ChildTraceID:     SanitizeToken(m.ChildTraceID, MaxIDBytes),
		ParentTraceID:    SanitizeToken(m.ParentTraceID, MaxIDBytes),
		OSMarker:         NormalizeOSMarker(m.OSMarker),
		SourceAppID:      sourceAppID(m.SourceAppID),
		ContentType:      NormalizeContentType(m.ContentType),
		SizeBytes:        m.SizeBytes,
		ItemCount:        m.ItemCount,
		TargetCount:      m.TargetCount,
		ConfirmedCount:   m.ConfirmedCount,
		RelayStoredCount: m.RelayStoredCount,
		FailedCount:      m.FailedCount,
		RemovedCount:     m.RemovedCount,
		ReceiveTransfer:  m.ReceiveTransfer.sanitized(),
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return "{}", true
	}
	if len(raw) <= maxBytes {
		return string(raw), false
	}
	return "{}", true
}

func safeActionKey(v string) string {
	pluginID, actionID, ok := strings.Cut(v, "/")
	if !ok || pluginID == "" || actionID == "" || len(v) > MaxIDBytes {
		return ""
	}
	for _, part := range []string{pluginID, actionID} {
		if part == "." || part == ".." {
			return ""
		}
		for _, c := range part {
			switch {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
			default:
				return ""
			}
		}
	}
	return v
}

func sourceAppID(v string) string {
	if strings.ContainsAny(v, "/\\:@\r\n\t") || strings.IndexFunc(v, unicode.IsControl) >= 0 || len(v) > MaxSourceAppIDBytes || !utf8.ValidString(v) {
		return ""
	}
	return strings.TrimSpace(v)
}

func sanitizeEnum(v string, allowed ...string) string {
	v = strings.TrimSpace(strings.ToLower(v))
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return ""
}

// StageSummary holds the 6-stage state vector for a trace.
type StageSummary struct {
	Capture    StageState `json:"capture"`
	Processing StageState `json:"processing"`
	Commit     StageState `json:"commit"`
	Sync       StageState `json:"sync"`
	Use        StageState `json:"use"`
	End        StageState `json:"end"`
}

// TraceSummary is a paginated list item for GET /v1/audit/traces.
type TraceSummary struct {
	Generation        int64        `json:"-"`
	TraceID           string       `json:"trace_id"`
	Kind              TraceKind    `json:"kind"`
	Origin            string       `json:"origin"`
	EntryType         string       `json:"entry_type,omitempty"`
	HistoryID         string       `json:"history_id,omitempty"`
	ParentTraceID     string       `json:"parent_trace_id,omitempty"`
	RequestID         string       `json:"request_id,omitempty"`
	SourceAppID       string       `json:"source_app_id,omitempty"`
	SourceAppName     string       `json:"source_app_name,omitempty"`
	SourceAppPlatform string       `json:"source_app_platform,omitempty"`
	OSMarker          string       `json:"os_marker,omitempty"`
	ContentType       string       `json:"content_type,omitempty"`
	SizeBytes         int64        `json:"size_bytes"`
	ItemCount         int          `json:"item_count,omitempty"`
	Impact            Impact       `json:"impact"`
	PrimaryReason     string       `json:"primary_reason,omitempty"`
	Incomplete        bool         `json:"incomplete,omitempty"`
	IncompleteReason  string       `json:"incomplete_reason,omitempty"`
	CreatedMs         int64        `json:"created_ms"`
	UpdatedMs         int64        `json:"updated_ms"`
	Stages            StageSummary `json:"stages"`
	TargetIDs         []string     `json:"target_ids,omitempty"`
	AttemptCount      int          `json:"attempt_count,omitempty"`
	StepCount         int          `json:"step_count,omitempty"`
}

// StepRecord is one ordered allowlisted step inside a trace detail.
type StepRecord struct {
	Seq         int        `json:"seq"`
	Stage       Stage      `json:"stage"`
	Type        StepType   `json:"type"`
	Status      StepStatus `json:"status"`
	AtMs        int64      `json:"at_ms"`
	DurationMs  int64      `json:"duration_ms"`
	ActorID     string     `json:"actor_id,omitempty"`
	AttemptID   string     `json:"attempt_id,omitempty"`
	OperationID string     `json:"operation_id,omitempty"`
	ReasonCode  string     `json:"reason_code,omitempty"`
	Meta        *StepMeta  `json:"meta,omitempty"`
}

// TargetRecord captures per-target route outcomes and verified receipt stage.
type TargetRecord struct {
	TargetID     string       `json:"target_id"`
	TargetKind   string       `json:"target_kind"`
	BackendID    string       `json:"backend_id"`
	Status       string       `json:"status"`
	ReceiptStage ReceiptStage `json:"receipt_stage,omitempty"`
	P2POutcome   RouteOutcome `json:"p2p_outcome,omitempty"`
	RelayOutcome RouteOutcome `json:"relay_outcome,omitempty"`
	ReasonCode   string       `json:"reason_code,omitempty"`
	UpdatedMs    int64        `json:"updated_ms"`
}

// AttemptRecord captures one accepted send attempt for a trace.
type AttemptRecord struct {
	AttemptID   string         `json:"attempt_id"`
	RequestID   string         `json:"request_id,omitempty"`
	OperationID string         `json:"operation_id,omitempty"`
	Trigger     string         `json:"trigger"`
	Disposition string         `json:"disposition"`
	ReasonCode  string         `json:"reason_code,omitempty"`
	StartedMs   int64          `json:"started_ms"`
	FinishedMs  int64          `json:"finished_ms,omitempty"`
	InFlight    bool           `json:"in_flight,omitempty"`
	Targets     []TargetRecord `json:"targets,omitempty"`
}

// TraceDetail is the full allowlisted response for GET /v1/audit/traces/{id}.
type TraceDetail struct {
	Trace                TraceSummary    `json:"trace"`
	Steps                []StepRecord    `json:"steps"`
	Attempts             []AttemptRecord `json:"attempts,omitempty"`
	ChildTraceIDs        []string        `json:"child_trace_ids,omitempty"`
	ParentTraceAvailable bool            `json:"parent_trace_available"`
}

// GapWindow describes a known collection gap window where audit events may be missing.
type GapWindow struct {
	StartedMs    int64  `json:"started_ms"`
	EndedMs      int64  `json:"ended_ms"`
	Reason       string `json:"reason"`
	DroppedCount int64  `json:"dropped_count,omitempty"`
}

// Availability reports the current state of local audit collection independently
// of whether a filtered query returned matches.
type Availability struct {
	Status          string      `json:"status"` // healthy | degraded | unavailable
	Degraded        bool        `json:"degraded,omitempty"`
	DroppedCount    int64       `json:"dropped_count,omitempty"`
	QueueDepth      int         `json:"queue_depth,omitempty"`
	QueueCapacity   int         `json:"queue_capacity,omitempty"`
	RetentionDays   int         `json:"retention_days,omitempty"`
	DiskBytes       int64       `json:"disk_bytes,omitempty"`
	DiskLimitBytes  int64       `json:"disk_limit_bytes,omitempty"`
	LastErrorReason string      `json:"last_error_reason,omitempty"`
	Gaps            []GapWindow `json:"gaps,omitempty"`
}

// ListQuery filters and paginates audit traces.
type ListQuery struct {
	SinceMs        int64
	UntilMs        int64
	Kind           TraceKind
	TraceID        string
	HistoryID      string
	Origin         string
	ContentType    string
	TargetID       string
	Impact         Impact
	ReasonCode     string
	Search         string // matches trace_id, history_id, target_id, reason_code, or source_app_id
	Cursor         string
	Limit          int
	ExportBeforeMs int64 // creation-time upper bound for export batches
}

// ListResult is the paginated response for GET /v1/audit/traces.
type ListResult struct {
	Traces       []TraceSummary `json:"traces"`
	NextCursor   string         `json:"next_cursor,omitempty"`
	Availability Availability   `json:"availability"`
}
