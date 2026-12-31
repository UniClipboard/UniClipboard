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

// clipboardService counts enable requests.
type clipboardService struct {
	reply http.HandlerFunc
	calls atomic.Int32
}

func (s *clipboardService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.calls.Add(1)
	s.reply(w, r)
}

func answer(status int, reason string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(api.ErrorBody{Error: "no clipboard", Reason: reason})
	}
}

// after matches unicd while it cannot read the clipboard.
func after(delay time.Duration, reply http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(delay):
			reply(w, r)
		case <-r.Context().Done():
		}
	}
}

func TestAttachOpensWithoutClipboard(t *testing.T) {
	t.Parallel()
	enabled := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }
	notReady := answer(http.StatusServiceUnavailable, "")
	noSupport := answer(http.StatusNotImplemented, api.ReasonClipboardUnsupported)
	for name, tc := range map[string]struct {
		reply       http.HandlerFunc
		opensAfter  time.Duration
		status      int // of the error that ends the start
		unsupported bool
		failsLater  bool // after Desktop has opened
	}{
		"ready":                   {reply: enabled},
		"ready late":              {reply: after(5*time.Second, enabled), opensAfter: clipboardGrace},
		"cannot read":             {reply: after(10*time.Second, notReady), opensAfter: clipboardGrace},
		"cannot open":             {reply: notReady},
		"session without support": {reply: noSupport, unsupported: true},
		"no support, slow answer": {reply: after(5*time.Second, noSupport), opensAfter: clipboardGrace, unsupported: true},
		"service is retiring":     {reply: answer(http.StatusConflict, ""), status: http.StatusConflict},
		"service is broken":       {reply: answer(http.StatusInternalServerError, ""), status: http.StatusInternalServerError},
		"retiring, slow answer":   {reply: after(5*time.Second, answer(http.StatusConflict, "")), opensAfter: clipboardGrace, failsLater: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				service := &clipboardService{reply: tc.reply}
				var unsupported atomic.Bool
				started := time.Now()
				a, err := Attach(t.Context(), t.Context(), api.NewClientWithHandler(service), Integrations{
					DaemonClipboard: true, ClipboardUnsupported: func() { unsupported.Store(true) },
				})
				if took := time.Since(started); took != tc.opensAfter {
					t.Errorf("Desktop waited %v for the clipboard, want %v", took, tc.opensAfter)
				}
				failure, _ := errors.AsType[*api.Error](err)
				if (err != nil) != (tc.status != 0) || err != nil && (failure == nil || failure.Status != tc.status) {
					t.Fatalf("Attach: %v, want status %d", err, tc.status)
				}
				time.Sleep(time.Minute)
				synctest.Wait()
				if calls := service.calls.Load(); calls != 1 || unsupported.Load() != tc.unsupported {
					t.Errorf("asked %d times, unsupported = %v, want once, %v", calls, unsupported.Load(), tc.unsupported)
				}
				if a != nil {
					if a.Failed() != tc.failsLater {
						t.Errorf("failed later = %v, want %v", a.Failed(), tc.failsLater)
					}
					a.Stop()
				}
			})
		})
	}
}

func TestAttachEndsWithStartup(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		service := &clipboardService{reply: after(10*time.Second, answer(http.StatusServiceUnavailable, ""))}
		startup, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := Attach(startup, t.Context(), api.NewClientWithHandler(service), Integrations{DaemonClipboard: true})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Attach: %v, want %v", err, context.DeadlineExceeded)
		}
	})
}
