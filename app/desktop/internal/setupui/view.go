// Package setupui renders the BoardUI v2 first-install setup and offline v1 migration flow.
package setupui

import (
	"runtime"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

type ShortcutHints struct {
	Panel, Next, Paste, Accept string
}

type Model struct {
	Shortcuts                                                          ShortcutHints
	Colors                                                             *boardui.ColorTheme
	Toasts                                                             *desktopkit.ToastStore
	WindowControls                                                     func()
	LeadingWindowControls                                              func()
	DecorateRoot                                                       func(ui.Element)
	Stage, Source, Error, Language                                     string
	Detecting, Found, PendingStart, Entering                           bool
	MigrationPromptOpen                                                bool
	AccessibilityGranted, AccessibilityGuiding, AccessibilityDismissed bool
	Progress                                                           desktopmodel.MigrationProgress
	Report                                                             desktopmodel.MigrationReport
}

type Fields struct {
	Passphrase string
	editor     *ui.Signal[string]
}

func (f *Fields) clear() {
	f.Passphrase = ""
	if f.editor != nil {
		f.editor.Set("")
	}
}

type Actions struct {
	Begin, Redetect, Pick, Start, Unlock, Stop, Enter       func()
	ConfirmMigration, SkipMigration, DismissMigrationPrompt func()
	StartAccessibilityGuide, SkipAccessibility              func()
}

var brandLogoSVG = sync.OnceValue(func() *ui.SVG {
	return ui.MustParseSVG(appicons.LogoSVG)
})

const compactBreakpoint float32 = 700

// macCaptionBand returns the native macOS traffic-light top band height when
// setup owns the window chrome directly (TitleBarHidden on macOS).
func macCaptionBand(c *ui.Context) float32 {
	bar := c.TitleBar().Get()
	if runtime.GOOS == "darwin" && bar.Left > 0 {
		return max(bar.Height, 44)
	}
	return 0
}

// Render is shared by the live Desktop setup flow and software-view acceptance.
func Render(m Model, fields *Fields, a Actions) {
	render(func() Model { return m }, fields, a)
}

func render(read func() Model, fields *Fields, a Actions) {
	c := ui.Current()
	initial := read()
	editor := ui.NewSignal(fields.Passphrase)
	fields.editor = editor
	ui.OnCleanup(func() {
		if fields.editor == editor {
			fields.clear()
			fields.editor = nil
		}
	})
	captionBand := func() float32 {
		native := macCaptionBand(c)
		if initial.LeadingWindowControls != nil {
			return max(native, 40)
		}
		if initial.WindowControls != nil {
			return 40
		}
		return native
	}
	layout := func() (bool, float32) {
		w := c.Size().Get().Width
		return w > 0 && w < compactBreakpoint, captionBand()
	}
	tour := &welcomeTourState{}
	migration := &migVisualState{}
	type appearance struct {
		dark     bool
		colors   *boardui.ColorTheme
		language string
	}
	ui.DynamicOn(func() appearance {
		m := read()
		return appearance{c.Theme().Dark, m.Colors, m.Language}
	}, func(theme appearance) {
		k := desktopkit.Kit{Dark: theme.dark, Colors: theme.colors}
		tr := func(text string) string { return i18n.Translate(theme.language, text) }
		root := k.UiRoot(func() {
			type pane struct {
				name      string
				compact   bool
				topBand   float32
				shortcuts ShortcutHints
			}
			ui.DynamicOn(func() pane {
				name := read().Stage
				if name != "welcome" && name != "accessibility" {
					name = "migration"
				}
				compact, topBand := layout()
				return pane{name, compact, topBand, read().Shortcuts}
			}, func(view pane) {
				switch view.name {
				case "welcome":
					renderWelcome(k, read, a, tr, view.compact, view.topBand, tour)
				case "accessibility":
					renderAccessibility(k, read, a, tr, view.compact, view.topBand)
				default:
					renderMigration(k, read, fields, a, tr, view.compact, view.topBand, migration)
				}
			})
			if initial.LeadingWindowControls != nil {
				ui.Row().Key("setup-caption").
					Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(captionBand), style.Padding(0, 0, 0, 8), style.Align(style.Center)).
					DragWindow().Children(func() {
					initial.LeadingWindowControls()
					ui.Spacer()
					if initial.WindowControls != nil {
						initial.WindowControls()
					}
				})
			} else if initial.WindowControls != nil {
				ui.Row().Key("setup-caption").
					Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(captionBand), style.Align(style.Center), style.Justify(style.End)).
					DragWindow().Children(initial.WindowControls)
			}
			if initial.Toasts != nil {
				k.Toaster(initial.Toasts, desktopkit.ToasterProps{
					Position:   desktopkit.ToastTopCenter,
					Label:      tr("通知"),
					CloseLabel: tr("关闭提示"),
				})
			}
		})
		if initial.DecorateRoot != nil {
			initial.DecorateRoot(root)
		}
	})
}

