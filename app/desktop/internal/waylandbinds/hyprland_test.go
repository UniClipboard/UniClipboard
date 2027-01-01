package waylandbinds

import (
	"fmt"
	"net"
	"testing"
	"time"
)

func TestHyprlandStackChord(t *testing.T) {
	for _, tc := range []struct {
		acc, key string
		mask     int
	}{
		{"ctrl+alt+shift+v", "CTRL + ALT + SHIFT + V", 13},
		{"escape", "Escape", 0},
		{"shift+left", "SHIFT + Left", 1},
		{"super+f12", "SUPER + F12", 64},
		{"ctrl+,", "CTRL + comma", 4},
	} {
		chord, mask, err := hyprChord(tc.acc)
		if err != nil || mask != tc.mask || chord != tc.key {
			t.Errorf("%q: got %q mask %d err %v", tc.acc, chord, mask, err)
		}
	}
	for _, bad := range []string{"", "ctrl+v ctrl+c", "v);os.exit()", "ctrl+unknown"} {
		if _, _, err := hyprChord(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestHyprlandStackEvents(t *testing.T) {
	for _, retired := range []bool{false, true} {
		t.Run(fmt.Sprint("retired=", retired), func(t *testing.T) {
			in, out := net.Pipe()
			defer func() { _ = in.Close() }()
			defer func() { _ = out.Close() }()
			queue := make(chan func(), 4)
			hits, resets := 0, 0
			h := &HyprlandStack{post: func(f func()) { queue <- f }, events: in, reset: func() { resets++ }, keys: map[string]hyprKey{
				"ctrl+v": {id: "unic_stack_current", fire: func() { hits++ }},
			}}
			go h.listen(in)
			if _, err := fmt.Fprint(out, "custom>>unic_stack_old\ncustom>>unic_stack_current\nconfigreloaded>>\n"); err != nil {
				t.Fatal(err)
			}
			if retired {
				h.events = nil
			}
			for range 3 {
				select {
				case f := <-queue:
					f()
				case <-time.After(time.Second):
					t.Fatal("missing event")
				}
			}
			want := 1
			if retired {
				want = 0
			}
			if hits != want || resets != want {
				t.Fatalf("hits=%d resets=%d want %d", hits, resets, want)
			}
		})
	}
}

func TestHyprlandStackRefusesOccupiedKey(t *testing.T) {
	in, out := net.Pipe()
	defer func() { _ = in.Close() }()
	defer func() { _ = out.Close() }()
	h := &HyprlandStack{events: in, occupied: []hyprBind{{Key: "v", Modmask: 13}}}
	if err := h.Register("ctrl+alt+shift+v", func() {}); err == nil {
		t.Fatal("claimed user binding")
	}
}

func TestHyprlandStackMissingInstance(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	for _, sig := range []string{"", ".", "../other"} {
		t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", sig)
		if NewHyprlandStack(nil, nil) != nil {
			t.Errorf("accepted %q", sig)
		}
	}
}
