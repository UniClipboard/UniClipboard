package settings

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cloud"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	config "github.com/uniclipboard/unic/internal/preferences"
)

type relaySettingsState struct {
	urlDraft       string
	urlSynced      string
	urlErr         string
	editingKey     bool
	accessKeyDraft string
	accessKeyErr   string
}

func (d *Page) relaySettingsGroup(k desktopkit.Kit, cfg *form.Fields, save func()) {
	syncPaused := !cfg.Sync.Enabled
	relayDim := syncPaused || !cfg.Sync.Relay.Enabled
	officialMode := cloud.UsesOfficialRelay(cfg.Sync.Relay)
	hasFallback := cloud.HasFallback(cfg.Sync.Relay)
	readyDevices, totalDevices := cloud.ReadyCounts(d.host.Peers())
	d.syncRelayURL(cfg.Sync.Relay.URL)
	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title: d.tr("混合中转"),
		Trailing: func() {
			d.relayStatusPill(k, syncPaused, cfg.Sync.Relay.Enabled, readyDevices, totalDevices)
			k.Button(d.tr("如何自部署？ ↗"), desktopkit.ButtonProps{
				Variant: desktopkit.Link,
				Size:    desktopkit.SizeSmall,
			}).Key("relay-guide").OnClick(d.openRelayGuide)
		},
	}, func() {
		d.relayEnabledRow(k, cfg, save, syncPaused)
		d.relayURLRow(k, cfg, save, syncPaused)
		d.relayMaxBytesRow(k, cfg, save, relayDim)
		if officialMode {
			d.relayCloudAccountRow(k, syncPaused, hasFallback)
		} else {
			d.relayAccessKeyRow(k, cfg, syncPaused)
		}
		d.relayQuotaRows(k, cfg, syncPaused)
		if !relayDim && totalDevices > 0 && readyDevices < totalDevices {
			settingsNoteRow(k, d.tr("部分设备尚未同步配置，双方在线连接一次后自动生效。"))
		}
	}).Key("relay")
}

func (d *Page) openRelayGuide() {
	url := "https://docs.uniclipboard.app/core-features/self-hosting-relay"
	if lang, _, _ := strings.Cut(d.host.Language(), "-"); strings.EqualFold(lang, "zh") {
		url = "https://docs.uniclipboard.app/zh/core-features/self-hosting-relay"
	}
	if err := d.host.OpenExternal(url); err != nil {
		d.host.Toasts.Error(d.tr("无法打开文档链接"))
		d.host.Publish()
	}
}

func (d *Page) relayStatusPill(k desktopkit.Kit, syncPaused, enabled bool, readyDevices, totalDevices int) {
	switch {
	case syncPaused:

		settingsPill(k, d.tr("同步已暂停"), desktopkit.StatusNeutral, false, false)
	case !enabled:

		settingsPill(k, d.tr("已关闭"), desktopkit.StatusNeutral, false, false)
	case totalDevices > 0:
		tone := desktopkit.StatusPositive
		if readyDevices == 0 {
			tone = desktopkit.StatusWarning
		}

		settingsPill(k, fmt.Sprintf(d.tr("%d/%d 台已就绪"), readyDevices, totalDevices), tone, true, false)
	default:

		settingsPill(k, d.tr("已开启"), desktopkit.StatusPositive, true, false)
	}
}

func (d *Page) applyRelayURL(cfg *form.Fields, save func(), trimmed string) {
	prevURL := cfg.Sync.Relay.URL
	if err := d.sessions.Cloud.ChangeOrigin(&cfg.Sync.Relay, trimmed); err != nil {
		d.relay.urlErr = d.tr("请输入有效的 http(s) 地址")
		return
	}
	d.relay.urlErr = ""
	d.relay.urlDraft, d.relay.urlSynced = cfg.Sync.Relay.URL, cfg.Sync.Relay.URL
	if cfg.Sync.Relay.URL != prevURL {
		d.relay.editingKey = false
		d.relay.accessKeyDraft = ""
		d.relay.accessKeyErr = ""
	}
	save()
}

