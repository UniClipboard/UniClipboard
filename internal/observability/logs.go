//go:build !unic_client

package observability

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/syncdiag"
)

var events = map[string]bool{"engine.created": true, "engine.started": true, "engine.stopped": true, "engine.closed": true, "pipeline.completed": true, "pipeline.failed": true, "host.failed": true, "config.reloaded": true, "config.rejected": true, "diagnostics.changed": true, "telemetry.degraded": true, "service.hang_detected": true}
var results = map[string]bool{"accepted": true, "baseline": true, "loop_prevented": true, "policy_filtered": true, "failed": true, "succeeded": true, "cancelled": true, "started": true, "superseded": true, "duplicate": true, "rejected": true, "deferred": true}

func safeRelayAttr(a slog.Attr, receive bool) (slog.Attr, bool) {
	if a.Value.Kind() != slog.KindString {
		return slog.Attr{}, false
	}
	v := a.Value.String()
	switch a.Key {
	case "inline_result":
		return a, !receive && (v == "inline" || v == "direct" || v == "presigned")
	case "relay_step":
		switch v {
		case "transfer_create", "transfer_create_http", "upload_grant", "storage_url", "object_put", "chunk_commit", "transfer_cleanup",
			"p2p_attempt", "relay_upload":
			return a, !receive
		case "sse_connect", "sse_heartbeat", "sse_disconnect", "sse_decode", "transfer_announced", "transfer_single_ready",
			"chunk_ready", "mailbox_poll", "assembly_admit", "download_chunk", "download_inline":
			return a, receive
		}
	case "result":
		switch v {
		case "succeeded", "failed", "cancelled":
			return a, true
		case "started", "closed", "accepted", "rejected", "duplicate", "ignored", "catch_up":
			return a, receive
		}
	case "relay_code":
		switch v {
		case "invalid_argument", "permission_denied", "not_found", "conflict", "limit_exceeded", "resource_exhausted",
			"unavailable", "invalid_storage_url", "dns", "timeout", "tls", "address_blocked", "redirect_blocked",
			"cancelled", "auth_unavailable", "invalid_response":
			return a, true
		case "eof", "stream_read", "policy":
			return a, receive
		}
	case "http_status":
		status, err := strconv.Atoi(v)
		return a, err == nil && len(v) == 3 && status >= 100 && status <= 599
	case "duration_us", "queue_us", "prepare_checks_us", "prepare_open_us", "prepare_encrypt_us", "request_build_us",
		"request_http_us", "response_decode_us", "auth_refresh_us", "before_get_conn_us", "get_conn_us", "dns_us", "tcp_us", "tls_us",
		"request_write_us", "response_wait_us", "response_headers_us", "offer_us", "chunks_duration_us", "verified_bps":
		_, err := strconv.ParseUint(v, 10, 63)
		return a, !receive && len(v) <= 19 && err == nil
	case "total_chunks", "p2p_chunks", "relay_chunks", "workers":
		_, err := strconv.ParseUint(v, 10, 16)
		return a, !receive && len(v) <= 5 && err == nil
	case "switch_reason":
		switch v {
		case "none", "offer_failed", "offer_refused", "offer_timeout", "chunk_failed", "disconnected", "progress_stall", "slow_progress",
			"verification_timeout", "relay_failed", "policy":
			return a, !receive
		}
	case "http_attempt":
		return a, !receive && (v == "1" || v == "2")
	case "connection_count":
		n, err := strconv.ParseUint(v, 10, 16)
		return a, !receive && len(v) <= 5 && err == nil && n > 0
	case "connection_reused":
		return a, !receive && (v == "true" || v == "false")
	case "relay_ray":
		_, err := strconv.ParseUint(v, 16, 64)
		return a, !receive && len(v) == 16 && v == strings.ToLower(v) && err == nil
	case "blocked_ip":
		if len(v) <= 39 {
			ip, err := netip.ParseAddr(v)
			return a, err == nil && ip.Zone() == "" && ip.Unmap().String() == v
		}
	case "relay_trigger":
		return a, receive && (v == "startup" || v == "reconnect" || v == "chunk_ready" || v == "manual")
	case "transfer_count":
		_, err := strconv.ParseUint(v, 10, 16)
		return a, receive && len(v) <= 5 && err == nil
	case "heartbeat_age_ms":
		_, err := strconv.ParseUint(v, 10, 63)
		return a, receive && len(v) <= 19 && err == nil
	}
	return slog.Attr{}, false
}

