package desktopui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
)

// SetDiagnosticsActions binds Desktop-owned native dialogs and file actions.
// Both callbacks run on a worker and must not access view state. An empty export
// path means cancellation. The host selects the private installation/profile.
func (s *Desktop) SetDiagnosticsActions(export func(context.Context) (string, error), openLogs func(context.Context) error) {
	s.d.diagnostics.Export = export
	s.d.diagnostics.OpenLogs = openLogs
}

func (d *viewState) refreshDiagnostics() {
	d.refreshDiagnosticsAt(time.Now())
}

func (d *viewState) refreshDiagnosticsAt(at time.Time) {
	if l := d.live; l != nil {
		d.diagnostics.Request(l.client, l.enqueue, at, "", false, d.diagnosticsReadFailed)
	}
}

func (d *viewState) diagnosticsReadFailed(err error) {
	message := liveErrorMessage(err)
	if errors.Is(err, settings.ErrDiagnosticQueue) {
		message = "诊断请求未启动，请重试。"
	}
	d.toastWarning(d.tr(message), desktopkit.ToastOptions{ID: "diagnostics-feedback"})
}

func (d *viewState) setDiagnosticsOverride(target string, reset bool) {
	d.setDiagnosticsOverrideAt(time.Now(), target, reset)
}

func (d *viewState) setDiagnosticsOverrideAt(at time.Time, target string, reset bool) {
	l := d.live
	if l == nil || l.busy {
		return
	}
	d.diagnostics.Request(l.client, l.enqueue, at, target, reset, func(err error) {
		if errors.Is(err, settings.ErrDiagnosticQueue) {
			d.diagnosticsReadFailed(err)
			return
		}
		d.toastError(d.tr(liveErrorMessage(err)), desktopkit.ToastOptions{ID: "diagnostics-feedback"})
	})
}

func (d *viewState) runDiagnosticsActionAt(at time.Time, export bool) {
	l := d.live
	if l == nil || l.busy {
		return
	}
	d.diagnostics.RunFileAction(l.ctx, l.post, at, export, func(path string, err error) {
		opts := desktopkit.ToastOptions{ID: "diagnostics-feedback"}
		switch {
		case errors.Is(err, errors.ErrUnsupported):
			d.toastWarning(d.tr("当前宿主不支持此操作。"), opts)
		case err != nil:
			d.toastError(d.tr("诊断操作失败，请重试。"), opts)
		case !export:
			d.toastInfo(d.tr("已请求打开日志目录。"), opts)
		case path == "":
			d.toastInfo(d.tr("已取消导出。"), opts)
		default:
			opts.Description = path
			d.toastSuccess(d.tr("日志已导出"), opts)
		}
	})
}

func formatOverrideRemaining(expiresMs int64) string {
	rem := time.Until(time.UnixMilli(expiresMs))
	if rem < 0 {
		rem = 0
	}
	secs := int(rem.Seconds())
	return fmt.Sprintf("%02d:%02d", secs/60, secs%60)
}

func (d *viewState) diagnosticsSettings(k desktopkit.Kit, cfg *config.Config, save func()) {
	c := ui.Current()
	s := &d.diagnostics
	l := d.live
	now := c.Now()
	hostBusy := l.showBusy()
	refreshBusy := d.delayedActionBusy(now, s.BusyAt, s.BusyKind == "refresh")
	exportBusy := d.delayedActionBusy(now, s.BusyAt, s.BusyKind == "export")
	openLogsBusy := d.delayedActionBusy(now, s.BusyAt, s.BusyKind == "open-logs")

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("本地记录")}, func() {
		label := d.tr("本地审计与性能统计")
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label: label, Description: d.tr("仅在本机记录活动和性能数据。关闭后立即停止采集，保留已有记录。"),
		}, nil, func() {
			k.Switch(settingsValue(cfg.Audit.Enabled, func(next bool) {
				if l.busy {
					return
				}
				cfg.Audit.Enabled = next
				save()
			}), desktopkit.SwitchProps{Label: label, Disabled: hostBusy})
		}).Key("audit-enabled")
	})
	d.diagnosticsPrivacyGroup(k, cfg, c, hostBusy, refreshBusy, save)
	d.diagnosticsLogLevelsGroup(k, cfg, c, now, hostBusy, save)
	d.diagnosticsFilesGroup(k, c, hostBusy, exportBusy, openLogsBusy)
}

