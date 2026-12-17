package observability

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"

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
		case "none", "offer_failed", "offer_refused", "offer_timeout", "chunk_failed", "disconnected", "progress_stall",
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
		return a, v == "queue" || v == "route" || v == "first_progress"
	case "lan_result":
		switch v {
		case "disabled", "unsupported", "no_listener", "no_candidate", "candidate_expired", "not_authorized",
			"endpoint_invalid", "dial_busy", "endpoint_closed", "no_subnet", "tcp_refused", "tcp_timeout", "tcp_failed",
			"tls_identity", "tls_failed", "confirmation_failed", "mixed_failure", "attach_failed", "connected":
			return a, true
		}
	case "initial_p2p_detail":
		return a, syncdiag.PathDetail(v)
	case "initial_p2p_path":
		return a, syncdiag.Path(v)
	case "duration_ms", "lan_ms":
		_, err := strconv.ParseUint(v, 10, 63)
		return a, len(v) <= 19 && err == nil
	case "result":
		return a, v == "started" || v == "cancelled" || v == "superseded"
	case "route":
		return a, v == "p2p" || v == "relay" || v == "hybrid" || v == "lan_direct"
	case "reason":
		switch v {
		case "no_session", "no_direct_session", "policy_forced", "session_lost", "idle_probe_timeout", "stream", "small_payload", "chunk_window", "local",
			"recent_stall", "progress_stall", "verification_timeout", "offer_failed", "offer_timeout", "chunk_failed", "disconnected",
			"p2p_failed", "relay_failed", "receiver_bytes", "remote_receipt":
			return a, true
		}
	}
	return slog.Attr{}, false
}

