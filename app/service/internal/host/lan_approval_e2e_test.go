//go:build unic_e2e && !windows

package host

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/service/internal/server"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func lanClient(t *testing.T, h *host) *api.Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s")
	l, err := server.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: server.Handler(h.n, h.cfg), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return api.NewClient(path)
}

func TestLANApprovalServiceEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("needs a LAN interface")
	}
	for _, mode := range []string{"first", "trusted", "reject", "cancel", "expire"} {
		t.Run(mode, func(t *testing.T) {
			left, right := newHost(t, false), newHost(t, false)
			trusted := mode != "first"
			if trusted {
				pair(t, left, right)
			}
			a, b := lanClient(t, left), lanClient(t, right)
			ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
			defer stop()
			var previous api.Approval
			// A cancelled or expired request can be retried only with a new snapshot.
			for attempt := 0; attempt < 2; attempt++ {
				lifetime := 5 * time.Second
				if attempt == 0 && mode == "expire" {
					lifetime = time.Second
				}
				live, cancel := context.WithTimeout(ctx, lifetime)
				defer cancel()
				result := make(chan error, 1)
				go func() { result <- left.n.e.PairLANForE2E(live, right.n.e, trusted) }()
				snapshot := func(c *api.Client) api.PendingPeer {
					var p api.PendingPeer
					eventually(t, "scoped request", func() bool {
						list, err := c.Pending(ctx)
						if err != nil || len(list) != 1 {
							return false
						}
						p = list[0]
						return p.LANRequestID != "" && p.LANRequestExpiresMS > 0
					})
					if p.Trusted != trusted {
						t.Fatal("wrong approval ceremony")
					}
					return p
				}
				x, y := snapshot(a), snapshot(b)
				if x.Fingerprint == "" || x.Fingerprint != y.Fingerprint {
					t.Fatal("peer mismatch")
				}
				if attempt > 0 {
					if _, err := a.Approve(ctx, x.ID, previous); err == nil {
						t.Fatal("stale screen approved retry")
					}
				}
				previous = x.LANDecision("allow", true, false)
				if _, err := a.Approve(ctx, x.ID, previous); err != nil {
					t.Fatal("sender failed", err)
				}
				if !snapshot(a).LANRequestSent {
					t.Fatal("missing waiting state")
				}
				if attempt == 0 && mode != "first" && mode != "trusted" {
					var err error
					switch mode {
					case "reject":
						_, err = b.Approve(ctx, y.ID, y.LANDecision("reject", false, false))
					case "cancel":
						_, err = a.Approve(ctx, x.ID, x.LANDecision("cancel", false, false))
					}
					if err != nil {
						t.Fatal("request termination failed")
					}
					select {
					case err = <-result:
					case <-time.After(2 * time.Second):
						t.Fatal("peer did not observe cancellation before expiry")
					}
					if err == nil {
						t.Fatal("one-sided approval")
					}
					eventually(t, "no stale request", func() bool { return len(pending(left))+len(pending(right)) == 0 })
					if !connected(left, right) {
						t.Fatal("Tailcat path lost")
					}
					continue
				}
				if _, err := b.Approve(ctx, y.ID, y.LANDecision("allow", true, false)); err != nil {
					t.Fatal("receiver failed", err)
				}
				if err := <-result; err != nil {
					t.Fatal("readiness failed", err)
				}
				for _, c := range []*api.Client{a, b} {
					st, err := c.Status(ctx)
					if err != nil || len(st.Peers) != 1 || len(st.Pending) != 0 {
						t.Fatal("device duplicated or still pending")
					}
					found := false
					for _, p := range st.Peers[0].Bindings {
						if p.InstanceID == "engine:lan" && p.State == "authorized" {
							found = true
						}
					}
					if !found {
						t.Fatal("missing LAN binding")
					}
				}
				return
			}
		})
	}
}
