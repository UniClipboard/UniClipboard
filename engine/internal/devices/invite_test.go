package devices

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
)

func TestInviteRetry(t *testing.T) {
	for _, mode := range []string{"exhaust", "stream", "reply", "session", "network"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan struct{})
				var n atomic.Int32
				go retryInvite(ctx, done, 0, func() inviteResult {
					count := n.Add(1)
					if mode == "stream" {
						return retryStream
					}
					if mode == "reply" && count == 2 {
						return inviteFinished
					}
					return retryProbe
				})
				initial := int32(2)
				if mode == "stream" {
					initial = 1
				}
				synctest.Wait()
				if n.Load() != initial {
					t.Fatal("wrong initial budget")
				}
				time.Sleep(15*time.Second - time.Nanosecond)
				synctest.Wait()
				if n.Load() != initial {
					t.Fatal("early wakeup")
				}
				if mode == "session" {
					close(done)
				}
				if mode == "network" {
					cancel()
				}
				time.Sleep(time.Hour)
				synctest.Wait()
				want := 2
				if mode == "exhaust" {
					want = 4
				}
				if n := int(n.Load()); n != want {
					t.Fatalf("attempts %d want %d", n, want)
				}
			})
		})
	}
}

// Cut an authenticated stream at a particular write without any hooks in
// the protocol or the storage transaction.
type cutStream struct {
	net.Conn
	cut  string
	drop bool
}

func (c *cutStream) RemoteAddr() net.Addr { return &net.TCPAddr{Port: 1234} }
func (c *cutStream) Write(b []byte) (int, error) {
	if c.cut != "" && bytes.Contains(b, []byte(`"t":"`+c.cut+`"`)) {
		c.cut = ""
		if c.drop {
			return len(b), nil
		}
		_ = c.Close()
		return 0, io.ErrClosedPipe
	}
	return c.Conn.Write(b)
}
func TestInviteWriteBoundary(t *testing.T) {
	for _, cut := range []string{"echo", "final", "proof", "confirm", "done", "port"} {
		t.Run(cut, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var sides [2]*Service
			var changed [2]chan struct{}
			for i := range sides {
				// Let the loader create a private profile regardless of the test process's umask.
				dir := filepath.Join(t.TempDir(), "profile")
				local, _, err := identity.LoadOrCreate(dir)
				if err != nil {
					t.Fatal(err)
				}
				st, err := store.Open(filepath.Join(dir, "db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = st.Close() })
				changed[i] = make(chan struct{}, 1)
				sides[i] = &Service{ident: local, st: st, hooks: Hooks{SyncPeerStates: func() {}, OnDeviceChanged: func(string) {
					select {
					case changed[i] <- struct{}{}:
					default:
					}
				}}}
			}
			if sides[0].ident.DeviceID() > sides[1].ident.DeviceID() {
				sides[0], sides[1] = sides[1], sides[0]
				// Both review callbacks arrive before either vote below.
			}
			a, b := net.Pipe()
			conns := []net.Conn{a, b}
			results := make(chan error, 2)
			for i, s := range sides {
				other := sides[1-i].ident
				id := other.DeviceID()
				d, err := s.st.AddDevice(id, other.Public(), "trusted")
				if err != nil {
					t.Fatal(err)
				}
				src, err := s.st.AddBinding("source", id, string(api.BackendTailcat), []byte("test"))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.st.ApproveDevice(id, d.Revision, map[string]int64{src.ID: src.Revision}); err != nil {
					t.Fatal(err)
				}
				c := &landirect.PeerConn{Expires: time.Now().Add(time.Minute), Conn: &cutStream{Conn: conns[i], cut: cut}, Key: other.Public(), Transcript: [32]byte{1}, LocalListener: 1234}
				if i == 1 && cut == "port" {
					c.LocalListener++
				}
				go func() {
					_, err := s.automaticLAN(ctx, c, i == 0, i == 0, "proposal", "", false, inviteRound{})
					_ = c.Close()
					results <- err
				}()
			}
			for i := range sides {
				select {
				case <-ctx.Done():
					t.Fatal("no review")
				case <-changed[i]:
				}
			}
			for i, s := range sides {
				peer := sides[1-i].ident.DeviceID()
				s.lanMu.Lock()
				r := s.lanPending[peer]
				if r == nil {
					s.lanMu.Unlock()
					t.Fatal("no pending review")
				}
				req := api.LANDecision{Action: "allow", RequestID: r.id, Approval: api.ApproveDeviceRequest{ID: peer, ExpectedRevision: r.device.Revision, Bindings: []api.BindingRequest{{ID: r.binding.ID, ExpectedRevision: r.binding.Revision}}}}
				s.lanMu.Unlock()
				if err := s.DecideLAN(req); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				select {
				case <-ctx.Done():
					t.Fatal("failed to stop")
				case err := <-results:
					if err == nil {
						t.Fatal("ready across lost frame")
					}
				}
			}
			for i, s := range sides {
				want := 0
				if cut == "confirm" || cut == "done" || i == 1 && (cut == "proof" || cut == "port") {
					want = 1
				}
				if len(s.RecognitionAccess().Recognize) != want {
					t.Fatalf("wrong admission at %d", i)
				}
				p, _ := s.st.AutoLANState(sides[1-i].ident.DeviceID())
				if i == 0 && (p == "recover") != (cut == "proof" || cut == "final" || cut == "port") {
					t.Fatal("unexpected seal")
				}
			}
		})
	}
}

func TestInviteLostRequest(t *testing.T) {
	for _, kind := range []string{"resume", "confirm"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := net.Pipe()
				defer func() { _ = a.Close() }()
				defer func() { _ = b.Close() }()
				left := inviteStream{PeerConn: &landirect.PeerConn{Conn: &cutStream{Conn: a, cut: kind, drop: true}}, id: "current", review: "original"}
				right := inviteStream{PeerConn: &landirect.PeerConn{Conn: b}, id: "current", review: "original"}
				done := make(chan error, 1)
				proof := []byte("proof")
				go func() {
					prefix, err := right.respond(proof, func() bool { return true })
					if err == nil && !bytes.Equal(prefix, []byte{4, 2}) {
						err = io.ErrUnexpectedEOF
					}
					done <- err
				}()
				if err := left.request("resume", "proof", proof); err != nil {
					t.Fatal(err)
				}
				if err := left.request("confirm", "done", nil); err != nil {
					t.Fatal(err)
				}
				if _, err := a.Write([]byte{4, 2}); err != nil {
					t.Fatal(err)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestInviteProofVector(t *testing.T) {
	key := [32]byte(bytes.Repeat([]byte{1}, 32))
	transcript := [32]byte(bytes.Repeat([]byte{2}, 32))
	const review = "AAAAAAAAAAAAAAAAAAAAAA=="
	proof := inviteProof(key, transcript, 1234, review)
	if base64.StdEncoding.EncodeToString(proof) != "pbYOdyWo5VIihjBXPG138WB1Nnqdv8OSMAFZJIZ8lc4=" {
		t.Fatal("proof encoding changed")
	}
	for _, wrong := range [][]byte{inviteProof(key, transcript, 1235, review), inviteProof(key, key, 1234, review), inviteProof(transcript, transcript, 1234, review), inviteProof(key, transcript, 1234, "other")} {
		if bytes.Equal(proof, wrong) {
			t.Fatal("proof context not bound")
		}
	}
}
