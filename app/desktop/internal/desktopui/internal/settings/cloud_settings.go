package settings

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cloud"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

func (d *Page) showCloudBusy() bool {
	c := d.sessions.Cloud
	return c.Busy() && (c.BusySince.IsZero() || time.Since(c.BusySince) >= desktopkit.LazyLoadDelay)
}

func (d *Page) cloudBusyLabel() string {
	switch d.sessions.Cloud.Operation {
	case cloud.Login:
		return d.tr("等待浏览器登录…")
	case cloud.Provision:
		return d.tr("正在配置中转…")
	case cloud.Logout:
		return d.tr("正在退出…")
	}
	return ""
}

func (d *Page) cloudError() string {
	if d.sessions.Cloud.Failed == cloud.Logout {
		return d.tr("操作失败")
	}
	if d.sessions.Cloud.Failed == cloud.Provision {
		return fmt.Sprintf(d.tr("配置中转失败：%v"), d.sessions.Cloud.Err)
	}
	return fmt.Sprintf(d.tr("登录失败：%v"), d.sessions.Cloud.Err)
}

func (d *Page) cloudUsageError() string {
	if d.sessions.Cloud.UsageLoaded() {
		return d.tr("无法连接到云服务，当前显示上次缓存的用量快照。")
	}
	return d.tr("暂无法获取混合中转用量，请稍后重试。")
}

type relayUsageSummary struct {
	pct        float64
	remaining  int64
	level      cloud.Level
	pctLabel   string
	resetText  string
	maxBytes   int64
	tierLabel  string
	updateText string
}

func (d *Page) relayUsageMetrics() relayUsageSummary {
	u := d.sessions.Cloud.Usage
	quota := d.sessions.Cloud.Quota()
	pct := quota.Percent
	pctLabel := fmt.Sprintf("%.1f%%", pct)
	if pct > 0 && pct < 1 {
		pctLabel = "<1%"
	} else if pct == float64(int(pct)) {
		pctLabel = fmt.Sprintf("%d%%", int(pct))
	}
	resetText := "—"
	if raw := strings.TrimSpace(u.PeriodEnd); raw != "" {
		if ts, err := time.Parse(time.RFC3339, raw); err == nil {
			lt := ts.In(time.Local)
			if strings.HasPrefix(strings.ToLower(d.host.Language()), "zh") || d.host.Language() == "" {
				resetText = fmt.Sprintf("%d 月 %d 日 %02d:%02d", int(lt.Month()), lt.Day(), lt.Hour(), lt.Minute())
			} else {
				resetText = lt.Format("Jan 2, 15:04")
			}
		} else {
			resetText = raw
		}
	}
	tierLabel := ""
	switch strings.ToLower(strings.TrimSpace(u.Tier)) {
	case "", "default", "free":
		if strings.TrimSpace(u.Tier) != "" {
			tierLabel = "Free"
		}
	case "pro":
		tierLabel = "Pro"
	default:
		tierLabel = strings.TrimSpace(u.Tier)
	}
	updateText := d.tr("刚刚更新")
	if !d.sessions.Cloud.UsageFetchedAt.IsZero() {
		age := time.Since(d.sessions.Cloud.UsageFetchedAt)
		switch {
		case age < time.Minute:
			updateText = d.tr("刚刚更新")
		case age < time.Hour:
			updateText = fmt.Sprintf(d.tr("%d 分钟前更新"), int(age/time.Minute))
		default:
			updateText = fmt.Sprintf(d.tr("%d 小时前更新"), int(age/time.Hour))
		}
	}
	return relayUsageSummary{
		pct:        pct,
		remaining:  quota.Remaining,
		level:      quota.Level,
		pctLabel:   pctLabel,
		resetText:  resetText,
		maxBytes:   quota.MaxBytes,
		tierLabel:  tierLabel,
		updateText: updateText,
	}
}

func (d *Page) cloudSettingsContent(k desktopkit.Kit, cfg *form.Fields) {
	d.cloudAccountGroup(k)
	d.cloudServicesGroup(k, cfg)
}

