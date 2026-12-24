package desktopui

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/audit"
	auditui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/audit"
	pluginui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/plugins"
)

// SetAuditExporter binds the host's save dialog and destination writer.
func (s *Desktop) SetAuditExporter(save audit.Destination) {
	l := s.d.live
	l.auditExporter = save
	if s.d.audit != nil {
		s.d.audit.SetDestination(save)
	}
}

func (d *viewState) setAuditEnabled(enabled bool) {
	if (d.audit != nil) == enabled {
		return
	}
	l := d.live
	if enabled {
		page := auditui.New(auditui.Host{
			CanWrite:  func() bool { return !l.Busy },
			Translate: d.tr, SourceName: d.live.Browse.SourceName, ChannelName: d.channelDisplayName,
			Copy: d.live.Browse.CopyPreviewText, Success: d.live.ToastSuccess, Error: d.live.ToastError,
			BuiltinName: pluginui.BuiltinName,
			Targets: func(yield func(id, name string, channel bool)) {
				for _, p := range d.live.Browse.Sources {
					yield(p.ID, p.Name, false)
				}
				for _, p := range d.live.Devices.Channels() {
					yield(p.ID, p.Name, true)
				}
			},
			Resend: func(id string) { d.startHistorySend(id, "all") },
			RevealHistory: func(id string) {
				d.selectEntry(id)
				d.setWorkspace("history")
				d.inspector = true
				d.publishView()
			},
		}, func(observe func(desktopmodel.AuditPage)) audit.Session {
			l.audit = l.OpenAudit(func(value desktopmodel.AuditPage) {
				observe(value)
				l.Schedule()
			})
			return l.audit
		})
		d.audit = page
		d.audit.SetDestination(l.auditExporter)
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
	d.audit.SetVisible(false)
	d.audit, l.audit = nil, nil
	l.Schedule()
}

// Prewarm can select the opening workspace without mounting a view. Attach
// only when the window is live, and detach on navigation or view teardown.
func (d *viewState) bindAuditVisit() {
	if d.audit != nil {
		d.audit.SetVisible(d.page == "audit" && d.workspaceLayout != nil)
	}
}