func (d *viewState) diagnosticsPrivacyGroup(k desktopkit.Kit, cfg *config.Config, c *ui.Context, hostBusy, refreshBusy bool, save func()) {
	s := &d.diagnostics
	l := d.live
	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title: d.tr("隐私与遥测"),
		Trailing: func() {
			switch {
			case !s.Loaded:

				settingsPill(k, d.tr("诊断状态不可用"), desktopkit.StatusWarning, true, false)
			case s.Telemetry.Effective:

				settingsPill(k, d.tr("当前上传：已启用"), desktopkit.StatusPositive, true, false)
			default:

				settingsPill(k, d.tr("当前上传：未启用"), desktopkit.StatusNeutral, true, false)
			}
			k.Button(d.tr("刷新诊断状态"), desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconRetry,
				Disabled: hostBusy,
				Busy:     refreshBusy,
			}).Key("refresh-diagnostic-status").OnClick(func() {
				defer d.publishView()
				d.refreshDiagnosticsAt(c.Now())
			})
		},
	}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("发送使用数据与诊断"),
			Description: d.tr("总开关关闭后立即停止遥测上传，并保留下方各信号的选择。"),
		}, nil, func() {
			k.Switch(settingsValue(cfg.Telemetry.Enabled, func(next bool) {
				if l.busy {
					return
				}
				cfg.Telemetry.Enabled = next
				save()
			}), desktopkit.SwitchProps{
				Label:    d.tr("发送使用数据与诊断"),
				Disabled: hostBusy,
			})
		}).Key("telemetry")
		if !cfg.Telemetry.Enabled {
			settingsNoteRow(k, d.tr("总开关已关闭：以下 4 项信号当前均暂停上传，但你的偏好开关已被保留。"))
		}
		signals := []struct {
			id, label, desc string
			value           *bool
			state           observability.SignalState
		}{
			{"upload-logs", "诊断日志", "上传达到设定等级的脱敏运行日志", &cfg.Telemetry.Logs.Enabled, s.Telemetry.Logs},
			{"upload-metrics", "性能指标", "同步耗时、传输成功率与连接恢复指标", &cfg.Telemetry.Metrics.Enabled, s.Telemetry.Metrics},
			{"upload-traces", "采样追踪", "低频采样的流水线与同步调用链", &cfg.Telemetry.Traces.Enabled, s.Telemetry.Traces},
			{"upload-analytics", "匿名使用事件", "使用独立随机档案标识，不含剪贴板内容", &cfg.Telemetry.Analytics.Enabled, s.Telemetry.Analytics.SignalState},
		}
		for _, sig := range signals {
			sig := sig
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr(sig.label),
				Description: d.tr(sig.desc),
				Dim:         !cfg.Telemetry.Enabled,
			}, func() {
				if !s.Loaded {
					settingsPill(k, d.tr("状态不可用"), desktopkit.StatusNeutral, false, false)
					return
				}
				tone := desktopkit.StatusNeutral
				if sig.state.State == "active" {
					tone = desktopkit.StatusPositive
				}
				label := fmt.Sprintf("%s · %d %s", sig.state.State, sig.state.Dropped, d.tr("丢弃"))

				settingsPill(k, label, tone, false, true)
			}, func() {
				k.Switch(settingsValue(*sig.value, func(next bool) {
					if l.busy {
						return
					}
					*sig.value = next
					save()
				}), desktopkit.SwitchProps{
					Label:    d.tr(sig.label),
					Disabled: hostBusy,
				})
			}).Key(sig.id)
		}
	}).Key("diagnostic-signals")

}

