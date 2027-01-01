package helper

import (
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uniclipboard/unic/internal/preferences"
)

// Synthetic pointer traces exercise the registered Helper callback, not physical ergonomics.
func TestDropTraceMatrix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := &fakeDrag{left: true}
		g := globalShortcuts{ctx: t.Context(), holdSource: keys}
		opens := 0
		g.bindDrop(preferences.DesktopDrop{ShakeStrength: "medium", Enabled: true, Key: "alt", HoldMS: 500}, false, func() { opens++ })
		defer g.drop.stop()
		for _, kind := range []string{"straight", "micro", "return", "circle", "shake"} {
			n, hits := 0, 0
			for i := range 24 {
				angle := float64(i) * math.Pi / 12
				for _, step := range []int{8, 16, 20, 32} {
					for _, span := range []int{36, 48, 72, 120} {
						for _, leg := range []int{96, 128, 160} {
							n++
							before := opens
							for ms := 0; ms <= leg*4; ms += step {
								u := float64(ms) / float64(leg)
								swing := (1 - math.Cos(math.Pi*u)) / 2
								x, y := float64(span)*swing, 2*math.Sin(5*u)
								switch kind {
								case "straight":
									x = 400 * u
								case "micro":
									x = 17 * swing
								case "return":
									x = float64(span) * (2 - math.Abs(u-2))
								case "circle":
									x = float64(span) * math.Cos(u*math.Pi)
									y = float64(span) * math.Sin(u*math.Pi)
								}
								keys.motion(int(math.Round(x*math.Cos(angle)-y*math.Sin(angle))), int(math.Round(x*math.Sin(angle)+y*math.Cos(angle))), true)
								time.Sleep(time.Duration(step) * time.Millisecond)
							}
							keys.motion(0, 0, false)
							if opens-before > 1 {
								t.Fatal("duplicate")
							}
							hits += opens - before
						}
					}
				}
			}
			t.Logf("%s: %d/%d", kind, hits, n)
			if kind == "shake" && hits < n*98/100 || kind != "shake" && hits != 0 {
				t.Errorf("unexpected %s rate", kind)
			}
		}
	})
}