func safeHangAttr(a slog.Attr) (slog.Attr, bool) {
	if a.Value.Kind() != slog.KindString {
		return slog.Attr{}, false
	}
	v := a.Value.String()
	switch a.Key {
	case "service_probe", "status_probe":
		return a, v == "ok" || v == "timeout" || v == "error"
	case "goroutines":
		n, err := strconv.ParseUint(v, 10, 16)
		return a, err == nil && len(v) <= 5 && n > 0
	}
	return slog.Attr{}, false
}

func safePeerSendAttr(a slog.Attr) (slog.Attr, bool) {
	if a.Value.Kind() != slog.KindString {
		return slog.Attr{}, false
	}
	v := a.Value.String()
	switch a.Key {
	case "backend", "content_kind":
		return safeAttr(a)
	case "stage":
		return a, v == "queue" || v == "route" || v == "first_progress" || v == "failure" || v == "submission"
	case "code":
		return a, v == "lan_unreachable" || (!strings.Contains(v, " ") && validCode(v))
	case "lan_result":
		switch v {
		case "disabled", "unsupported", "no_listener", "no_candidate", "candidate_expired", "not_authorized",
			"endpoint_invalid", "dial_busy", "endpoint_closed", "no_subnet", "tcp_refused", "tcp_timeout", "tcp_failed",
			"tls_identity", "tls_failed", "confirmation_failed", "mixed_failure", "attach_failed", "connected",
			"peer_faster", "probe_timeout", "connection_lost", "cancelled":
			return a, true
		}
	case "initial_p2p_detail":
		return a, syncdiag.PathDetail(v)
	case "initial_p2p_path":
		return a, syncdiag.Path(v)
	case "duration_ms", "lan_ms", "lan_network_ms", "lan_db_wait_ms", "lan_auth_ms", "fallback_ms":
		_, err := strconv.ParseUint(v, 10, 63)
		return a, len(v) <= 19 && err == nil
	case "result":
		switch v {
		case "started", "cancelled", "superseded", "failed", "discarded", "no_targets", "disabled", "policy_filtered", "no_backend":
			return a, true
		}
	case "route":
		return a, v == "p2p" || v == "relay" || v == "hybrid" || v == "lan_direct"
	case "reason":
		switch v {
		case "no_session", "no_direct_session", "policy_forced", "session_lost", "idle_probe_timeout", "stream", "small_payload", "chunk_window", "local",
			"recent_stall", "progress_stall", "slow_progress", "verification_timeout", "offer_failed", "offer_timeout", "chunk_failed", "disconnected",
			"p2p_failed", "relay_failed", "receiver_bytes", "remote_receipt":
			return a, true
		}
	}
	return slog.Attr{}, false
}

func safeCaptureAttr(a slog.Attr) (slog.Attr, bool) {
	switch a.Key {
	case "duration_ms", "poll_age_ms", "reads", "observations", "failures",
		"image_reads", "image_imports", "image_observations", "image_persisted":
		if a.Value.Kind() == slog.KindInt64 && a.Value.Int64() >= 0 {
			return slog.String(a.Key, a.Value.String()), true
		}
	}
	if a.Value.Kind() != slog.KindString {
		return slog.Attr{}, false
	}
	switch a.Key {
	case "content_kind":
		if a.Value.String() == "image" {
			return a, true
		}
	case "phase":
		switch a.Value.String() {
		case "register", "session", "baseline", "poll", "listener", "read", "image", "import", "observe", "received", "reconcile", "heartbeat", "ready", "commands", "apply":
			return a, true
		}
	case "result":
		switch a.Value.String() {
		case "failed", "active", "stalled", "ready", "reconnecting", "blocked", "unchanged", "baseline", "empty", "echo", "submitted", "local_only", "preparing", "disabled", "no_targets", "too_large", "succeeded":
			return a, true
		}
	case "code":
		switch a.Value.String() {
		case "unavailable", "invalid_argument", "limit_exceeded", "unsupported", "permission_denied", "source_changed", "conflict", "invalid_state", "suspended", "resource_expired", "resource_exhausted", "in_use", "timeout", "cancelled", "closed":
			return a, true
		}
	}
	return slog.Attr{}, false
}

