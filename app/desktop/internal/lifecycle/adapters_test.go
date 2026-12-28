package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

// clipboardService answers each enable request with the next reply and repeats
// the last one.
type clipboardService struct {
	replies []func(http.ResponseWriter, *http.Request)
	calls   atomic.Int32
}

func (s *clipboardService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	call := int(s.calls.Add(1)) - 1
	s.replies[min(call, len(s.replies)-1)](w, r)
}

func enabled(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }

func cannotOpen(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "desktop clipboard is unavailable", http.StatusServiceUnavailable)
}

// waitsForClipboard matches unicd while it cannot read the clipboard.
func waitsForClipboard(w http.ResponseWriter, r *http.Request) {
	select {
	case <-time.After(10 * time.Second):
		cannotOpen(w, r)
	case <-r.Context().Done():
	}
}

func retiring(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "desktop clipboard is unavailable", http.StatusConflict)
}

func noSupport(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNotImplemented)
	_ = json.NewEncoder(w).Encode(api.ErrorBody{Error: "unsupported", Reason: api.ReasonClipboardUnsupported})
}

func TestAttachKeepsServiceUnlessItRefusesDesktop(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		replies     []func(http.ResponseWriter, *http.Request)
		opensAfter  time.Duration
		refused     bool
		unsupported bool
		calls       int32 // after two minutes
	}{
		"ready":                         {replies: []func(http.ResponseWriter, *http.Request){enabled}, calls: 1},
		"waits, then works":             {replies: []func(http.ResponseWriter, *http.Request){waitsForClipboard, waitsForClipboard, enabled}, opensAfter: clipboardGrace, calls: 3},
		"cannot open yet, then works":   {replies: []func(http.ResponseWriter, *http.Request){cannotOpen, enabled}, calls: 2},
		"waits, then has no support":    {replies: []func(http.ResponseWriter, *http.Request){waitsForClipboard, noSupport}, opensAfter: clipboardGrace, unsupported: true, calls: 2},
		"session without support":       {replies: []func(http.ResponseWriter, *http.Request){noSupport}, unsupported: true, calls: 1},
		"service is retiring":           {replies: []func(http.ResponseWriter, *http.Request){retiring}, refused: true, calls: 1},
		"never works, tried every 40 s": {replies: []func(http.ResponseWriter, *http.Request){waitsForClipboard}, opensAfter: clipboardGrace, calls: 6},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				service := &clipboardService{replies: tc.replies}
				unsupported := false
				started := time.Now()
				a, err := Attach(t.Context(), t.Context(), api.NewClientWithHandler(service), Integrations{
					DaemonClipboard: true, ClipboardUnsupported: func() { unsupported = true },
				})
				if took := time.Since(started); took != tc.opensAfter {
					t.Errorf("Desktop waited %v for the clipboard, want %v", took, tc.opensAfter)
				}
				if ClipboardRefused(err) != tc.refused || !tc.refused && err != nil {
					t.Fatalf("Attach: %v", err)
				}
				time.Sleep(2 * time.Minute)
				synctest.Wait()
				if calls := service.calls.Load(); calls != tc.calls || unsupported != tc.unsupported {
					t.Errorf("calls = %d, unsupported = %v, want %d, %v", calls, unsupported, tc.calls, tc.unsupported)
				}
				if a != nil {
					a.Stop()
				}
			})
		})
	}
}

func TestAttachEndsWithStartup(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		service := &clipboardService{replies: []func(http.ResponseWriter, *http.Request){waitsForClipboard}}
		startup, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := Attach(startup, t.Context(), api.NewClientWithHandler(service), Integrations{DaemonClipboard: true})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Attach: %v, want %v", err, context.DeadlineExceeded)
		}
		time.Sleep(time.Minute)
		if calls := service.calls.Load(); calls != 1 {
			t.Fatalf("asked %d times after startup ended", calls)
		}
	})
}
