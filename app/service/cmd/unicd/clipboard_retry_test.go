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
	for name, fail := range map[string]func(*clipboardOutage){
		"another user is active": func(o *clipboardOutage) {
			prepareDesktopClipboard = func(context.Context) bool { return !o.fails() }
		},
		"clipboard cannot be opened": func(o *clipboardOutage) {
			open := openDesktopBoard
			openDesktopBoard = func() (clipboardintegration.Board, error) {
				if o.fails() {
					return nil, errors.New("clipboard cannot be opened")
				}
				return open()
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, outage := startWithoutClipboard(t, fail)
			err := client.EnableDesktopClipboard(t.Context())
			if failure, ok := errors.AsType[*api.Error](err); !ok || failure.Status != http.StatusServiceUnavailable {
				t.Fatalf("first answer = %v, want HTTP 503", err)
			}
			eventually := func(what string, done func() bool) {
				t.Helper()
				for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatal(what)
					}
				}
			}
			eventually("the service forgot the request", func() bool { return outage.failures.Load() >= 3 })
			if _, err := client.Clipboard(t.Context()); err == nil {
				t.Fatal("the clipboard was ready during the outage")
			}
			outage.over.Store(true)
			eventually("the clipboard did not open after the outage", func() bool {
				_, err := client.Clipboard(t.Context())
				return err == nil
			})
			time.Sleep(20 * clipboardRetryBase)
			if got := outage.successes.Load(); got != 1 {
				t.Fatalf("opened the clipboard %d times, want once", got)
			}
		})
	}
}

// A session that never has a clipboard is a final answer.
func TestDesktopClipboardDoesNotRetryUnsupportedSession(t *testing.T) {
	client, outage := startWithoutClipboard(t, func(o *clipboardOutage) {
		openDesktopBoard = func() (clipboardintegration.Board, error) {
			o.fails()
			return nil, nativeboard.ErrDesktopClipboardUnsupported
		}
	})
	if err := client.EnableDesktopClipboard(t.Context()); api.ReasonOf(err) != api.ReasonClipboardUnsupported {
		t.Fatalf("answer = %v, want %s", err, api.ReasonClipboardUnsupported)
	}
	time.Sleep(20 * clipboardRetryBase)
	if tries := outage.failures.Load(); tries != 1 {
		t.Fatalf("tried %d times, want once", tries)
	}
}

// clipboardOutage lasts until the test ends it.
type clipboardOutage struct {
	over                atomic.Bool
	failures, successes atomic.Int32
}

func (o *clipboardOutage) fails() bool {
	if o.over.Load() {
		o.successes.Add(1)
		return false
	}
	o.failures.Add(1)
	return true
}

func startWithoutClipboard(t *testing.T, fail func(*clipboardOutage)) (*api.Client, *clipboardOutage) {
	t.Helper()
	prepare, base := prepareDesktopClipboard, clipboardRetryBase
	// Registered first, so it runs after the service has stopped.
	t.Cleanup(func() { prepareDesktopClipboard, clipboardRetryBase = prepare, base })
	clipboardRetryBase = 5 * time.Millisecond
	client, _ := serveClipboardHTTP(t, nil)
	outage := &clipboardOutage{}
	fail(outage)
	return client, outage
}
