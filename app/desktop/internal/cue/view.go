package cue

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

// PillCallbacks receives user interactions from the Floating Pill UI.
type PillCallbacks struct {
	OnTrigger func(cueID, actionKey string)
	OnDismiss func(cueID string)
	OnHover   func(hovered bool)
}

// RenderPill renders the 44 DIP full-radius Floating Pill aligned with
// prototype/cue.html using BoardUI semantic tokens on a transparent window
// surface (no opaque rectangular root). It displays action titles only and
// never renders clipboard text or URLs.
func RenderPill(c *ui.Context, state PillState, cb PillCallbacks) {
	if state.Slot == nil || len(state.Slot.Actions) == 0 {
		return
	}
	k := desktopkit.For(c.Theme().Dark)
	slot := state.Slot
	primary := slot.Actions[0]

	childHovered := false
	pill := ui.Row(c.Key("cue-pill")).
		Fill().
		Padding(5, 6, 5, 6).
		Gap(4).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Radius(22).
		Clip().
		Background(k.CardSurface()).
		Border(1, k.Color("border-button-default")).
		Children(func() {
			// Primary Accent button + inline shortcut badge
			primaryLabel := primary.Title
			if state.Shortcut != "" {
				primaryLabel = fmt.Sprintf("%s  %s", primary.Title, state.Shortcut)
			}
			primaryBtn := k.Button(c.Key("cue-primary-"+primary.Key), primaryLabel, desktopkit.ButtonProps{
				Variant: desktopkit.Primary,
				Size:    desktopkit.SizeSmall,
				Icon:    desktopkit.IconName(primary.Icon),
			})
			if primaryBtn.Hovered() {
				childHovered = true
			}
			if primaryBtn.Clicked() && cb.OnTrigger != nil {
				cb.OnTrigger(slot.CueID, primary.Key)
			}

			// Hairline vertical divider + up to 2 side-by-side ghost secondary buttons
			if len(slot.Actions) > 1 {
				k.ActionDockSeparator(c.Key("cue-divider"))

				limit := len(slot.Actions)
				if limit > 3 {
					limit = 3
				}
				for _, act := range slot.Actions[1:limit] {
					act := act
					secBtn := k.Button(c.Key("cue-sec-"+act.Key), act.Title, desktopkit.ButtonProps{
						Variant: desktopkit.Subtle,
						Size:    desktopkit.SizeSmall,
						Icon:    desktopkit.IconName(act.Icon),
					})
					if secBtn.Hovered() {
						childHovered = true
					}
					if secBtn.Clicked() && cb.OnTrigger != nil {
						cb.OnTrigger(slot.CueID, act.Key)
					}
				}
			}

			// Circular close button
			dismissBtn := ui.Row(c.Key("cue-dismiss")).
				Size(28, 28).
				Radius(14).
				Center().
				Children(func() {
					ui.Text(c.Key("cue-dismiss-x"), "×").
						FontSize(14).
						FontWeight(500).
						TextColor(k.Color("text-secondary"))
				})
			if dismissBtn.Hovered() {
				childHovered = true
				dismissBtn.Background(k.Color("background-tertiary-default"))
			}
			if dismissBtn.Clicked() && cb.OnDismiss != nil {
				cb.OnDismiss(slot.CueID)
			}
		})

	if cb.OnHover != nil {
		cb.OnHover(pill.Hovered() || childHovered)
	}
}

// EstimatePillWidth estimates a compact capsule width in DIPs for the given
// action list so the frameless transparent window fits tightly around the pill.
func EstimatePillWidth(state PillState) int {
	if state.Slot == nil || len(state.Slot.Actions) == 0 {
		return 180
	}
	w := 48 // outer padding (12) + gap (4) + 28px close button + breathing room (4)
	for i, a := range state.Slot.Actions {
		if i >= 3 {
			break
		}
		textW := 0
		for _, r := range a.Title {
			if r > 0x7f {
				textW += 13
			} else {
				textW += 7
			}
		}
		w += textW + 34 // icon + button horizontal padding
		if i == 0 && state.Shortcut != "" {
			w += len(state.Shortcut)*7 + 12
		}
		if i == 1 {
			w += 10 // divider + gap
		}
		if i > 1 {
			w += 4 // gap between secondary buttons
		}
	}
	if w < 164 {
		w = 164
	}
	if w > 540 {
		w = 540
	}
	return w
}
