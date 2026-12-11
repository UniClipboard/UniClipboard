package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type TaskPanelProps struct {
	Title       string
	Description string
	// Stage is the step caption, e.g. "Step 2 of 3".
	Stage string
	// BackLabel shows a Back button at the start of the footer ("" hides it).
	BackLabel    string
	BackDisabled bool
	OnBack       func()
}

// TaskPanel lays out one task: header (title, description, stage), scrolling content (body)
// and a footer with Back at the start and the primary actions (actions, may be nil) at the end.
func (k Kit) TaskPanel(p TaskPanelProps, body, actions func()) ui.Element {
	panel := ui.Column().Style(s.Gap(24), s.Grow(1)).Style(s.Padding(12, 4, 4)).Label(p.Title)

	// The sheet is already task-width: content and footer fill it.

	panel.Children(func() {
		centered := true
		head := ui.Column().Style(s.Gap(8))
		if centered {
			head.Style(s.Align(s.Center)).Style(s.MaxWidth(k.taskWidth())).Style(s.AlignSelf(s.Center))

		} else {
			head.Style(s.MaxWidth(544))
		}
		head.Children(func() {
			stage := func() {
				if p.Stage != "" {
					k.Text(p.Stage, TextProps{Role: RoleCaption, Tone: ToneSecondary})

				}
			}

			k.Text(p.Title, TextProps{Role: RoleTitle, Emphasized: true})
			if p.Description != "" {
				k.Text(p.Description, TextProps{Tone: ToneSecondary})
			}
			{
				stage()
			}
		})

		content := k.Scroll().Style(s.Grow(1), s.Padding(4))
		if centered {
			content.Style(s.MaxWidth(k.taskWidth())).Style(s.AlignSelf(s.Center)).Style(s.Width(s.Percent(100)))

		} else {
			content.Style(s.MaxWidth(544))
		}
		content.Children(func() {
			ui.Column().Style(s.Gap(16)).Children(func() {
				if body != nil {
					body()
				}
			})
		})

		foot := ui.Row().Style(s.Gap(16), s.Align(s.Center)).Style(s.Padding(16, 0, 0))

		foot.Children(func() {
			if p.BackLabel != "" {
				k.Button(p.BackLabel, ButtonProps{Disabled: p.BackDisabled}).OnClick(p.OnBack)
			}
			ui.Spacer()
			if actions != nil {
				ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(actions)
			}
		})
	})
	return panel
}

func (k Kit) taskWidth() float32 {
	return 480
}
