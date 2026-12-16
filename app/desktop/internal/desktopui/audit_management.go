package desktopui

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

type auditManagementState struct {
	export                               func(context.Context, string, engineapi.AuditListQuery) (string, error)
	exportOpen, retentionOpen, clearOpen *ui.Signal[bool]
	exportSince, writeSince              time.Time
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

// SetAuditExporter binds the Desktop-owned save dialog and destination writer.
// The callback runs on a worker. An empty path indicates cancellation.
func (s *Desktop) SetAuditExporter(export func(context.Context, string, engineapi.AuditListQuery) (string, error)) {
	s.d.live.auditExporter = export
	if s.d.audit != nil {
		s.d.audit.management.export = export
	}
}

func (d *viewState) auditManagementStatus() (unavailable, writing, exporting bool) {
	m := &d.audit.management
	unavailable = !d.audit.loaded || d.audit.availability.Status == "unavailable"
	writing = !m.writeSince.IsZero() && time.Since(m.writeSince) >= foregroundLoadingIndicatorDelay
	exporting = !m.exportSince.IsZero() && time.Since(m.exportSince) >= foregroundLoadingIndicatorDelay
	return unavailable, writing, exporting
}

func (d *viewState) openAuditExport(scope string) {
	m := &d.audit.management
	if m.exportSince.IsZero() && m.export != nil {
		m.initDialogs()
		m.format.Set("jsonl")
		m.scope.Set(scope)
		m.exportOpen.Set(true)
	}
}

func (d *viewState) openAuditRetention(days int) {
	m := &d.audit.management
	if m.writeSince.IsZero() && d.live != nil && !d.live.busy {
		m.initDialogs()
		m.retention.Set(strconv.Itoa(days))
		m.writeError = ""
		m.retentionOpen.Set(true)
	}
}

func (d *viewState) openAuditClear() {
	m := &d.audit.management
	if m.writeSince.IsZero() && d.live != nil && !d.live.busy {
		m.initDialogs()
		m.writeError = ""
		m.clearOpen.Set(true)
	}
}

func (d *viewState) renderAuditManagementMenu(k desktopkit.Kit) {
	m := &d.audit.management
	k.Menu(desktopkit.MenuProps{
		Label: d.tr("管理审计日志"), Icon: desktopkit.IconMore, IconOnly: true,
		Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall,
		ReadItems: func() []desktopkit.MenuEntry {
			d.viewRevision().Get()
			unavailable, writing, exporting := d.auditManagementStatus()
			return []desktopkit.MenuEntry{
				{ID: "export", Label: d.tr("导出审计日志…"), Icon: desktopkit.IconDownload, Disabled: unavailable || exporting || m.export == nil},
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
				d.openAuditRetention(d.audit.availability.RetentionDays)
			case "clear":
				d.openAuditClear()
			}
		},
	}).Key("audit-management")
}

func (d *viewState) renderAuditManagementDialogs(k desktopkit.Kit) {
	m := &d.audit.management
	m.initDialogs()
	rev := d.viewRevision()
	cancel := d.tr("取消")
	k.AlertDialog(desktopkit.AlertDialogProps{
		Open: m.exportOpen, Title: d.tr("导出审计日志"),
		ConfirmLabel: d.tr("选择保存位置…"), CancelLabel: cancel, OnConfirm: d.exportAudit,
	}, func() {
		hasSelection := func() bool { rev.Get(); return d.audit.selectedID != "" }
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
			return m.retention.Get() == strconv.Itoa(d.audit.availability.RetentionDays)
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
	l := d.live
	m := &d.audit.management
	if l == nil || m.export == nil || !m.exportSince.IsZero() {
		return
	}
	query := d.auditQuery()
	query.Limit = 0
	if m.scope.Peek() == "selected" && d.audit.selectedID != "" {
		query = engineapi.AuditListQuery{TraceID: d.audit.selectedID}
	}
	m.exportSince = time.Now()
	l.scheduleWake(d)
	d.publishView()
	export, format := m.export, m.format.Peek()
	session := d.audit.ctx
	// Native Save can stay open while the user chooses a file.
	go func() {
		ctx, cancel := context.WithTimeout(session, 5*time.Minute)
		defer cancel()
		path, err := export(ctx, format, query)
		apply := func() {
			if session.Err() != nil {
				return
			}
			m.exportSince = time.Time{}
			if err != nil {
				d.toastError(d.tr("无法导出审计日志。请重试。"), desktopkit.ToastOptions{ID: "audit-export"})
			} else if path != "" {
				d.toastSuccess(d.tr("已导出审计日志"), desktopkit.ToastOptions{ID: "audit-export", Description: path})
			}
		}
		select {
		case l.results <- apply:
			l.wake()
		case <-session.Done():
		}
	}()
}

func (d *viewState) saveAuditRetention() {
	m := &d.audit.management
	days, err := strconv.Atoi(m.retention.Peek())
	if err != nil || (days != 7 && days != 30 && days != 90) {
		return
	}
	d.runAuditWrite(func(ctx context.Context) (func(), error) {
		if err := d.live.client.SetAuditRetention(ctx, days); err != nil {
			return nil, err
		}
		return func() {
			d.audit.availability.RetentionDays = days
			m.retentionOpen.Set(false)
			d.invalidateAuditReads()
		}, nil
	}, "无法保存审计日志保留期。请重试。")
}

func (d *viewState) clearAudit() {
	d.runAuditWrite(func(ctx context.Context) (func(), error) {
		receipt, err := d.live.client.ClearAudit(ctx)
		if err != nil {
			return nil, err
		}
		return func() {
			d.audit.management.clearOpen.Set(false)
			d.invalidateAuditReads()
			d.audit.perf.requestSeq++
			d.audit.perf.loading = false
			d.audit.perf.loadingSince = time.Time{}
			d.audit.perf.lastLoadedAt = time.Time{}
			d.audit.perf.loaded = false
			d.audit.perf.data = engineapi.AuditPluginPerfResult{}
			d.audit.perf.background = engineapi.AuditBackgroundPerfResult{}
			d.audit.perf.backgroundLoaded = false
			d.audit.perf.backgroundSelection = ""
			d.audit.traces = nil
			d.audit.availability.Gaps = nil
			d.audit.availability.DroppedCount = 0
			d.audit.returnTraceID = ""
			d.selectAuditTrace("")
			if (d.auditNavValue() == "all" || d.auditNavValue() == "system") && strings.TrimSpace(d.audit.search) == "" && strings.TrimSpace(d.audit.targetFilter) == "" {
				d.audit.traces = []engineapi.AuditTraceSummary{receipt.Trace}
				d.selectAuditTrace(receipt.Trace.TraceID)
				d.audit.detail = &receipt
				d.audit.detailLoadedID = receipt.Trace.TraceID
				d.audit.cacheDetail(receipt.Trace.TraceID, receipt, false)
			}
			d.toastSuccess(d.tr("已清空审计日志"), desktopkit.ToastOptions{ID: "audit-clear"})
		}, nil
	}, "无法清空审计日志。请重试。")
}

func (d *viewState) runAuditWrite(work func(context.Context) (func(), error), failure string) {
	defer d.publishView()
	l := d.live
	m := &d.audit.management
	if l == nil || l.busy || !m.writeSince.IsZero() {
		return
	}
	m.writeError = ""
	m.writeSince = time.Now()
	if !d.enqueueAudit(func(ctx context.Context) func() {
		apply, err := work(ctx)
		return func() {
			if err != nil {
				m.writeError = failure
			} else {
				apply()
			}
			m.writeSince = time.Time{}
		}
	}) {
		m.writeSince = time.Time{}
		m.writeError = failure
		return
	}
	l.scheduleWake(d)
}

func (d *viewState) invalidateAuditReads() {
	d.audit.readRevision++
	d.audit.loading = false
	d.audit.clearDetailLoading()
	d.audit.clearDetailCache()
	d.audit.dirty = true
	d.audit.nextCursor = ""
}
