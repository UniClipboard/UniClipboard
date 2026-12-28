package desktopui

import (
	"math"
	"strconv"
	"testing"
)

func TestDeviceMapLayout(t *testing.T) {
	// Exercise every prototype count, then larger real-world lists and a
	// multi-row candidate band. Include extreme window shapes and first frame.
	for _, size := range [][2]float32{{0, 0}, {540, 380}, {656, 820}, {932, 708}, {1360, 580}, {1550, 1000}} {
		for peerCount := 0; peerCount <= 30; peerCount++ {
			for channels := 0; channels <= 10; channels++ {
				for _, candidates := range []int{0, 8} {
					checkMapLayout(t, size, peerCount, channels, candidates)
				}
			}
		}
		checkMapLayout(t, size, 65, 33, 64)
		checkMapLayout(t, size, 125, 0, 110)
		checkMapLayout(t, size, 0, 91, 83)
	}
}

func checkMapLayout(t *testing.T, size [2]float32, peers, channels, candidates int) {
	t.Helper()
	l := layoutDeviceMap(size[0], size[1], peers, channels, candidates)
	fail := func(label string, details ...any) {
		t.Helper()
		t.Fatalf("%s viewport=%v peers=%d channels=%d candidates=%d, %v", label, size, peers, channels, candidates, details)
	}
	if !(l.Scale > 0 && l.Scale <= 1) || math.Abs(float64(l.Width*l.Scale-max(1, size[0]))) > .01 || math.Abs(float64(l.Height*l.Scale-max(1, size[1]))) > .01 {
		fail("fit", l.Width, l.Height, l.Scale)
	}
	center := l.Home.center()
	if math.Abs(float64(center.X-l.Width/2)) > .001 || math.Abs(float64(center.Y-l.Height/2)) > .001 {
		fail("local off center", center)
	}
	if len(l.Peers) != peers || len(l.Channels) != channels || len(l.PeerGears) != peers || len(l.ChannelGears) != channels || len(l.Candidates) != candidates {
		fail("wrong card or gear count")
	}
	cards := append([]mapRect{l.Home}, l.Peers...)
	cards = append(cards, l.Channels...)
	cards = append(cards, l.Candidates...)
	for i, r := range cards {
		if !(r.X >= 0 && r.Y >= 0 && r.W > 0 && r.H > 0 && r.X+r.W <= l.Width && r.Y+r.H <= l.Height) {
			fail("card outside", i, r)
		}
		for j, s := range cards[:i] {
			if mapBoxesTouch(r, s) {
				fail("overlap", i, r, j, s)
			}
		}
	}
	dist := func(p, q mapPoint) float64 { return math.Hypot(float64(q.X-p.X), float64(q.Y-p.Y)) }
	check := func(i int, p mapPoint, offset float32) {
		a, b := mapRay(l.Home, cards[i], offset)
		if dist(a, p)+dist(p, b) > dist(a, b)+.01 || dist(a, p) < 16 || dist(b, p) < 16 {
			fail("gear off ray", i, offset, a, b, p)
		}
		for j, r := range cards {
			if mapBoxesTouch(mapCard(p.X, p.Y, 30, 30), r) {
				fail("gear touches card", i, offset, p, j, r)
			}
			if segmentTouchesMapBox(a, b, r) {
				fail("blocked ray", i, offset, a, b, j, r)
			}
		}
		for k, other := range l.ChannelGears {
			if k+1+peers != i && dist(p, other) < 30 {
				fail("channel gear overlap", i, offset, p, k, other)
			}
		}
	}
	for i, pair := range l.PeerGears {
		if dist(pair[0], pair[1]) < 32 {
			fail("direction gear overlap", i, pair)
		}
		for dir, p := range pair {
			check(i+1, p, l.peerOffset(dir == 0))
			if !l.Dense {
				for j, other := range l.PeerGears[:i] {
					if dist(p, other[0]) < 30 || dist(p, other[1]) < 30 {
						fail("peer gear overlap", i, p, j, other)
					}
				}
			}
		}
		a, b := mapRay(l.Home, l.Peers[i], 0)
		for j, box := range cards {
			if segmentTouchesMapBox(a, b, box) {
				fail("blocked summary", i, a, b, j, box)
			}
		}
	}
	for i, p := range l.ChannelGears {
		check(1+peers+i, p, 0)
	}
}

func mapBoxesTouch(a, b mapRect) bool {
	return a.X < b.X+b.W && a.Y < b.Y+b.H && a.X+a.W > b.X && a.Y+a.H > b.Y
}

// Intersect the segment's horizontal and vertical parameter intervals.
func segmentTouchesMapBox(a, b mapPoint, r mapRect) bool {
	lo, hi := float32(0), float32(1)
	clip := func(p, q, minV, maxV float32) bool {
		if p == q {
			return p >= minV && p <= maxV
		}
		t, u := (minV-p)/(q-p), (maxV-p)/(q-p)
		lo = max(lo, min(t, u))
		hi = min(hi, max(t, u))
		return hi >= lo
	}
	return clip(a.X, b.X, r.X, r.X+r.W) && clip(a.Y, b.Y, r.Y, r.Y+r.H)
}

func BenchmarkDeviceMapLayout(b *testing.B) {
	for _, n := range []int{10, 20, 40, 100} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				layoutDeviceMap(932, 708, n, n/5, 8)
			}
		})
	}
}
