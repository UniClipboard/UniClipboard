package quickpanel

import "testing"

func TestMacPanelHoldChord(t *testing.T) {
	const command = 1 << 20
	for _, tc := range []struct {
		name, key string
		flags     uint64
		keys      []uint16
		want      bool
	}{
		{"both Command keys", "super", command, []uint16{54, 55}, false},
		{"Command Tab", "super", command, []uint16{55, 48}, true},
		{"Command A", "super", command, []uint16{55, 0}, true},
		{"Command Shift", "super", command | 1<<17, nil, true},
		{"F8 alone", "f8", 1 << 23, []uint16{100}, false},
		{"Command F8", "f8", command, []uint16{100}, true},
		{"A and Tab", "a", 0, []uint16{0, 48}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var down [128]bool
			for _, code := range tc.keys {
				down[code] = true
			}
			p := macPlatform{
				secure:     func() bool { return false },
				eventCount: func(int32, uint32) uint32 { return 0 },
				eventAge:   func(int32, uint32) float64 { return 0 },
				flags:      func(int32) uint64 { return tc.flags },
				keyDown:    func(_ int32, k uint16) bool { return down[k] },
			}
			if got := p.PanelHoldChord(tc.key)(true); got != tc.want {
				t.Fatalf("chord = %t, want %t", got, tc.want)
			}
		})
	}
}

// The session and HID tables on an idle Mac both reported virtual key 0
// continuously, including across a full Command press with no key-down event.
func TestMacPanelHoldStaleKey(t *testing.T) {
	var keys [128]bool
	keys[0] = true
	var flags uint64
	var presses uint32
	var lastDown bool
	p := macPlatform{
		secure: func() bool { return false },
		eventCount: func(source int32, kind uint32) uint32 {
			if source != 0 || kind != cgEventKeyDown {
				t.Fatalf("unexpected event counter %d/%d", source, kind)
			}
			return presses
		},
		eventAge: func(_ int32, kind uint32) float64 {
			if (kind == cgEventKeyDown) == lastDown {
				return 1
			}
			return 2
		},
		flags:   func(int32) uint64 { return flags },
		keyDown: func(_ int32, k uint16) bool { return keys[k] },
	}
	chord := p.PanelHoldChord("super")
	chord(false)
	flags = macFlagCommand
	for tick := 0; tick <= 25; tick++ {
		if chord(true) {
			t.Fatalf("idle key state cancelled Command at tick %d", tick)
		}
	}
	// A real key-down can leave exactly the same key bitmap. Also covers
	// a chord that ended between samples and a press at the deadline.
	presses++
	if !chord(true) {
		t.Fatal("new key-down did not cancel Command with a stale bitmap")
	}
	flags = 0
	chord(false)
	flags = macFlagCommand
	if chord(true) {
		t.Fatal("previous key-down cancelled a fresh Command")
	}
	flags = 0
	presses++
	lastDown = true
	chord(false)
	flags = macFlagCommand
	if !chord(true) {
		t.Fatal("live key pressed before Command matched the stale bit")
	}
	flags = 0
	lastDown = false
	keys[0] = false
	chord(false)
	keys[0] = true
	chord(false)
	flags = macFlagCommand
	if !chord(true) {
		t.Fatal("A pressed before Command was ignored after its first release")
	}
}

func TestMacPanelHoldBetweenSamples(t *testing.T) {
	var count uint32
	var reads int
	p := macPlatform{
		secure:     func() bool { return false },
		flags:      func(int32) uint64 { return 0 },
		keyDown:    func(int32, uint16) bool { reads++; return false },
		eventCount: func(int32, uint32) uint32 { return count },
		eventAge:   func(int32, uint32) float64 { return 0 },
	}
	chord := p.PanelHoldChord("super")
	reads = 0
	count++
	if chord(false) || reads != 0 {
		t.Fatal("idle reader scanned other keys")
	}
	count++
	if !chord(true) {
		t.Fatal("missed a key pressed and released before the first hold sample")
	}
	chord(false)
	if chord(true) {
		t.Fatal("previous command cancelled a new hold")
	}
	count++
	if !chord(true) {
		t.Fatal("missed a key pressed and released between hold samples")
	}
	ordinary := p.PanelHoldChord("f8")
	count++
	if ordinary(true) {
		t.Fatal("ordinary hold cancelled itself")
	}
}

func BenchmarkMacPanelHoldChord(b *testing.B) {
	p := NewNative().(*macPlatform)
	for _, down := range []bool{false, true} {
		name := "idle"
		if down {
			name = "held"
		}
		b.Run(name, func(b *testing.B) {
			chord := p.PanelHoldChord("super")
			b.ReportAllocs()
			for b.Loop() {
				chord(down)
			}
		})
	}
}
