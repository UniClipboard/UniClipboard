package desktopkit

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type StepListStep struct {
	ID          string
	Title       string
	Description string
	// Status 是描述下的实时状态；Active 表示进行中（强调色）。
	Status *StepStatus
	// Action 是该步的命令，Primary 为主按钮。
	Action *StepAction
	Done   bool
}

// StepStatus 是步骤的实时状态文字。
type StepStatus struct {
	Text   string
	Active bool
}

// StepAction 是步骤的命令按钮。
type StepAction struct {
	Label   string
	Primary bool
}

type StepListProps struct {
	Label    string
	Steps    []StepListStep
	OnAction func(string)
}

func (k Kit) StepList(p StepListProps) ui.Element {
	col := ui.Column().Label(p.Label).Role(ui.RoleList).Style(style.Gap(8))
	col.Children(func() {
		for i, s := range p.Steps {
			k.stepRow(s, i+1, p.OnAction)
		}
	})
	return col
}

func (k Kit) stepRow(s StepListStep, n int, action func(string)) {
	rad := float32(12)

	card := ui.Row().Style(style.Align(style.Start), style.Gap(12), style.Padding(12), style.Radius(rad), style.Background(k.surfaceSolid()), style.BorderWidth(1), style.BorderColor(k.Color("separator-border"))).Role(ui.RoleListItem).
		Label(s.Title)
	card.Children(func() {
		badge := ui.Row().Style(style.Width(24), style.Height(24), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true), style.Radius(12))
		if s.Done {
			badge.Style(style.Background(k.stepPositive()))
		} else {
			badge.Style(style.Background(k.Color("background-secondary-default")))
		}
		badge.Children(func() {
			if s.Done {
				ui.Box().Style(style.Width(24), style.Height(24)).Draw(func(p *ui.Painter, r ui.Rect) {
					path := (&ui.Path{}).MoveTo(r.X+7, r.Y+12.5).LineTo(r.X+10.5, r.Y+16).LineTo(r.X+17, r.Y+8.5)
					p.StrokePath(path, 1.8, k.Color("text-white"))
				})
				return
			}
			ui.Text(itoaStep(n)).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-primary")))
		})
		body := ui.Column().Style(style.Gap(3), style.Grow(1), style.MinWidth(0))
		body.Children(func() {
			ui.Text(s.Title).Style(style.FontSize(k.navFont()), style.FontWeight(600), style.TextColor(k.Color("text-primary")))
			if s.Description != "" {
				k.Text(s.Description, TextProps{Tone: ToneSecondary, Role: RoleCaption})
			}
			if s.Status != nil {
				col := k.Color("text-secondary")
				if s.Status.Active {
					col = k.Color("accent-500")
				}
				ui.Text(s.Status.Text).Style(style.FontSize(12), style.TextColor(col))
			}
			if a := s.Action; a != nil {
				v := Standard
				if a.Primary {
					v = Primary
				}
				k.Button(a.Label, ButtonProps{Variant: v, Size: SizeSmall}).OnClick(func() {
					if action != nil {
						action(s.ID)
					}
				})
			}
		})
	})
}

func (k Kit) stepPositive() style.Color {
	return k.Color("notification-success-foreground")
}

func itoaStep(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoaStep(n/10) + string(rune('0'+n%10))
}
