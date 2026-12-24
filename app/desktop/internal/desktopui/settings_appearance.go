package desktopui

import (
	"bytes"
	"image/color"
	"image/png"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	config "github.com/uniclipboard/unic/internal/preferences"
)

type trayIconOption struct {
	id    string
	label string
}

var trayIconOptions = []trayIconOption{
	{id: "cat", label: "白猫"},
	{id: "amber-tabby", label: "橘猫"},
	{id: "tuxedo-one-bit", label: "奶牛猫"},
	{id: "pastel-calico", label: "三花猫"},
	{id: "voxel-siamese", label: "暹罗猫"},
	{id: "mint-lcd", label: "薄荷猫"},
	{id: "violet-arcade", label: "街机紫猫"},
	{id: "moon-dither", label: "蓝月睡猫"},
	{id: "tin-robot", label: "机甲猫"},
	{id: "golden-shaded", label: "金渐层"},
}

var (
	trayPreviewOnce   sync.Once
	trayPreviewCats   map[string]ui.ImageSource
	trayPreviewGlyphL ui.ImageSource
	trayPreviewGlyphD ui.ImageSource
)

func initTrayPreviews() {
	trayPreviewOnce.Do(func() {
		trayPreviewCats = make(map[string]ui.ImageSource, len(trayIconOptions))
		for _, opt := range trayIconOptions {
			if raw, ok := appicons.TrayCatPNG(opt.id); ok {
				if src, err := ui.DecodeImage(raw); err == nil {
					trayPreviewCats[opt.id] = src
				}
			}
		}
		svg := ui.MustParseSVG(appicons.TrayGlyphSVG)
		encodeGlyph := func(fg color.NRGBA) ui.ImageSource {
			var buf bytes.Buffer
			if err := png.Encode(&buf, svg.Image(48, 48, fg)); err == nil {
				if src, err := ui.DecodeImage(buf.Bytes()); err == nil {
					return src
				}
			}
			return nil
		}
		trayPreviewGlyphL = encodeGlyph(color.NRGBA{R: 0x18, G: 0x18, B: 0x1b, A: 0xff})
		trayPreviewGlyphD = encodeGlyph(color.NRGBA{R: 0xf4, G: 0xf4, B: 0xf5, A: 0xff})
	})
}

func trayIconPreviewSource(id string, dark bool) ui.ImageSource {
	initTrayPreviews()
	if id == "glyph" {
		if dark {
			return trayPreviewGlyphD
		}
		return trayPreviewGlyphL
	}
	return trayPreviewCats[id]
}

func trayIconOptionLabel(id string) string {
	for _, opt := range trayIconOptions {
		if opt.id == id {
			return opt.label
		}
	}
	if id == "glyph" {
		return "双卡片"
	}
	return trayIconOptions[0].label
}

