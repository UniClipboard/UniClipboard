package desktopui

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// SetNotificationActions binds host-owned passive notification status reading,
// opening OS notification settings, and sending an explicit test notification.
// Call on the view thread. Callbacks run on independent workers.
func (s *Desktop) SetNotificationActions(
	read func(context.Context) (string, error),
	open func(context.Context) error,
	sendTest func(context.Context) error,
) {
	s.d.notifications.Hide()
	s.d.notifications = notifications.PermissionSession{
		Read: read, Open: open, SendTest: sendTest,
		Status: "unknown",
	}
	s.d.rebindSettingsPage("notifications")
}

func (d *viewState) openNotificationSystemSettings(now time.Time) {
	d.notifications.OpenSettings(now, func(err error) {
		opts := desktopkit.ToastOptions{ID: "notif-perm-open"}
		if err != nil {
			d.toastError(d.tr("无法打开系统通知设置，请手动在系统设置中查看。"), opts)
			return
		}
		d.toastInfo(d.tr("已请求打开系统通知设置。调整后请点击刷新查看最新状态。"), opts)
	})
}

func (d *viewState) sendTestNotification(now time.Time) {
	d.notifications.Test(now, func(err error) {
		opts := desktopkit.ToastOptions{ID: "notif-test"}
		switch {
		case errors.Is(err, errors.ErrUnsupported):
			d.toastWarning(d.tr("当前运行环境不支持系统通知。"), opts)
		case err != nil:
			d.toastWarning(d.tr("测试通知发送失败，请检查系统通知权限后重试。"), opts)
		default:
			d.toastSuccess(d.tr("已发送测试通知。"), opts)
		}
	})
}

func (d *viewState) delayedActionBusy(now, startedAt time.Time, active bool) bool {
	c := ui.Current()
	if !active || startedAt.IsZero() {
		return false
	}
	elapsed := now.Sub(startedAt)
	if elapsed >= foregroundLoadingIndicatorDelay {
		return true
	}

	ui.OnCleanup(c.After(foregroundLoadingIndicatorDelay-elapsed, d.publishView))
	return false
}

func (d *viewState) notificationSettingsContent(k desktopkit.Kit, cfg *config.Config, save func()) {
	c := ui.Current()
	l := d.live
	s := &d.notifications
	now := c.Now()
	masterOn := cfg.Desktop.Notifications.EnabledOrDefault()
	pairingOn := cfg.Desktop.Notifications.DevicePairing == nil || *cfg.Desktop.Notifications.DevicePairing

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("通知开关")}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("系统通知"),
			Description: d.tr("接收来自 Unic 的系统级桌面通知。关闭后仍会在应用内保留红点提醒。"),
		}, nil, func() {
			val := masterOn
			k.Switch(settingsValue(val, func(next bool) {
				if l.busy {
					return
				}
				val = next
				v := val
				cfg.Desktop.Notifications.Enabled = &v
				save()
			}), desktopkit.SwitchProps{Label: d.tr("系统通知"), Disabled: l.showBusy()})
		}).Key("notif-enabled")
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("新设备配对与路径请求"),
			Description: d.tr("有新设备请求加入或新增同步路径时发送系统通知。"),
			Dim:         !masterOn,
		}, nil, func() {
			val := pairingOn
			k.Switch(settingsValue(val, func(next bool) {
				if l.busy {
					return
				}
				val = next
				v := val
				cfg.Desktop.Notifications.DevicePairing = &v
				save()
			}), desktopkit.SwitchProps{Label: d.tr("新设备配对与路径请求"), Disabled: l.showBusy() || !masterOn})
		}).Key("notif-device-pairing")
	}).Key("notification-switches")

	label := d.tr("状态未知")
	tone := desktopkit.StatusNeutral
	footer := d.tr("如在系统设置中更改了通知权限，请点击刷新以更新状态。")
	switch s.Status {
	case "granted":
		label = d.tr("已授权")
		tone = desktopkit.StatusPositive
	case "supported":
		label = d.tr("可用")
		tone = desktopkit.StatusPositive
	case "not_determined":
		label = d.tr("尚未授权")
		tone = desktopkit.StatusNeutral
	case "denied":
		label = d.tr("未授权")
		tone = desktopkit.StatusWarning
		footer = d.tr("系统已关闭本应用通知权限，请在系统设置中重新允许。")
	case "unsupported":
		label = d.tr("当前环境不支持")
		footer = d.tr("仅打包后的桌面应用支持系统通知；应用内红点与弹窗指引仍会正常显示。")
	}

	unsupported := s.Status == "unsupported"
	showPill := s.Loaded || d.delayedActionBusy(now, s.FirstReadAt, s.Loading)
	refreshBusy := d.delayedActionBusy(now, s.ManualReadAt, s.Loading)
	openBusy := d.delayedActionBusy(now, s.OpeningAt, s.Opening)
	testBusy := d.delayedActionBusy(now, s.TestingAt, s.Testing)

	openVariant := desktopkit.Standard
	if s.Status == "denied" {
		openVariant = desktopkit.Primary
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:  d.tr("系统通知权限"),
		Footer: footer,
		Trailing: func() {
			if showPill {
				settingsPill(k, label, tone, true, false)
			}
			k.Button(d.tr("刷新"), desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconRetry,
				Label:    d.tr("刷新权限状态"),
				Tooltip:  d.tr("刷新权限状态"),
				Disabled: s.Read == nil,
				Busy:     refreshBusy,
			}).Key("refresh").OnClick(func() {
				defer d.publishView()
				s.Refresh(c.Now())
			})
		},
	}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("系统通知设置"),
			Description: d.tr("前往系统设置管理本应用的通知权限与提醒方式。"),
			Dim:         unsupported,
		}, nil, func() {
			k.Button(d.tr("打开系统设置"), desktopkit.ButtonProps{
				Variant:  openVariant,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconSettings,
				Disabled: unsupported || s.Open == nil,
				Busy:     openBusy,
			}).Key("open-settings").OnClick(func() {
				defer d.publishView()
				d.openNotificationSystemSettings(c.Now())
			})
		}).Key("notif-open-settings")
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("测试通知"),
			Description: d.tr("发送一条测试通知，验证通知送达或触发首次系统授权。"),
			Dim:         unsupported,
		}, nil, func() {
			k.Button(d.tr("发送测试通知"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconSend,
				Disabled: unsupported || s.SendTest == nil,
				Busy:     testBusy,
			}).Key("test").OnClick(func() {
				defer d.publishView()
				d.sendTestNotification(c.Now())
			})
		}).Key("notif-send-test")
	}).Key("notification-permissions")
}
