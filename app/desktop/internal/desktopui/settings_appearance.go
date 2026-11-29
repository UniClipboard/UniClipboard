package desktopui

import (
	"bytes"
	"image/color"
	"image/png"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/localconfig"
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
func (d *viewState) liveAppearanceContent(c *ui.Context, k desktopkit.Kit, cfg *config.Config) bool {
	changed := false
	busy := d.live.showBusy()
	logicBusy := d.live.busy

	// 1. Visual Color Mode cards (matching prototype/settings.html).
	k.SettingsGroup(c.Key("appearance"), desktopkit.SettingsGroupProps{
		Title: d.tr("颜色模式"),
		Trailing: func() {
			settingsPill(c.Key("live-pill"), k, d.tr("实时生效 · 同步全角色"), desktopkit.StatusInfo, false, false)
		},
		Footer: d.tr("同步应用到主窗口、首次引导与快捷面板，无需重启。"),
	}, func() {
		modes := []struct{ id, name, sub string }{
			{"system", "跟随系统", "自动匹配操作系统外观"},
			{"light", "浅色", "始终使用明亮界面"},
			{"dark", "深色", "始终使用低眩光深色"},
		}
		ui.Row(c.Key("theme-grid")).Wrap().Padding(14, 16).Gap(12).MinWidth(0).Children(func() {
			for _, m := range modes {
				selected := cfg.Desktop.ColorMode == m.id
				card := ui.ButtonBase(c.Key("mode-" + m.id)).
					Label(d.tr(m.name)).
					Selected(selected).
					Disabled(busy).
					Basis(170).Grow(1).MinWidth(150).
					Padding(10).Radius(11).
					FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
				bg := k.SubtleCardSurface()
				borderCol := k.Color("border-button-default")
				var borderW float32 = 1.5
				if selected {
					bg = k.Color("accent-50")
					borderCol = k.Color("accent-500")
				} else if card.Hovered() && !busy {
					borderCol = k.Color("border-button-hover")
				}
				card.Background(bg).Border(borderW, borderCol)
				card.Children(func() {
					ui.Column(c.Key("inner")).FillWidth().Gap(9).MinWidth(0).Children(func() {
						themeMiniPreview(c.Key("preview"), m.id)
						ui.Row(c.Key("meta")).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Padding(0, 2).MinWidth(0).Children(func() {
							ui.Column(c.Key("labels")).Grow(1).MinWidth(0).Gap(1).Children(func() {
								k.Text(c.Key("name"), d.tr(m.name), desktopkit.TextProps{Emphasized: true, Truncate: true})
								k.Text(c.Key("sub"), d.tr(m.sub), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true})
							})
							check := ui.Row(c.Key("check")).Size(18, 18).Radius(9).Center().Shrink(0).AccessHidden(true)
							if selected {
								check.Background(k.Color("accent-500"))
								check.Children(func() {
									ui.Text(c.Key("mark"), "✓").FontSize(11).FontWeight(700).TextColor(k.Color("text-white"))
								})
							} else {
								check.Border(1.5, k.Color("border-button-default"))
							}
						})
					})
				})
				if card.Clicked() && !logicBusy && !selected {
					cfg.Desktop.ColorMode = m.id
					changed = true
				}
			}
		})
	})

	// 2. Tray icon visual grid section.
	activeTray := cfg.Desktop.TrayIcon
	if !config.IsValidTrayIcon(activeTray) {
		activeTray = config.DefaultTrayIcon
	}
	k.SettingsGroup(c.Key("tray-icon-group"), desktopkit.SettingsGroupProps{
		Title: d.tr("托盘图标"),
		Trailing: func() {
			d.trayIconActivePill(c.Key("active-pill"), k, activeTray)
		},
		Footer: d.tr("更改后立即生效，无需重启。"),
	}, func() {
		if d.trayIconGrid(c.Key("tray-icon"), k, &cfg.Desktop.TrayIcon, busy, logicBusy) {
			changed = true
		}
	})

	// 3. Window section.
	k.SettingsGroup(c.Key("window-group"), desktopkit.SettingsGroupProps{Title: d.tr("窗口")}, func() {
		framePending := d.windowFrame != nil && *d.windowFrame != cfg.Desktop.SystemWindowFrame
		var extra func()
		if framePending {
			extra = func() {
				settingsPill(c.Key("restart-pill"), k, d.tr("需重开窗口"), desktopkit.StatusWarning, false, false)
			}
		}
		k.SettingsRow(c.Key("system-window-frame"), desktopkit.SettingsRowProps{
			Label:       d.tr("使用系统原生边框"),
			Description: d.tr("关闭并重新打开主窗口后生效。"),
		}, extra, func() {
			if k.Switch(c, &cfg.Desktop.SystemWindowFrame, desktopkit.SwitchProps{
				Label:    d.tr("使用系统原生边框"),
				Disabled: busy,
			}).Changed() && !logicBusy {
				changed = true
			}
		})
	})

	return changed
}