// liveAppearanceContent edits only the caller's configuration snapshot. The
// existing revision-checked save path owns persistence; the Desktop host owns
// application to every native window through mygo's shared theme source.
func (d *viewState) liveAppearanceContent(k desktopkit.Kit, cfg *form.Fields, save func()) {
	busy := d.live.showBusy()
	logicBusy := d.live.busy

	// 1. Visual Color Mode cards (matching prototype/settings.html).

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title: d.tr("颜色模式"),
		Trailing: func() {
			settingsPill(k, d.tr("实时生效 · 同步全角色"), desktopkit.StatusInfo, false, false)
		},
		Footer: d.tr("同步应用到主窗口、首次引导与快捷面板，无需重启。"),
	}, func() {
		modes := []struct{ id, name, sub string }{
			{"system", "跟随系统", "自动匹配操作系统外观"},
			{"light", "浅色", "始终使用明亮界面"},
			{"dark", "深色", "始终使用低眩光深色"},
		}
		ui.Row().Key("theme-grid").Style(s.Wrap(true), s.Padding(14, 16), s.Gap(12), s.MinWidth(0)).Children(func() {
			for _, m := range modes {
				selected := cfg.Desktop.ColorMode == m.id
				card := ui.ButtonBase().Key("mode-"+m.id).
					Label(d.tr(m.name)).
					Selected(selected).
					Disabled(busy).
					Style(s.Basis(170), s.Grow(1), s.MinWidth(150), s.Padding(10), s.Radius(11)).
					FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
				bg := k.SubtleCardSurface()
				borderCol := k.Color("border-button-default")
				const borderW = 1

				if selected {
					bg = k.Color("accent-50")
					borderCol = k.Color("accent-500")
				}

				card.Style(s.Background(bg), s.BorderWidth(borderW), s.BorderColor(borderCol))
				if !selected && !busy {
					card.Style(s.Hover(s.BorderColor(k.Color("border-button-hover"))))
				}
				card.Children(func() {
					ui.Column().Key("inner").Style(s.Width(s.Fill), s.Gap(9), s.MinWidth(0)).Children(func() {
						themeMiniPreview(m.id)
						ui.Row().Key("meta").Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6), s.Padding(0, 2), s.MinWidth(0)).Children(func() {
							ui.Column().Key("labels").Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
								k.Text(d.tr(m.name), desktopkit.TextProps{Emphasized: true, Truncate: true}).Key("name")
								k.Text(d.tr(m.sub), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("sub")
							})
							check := ui.Row().Key("check").Style(s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).AccessHidden(true)

							if selected {
								check.Style(s.Background(k.Color("accent-500")))
								check.Children(func() {
									ui.Text("✓").Key("mark").Style(s.FontSize(11), s.FontWeight(700), s.TextColor(k.Color("text-white")))
								})
							} else {
								check.Style(s.BorderWidth(1.5), s.BorderColor(k.Color("border-button-default")))
							}
						})
					})
				})

				card.OnClick(func() {
					if logicBusy || selected {
						return
					}
					defer d.publishView()
					cfg.Desktop.ColorMode = m.id
					save()
				})
			}
		})
	}).Key("appearance")

	// 2. Tray icon visual grid section.
	d.trayIconPicker(k, &cfg.Desktop.TrayIcon, busy, logicBusy, save)

	d.windowFrameSettings(k, cfg, busy, logicBusy, save)
}

func (d *viewState) windowFrameSettings(k desktopkit.Kit, cfg *form.Fields, busy, logicBusy bool, save func()) {
	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("窗口")}, func() {
		framePending := d.windowFrame != nil && *d.windowFrame != cfg.Desktop.SystemWindowFrame
		var extra func()
		if framePending {
			extra = func() {
				settingsPill(k, d.tr("需重开窗口"), desktopkit.StatusWarning, false, false)
			}
		}
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("使用系统原生边框"),
			Description: d.tr("关闭并重新打开主窗口后生效。"),
		}, extra, func() {
			k.Switch(desktopkit.SettingValue(cfg.Desktop.SystemWindowFrame, func(next bool) {
				if logicBusy {
					return
				}
				cfg.Desktop.SystemWindowFrame = next
				save()
			}), desktopkit.SwitchProps{
				Label:    d.tr("使用系统原生边框"),
				Disabled: busy,
			})
		}).Key("system-window-frame")
	}).Key("window-group")

}

func (d *viewState) trayIconActivePill(k desktopkit.Kit, active string) {
	ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Padding(4, 10), s.Radius(999), s.Background(k.SubtleCardSurface()), s.BorderWidth(1), s.BorderColor(k.Color("border-button-default")), s.NoShrink(true)).AccessHidden(true).Children(func() {
		if src := trayIconPreviewSource(active, k.Dark); src != nil {
			sz := float32(15)
			if active == "glyph" {
				sz = 13
			}
			ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain).Key("img").Style(s.Width(sz), s.Height(sz))
		}

		k.Text(d.tr(trayIconOptionLabel(active)), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Key("name")
	})
}

// trayIconPicker renders the tray icon group in Appearance.
func (d *viewState) trayIconPicker(k desktopkit.Kit, current *string, busy, logicBusy bool, save func()) {
	active := *current
	if !config.IsValidTrayIcon(active) {
		active = config.DefaultTrayIcon
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title: d.tr("托盘图标"),
		Trailing: func() {
			d.trayIconActivePill(k, active)
		},
		Footer: d.tr("更改后立即生效，无需重启。"),
	}, func() {
		d.trayIconGrid(k, current, busy, logicBusy, save)
	}).Key("tray-icon-group")
}

