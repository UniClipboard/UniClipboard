package submission

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Measure only validation under the publication lock. Use real trusted rows,
// one authorized binding per device and no active links. Reject a sample on
// setup failure, a missing target, a validation error or a failed close.
func BenchmarkValidateTargets(b *testing.B) {
	for _, count := range []int{1, 10, 100} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			st, err := store.Open(filepath.Join(b.TempDir(), "unic.db"))
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() {
				if err := st.Close(); err != nil {
					b.Error(err)
				}
			})
			ident, err := identity.FromSeed(make([]byte, 32))
			if err != nil {
				b.Fatal(err)
			}
			rt := lifecycle.New()
			dev := devices.NewService(st, ident, "bench", func() uint32 { return 1 }, nil, rt.Mutex(), devices.Hooks{
				PeerLinks:       func() map[api.PluginID]map[string]rpc.PeerLinkStatus { return nil },
				PeerConnected:   func(string, string) bool { return false },
				RelayRouteReady: func(string) bool { return false },
			})
			s := Service{dev: dev, rt: rt, deliv: &delivery.Service{}}
			req := SubmitRequest{DeviceIDs: make([]api.DeviceID, count)}
			for i := range count {
				id := fmt.Sprintf("d%03d", i)
				key := sha256.Sum256([]byte(id))
				d, err := st.AddDevice(id, key[:], "fixture")
				if err != nil {
					b.Fatal(err)
				}
				binding, err := st.AddBinding("b"+id, id, "fixture", key[:])
				if err != nil {
					b.Fatal(err)
				}
				if err := st.ApproveDevice(id, d.Revision, map[string]int64{binding.ID: binding.Revision}); err != nil {
					b.Fatal(err)
				}
				req.DeviceIDs[i] = api.DeviceID(id)
			}
			b.ReportAllocs()
			for b.Loop() {
				rt.Lock()
				failure := s.validateTargetsLocked(req)
				rt.Unlock()
				if failure != nil {
					b.Fatal(failure)
				}
			}
		})
	}
}
