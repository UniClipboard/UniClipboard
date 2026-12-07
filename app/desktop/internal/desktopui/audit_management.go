package desktopui

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
)

type auditManagementState struct {
	export                               func(context.Context, string, engine.AuditListQuery) (string, error)
	exportOpen, retentionOpen, clearOpen bool
	exportSince, writeSince              time.Time
	format, scope, retention, writeError string
}

func (m *auditManagementState) dialogOpen() bool {
	return m.exportOpen || m.retentionOpen || m.clearOpen
}

// SetAuditExporter binds the Desktop-owned save dialog and destination writer.
// The callback runs on a worker. An empty path indicates cancellation.
func (s *Desktop) SetAuditExporter(export func(context.Context, string, engine.AuditListQuery) (string, error)) {
	s.d.audit.management.export = export
}

func (d *viewState) auditManagementStatus() (unavailable, writing, exporting bool) {
	m := &d.audit.management
	unavailable = d.live == nil || !d.audit.loaded || d.audit.availability.Status == "unavailable"
	writing = !m.writeSince.IsZero() && time.Since(m.writeSince) >= foregroundLoadingIndicatorDelay
	exporting = !m.exportSince.IsZero() && time.Since(m.exportSince) >= foregroundLoadingIndicatorDelay
	return unavailable, writing, exporting
}

func (d *viewState) openAuditExport(scope string) {
	m := &d.audit.management
	if m.exportSince.IsZero() {
		m.format, m.scope, m.exportOpen = "jsonl", scope, true
	}
}

func (d *viewState) openAuditRetention(days int) {
	m := &d.audit.management
	if m.writeSince.IsZero() && (d.live == nil || !d.live.busy) {
		m.retention = strconv.Itoa(days)
		m.writeError, m.retentionOpen = "", true
	}
}

func (d *viewState) openAuditClear() {
	m := &d.audit.management
	if m.writeSince.IsZero() && (d.live == nil || !d.live.busy) {
		m.writeError, m.clearOpen = "", true
	}
}

