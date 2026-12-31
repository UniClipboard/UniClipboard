//go:build linux && !android && (amd64 || arm64)

package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/uniclipboard/unic/internal/downloadproxy"
)

func TestGnomeProxyConfiguration(t *testing.T) {
	for _, tc := range []struct {
		kind       string
		mode       int32
		configured bool
	}{
		{"GDummyProxyResolver", 0, false},
		{"GProxyResolverGnome", 0, false},
		{"GProxyResolverGnome", 1, true},
		{"GProxyResolverGnome", 2, true},
		{"GProxyResolverPortal", 0, true},
	} {
		g := gioAPI{
			typeName: func(uintptr) string { return tc.kind },
			settingsNew: func(schema string) uintptr {
				if tc.kind != "GProxyResolverGnome" || schema != "org.gnome.system.proxy" {
					t.Fatal("unexpected schema lookup")
				}
				return 1
			},
			settingsEnum: func(_ uintptr, key string) int32 {
				if key != "mode" {
					t.Fatal(key)
				}
				return tc.mode
			},
			unref: func(uintptr) {},
		}
		if g.configured(1) != tc.configured {
			t.Fatalf("%s mode %d", tc.kind, tc.mode)
		}
	}
}

func TestGIOCancellationBeforeRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		released := false
		g := gioAPI{
			cancelNew: func() uintptr { return 7 },
			lookup: func(_ uintptr, _ string, c uintptr, _ *uintptr) uintptr {
				if c != 7 {
					t.Fatal("missing cancellable")
				}
				cancel()
				<-stopped
				return 0
			},
			cancel: func(c uintptr) {
				if c != 7 {
					t.Error("wrong cancellable")
				}
				close(stopped)
			},
			unref: func(c uintptr) { released = c == 7 },
		}
		_, _ = g.routes(ctx, 1, "https://example.org/")
		if !released {
			t.Fatal("cancellable leaked")
		}
	})
}

func TestFailedGIOLookupDoesNotSelectEnvironment(t *testing.T) {
	freed := false
	g := gioAPI{
		cancelNew: func() uintptr { return 1 },
		unref:     func(uintptr) {},
		lookup:    func(_ uintptr, _ string, _ uintptr, gerr *uintptr) uintptr { *gerr = 2; return 0 },
		errorFree: func(e uintptr) { freed = e == 2 },
	}
	routes, err := g.routes(t.Context(), 1, "https://example.org/")
	if !freed {
		t.Fatal("GError leaked")
	}
	if len(routes) != 0 || !errors.Is(err, downloadproxy.ErrLookup) {
		t.Fatal("GIO failure treated as missing configuration")
	}
}
