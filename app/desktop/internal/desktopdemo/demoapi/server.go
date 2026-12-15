// Package demoapi serves synthetic Desktop data through the real local API.
package demoapi

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
)

type Server struct {
	imagePNG        []byte
	mux             *http.ServeMux
	mu              sync.Mutex
	misses, routes  map[string]struct{}
	subscribers     map[chan api.Event]struct{}
	started         time.Time
	disconnected    bool
	status          api.Status
	code            api.Code
	clipboard       api.ClipboardView
	cfg             config.State
	history         []record
	historyRevision uint64
	seedTags        []string
	candidates      []api.Candidate
	backends        []api.SyncBackendInfo
	traces          []engineapi.AuditTraceDetail
	availability    engineapi.AuditAvailability
	plugins         []api.PluginInfo
	pluginSettings  map[string]api.PluginSettings
	marketplace     api.PluginMarketplace
	levels          observability.LogLevelState
	token           api.ExternalAPIToken
	update          api.DesktopUpdateStatus
	submissions     map[engineapi.RequestID]engine.SubmissionResult
	operations      []engine.Operation
	nextID          uint64
}

func New(data fixtures.Data, quickMode string) *Server {
	s := &Server{
		mux: http.NewServeMux(), misses: map[string]struct{}{}, routes: map[string]struct{}{},
		subscribers: map[chan api.Event]struct{}{}, started: time.Now(), disconnected: quickMode == "disconnected",
		historyRevision: 1, submissions: map[engineapi.RequestID]engine.SubmissionResult{},
		availability: engineapi.AuditAvailability{Status: "ready", RetentionDays: 30, QueueCapacity: 256, DiskBytes: 840 << 10, DiskLimitBytes: 20 << 20},
	}
	s.seed(data, quickMode)
	s.registerHistory()
	s.registerDevices()
	s.registerAudit()
	s.registerPlugins()
	s.registerSettings()
	s.registerOperations()
	s.mux.HandleFunc("GET /v1/events", s.events)
	return s
}

// ServeHTTP serializes finite requests so a response and its revision describe
// one snapshot. The streaming route takes the lock only to manage subscribers.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	handler, pattern := s.mux.Handler(r)
	s.mu.Lock()
	if pattern == "" {
		// Paths can contain input supplied by a seed. Keep queries and bodies
		// out of the drift report and never put any request data in errors.
		s.misses[r.Method+" "+r.URL.EscapedPath()] = struct{}{}
		s.mu.Unlock()
		fail(w, http.StatusNotImplemented, "demo route is not implemented")
		return
	}
	s.routes[pattern] = struct{}{}
	if pattern == "GET /v1/events" {
		s.mu.Unlock()
		handler.ServeHTTP(w, r)
		return
	}
	response := s.finiteResponse(r)
	maps.Copy(w.Header(), response.Header())
	w.WriteHeader(response.Code)
	if response.Body.Len() > 0 {
		_, _ = w.Write(response.Body.Bytes())
	}
}

// Buffer finite responses before releasing the lock. Streaming a history
// body to a slow reader must not delay another view or an in-memory write.
func (s *Server) finiteResponse(r *http.Request) *httptest.ResponseRecorder {
	defer s.mu.Unlock()
	response := httptest.NewRecorder()
	if s.disconnected {
		fail(response, http.StatusServiceUnavailable, "demo service is disconnected")
	} else {
		s.mux.ServeHTTP(response, r)
	}
	return response
}

func (s *Server) Misses() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.misses))
}

func (s *Server) Routes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.routes))
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	events := make(chan api.Event, 32)
	s.mu.Lock()
	disconnected := s.disconnected
	if !disconnected {
		s.subscribers[events] = struct{}{}
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subscribers, events)
		s.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	controller := http.NewResponseController(w)
	if controller.Flush() != nil {
		return
	}
	if disconnected || !writeEvent(w, controller, api.Event{Kind: "ready", Time: time.Now().UnixMilli()}) {
		<-r.Context().Done()
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-events:
			if !ok || !writeEvent(w, controller, ev) {
				return
			}
		}
	}
}

func writeEvent(w http.ResponseWriter, controller *http.ResponseController, ev api.Event) bool {
	data, err := json.Marshal(ev)
	if err != nil {
		return false
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", data)
	return err == nil && controller.Flush() == nil
}

// changed is called with s.mu held. A stalled subscriber reconnects and
// reconciles through the same client recovery path as production.
func (s *Server) changed(kind, id string) {
	ev := api.Event{Kind: kind, Info: id, Time: time.Now().UnixMilli()}
	for ch := range s.subscribers {
		select {
		case ch <- ev:
		default:
			delete(s.subscribers, ch)
			close(ch)
		}
	}
}

func reply(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}

func fail(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	err := api.ErrorBody{Error: message}
	switch status {
	case http.StatusNotFound:
		err.Reason = string(engineapi.CodeNotFound)
	case http.StatusConflict:
		err.Reason = string(engineapi.CodeConflict)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(err)
}

func decode(w http.ResponseWriter, r *http.Request, data any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(data); err != nil {
		fail(w, http.StatusBadRequest, "invalid demo request")
		return false
	}
	return true
}

func readOnly[T any](value func() T) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { reply(w, value()) }
}

func queryInt(r *http.Request, key string) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get(key), 10, 64)
	return n
}

func page[T any](values []T, cursor string, limit int) ([]T, string) {
	offset, _ := strconv.Atoi(cursor)
	offset = max(0, min(offset, len(values)))
	if limit <= 0 {
		limit = 50
	}
	end := offset + min(limit, len(values)-offset)
	if end == len(values) {
		return values[offset:end], ""
	}
	return values[offset:end], strconv.Itoa(end)
}

func revisionOK[T comparable](w http.ResponseWriter, have, want T) bool {
	if have == want {
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	reply(w, api.ErrorBody{Error: "demo state changed", Reason: "conflict"})
	return false
}