// trayIconGrid renders the padded 10-item tray icon grid directly inside its own SettingsGroup.
func (d *viewState) trayIconGrid(k desktopkit.Kit, current *string, busy, logicBusy bool, save func()) {
	ui.Box().Style(s.Width(s.Fill), s.Padding(14, 16), s.MinWidth(0)).Children(func() {
		d.trayIconGridItems(k, current, busy, logicBusy, save)
	})
}

// trayIconGridItems renders the responsive pixel-cat grid.
func (d *viewState) trayIconGridItems(k desktopkit.Kit, current *string, busy, logicBusy bool, save func()) {
	active := *current
	if !config.IsValidTrayIcon(active) {
		active = config.DefaultTrayIcon
	}
	ui.Row().Style(s.Wrap(true), s.Gap(8), s.MinWidth(0)).Children(func() {

		for _, opt := range trayIconOptions {
			d.trayIconTile(k, opt, current, active == opt.id, busy, logicBusy, save)
		}
	})
}

func (d *viewState) trayIconTile(k desktopkit.Kit, opt trayIconOption, current *string, selected, busy, logicBusy bool, save func()) {
	tile := ui.ButtonBase().Key("opt-"+opt.id).
		Role(ui.RoleToggleButton).
		Label(d.tr(opt.label)).
		Checked(selected).
		Selected(selected).
		Disabled(busy).
		Style(s.Basis(116), s.Grow(1), s.MinWidth(104), s.Padding(10, 8, 9, 8), s.Radius(10)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)

	bg := k.SubtleCardSurface()
	borderCol := k.Color("border-button-default")
	const borderW = 1

	if selected {
		if k.Dark {
			bg = k.SubtleCardSurface().MixOklab(k.Color("accent-500"), .16)
		} else {
			bg = k.Color("accent-50")
		}
		borderCol = k.Color("accent-500")
	}

	tile.Style(s.Background(bg), s.BorderWidth(borderW), s.BorderColor(borderCol))
	if !selected && !busy {
		tile.Style(s.Hover(s.BorderColor(k.Color("border-button-hover"))))
	}

	stageBg := k.Color("background-primary-default")
	if k.Dark {
		stageBg = k.Color("background-secondary-default")
	}
	stageBorder := k.Color("border-button-default")
	if selected {
		stageBorder = stageBg.MixOklab(k.Color("accent-500"), .35)
	}

	tile.Children(func() {
		d.trayIconTileContent(k, opt, selected, stageBg, stageBorder)
	})

	tile.OnClick(func() {
		if logicBusy || selected {
			return
		}
		defer d.publishView()
		*current = opt.id
		save()
	})
}

func (d *viewState) trayIconTileContent(k desktopkit.Kit, opt trayIconOption, selected bool, stageBg, stageBorder s.Color) {
	ui.Column().Key("inner").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(7), s.MinWidth(0)).AccessHidden(true).Children(func() {
		ui.Row().Key("stage").Style(s.Width(44), s.Height(44), s.Radius(10), s.Align(s.Center), s.Justify(s.Center), s.Background(stageBg), s.BorderWidth(1), s.BorderColor(stageBorder)).Children(func() {
			if src := trayIconPreviewSource(opt.id, k.Dark); src != nil {
				sz := float32(30)
				if opt.id == "glyph" {
					sz = 22
				}
				ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain).Key("img").Style(s.Width(sz), s.Height(sz))
			}
		})
		ui.Row().Key("meta").Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(4), s.MinWidth(0)).Children(func() {
			if selected {
				ui.Row().Key("check").Style(s.Width(13), s.Height(13), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Background(k.Color("accent-500"))).Children(func() {
					ui.Text("✓").Key("mark").Style(s.FontSize(8.5), s.FontWeight(700), s.TextColor(k.Color("text-white")))
				})
			}
			tone := desktopkit.ToneSecondary
			if selected {
				tone = desktopkit.TonePrimary
			}

			k.Text(d.tr(opt.label), desktopkit.TextProps{
				Role:       desktopkit.RoleCaption,
				Emphasized: selected,
				Tone:       tone,
				Truncate:   true,
			}).Key("name")
		})
	})
}

