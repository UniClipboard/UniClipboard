package desktopui

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func (d *viewState) syncCompatibilityBadge(v device) (desktopkit.StatusTone, string, bool) {
	if v.syncCompatibility == nil {
		return desktopkit.StatusNeutral, "", false
	}
	switch v.syncCompatibility.Status {
	case engineapi.SyncCompatibilityUpdatePeer:
		return desktopkit.StatusWarning, d.tr("请在对端检查更新"), true
	case engineapi.SyncCompatibilityUpdateLocal:
		return desktopkit.StatusInfo, d.tr("请在本机检查更新"), true
	default:
		return desktopkit.StatusNeutral, "", false
	}
}

func (d *viewState) deviceUpgradeBadge(k desktopkit.Kit, tone desktopkit.StatusTone, tooltip string) {
	_, fg, _ := statusPillColors(k, tone)
	ui.Row().Key("upgrade-badge").Tooltip(tooltip).AccessHidden(true).Style(
		s.Width(18), s.Height(18),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		animatedUpgradeArrow(k, 15, fg)
	})
}

func animatedUpgradeArrow(k desktopkit.Kit, size float32, color s.Color) {
	offsetY := ui.NewSignal(float32(0))
	var start time.Time
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if ui.Current().Preferences().ReduceMotion {
			offsetY.Set(0)
			return false
		}
		if start.IsZero() {
			start = f.Now
		}
		elapsed := f.Now.Sub(start).Seconds()
		offsetY.Set(upgradeFloatOffset(elapsed))
		return true
	})
	if ui.Current().Preferences().ReduceMotion {
		loop.Stop()
	}
	ui.Box().Key("upgrade-arrow").AccessHidden(true).Style(
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		ui.LivePose(func() s.Transform {
			return s.Transform{Y: offsetY.Get()}
		}),
	).Children(func() {
		k.Icon(desktopkit.IconUpdate, size).Style(s.TextColor(color))
	})
}

func upgradeFloatOffset(elapsedSec float64) float32 {
	const period = 2.4
	phase := math.Mod(elapsedSec, period) / period
	switch {
	case phase < 0.40:
		t := phase / 0.40
		return float32(0.8 - 2.8*math.Sin(t*math.Pi/2))
	case phase < 0.58:
		t := (phase - 0.40) / 0.18
		return float32(-2.0 + 2.8*t)
	case phase < 0.72:
		t := (phase - 0.58) / 0.14
		return float32(0.8 - 1.8*math.Sin(t*math.Pi/2))
	case phase < 0.86:
		t := (phase - 0.72) / 0.14
		return float32(-1.0 + 1.8*t)
	default:
		return 0.8
	}
}

