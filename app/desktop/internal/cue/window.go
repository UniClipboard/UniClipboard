package cue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Signal represents an out-of-band IPC event sent to a running --cue process.
type Signal struct {
	Refresh bool
	Clear   bool
}

// RunWindow displays the ephemeral Action Cue Floating Pill until the slot
// expires, is dismissed, is triggered, or is cleared, then exits mygo.App.
func RunWindow(ctx context.Context, client *api.Client, cfg config.Desktop, initial api.CueSlot, signals <-chan Signal) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	dur := time.Duration(cfg.Cue.DurationOrDefault()) * time.Millisecond
	ctrl := NewController(dur, cfg.Cue.Shortcut, func(cueID string) {
		go func() {
			kctx, kcancel := context.WithTimeout(ctx, 2*time.Second)
			defer kcancel()
			_, _ = client.KeepAliveCue(kctx, cueID)
		}()
	})
	ctrl.Update(initial, time.Now())

	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
	if cfg.ColorMode != "" && cfg.ColorMode != "system" {
		mygo.Theme.SetSource(mygo.ThemeSource(cfg.ColorMode))
	}
	mygo.App.OnWindowAllClosed(func() { cancel(); mygo.App.Quit() })

	var win *mygo.Window
	var acting atomic.Bool

	quitWindow := func() {
		mygo.RunOnMain(func() {
			if win != nil {
				win.Close()
			}
			mygo.App.Quit()
		})
	}

	trigger := func(cueID, actionKey string) {
		if !acting.CompareAndSwap(false, true) {
			return
		}
		ctrl.Close()
		go func() {
			tctx, tcancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer tcancel()
			var b [12]byte
			_, _ = rand.Read(b[:])
			res, err := client.TriggerCue(tctx, api.CueTriggerRequest{
				CueID:     cueID,
				ActionKey: actionKey,
				RequestID: "cue-" + hex.EncodeToString(b[:]),
			})
			if err == nil && res.Triggered && res.Result != nil && res.Result.Effect != nil && res.Result.Effect.Kind == "open" {
				_ = ExecuteOpenEffect(res.Result.Effect.Target, res.Result.Effect.Value)
			}
			cancel()
			quitWindow()
		}()
	}

	dismiss := func(cueID string) {
		if !acting.CompareAndSwap(false, true) {
			return
		}
		ctrl.Close()
		go func() {
			dctx, dcancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer dcancel()
			_ = client.DismissCue(dctx, cueID)
			cancel()
			quitWindow()
		}()
	}

	mygo.App.WhenReady(func() {
		snap := ctrl.Snapshot()
		winW, winH := WindowSize(snap)

		x, y := bottomCenterPosition(winW, winH)
		win = windowchrome.NewFramelessWindow(mygo.WindowOptions{
			Title:             "UniClipboard Cue",
			Width:             winW,
			Height:            winH,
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
				})
			}),
		})
		win.ShowInactive()

		// 60fps countdown ticker + IPC signal watcher for smooth ring animation.
		var invalidatePending atomic.Bool
		go func() {
			ticker := time.NewTicker(16 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					quitWindow()
					return
				case sig, ok := <-signals:
					if !ok || sig.Clear {
						if acting.Load() {
							continue
						}
						ctrl.Close()
						cancel()
						quitWindow()
						return
					}
					if sig.Refresh {
						rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
						st, err := client.Cue(rctx)
						rcancel()
						if err != nil || st.Slot == nil {
							ctrl.Close()
							cancel()
							quitWindow()
							return
						}
						ctrl.Update(*st.Slot, time.Now())
						go mygo.RunOnMain(func() {
							if win != nil {
								nextW, nextH := WindowSize(ctrl.Snapshot())
								nx, ny := bottomCenterPosition(nextW, nextH)
								win.SetBounds(mygo.Rectangle{X: nx, Y: ny, Width: nextW, Height: nextH})
								win.Invalidate()
							}
						})
					}
				case now := <-ticker.C:
					if acting.Load() {
						continue
					}
					if ctrl.Tick(now) {
						ctrl.Close()
						cancel()
						quitWindow()
						return
					}
					if invalidatePending.CompareAndSwap(false, true) {
						go func() {
							defer invalidatePending.Store(false)
							mygo.RunOnMain(func() {
								if win != nil {
									win.Invalidate()
								}
							})
						}()
					}
				}
			}
		}()
	})

	return mygo.App.Run()
}

func bottomCenterPosition(winW, winH int) (int, int) {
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
