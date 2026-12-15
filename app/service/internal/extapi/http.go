// Package extapi serves the opt-in loopback clipboard interface.
package extapi

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const requestTimeout = 8 * time.Second

// Backend implements clipboard operations in the service host.
type Backend interface {
	ExternalSystemAvailable() bool
	ExternalSystemSnapshot(context.Context) (clip.Snapshot, error)
	Received(context.Context) ([]engineapi.ReceivedContent, error)
	ReceivedContent(context.Context, string, int) (api.HistoryContent, error)
	ExternalWrite(context.Context, engine.ContentInput, string, bool, engineapi.RequestID) (engineapi.SyncDisposition, uint64, error)
}

// Handler owns the TCP interface's routes and bounded per-listener state.
type Handler struct {
	backend      Backend
	stagingDir   string
	port         string
	allowAnyHost bool
	allowRead    bool
	allowWrite   bool
	authenticate func(string) (<-chan struct{}, bool)
	routes       *http.ServeMux
	readers      chan struct{}
	writers      chan struct{}
	events       eventState
	systemReads  chan struct{}
	writeMu      sync.Mutex
	writes       map[string]*writeRecord
}

// New creates a handler for a single listener generation. The host must
// provide a private, existing staging directory.
func New(backend Backend, stagingDir, port string, allowRead, allowWrite bool, authenticate func(string) (<-chan struct{}, bool)) *Handler {
	// Start at a fresh 48-bit value so cursors from a retired listener are
	// distinguishable and JSON clients can represent the sequence exactly.
	var seed [8]byte
	_, _ = rand.Read(seed[:6])
	seq := binary.LittleEndian.Uint64(seed[:])
	h := &Handler{
		backend: backend, stagingDir: stagingDir, port: port, allowRead: allowRead, allowWrite: allowWrite,
		authenticate: authenticate, routes: http.NewServeMux(),
		readers: make(chan struct{}, 4), writers: make(chan struct{}, 4), systemReads: make(chan struct{}, 1),
		events: eventState{seq: seq, replayFloor: seq, subscribers: make(map[*eventSubscriber]struct{})},
		writes: make(map[string]*writeRecord),
	}
	h.routes.HandleFunc("GET /ext/v1/health", h.health)
	h.routes.HandleFunc("GET /ext/v1/clipboard", h.readRequest(h.readClipboard))
	h.routes.HandleFunc("GET /ext/v1/clipboard/parts/{index}", h.readRequest(h.readPart))
	h.routes.HandleFunc("PUT /ext/v1/clipboard", h.writeRequest)
	h.routes.HandleFunc("GET /ext/v1/events", h.serveEvents)
	h.routes.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusNotFound, "not_found")
	})
	return h
}

type handlerContextKey int

const revocationKey handlerContextKey = iota

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !h.validHost(r.Host) || hasOrigin(r.Header) {
		fail(w, http.StatusForbidden, "forbidden")
		return
	}
	headers := r.Header.Values("Authorization")
	if len(headers) != 1 {
		unauthorized(w)
		return
	}
	scheme, token, _ := strings.Cut(headers[0], " ")
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		unauthorized(w)
		return
	}
	revoke, ok := h.authenticate(token)
	if !ok {
		unauthorized(w)
		return
	}
	if !validQuery(r) {
		fail(w, http.StatusBadRequest, "invalid_argument")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		w.Header().Set("Allow", "GET, PUT")
		fail(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	// ServeMux redirects noncanonical paths. Keep the external interface
	// free of redirects that could echo untrusted URL data.
	if path.Clean(r.URL.Path) != r.URL.Path || r.URL.EscapedPath() != r.URL.Path {
		fail(w, http.StatusNotFound, "not_found")
		return
	}
	h.routes.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), revocationKey, revoke)))
}

// SetAllowAnyHost relaxes the loopback-only Host header check when the
// listener is explicitly bound to 0.0.0.0. Requests must still match the
// configured port, carry no Origin header, and present a valid bearer token.
func (h *Handler) SetAllowAnyHost(allow bool) {
	h.allowAnyHost = allow
}

func (h *Handler) validHost(host string) bool {
	if !h.allowAnyHost {
		switch strings.ToLower(host) {
		case "127.0.0.1:" + h.port, "localhost:" + h.port, "[::1]:" + h.port:
			return true
		}
		return false
	}
	if host == "" || strings.ContainsAny(host, " \t\r\n/\\") {
		return false
	}
	name, port, err := net.SplitHostPort(host)
	if err == nil {
		return name != "" && port == h.port
	}
	return h.port == "80" && !strings.Contains(host, ":")
}

