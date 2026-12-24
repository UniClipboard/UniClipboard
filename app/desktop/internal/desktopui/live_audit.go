package desktopui

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/audit"
)

// SetAuditExporter binds the host's save dialog and destination writer.
func (s *Desktop) SetAuditExporter(save audit.Destination) {
	l := s.d.live
	l.auditExporter = save
	if l.audit != nil {
		l.audit.SetDestination(save)
		s.d.audit.canExport = save != nil
	}
}

func (d *viewState) setAuditEnabled(enabled bool) {
	if (d.audit != nil) == enabled {
		return
	}
	l := d.live
	if enabled {
		workspace := &auditWorkspaceState{
			canWrite:  func() bool { return !l.busy },
			canExport: l.auditExporter != nil,
		}
		l.audit = l.OpenAudit(func(page desktopmodel.AuditPage) {
			workspace.AuditPage = page
			l.scheduleWake(&d.historyView)
		})
		l.audit.SetDestination(l.auditExporter)
		workspace.actions = l.audit
		d.audit = workspace
		return
	}
	if d.page == "audit" {
		d.returnToHistory()
	}
	if d.prevWorkspace == "audit" {
		d.prevWorkspace = "history"
	}
	if d.shortcutReturnPage == "audit" {
		d.shortcutReturnPage = "history"
	}
	l.audit.Hide()
	d.audit, l.audit = nil, nil
	l.scheduleWake(&d.historyView)
}

// Prewarm can select the opening workspace without mounting a view. Attach
// only when the window is live, and detach on navigation or view teardown.
func (d *viewState) bindAuditVisit() {
	if d.live == nil || d.live.audit == nil {
		return
	}
	s := d.live.audit
	if d.page != "audit" || d.workspaceLayout == nil {
		s.Hide()
	} else if !s.Visible() {
		s.Show(d.auditFilter(), d.auditPerfWindow(), d.auditPerfRuntime())
	}
}