func safeCaptureAttr(a slog.Attr) (slog.Attr, bool) {
	if (a.Key == "duration_ms" || a.Key == "poll_age_ms" || a.Key == "reads" || a.Key == "observations" || a.Key == "failures") && a.Value.Kind() == slog.KindInt64 && a.Value.Int64() >= 0 {
		return slog.String(a.Key, a.Value.String()), true
	}
	if a.Value.Kind() != slog.KindString {
		return slog.Attr{}, false
	}
	switch a.Key {
	case "phase":
		switch a.Value.String() {
		case "register", "session", "baseline", "poll", "listener", "read", "image", "import", "observe", "received", "reconcile", "heartbeat", "ready", "commands", "apply":
			return a, true
		}
	case "result":
		switch a.Value.String() {
		case "failed", "active", "stalled", "ready", "reconnecting", "blocked", "unchanged", "baseline", "empty", "echo", "submitted", "local_only", "preparing", "disabled", "no_targets", "too_large":
			return a, true
		}
	case "code":
		switch a.Value.String() {
		case "unavailable", "invalid_argument", "limit_exceeded", "unsupported", "permission_denied", "source_changed", "conflict", "invalid_state", "suspended", "resource_expired", "resource_exhausted", "in_use", "timeout":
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
		return a, v == "applied" || v == "failed" || v == "deferred"
	case "reason":
		switch v {
		case "snapshot_failed", "prewrite_changed", "prewrite_read_failed", "native_write_failed",
			"partial_write", "readback_failed", "readback_blocked", "readback_generation_changed",
			"readback_file_count_mismatch", "readback_file_path_mismatch", "readback_content_mismatch",
			"baseline_import_failed", "apply_result_rejected":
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
	relayReceive := r.Message == "sync.relay_receive"
	relay := relayReceive || r.Message == "sync.relay_send"
	peerSend := r.Message == "sync.peer_send"
	capture := r.Message == "desktop.clipboard_capture"
	clipboardApply := r.Message == "desktop.clipboard_apply"
	reconnectCatchup := r.Message == "sync.reconnect_catchup"
	localOnly := capture || relay || peerSend || clipboardApply || reconnectCatchup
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
// bypasses the remote log bridge and respects the local debug override.
func (c *Controller) LogSyncConnection(r syncdiag.Record) {
	if !r.ValidConnectionLog() {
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
		"time": time.Now().UTC().Format(time.RFC3339Nano), "level": "DEBUG", "msg": "sync.connection",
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

func (c *Controller) enqueueLocalLogLocked(encoded []byte) {
	if len(encoded) > 8192 {
		c.states[0].Dropped++
		c.drops[0][1]++
		return
	}
	select {
	case c.local <- encoded:
	default:
		c.states[0].Dropped++
		c.drops[0][0]++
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
func (c *Controller) localWorker() {
	defer close(c.localDone)
	base, err := os.OpenRoot(c.opts.Dir)
	if err != nil {
		c.drainLocal(nil)
		return
	}
	defer func() { _ = base.Close() }()
	if err = base.Mkdir("logs", 0700); err != nil && !os.IsExist(err) {
		c.drainLocal(nil)
		return
	}
	st, err := base.Lstat("logs")
	if err != nil || !st.IsDir() {
		c.drainLocal(nil)
		return
	}
	if runtime.GOOS != "android" {
		if err := base.Chmod("logs", 0700); err != nil {
			c.drainLocal(nil)
			return
		}
	}
	root, err := base.OpenRoot("logs")
	if err != nil {
		c.drainLocal(nil)
		return
	}
	defer func() { _ = root.Close() }()
	if runtime.GOOS == "android" {
		if err := chmodAndroidLogDirectory(root, st); err != nil {
			c.drainLocal(nil)
			return
		}
	}
	// OpenRoot confines operations, including symlink resolution, to UNIC_HOME.
	var f *os.File
	var size int64
	var opened time.Time
	// Engine and Desktop startup writers share the retained segment budget.
	// Serialize rotation with append across the local writer processes.
	retention := lockedfile.MutexAt(filepath.Join(c.opts.Dir, "logs", "retention.lock"))
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()
	write := func(b []byte) error {
		c.mirrorLocal(b)
		unlock, err := retention.Lock()
		if err != nil {
			return err
		}
		defer unlock()
		if f != nil && (size+int64(len(b)) > 4<<20 || time.Since(opened) >= 7*24*time.Hour) {
			_ = f.Close()
			f = nil
			size = 0
		}
		if err := pruneLogs(root, int64(len(b))); err != nil {
			return err
		}
		if f != nil {
			// Another writer, or this retention pass, can remove the old
			// segment. Reopen instead of writing to an unlinked file.
			current, currentErr := root.Lstat(filepath.Base(f.Name()))
			original, originalErr := f.Stat()
			if currentErr != nil || originalErr != nil || !os.SameFile(current, original) {
				_ = f.Close()
				f = nil
				size = 0
			}
		}
		if f == nil {
			opened = time.Now()
			var err error
			f, err = root.OpenFile(fmt.Sprintf("segment-%d.jsonl", time.Now().UnixNano()), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
		}
		n, err := f.Write(b)
		size += int64(n)
		return err
	}
	drainQueued := func() {
		for {
			select {
			case b := <-c.local:
				if err := write(b); err != nil {
					c.drop(0, 3, 1)
				}
			default:
				return
			}
		}
	}
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case b := <-c.local:
			if err := write(b); err != nil {
				c.drop(0, 3, 1)
			}
		case ack := <-c.localFlush:
			drainQueued()
			if f != nil {
				_ = f.Sync()
			}
			close(ack)
		case <-ticker.C:
			if unlock, err := retention.Lock(); err == nil {
				_ = pruneLogs(root, 0)
				unlock()
			}
		case <-c.localStop:
			drainQueued()
			return
		}
	}
}

func chmodAndroidLogDirectory(root *os.Root, expected fs.FileInfo) error {
	// Android blocks the fchmodat2 syscall used by Root.Chmod.
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	current, err := dir.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(expected, current) {
		return os.ErrInvalid
	}
	return dir.Chmod(0700)
}

func (c *Controller) mirrorLocal(b []byte) {
	if c.opts.LocalOutput != nil {
		func() { defer func() { _ = recover() }(); c.opts.LocalOutput(b) }()
	}
}
func (c *Controller) drainLocal(_ error) {
	drainQueued := func() {
		for {
			select {
			case b := <-c.local:
				c.mirrorLocal(b)
				c.drop(0, 3, 1)
			default:
				return
			}
		}
	}
	for {
		select {
		case b := <-c.local:
			c.mirrorLocal(b)
			c.drop(0, 3, 1)
		case ack := <-c.localFlush:
			drainQueued()
			close(ack)
		case <-c.localStop:
			drainQueued()
			return
		}
	}
}

// FlushLocal waits until already-enqueued local log records are processed by
// the local worker, up to ctx cancellation. It is reserved for explicit local
// diagnostic export and must never be called from Engine business callbacks.
func (c *Controller) FlushLocal(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	ack := make(chan struct{})
	select {
	case c.localFlush <- ack:
	case <-c.localDone:
		return true
	case <-ctx.Done():
		return false
	}
	select {
	case <-ack:
		return true
	case <-c.localDone:
		return true
	case <-ctx.Done():
		return false
	}
}
func pruneLogs(root *os.Root, incoming int64) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	type segment struct {
		name    string
		created time.Time
		size    int64
	}
	var files []segment
	var total int64
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "segment-") || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 || e.IsDir() {
			return fmt.Errorf("unsafe log entry")
		}
		ns, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(e.Name(), "segment-"), ".jsonl"), 10, 64)
		if err != nil {
			continue
		}
		st, err := e.Info()
		if err != nil {
			return err
		}
		files = append(files, segment{e.Name(), time.Unix(0, ns), st.Size()})
		total += st.Size()
	}
	sort.Slice(files, func(i, j int) bool { return files[i].created.Before(files[j].created) })
	for _, f := range files {
		if total+incoming <= 20<<20 && time.Since(f.created) <= 7*24*time.Hour {
			continue
		}
		if err := root.Remove(f.name); err != nil {
			return err
		}
		total -= f.size
	}
	return nil
}