func (d *Page) cloudAccountGroup(k desktopkit.Kit) {
	trailing := func() {
		switch {
		case d.showCloudBusy():

			settingsPill(k, d.cloudBusyLabel(), desktopkit.StatusWarning, true, false)
		case d.sessions.Cloud.SignedIn():

			settingsPill(k, d.tr("已登录"), desktopkit.StatusPositive, true, false)
		case d.sessions.Cloud.ReauthRequired():

			settingsPill(k, d.tr("需重新登录"), desktopkit.StatusWarning, true, false)
		default:

			settingsPill(k, d.tr("未登录"), desktopkit.StatusNeutral, false, false)
		}
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:    d.tr("账号"),
		Trailing: trailing,
	}, func() {
		switch {
		case d.sessions.Cloud.SignedIn():
			d.cloudSignedInRow(k)
		case d.sessions.Cloud.ReauthRequired():
			d.cloudReauthRow(k)
		default:
			d.cloudSignInRow(k)
		}

		if d.sessions.Cloud.Err != nil {
			settingsNoteRow(k, d.cloudError())
		}
	}).Key("cloud-account")
}

func (d *Page) cloudSignedInRow(k desktopkit.Kit) {
	var tierExtra func()
	if d.sessions.Cloud.UsageLoaded() {
		if tier := d.relayUsageMetrics().tierLabel; tier != "" {
			tierExtra = func() {
				settingsPill(k, tier, desktopkit.StatusInfo, false, false)
			}
		}
	}
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.sessions.Cloud.Label(),
		Description: d.tr("已连接，可使用云服务功能。"),
	}, tierExtra, func() {
		k.Button(d.tr("退出登录"), desktopkit.ButtonProps{
			Size:     desktopkit.SizeSmall,
			Variant:  desktopkit.Destructive,
			Disabled: d.host.ShowBusy() || d.showCloudBusy(),
		}).Key("cloud-logout").OnClick(func() {
			if d.host.Busy() || d.sessions.Cloud.Busy() {
				return
			}
			defer d.host.Publish()
			d.startCloud(cloud.Logout)
		})
	}).Key("cloud-user")
}

func (d *Page) cloudReauthRow(k desktopkit.Kit) {
	accountLabel := d.sessions.Cloud.Label()
	if accountLabel == "" {
		accountLabel = d.tr("云服务账号")
	}
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       accountLabel,
		Description: d.tr("登录已失效，请重新登录以恢复官方服务。"),
	}, nil, func() {
		k.Button(d.tr("重新登录"), desktopkit.ButtonProps{
			Size:     desktopkit.SizeSmall,
			Variant:  desktopkit.Primary,
			Disabled: d.host.ShowBusy() || d.showCloudBusy(),
		}).Key("cloud-reauth-btn").OnClick(func() {
			if d.host.Busy() || d.sessions.Cloud.Busy() {
				return
			}
			defer d.host.Publish()
			d.startCloud(cloud.Login)
		})
	}).Key("cloud-reauth")
}

func (d *Page) cloudSignInRow(k desktopkit.Kit) {
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("登录账号"),
		Description: d.tr("登录后可使用官方中转等云功能。"),
	}, nil, func() {
		if d.showCloudBusy() {
			k.Button(d.tr("取消"), desktopkit.ButtonProps{
				Size: desktopkit.SizeSmall,
			}).Key("cloud-cancel").OnClick(func() {
				defer d.host.Publish()
				d.sessions.Cloud.Cancel()

			})
		} else {
			k.Button(d.tr("登录"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Variant:  desktopkit.Primary,
				Disabled: d.host.ShowBusy() || d.showCloudBusy(),
			}).Key("cloud-login-btn").OnClick(func() {
				if d.host.Busy() || d.sessions.Cloud.Busy() {
					return
				}
				defer d.host.Publish()
				d.startCloud(cloud.Login)
			})
		}
	}).Key("cloud-signin")
}