type setupColors struct {
	workspace        style.Color
	sidebar          style.Color
	card             style.Color
	cardSubtle       style.Color
	inset            style.Color
	sep              style.Color
	cardBorder       style.Color
	activeStepBg     style.Color
	activeStepBorder style.Color
	textSub          style.Color
	textMuted        style.Color
	accentSoft       style.Color
	accentEdge       style.Color
	accentInk        style.Color
	okBg             style.Color
	okFg             style.Color
	okDot            style.Color
	okEdge           style.Color
	warnBg           style.Color
	warnPillBg       style.Color
	warnFg           style.Color
	warnBody         style.Color
	warnEdge         style.Color
	errBg            style.Color
	errFg            style.Color
	errEdge          style.Color
	shadowCard       style.Color
	shadowFloat      style.Color
}

func paletteFor(k desktopkit.Kit) setupColors {
	if k.Dark {
		return setupColors{
			workspace:        k.WorkspaceSurface(),
			sidebar:          k.Color("background-secondary-default"),
			card:             k.CardSurface(),
			cardSubtle:       k.Color("background-secondary-default").MixOklab(k.CardSurface(), .45),
			inset:            style.RGB(24, 24, 29),
			sep:              style.RGBA(255, 255, 255, .085),
			cardBorder:       style.RGBA(255, 255, 255, .105),
			activeStepBg:     style.RGBA(255, 255, 255, .08),
			activeStepBorder: style.RGBA(255, 255, 255, .14),
			textSub:          style.RGB(172, 174, 184),
			textMuted:        style.RGB(134, 136, 148),
			accentSoft:       style.RGBA(43, 127, 255, .16),
			accentEdge:       style.RGBA(77, 160, 255, .36),
			accentInk:        style.RGB(124, 184, 255),
			okBg:             style.RGBA(94, 165, 0, .20),
			okFg:             style.RGB(163, 230, 53),
			okDot:            style.RGB(132, 204, 22),
			okEdge:           style.RGBA(132, 204, 22, .34),
			warnBg:           style.RGBA(245, 158, 11, .11),
			warnPillBg:       style.RGBA(245, 158, 11, .20),
			warnFg:           style.RGB(251, 191, 36),
			warnBody:         style.RGB(228, 200, 140),
			warnEdge:         style.RGBA(245, 158, 11, .28),
			errBg:            style.RGBA(244, 63, 94, .14),
			errFg:            style.RGB(253, 164, 175),
			errEdge:          style.RGBA(244, 63, 94, .32),
			shadowCard:       style.RGBA(0, 0, 0, .28),
			shadowFloat:      style.RGBA(0, 0, 0, .44),
		}
	}
	return setupColors{
		workspace:        k.WorkspaceSurface(),
		sidebar:          k.Color("background-secondary-default"),
		card:             k.CardSurface(),
		cardSubtle:       style.RGB(247, 247, 249),
		inset:            style.RGB(241, 241, 245),
		sep:              style.RGB(234, 234, 239),
		cardBorder:       style.RGB(226, 226, 232),
		activeStepBg:     k.CardSurface(),
		activeStepBorder: style.RGB(222, 222, 229),
		textSub:          style.RGB(96, 96, 108),
		textMuted:        style.RGB(124, 124, 136),
		accentSoft:       style.RGB(240, 246, 255),
		accentEdge:       style.RGB(191, 216, 255),
		accentInk:        style.RGB(21, 93, 252),
		okBg:             style.RGB(234, 249, 208),
		okFg:             style.RGB(47, 87, 0),
		okDot:            style.RGB(94, 165, 0),
		okEdge:           style.RGB(197, 232, 142),
		warnBg:           style.RGB(255, 251, 235),
		warnPillBg:       style.RGB(254, 243, 199),
		warnFg:           style.RGB(146, 64, 14),
		warnBody:         style.RGB(120, 53, 15),
		warnEdge:         style.RGB(253, 230, 138),
		errBg:            style.RGB(255, 241, 242),
		errFg:            style.RGB(190, 18, 60),
		errEdge:          style.RGB(254, 205, 211),
		shadowCard:       style.RGBA(0, 0, 0, .04),
		shadowFloat:      style.RGBA(0, 0, 0, .09),
	}
}

