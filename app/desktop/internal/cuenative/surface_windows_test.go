package cuenative

import (
	"runtime"
	"slices"
	"testing"

	cueapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cue"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
)

func TestWindowsCueActionClicks(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var calls []string
	w := Open(cueapp.Input{
		Hover:    func(bool) {},
		Activate: func(id, key string) { calls = append(calls, id+"/"+key) },
	}).(*surface)
	defer w.Close()
	if !w.create() {
		t.Fatal("create Cue window")
	}
	// Keep the popup hidden at (0,0) so screen and client coordinates match.
	ok, _, err := user32.NewProc("SetWindowPos").Call(w.hwnd, 0, 0, 0, 360, height, 0x14)
	if ok == 0 {
		t.Fatal(err)
	}
	w.scale = 1
	w.size = point{360, height}
	if !w.allocate() {
		t.Fatal("allocate Cue bitmap")
	}
	w.state = cuemodel.PillState{MorphT: 1, Slot: &cuemodel.Slot{
		CueID: "received",
		Actions: []cuemodel.Action{
			{Key: "host.open/file", Title: "Open file"},
			{Key: "host.open/reveal", Title: "Show in folder"},
		},
	}}
	send := user32.NewProc("SendMessageW")
	for _, dark := range []bool{false, true} {
		w.layout(360, dark)
		calls = nil
		for i, action := range w.state.Slot.Actions {
			c := w.controls[i]
			pos := uintptr(c.x+c.w/2) | (height/2)<<16
			hit, _, _ := send.Call(w.hwnd, 0x84, 0, pos) // WM_NCHITTEST
			if hit != 1 {
				t.Fatalf("%s hit = %d, want HTCLIENT", action.Key, int32(hit))
			}
			_, _, _ = send.Call(w.hwnd, 0x200, 0, pos)
			hover := slices.Clone(w.frame.data)
			_, _, _ = send.Call(w.hwnd, 0x201, 1, pos)
			if slices.Equal(hover, w.frame.data) {
				t.Fatalf("%s missing press feedback (dark=%t)", action.Key, dark)
			}
			for k, pixel := range w.frame.data {
				x := float64(k % int(w.size.x))
				if pixel != hover[k] && (x < c.x || x >= c.x+c.w) {
					t.Fatalf("%s press changed pixels outside button", action.Key)
				}
			}
			_, _, _ = send.Call(w.hwnd, 0x202, 0, pos)
			if !slices.Equal(hover, w.frame.data) {
				t.Fatalf("%s release did not restore hover", action.Key)
			}
			if len(calls) != i+1 || calls[i] != "received/"+action.Key {
				t.Fatalf("after clicking %s got %v", action.Key, calls)
			}
		}
	}
}