func (d *viewState) diagnosticsLogLevelsGroup(k desktopkit.Kit, cfg *config.Config, c *ui.Context, now time.Time, hostBusy bool, save func()) {
	s := &d.diagnostics
	l := d.live
	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:  d.tr("诊断日志"),
		Footer: d.tr("临时调试覆盖仅在服务内存中生效 15 分钟，不改写配置文件，到期后自动恢复已保存等级。"),
	}, func() {
		if !s.Loaded {
			settingsNoteRow(k, d.tr("无法读取服务当前有效日志等级，临时调试操作暂不可用。"))
		}
		levelRows := []struct {
			target, id, label, desc string
			value                   *string
			state                   observability.LevelState
		}{
			{"local", "local-log-level", "本机日志等级", "写入本机日志目录的持久化日志级别，独立于上传日志等级。", &cfg.Logging.Level, s.Levels.Local},
			{"remote", "remote-log-level", "上传日志等级", "随遥测上传的日志级别，受上方遥测总开关与日志开关控制。", &cfg.Telemetry.Logs.Level, s.Levels.Remote},
		}
		levelItems := []desktopkit.SelectItem{
			{Value: "debug", Label: "debug"},
			{Value: "info", Label: "info"},
			{Value: "warn", Label: "warn"},
			{Value: "error", Label: "error"},
		}
		for _, row := range levelRows {
			row := row
			overrideActive := s.Loaded && row.state.Expires != nil
			overrideBusy := d.delayedActionBusy(now, s.BusyAt, s.BusyKind == "override:"+row.target)
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr(row.label),
				Description: d.tr(row.desc),
			}, func() {
				if !s.Loaded {
					return
				}
				if overrideActive {
					text := fmt.Sprintf("%s %s · %s %s", d.tr("临时调试"), row.state.Effective, d.tr("剩余"), formatOverrideRemaining(*row.state.Expires))

					settingsPill(k, text, desktopkit.StatusWarning, true, true)
				} else {
					settingsPill(k, d.tr("有效：")+row.state.Effective, desktopkit.StatusNeutral, false, true)
				}
			}, func() {
				k.Select(desktopkit.SelectProps{
					Label: d.tr(row.label),
					Value: settingsValue(*row.value, func(next string) {
						if l.busy {
							return
						}
						*row.value = next
						save()
					}),
					Disabled: hostBusy,
					Items:    levelItems,
				}).Key("sel")
				if overrideActive {
					k.Button(d.tr("恢复默认"), desktopkit.ButtonProps{
						Size:     desktopkit.SizeSmall,
						Disabled: hostBusy || !s.Loaded || overrideBusy,
					}).Key("reset-" + row.target).OnClick(func() {
						defer d.publishView()
						d.setDiagnosticsOverrideAt(c.Now(), row.target, true)
					})
				} else {
					k.Button(d.tr("临时调试 15m"), desktopkit.ButtonProps{
						Size:     desktopkit.SizeSmall,
						Disabled: hostBusy || !s.Loaded || overrideBusy,
					}).Key("debug-" + row.target).OnClick(func() {
						defer d.publishView()
						d.setDiagnosticsOverrideAt(c.Now(), row.target, false)
					})
				}
			}).Key(row.id)
		}
	}).Key("diagnostic-levels")

}

func (d *viewState) diagnosticsFilesGroup(k desktopkit.Kit, c *ui.Context, hostBusy, exportBusy, openLogsBusy bool) {
	s := &d.diagnostics
	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("诊断文件")}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("导出诊断日志"),
			Description: d.tr("仅导出本机保留的脱敏日志、状态摘要与校验清单（.zip），不含配置、凭据或剪贴板历史。"),
		}, nil, func() {
			k.Button(d.tr("导出诊断日志"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconDownload,
				Disabled: hostBusy || s.Export == nil,
				Busy:     exportBusy,
			}).Key("export-diagnostic-logs").OnClick(func() {
				defer d.publishView()
				d.runDiagnosticsActionAt(c.Now(), true)
			})
		}).Key("export-row")
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("本机日志目录"),
			Description: d.tr("在系统文件管理器中打开当前配置档案的日志目录。"),
		}, nil, func() {
			k.Button(d.tr("打开日志目录"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconFolder,
				Disabled: hostBusy || s.OpenLogs == nil,
				Busy:     openLogsBusy,
			}).Key("open-diagnostic-logs").OnClick(func() {
				defer d.publishView()
				d.runDiagnosticsActionAt(c.Now(), false)
			})
		}).Key("open-row")
	}).Key("diagnostic-files")
}
