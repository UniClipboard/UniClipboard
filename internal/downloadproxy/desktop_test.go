package downloadproxy

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestDesktopLookupAcceptsOnlyOrigins(t *testing.T) {
	previous := updateResolver
	defer func() { updateResolver = previous }()
	calls := 0
	RegisterUpdateResolver(func(_ context.Context, origin *url.URL) ([]string, error) {
		calls++
		switch origin.Host {
		case "system.invalid":
			return []string{"http://proxy.invalid:8080"}, nil
		case "bypass.invalid":
			return []string{"direct://"}, nil
		case "unset.invalid":
			return nil, nil
		default:
			return nil, errors.New("resolver details")
		}
	})
	for _, tc := range []struct{ origin, want string }{
		{"https://system.invalid/", `["http://proxy.invalid:8080"]`},
		{"https://bypass.invalid/", `["direct://"]`},
		{"https://unset.invalid/", "null"},
	} {
		var out strings.Builder
		if err := serveLookup(strings.NewReader(tc.origin), &out); err != nil || strings.TrimSpace(out.String()) != tc.want {
			t.Fatal("unexpected desktop proxy reply")
		}
	}
	for _, input := range []string{"https://failed.invalid/", "http://example.org/", "https://example.org/file", "https://example.org/?query", "https://user@example.org/", "https://example.org/#fragment", "https://example.org/%2f"} {
		var out strings.Builder
		if err := serveLookup(strings.NewReader(input), &out); !errors.Is(err, ErrLookup) || out.Len() != 0 {
			t.Fatal("invalid lookup returned data")
		}
	}
	if calls != 4 {
		t.Fatal("unexpected resolver call count", calls)
	}
}