func safeClipboardApplyAttr(a slog.Attr) (slog.Attr, bool) {
	if a.Key == "duration_ms" && a.Value.Kind() == slog.KindInt64 && a.Value.Int64() >= 0 {
		return slog.String(a.Key, a.Value.String()), true
	}
	if a.Value.Kind() != slog.KindString {
		return slog.Attr{}, false
	}
	v := a.Value.String()
	switch a.Key {
	case "trigger":
		return a, v == "received" || v == "history"
	case "result":
		return a, v == "applied" || v == "failed" || v == "deferred" || v == "skipped"
	case "reason":
		switch v {
		case "superseded", "channel_disabled", "baseline_unavailable", "unverified_write", "local_changed",
			"sync_disabled", "begin_conflict", "begin_failed", "prewrite_cancelled",
			"snapshot_failed", "prewrite_changed", "prewrite_read_failed", "native_write_failed",
			"partial_write", "readback_failed", "readback_blocked", "readback_generation_changed",
			"readback_file_count_mismatch", "readback_file_path_mismatch", "readback_content_mismatch",
			"baseline_import_failed", "apply_result_rejected":
			return a, true
		}
	}
	return slog.Attr{}, false
}

func safeLANDiscoveryAttr(a slog.Attr) (slog.Attr, bool) {
	if a.Value.Kind() != slog.KindString {
		return slog.Attr{}, false
	}
	v := a.Value.String()
	switch a.Key {
	case "stage":
		switch v {
		case "link", "listener", "socket", "configure", "reconnect", "native_browse", "advertise", "browse":
			return a, true
		}
	case "operation":
		return a, syncdiag.LANOperation(v)
	case "errno", "native_code":
		number, err := strconv.ParseInt(v, 10, 32)
		return a, err == nil && number != 0 && (a.Key == "native_code" || number > 0) && strconv.FormatInt(number, 10) == v
	case "family":
		return a, v == "ipv4" || v == "ipv6" || v == "unknown"
	case "reason":
		switch v {
		case "unavailable", "in_use", "denied", "unsupported", "timeout", "io_failure", "no_candidate", "proof_failed", "dial_failed", "retry", "write_ok", "registered", "browsing":
			return a, true
		}
	}
	return slog.Attr{}, false
}

func safeReconnectCatchupAttr(a slog.Attr) (slog.Attr, bool) {
	switch a.Key {
	case "result":
		return a, a.Value.Kind() == slog.KindString && audit.ReconnectCatchupResult(a.Value.String()) != ""
	case "duration_ms":
		if a.Value.Kind() == slog.KindInt64 && a.Value.Int64() >= 0 {
			return slog.String(a.Key, a.Value.String()), true
		}
	}
	return slog.Attr{}, false
}

func safeAttr(a slog.Attr) (slog.Attr, bool) {
	if a.Value.Kind() != slog.KindString {
		return slog.Attr{}, false
	}
	v := a.Value.String()
	if len(v) > 256 {
		return slog.Attr{}, false
	}
	ok := false
	switch a.Key {
	case "stage":
		ok = stages[v] != nil
	case "result":
		ok = results[v]
	case "backend":
		ok = v == "none" || v == "tailcat" || v == "external"
	case "content_kind":
		ok = v == "text" || v == "image" || v == "files" || v == "mixed" || v == "unknown"
	case "code":
		ok = validCode(v) || v == "dns" || v == "tls" || v == "unauthorized" || v == "initialization_failed" || v == "restart_required"
	case "target":
		ok = v == "local" || v == "remote"
	case "source":
		ok = v == "config" || v == "override"
	}
	return a, ok
}

type handler struct {
	c       *Controller
	attrs   []slog.Attr
	grouped bool
}