// themeMiniPreview draws a crisp miniature BoardUI split-window preview inside each theme card.
func themeMiniPreview(kind string) {
	lightSide, lightBorder, lightMain, lightBar, lightAccent, lightCard, lightCardBorder :=
		s.RGB(242, 242, 245), s.RGB(226, 226, 231), s.RGB(255, 255, 255), s.RGB(212, 212, 220), s.RGB(43, 127, 255), s.RGB(247, 247, 250), s.RGB(229, 229, 234)
	darkSide, darkBorder, darkMain, darkBar, darkAccent, darkCard, darkCardBorder :=
		s.RGB(20, 20, 23), s.RGB(43, 43, 50), s.RGB(30, 30, 34), s.RGB(59, 59, 68), s.RGB(77, 160, 255), s.RGB(39, 39, 45), s.RGB(53, 53, 61)

	dots := func(key string, dotCol s.Color, count int) {
		ui.Row().Key(key).Style(s.Gap(3), s.Margin(0, 0, 2, 0)).Children(func() {
			for i := 0; i < count; i++ {
				ui.Box().Key(i).Style(s.Width(4), s.Height(4), s.Radius(2), s.Background(dotCol))
			}
		})
	}
	pane := func(key string, dark, withSide bool) {
		sideBg, sideBdr, mainBg, barCol, accCol, cardBg, cardBdr := lightSide, lightBorder, lightMain, lightBar, lightAccent, lightCard, lightCardBorder
		dotCol := s.RGBA(136, 136, 136, .45)
		if dark {
			sideBg, sideBdr, mainBg, barCol, accCol, cardBg, cardBdr = darkSide, darkBorder, darkMain, darkBar, darkAccent, darkCard, darkCardBorder
			dotCol = s.RGBA(120, 120, 128, .45)
		}
		ui.Row().Key(key).Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
			if withSide {
				ui.Column().Key("side").Style(s.Width(42), s.Height(s.Fill), s.Padding(6, 5), s.Gap(4), s.Background(sideBg), s.BorderWidth(0), s.BorderColor(sideBdr)).Children(func() {
					dots("dots", dotCol, 3)
					ui.Box().Key("b1").Style(s.Height(5), s.Width(s.Fill), s.Radius(2), s.Background(accCol))
					ui.Box().Key("b2").Style(s.Height(5), s.Width(24), s.Radius(2), s.Background(barCol))
					ui.Box().Key("b3").Style(s.Height(5), s.Width(18), s.Radius(2), s.Background(barCol))
				})
				ui.Box().Key("sep").Style(s.Width(1), s.Height(s.Fill), s.Background(sideBdr))
			}
			ui.Column().Key("main").Style(s.Grow(1), s.Height(s.Fill), s.Padding(7, 6), s.Background(mainBg), s.MinWidth(0)).Children(func() {
				ui.Column().Key("card").Style(s.Grow(1), s.Width(s.Fill), s.Padding(5), s.Gap(4), s.Radius(4), s.Background(cardBg), s.BorderWidth(1), s.BorderColor(cardBdr)).Children(func() {
					if withSide {
						ui.Box().Key("c1").Style(s.Height(5), s.Width(42), s.Radius(2), s.Background(barCol))
						ui.Box().Key("c2").Style(s.Height(5), s.Width(s.Fill), s.Radius(2), s.Background(barCol))
						ui.Box().Key("c3").Style(s.Height(5), s.Width(30), s.Radius(2), s.Background(barCol))
					} else {
						ui.Box().Key("c1").Style(s.Height(5), s.Width(36), s.Radius(2), s.Background(accCol))
						ui.Box().Key("c2").Style(s.Height(5), s.Width(s.Fill), s.Radius(2), s.Background(barCol))
					}
				})
			})
		})
	}

	ui.Row().Style(s.Width(s.Fill), s.Height(74), s.Radius(7), s.Overflow(s.Clip), s.BorderWidth(1), s.BorderColor(s.RGBA(128, 128, 140, .24))).AccessHidden(true).Children(func() {
		switch kind {
		case "system":
			pane("left", false, true)
			pane("right", true, false)
		case "dark":
			pane("full", true, true)
		default:
			pane("full", false, true)
		}
	})
}
