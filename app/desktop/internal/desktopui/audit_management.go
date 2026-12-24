package desktopui

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

type auditManagementState struct {
	exportOpen, retentionOpen, clearOpen *ui.Signal[bool]
	format, scope, retention             *ui.Signal[string]
	writeError                           string
}

func (m *auditManagementState) initDialogs() {
	if m.exportOpen == nil {
		m.exportOpen = ui.NewSignal(false)
		m.retentionOpen = ui.NewSignal(false)
		m.clearOpen = ui.NewSignal(false)
		m.format = ui.NewSignal("jsonl")
		m.scope = ui.NewSignal("filtered")
		m.retention = ui.NewSignal("")
	}
}

func (m *auditManagementState) dialogOpen() bool {
	return m.exportOpen != nil && (m.exportOpen.Peek() || m.retentionOpen.Peek() || m.clearOpen.Peek())
}

func (d *viewState) auditManagementStatus() (unavailable, writing, exporting bool) {
	unavailable = !d.audit.Loaded || d.audit.Availability.Status == "unavailable"
	writing = !d.audit.WriteSince.IsZero() && time.Since(d.audit.WriteSince) >= foregroundLoadingIndicatorDelay
	exporting = !d.audit.ExportSince.IsZero() && time.Since(d.audit.ExportSince) >= foregroundLoadingIndicatorDelay
	return unavailable, writing, exporting
}

func (d *viewState) openAuditExport(scope string) {
	m := &d.audit.management
	if d.audit.ExportSince.IsZero() && d.audit.canExport {
		m.initDialogs()
		m.format.Set("jsonl")
		m.scope.Set(scope)
		m.exportOpen.Set(true)
	}
}

func (d *viewState) openAuditRetention(days int) {
	m := &d.audit.management
	if d.audit.WriteSince.IsZero() && d.audit.canWrite() {
		m.initDialogs()
		m.retention.Set(strconv.Itoa(days))
		m.writeError = ""
		m.retentionOpen.Set(true)
	}
}

func (d *viewState) openAuditClear() {
	m := &d.audit.management
	if d.audit.WriteSince.IsZero() && d.audit.canWrite() {
		m.initDialogs()
		m.writeError = ""
		m.clearOpen.Set(true)
	}
}

func (d *viewState) renderAuditManagementMenu(k desktopkit.Kit) {
	k.Menu(desktopkit.MenuProps{
		Label: d.tr("管理审计日志"), Icon: desktopkit.IconMore, IconOnly: true,
		Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall,
		ReadItems: func() []desktopkit.MenuEntry {
			d.updates.audit.signal().Get()
			unavailable, writing, exporting := d.auditManagementStatus()
			return []desktopkit.MenuEntry{
				{ID: "export", Label: d.tr("导出审计日志…"), Icon: desktopkit.IconDownload, Disabled: unavailable || exporting || !d.audit.canExport},
				{ID: "retention", Label: d.tr("审计日志保留期…"), Icon: desktopkit.IconSettings, Disabled: unavailable || writing},
				{ID: "clear", Label: d.tr("清空审计日志…"), Icon: desktopkit.IconDelete, Destructive: true, Disabled: unavailable || writing},
			}
		},
		OnChoose: func(choice string) {
			if unavailable, _, _ := d.auditManagementStatus(); unavailable {
				return
			}
			switch choice {
			case "export":
				d.openAuditExport("filtered")
			case "retention":
				d.openAuditRetention(d.audit.Availability.RetentionDays)
			case "clear":
				d.openAuditClear()
			}
		},
	}).Key("audit-management")
}

