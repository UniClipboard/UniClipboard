package downloadproxy

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestUpdateProxyPrecedence(t *testing.T) {
	req := httptest.NewRequest("GET", "https://example.org/file?private=1", http.NoBody)
	fallback := http.ProxyURL(&url.URL{Scheme: "http", Host: "environment:80"})
	for _, tc := range []struct {
		name   string
		routes []string
		want   string
	}{
		{"system", []string{"http://system:8888", "direct://"}, "http://system:8888"},
		{"socks", []string{"socks://system:1080"}, "socks5://system:1080"},
		{"bypass", []string{"direct://"}, ""},
		{"unconfigured", nil, "http://environment:80"},
		{"empty", []string{}, "http://environment:80"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := updateProxy(req, func(_ context.Context, origin *url.URL) ([]string, error) {
				if origin.String() != "https://example.org/" {
					t.Fatal("resolver received more than origin")
				}
				return tc.routes, nil
			}, fallback)
			if err != nil || got == nil && tc.want != "" || got != nil && got.String() != tc.want {
				t.Fatal("unexpected proxy choice")
			}
		})
	}
	local := httptest.NewRequest("GET", "http://127.0.0.1/test", http.NoBody)
	if got, err := updateProxy(local, nil, fallback); err != nil || got != nil {
		t.Fatal("loopback escaped")
	}
}

func TestUpdateRoutingIsScoped(t *testing.T) {
	old := updateResolver
	defer func() { updateResolver = old }()
	calls := 0
	updateResolver = func(context.Context, *url.URL) ([]string, error) { calls++; return []string{"http://system:8080"}, nil }
	for _, value := range []string{"", Automatic, "http://manual:1234"} {
		tr, closeIdle, err := OpenUpdate(value)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "https://example.org/", http.NoBody)
		got, err := tr.(*http.Transport).Proxy(req)
		closeIdle()
		want := "http://system:8080"
		if value != "" && value != Automatic {
			want = value
		}
		if err != nil || got == nil || got.String() != want {
			t.Fatal("unexpected update route")
		}
	}
	if calls != 2 {
		t.Fatal("manual setting triggered discovery")
	}
	tr, closeIdle, err := Open(Automatic)
	if err != nil {
		t.Fatal(err)
	}
	defer closeIdle()
	if automatic == nil && tr != http.DefaultTransport {
		t.Fatal("marketplace transport changed")
	}
}

func TestAutomaticUpdateUsesResolvedProxy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() || r.Host != "release.invalid" {
			http.Error(w, "unexpected target", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	old := updateResolver
	defer func() { updateResolver = old }()
	calls := 0
	updateResolver = func(context.Context, *url.URL) ([]string, error) { calls++; return []string{proxy.URL}, nil }
	tr, closeIdle, err := OpenUpdate("")
	if err != nil {
		t.Fatal(err)
	}
	defer closeIdle()
	client := http.Client{Transport: tr, Timeout: 3 * time.Second}
	for _, path := range []string{"/check", "/download"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://release.invalid"+path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatal("proxy did not receive request")
		}
	}
	if calls != 1 {
		t.Fatal("repeated system lookup within one operation")
	}
}

func TestProbeCancellationLeavesSharedDiscoveryRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		origin := &url.URL{Scheme: "https", Host: "release.invalid"}
		release := make(chan struct{})
		calls := 0
		lookup := sharedRoutes(t.Context(), func(ctx context.Context, _ *url.URL) ([]string, error) {
			calls++
			select {
			case <-release:
				return []string{"direct://"}, nil
			case <-ctx.Done():
				return nil, nil
			}
		})
		probe, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() { _, err := lookup(probe, origin); result <- err }()
		synctest.Wait()
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		close(release)
		routes, err := lookup(t.Context(), origin)
		if err != nil || len(routes) != 1 || calls != 1 {
			t.Fatalf("lost shared result: %v, calls %d", err, calls)
		}
	})
}

func TestStalledDiscoveryNeverFallsBackOrPoisonsRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		blocked := make(chan struct{})
		defer close(blocked)
		var calls atomic.Int32
		lookup := sharedRoutes(t.Context(), func(_ context.Context, _ *url.URL) ([]string, error) {
			if calls.Add(1) == 1 {
				<-blocked
				return nil, nil
			}
			return []string{"http://proxy.invalid:8080"}, nil
		})
		req := httptest.NewRequest("GET", "https://example.org/", http.NoBody)
		fallback := func(*http.Request) (*url.URL, error) { t.Fatal("unexpected environment fallback"); return nil, nil }
		if _, err := updateProxy(req, lookup, fallback); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		got, err := updateProxy(req, lookup, fallback)
		if err != nil || got == nil || got.Host != "proxy.invalid:8080" {
			t.Fatal("retry did not resolve a fresh proxy")
		}
	})
}

func TestClosingUpdateCancelsDiscovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner, closeOperation := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		lookup := sharedRoutes(owner, func(ctx context.Context, _ *url.URL) ([]string, error) {
			<-ctx.Done()
			close(stopped)
			return nil, nil
		})
		result := make(chan error, 1)
		go func() {
			_, err := lookup(t.Context(), &url.URL{Host: "release.invalid", Scheme: "https"})
			result <- err
		}()
		synctest.Wait()
		closeOperation()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		<-stopped
	})
}

func checkFailedDiscovery(t *testing.T, routes []string, lookupErr error) {
	t.Helper()
	calls := 0
	lookup := sharedRoutes(t.Context(), func(context.Context, *url.URL) ([]string, error) {
		calls++
		if calls == 1 {
			return routes, lookupErr
		}
		return []string{"http://system.invalid:8080"}, nil
	})
	req := httptest.NewRequest("GET", "https://release.invalid/", http.NoBody)
	fallback := func(*http.Request) (*url.URL, error) {
		t.Fatal("failed discovery permitted environment fallback")
		return nil, nil
	}
	if _, err := updateProxy(req, lookup, fallback); !errors.Is(err, ErrLookup) {
		t.Fatalf("expected system lookup failure, got %v", err)
	}
	got, err := updateProxy(req, lookup, fallback)
	if err != nil || got == nil || got.Host != "system.invalid:8080" {
		t.Fatal("failed lookup was cached")
	}
}

func TestFailedResolverDoesNotSelectEnvironment(t *testing.T) {
	checkFailedDiscovery(t, nil, ErrLookup)
}
