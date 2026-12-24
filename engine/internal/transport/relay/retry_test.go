package relay

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/store"
)

type retryTransport struct {
	listStatus, eventStatus, registerStatus atomic.Int32
	lists, events, registrations            atomic.Int32
	dialDuration                            time.Duration
	registerGate                            chan struct{}
	replyAfterCancel                        time.Duration
	revokeDelay                             time.Duration
	registered                              atomic.Bool
	revocations                             atomic.Int32
	alternateListings                       bool
}

func (transport *retryTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	var status int32
	switch {
	case strings.HasSuffix(request.URL.Path, "/events"):
		transport.events.Add(1)
		time.Sleep(transport.dialDuration)
		status = transport.eventStatus.Load()
	case strings.HasSuffix(request.URL.Path, "/transfers"):
		attempt := transport.lists.Add(1)
		status = transport.listStatus.Load()
		if transport.alternateListings && attempt%2 == 0 {
			status = http.StatusServiceUnavailable
		}
	case strings.Contains(request.URL.Path, "/senders/"):
		if request.Method == http.MethodDelete {
			transport.revocations.Add(1)
			if transport.revokeDelay > 0 {
				select {
				case <-time.After(transport.revokeDelay):
				case <-request.Context().Done():
					return nil, request.Context().Err()
				}
			}
			transport.registered.Store(false)
			status = http.StatusNoContent
			break
		}
		transport.registrations.Add(1)
		status = transport.registerStatus.Load()
		if transport.replyAfterCancel > 0 {
			<-request.Context().Done()
			time.Sleep(transport.replyAfterCancel)
		} else if transport.registerGate != nil {
			select {
			case <-request.Context().Done():
				return nil, request.Context().Err()
			case <-transport.registerGate:
			}
		}
		if status == http.StatusNoContent {
			transport.registered.Store(true)
		}
	default:
		return nil, http.ErrNotSupported
	}
	return &http.Response{
		StatusCode: int(status), Header: make(http.Header),
		Body: io.NopCloser(strings.NewReader(`{"transfers":[]}`)),
	}, nil
}

type idleReceiver struct{ Receiver }

func (idleReceiver) RelayPending(context.Context, []Message, time.Time) error { return nil }

func (mb *Mailbox) register(ctx context.Context, hash string, limit int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return mb.waitRegistration(ctx, mb.startRegistration(hash, limit, true))
}

func retryFleet(t *testing.T, transport *retryTransport, auth api.OfficialRelayAuthProvider) *Fleet {
	t.Helper()
	owner, err := identity.FromSeed(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(filepath.Join(t.TempDir(), "retry.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	client := &http.Client{Transport: transport}
	fleet, _, err := Connect(t.Context(), Config{
		Auth: auth, Owner: owner, Receiver: idleReceiver{},
		Routes: &Routes{Store: database},
		Configure: func(cfg *relayclient.Config) {
			cfg.HTTPClient, cfg.SSEClient = client, client
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fleet.Close)
	return fleet
}

func TestMailboxOutageBudget(t *testing.T) {
	for _, scenario := range []struct {
		name               string
		list, events       int32
		dialDuration       time.Duration
		maxLists, maxDials int32
	}{
		{"unavailable", 503, 500, 0, 330, 68},
		{"unauthorized", 401, 401, 0, 330, 68},
		{"upgrade_required", 200, 426, 0, 330, 330},
		{"slow_handshake", 200, 503, 11 * time.Second, 330, 330},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				transport := &retryTransport{dialDuration: scenario.dialDuration}
				transport.listStatus.Store(scenario.list)
				transport.eventStatus.Store(scenario.events)
				fleet := retryFleet(t, transport, nil)
				fleet.Start(nil)
				time.Sleep(24 * time.Hour)
				synctest.Wait()
				lists, dials := transport.lists.Load(), transport.events.Load()
				t.Logf("24h listings=%d subscriptions=%d total=%d", lists, dials, lists+dials)
				if lists > scenario.maxLists || dials > scenario.maxDials || lists < 200 || dials < 40 {
					t.Fatal("mailbox recovery exceeded its request budget or stopped probing")
				}
			})
		})
	}
}

func addRetryMailbox(t *testing.T, fleet *Fleet, transport *retryTransport) *Mailbox {
	t.Helper()
	client := &http.Client{Transport: transport}
	fleet.cfg.Configure = func(cfg *relayclient.Config) {
		cfg.HTTPClient, cfg.SSEClient = client, client
	}
	mailbox := fleet.endpoint("https://secondary.test", true)
	if mailbox == nil {
		t.Fatal("secondary mailbox not initialized")
	}
	return mailbox
}

func TestMailboxListingRetryFloor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		unavailable := &retryTransport{}
		unavailable.listStatus.Store(http.StatusServiceUnavailable)
		fleet := retryFleet(t, unavailable, nil)
		limited := &retryTransport{}
		limited.listStatus.Store(http.StatusTooManyRequests)
		limited.eventStatus.Store(http.StatusTooManyRequests)
		secondary := addRetryMailbox(t, fleet, limited)
		for _, order := range [][]*Mailbox{{fleet.Primary, secondary}, {secondary, fleet.Primary}} {
			failed, floor := fleet.poll(t.Context(), startup, order)
			if len(failed) != 2 || floor != 30*time.Second {
				t.Fatalf("mixed 503 and 429: failed=%d floor=%v", len(failed), floor)
			}
		}
	})
}

func TestMailboxListingRetryIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		healthy := &retryTransport{}
		healthy.listStatus.Store(http.StatusOK)
		healthy.eventStatus.Store(http.StatusUpgradeRequired)
		fleet := retryFleet(t, healthy, nil)
		failed := &retryTransport{}
		failed.listStatus.Store(http.StatusServiceUnavailable)
		failed.eventStatus.Store(http.StatusServiceUnavailable)
		addRetryMailbox(t, fleet, failed)
		fleet.Start(nil)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if got := healthy.lists.Load(); got != 1 || failed.lists.Load() < 5 {
			t.Fatalf("listings during partial outage: healthy=%d failed=%d", got, failed.lists.Load())
		}
		before := failed.events.Load()
		failed.listStatus.Store(http.StatusOK)
		fleet.reconnect()
		synctest.Wait()
		if failed.events.Load() != before+1 {
			t.Fatal("successful listing did not immediately resume event probes")
		}
	})
}

func TestMailboxManualRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{}
		transport.listStatus.Store(http.StatusTooManyRequests)
		transport.eventStatus.Store(http.StatusTooManyRequests)
		fleet := retryFleet(t, transport, nil)
		fleet.Start(nil)
		time.Sleep(29 * time.Second)
		synctest.Wait()
		if transport.lists.Load() != 1 || transport.events.Load() != 1 {
			t.Fatal("retried a rate-limited mailbox within 30 seconds")
		}
		fleet.Wake(false)
		synctest.Wait()
		if transport.lists.Load() != 2 || transport.events.Load() != 2 {
			t.Fatal("manual refresh did not wake both requests exactly once")
		}
	})
}

func TestIntermittentListingRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{alternateListings: true}
		transport.listStatus.Store(http.StatusOK)
		transport.eventStatus.Store(http.StatusServiceUnavailable)
		fleet := retryFleet(t, transport, nil)
		fleet.Start(nil)
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		fleet.mu.Lock()
		unhealthy := time.Now().Before(fleet.Primary.unhealthyUntil)
		fleet.mu.Unlock()
		lists, dials := transport.lists.Load(), transport.events.Load()
		if !unhealthy || lists > 32 || dials > 32 || lists < 3 || dials < 3 {
			t.Fatalf("intermittent listings=%d dials=%d unhealthy=%t", lists, dials, unhealthy)
		}
	})
}

func TestCredentialWakePreservesCatchUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{}
		transport.listStatus.Store(http.StatusOK)
		transport.eventStatus.Store(http.StatusUpgradeRequired)
		fleet := retryFleet(t, transport, nil)
		fleet.Start(nil)
		synctest.Wait()
		for wake := range 2 {
			time.Sleep(4 * time.Minute)
			before := transport.lists.Load()
			fleet.Wake(true)
			synctest.Wait()
			if added := transport.lists.Load() - before; added != 1 {
				t.Fatalf("credential wake %d added %d listings, want one", wake+1, added)
			}
		}
	})
}

type delayedCredentials struct {
	ready atomic.Bool
}