func brandLogo(k desktopkit.Kit, size, radius float32, elevated bool) ui.Element {
	bg := style.RGB(17, 18, 21)
	rim := style.RGBA(0, 0, 0, .10)
	if k.Dark {
		bg = style.RGB(24, 25, 31)
		rim = style.RGBA(255, 255, 255, .16)
	}
	box := ui.Box().Style(style.Width(size), style.Height(size), style.Radius(radius), style.Overflow(style.Clip), style.NoShrink(true), style.Background(bg), style.BorderWidth(1), style.BorderColor(rim))
	if elevated {
		shadow := style.RGBA(0, 0, 0, .14)
		if k.Dark {
			shadow = style.RGBA(0, 0, 0, .42)
		}
		box.Draw(func(pt *ui.Painter, rc ui.Rect) {
			pt.Shadow(rc, radius, 0, 6, 18, 0, shadow)
		})
	}
	box.Children(func() {
		ui.Image(brandLogoSVG()).Fit(ui.Contain).Style(style.Width(size), style.Height(size)).AccessHidden(true)
	})
	return box
}

type pillTone int

const (
	pillNeutral pillTone = iota
	pillPositive
	pillInfo
	pillWarning
	pillError
)

func statusPill(k desktopkit.Kit, p setupColors, tone pillTone, label string, dot bool) {
	bg, fg, dotCol := k.Color("background-tertiary-default"), p.textSub, p.textMuted
	if k.Dark {
		bg = style.RGBA(255, 255, 255, .09)
	}
	switch tone {
	case pillPositive:
		bg, fg, dotCol = p.okBg, p.okFg, p.okDot
	case pillInfo:
		bg, fg, dotCol = p.accentSoft, p.accentInk, k.Color("accent-500")
	case pillWarning:
		bg, fg, dotCol = p.warnPillBg, p.warnFg, p.warnFg
	case pillError:
		bg, fg, dotCol = p.errBg, p.errFg, p.errFg
	}

	ui.Row().Style(style.Height(22), style.Padding(0, 8, 0, 8), style.Radius(11), style.Gap(5), style.Align(style.Center), style.NoShrink(true), style.Background(bg)).Children(func() {
		if dot {

			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dotCol), style.NoShrink(true)).AccessHidden(true)
		}
		k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Style(style.FontSize(11)).Style(style.TextColor(fg)).Style(style.NoWrap(true))
	})
}

func iconTile(k desktopkit.Kit, size, radius float32, bg, fg style.Color, icon desktopkit.IconName, iconSize float32) {
	ui.Box().Style(style.Width(size), style.Height(size), style.Radius(radius), style.Background(bg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
		k.Icon(icon, iconSize).Style(style.TextColor(fg))
	})
}

func actionButton(k desktopkit.Kit, key, label string, variant desktopkit.ButtonVariant, size desktopkit.ControlSize, disabled, busy bool, action func()) ui.Element {
	kitSize := size
	if variant != desktopkit.Link && size == desktopkit.SizeMedium {
		// Use compact 32px BoardUI small geometry in setup toolbars/footers so
		// buttons stay in proportion with 12-13px desktop dialog copy.
		kitSize = desktopkit.SizeSmall
	}

	b := k.Button(label, desktopkit.ButtonProps{
		Variant:  variant,
		Size:     kitSize,
		Disabled: disabled || action == nil,
		Busy:     busy,
	}).Key(key)
	if variant != desktopkit.Link {
		switch size {
		case desktopkit.SizeLarge:
			b.Style(style.MinWidth(148), style.Height(38), style.Radius(9), style.Justify(style.Center))
		case desktopkit.SizeMedium:
			b.Style(style.MinWidth(92), style.Justify(style.Center))
		}
	}
	if action != nil && !disabled && !busy {
		b.OnClick(action)
	}
	return b
}
