package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func auditRoutes(mux *http.ServeMux, b api.Backend) {
	ab, ok := b.(api.AuditBackend)
	if !ok {
		return
	}

	// Keep per-route queues out of profiles that never request audit data.
	routes := sync.OnceValue(func() *http.ServeMux {
		m := http.NewServeMux()
		registerAuditRoutes(m, ab)
		return m
	})
	mux.HandleFunc("/v1/audit/", func(w http.ResponseWriter, r *http.Request) { routes().ServeHTTP(w, r) })
}

func registerAuditRoutes(mux *http.ServeMux, ab api.AuditBackend) {
	mux.Handle("GET /v1/audit/traces", boundedRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, err := auditQuery(r.URL.Query())
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}

		res, err := ab.ListAuditTraces(r.Context(), q)
		if err != nil {
			fail(w, 500, err)
			return
		}
		if res.Traces == nil {
			res.Traces = []engineapi.AuditTraceSummary{}
		}
		reply(w, 200, res)
	}), 8))

	mux.Handle("GET /v1/audit/traces/{id}", boundedRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.PathValue("id"))
		if id == "" {
			fail(w, 400, &api.Error{Message: "trace id is required", Reason: "invalid_argument"})
			return
		}
		detail, found, err := ab.GetAuditTrace(r.Context(), id)
		if err != nil {
			fail(w, 500, err)
			return
		}
		if !found {
			fail(w, 404, &api.Error{Message: "audit trace not found", Reason: "not_found"})
			return
		}
		if detail.Steps == nil {
			detail.Steps = []engineapi.AuditStep{}
		}
		reply(w, 200, detail)
	}), 8))

	mux.Handle("POST /v1/audit/capture-block", boundedRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rep engineapi.CaptureBlockReport
		if !decodeAuditRequest(w, r, &rep) {
			return
		}
		tid, err := ab.RecordCaptureBlock(r.Context(), rep)
		if err != nil {
			fail(w, 500, err)
			return
		}
		reply(w, 200, map[string]string{"trace_id": tid})
	}), 8))

	if management, ok := ab.(api.AuditManagementBackend); ok {
		auditManagementRoutes(mux, management)
	}
	if perf, ok := ab.(api.AuditPerfBackend); ok {
		auditPerfRoutes(mux, perf)
	}
}

func auditPerfRoutes(mux *http.ServeMux, perf api.AuditPerfBackend) {
	mux.Handle("GET /v1/audit/perf", boundedRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		qs := r.URL.Query()
		q := engineapi.AuditPluginPerfQuery{
			Window:  strings.TrimSpace(qs.Get("window")),
			Runtime: strings.TrimSpace(qs.Get("runtime")),
		}
		if err := auditPerfTimeRange(qs, &q.SinceMs, &q.UntilMs); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		res, err := perf.GetAuditPluginPerf(r.Context(), q)
		if err != nil {
			fail(w, 500, err)
			return
		}
		if res.Plugins == nil {
			res.Plugins = []engineapi.AuditPluginPerfSeries{}
		}
		if res.TimestampsMs == nil {
			res.TimestampsMs = []int64{}
		}
		if res.TotalCPUSeries == nil {
			res.TotalCPUSeries = []float64{}
		}
		if res.TotalMemorySeries == nil {
			res.TotalMemorySeries = []uint64{}
		}
		if res.BackgroundWindow != nil && res.BackgroundWindow.Processes == nil {
			res.BackgroundWindow.Processes = []engineapi.AuditBackgroundPerfProcess{}
		}
		reply(w, 200, res)
	}), 8))
	mux.Handle("GET /v1/audit/perf/background", boundedRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		qs := r.URL.Query()
		q := engineapi.AuditBackgroundPerfQuery{}
		if err := auditPerfTimeRange(qs, &q.SinceMs, &q.UntilMs); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		if raw := strings.TrimSpace(qs.Get("limit")); raw != "" {
			limit, err := strconv.Atoi(raw)
			if err != nil || limit < 1 || limit > 100 {
				fail(w, http.StatusBadRequest, &api.Error{Message: "invalid limit", Reason: "invalid_argument"})
				return
			}
			q.Limit = limit
		}
		res, err := perf.GetAuditBackgroundPerf(r.Context(), q)
		if err != nil {
			fail(w, 500, err)
			return
		}
		if res.Sessions == nil {
			res.Sessions = []engineapi.AuditBackgroundPerfWindow{}
		}
		reply(w, 200, res)
	}), 8))
	mux.Handle("POST /v1/audit/perf/process", boundedRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Role        string `json:"role"`
			PID         int    `json:"pid"`
			ExpectedPID int    `json:"expected_pid"`
		}
		if !decodeAuditRequest(w, r, &req) {
			return
		}
		if req.ExpectedPID < 0 || (req.PID > 0 && req.ExpectedPID > 0) {
			fail(w, http.StatusBadRequest, &api.Error{Message: "invalid process PID", Reason: "invalid_argument"})
			return
		}
		var ok bool
		if req.PID <= 0 {
			ok = perf.UnregisterAuditPerfProcess(req.Role, req.ExpectedPID)
		} else {
			ok = perf.RegisterAuditPerfProcess(req.Role, req.PID)
		}
		if !ok {
			fail(w, http.StatusBadRequest, &api.Error{Message: "invalid process role", Reason: "invalid_argument"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}), 8))
}

