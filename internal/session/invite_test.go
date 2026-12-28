package session

import (
	"net"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/wire"
)

func TestInviteNegotiation(t *testing.T) {
	for _, mode := range []string{"old-old", "old-new", "new-old", "new-new"} {
		t.Run(mode, func(t *testing.T) {
			left, _ := newRunningBackend(t, &probeTransport{}, time.Second)
			right, _ := newRunningBackend(t, &probeTransport{}, time.Second)
			handler := func(wire.InviteLink) {}
			if mode[:3] == "new" {
				left.SetInviteHandler(handler)
			}
			if mode[4:] == "new" {
				right.SetInviteHandler(handler)
			}
			a, b := net.Pipe()
			defer func() { _ = a.Close() }()
			defer func() { _ = b.Close() }()
			type result struct {
				h   *hsResult
				err error
			}
			ch := make(chan result, 2)
			run := func(backend *Backend, c net.Conn, out bool) {
				h, err := backend.handshake(t.Context(), backend.running(), c, out, "addr-1", "", nil)
				ch <- result{h, err}
			}
			go run(left, a, true)
			go run(right, b, false)
			for range 2 {
				res := <-ch
				if res.err != nil {
					t.Fatal(res.err)
				}
				if res.h.sess == nil || (res.h.sess.invite != nil) != (mode == "new-new") {
					t.Fatal("incorrect negotiation")
				}
				if res.h.sess.reapproval != (mode == "new-new") {
					t.Fatal("retry negotiation")
				}
				if res.h.sess.restore != (mode == "new-new") {
					t.Fatal("restore negotiation")
				}
				if res.h.sess.sendInvite(wire.Invite{Op: "hint"}) {
					t.Fatal("unpublished session sent frame")
				}
			}
		})
	}
}