func (d *viewState) renderAuditManagementDialogs(k desktopkit.Kit) {
	m := &d.audit.management
	m.initDialogs()
	rev := d.updates.audit.signal()
	cancel := d.tr("取消")
	k.AlertDialog(desktopkit.AlertDialogProps{
		Open: m.exportOpen, Title: d.tr("导出审计日志"),
		ConfirmLabel: d.tr("选择保存位置…"), CancelLabel: cancel, OnConfirm: d.exportAudit,
	}, func() {
		hasSelection := func() bool { rev.Get(); return d.audit.SelectedID != "" }
		ui.Watch(hasSelection, func(selected, _ bool) {
			if !selected {
				m.scope.Set("filtered")
			}
		})
		ui.DynamicOn(hasSelection, func(selected bool) {
			scopes := []desktopkit.SelectItem{{Value: "filtered", Label: d.tr("当前筛选结果")}}
			if selected {
				scopes = append(scopes, desktopkit.SelectItem{Value: "selected", Label: d.tr("当前追踪")})
			}
			k.Select(desktopkit.SelectProps{Label: d.tr("导出范围"), Value: m.scope, Items: scopes}).Key("scope")
		})
		k.Select(desktopkit.SelectProps{Label: d.tr("文件格式"), Value: m.format, Items: []desktopkit.SelectItem{
			{Value: "jsonl", Label: "JSONL"}, {Value: "csv", Label: "CSV"},
		}}).Key("format")
	})
	writing := func() bool {
		rev.Get()
		_, busy, _ := d.auditManagementStatus()
		return busy
	}
	busyLabel := func() string {
		if writing() {
			return d.tr("正在处理…")
		}
		return ""
	}
	readError := func() string { rev.Get(); return d.tr(m.writeError) }
	k.AlertDialog(desktopkit.AlertDialogProps{
		Open: m.retentionOpen, Title: d.tr("审计日志保留期"), Description: d.tr("超过保留期的审计记录会被删除。"),
		ConfirmLabel: d.tr("保存"), CancelLabel: cancel, KeepOpenOnConfirm: true,
		ReadConfirmDisabled: func() bool {
			rev.Get()
			return m.retention.Get() == strconv.Itoa(d.audit.Availability.RetentionDays)
		},
		ReadBusyLabel: busyLabel, ReadError: readError, OnConfirm: d.saveAuditRetention,
	}, func() {
		k.Select(desktopkit.SelectProps{Label: d.tr("审计日志保留期"), Value: m.retention, Items: []desktopkit.SelectItem{
			{Value: "7", Label: d.tr("7 天")}, {Value: "30", Label: d.tr("30 天")}, {Value: "90", Label: d.tr("90 天")},
		}}).Key("days").Disabled(writing)
	})
	k.AlertDialog(desktopkit.AlertDialogProps{
		Open: m.clearOpen, Title: d.tr("清空审计日志？"), Description: d.tr("此操作将删除本机审计记录并保留一条清空回执。此操作无法撤销。"),
		ConfirmLabel: d.tr("清空"), CancelLabel: cancel, Destructive: true, KeepOpenOnConfirm: true,
		ReadBusyLabel: busyLabel, ReadError: readError, OnConfirm: d.clearAudit,
	}, nil)
}

func (d *viewState) exportAudit() {
	m := &d.audit.management
	d.audit.actions.Export(m.format.Peek(), m.scope.Peek() == "selected", func(path string, failed bool) {
		if failed {
			d.toastError(d.tr("无法导出审计日志。请重试。"), desktopkit.ToastOptions{ID: "audit-export"})
		} else if path != "" {
			d.toastSuccess(d.tr("已导出审计日志"), desktopkit.ToastOptions{ID: "audit-export", Description: path})
		}
	})
	d.publishView()
}

func (d *viewState) saveAuditRetention() {
	m := &d.audit.management
	days, err := strconv.Atoi(m.retention.Peek())
	if err != nil || !d.audit.canWrite() {
		return
	}
	m.writeError = ""
	d.audit.actions.SaveRetention(days, func(ok bool) {
		if ok {
			m.retentionOpen.Set(false)
		} else {
			m.writeError = "无法保存审计日志保留期。请重试。"
		}
	})
	d.publishView()
}

func (d *viewState) clearAudit() {
	if !d.audit.canWrite() {
		return
	}
	m := &d.audit.management
	m.writeError = ""
	d.audit.actions.Clear(func(ok bool) {
		if !ok {
			m.writeError = "无法清空审计日志。请重试。"
			return
		}
		m.clearOpen.Set(false)
		d.audit.perf.backgroundSelection = ""
		d.toastSuccess(d.tr("已清空审计日志"), desktopkit.ToastOptions{ID: "audit-clear"})
	})
	d.publishView()
}
