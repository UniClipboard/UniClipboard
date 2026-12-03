package cue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"math"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

// Signal is a private IPC request to refresh or clear the Cue window.
type Signal struct {
	Context context.Context
	CueID   string
	Clear   bool
	Shown   chan<- string
}

// RunWindow displays the current Cue without activating it. Visibility is
// reported after the native window is shown and the capsule has a layout.
func RunWindow(ctx context.Context, client *api.Client, cfg config.Desktop, initial api.CueSlot, signals <-chan Signal, onVisibility func(string)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	duration := time.Duration(cfg.Cue.DurationOrDefault()) * time.Millisecond
	expiredSlot := make(chan string, 1)
	ctrl := NewController(duration, cfg.Cue.Shortcut, func(cueID string) {
		go func() {
			kctx, kcancel := context.WithTimeout(ctx, 2*time.Second)
			defer kcancel()
			state, err := client.KeepAliveCue(kctx, cueID)
			if err == nil && state.Slot == nil {
				select {
				case expiredSlot <- cueID:
				case <-ctx.Done():
				}
			}
		}()
	})
	ctrl.Update(initial, time.Now())

	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
	if cfg.ColorMode != "" && cfg.ColorMode != "system" {
		mygo.Theme.SetSource(mygo.ThemeSource(cfg.ColorMode))
	}

	// The main thread owns the native window, the active generation, and the
	// pending display. The ticker reads animating without entering the UI loop.
	var win *mygo.Window
	var animating atomic.Bool
	var acting bool
	var nextSlot *api.CueSlot
	var refreshReply chan<- string
	var lastBounds ui.Rect
	currentID, visibleID := initial.CueID, ""
	actionDone := make(chan struct{}, 1)
	publish := func(id string) {
		if visibleID != id {
			visibleID = id
			onVisibility(id)
		}
	}
	defer publish("")
	reply := func(id string) {
		if refreshReply != nil {
			refreshReply <- id
			refreshReply = nil
		}
	}
	hide := func() {
		animating.Store(false)
		ctrl.SetHovered(false, time.Now())
		publish("")
		reply("")
		lastBounds = ui.Rect{}
		win.SetInputRegion([]mygo.Rectangle{})
		win.Hide()
	}
	quit := func() {
		hide()
		ctrl.Close()
		win.Close()
		mygo.App.Quit()
	}
	clearCue := func(id string) {
		if nextSlot != nil && id == nextSlot.CueID {
			nextSlot = nil
		}
		if !acting && id == currentID {
			quit()
		}
	}
	mygo.App.OnWindowAllClosed(func() {
		animating.Store(false)
		publish("")
		reply("")
		cancel()
		mygo.App.Quit()
	})

	beginAction := func(cueID string, work func()) {
		if acting || cueID != visibleID || ctx.Err() != nil {
			return
		}
		acting = true
		hide()
		go func() {
			work()
			actionDone <- struct{}{}
		}()
	}
	trigger := func(cueID, actionKey string) {
		beginAction(cueID, func() {
			tctx, tcancel := context.WithTimeout(ctx, 15*time.Second)
			defer tcancel()
			var b [12]byte
			_, _ = rand.Read(b[:])
			res, err := client.TriggerCue(tctx, api.CueTriggerRequest{
				CueID:     cueID,
				ActionKey: actionKey,
				RequestID: "cue-" + hex.EncodeToString(b[:]),
			})
			if err == nil && res.Triggered && res.Result != nil && res.Result.Effect != nil && res.Result.Effect.Kind == plugin.ActionEffectOpen {
				_ = ExecuteOpenEffect(res.Result.Effect.Target, res.Result.Effect.Value)
			}
		})
	}
	dismiss := func(cueID string) {
		beginAction(cueID, func() {
			dctx, dcancel := context.WithTimeout(ctx, 2*time.Second)
			defer dcancel()
			_ = client.DismissCue(dctx, cueID)
		})
	}

	present := func(slot *api.CueSlot) {
		publish("")
		ctrl.SetHovered(false, time.Now())
		lastBounds = ui.Rect{}
		win.SetInputRegion([]mygo.Rectangle{})
		currentID = slot.CueID
		ctrl.Update(*slot, time.Now())
		w, h := WindowSize(ctrl.Snapshot())
		x, y := bottomCenterPosition(w)
		win.SetBounds(mygo.Rectangle{X: x, Y: y, Width: w, Height: h})
		if !win.IsVisible() {
			win.ShowInactive()
		}
		animating.Store(true)
		win.Invalidate()
	}

	mygo.App.WhenReady(func() {
		if ctx.Err() != nil || ctrl.Tick(time.Now()) {
			mygo.App.Quit()
			return
		}
		w, h := WindowSize(ctrl.Snapshot())
		x, y := bottomCenterPosition(w)
		win = windowchrome.NewFramelessWindow(mygo.WindowOptions{
			Title:             "UniClipboard Cue",
			Width:             w,
			Height:            h,
			X:                 x,
			Y:                 y,
			Hidden:            true,
			Panel:             true,
			AlwaysOnTop:       true,
			SkipTaskbar:       true,
			Transparent:       true,
			DisableShadow:     true,
			DisableResize:     true,
			DisableMove:       true,
			DisableMinimize:   true,
			DisableMaximize:   true,
			DisableFullScreen: true,
			Content: ui.View(func(c *ui.Context) {
				RenderPill(c, ctrl.Snapshot(), PillCallbacks{
					OnTrigger: trigger,
					OnDismiss: dismiss,
					OnHover:   func(h bool) { ctrl.SetHovered(h, time.Now()) },
					onLayout: func(id string, bounds ui.Rect) {
						if win == nil || acting || id != currentID || !win.IsVisible() || ctx.Err() != nil {
							return
						}
						if bounds != lastBounds {
							lastBounds = bounds
							win.SetInputRegion(pillInputRegion(bounds))
						}
						publish(id)
						reply(id)
					},
				})
			}),
		})
		win.SetInputRegion([]mygo.Rectangle{})
		win.ShowInactive()
		animating.Store(true)
		win.Invalidate()

		go func() {
			ticker := time.NewTicker(50 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					mygo.RunOnMain(quit)
					return
				case id := <-expiredSlot:
					mygo.RunOnMain(func() { clearCue(id) })
				case <-actionDone:
					mygo.RunOnMain(func() {
						if ctx.Err() != nil {
							return
						}
						acting = false
						slot := nextSlot
						nextSlot = nil
						if slot != nil && slot.ExpiresAtMs > time.Now().UnixMilli() {
							present(slot)
						} else {
							quit()
						}
					})
				case sig, ok := <-signals:
					if !ok {
						mygo.RunOnMain(quit)
						return
					}
					if sig.Clear {
						mygo.RunOnMain(func() { clearCue(sig.CueID) })
						continue
					}
					st, err := client.Cue(sig.Context)
					if err != nil || st.Slot == nil || (sig.CueID != "" && st.Slot.CueID != sig.CueID) {
						sig.Shown <- ""
						continue
					}
					mygo.RunOnMain(func() {
						if sig.Context.Err() != nil || st.Slot.ExpiresAtMs <= time.Now().UnixMilli() {
							sig.Shown <- ""
							return
						}
						if acting {
							if st.Slot.CueID != currentID {
								nextSlot = st.Slot
							}
							sig.Shown <- ""
							return
						}
						if st.Slot.CueID == visibleID {
							sig.Shown <- visibleID
							return
						}
						reply("")
						refreshReply = sig.Shown
						if st.Slot.CueID != currentID {
							present(st.Slot)
						} else {
							win.Invalidate()
						}
					})
				case <-ticker.C:
					if !animating.Load() {
						continue
					}
					expired, changed := ctrl.advance(time.Now())
					if expired {
						mygo.RunOnMain(func() {
							if !acting {
								quit()
							}
						})
					} else if changed {
						// Invalidate is safe off the UI thread and coalesces queued frames.
						win.Invalidate()
					}
				}
			}
		}()
	})

	return mygo.App.Run()
}

