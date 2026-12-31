//go:build darwin || linux || windows

package main

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/nativeboard"
)

// Desktop asks once and may exit. The service has to remember the request if
// it cannot open the clipboard yet.
func TestDesktopClipboardOpensAfterFailedStart(t *testing.T) {
	for name, fail := range map[string]func(*atomic.Int32){
		"another user is active": func(left *atomic.Int32) {
			prepareDesktopClipboard = func(context.Context) bool { return left.Add(-1) < 0 }
		},
		"clipboard cannot be opened": func(left *atomic.Int32) {
			open := openDesktopBoard
			openDesktopBoard = func() (clipboardintegration.Board, error) {
				if left.Add(-1) >= 0 {
					return nil, errors.New("clipboard cannot be opened")
				}
				return open()
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, left := startWithoutClipboard(t, 3, fail)
			err := client.EnableDesktopClipboard(t.Context())
			if failure, ok := errors.AsType[*api.Error](err); !ok || failure.Status != http.StatusServiceUnavailable {
				t.Fatalf("first answer = %v, want HTTP 503", err)
			}
			if _, err := client.Clipboard(t.Context()); err == nil {
				t.Fatal("the clipboard was ready at once")
			}
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				if _, err := client.Clipboard(t.Context()); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the service forgot the request")
				}
			}
			if got := left.Load(); got != -1 {
				t.Fatalf("opened the clipboard %d times, want once", -got)
			}
		})
	}
}

// A session that never has a clipboard is a final answer.
func TestDesktopClipboardDoesNotRetryUnsupportedSession(t *testing.T) {
	client, left := startWithoutClipboard(t, 1000, func(left *atomic.Int32) {
		openDesktopBoard = func() (clipboardintegration.Board, error) {
			left.Add(-1)
			return nil, nativeboard.ErrDesktopClipboardUnsupported
		}
	})
	if err := client.EnableDesktopClipboard(t.Context()); api.ReasonOf(err) != api.ReasonClipboardUnsupported {
		t.Fatalf("answer = %v, want %s", err, api.ReasonClipboardUnsupported)
	}
	time.Sleep(20 * clipboardRetryBase)
	if tries := 1000 - left.Load(); tries != 1 {
		t.Fatalf("tried %d times, want once", tries)
	}
}

func startWithoutClipboard(t *testing.T, failures int32, fail func(*atomic.Int32)) (*api.Client, *atomic.Int32) {
	t.Helper()
	prepare, base := prepareDesktopClipboard, clipboardRetryBase
	// Registered first, so it runs after the service has stopped.
	t.Cleanup(func() { prepareDesktopClipboard, clipboardRetryBase = prepare, base })
	clipboardRetryBase = 5 * time.Millisecond
	client, _ := serveClipboardHTTP(t, nil)
	left := &atomic.Int32{}
	left.Store(failures)
	fail(left)
	return client, left
}
