package quickpanel

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsPanelHoldChord(t *testing.T) {
	for _, tc := range []struct {
		key   string
		held  []uintptr
		other uintptr
	}{
		{"alt", []uintptr{windows.VK_MENU, windows.VK_LMENU, windows.VK_RMENU}, windows.VK_TAB},
		{"ctrl", []uintptr{windows.VK_CONTROL, windows.VK_RCONTROL, windows.VK_LCONTROL}, 'C'},
		{"shift", []uintptr{windows.VK_SHIFT, windows.VK_LSHIFT, windows.VK_RSHIFT}, windows.VK_CONTROL},
		{"super", []uintptr{windows.VK_LWIN, windows.VK_RWIN}, 'D'},
		{"f8", []uintptr{windows.VK_F8}, windows.VK_MENU},
		{"a", []uintptr{'A'}, 'B'},
	} {
		t.Run(tc.key, func(t *testing.T) {
			var keys [256]bool
			keys[windows.VK_LBUTTON], keys[0xff] = true, true
			for _, vk := range tc.held {
				keys[vk] = true
			}
			reads := 0
			chord := windowsHoldChord(tc.key, func(vk uintptr) bool {
				reads++
				return keys[vk]
			}, func() uint64 { return 0 })
			if chord(false) || reads != 0 {
				t.Fatal("idle reader scanned other keys")
			}
			if chord(true) {
				t.Fatal("single hold mistaken for a combination")
			}
			keys[tc.other] = true
			if !chord(true) {
				t.Fatal("combination missed")
			}
		})
	}
}

func TestWindowsPanelHoldConsumedWinV(t *testing.T) {
	var presses uint64
	chord := windowsHoldChord("super", func(uintptr) bool { return false }, func() uint64 { return presses })
	presses++
	if !chord(true) {
		t.Fatal("consumed Win+V did not cancel the Win hold")
	}
	presses++
	if chord(false) || chord(true) {
		t.Fatal("previous Win+V cancelled a fresh hold")
	}
}

func BenchmarkWindowsPanelHoldChord(b *testing.B) {
	chord := (&windowsPlatform{}).PanelHoldChord("ctrl")
	b.ReportAllocs()
	for b.Loop() {
		chord(true)
	}
}