func hasOrigin(header http.Header) bool {
	for _, value := range header.Values("Origin") {
		if value != "" {
			return true
		}
	}
	return false
}

func validQuery(r *http.Request) bool {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return false
	}
	for key, opts := range values {
		if len(opts) != 1 || opts[0] == "" {
			return false
		}
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/ext/v1/clipboard" || strings.HasPrefix(r.URL.Path, "/ext/v1/clipboard/parts/")):
			if key != "source" && key != "ref" {
				return false
			}
		case r.Method == http.MethodPut && r.URL.Path == "/ext/v1/clipboard":
			if key != "mode" && key != "sync" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

type capabilities struct {
	Read            bool `json:"read"`
	Write           bool `json:"write"`
	SystemClipboard bool `json:"system_clipboard"`
}

func (h *Handler) capabilities() capabilities {
	return capabilities{Read: h.allowRead, Write: h.allowWrite, SystemClipboard: h.backend.ExternalSystemAvailable()}
}

func (h *Handler) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		OK           bool         `json:"ok"`
		Capabilities capabilities `json:"capabilities"`
	}{true, h.capabilities()})
}

func (h *Handler) readRequest(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.allowRead {
			fail(w, http.StatusForbidden, "read_disabled")
			return
		}
		bounded(w, r, h.readers, next)
	}
}

func (h *Handler) writeRequest(w http.ResponseWriter, r *http.Request) {
	if !h.allowWrite {
		fail(w, http.StatusForbidden, "write_disabled")
		return
	}
	bounded(w, r, h.writers, h.writeClipboard)
}

func bounded(w http.ResponseWriter, r *http.Request, gate chan struct{}, next http.HandlerFunc) {
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	default:
		fail(w, http.StatusTooManyRequests, "resource_exhausted")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	control := http.NewResponseController(w)
	_ = control.SetReadDeadline(deadline)
	_ = control.SetWriteDeadline(deadline)
	defer func() {
		_ = control.SetReadDeadline(time.Time{})
		_ = control.SetWriteDeadline(time.Time{})
	}()
	next(w, r.WithContext(ctx))
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	fail(w, http.StatusUnauthorized, "unauthorized")
}

func fail(w http.ResponseWriter, status int, reason string) {
	// Do not wait for an unadmitted or malformed request body to drain.
	w.Header().Set("Connection", "close")
	writeJSON(w, status, api.ErrorBody{Error: http.StatusText(status), Reason: reason})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

type failure struct {
	status int
	reason string
}

func backendFailure(err error) failure {
	if errors.Is(err, context.DeadlineExceeded) {
		return failure{http.StatusGatewayTimeout, "timeout"}
	}
	switch engineapi.Code(api.ReasonOf(err)) {
	case engineapi.CodeInvalidArgument:
		return failure{http.StatusBadRequest, "invalid_argument"}
	case engineapi.CodeNotFound, engineapi.CodeResourceExpired:
		return failure{http.StatusNotFound, "not_found"}
	case engineapi.CodeConflict, engineapi.CodeSourceChanged, engineapi.CodeInUse:
		return failure{http.StatusConflict, "conflict"}
	case engineapi.CodeLimitExceeded:
		return failure{http.StatusRequestEntityTooLarge, "limit_exceeded"}
	case engineapi.CodeResourceExhausted:
		return failure{http.StatusTooManyRequests, "resource_exhausted"}
	case engineapi.CodeUnsupported:
		return failure{http.StatusUnsupportedMediaType, "unsupported"}
	case engineapi.CodePermissionDenied:
		return failure{http.StatusForbidden, "permission_denied"}
	case engineapi.CodeTimeout:
		return failure{http.StatusGatewayTimeout, "timeout"}
	case engineapi.CodeUnavailable, engineapi.CodeCancelled, engineapi.CodeSuspended, engineapi.CodeClosed:
		return failure{http.StatusServiceUnavailable, "unavailable"}
	default:
		return failure{http.StatusInternalServerError, "internal"}
	}
}

func (f failure) reply(w http.ResponseWriter) { fail(w, f.status, f.reason) }
