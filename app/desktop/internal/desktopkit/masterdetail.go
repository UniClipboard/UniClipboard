package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type MasterDetailProps struct {
	// DetailKey identifies the selected object and resets its scroll position on change.
	DetailKey func() string
	// DetailLabel is the accessible name of the detail region.
	DetailLabel string
	// DetailOpen enables single-pane navigation below SinglePaneWidth.
	// Nil keeps both columns at every width.
	DetailOpen func() bool
	BackLabel  string
	OnBack     func()
}

func (k Kit) MasterDetail(p MasterDetailProps, list, detail func()) ui.Element {
	c := ui.Current()
	t := k.layTok()
	single := func() bool { return p.DetailOpen != nil && c.Size().Get().Width < SinglePaneWidth }
	showMaster := func() bool { return !single() || !p.DetailOpen() }
	showDetail := func() bool { return !single() || p.DetailOpen() }

	root := ui.Row().Style(s.Height(480), s.MinHeight(0), s.Align(s.Stretch), s.Overflow(s.Clip))
	root.Style(s.Direction(func() s.Axis {
		if single() {
			return s.Vertical
		}
		return s.Horizontal
	}))
	return root.Children(func() {
		ui.Show(showMaster, func() {
			listCol := ui.Column().Key("master").Style(s.MinHeight(0), s.NoShrink(true), s.Dynamic(func() s.Attr {
				if single() {
					return s.Of(s.Grow(1))
				}
				return s.Of(s.Width(240), s.Background(k.Color("background-secondary-default")),
					s.Shadow(s.BoxShadow{X: -1, Color: t.Border, Inset: true}))
			}))
			if list != nil {
				listCol.Children(list)
			}
		})
		ui.Show(showDetail, func() {
			ui.Show(single, func() {
				ui.Row().Key("detail-bar").Style(s.Padding(8, 12, 0)).Children(func() {
					k.Button(p.BackLabel, ButtonProps{Variant: Subtle, Size: SizeSmall, Icon: IconBack, Disabled: p.OnBack == nil}).
						Key("back").OnClick(p.OnBack)
				})
			})
			mount := func(key string) {
				k.Scroll().Key("detail-"+key).Role(ui.RoleRegion).Label(p.DetailLabel).
					Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
					col := ui.Column().Key("body").Style(s.Gap(18), s.Dynamic(func() s.Attr {
						if single() {
							return s.Of(s.Padding(8, 28, 28))
						}
						return s.Of(s.MaxWidth(760), s.Padding(20, 28, 28))
					}))
					if detail != nil {
						col.Children(detail)
					}
				})
			}
			if p.DetailKey == nil {
				mount("")
			} else {
				ui.DynamicOn(p.DetailKey, mount)
			}
		})
	})
}