// Native input regions are unions of rectangles. Combine adjacent rows with
// equal widths so the transparent shadow and rounded corners pass input through.
func pillInputRegion(bounds ui.Rect) []mygo.Rectangle {
	left, top := float64(bounds.X), float64(bounds.Y)
	right := left + float64(bounds.W)
	bottom := top + float64(bounds.H)
	radius := min(float64(bounds.W), float64(bounds.H)) / 2
	rects := make([]mygo.Rectangle, 0, PillHeight)
	for y := int(math.Ceil(top)); y < int(math.Floor(bottom)); y++ {
		inset := 0.0
		dist := min(float64(y)+0.5-top, bottom-float64(y)-0.5)
		if dist < radius {
			delta := radius - dist
			inset = radius - math.Sqrt(radius*radius-delta*delta)
		}
		x := int(math.Ceil(left + inset))
		width := int(math.Floor(right-inset)) - x
		if width <= 0 {
			continue
		}
		if n := len(rects); n > 0 {
			last := &rects[n-1]
			if last.X == x && last.Width == width && last.Y+last.Height == y {
				last.Height++
				continue
			}
		}
		rects = append(rects, mygo.Rectangle{X: x, Y: y, Width: width, Height: 1})
	}
	return rects
}

func bottomCenterPosition(winW int) (int, int) {
	disp := mygo.Screen.PrimaryDisplay()
	wa := disp.WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = disp.Bounds
	}
	if wa.Width <= 0 || wa.Height <= 0 {
		return 0, 0
	}
	x := wa.X + (wa.Width-winW)/2
	// Position so the visible 44px pill itself floats 48 DIPs above the bottom
	// of the work area, accounting for the transparent top shadow padding.
	y := wa.Y + wa.Height - PillHeight - 48 - ShadowPadTop
	if y < wa.Y+8 {
		y = wa.Y + 8
	}
	return x, y
}