func (d *viewState) renderAuditManagementMenu(c *ui.Context, k desktopkit.Kit) {
	m := &d.audit.management
	unavailable, writing, exporting := d.auditManagementStatus()
	_, choice := k.Menu(c, desktopkit.MenuProps{
		Label:    d.tr("管理审计日志"),
		Icon:     desktopkit.IconMore,
		IconOnly: true,
		Variant:  desktopkit.Subtle,
		Size:     desktopkit.SizeSmall,
		Items: []desktopkit.MenuEntry{
			{ID: "export", Label: d.tr("导出审计日志…"), Icon: desktopkit.IconDownload, Disabled: unavailable || exporting || m.export == nil},
			{ID: "retention", Label: d.tr("审计日志保留期…"), Icon: desktopkit.IconSettings, Disabled: unavailable || writing},
			{ID: "clear", Label: d.tr("清空审计日志…"), Icon: desktopkit.IconDelete, Destructive: true, Disabled: unavailable || writing},
		},
	})
	if unavailable {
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
}

func (d *viewState) renderAuditManagementDialogs(c *ui.Context, k desktopkit.Kit) {
	m := &d.audit.management
	cancel := d.tr("取消")
	if r := k.AlertDialog(c.Key("export"), desktopkit.AlertDialogProps{
		Open:         &m.exportOpen,
		Title:        d.tr("导出审计日志"),
		ConfirmLabel: d.tr("选择保存位置…"),
		CancelLabel:  cancel,
	}, func() {
		scopes := []desktopkit.SelectItem{{Value: "filtered", Label: d.tr("当前筛选结果")}}
		if d.audit.selectedID != "" {
			scopes = append(scopes, desktopkit.SelectItem{Value: "selected", Label: d.tr("当前追踪")})
		} else {
			m.scope = "filtered"
		}
		k.Select(c.Key("scope"), desktopkit.SelectProps{Label: d.tr("导出范围"), Value: &m.scope, Items: scopes})
		k.Select(c.Key("format"), desktopkit.SelectProps{Label: d.tr("文件格式"), Value: &m.format, Items: []desktopkit.SelectItem{
			{Value: "jsonl", Label: "JSONL"},
			{Value: "csv", Label: "CSV"},
		}})
	}); r.Confirmed {
		d.exportAudit()
	}

	var retentionBusy, clearBusy string
	if !m.writeSince.IsZero() && time.Since(m.writeSince) >= foregroundLoadingIndicatorDelay {
		if m.retentionOpen {
			retentionBusy = d.tr("正在处理…")
		}
		if m.clearOpen {
			clearBusy = d.tr("正在处理…")
		}
	}
	if r := k.AlertDialog(c.Key("retention"), desktopkit.AlertDialogProps{
		Open:              &m.retentionOpen,
		Title:             d.tr("审计日志保留期"),
		Description:       d.tr("超过保留期的审计记录会被删除。"),
		ConfirmLabel:      d.tr("保存"),
		CancelLabel:       cancel,
		KeepOpenOnConfirm: true,
		ConfirmDisabled:   m.retention == strconv.Itoa(d.audit.availability.RetentionDays),
		BusyLabel:         retentionBusy,
		Error:             d.tr(m.writeError),
	}, func() {
		k.Select(c.Key("days"), desktopkit.SelectProps{Label: d.tr("审计日志保留期"), Value: &m.retention, Disabled: retentionBusy != "", Items: []desktopkit.SelectItem{
			{Value: "7", Label: d.tr("7 天")},
			{Value: "30", Label: d.tr("30 天")},
			{Value: "90", Label: d.tr("90 天")},
		}})
	}); r.Confirmed {
		d.saveAuditRetention()
	}
	if r := k.AlertDialog(c.Key("clear"), desktopkit.AlertDialogProps{
		Open:              &m.clearOpen,
		Title:             d.tr("清空审计日志？"),
		Description:       d.tr("此操作将删除本机审计记录并保留一条清空回执。此操作无法撤销。"),
		ConfirmLabel:      d.tr("清空"),
		CancelLabel:       cancel,
		Destructive:       true,
		KeepOpenOnConfirm: true,
		BusyLabel:         clearBusy,
		Error:             d.tr(m.writeError),
	}, nil); r.Confirmed {
		d.clearAudit()
	}
}

func (d *viewState) exportAudit() {
	l := d.live
	m := &d.audit.management
	if l == nil || m.export == nil || !m.exportSince.IsZero() {
		return
	}
	query := d.auditQuery()
	query.Limit = 0
	if m.scope == "selected" && d.audit.selectedID != "" {
		query = engine.AuditListQuery{TraceID: d.audit.selectedID}
	}
	m.exportSince = time.Now()
	l.scheduleWake(d)
	export, format := m.export, m.format
	// Native Save can stay open while the user chooses a file.
	go func() {
		ctx, cancel := context.WithTimeout(l.ctx, 5*time.Minute)
		defer cancel()
		path, err := export(ctx, format, query)
		apply := func() {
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
		case <-l.ctx.Done():
		}
	}()
}

func (d *viewState) saveAuditRetention() {
	m := &d.audit.management
	days, err := strconv.Atoi(m.retention)
	if err != nil || (days != 7 && days != 30 && days != 90) {
		return
	}
	d.runAuditWrite(func(ctx context.Context) (func(), error) {
		if err := d.live.client.SetAuditRetention(ctx, days); err != nil {
			return nil, err
		}
		return func() {
			d.audit.availability.RetentionDays = days
			m.retentionOpen = false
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
			d.audit.management.clearOpen = false
			d.invalidateAuditReads()
			d.audit.perf.loaded = false
			d.audit.perf.data = engine.AuditPluginPerfResult{}
			d.audit.perf.background = engine.AuditBackgroundPerfResult{}
			d.audit.perf.backgroundLoaded = false
			d.audit.perf.backgroundSelection = ""
			d.audit.traces = nil
			d.audit.availability.Gaps = nil
			d.audit.availability.DroppedCount = 0
			d.audit.returnTraceID = ""
			d.selectAuditTrace("")
			if (d.auditNavValue() == "all" || d.auditNavValue() == "system") && strings.TrimSpace(d.audit.search) == "" && strings.TrimSpace(d.audit.targetFilter) == "" {
				d.audit.traces = []engine.AuditTraceSummary{receipt.Trace}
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
	l := d.live
	m := &d.audit.management
	if l == nil || l.busy || !m.writeSince.IsZero() {
		return
	}
	m.writeError = ""
	m.writeSince = time.Now()
	if !l.enqueue(func(ctx context.Context) func() {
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