func (h *handler) Enabled(_ context.Context, l slog.Level) bool {
	c := h.c
	c.mu.Lock()
	expired := c.expireLevelsLocked()
	local, _ := Level(c.levelLocked(0).Effective)
	remote, _ := Level(c.levelLocked(1).Effective)
	enabled := !c.closed && (l >= local || c.logs != nil && l >= remote)
	c.mu.Unlock()
	if expired {
		c.changed()
	}
	return enabled
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	n := &handler{c: h.c, attrs: append([]slog.Attr{}, h.attrs...), grouped: h.grouped}
	if !h.grouped {
		for _, a := range attrs {
			if a, ok := safeAttr(a); ok {
				n.attrs = append(n.attrs, a)
			}
		}
	}
	if len(n.attrs) > 7 {
		n.attrs = n.attrs[len(n.attrs)-7:]
	}
	return n
}
func (h *handler) WithGroup(name string) slog.Handler {
	n := *h
	if name != "" {
		n.grouped = true
	}
	return &n
}
func (h *handler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "history.decision" || r.Message == "clipboard.handoff" {
		h.historyDecision(r)
		return nil
	}
	relayReceive := r.Message == "sync.relay_receive"
	relay := relayReceive || r.Message == "sync.relay_send"
	peerSend := r.Message == "sync.peer_send"
	capture := r.Message == "desktop.clipboard_capture"
	clipboardApply := r.Message == "desktop.clipboard_apply"
	reconnectCatchup := r.Message == "sync.reconnect_catchup"
	lanDiscovery := r.Message == "sync.lan_discovery"
	localOnly := capture || relay || peerSend || clipboardApply || reconnectCatchup || lanDiscovery
	if !localOnly && !events[r.Message] {
		return nil
	}
	validate := safeAttr
	if relay {
		validate = func(a slog.Attr) (slog.Attr, bool) { return safeRelayAttr(a, relayReceive) }
	} else if peerSend {
		validate = safePeerSendAttr
	} else if capture {
		validate = safeCaptureAttr
	} else if clipboardApply {
		validate = safeClipboardApplyAttr
	} else if lanDiscovery {
		validate = safeLANDiscoveryAttr
	} else if reconnectCatchup {
		validate = safeReconnectCatchupAttr
	} else if r.Message == "service.hang_detected" {
		validate = safeHangAttr
	}
	fields := make(map[string]string, 7)
	for _, a := range h.attrs {
		if a, ok := validate(a); ok {
			fields[a.Key] = a.Value.String()
		}
	}
	if !h.grouped {
		r.Attrs(func(a slog.Attr) bool {
			if a, ok := validate(a); ok {
				fields[a.Key] = a.Value.String()
			}
			return true
		})
	}
	if lanDiscovery && ((r.Level != slog.LevelWarn && r.Level != slog.LevelDebug) || fields["stage"] == "" || fields["reason"] == "" || fields["family"] == "") {
		return nil
	}
	if capture && (fields["phase"] == "" || fields["result"] == "") {
		return nil
	}
	if relay && (fields["relay_code"] != "address_blocked" || fields["result"] != "failed") {
		delete(fields, "blocked_ip")
	}
	when := r.Time
	if when.IsZero() {
		when = time.Now()
	}
	when = when.UTC()
	clean := slog.NewRecord(when, r.Level, r.Message, 0)
	obj := make(map[string]any, len(fields)+3)
	obj["time"] = when.Format(time.RFC3339Nano)
	obj["level"] = r.Level.String()
	obj["msg"] = r.Message
	for k, v := range fields {
		obj[k] = v
		clean.AddAttrs(slog.String(k, v))
	}
	if reconnectCatchup && (r.Level != slog.LevelDebug || fields["result"] == "" || fields["duration_ms"] == "") {
		return nil
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return nil
	}
	encoded = append(encoded, '\n')
	c := h.c
	c.mu.Lock()
	expired := c.expireLevelsLocked()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	local, _ := Level(c.levelLocked(0).Effective)
	remote, _ := Level(c.levelLocked(1).Effective)
	g := c.logs
	if r.Level >= local {
		c.enqueueLocalLogLocked(encoded)
	}
	c.mu.Unlock()
	if expired {
		c.changed()
	}
	if !localOnly && g != nil && r.Level >= remote {
		if len(encoded) > 8192 {
			c.drop(1, 1, 1)
		} else {
			_ = g.handler.Handle(context.Background(), clean)
		}
	}
	return nil
}

