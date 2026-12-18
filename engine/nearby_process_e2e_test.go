package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/wire"
)

// Exit without Close after both acknowledgments are lost. A successful retry
// must use only the original profile, retained receipt and persistent source.
// Neither endpoint may issue or accept a second body, including during boot.
const nearbyCrashExit = 77

func TestNearbyProcessRecoveryEndToEnd(t *testing.T) {
	fixture, ok := any(new(lan.Transport)).(interface {
		ControlFaultForTest(func(string, *wire.LANControl) bool)
	})
	if !ok || os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires nearby-control.py and isolated profiles")
	}
	if side := os.Getenv("UNIC_NEARBY_CHILD"); side != "" {
		c := &processRecovery{dir: os.Getenv("UNIC_NEARBY_FIXTURE"), role: side, sender: os.Getenv("UNIC_NEARBY_SENDER"), phase: os.Getenv("UNIC_NEARBY_PHASE")}
		if !filepath.IsAbs(c.dir) || (side != "mac" && side != "ios") {
			t.Fatal("invalid child fixture")
		}
		fixture.ControlFaultForTest(c.observe)
		defer fixture.ControlFaultForTest(nil)
		c.run(t)
		return
	}
	for _, mode := range []string{"sender", "receiver", "both"} {
		for _, sender := range []string{"mac", "ios"} {
			t.Run(mode+"/"+sender, func(t *testing.T) {
				dir := t.TempDir()
				for _, role := range []string{"mac", "ios"} {
					t.Run(role, func(t *testing.T) {
						t.Parallel()
						crash := mode == "both" || (mode == "sender") == (role == sender)
						run := func(phase string) int { return runRecoveryChild(t, dir, role, sender, phase) }
						if crash {
							if run("crash") != nearbyCrashExit {
								t.Fatal("did not reach interruption")
							}
							if mode == "both" {
								ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
								defer cancel()
								_, _, exchange := nearbyRendezvous(ctx, t, dir, role)
								exchange("exited", "1")
							}
							if run("restore") != 0 {
								t.Fatal("restarted process failed")
							}
						} else if run("live") != 0 {
							t.Fatal("live process failed")
						}
					})
				}
			})
			if t.Failed() {
				return
			}
		}
	}
}

func runRecoveryChild(t *testing.T, dir, role, sender, phase string) int {
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNearbyProcessRecoveryEndToEnd$", "-test.v", "-test.timeout=2m")
	cmd.Env = append(os.Environ(), "TMPDIR="+dir, "UNIC_NEARBY_FIXTURE="+dir, "UNIC_NEARBY_CHILD="+role, "UNIC_NEARBY_SENDER="+sender, "UNIC_NEARBY_PHASE="+phase)
	output, err := cmd.CombinedOutput()
	t.Logf("role=%s phase=%s\n%s", role, phase, output)
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal("start child")
	}
	return cmd.ProcessState.ExitCode()
}

type processRecovery struct {
	dir, role, sender, phase              string
	offers, batches, queries, completions atomic.Int32
	wrongID                               atomic.Bool
}

func (c *processRecovery) observe(stage string, f *wire.LANControl) bool {
	switch stage {
	case wire.LANOffer:
		if c.offers.Add(1) == 1 && c.phase != "restore" {
			digest := sha256.Sum256([]byte(f.TransferID))
			if f.TransferID == "" || os.WriteFile(filepath.Join(c.dir, "original.digest"), digest[:], 0o600) != nil {
				c.wrongID.Store(true)
			}
		}
	case "batch":
		c.batches.Add(1)
	case wire.LANResultQuery:
		c.queries.Add(1)
		digest := sha256.Sum256([]byte(f.TransferID))
		original, err := os.ReadFile(filepath.Join(c.dir, "original.digest"))
		if err != nil || !bytes.Equal(original, digest[:]) {
			c.wrongID.Store(true)
		}
	case wire.LANComplete:
		return c.completions.Add(1) <= 2 && c.phase != "restore"
	}
	return false
}