func auditPerfTimeRange(qs url.Values, sinceMs, untilMs *int64) error {
	for _, field := range []struct {
		name string
		dest *int64
	}{{"since_ms", sinceMs}, {"until_ms", untilMs}} {
		if raw := strings.TrimSpace(qs.Get(field.name)); raw != "" {
			value, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || value <= 0 {
				return &api.Error{Message: "invalid " + field.name, Reason: "invalid_argument"}
			}
			*field.dest = value
		}
	}
	if (*sinceMs == 0) != (*untilMs == 0) || *sinceMs > *untilMs {
		return &api.Error{Message: "invalid performance time range", Reason: "invalid_argument"}
	}
	return nil
}

func auditQuery(qs url.Values) (engineapi.AuditListQuery, error) {
	q := engineapi.AuditListQuery{
		Kind:        strings.TrimSpace(qs.Get("kind")),
		TraceID:     strings.TrimSpace(qs.Get("trace_id")),
		HistoryID:   strings.TrimSpace(qs.Get("history_id")),
		Origin:      strings.TrimSpace(qs.Get("origin")),
		ContentType: strings.TrimSpace(qs.Get("content_type")),
		TargetID:    strings.TrimSpace(qs.Get("target")),
		Impact:      strings.TrimSpace(qs.Get("impact")),
		ReasonCode:  strings.TrimSpace(qs.Get("reason")),
		Search:      strings.TrimSpace(qs.Get("q")),
		Cursor:      strings.TrimSpace(qs.Get("cursor")),
	}
	for _, field := range []struct {
		name string
		dest *int64
	}{{"since_ms", &q.SinceMs}, {"until_ms", &q.UntilMs}} {
		if v := strings.TrimSpace(qs.Get(field.name)); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return q, &api.Error{Message: "invalid " + field.name, Reason: "invalid_argument"}
			}
			*field.dest = n
		}
	}
	if v := strings.TrimSpace(qs.Get("limit")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return q, &api.Error{Message: "invalid limit", Reason: "invalid_argument"}
		}
		q.Limit = n
	}
	return q, nil
}

func auditManagementRoutes(mux *http.ServeMux, backend api.AuditManagementBackend) {
	mux.Handle("POST /v1/audit/export", boundedRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Format string `json:"format"`
		}
		if !decodeAuditRequest(w, r, &request) {
			return
		}
		values := r.URL.Query()
		values.Del("cursor")
		values.Del("limit")
		q, err := auditQuery(values)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		var mime string
		switch request.Format {
		case "jsonl":
			mime = "application/x-ndjson"
		case "csv":
			mime = "text/csv; charset=utf-8"
		default:
			fail(w, http.StatusBadRequest, &api.Error{Message: "invalid audit export format", Reason: "invalid_argument"})
			return
		}
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
		header := w.Header()
		header.Set("Content-Type", mime)
		header.Set("Content-Disposition", "attachment; filename=unic-audit."+request.Format)
		header.Set("Cache-Control", "no-store")
		header.Set("Trailer", api.AuditExportStatusTrailer)
		writer := auditResponseWriter{w: w}
		err = backend.ExportAudit(r.Context(), request.Format, q, &writer)
		if err != nil && !writer.started {
			header.Del("Trailer")
			header.Del("Content-Disposition")
			auditManagementFailure(w, err)
			return
		}
		// Flush an empty JSONL export as a chunked response so its trailer is sent.
		if !writer.started {
			if err := rc.Flush(); err != nil {
				return
			}
		}
		status := "complete"
		if err != nil {
			status = api.ReasonOf(err)
			if status == "" {
				status = "unavailable"
			}
		}
		header.Set(api.AuditExportStatusTrailer, status)
	}), 2))

	mux.Handle("POST /v1/audit/clear", boundedRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			fail(w, http.StatusBadRequest, &api.Error{Message: "audit clear takes no request body", Reason: "invalid_argument"})
			return
		}
		receipt, err := backend.ClearAudit(r.Context())
		if err != nil {
			auditManagementFailure(w, err)
			return
		}
		reply(w, http.StatusOK, receipt)
	}), 1))

	mux.Handle("PUT /v1/audit/retention", boundedRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Days int `json:"days"`
		}
		if !decodeAuditRequest(w, r, &request) {
			return
		}
		if err := backend.SetAuditRetention(r.Context(), request.Days); err != nil {
			auditManagementFailure(w, err)
			return
		}
		reply(w, http.StatusOK, request)
	}), 1))
}

func decodeAuditRequest(w http.ResponseWriter, r *http.Request, value any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(value); err != nil || !errors.Is(dec.Decode(new(any)), io.EOF) {
		fail(w, http.StatusBadRequest, &api.Error{Message: "invalid audit request", Reason: "invalid_argument"})
		return false
	}
	return true
}

func auditManagementFailure(w http.ResponseWriter, err error) {
	status := http.StatusServiceUnavailable
	switch api.ReasonOf(err) {
	case "invalid_argument":
		status = http.StatusBadRequest
	case "conflict":
		status = http.StatusConflict
	case "limit_exceeded":
		status = http.StatusRequestEntityTooLarge
	case "timeout":
		status = http.StatusGatewayTimeout
	}
	fail(w, status, err)
}

// Delay starting the response until export validation and its first read succeed.
type auditResponseWriter struct {
	w       http.ResponseWriter
	started bool
}

func (w *auditResponseWriter) Write(p []byte) (int, error) {
	w.started = true
	n, err := w.w.Write(p)
	if err == nil {
		err = http.NewResponseController(w.w).Flush()
	}
	return n, err
}