func (d *Page) relayEnabledRow(k desktopkit.Kit, cfg *form.Fields, save func(), syncPaused bool) {
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("启用混合中转"),
		Description: d.tr("设备在线时优先直连，离线时自动加密暂存转发。"),
		Dim:         syncPaused,
	}, nil, func() {
		relaySwitch := cfg.Sync.Relay.Enabled
		k.Switch(desktopkit.SettingValue(relaySwitch, func(next bool) {
			if d.host.Busy() || syncPaused || d.sessions.Cloud.Busy() {
				d.host.Publish()
				return
			}
			if op := d.sessions.Cloud.Toggle(&cfg.Sync.Relay, next); op != cloud.Idle {
				d.startCloud(op)
				d.host.Publish()
				return
			}
			save()
		}), desktopkit.SwitchProps{
			Label:    d.tr("启用混合中转"),
			Disabled: d.host.ShowBusy() || syncPaused || d.showCloudBusy(),
		})
	}).Key("relay-enabled")
}

func (d *Page) relayURLRow(k desktopkit.Kit, cfg *form.Fields, save func(), syncPaused bool) {
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("服务地址"),
		Description: d.tr("留空使用官方服务，也可填写自建地址。"),
		Dim:         syncPaused,
	}, nil, func() {
		ui.Row().Key("relay-url-controls").Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Children(func() {

			submit := func() {
				if d.host.Busy() || syncPaused {
					return
				}
				defer d.host.Publish()
				d.applyRelayURL(cfg, save, d.relay.urlDraft)
			}
			props := desktopkit.SettingDraft(&d.relay.urlDraft, desktopkit.TextFieldProps{
				Label: d.tr("服务地址"), Placeholder: cfg.Sync.Relay.DefaultURL, Disabled: d.host.ShowBusy() || syncPaused,
				Error: d.relay.urlErr, OnSubmit: submit,
			})
			ui.Box().Key("relay-url-box").Style(s.Width(220), s.MinWidth(0), s.Shrink(1)).Children(func() {
				k.TextField(props)
			})
			k.Button(d.tr("保存"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Disabled: d.host.ShowBusy() || syncPaused,
			}).Key("relay-url-save").Disabled(func() bool {
				return d.host.ShowBusy() || syncPaused || strings.TrimSpace(props.Value.Get()) == cfg.Sync.Relay.URL
			}).OnClick(submit)
			if cfg.Sync.Relay.URL != "" {
				k.Button(d.tr("恢复默认"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Disabled: d.host.ShowBusy() || syncPaused,
				}).Key("relay-url-reset").OnClick(func() {
					if d.host.Busy() || syncPaused {
						return
					}
					defer d.host.Publish()
					d.applyRelayURL(cfg, save, "")
				})
			}
		})
	}).Key("relay-url")
}

func (d *Page) relayMaxBytesRow(k desktopkit.Kit, cfg *form.Fields, save func(), relayDim bool) {
	maxBytes := int64(cfg.Sync.Relay.MaxBytes)
	if maxBytes == 0 {
		maxBytes = 25 << 20
	}
	values := []int64{10 << 20, 25 << 20, 50 << 20, 100 << 20}
	if !slices.Contains(values, maxBytes) {
		values = append(values, maxBytes)
		slices.Sort(values)
	}
	opts := make([]desktopkit.SelectItem, 0, len(values))
	for _, size := range values {
		label := fmt.Sprintf("%d MiB", size>>20)
		if size%(1<<20) != 0 {
			label = fmt.Sprintf("%d B", size)
		}
		if size == 25<<20 {
			label = d.tr("25 MiB（默认）")
		}
		opts = append(opts, desktopkit.SelectItem{Value: strconv.FormatInt(size, 10), Label: label})
	}
	selectedBytes := strconv.FormatInt(maxBytes, 10)
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("单次大小上限"),
		Description: d.tr("超出后仅在设备在线时直连发送。"),
		Dim:         relayDim,
	}, nil, func() {
		k.Select(desktopkit.SelectProps{
			Label: d.tr("单次大小上限"),
			Value: desktopkit.SettingValue(selectedBytes, func(next string) {
				if d.host.Busy() || relayDim {
					return
				}
				selectedBytes = next
				if parsed, err := strconv.ParseInt(selectedBytes, 10, 64); err == nil {
					cfg.Sync.Relay.MaxBytes = config.Size(parsed)
					save()
				}
			}),
			Items:    opts,
			Disabled: d.host.ShowBusy() || relayDim,
		}).Key("relay-max-select")
	}).Key("relay-max-bytes")
}

