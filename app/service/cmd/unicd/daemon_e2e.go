//go:build unic_e2e

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"

	"github.com/uniclipboard/unic/app/service/internal/host"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/testboard"
)

// retireHold keeps the listener open after shutdown starts so a test can meet a retiring generation.
func retireHold() {
	if ms, err := strconv.Atoi(os.Getenv("UNIC_E2E_RETIRE_HOLD_MS")); err == nil && ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
}

func configureDaemon(o *host.Options) error {
	configureSyncFollowup(o)
	if raw := os.Getenv("UNIC_E2E_AUDIT_MAX_DISK_BYTES"); raw != "" {
		bytes, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || bytes <= 0 {
			return &api.Error{Message: "invalid E2E audit disk capacity", Reason: "invalid_argument"}
		}
		o.Audit = &engineapi.AuditOptions{Enabled: true, MaxDiskBytes: bytes}
	}
	// A slow startup lets a test kill the launching CLI before readiness.
	if ms, err := strconv.Atoi(os.Getenv("UNIC_E2E_START_DELAY_MS")); err == nil && ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
	if os.Getenv("UNIC_E2E_POSTHOG") == "true" {
		o.Observability.Token = func(context.Context) (string, error) { return "phc_unic_e2e_only", nil }
		o.Observability.AnalyticsInterval = 100 * time.Millisecond
	}
	if os.Getenv("UNIC_E2E_FAST_DIAGNOSTICS") == "1" {
		o.Observability.MetricsInterval = 500 * time.Millisecond
		o.Observability.LogInterval = 100 * time.Millisecond
		o.Observability.TraceInterval = 200 * time.Millisecond
	}
	if os.Getenv("UNIC_E2E_DIAGNOSTICS") == "1" {
		tr, e := newE2ETransport()
		if e != nil {
			return e
		}
		tr.dialTimeout = os.Getenv("UNIC_E2E_SYNC_DIAL_TIMEOUT") == "1"
		o.Transport = tr
		syncFixtureTransport = tr
		o.Observability.Now = syncFixtureNow
	}
	return nil
}
func daemonTestRoutes(ctx context.Context, mux *http.ServeMux, n *host.Node, sock string) {
	if os.Getenv("UNIC_E2E_REQUIRE_LOCAL_CLIPBOARD_IMPORT") == "1" {
		requireLocalClipboardImageImport(mux)
	}
	if os.Getenv("UNIC_E2E_DIAGNOSTICS") == "1" {
		testDiagnosticRoutes(mux, n)
		syncFixtureRoutes(mux, n)
	}
	if d := os.Getenv("UNIC_MOCK_CLIPBOARD_DIR"); d != "" {
		directoryTestRoutes(mux, n)
		go func() {
			// A bounded fixture delay reproduces the service-ready/adapter-ready boundary.
			if delay, err := time.ParseDuration(os.Getenv("UNIC_E2E_ADAPTER_DELAY")); err == nil && delay > 0 && delay <= 2*time.Second {
				select {
				case <-time.After(delay):
				case <-ctx.Done():
					return
				}
			}
			_ = clipboardintegration.RunRemote(ctx, api.NewClient(sock), testboard.Dir(d), nil)
		}()
	}
}

// Reject pure clipboard image imports over HTTP in the named-pasteboard fixture.
// Other adapter operations, including imports with file references, use the normal handler.
func requireLocalClipboardImageImport(mux *http.ServeMux) {
	target := &http.Request{Method: http.MethodPost, URL: &url.URL{Path: "/v1/adapter"}}
	next, _ := mux.Handler(target)
	mux.HandleFunc("POST /v1/adapter", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 96<<20))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var request struct {
			Method string
			Value  struct {
				Parts []struct{ Format string }
				Files []json.RawMessage
			}
		}
		if json.Unmarshal(body, &request) == nil && request.Method == "import" && len(request.Value.Files) == 0 {
			for _, part := range request.Value.Parts {
				if part.Format == clip.PNG {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}

func directoryTestRoutes(mux *http.ServeMux, n *host.Node) {
	mux.HandleFunc("POST /test/directory-attack", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Mode string }
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			w.WriteHeader(400)
			return
		}
		sum := sha256.Sum256([]byte("x"))
		m := directory.Manifest{Roots: []directory.Root{{Name: "attack-root", Directory: true}}, Entries: []directory.Entry{{Root: 0, Directory: true}, {Root: 0, Path: "member", File: 0, Size: 1, SHA256: hex.EncodeToString(sum[:])}}}
		switch in.Mode {
		case "traversal":
			m.Entries[1].Path = "../escape"
		case "absolute":
			m.Entries[1].Path = "/escape"
		case "duplicate":
			m.Entries = append(m.Entries, m.Entries[1])
		case "orphan":
			m.Entries[1].File = 2
		case "hash":
			m.Entries[1].SHA256 = strings.Repeat("0", 64)
		case "size":
			m.Entries[1].Size = 2
		case "reserved":
			m.Entries[1].Path = "CON"
		case "manifest-limit":
		default:
			w.WriteHeader(400)
			return
		}
		data, _ := json.Marshal(m)
		if in.Mode == "manifest-limit" {
			data = append(data, []byte(strings.Repeat(" ", directory.MaxManifest))...)
		}
		h, err := n.Engine().ImportContent(r.Context(), engineapi.ContentInput{Representations: []engineapi.RepresentationInput{{MIME: directory.MIME, Size: int64(len(data)), Reader: strings.NewReader(string(data))}}, Files: []engineapi.FileInput{{Name: "member", Size: 1, Reader: strings.NewReader("x")}}})
		if err != nil {
			w.WriteHeader(500)
			return
		}
		defer n.Engine().ReleaseContent(context.Background(), h.LeaseID)
		var out engine.SubmissionResult
		for attempt := 0; attempt < 30; attempt++ {
			out, err = n.Engine().CommitContent(r.Context(), engineapi.CommitRequest{RequestID: engineapi.RequestID("attack-" + in.Mode + "-" + strconv.Itoa(attempt)), LeaseID: h.LeaseID})
			if err != nil || out.SyncDisposition == engineapi.SyncQueued {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if out.SyncDisposition != engineapi.SyncQueued {
			w.WriteHeader(500)
			return
		}
		if err != nil {
			w.WriteHeader(500)
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	})

	mux.HandleFunc("GET /test/directories", func(w http.ResponseWriter, r *http.Request) {
		scans, snapshots := n.Engine().DirectoryProbeCounts()
		_ = json.NewEncoder(w).Encode(map[string]uint64{"scans": scans, "snapshots": snapshots})
	})
	mux.HandleFunc("PUT /test/directories", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Hold  bool
			Stage string
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			w.WriteHeader(400)
			return
		}
		if in.Stage == "" {
			in.Stage = "scan"
		}
		n.Engine().HoldDirectoryStage(in.Hold, in.Stage)
		w.WriteHeader(200)
	})
}
