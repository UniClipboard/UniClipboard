package devices

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func (d *Page) mapAppearanceSheet(k desktopkit.Kit) {
	a := &d.mapArt
	visible := func() bool {
		d.dialogs.Signal().Get()
		return a.target != "" && d.host.Active() && d.deviceTask == "" && !d.host.Confirming() && d.deviceByID(a.target) != nil
	}
	open := ui.NewSignal(visible())
	ui.Watch(visible, func(shown, _ bool) { open.Set(shown) })
	closeSheet := func() { open.Set(false) }
	k.Sheet(desktopkit.SheetProps{
		Variant: desktopkit.SheetCompact,
		Width:   func() float32 { return 492 },
		Open:    open,
		Title:   d.tr("设备外观"),
		Header: func() {
			ui.Spacer()
			k.Button("", desktopkit.ButtonProps{
				Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconDismiss, Label: d.tr("关闭"),
			}).Key("map-art-close").OnClick(closeSheet)
		},
		Footer: func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				k.Text(d.tr("仅在本机显示"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).
					Style(style.MinWidth(0), style.Grow(1))
				k.Button(d.tr("取消"), desktopkit.ButtonProps{}).Key("map-art-cancel").OnClick(closeSheet)
				k.Button(d.tr("应用"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("map-art-apply").OnClick(func() {
					if err := a.save(); err != nil {
						d.host.ShowError(d.tr("无法保存设备外观"))
						return
					}
					closeSheet()
					d.host.Publish()
				})
			})
		},
		OnClosed: func() {
			a.target, a.draft = "", nil
			d.host.Publish()
		},
	}, func() { d.mapAppearanceEditor(k) })
}

