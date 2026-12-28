package desktopui

import (
	"image"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func mapPulseTester(dense bool, focus string) *ui.Tester {
	send := mapLink{a: mapPoint{20, 20}, b: mapPoint{220, 20}, id: "peer", color: s.RGB(20, 80, 240), gear: true, on: true, forward: true, send: true}
	receive := send
	receive.a, receive.b, receive.send = mapPoint{220, 40}, mapPoint{20, 40}, false
	paused, channel, summary, other := send, send, send, send
	paused.a.Y, paused.b.Y, paused.on = 60, 60, false
	channel.a.Y, channel.b.Y, channel.channel = 80, 80, true
	summary.a.Y, summary.b.Y, summary.gear = 100, 100, false
	other.a.Y, other.b.Y, other.id = 120, 120, "other"
	f := &mapScene{scale: 1, layout: deviceMapLayout{Dense: dense}, links: []mapLink{send, receive, paused, channel, summary, other}}
	return ui.NewTester(func() {
		ui.Box().Style(s.Width(240), s.Height(140), s.Background(s.RGB(255, 255, 255))).Children(func() {
			clock := mapPulseClock{start: ui.Current().Now()}
			clock.render(f, focus)
		})
	}, 240, 140)
}

// Find the leading blue edge in an otherwise empty test lane.
func pulseRightEdge(img *image.RGBA, y int) int {
	for x := img.Rect.Max.X - 1; x >= 0; x-- {
		c := img.RGBAAt(x, y)
		if int(c.B) > int(c.R)+50 {
			return x
		}
	}
	return -1
}

func TestDeviceMapPulseDirection(t *testing.T) {
	tt := mapPulseTester(false, "")
	defer tt.Close()
	tt.Advance(550 * time.Millisecond)
	first, before := tt.Image(), tt.Stats()
	tt.Advance(510 * time.Millisecond)
	last, after := tt.Image(), tt.Stats()
	sendA, sendB := pulseRightEdge(first, 20), pulseRightEdge(last, 20)
	recvA, recvB := pulseRightEdge(first, 40), pulseRightEdge(last, 40)
	if sendA < 0 || sendB <= sendA || recvB < 0 || recvA <= recvB {
		t.Fatalf("pulse positions send=%d→%d receive=%d→%d", sendA, sendB, recvA, recvB)
	}
	for _, y := range []int{60, 80, 100} {
		if pulseRightEdge(first, y) >= 0 {
			t.Errorf("static lane at y=%d animated", y)
		}
	}
	if after.Frames <= before.Frames+1 || after.Made != before.Made || after.Measured != before.Measured || after.Arranged != before.Arranged {
		t.Fatalf("expected paint-only frames, before=%+v after=%+v", before, after)
	}
	tt.Advance(mapPulsePeriod)
	assertMapPulseIdle(t, tt)
}

func assertMapPulseIdle(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Advance(100 * time.Millisecond)
	before := tt.Stats()
	tt.Advance(500 * time.Millisecond)
	if delta := tt.Stats().Frames - before.Frames; delta > 1 {
		t.Errorf("idle pulse scheduled %d extra frames", delta-1)
	}
	if pulseRightEdge(tt.Image(), 20) >= 0 {
		t.Error("pulse remained visible")
	}
}

func TestDeviceMapPulseFocus(t *testing.T) {
	idle := mapPulseTester(true, "")
	defer idle.Close()
	assertMapPulseIdle(t, idle)

	tt := mapPulseTester(true, "peer")
	defer tt.Close()
	tt.Advance(mapPulsePeriod + 560*time.Millisecond)
	img := tt.Image()
	if pulseRightEdge(img, 20) < 0 || pulseRightEdge(img, 40) < 0 || pulseRightEdge(img, 120) >= 0 {
		t.Fatal("only the focused peer's two directions should repeat")
	}
	tt.Advance(mapPulsePeriod)
	assertMapPulseIdle(t, tt)
}

func TestDeviceMapPulseWindowState(t *testing.T) {
	tt := mapPulseTester(false, "peer")
	defer tt.Close()
	tt.Advance(180 * time.Millisecond)
	tt.SetWindowActive(false)
	assertMapPulseIdle(t, tt)
	tt.SetWindowActive(true)
	tt.SetWindowHidden(true)
	assertMapPulseIdle(t, tt)
	tt.SetWindowHidden(false)
	tt.SetReduceMotion(true)
	assertMapPulseIdle(t, tt)
	tt.SetReduceMotion(false)
	tt.Advance(560 * time.Millisecond)
	if pulseRightEdge(tt.Image(), 20) < 0 {
		t.Fatal("focused pulse did not resume")
	}
}

func BenchmarkDeviceMapPulse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		tt := mapPulseTester(true, "peer")
		tt.Advance(2 * mapPulsePeriod)
		tt.Close()
	}
}
