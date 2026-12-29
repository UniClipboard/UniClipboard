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
				flags:   func(int32) uint64 { return tc.flags },
				keyDown: func(_ int32, k uint16) bool { return down[k] },
			}
			if got := p.PanelHoldChord(tc.key)(true); got != tc.want {
				t.Fatalf("chord = %t, want %t", got, tc.want)
			}
		})
	}
}