// LogSyncConnection accepts only finite, local connection diagnostics. It
// bypasses the remote log bridge and respects the local log level. Startup
// failures (network_start and listener_start) are logged at WARN so default
// INFO diagnostic archives capture them; all other records stay at DEBUG.
func (c *Controller) LogSyncConnection(r syncdiag.Record) {
	if !r.ValidConnectionLog() {
		return
	}
	level := slog.LevelDebug
	levelText := "DEBUG"
	if r.Result == "failed" && (r.Phase == "network_start" || r.Phase == "listener_start") {
		level = slog.LevelWarn
		levelText = "WARN"
	}
	c.mu.Lock()
	expired := c.expireLevelsLocked()
	defer func() {
		if expired {
			c.changed()
		}
	}()
	defer c.mu.Unlock()
	local, _ := Level(c.levelLocked(0).Effective)
	if c.closed || level < local {
		return
	}
	obj := map[string]any{
		"time": time.Now().UTC().Format(time.RFC3339Nano), "level": levelText, "msg": "sync.connection",
		"phase": r.Phase, "direction": r.Direction, "result": r.Result, "reason": r.Reason, "duration_ms": r.Duration.Milliseconds(),
	}
	if r.Path != "" {
		obj["path"] = r.Path
	}
	encoded, err := json.Marshal(obj)
	if err == nil {
		c.enqueueLocalLogLocked(append(encoded, '\n'))
	}
}

// LogSyncTransfer accepts only finite, local P2P transfer diagnostics. It
// bypasses the remote log bridge and respects the local debug override.
func (c *Controller) LogSyncTransfer(r syncdiag.Record) {
	if !r.ValidTransferLog() {
		return
	}
	c.mu.Lock()
	expired := c.expireLevelsLocked()
	defer func() {
		if expired {
			c.changed()
		}
	}()
	defer c.mu.Unlock()
	if c.closed || c.levelLocked(0).Effective != "debug" {
		return
	}
	obj := map[string]any{
		"time":              time.Now().UTC().Format(time.RFC3339Nano),
		"level":             "DEBUG",
		"msg":               "sync.transfer",
		"direction":         r.Direction,
		"content_kind":      r.ContentKind,
		"result":            r.Result,
		"path":              r.Path,
		"declared_bytes":    r.Declared,
		"transferred_bytes": r.Bytes,
		"total_ms":          r.Duration.Milliseconds(),
		"body_ms":           r.BodyDuration.Milliseconds(),
	}
	if r.Direction == "outgoing" {
		obj["write_slot_ms"] = r.WriteSlotWait.Milliseconds()
		obj["ack_ms"] = r.AckWait.Milliseconds()
	}
	if r.ReceiptStage != "" {
		obj["receipt_stage"] = r.ReceiptStage
	}
	if r.Reason != "" {
		obj["reason"] = r.Reason
	}
	encoded, err := json.Marshal(obj)
	if err == nil {
		c.enqueueLocalLogLocked(append(encoded, '\n'))
	}
}

func (c *Controller) localDegraded(code string) {
	// Called only on state transitions. A remote exporter never receives this.
	obj := map[string]string{"time": time.Now().UTC().Format(time.RFC3339Nano), "level": "WARN", "msg": "telemetry.degraded", "code": code}
	b, _ := json.Marshal(obj)
	b = append(b, '\n')
	c.mu.Lock()
	expired := c.expireLevelsLocked()
	defer func() {
		if expired {
			c.changed()
		}
	}()
	defer c.mu.Unlock()
	level, _ := Level(c.levelLocked(0).Effective)
	if c.closed || slog.LevelWarn < level || time.Since(c.lastLocalError) < time.Minute {
		return
	}
	c.lastLocalError = time.Now()
	select {
	case c.local <- b:
	default:
		c.states[0].Dropped++
		c.drops[0][0]++
	}
}