func (d *Page) relayCloudAccountRow(k desktopkit.Kit, syncPaused, hasFallback bool) {
	disabled := func() bool { return d.host.ShowBusy() || syncPaused || d.showCloudBusy() }
	logout := func() { d.runRelayAccountAction(syncPaused, func() { d.startCloud(cloud.Logout) }) }
	login := func() { d.runRelayAccountAction(syncPaused, func() { d.startCloud(cloud.Login) }) }
	switch {
	case d.sessions.Cloud.SignedIn():
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("云服务账号"),
			Description: fmt.Sprintf(d.tr("已登录 %s"), d.sessions.Cloud.Label()),
			Dim:         syncPaused,
		}, nil, func() {
			ui.Row().Key("relay-cloud-actions").Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				settingsPill(k, d.tr("已登录"), desktopkit.StatusPositive, true, false)
				k.Button(d.tr("退出登录"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Variant:  desktopkit.Subtle,
					Disabled: disabled(),
				}).Key("relay-cloud-logout").OnClick(logout)
			})
		}).Key("relay-cloud-account")
	case d.sessions.Cloud.ReauthRequired():
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("云服务账号"),
			Description: d.tr("登录已失效，请重新登录。"),
			Dim:         syncPaused,
		}, nil, func() {
			ui.Row().Key("relay-cloud-actions").Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				settingsPill(k, d.tr("需重新登录"), desktopkit.StatusWarning, true, false)
				k.Button(d.tr("重新登录"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Variant:  desktopkit.Primary,
					Disabled: disabled(),
				}).Key("relay-cloud-reauth").OnClick(login)
			})
		}).Key("relay-cloud-account")
	default:
		accountDesc := d.tr("官方服务需登录账号后使用。")
		if hasFallback {
			accountDesc = d.tr("当前使用手动配置的接入密钥，也可登录云账号。")
		}
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("云服务账号"),
			Description: accountDesc,
			Dim:         syncPaused,
		}, nil, func() {
			if d.showCloudBusy() {
				settingsPill(k, d.cloudBusyLabel(), desktopkit.StatusWarning, true, false)
			} else {
				k.Button(d.tr("登录"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Variant:  desktopkit.Primary,
					Disabled: disabled(),
				}).Key("relay-cloud-login").OnClick(login)
			}
		}).Key("relay-cloud-account")
	}
	if d.sessions.Cloud.Err != nil {
		settingsNoteRow(k, d.cloudError())
	}
}

func (d *Page) runRelayAccountAction(syncPaused bool, action func()) {
	if d.host.Busy() || syncPaused || d.sessions.Cloud.Busy() {
		return
	}
	defer d.host.Publish()
	action()
}

func (d *Page) relayAccessKeyRow(k desktopkit.Kit, cfg *form.Fields, syncPaused bool) {
	keyLabelExtra := func() {
		if cfg.Sync.Relay.AccessKeySet {
			settingsPill(k, d.tr("已配置"), desktopkit.StatusPositive, true, false)
		} else {
			settingsPill(k, d.tr("未配置"), desktopkit.StatusNeutral, false, false)
		}
	}
	keyDesc := d.tr("用于自建中转服务鉴权（仅写入不回显）。")
	if d.relay.editingKey {
		keyDesc = d.tr("输入后按回车或点击保存。")
	}
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("接入密钥"),
		Description: keyDesc,
		Dim:         syncPaused,
	}, keyLabelExtra, func() {
		if d.relay.editingKey && !syncPaused {
			d.relayAccessKeyEditor(k, syncPaused)
			return
		}

		d.relayAccessKeyActions(k, cfg, syncPaused)
	}).Key("relay-access-key")
}