func (d *viewState) trayIconActivePill(c *ui.Context, k desktopkit.Kit, active string) {
	ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(4, 10).Radius(999).
		Background(k.SubtleCardSurface()).Border(1, k.Color("border-button-default")).Shrink(0).AccessHidden(true).Children(func() {
		if src := trayIconPreviewSource(active, k.Dark); src != nil {
			sz := float32(15)
			if active == "glyph" {
				sz = 13
			}
			ui.Image(c.Key("img"), src).Size(sz, sz).Fit(ui.Contain)
		}
		k.Text(c.Key("name"), d.tr(trayIconOptionLabel(active)), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true})
	})
}

// trayIconPicker renders a titled tray icon selector for composite groups (e.g. demo view).
func (d *viewState) trayIconPicker(c *ui.Context, k desktopkit.Kit, current *string, busy, logicBusy bool) bool {
	active := *current
	if !config.IsValidTrayIcon(active) {
		active = config.DefaultTrayIcon
	}
	changed := false
	ui.Column(c).FillWidth().Padding(14, 16, 16, 16).Gap(12).MinWidth(0).Children(func() {
		ui.Row(c.Key("head")).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Wrap().MinWidth(0).Children(func() {
			ui.Column(c.Key("text")).Grow(1).MinWidth(180).Gap(2).Children(func() {
				k.Text(c.Key("label"), d.tr("托盘图标"), desktopkit.TextProps{Emphasized: true})
				k.Text(c.Key("desc"), d.tr("更改后立即生效，无需重启。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			})
			d.trayIconActivePill(c.Key("active-pill"), k, active)
		})
		if d.trayIconGridItems(c.Key("grid"), k, current, busy, logicBusy) {
			changed = true
		}
	})
	return changed
}

// trayIconGrid renders the padded 10-item tray icon grid directly inside its own SettingsGroup.
func (d *viewState) trayIconGrid(c *ui.Context, k desktopkit.Kit, current *string, busy, logicBusy bool) bool {
	changed := false
	ui.Box(c).FillWidth().Padding(14, 16).MinWidth(0).Children(func() {
		if d.trayIconGridItems(c.Key("grid"), k, current, busy, logicBusy) {
			changed = true
		}
	})
	return changed
}

// trayIconGridItems renders the 10-item responsive grid (9 pixel cats + stacked cards).
func (d *viewState) trayIconGridItems(c *ui.Context, k desktopkit.Kit, current *string, busy, logicBusy bool) bool {
	changed := false
	active := *current
	if !config.IsValidTrayIcon(active) {
		active = config.DefaultTrayIcon
	}
	ui.Row(c).Wrap().Gap(8).MinWidth(0).Children(func() {
			for _, opt := range trayIconOptions {
				selected := active == opt.id
				tile := ui.ButtonBase(c.Key("opt-" + opt.id)).
					Role(ui.RoleToggleButton).
					Label(d.tr(opt.label)).
					Checked(selected).
					Selected(selected).
					Disabled(busy).
					Basis(116).Grow(1).MinWidth(104).
					Padding(10, 8, 9, 8).Radius(10).
					FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)

				bg := k.SubtleCardSurface()
				borderCol := k.Color("border-button-default")
				var borderW float32 = 1.5
				if selected {
					if k.Dark {
						bg = k.SubtleCardSurface().MixOklab(k.Color("accent-500"), .16)
					} else {
						bg = k.Color("accent-50")
					}
					borderCol = k.Color("accent-500")
				} else if tile.Hovered() && !busy {
					borderCol = k.Color("border-button-hover")
				}
				tile.Background(bg).Border(borderW, borderCol)

				stageBg := k.Color("background-primary-default")
				if k.Dark {
					stageBg = k.Color("background-secondary-default")
				}
				stageBorder := k.Color("border-button-default")
				if selected {
					stageBorder = stageBg.MixOklab(k.Color("accent-500"), .35)
				}

				tile.Children(func() {
					ui.Column(c.Key("inner")).FillWidth().AlignItems(ui.Center).Gap(7).MinWidth(0).AccessHidden(true).Children(func() {
						ui.Row(c.Key("stage")).Size(44, 44).Radius(10).Center().Background(stageBg).Border(1, stageBorder).Children(func() {
							if src := trayIconPreviewSource(opt.id, k.Dark); src != nil {
								sz := float32(30)
								if opt.id == "glyph" {
									sz = 22
								}
								ui.Image(c.Key("img"), src).Size(sz, sz).Fit(ui.Contain)
							}
						})
						ui.Row(c.Key("meta")).AlignItems(ui.Center).Justify(ui.Center).Gap(4).MinWidth(0).Children(func() {
							if selected {
								ui.Row(c.Key("check")).Size(13, 13).Radius(7).Center().Shrink(0).Background(k.Color("accent-500")).Children(func() {
									ui.Text(c.Key("mark"), "✓").FontSize(8.5).FontWeight(700).TextColor(k.Color("text-white"))
								})
							}
							tone := desktopkit.ToneSecondary
							if selected {
								tone = desktopkit.TonePrimary
							}
							k.Text(c.Key("name"), d.tr(opt.label), desktopkit.TextProps{
								Role:       desktopkit.RoleCaption,
								Emphasized: selected,
								Tone:       tone,
								Truncate:   true,
							})
						})
					})
				})

				if tile.Clicked() && !logicBusy && !selected {
					*current = opt.id
					changed = true
				}
			}
		})
	return changed
}

// themeMiniPreview draws a crisp miniature BoardUI split-window preview inside each theme card.
func themeMiniPreview(c *ui.Context, kind string) {
	lightSide, lightBorder, lightMain, lightBar, lightAccent, lightCard, lightCardBorder :=
		ui.RGB(242, 242, 245), ui.RGB(226, 226, 231), ui.RGB(255, 255, 255), ui.RGB(212, 212, 220), ui.RGB(43, 127, 255), ui.RGB(247, 247, 250), ui.RGB(229, 229, 234)
	darkSide, darkBorder, darkMain, darkBar, darkAccent, darkCard, darkCardBorder :=
		ui.RGB(20, 20, 23), ui.RGB(43, 43, 50), ui.RGB(30, 30, 34), ui.RGB(59, 59, 68), ui.RGB(77, 160, 255), ui.RGB(39, 39, 45), ui.RGB(53, 53, 61)

	dots := func(key string, dotCol ui.Color, count int) {
		ui.Row(c.Key(key)).Gap(3).Margin(0, 0, 2, 0).Children(func() {
			for i := 0; i < count; i++ {
				ui.Box(c.Key(i)).Size(4, 4).Radius(2).Background(dotCol)
			}
		})
	}
	pane := func(key string, dark, withSide bool) {
		sideBg, sideBdr, mainBg, barCol, accCol, cardBg, cardBdr := lightSide, lightBorder, lightMain, lightBar, lightAccent, lightCard, lightCardBorder
		dotCol := ui.RGBA(136, 136, 136, .45)
		if dark {
			sideBg, sideBdr, mainBg, barCol, accCol, cardBg, cardBdr = darkSide, darkBorder, darkMain, darkBar, darkAccent, darkCard, darkCardBorder
			dotCol = ui.RGBA(120, 120, 128, .45)
		}
		ui.Row(c.Key(key)).Grow(1).FillHeight().MinWidth(0).Children(func() {
			if withSide {
				ui.Column(c.Key("side")).Width(42).FillHeight().Padding(6, 5).Gap(4).Background(sideBg).
					Border(0, sideBdr).Children(func() {
					dots("dots", dotCol, 3)
					ui.Box(c.Key("b1")).Height(5).FillWidth().Radius(2).Background(accCol)
					ui.Box(c.Key("b2")).Height(5).Width(24).Radius(2).Background(barCol)
					ui.Box(c.Key("b3")).Height(5).Width(18).Radius(2).Background(barCol)
				})
				ui.Box(c.Key("sep")).Width(1).FillHeight().Background(sideBdr)
			}
			ui.Column(c.Key("main")).Grow(1).FillHeight().Padding(7, 6).Background(mainBg).MinWidth(0).Children(func() {
				ui.Column(c.Key("card")).Grow(1).FillWidth().Padding(5).Gap(4).Radius(4).Background(cardBg).Border(1, cardBdr).Children(func() {
					if withSide {
						ui.Box(c.Key("c1")).Height(5).Width(42).Radius(2).Background(barCol)
						ui.Box(c.Key("c2")).Height(5).FillWidth().Radius(2).Background(barCol)
						ui.Box(c.Key("c3")).Height(5).Width(30).Radius(2).Background(barCol)
					} else {
						ui.Box(c.Key("c1")).Height(5).Width(36).Radius(2).Background(accCol)
						ui.Box(c.Key("c2")).Height(5).FillWidth().Radius(2).Background(barCol)
					}
				})
			})
		})
	}

	ui.Row(c).FillWidth().Height(74).Radius(7).Clip().Border(1, ui.RGBA(128, 128, 140, .24)).AccessHidden(true).Children(func() {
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
