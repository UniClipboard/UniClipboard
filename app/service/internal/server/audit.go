package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func auditRoutes(mux *http.ServeMux, b api.Backend) {
	ab, ok := b.(api.AuditBackend)
	if !ok {
		return
	}

	mux.Handle("GET /v1/audit/traces", boundedRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		qs := r.URL.Query()
		q := engine.AuditListQuery{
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
		if v := strings.TrimSpace(qs.Get("since_ms")); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				fail(w, 400, &api.Error{Message: "invalid since_ms", Reason: "invalid_argument"})
				return
			}
			q.SinceMs = n
		}
		if v := strings.TrimSpace(qs.Get("until_ms")); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				fail(w, 400, &api.Error{Message: "invalid until_ms", Reason: "invalid_argument"})
				return
			}
			q.UntilMs = n
		}
		if v := strings.TrimSpace(qs.Get("limit")); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 {
				fail(w, 400, &api.Error{Message: "invalid limit", Reason: "invalid_argument"})
				return
			}
			q.Limit = n
		}

		res, err := ab.ListAuditTraces(r.Context(), q)
		if err != nil {
			fail(w, 500, err)
			return
		}
		if res.Traces == nil {
			res.Traces = []engine.AuditTraceSummary{}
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
			detail.Steps = []engine.AuditStep{}
		}
		reply(w, 200, detail)
	}), 8))

	mux.Handle("POST /v1/audit/capture-block", boundedRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rep engine.CaptureBlockReport
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&rep); err != nil {
			fail(w, 400, &api.Error{Message: "invalid capture block report", Reason: "invalid_argument"})
			return
		}
		if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
			fail(w, 400, &api.Error{Message: "invalid capture block report", Reason: "invalid_argument"})
			return
		}
		tid, err := ab.RecordCaptureBlock(r.Context(), rep)
		if err != nil {
			fail(w, 500, err)
			return
		}
		reply(w, 200, map[string]string{"trace_id": tid})
	}), 8))
}
