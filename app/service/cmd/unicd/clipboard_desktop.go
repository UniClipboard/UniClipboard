//go:build darwin || linux || windows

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

// The delay between attempts to open the clipboard grows between these limits.
const clipboardRetryMax = 30 * time.Second

var clipboardRetryBase = 2 * time.Second

var errClipboardNotReady = errors.New("desktop clipboard is not ready")

func registerDesktopClipboard(ctx context.Context, mux *http.ServeMux, lifecycle *servicelifecycle.Service, n *host.Node) func() {
	var mu sync.Mutex
	var board *clipboardintegration.TrackedBoard
	var retrying bool
	var tasks sync.WaitGroup
	ready := make(chan struct{})
	// Keep the built-in observer on the daemon's lifetime. A cancelled
	// socket request must not interrupt capture between import and observe.
	// Use the same handlers for session, lease and request limit checks.
	client := api.NewClientWithHandler(mux)
	// Call open with mu held.
	open := func(autoReview bool) error {
		if !prepareDesktopClipboard(ctx) {
			return errClipboardNotReady
		}
		native, err := openDesktopBoard()
		if err != nil {
			return err
		}
		tracked := clipboardintegration.NewTrackedBoard(native)
		stopTracking := func() {}
		if source, ok := native.(interface{ TrackClipboardSelections() func() }); ok {
			stopTracking = source.TrackClipboardSelections()
		}
		board = tracked
		tasks.Go(func() {
			defer stopTracking()
			if closer, ok := native.(interface{ Close() }); ok {
				defer closer.Close()
			}
			_ = clipboardintegration.RunRemoteReady(ctx, client, tracked, ready, n, n.Diagnostics().Logger(), autoReview)
		})
		return nil
	}
	// Desktop asks once and may exit, so the daemon keeps the request until the
	// clipboard opens or can never open.
	retry := func(autoReview bool) {
		for delay := clipboardRetryBase; ; delay = min(delay*2, clipboardRetryMax) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			mu.Lock()
			if board == nil && !lifecycle.Info().Retiring {
				err := open(autoReview)
				retrying = err != nil && !errors.Is(err, nativeboard.ErrDesktopClipboardUnsupported)
			} else {
				retrying = false
			}
			again := retrying
			mu.Unlock()
			if !again {
				return
			}
		}
	}
	mux.HandleFunc("POST /v1/desktop/clipboard/enable", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		state := lifecycle.Info()
		if ctx.Err() != nil || state.Retiring || state.Mode == servicelifecycle.ModeCLITemporary {
			mu.Unlock()
			http.Error(w, "desktop clipboard is unavailable", http.StatusConflict)
			return
		}
		if board == nil {
			autoReview := r.URL.Query().Get("auto_lan_review_v1") == "1"
			if err := open(autoReview); err != nil {
				unsupported := errors.Is(err, nativeboard.ErrDesktopClipboardUnsupported)
				if !unsupported && !retrying {
					retrying = true
					tasks.Go(func() { retry(autoReview) })
				}
				mu.Unlock()
				if unsupported {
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
		}
		mu.Unlock()
		replyWhenClipboardReady(ctx, w, r, ready)
	})
	getBoard := func() *clipboardintegration.TrackedBoard {
		mu.Lock()
		defer mu.Unlock()
		return board
	}
	registerClipboardActions(mux, client, n, getBoard)
	return func() {
		mu.Lock()
		started := board != nil || retrying
		mu.Unlock()
		if started {
			tasks.Wait()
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
