//go:build unic_e2e

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/service/internal/host"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

type forbiddenLogValue struct{}

func (forbiddenLogValue) LogValue() slog.Value { panic("an unapproved LogValuer was evaluated") }

// Release builds have neither these routes nor the shortened export timers.
func testDiagnosticRoutes(mux *http.ServeMux, n *host.Node) {
	syncFollowupRoutes(mux, n)
	mux.HandleFunc("POST /test/runtime/{state}", func(w http.ResponseWriter, r *http.Request) {
		if err := n.Engine().SetRuntimeState(r.Context(), engineapi.RuntimeState(r.PathValue("state"))); err != nil {
			http.Error(w, "runtime fixture failed", 500)
			return
		}
		w.WriteHeader(200)
	})
	mux.HandleFunc("POST /test/metric-samples", func(w http.ResponseWriter, _ *http.Request) {
		for _, d := range []time.Duration{10 * time.Millisecond, 100 * time.Millisecond, 500 * time.Millisecond} {
			n.Diagnostics().Record(context.Background(), engineapi.DiagnosticRecord{Stage: "receive", Result: "succeeded", Backend: "none", ContentKind: "text", Duration: d})
		}
		w.WriteHeader(200)
	})
	mux.HandleFunc("POST /test/analytics-pressure", func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i < 10000; i++ {
			n.Diagnostics().ProductEvent(context.Background(), engineapi.ProductEvent{Name: "action_completed", Result: "succeeded", ActionCategory: "builtin"})
		}
		w.WriteHeader(200)
	})
	logger := n.Diagnostics().Logger()
	derived := logger.With("stage", "commit", "secret", "fixture-private-attribute")
	mux.HandleFunc("POST /test/logs", func(w http.ResponseWriter, _ *http.Request) {
		derived.Debug("pipeline.completed", "result", "succeeded", "code", forbiddenLogValue{})
		derived.Info("diagnostics.changed", "target", "local", "source", "config")
		derived.Warn("pipeline.failed", "code", "unavailable")
		derived.Error("host.failed", "code", "internal")
		derived.WithGroup("unapproved").Debug("pipeline.completed", "secret", "fixture-group-secret")
		logger.Info("fixture-private-message")
		w.WriteHeader(200)
	})
	mux.HandleFunc("POST /test/pressure", func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i < 4096; i++ {
			derived.Info("pipeline.completed", "result", "succeeded")
		}
		w.WriteHeader(200)
	})
	mux.HandleFunc("POST /test/invalid-record", func(w http.ResponseWriter, _ *http.Request) {
		n.Diagnostics().Record(context.Background(), engineapi.DiagnosticRecord{Stage: "private-invalid-stage", Result: "private-invalid-result", Backend: "private-plugin", ContentKind: "text"})
		w.WriteHeader(200)
	})
	if os.Getenv("UNIC_E2E_SYNC_PROBE") == "1" {
		samples := n.ProbeSyncCollection()
		mux.HandleFunc("GET /test/sync-collection", func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(samples())
		})
	}
	mux.HandleFunc("GET /test/resources", func(w http.ResponseWriter, _ *http.Request) {
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		_ = json.NewEncoder(w).Encode(map[string]uint64{"goroutines": uint64(runtime.NumGoroutine()), "heap_alloc": mem.HeapAlloc, "heap_sys": mem.HeapSys})
	})
	mux.HandleFunc("POST /test/commit", func(w http.ResponseWriter, _ *http.Request) {
		ctx := context.Background()
		e := n.Engine()
		text := "fixture-private-clipboard"
		h, err := e.ImportContent(ctx, engineapi.ContentInput{Representations: []engineapi.RepresentationInput{{MIME: engine.MimeText, Size: int64(len(text)), Reader: strings.NewReader(text)}}})
		if err != nil {
			http.Error(w, "fixture import failed", 500)
			return
		}
		defer func() { _ = e.ReleaseContent(ctx, h.LeaseID) }()
		key := engineapi.RequestID("fixture-" + time.Now().Format("150405.000000000"))
		request := engineapi.CommitRequest{RequestID: key, LeaseID: h.LeaseID}
		a, err := e.CommitContent(ctx, request)
		if err != nil {
			http.Error(w, "fixture commit failed", 500)
			return
		}
		b, err := e.CommitContent(ctx, request)
		if err != nil || a.HistoryID != b.HistoryID {
			http.Error(w, "fixture idempotency failed", 500)
			return
		}
		_ = json.NewEncoder(w).Encode(a)
	})
}