func (auth *delayedCredentials) AccessKey(string) (string, bool) {
	return "", auth.ready.Load()
}

func (*delayedCredentials) OnUnauthorized(context.Context, string, string) bool { return false }

func (*delayedCredentials) RelayDirectory(context.Context, bool) (string, []string, bool) {
	return "", nil, true
}

func (auth *delayedCredentials) EnsureRelayOrigin(context.Context, string) bool {
	auth.ready.Store(true)
	return true
}

func (*delayedCredentials) EnsureDrainingRelayOrigin(context.Context, string) {}

func TestMailboxCredentialRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{}
		transport.listStatus.Store(http.StatusOK)
		transport.eventStatus.Store(http.StatusUpgradeRequired)
		fleet := retryFleet(t, transport, &delayedCredentials{})
		fleet.Start(func([]string, bool) {})
		synctest.Wait()
		if transport.events.Load() != 0 || transport.lists.Load() != 0 {
			t.Fatal("missing credentials must prevent outgoing requests")
		}
		for range 10 {
			if !fleet.ensure(t.Context(), relayclient.DefaultURL) {
				t.Fatal("could not prepare credential")
			}
			synctest.Wait()
		}
		if transport.events.Load() != 1 || transport.lists.Load() != 1 {
			t.Fatalf("credential admission caused %d dials and %d queries, want one each", transport.events.Load(), transport.lists.Load())
		}
	})
}

func TestSenderRegistrationCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{}
		transport.registerStatus.Store(http.StatusUnauthorized)
		fleet := retryFleet(t, transport, nil)
		for range 1000 {
			if err := fleet.Primary.register(t.Context(), "sender", 0); err == nil {
				t.Fatal("advertised an unregistered sender")
			}
		}
		if got := transport.registrations.Load(); got != 1 {
			t.Fatalf("registrations with rejected credentials = %d, want 1", got)
		}
		transport.registerStatus.Store(http.StatusNoContent)
		fleet.Wake(true)
		for range 2 {
			if err := fleet.Primary.register(t.Context(), "sender", 0); err != nil {
				t.Fatal(err)
			}
		}
		if got := transport.registrations.Load(); got != 2 {
			t.Fatalf("registrations after rotation = %d, want 2 total", got)
		}
	})
}

func trustedRetryPeer(t *testing.T, fleet *Fleet) string {
	t.Helper()
	return trustedRetryPeerWithSeed(t, fleet, 1)
}

func trustedRetryPeerWithSeed(t *testing.T, fleet *Fleet, first byte) string {
	t.Helper()
	seed := make([]byte, 32)
	seed[0] = first
	peer, err := identity.FromSeed(seed)
	if err != nil {
		t.Fatal(err)
	}
	routes := fleet.cfg.Routes
	device, err := routes.Store.AddDevice(peer.DeviceID(), peer.Public(), "peer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := routes.Store.TrustDevice(device.ID, device.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.token(device.ID, fleet.Primary.Client.Origin()); err != nil {
		t.Fatal(err)
	}
	return device.ID
}

func TestProfileDuringRegistrationCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{}
		transport.listStatus.Store(http.StatusOK)
		transport.eventStatus.Store(http.StatusUpgradeRequired)
		transport.registerStatus.Store(http.StatusTooManyRequests)
		fleet := retryFleet(t, transport, nil)
		peerID := trustedRetryPeer(t, fleet)
		var pushes, sent atomic.Int32
		fleet.cfg.PushProfiles = func() {
			pushes.Add(1)
			if _, ok, _ := fleet.Profile(peerID, false); ok {
				sent.Add(1)
			}
		}
		fleet.Start(nil)
		synctest.Wait()
		time.Sleep(5 * time.Second)
		transport.registerStatus.Store(http.StatusNoContent)
		for range 10 {
			if _, ok, _ := fleet.Profile(peerID, false); ok {
				t.Fatal("profile advertised during registration cooldown")
			}
		}
		time.Sleep(24 * time.Second)
		if transport.registrations.Load() != 1 || pushes.Load() != 0 {
			t.Fatal("profile wake bypassed the server cooldown")
		}
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if pushes.Load() != 1 || sent.Load() != 1 || transport.registrations.Load() != 2 {
			t.Fatalf("pushes=%d profiles=%d registrations=%d", pushes.Load(), sent.Load(), transport.registrations.Load())
		}
	})
}

func TestProfileWakeUsesEarliestCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fleet := retryFleet(t, &retryTransport{}, nil)
		var pushes atomic.Int32
		fleet.cfg.PushProfiles = func() { pushes.Add(1) }
		now := time.Now()
		fleet.deferProfiles(now.Add(5 * time.Minute))
		synctest.Wait()
		time.Sleep(10 * time.Second)
		for range 100 {
			fleet.deferProfiles(now.Add(30 * time.Second))
			fleet.deferProfiles(now.Add(time.Minute))
		}
		time.Sleep(19 * time.Second)
		synctest.Wait()
		if pushes.Load() != 0 {
			t.Fatal("woke before the first cooldown expired")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := pushes.Load(); got != 1 {
			t.Fatalf("wakes at the earliest deadline = %d, want 1", got)
		}
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if got := pushes.Load(); got != 1 {
			t.Fatalf("superseded deadlines caused extra wakes, got %d total", got)
		}
		fleet.deferProfiles(time.Now().Add(time.Minute))
		fleet.Close()
		time.Sleep(time.Minute)
		if pushes.Load() != 1 {
			t.Fatal("closed fleet pushed profiles")
		}
	})
}

func TestProfileRegistrationCompletion(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		status  int32
		timeout bool
	}{
		{"first failure", http.StatusTooManyRequests, false},
		{"late success", http.StatusNoContent, true},
		{"late failure", http.StatusTooManyRequests, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				transport := &retryTransport{registerGate: make(chan struct{})}
				transport.registerStatus.Store(scenario.status)
				fleet := retryFleet(t, transport, nil)
				var pushes, published atomic.Int32
				fleet.cfg.PushProfiles = func() {
					pushes.Add(1)
					if fleet.Primary.register(t.Context(), "sender", 0) == nil {
						published.Add(1)
					}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				result := make(chan error, 1)
				go func() { result <- fleet.Primary.register(ctx, "sender", 0) }()
				synctest.Wait()
				if scenario.timeout {
					time.Sleep(6 * time.Second)
					if err := <-result; !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("caller returned %v", err)
					}
				}
				close(transport.registerGate)
				synctest.Wait()
				if !scenario.timeout && <-result == nil {
					t.Fatal("unexpected registration success")
				}
				want := int32(1)
				if scenario.status == http.StatusTooManyRequests {
					want = 2
					transport.registerStatus.Store(http.StatusNoContent)
					time.Sleep(29 * time.Second)
					if pushes.Load() != 0 || transport.registrations.Load() != 1 {
						t.Fatal("retried before the cooldown elapsed")
					}
				}
				time.Sleep(time.Minute)
				synctest.Wait()
				if pushes.Load() != 1 || published.Load() != 1 || transport.registrations.Load() != want {
					t.Fatalf("pushes=%d published=%d registrations=%d, want 1, 1, %d", pushes.Load(), published.Load(), transport.registrations.Load(), want)
				}
			})
		})
	}
}

func TestProfileRegistrationRetryBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{}
		transport.registerStatus.Store(http.StatusTooManyRequests)
		fleet := retryFleet(t, transport, nil)
		fleet.cfg.PushProfiles = func() {
			_ = fleet.Primary.register(t.Context(), "sender", 0)
		}
		fleet.cfg.PushProfiles()
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		got := transport.registrations.Load()
		t.Logf("24h active sender registrations=%d", got)
		if got < 280 || got > 325 {
			t.Fatalf("registration probes stopped or exceeded the daily budget: %d", got)
		}
	})
}

func TestProfileRegistrationInvalidatedAfterTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{replyAfterCancel: time.Millisecond}
		transport.registerStatus.Store(http.StatusNoContent)
		fleet := retryFleet(t, transport, nil)
		var pushes atomic.Int32
		fleet.cfg.PushProfiles = func() { pushes.Add(1) }
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if err := fleet.Primary.register(ctx, "sender", 0); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("caller returned %v", err)
		}
		fleet.updateLimit(1)
		time.Sleep(time.Minute)
		synctest.Wait()
		if transport.registrations.Load() != 1 || pushes.Load() != 0 {
			t.Fatalf("superseded registration made %d attempts and woke sessions %d times", transport.registrations.Load(), pushes.Load())
		}
	})
}

func TestSenderRegistrationExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{}
		transport.registerStatus.Store(http.StatusForbidden)
		fleet := retryFleet(t, transport, nil)
		if fleet.Primary.register(t.Context(), "sender", 0) == nil {
			t.Fatal("registration should have failed")
		}
		transport.registerStatus.Store(http.StatusNoContent)
		time.Sleep(40 * time.Second)
		if err := fleet.Primary.register(t.Context(), "sender", 0); err != nil {
			t.Fatal(err)
		}
		fleet.updateLimit(1)
		if err := fleet.Primary.register(t.Context(), "sender", 1); err != nil {
			t.Fatal(err)
		}
		if got := transport.registrations.Load(); got != 3 {
			t.Fatalf("registrations after cooldown and limit change = %d, want 3", got)
		}
	})
}

func TestSenderRegistrationInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{registerGate: make(chan struct{})}
		transport.registerStatus.Store(http.StatusUnauthorized)
		fleet := retryFleet(t, transport, nil)
		const callers = 12
		results := make(chan error, callers)
		for range callers {
			go func() { results <- fleet.Primary.register(t.Context(), "sender", 0) }()
		}
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := fleet.Primary.register(ctx, "sender", 0); !errors.Is(err, context.Canceled) {
			t.Fatal("cancelled waiter did not exit")
		}
		fleet.Wake(true)
		transport.registerStatus.Store(http.StatusNoContent)
		close(transport.registerGate)
		for range callers {
			if <-results == nil {
				t.Fatal("a rejected request advertised a sender")
			}
		}
		if err := fleet.Primary.register(t.Context(), "sender", 0); err != nil {
			t.Fatal("late failure blocked an updated credential")
		}
		if got := transport.registrations.Load(); got != 2 {
			t.Fatalf("registrations = %d, want one per credential", got)
		}
	})
}

func TestSenderRegistrationStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{registerGate: make(chan struct{})}
		transport.registerStatus.Store(http.StatusNoContent)
		fleet := retryFleet(t, transport, nil)
		peerID := trustedRetryPeer(t, fleet)
		var pushes atomic.Int32
		fleet.cfg.PushProfiles = func() { pushes.Add(1) }
		start := time.Now()
		fleet.Primary.restoreSenders()
		if time.Since(start) != 5*time.Second || transport.registrations.Load() != 1 {
			t.Fatal("startup did not stop waiting after five seconds")
		}
		close(transport.registerGate)
		synctest.Wait()
		if pushes.Load() != 0 {
			t.Fatal("startup alone requested profile publication")
		}
		if _, ok, err := fleet.Profile(peerID, false); err != nil || !ok || transport.registrations.Load() != 1 {
			t.Fatal("live profile did not reuse the late startup registration")
		}
	})
}

func TestProfileRecoveryAfterCredentialRotation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{registerGate: make(chan struct{})}
		transport.registerStatus.Store(http.StatusUnauthorized)
		fleet := retryFleet(t, transport, nil)
		peerID := trustedRetryPeer(t, fleet)
		var pushes, sent atomic.Int32
		fleet.cfg.PushProfiles = func() {
			pushes.Add(1)
			if _, ok, _ := fleet.Profile(peerID, false); ok {
				sent.Add(1)
			}
		}
		fleet.Primary.restoreSenders()
		fleet.Wake(true)
		transport.registerStatus.Store(http.StatusNoContent)
		result := make(chan error, 1)
		go func() {
			_, _, err := fleet.Profile(peerID, false)
			result <- err
		}()
		synctest.Wait()
		close(transport.registerGate)
		if <-result == nil {
			t.Fatal("the stale registration unexpectedly succeeded")
		}
		synctest.Wait()
		if pushes.Load() != 0 || transport.registrations.Load() != 1 {
			t.Fatal("credential rotation triggered an immediate retry")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if pushes.Load() != 1 || sent.Load() != 1 || transport.registrations.Load() != 2 {
			t.Fatalf("pushes=%d profiles=%d registrations=%d", pushes.Load(), sent.Load(), transport.registrations.Load())
		}
	})
}

func TestSenderRegistrationCallerDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{registerGate: make(chan struct{})}
		transport.registerStatus.Store(http.StatusNoContent)
		fleet := retryFleet(t, transport, nil)
		var pushes atomic.Int32
		fleet.cfg.PushProfiles = func() { pushes.Add(1) }
		shortCtx, cancelShort := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancelShort()
		profileCtx, cancelProfile := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancelProfile()
		shortResult := make(chan error, 1)
		profileResult := make(chan error, 1)
		go func() { shortResult <- fleet.Primary.register(shortCtx, "sender", 0) }()
		synctest.Wait()
		go func() { profileResult <- fleet.Primary.register(profileCtx, "sender", 0) }()
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if err := <-shortResult; !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("short wait returned %v", err)
		}
		close(transport.registerGate)
		if err := <-profileResult; err != nil {
			t.Fatalf("profile inherited the shorter caller deadline: %v", err)
		}
		if err := fleet.Primary.register(t.Context(), "sender", 0); err != nil || transport.registrations.Load() != 1 {
			t.Fatal("successful shared registration was not reused")
		}
		synctest.Wait()
		if pushes.Load() != 0 {
			t.Fatal("a remaining caller could already publish the profile")
		}
	})
}

func TestSenderRegistrationLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{registerGate: make(chan struct{})}
		transport.registerStatus.Store(http.StatusNoContent)
		fleet := retryFleet(t, transport, nil)
		result := make(chan error, 1)
		go func() { result <- fleet.Primary.register(t.Context(), "sender", 0) }()
		synctest.Wait()
		fleet.updateLimit(1)
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("old limit returned %v", err)
		}
		go func() { result <- fleet.Primary.register(t.Context(), "sender", 1) }()
		time.Sleep(9 * time.Second)
		synctest.Wait()
		select {
		case err := <-result:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("mailbox timeout returned %v", err)
			}
		default:
			t.Fatal("unbounded registration")
		}
		go func() { result <- fleet.Primary.register(t.Context(), "other", 1) }()
		synctest.Wait()
		fleet.Close()
		if err := <-result; !errors.Is(err, context.Canceled) || transport.registrations.Load() != 3 {
			t.Fatalf("shutdown returned %v after %d registrations", err, transport.registrations.Load())
		}
	})
}

func TestSenderRegistrationRevocationOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{replyAfterCancel: 1500 * time.Millisecond}
		transport.registerStatus.Store(http.StatusNoContent)
		fleet := retryFleet(t, transport, nil)
		peerID := trustedRetryPeer(t, fleet)
		result := make(chan error, 1)
		go func() {
			_, _, err := fleet.Profile(peerID, false)
			result <- err
		}()
		synctest.Wait()
		fleet.cfg.Routes.Revoke(fleet, peerID)
		if _, err := fleet.cfg.Routes.Store.RelayToken(peerID, fleet.Primary.Client.Origin()); !errors.Is(err, store.ErrRelayTokenNotFound) {
			t.Fatal("revoked token remained in local storage")
		}
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("revoked registration returned %v", err)
		}
		if transport.registrations.Load() != 1 || transport.revocations.Load() != 2 || transport.registered.Load() {
			t.Fatal("a late registration survived sender revocation")
		}
	})
}

func TestSenderRegistrationRevocationTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{replyAfterCancel: 2 * CleanupTimeout}
		transport.registerStatus.Store(http.StatusForbidden)
		fleet := retryFleet(t, transport, nil)
		peerID := trustedRetryPeer(t, fleet)
		fleet.Primary.restoreSenders()
		start := time.Now()
		fleet.cfg.Routes.Revoke(fleet, peerID)
		if elapsed := time.Since(start); elapsed != CleanupTimeout || transport.revocations.Load() != 1 {
			t.Fatalf("stalled registration delayed %d revocations by %v", transport.revocations.Load(), elapsed)
		}
	})
}

func TestSenderRegistrationRevocationCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{registerGate: make(chan struct{})}
		fleet := retryFleet(t, transport, nil)
		peerID := trustedRetryPeer(t, fleet)
		fleet.Primary.restoreSenders()
		start := time.Now()
		fleet.cfg.Routes.Revoke(fleet, peerID)
		if elapsed := time.Since(start); elapsed != 0 || transport.revocations.Load() != 1 {
			t.Fatalf("canceled registration triggered %d deletions in %v", transport.revocations.Load(), elapsed)
		}
	})
}

func TestSenderRegistrationRevocationBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{replyAfterCancel: 2 * CleanupTimeout, revokeDelay: 1500 * time.Millisecond}
		transport.registered.Store(true)
		transport.registerStatus.Store(http.StatusForbidden)
		fleet := retryFleet(t, transport, nil)
		peerID := trustedRetryPeer(t, fleet)
		fleet.Primary.restoreSenders()
		start := time.Now()
		fleet.cfg.Routes.Revoke(fleet, peerID)
		if elapsed := time.Since(start); elapsed > CleanupTimeout || transport.registered.Load() {
			t.Fatalf("previously registered sender still active=%t after %v", transport.registered.Load(), elapsed)
		}
		if transport.registrations.Load() != 1 || transport.revocations.Load() != 1 {
			t.Fatalf("got %d registrations and %d deletions", transport.registrations.Load(), transport.revocations.Load())
		}
	})
}

func TestSenderRegistrationRevocationOverlap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{replyAfterCancel: time.Second, revokeDelay: 1500 * time.Millisecond}
		transport.registerStatus.Store(http.StatusNoContent)
		fleet := retryFleet(t, transport, nil)
		peerID := trustedRetryPeer(t, fleet)
		fleet.Primary.restoreSenders()
		start := time.Now()
		done := make(chan time.Duration, 1)
		go func() {
			fleet.cfg.Routes.Revoke(fleet, peerID)
			done <- time.Since(start)
		}()
		time.Sleep(time.Second)
		synctest.Wait()
		if transport.revocations.Load() != 2 {
			t.Fatal("the second deletion did not overlap the first")
		}
		if elapsed := <-done; elapsed > CleanupTimeout {
			t.Fatalf("overlapping deletions took %v", elapsed)
		}
	})
}

func TestSenderRegistrationRevocationStartupSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{registerGate: make(chan struct{})}
		transport.registerStatus.Store(http.StatusNoContent)
		fleet := retryFleet(t, transport, nil)
		trustedRetryPeer(t, fleet)
		trustedRetryPeerWithSeed(t, fleet, 2)
		routes := fleet.cfg.Routes
		tokens, err := routes.Store.RelayTokens()
		if err != nil || len(tokens) != 2 {
			t.Fatal("expected two saved senders")
		}
		go fleet.Primary.restoreSenders()
		synctest.Wait()
		if transport.registrations.Load() != 1 {
			t.Fatal("startup did not stop at the first sender")
		}
		pending := tokens[0]
		if fleet.Primary.registrations[pending.TokenHash] != nil {
			pending = tokens[1]
		}
		routes.Revoke(fleet, pending.DeviceID)
		close(transport.registerGate)
		synctest.Wait()
		if transport.registrations.Load() != 1 || transport.revocations.Load() != 1 {
			t.Fatal("startup restored a sender from a stale token snapshot")
		}
		if _, err := routes.Store.RelayToken(pending.DeviceID, pending.RelayOrigin); !errors.Is(err, store.ErrRelayTokenNotFound) {
			t.Fatal("startup recreated a revoked token")
		}
	})
}

func TestSenderRegistrationRevocationProfile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &retryTransport{registerGate: make(chan struct{})}
		transport.registerStatus.Store(http.StatusNoContent)
		fleet := retryFleet(t, transport, nil)
		peerID := trustedRetryPeer(t, fleet)
		published := make(chan bool, 1)
		go func() {
			_, ok, _ := fleet.Profile(peerID, false)
			published <- ok
		}()
		synctest.Wait()
		if transport.registrations.Load() != 1 {
			t.Fatal("profile registration did not start")
		}
		if _, err := fleet.cfg.Routes.Store.DeleteRelayTokens(peerID); err != nil {
			t.Fatal(err)
		}
		close(transport.registerGate)
		if <-published {
			t.Fatal("profile advertised a token removed before registration completed")
		}
		if _, err := fleet.cfg.Routes.Store.RelayToken(peerID, fleet.Primary.Client.Origin()); !errors.Is(err, store.ErrRelayTokenNotFound) {
			t.Fatal("profile validation recreated a revoked token")
		}
	})
}