func (d *Page) cloudServicesGroup(k desktopkit.Kit, cfg *form.Fields) {
	customRelay := !cloud.ShowsQuota(cfg.Sync.Relay)
	officialReady := d.sessions.Cloud.OfficialReady(cfg.Sync.Relay)
	var svcTrailing func()
	if !customRelay && d.sessions.Cloud.SignedIn() {
		svcTrailing = func() {
			label := d.tr("刷新用量")
			if d.sessions.Cloud.UsageLoading {
				label = d.tr("刷新中…")
			}

			k.Button(label, desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconRetry,
				Disabled: d.sessions.Cloud.UsageLoading,
				Busy:     d.sessions.Cloud.UsageLoading,
			}).Key("cloud-refresh-usage").OnClick(func() {
				if d.sessions.Cloud.UsageLoading {
					return
				}
				defer d.host.Publish()
				d.sessions.Cloud.Observe(d.host.Context, d.cloudHost(), true)
			})
		}
	}

	footerText := d.tr("所有登录同一账号的设备共享月度额度，按月（UTC）自动重置；用量统计可能存在短暂结算延迟；设备在线时优先 P2P 直连，不消耗额度。")
	if customRelay {
		footerText = d.tr("自建中转服务独立于 Unic Cloud 账号与月度配额体系。")
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:    d.tr("可用服务"),
		Trailing: svcTrailing,
		Footer:   footerText,
	}, func() {

		switch {
		case customRelay:
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("当前使用自建服务，可在同步设置中调整。"),
			}, nil, func() {
				k.Button(d.tr("前往同步"), desktopkit.ButtonProps{
					Size: desktopkit.SizeSmall,
				}).Key("cloud-svc-relay-open").OnClick(func() {
					defer d.host.Publish()
					d.Select("sync")
				})
			}).Key("cloud-svc-relay")
		case officialReady:
			d.cloudReadyRelayRow(k)
		case d.sessions.Cloud.SignedIn():
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("设备离线时加密暂存，上线后自动接收。"),
			}, nil, func() {
				k.Button(d.tr("开启"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Variant:  desktopkit.Primary,
					Disabled: d.host.ShowBusy() || d.showCloudBusy(),
				}).Key("cloud-svc-relay-enable").OnClick(func() {
					if d.host.Busy() || d.sessions.Cloud.Busy() {
						return
					}
					defer d.host.Publish()
					d.startCloud(cloud.Provision)
				})
			}).Key("cloud-svc-relay")
		case d.sessions.Cloud.ReauthRequired():
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("登录已失效，请重新登录。"),
				Dim:         true,
			}, nil, func() {
				settingsPill(k, d.tr("需重新登录"), desktopkit.StatusWarning, true, false)
			}).Key("cloud-svc-relay")
		default:
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("设备离线时加密暂存，登录后即可开启。"),
				Dim:         true,
			}, nil, func() {
				settingsPill(k, d.tr("需登录"), desktopkit.StatusNeutral, false, false)
			}).Key("cloud-svc-relay")
		}

		if !customRelay && (d.sessions.Cloud.SignedIn() || (d.sessions.Cloud.ReauthRequired() && d.sessions.Cloud.UsageLoaded() && d.sessions.Cloud.Usage.QuotaBytes > 0)) {
			d.cloudQuotaMeterBlock(k)
		}
	}).Key("cloud-services")
}

func (d *Page) cloudReadyRelayRow(k desktopkit.Kit) {
	pillText, pillTone := d.tr("已开启"), desktopkit.StatusPositive
	if d.sessions.Cloud.UsageLoaded() && d.sessions.Cloud.Usage.QuotaBytes > 0 {
		switch d.relayUsageMetrics().level {
		case cloud.Exhausted:
			pillText, pillTone = d.tr("额度已用完"), desktopkit.StatusCritical
		case cloud.Warning:
			pillText, pillTone = d.tr("即将用完"), desktopkit.StatusWarning
		}
	}
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("混合中转"),
		Description: d.tr("设备离线时加密暂存，上线后自动接收。"),
	}, nil, func() {
		ui.Row().Key("cloud-svc-relay-actions").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			settingsPill(k, pillText, pillTone, true, false)
			k.Button(d.tr("设置"), desktopkit.ButtonProps{
				Size: desktopkit.SizeSmall,
			}).Key("cloud-svc-relay-open").OnClick(func() {
				defer d.host.Publish()
				d.Select("sync")
			})
		})
	}).Key("cloud-svc-relay")
}