func (c *processRecovery) run(t *testing.T) {
	profile := filepath.Join(c.dir, c.role+"-profile")
	inbox := filepath.Join(c.dir, c.role+"-inbox")
	if c.phase != "restore" {
		if os.Mkdir(inbox, 0o700) != nil {
			t.Fatal("create inbox")
		}
		runNearbySide(t, c.dir, c.role, c.sender, nil, func(t *testing.T, opts *engine.Options) nearbyExercise {
			opts.DataDir = profile
			configureNearbyInboxAt(opts, inbox)
			return func(ctx context.Context, e *engine.Engine, peer, _, _ string, exchange func(string, string) string) {
				if c.role == c.sender {
					sub := commitControlFixture(ctx, t, e, peer, "process", c.dir, 65)
					checkControlOutcome(ctx, t, e, sub.OperationID, peer, api.CodeTimeout)
				}
				exchange("loss", "1")
				c.counts(t, 0)
				c.history(ctx, t, e, true)
				exchange("before-exit", "1")
				if c.phase == "crash" {
					if t.Failed() {
						t.FailNow()
					}
					os.Exit(nearbyCrashExit)
				}
				c.retry(ctx, t, e, peer, inbox, exchange)
			}
		})
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 105*time.Second)
	defer cancel()
	check, _, exchange := nearbyRendezvous(ctx, t, c.dir, c.role)
	peer, err := os.ReadFile(filepath.Join(c.dir, otherNearbyRole(c.role)+".id"))
	check("peer", err)
	opts := nearbyProfile(profile)
	configureNearbyInboxAt(&opts, inbox)
	e, err := engine.New(ctx, opts)
	check("restore", err)
	defer func() { check("stop", e.Close(context.Background())) }()
	check("start", e.Start(ctx))
	c.retry(ctx, t, e, string(peer), inbox, exchange)
	exchange("verified", "1")
}

func (c *processRecovery) counts(t *testing.T, retry int32) {
	t.Helper()
	var first int32 = 1
	if c.phase == "restore" {
		first = 0
	}
	offers, batches, queries, completions := c.offers.Load(), c.batches.Load(), c.queries.Load(), c.completions.Load()
	t.Logf("role=%s phase=%s retry=%d offers=%d batches=%d queries=%d completions=%d", c.role, c.phase, retry, offers, batches, queries, completions)
	if c.role == c.sender {
		if c.wrongID.Load() || offers != first || batches != first || queries != first+retry {
			t.Fatal("unexpected transfer or query")
		}
	} else if completions != 2*first+retry || offers != 0 || batches != 0 || queries != 0 {
		t.Fatal("unexpected receive or response")
	}
}

func (c *processRecovery) history(ctx context.Context, t *testing.T, e *engine.Engine, save bool) api.HistoryID {
	page, err := e.ListHistory(ctx, api.ListHistoryRequest{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatal("expected one history item")
	}
	id := page.Items[0].ID
	path := filepath.Join(c.dir, c.role+".history")
	hash := sha256.Sum256([]byte(id))
	if save {
		if os.WriteFile(path, hash[:], 0o600) != nil {
			t.Fatal("save history digest")
		}
	} else if saved, err := os.ReadFile(path); err != nil || !bytes.Equal(saved, hash[:]) {
		t.Fatal("history changed")
	}
	return id
}

func (c *processRecovery) retry(ctx context.Context, t *testing.T, e *engine.Engine, peer, inbox string, exchange func(string, string) string) {
	waitControlPeer(ctx, t, e, peer)
	exchange("after-boot", "1")
	time.Sleep(time.Second)
	c.counts(t, 0)
	history := c.history(ctx, t, e, false)
	exchange("idle", "1")
	if c.role == c.sender {
		sub, err := e.SendHistory(ctx, api.SendHistoryRequest{RequestID: "retry", HistoryID: history, DeviceIDs: []api.DeviceID{api.DeviceID(peer)}})
		if err != nil || sub.HistoryID != history || sub.OperationID == "" {
			t.Fatal("retry from retained history")
		}
		checkControlOutcome(ctx, t, e, sub.OperationID, peer, "")
	}
	exchange("receipt", "1")
	c.counts(t, 1)
	c.history(ctx, t, e, false)
	if c.role != c.sender {
		checkControlReceive(ctx, t, e, inbox, "process", 65)
	}
}
