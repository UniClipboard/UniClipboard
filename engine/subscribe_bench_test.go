package engine

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

func BenchmarkSubscribeDevices(b *testing.B) {
	for _, n := range []int{0, 1, 10, 100} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			e, err := New(bg, Options{DataDir: b.TempDir()})
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = e.Close(bg) }()
			for i := range n {
				id := fmt.Sprintf("d%03d", i)
				key := sha256.Sum256([]byte(id))
				if _, err := e.st.AddDevice(id, key[:], "fixture"); err != nil {
					b.Fatal(err)
				}
				for j := range i % 3 {
					bid := fmt.Sprintf("b%d", j)
					if _, err := e.st.AddBinding(id+bid, id, bid, []byte("fixture")); err != nil {
						b.Fatal(err)
					}
				}
			}
			sub, err := e.SubscribeEvents(bg)
			if err != nil {
				b.Fatal(err)
			}
			ds := sub.Snapshot().Devices
			_ = sub.Close()
			if len(ds) != n {
				b.Fatal(len(ds))
			}
			for i, d := range ds {
				if d.ID != fmt.Sprintf("d%03d", i) || len(d.Bindings) != i%3 {
					b.Fatal(i)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				s, err := e.SubscribeEvents(bg)
				if err != nil {
					b.Fatal(err)
				}
				_ = s.Close()
			}
		})
	}
}