func (d *Page) cloudQuotaMeterBlock(k desktopkit.Kit) {
	if d.sessions.Cloud.UsageLoading && !d.sessions.Cloud.UsageLoaded() {
		ui.Column().Key("loading").Style(style.Padding(14, 16), style.Gap(10), style.MinWidth(0)).Children(func() {
			k.Text(d.tr("正在读取本月混合中转用量…"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("lbl")
			k.ProgressBar(desktopkit.ProgressBarProps{Label: d.tr("正在读取本月混合中转用量…")}).Key("bar")
		})
		return
	}

	if d.sessions.Cloud.UsageLoaded() && d.sessions.Cloud.Usage.QuotaBytes > 0 {
		metrics := d.relayUsageMetrics()
		d.cloudQuotaMeter(k, metrics)
		d.cloudQuotaNotices(k, metrics)
		return
	}
	if d.sessions.Cloud.UsageFailed {
		d.cloudQuotaError(k)
	}
}

func (d *Page) cloudQuotaMeter(k desktopkit.Kit, m relayUsageSummary) {
	u := d.sessions.Cloud.Usage
	fillCol := k.Color("accent-500")
	remCol := k.Color("text-primary")
	switch m.level {
	case cloud.Warning:
		fillCol = k.Color("status-yellow-text")
		remCol = k.Color("status-yellow-text")
	case cloud.Exhausted:
		fillCol = k.Color("text-error-primary")
		remCol = k.Color("text-error-primary")
	}
	remPct := max(0, 100-m.pct)

	block := ui.Column().Key("meter").Style(style.Padding(15, 16), style.Gap(11), style.MinWidth(0))
	if d.sessions.Cloud.ReauthRequired() {
		block.Style(ui.LiveOpacity(0.62))
	}
	block.Children(func() {
		ui.Row().Key("head").Style(style.Wrap(true), style.Align(style.Baseline), style.Justify(style.SpaceBetween), style.Gap(8), style.MinWidth(0)).Children(func() {
			ui.Row().Key("left").Style(style.Wrap(true), style.Align(style.Baseline), style.Gap(7)).Children(func() {
				ui.Text(desktopkit.FormatBytes(u.UsedBytes)).Key("primary").Style(style.FontSize(20), style.FontWeight(700), style.TextColor(k.Color("text-primary")))
				k.Text(d.tr("本月已用"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("sub")
			})
			capLabel := fmt.Sprintf("%s %s (%s)", d.tr("额度"), desktopkit.FormatBytes(u.QuotaBytes), m.pctLabel)
			k.Text(capLabel, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("cap")
		})

		ui.Row().Key("bar").Style(style.Width(style.Fill), style.Height(8), style.Radius(4), style.Overflow(style.Clip), style.Background(k.Color("background-tertiary-default"))).AccessHidden(true).Children(func() {
			if m.pct > 0 {
				ui.Box().Key("used").Style(style.Grow(float32(m.pct)), style.Height(style.Fill), style.Background(fillCol))
			}
			if remPct > 0 {
				ui.Box().Key("rem").Style(style.Grow(float32(remPct)), style.Height(style.Fill))
			}
		})

		ui.Row().Key("facts").Style(style.Wrap(true), style.Gap(8), style.MinWidth(0)).Children(func() {
			tiles := []struct {
				id, label, value string
				col              style.Color
			}{
				{"remaining", d.tr("剩余可用"), desktopkit.FormatBytes(m.remaining), remCol},
				{"reset", d.tr("下次重置（本地时间）"), m.resetText, k.Color("text-primary")},
				{"max", d.tr("服务端单次上限"), desktopkit.FormatBytes(m.maxBytes), k.Color("text-primary")},
			}
			for _, tile := range tiles {
				ui.Column().Key(tile.id).Style(style.Basis(160), style.Grow(1), style.MinWidth(130), style.Padding(9, 11), style.Gap(2), style.Radius(9), style.Background(k.SubtleCardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default"))).Children(func() {
					k.Text(tile.label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("l")

					ui.Text(tile.value).Key("v").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(tile.col), style.SingleLine(true))
				})
			}
		})

		ui.Row().Key("foot").Style(style.Wrap(true), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.MinWidth(0)).Children(func() {
			k.Text(m.updateText, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary}).Key("updated")
			if d.sessions.Cloud.SignedIn() {
				k.Button(d.tr("管理额度 ↗"), desktopkit.ButtonProps{
					Variant: desktopkit.Subtle,
					Size:    desktopkit.SizeSmall,
				}).Key("manage").OnClick(func() {
					defer d.host.Publish()
					_ = d.host.OpenExternal(d.sessions.Cloud.UsageURL())
				})
			}
		})
	})
}

func (d *Page) cloudQuotaNotices(k desktopkit.Kit, m relayUsageSummary) {
	if d.sessions.Cloud.UsageFailed {
		d.cloudQuotaError(k)
	} else if !d.sessions.Cloud.ReauthRequired() && m.level == cloud.Exhausted {
		ui.Row().Key("exhausted-bar").Style(style.Wrap(true), style.Padding(10, 16), style.GapX(12), style.GapY(8), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Background(k.Color("background-tertiary-error")), style.MinWidth(0)).Children(func() {
			ui.Text(d.tr("本月混合中转额度已用完。设备在线时仍优先 P2P 直连同步，不受影响；您也可切换自建中转。")).Key("msg").
				Style(style.FontSize(12), style.TextColor(k.Color("text-error-primary")), style.Basis(180), style.Grow(1), style.MinWidth(0))
			k.Button(d.tr("切换自建"), desktopkit.ButtonProps{
				Size: desktopkit.SizeSmall,
			}).Key("switch-self").OnClick(func() {
				defer d.host.Publish()
				d.Select("sync")
			})
		})
	} else if !d.sessions.Cloud.ReauthRequired() && m.level == cloud.Warning {
		ui.Row().Key("warn-bar").Style(style.Wrap(true), style.Padding(10, 16), style.GapX(12), style.GapY(8), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Background(k.Color("status-yellow-background")), style.MinWidth(0)).Children(func() {
			ui.Textf(d.tr("本月额度即将用完（已用 %s）。设备在线时优先 P2P 直连，不消耗中转额度。"), m.pctLabel).Key("msg").
				Style(style.FontSize(12), style.TextColor(k.Color("status-yellow-text")), style.Basis(180), style.Grow(1), style.MinWidth(0))
		})
	}
}

func (d *Page) cloudQuotaError(k desktopkit.Kit) {
	settingsFooterBar(k, d.cloudUsageError(), true, func() {
		k.Button(d.tr("重试"), desktopkit.ButtonProps{
			Size:     desktopkit.SizeSmall,
			Disabled: d.sessions.Cloud.UsageLoading,
		}).Key("retry").OnClick(func() {
			if d.sessions.Cloud.UsageLoading {
				return
			}
			defer d.host.Publish()
			d.sessions.Cloud.Observe(d.host.Context, d.cloudHost(), true)
		})
	})
}

func (d *Page) cloudHost() cloud.Host {
	return cloud.Host{Post: d.host.Post, OpenBrowser: d.host.OpenExternal, Edit: d.editSettings}
}

func (d *Page) startCloud(op cloud.Operation) {
	d.sessions.Cloud.Start(d.host.Context, d.cloudHost(), op)
	d.host.ScheduleWake()
}

func (d *Page) ObserveOnline(visible bool) {
	if visible && d.nav.Value == "about" {
		d.sessions.Updates.Observe()
		d.sessions.Sponsors.Show(d.host.Context, d.host.Post, d.decodeAvatar)
	} else {
		d.sessions.Sponsors.Hide()
	}
	if visible && (d.nav.Value == "cloud" || d.nav.Value == "sync") {
		d.sessions.Cloud.Observe(d.host.Context, d.cloudHost(), false)
	} else if d.sessions.Cloud.UsageLoading {
		d.sessions.Cloud.StopUsage()
	}
}
