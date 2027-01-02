//go:build darwin || linux || windows || freebsd

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/uniclipboard/unic/app/service/internal/host"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/nativeboard"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

var openDesktopBoard = func() (clipboardintegration.Board, error) { return nativeboard.New() }
var prepareDesktopClipboard = func(context.Context) bool { return true }

func registerDesktopClipboard(ctx context.Context, mux *http.ServeMux, lifecycle *servicelifecycle.Service, n *host.Node) func() {
	var mu sync.Mutex
	var board *clipboardintegration.TrackedBoard
	var stopped chan struct{}
	var ready chan struct{}
	// Keep the built-in observer on the daemon's lifetime. A cancelled
	// socket request must not interrupt capture between import and observe.
	// Use the same handlers for session, lease and request limit checks.
	client := api.NewClientWithHandler(mux)
	const autoPath = "/v1/desktop/clipboard/enable/auto"
	enable := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		state := lifecycle.Info()
		if ctx.Err() != nil || state.Retiring || state.Mode == servicelifecycle.ModeCLITemporary {
			mu.Unlock()
			http.Error(w, "desktop clipboard is unavailable", http.StatusConflict)
			return
		}
		if r.URL.Path == autoPath {
			var req api.AutoClipboardRequest
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil ||
				req.Instance != state.ID || req.Display == "" || req.Display != api.LocalClipboardDisplay() || req.X11 != api.X11Display() {
				mu.Unlock()
				http.Error(w, "daemon and CLI must share a local graphical session", http.StatusConflict)
				return
			}
		}
		if board == nil {
			if !prepareDesktopClipboard(ctx) {
				mu.Unlock()
				http.Error(w, "desktop clipboard is unavailable", http.StatusServiceUnavailable)
				return
			}
			native, err := openDesktopBoard()
			if err != nil {
				mu.Unlock()
				if errors.Is(err, nativeboard.ErrDesktopClipboardUnsupported) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusNotImplemented)
					_ = json.NewEncoder(w).Encode(api.ErrorBody{
						Error:  "background clipboard is unavailable in this desktop session",
						Reason: api.ReasonClipboardUnsupported,
					})
				} else {
					http.Error(w, "desktop clipboard is unavailable", http.StatusServiceUnavailable)
				}
				return
			}
			tracked := clipboardintegration.NewTrackedBoard(native)
			stopTracking := func() {}
			if source, ok := native.(interface{ TrackClipboardSelections() func() }); ok {
				stopTracking = source.TrackClipboardSelections()
			}
			board = tracked
			stopped = make(chan struct{})
			ready = make(chan struct{})
			autoReview := r.URL.Query().Get("auto_lan_review_v1") == "1"
			go func() {
				defer close(stopped)
				defer stopTracking()
				if closer, ok := native.(interface{ Close() }); ok {
					defer closer.Close()
				}
				_ = clipboardintegration.RunRemoteReady(ctx, client, tracked, ready, n, n.Diagnostics().Logger(), autoReview)
			}()
		}
		awaitReady := ready
		mu.Unlock()
		replyWhenClipboardReady(ctx, w, r, awaitReady)
	}
	mux.HandleFunc("POST /v1/desktop/clipboard/enable", enable)
	mux.HandleFunc("POST "+autoPath, enable)
	getBoard := func() *clipboardintegration.TrackedBoard {
		mu.Lock()
		defer mu.Unlock()
		return board
	}
	mux.HandleFunc("GET "+autoPath, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("instance") != lifecycle.Info().ID {
			http.Error(w, "service instance changed", http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(getBoard() != nil)
	})
	registerClipboardActions(mux, client, n, getBoard)
	return func() {
		mu.Lock()
		done := stopped
		mu.Unlock()
		if done != nil {
			<-done
		}
	}
}

func registerClipboardActions(mux *http.ServeMux, client *api.Client, n *host.Node, getBoard func() *clipboardintegration.TrackedBoard) {
	mux.HandleFunc("POST /v1/desktop/clipboard/feedback", func(w http.ResponseWriter, r *http.Request) {
		var id string
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 128)).Decode(&id) != nil || id == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		value, ok := n.TakeCopyFeedback(r.Context(), id)
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(value)
	})
	mux.HandleFunc("POST /v1/desktop/clipboard/apply", func(w http.ResponseWriter, r *http.Request) {
		var req api.ClipboardApplicationRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || req.ID == "" {
			http.Error(w, "invalid clipboard request", http.StatusBadRequest)
			return
		}
		if req.LocalOnly && req.Plain {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(api.ErrorBody{
				Error:  "local_only cannot be combined with plain",
				Reason: "invalid_argument",
			})
			return
		}
		out := api.ClipboardApplication{Failure: "clipboard"}
		if tracked := getBoard(); tracked != nil {
			var mark string
			var err error
			if req.LocalOnly {
				mark, err = tracked.ApplyLocalOnly(r.Context(), client, req.ID, req.Plain, n.ApplyPlainTextHistory, n.UseHistoryLocal)
			} else {
				mark, err = tracked.Apply(r.Context(), client, req.ID, req.Plain, n.ApplyPlainTextHistory)
			}
			switch {
			case err == nil:
				out = api.ClipboardApplication{Mark: mark}
			case errors.Is(err, clipboardintegration.ErrPlain):
				out.Failure = "plain"
			case !errors.Is(err, clipboardintegration.ErrClipboard):
				out.Failure = "target"
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("POST /v1/desktop/clipboard/match", func(w http.ResponseWriter, r *http.Request) {
		var mark string
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&mark); err != nil {
			http.Error(w, "invalid clipboard mark", http.StatusBadRequest)
			return
		}
		tracked := getBoard()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(tracked != nil && tracked.Matches(mark))
	})
}

func replyWhenClipboardReady(ctx context.Context, w http.ResponseWriter, r *http.Request, ready <-chan struct{}) {
	deadline, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	select {
	case <-ready:
		w.WriteHeader(http.StatusOK)
	case <-deadline.Done():
		http.Error(w, "desktop clipboard is unavailable", http.StatusServiceUnavailable)
	case <-ctx.Done():
		http.Error(w, "desktop clipboard is unavailable", http.StatusServiceUnavailable)
	}
}
