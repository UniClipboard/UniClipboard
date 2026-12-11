package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type InsetListRow struct {
	ID    string
	Title string
	// Status 自定义尾部状态，提供时取代 Detail。
	Status func()
	// Detail 是尾部状态文字，按 Tone 着色。
	Detail string
	Tone   StatusTone
	// Action 是行尾的链接命令。
	Action string
}

type InsetListProps struct {
	Label    string
	Rows     []InsetListRow
	OnAction func(string)
}

// InsetList 是成组（inset）的短行表，每行有标题、状态文字/点与可选命令，如各设备的送达情况。
func (k Kit) InsetList(p InsetListProps) ui.Element {
	rad := float32(12)

	box := ui.Column().Label(p.Label).Role(ui.RoleList).Style(s.Radius(rad), s.Overflow(s.Clip), s.Background(k.CardSurface()), s.BorderWidth(1), s.BorderColor(k.Color("separator-border")))

	box.Children(func() {
		for i, r := range p.Rows {
			row := ui.Row().Key(r.ID).Style(s.Align(s.Center), s.Gap(10), s.Padding(0, 12), s.MinHeight(40)).Role(ui.RoleListItem).
				Label(r.Title)

			first := i == 0
			row.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
				if !first {
					pt.Fill(ui.Rect{X: rc.X + 12, Y: rc.Y, W: rc.W - 12, H: 1}, k.Color("separator-border"), 0)
				}
			})
			row.Children(func() {
				ui.Text(r.Title).Style(s.FontSize(k.navFont()), s.TextColor(k.Color("text-primary")), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				switch {
				case r.Status != nil:
					r.Status()
				case r.Detail != "":
					ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(k.navStatusColor(r.Tone)), s.NoShrink(true))
					ui.Text(r.Detail).Style(s.FontSize(k.navFont()-1), s.TextColor(k.insetTone(r.Tone)), s.SingleLine(true), s.NoShrink(true))
				}
				if r.Action != "" {
					k.Button(r.Action, ButtonProps{Variant: Link, Size: SizeSmall}).OnClick(func() {
						if p.OnAction != nil {
							p.OnAction(r.ID)
						}
					})
				}
			})
		}
	})
	return box
}

func (k Kit) insetTone(t StatusTone) s.Color {
	if t == StatusNeutral {
		return k.Color("text-secondary")
	}
	return k.navStatusColor(t)
}