func (d *Page) relayAccessKeyEditor(k desktopkit.Kit, syncPaused bool) {
	ui.Row().Key("relay-key-edit").Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		props := desktopkit.SettingDraft(&d.relay.accessKeyDraft, desktopkit.TextFieldProps{
			Label: d.tr("接入密钥"), Placeholder: d.tr("输入接入密钥"), Password: true,
			Disabled: d.host.ShowBusy() || syncPaused, Error: d.relay.accessKeyErr,
			OnSubmit: func() {
				if !d.host.Busy() && !syncPaused {
					d.submitRelayAccessKey()
					d.host.Publish()
				}
			},
		})
		ui.Box().Key("relay-key-box").Style(s.Width(220)).Children(func() {
			k.TextField(props)
		})
		k.Button(d.tr("保存"), desktopkit.ButtonProps{
			Size:     desktopkit.SizeSmall,
			Variant:  desktopkit.Primary,
			Disabled: d.host.ShowBusy() || syncPaused,
		}).Key("relay-key-save").Disabled(func() bool {
			return d.host.ShowBusy() || syncPaused || strings.TrimSpace(props.Value.Get()) == ""
		}).OnClick(func() {
			if d.host.Busy() || syncPaused {
				return
			}
			defer d.host.Publish()
			d.submitRelayAccessKey()
		})
		k.Button(d.tr("取消"), desktopkit.ButtonProps{
			Size:     desktopkit.SizeSmall,
			Variant:  desktopkit.Subtle,
			Disabled: d.host.ShowBusy(),
		}).Key("relay-key-cancel").OnClick(func() {
			if d.host.Busy() {
				return
			}
			defer d.host.Publish()
			d.relay.editingKey = false
			d.relay.accessKeyDraft = ""
			d.relay.accessKeyErr = ""
		})
	})
}

func (d *Page) relayAccessKeyActions(k desktopkit.Kit, cfg *form.Fields, syncPaused bool) {
	ui.Row().Key("relay-key-actions").Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		editLabel := d.tr("填写密钥")
		if cfg.Sync.Relay.AccessKeySet {
			editLabel = d.tr("更换")
		}
		k.Button(editLabel, desktopkit.ButtonProps{
			Size:     desktopkit.SizeSmall,
			Disabled: d.host.ShowBusy() || syncPaused,
		}).Key("relay-key-edit-btn").OnClick(func() {
			if d.host.Busy() || syncPaused {
				return
			}
			defer d.host.Publish()
			d.relay.editingKey = true
			d.relay.accessKeyDraft = ""
			d.relay.accessKeyErr = ""
		})
		if cfg.Sync.Relay.AccessKeySet {
			k.Button(d.tr("清除"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Variant:  desktopkit.Subtle,
				Disabled: d.host.ShowBusy() || syncPaused,
			}).Key("relay-key-clear").OnClick(func() {
				if d.host.Busy() || syncPaused {
					return
				}
				defer d.host.Publish()
				d.relay.editingKey = false
				d.relay.accessKeyErr = ""
				d.relay.accessKeyDraft = ""
				d.editSettings(d.sessions.Policy.RelayKey(""))
			})
		}
	})
}

func (d *Page) relayQuotaRows(k desktopkit.Kit, cfg *form.Fields, syncPaused bool) {
	if !cloud.ShowsQuota(cfg.Sync.Relay) || !d.sessions.Cloud.SignedIn() {
		return
	}
	if d.sessions.Cloud.UsageLoaded() && d.sessions.Cloud.Usage.QuotaBytes > 0 {
		d.relayQuotaSummary(k, cfg, syncPaused)
		return
	}
	if d.sessions.Cloud.UsageLoading {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("本月用量"),
			Description: d.tr("正在读取官方中转额度…"),
			Dim:         syncPaused,
		}, nil, func() {
			k.Text("—", desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("dash")
		}).Key("relay-quota-loading")
	}
}

