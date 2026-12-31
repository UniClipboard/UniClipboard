package relayclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
)

func TestReadChunkBody(t *testing.T) {
	const size = 8 << 10
	body := strings.Repeat("x", size)
	for _, tc := range []struct {
		name   string
		hint   int64
		body   string
		fail   bool
		cancel bool
		code   string
	}{
		{name: "exact", hint: size, body: body},
		{name: "small", hint: 4, body: "data"},
		{name: "unknown", hint: -1, body: body},
		{name: "excessive hint", hint: 1 << 40, body: "data"},
		{name: "understated", hint: size - 1, body: body},
		{name: "oversize", hint: size, body: body + "x", code: "limit_exceeded"},
		{name: "unknown oversize", hint: -1, body: body + "x", code: "limit_exceeded"},
		{name: "truncated", hint: size, body: body[:size-1], fail: true, code: "unavailable"},
		{name: "late failure", hint: size, body: body, fail: true, code: "unavailable"},
		{name: "canceled", hint: size, body: body[:size-1], fail: true, cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var r io.Reader = strings.NewReader(tc.body)
			if tc.fail {
				r = io.MultiReader(r, iotest.ErrReader(io.ErrUnexpectedEOF))
			}
			if tc.cancel {
				cancel()
			}
			resp := &http.Response{Body: io.NopCloser(r), ContentLength: tc.hint}
			data, err := readChunkBody(ctx, resp, size)
			switch {
			case tc.cancel:
				if data != nil || !errors.Is(err, context.Canceled) {
					t.Fatalf("expected cancellation, got %v", err)
				}
			case tc.code != "":
				if e, ok := errors.AsType[*Error](err); data != nil || !ok || e.Code != tc.code {
					t.Fatalf("expected %s, got %v", tc.code, err)
				}
			case err != nil || string(data) != tc.body:
				t.Fatalf("incorrect body or error: %v", err)
			}
		})
	}
}