func (d *viewState) deviceCompatPillAndPopover(k desktopkit.Kit, v *device) {
	if v == nil || v.syncCompatibility == nil {
		return
	}
	tone, tip, ok := d.syncCompatibilityBadge(*v)
	if !ok {
		return
	}

	isPeer := v.syncCompatibility.Status == engineapi.SyncCompatibilityUpdatePeer
	pillLabel := d.tr("建议更新本机")
	if isPeer {
		pillLabel = d.tr("建议更新对端")
	}

	bg, fg, _ := statusPillColors(k, tone)
	border := fg.Alpha(0.32)

	pill := ui.ButtonBase().Key("compat-pill").Label(pillLabel).Tooltip(tip).Style(
		s.Height(22), s.Padding(0, 8), s.Radius(11), s.Gap(4),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Background(bg), s.BorderWidth(1), s.BorderColor(border),
	).FocusRingColor(k.Color("border-focus-ring"))
	pill.Children(func() {
		animatedUpgradeArrow(k, 11, fg)
		k.Text(pillLabel, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Key("lbl").Style(s.TextColor(fg), s.SingleLine(true))
		k.Icon(desktopkit.IconChevronDown, 10).Key("chev").Style(s.TextColor(fg.Alpha(0.8)))
	})
	pill.OnClick(func() {
		defer d.publishView()
		if d.compatPopoverDeviceID == v.id {
			d.compatPopoverDeviceID = ""
		} else {
			d.compatPopoverDeviceID = v.id
		}
	})

	if d.compatPopoverDeviceID == v.id {
		d.renderDeviceCompatPopover(k, v, pill, tone, isPeer)
	}
}

func (d *viewState) renderDeviceCompatPopover(
	k desktopkit.Kit,
	v *device,
	anchor ui.Element,
	tone desktopkit.StatusTone,
	isPeer bool,
) {
	title := d.tr("请在本机检查更新")
	desc := d.tr("对端版本更新，建议升级本机。")
	actionLabel := d.tr("检查本机更新")
	if isPeer {
		title = d.tr("请在对端检查更新")
		desc = fmt.Sprintf(d.tr("在「%s」打开 设置 → 检查更新"), v.displayName())
		actionLabel = d.tr("重新检测")
	}

	var timeLabel string
	if info := v.syncCompatibility; info != nil && info.PeerVersionCached && info.PeerVersionObservedMS > 0 {
		seen := time.UnixMilli(info.PeerVersionObservedMS).Local().Format("15:04")
		timeLabel = fmt.Sprintf(d.tr("上次确认 %s"), seen)
	}

	bg, fg, _ := statusPillColors(k, tone)
	cardBg := deviceCardBg(k)
	cardBorder := k.Color("border-button-hover")

	ui.Overlay(func() {
		ui.Box().Key("compat-backdrop").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		).OnClick(func() {
			d.compatPopoverDeviceID = ""
			d.publishView()
		})
	})

	ui.AttachTo(anchor, ui.Placement{
		Side:       ui.SideBottom,
		Align:      s.Start,
		Offset:     8,
		EdgeMargin: 8,
	}, func(panel ui.Element) {
		panel.Key("compat-popover").Role(ui.RoleDialog).Label(title).
			OverlayShortcut(0, ui.KeyEscape, func() {
				d.compatPopoverDeviceID = ""
				d.publishView()
			}).Style(
			s.Width(264), s.Padding(12, 14), s.Radius(11), s.Gap(10),
			s.Background(cardBg), s.BorderWidth(1), s.BorderColor(cardBorder),
			s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: k.Color("shadow-dropdown-0")}),
		).Children(func() {
			ui.Row().Key("head").Style(s.Gap(9), s.Align(s.Start)).Children(func() {
				ui.Row().Key("icon").Style(
					s.Width(24), s.Height(24), s.Radius(7),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					s.Background(bg),
				).AccessHidden(true).Children(func() {
					k.Icon(desktopkit.IconUpdate, 13).Style(s.TextColor(fg))
				})
				ui.Column().Key("copy").Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
					k.Text(title, desktopkit.TextProps{Role: desktopkit.RoleBody, Emphasized: true}).Key("title")
					k.Text(desc, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("desc")
				})
			})

			ui.Box().Key("sep").Style(s.Height(1), s.Width(s.Fill), s.Background(k.Color("separator-border")))

			ui.Row().Key("foot").Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				if timeLabel != "" {
					k.Text(timeLabel, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary}).Key("time").Style(s.SingleLine(true))
				} else {
					ui.Spacer()
				}
				variant := desktopkit.Standard
				if !isPeer {
					variant = desktopkit.Primary
				}
				k.Button(actionLabel, desktopkit.ButtonProps{
					Variant: variant,
					Size:    desktopkit.SizeSmall,
				}).Key("action").OnClick(func() {
					d.compatPopoverDeviceID = ""
					if isPeer {
						d.refreshLiveDevices(v.id)
					} else {
						d.openLocalUpdateCheck()
					}
					d.publishView()
				})
			})
		})
	})
}

func (d *viewState) openLocalUpdateCheck() {
	d.settings.SetValue("about")
	d.switchWorkspace("settings")
	var status UpdateStatus
	if d.about.updateRead != nil {
		status = d.about.updateRead()
	}
	isExternalOwner := status.Owner != "" && status.Owner != "direct" && status.Owner != "portable"
	if !d.live.busy && !d.about.updateChecking {
		d.triggerAboutUpdateCheck(status, isExternalOwner)
	}
}