func (d *Page) relayQuotaSummary(k desktopkit.Kit, cfg *form.Fields, syncPaused bool) {
	m := d.relayUsageMetrics()
	if m.maxBytes > 0 && int64(cfg.Sync.Relay.MaxBytes) > m.maxBytes {
		ui.Row().Key("relay-max-conflict").Style(s.Wrap(true), s.Padding(10, 16), s.GapX(12), s.GapY(8), s.Align(s.Center), s.Background(k.Color("status-yellow-background")), s.MinWidth(0)).Children(func() {
			ui.Textf(d.tr("当前套餐服务端单次上限为 %s，高于该上限的载荷将仅通过 P2P 直连发送。"), desktopkit.FormatBytes(m.maxBytes)).Key("msg").
				Style(s.FontSize(12), s.TextColor(k.Color("status-yellow-text")), s.Basis(180), s.Grow(1), s.MinWidth(0))
		})
	}

	u := d.sessions.Cloud.Usage
	fillCol := k.Color("accent-500")
	valCol := k.Color("text-primary")
	var pillExtra func()
	desc := fmt.Sprintf(d.tr("将于 %s 重置 · 共享账号月度额度"), m.resetText)
	switch m.level {
	case cloud.Warning:
		fillCol = k.Color("status-yellow-text")
		valCol = k.Color("status-yellow-text")
		pillExtra = func() {
			settingsPill(k, d.tr("偏高"), desktopkit.StatusWarning, true, false)
		}
	case cloud.Exhausted:
		fillCol = k.Color("text-error-primary")
		valCol = k.Color("text-error-primary")
		desc = d.tr("本月额度已用完，P2P 直连不受影响。")
		pillExtra = func() {
			settingsPill(k, d.tr("已用完"), desktopkit.StatusCritical, true, false)
		}
	}
	remPct := max(0, 100-m.pct)
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("本月用量"),
		Description: desc,
		Dim:         syncPaused,
	}, pillExtra, func() {
		ui.Row().Key("relay-quota-ctrl").Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Row().Key("mini-bar").Style(s.Width(72), s.Height(6), s.Radius(3), s.Overflow(s.Clip), s.Background(k.Color("background-tertiary-default"))).AccessHidden(true).Children(func() {
				if m.pct > 0 {
					ui.Box().Key("used").Style(s.Grow(float32(m.pct)), s.Height(s.Fill), s.Background(fillCol))
				}
				if remPct > 0 {
					ui.Box().Key("rem").Style(s.Grow(float32(remPct)), s.Height(s.Fill))
				}
			})

			ui.Text(desktopkit.FormatBytes(u.UsedBytes)+" / "+desktopkit.FormatBytes(u.QuotaBytes)).Key("val").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(valCol), s.SingleLine(true))
			k.Button(d.tr("查看详情"), desktopkit.ButtonProps{
				Size: desktopkit.SizeSmall,
			}).Key("detail").OnClick(func() {
				defer d.host.Publish()
				d.Select("cloud")
			})
		})
	}).Key("relay-quota-summary")
}

func (d *Page) submitRelayAccessKey() {
	edit, issue := d.sessions.Cloud.AccessKey(d.relay.accessKeyDraft)
	switch issue {
	case cloud.MissingKey:
		d.relay.accessKeyErr = d.tr("请输入密钥")
		return
	case cloud.InvalidKey:
		d.relay.accessKeyErr = d.tr("密钥格式无效")
		return
	}
	d.relay.accessKeyErr = ""
	d.relay.editingKey = false
	d.relay.accessKeyDraft = ""
	d.editSettings(edit)
}

func (d *Page) SyncRelay() { d.syncRelayURL(d.sessions.Policy.View().Config.Sync.Relay.URL) }

func (d *Page) syncRelayURL(url string) {
	if url != d.relay.urlSynced && d.relay.urlDraft == d.relay.urlSynced {
		d.relay.urlDraft, d.relay.urlSynced = url, url
		d.relay.urlErr = ""
	}
}