func (d *Page) mapAppearanceEditor(k desktopkit.Kit) {
	a := &d.mapArt
	items := make([]desktopkit.SelectItem, 0, len(d.devices))
	for _, v := range d.devices {
		name := v.displayName()
		if v.id == "local" {
			name += " · " + d.tr("本机")
		}
		items = append(items, desktopkit.SelectItem{Value: v.id, Label: name})
	}
	selected := ui.NewSignal(a.target)
	look := ui.NewSignal(mapArtLook{"generic", "blue"})
	platform := ui.NewSignal(engineapi.DeviceOSUnknown)
	custom := ui.NewSignal(false)
	read := func(id string) {
		v := d.deviceByID(id)
		if v == nil {
			return
		}
		kind, deviceOS := deviceCategoryAndOS(*v)
		platform.Set(deviceOS)
		current, ok := a.draft[id]
		if !ok {
			current = autoMapArt(id, kind)
		}
		look.Set(current)
		custom.Set(ok)
	}
	ui.Watch(selected.Get, func(id, _ string) { read(id) })
	set := func(next mapArtLook) {
		a.draft[selected.Peek()] = next
		look.Set(next)
		custom.Set(true)
	}
	// At the minimum window height keep every swatch and the footer in reach.
	ctx := ui.Current()
	size := func(compact, full float32) func() float32 {
		return func() float32 {
			space := min(max(ctx.Size().Get().Height-480, 0), 140)
			return compact + (full-compact)*space/140
		}
	}
	ui.Column().Key("map-art-editor").Style(style.Gap(size(4, 12)), style.Padding(2, 4, 4, 4)).Children(func() {
		ui.Row().Key("preview").Style(style.Align(style.Center), style.Padding(6, 14), style.Gap(14),
			style.Background(func() style.Color {
				return desktopkit.InsetSurface(k, false).MixOklab(style.Hex(look.Get().tone().swatch), .10)
			}), style.Radius(12)).Children(func() {
			ui.Image(func() ui.ImageSource { return a.image(look.Get(), platform.Get()) }).
				Style(style.Width(size(94, 152)), style.Height(size(58, 100)), style.NoShrink(true)).AccessHidden(true)
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
				k.Select(desktopkit.SelectProps{Items: items, Value: selected, Label: d.tr("选择设备")}).
					Key("map-art-device").Style(style.Width(style.Fill), style.MinWidth(0))
				ui.DynamicOn(func() string {
					mode := d.tr("自动")
					if custom.Get() {
						mode = d.tr("自定义")
					}
					return desktopkit.DeviceOSLabel(d.tr, platform.Get()) + " · " + d.tr(look.Get().shapeLabel()) + " · " + mode
				}, func(text string) {
					k.Text(text, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Style(style.MinWidth(0))
				})
			})
		})
		ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			k.Text(d.tr("外观模板"), desktopkit.TextProps{Emphasized: true, Truncate: true}).Style(style.Grow(1), style.MinWidth(0))
			k.Button(d.tr("恢复自动"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Variant: desktopkit.Subtle}).
				Key("map-art-reset").Disabled(func() bool { return !custom.Get() }).OnClick(func() {
				delete(a.draft, selected.Peek())
				read(selected.Peek())
			})
		})
		for i := 0; i < len(mapArtShapes); i += 3 {
			ui.Row().Style(style.Gap(10)).Children(func() {
				for _, shape := range mapArtShapes[i : i+3] {
					label := d.tr(shape.label)
					active := func() bool { return look.Get().Shape == shape.id }
					mapArtChoice(k, "map-art-shape-"+shape.id, label, active).
						Style(style.Height(size(54, 88)), style.Padding(2, 5), style.Gap(size(1, 4)), style.Basis(0), style.Grow(1), style.MinWidth(0), style.Radius(10)).
						OnClick(func() { set(mapArtLook{shape.id, look.Peek().Tone}) }).Children(func() {
						ui.Image(func() ui.ImageSource { return a.image(mapArtLook{shape.id, look.Get().Tone}, platform.Get()) }).
							Style(style.Width(82), style.Height(size(27, 54))).AccessHidden(true)
						k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCallout, Truncate: true}).Style(style.MaxWidth(style.Fill))
					})
				}
			})
		}
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				k.Text(d.tr("配色"), desktopkit.TextProps{Emphasized: true, Truncate: true})
				ui.DynamicOn(func() string { return look.Get().tone().label }, func(label string) {
					k.Text(d.tr(label), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true})
				})
			})
			for _, tone := range mapArtTones {
				label := d.tr(tone.label)
				active := func() bool { return look.Get().Tone == tone.id }
				mapArtChoice(k, "map-art-tone-"+tone.id, label, active).Tooltip(label).
					Style(style.Width(40), style.Height(40), style.Radius(20)).
					OnClick(func() { set(mapArtLook{look.Peek().Shape, tone.id}) }).Children(func() {
					ui.Box().Style(style.Width(30), style.Height(30), style.Radius(15),
						style.Background(style.Hex(tone.swatch)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Show(active, func() {
							ink := style.RGB(255, 255, 255)
							switch tone.id {
							case "silver", "orange", "rose", "mint":
								ink = style.RGB(18, 31, 48)
							}
							k.Icon(desktopkit.IconCheck, 17).Style(style.TextColor(ink))
						})
					})
				})
			}
		})
	})
}

func mapArtChoice(k desktopkit.Kit, key, label string, active func() bool) ui.Element {
	hover := ui.NewSignal(false)
	accent, _ := desktopkit.AccentSurface(k)
	return ui.ButtonBase().Key(key).Role(ui.RoleToggleButton).Label(label).Checked(active).AccessSelected(active).
		OnHover(hover.Set).FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2).
		Style(style.Direction(style.Vertical), style.Align(style.Center), style.Justify(style.Center), style.BorderWidth(1.5),
			style.Background(func() style.Color {
				if active() {
					return accent
				}
				return k.CardSurface()
			}), style.BorderColor(func() style.Color {
				if active() {
					return k.Color("accent-500")
				}
				if hover.Get() {
					return k.Color("border-button-hover")
				}
				return desktopkit.CardBorder(k)
			}))
}
