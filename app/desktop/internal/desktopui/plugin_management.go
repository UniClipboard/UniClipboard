package desktopui

import (
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/skip2/go-qrcode"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
)

type managementDialog struct {
	op      plugin.ManagementOperation
	id      string
	stop    context.CancelFunc
	done    chan struct{}
	submit  chan bool
	text    string
	image   *ui.Bitmap
	display bool
}

func (d *viewState) hasManagement(item api.PluginInfo) bool {
	return len(item.Management) > 0 && item.Configured && item.RunningVersion != "" && !item.Restart && d.live != nil
}

type managementAvailability struct {
	available []string
	failed    bool
}

func managementCommand(id string) engineapi.ManagementCommand {
	return engineapi.ManagementCommand{Instance: engineapi.PluginID(id), Authorization: rand.Text() + rand.Text(), Profile: "instance-display-wait-v1"}
}

// Own the request at the instance detail, outside the form's remounts.
// NewAsync cancels obsolete requests and drops late replies on navigation.
func (d *viewState) watchManagement(id string) {
	l := d.live
	type key struct {
		service string
		done    <-chan struct{}
	}
	d.pluginSettings.availability = ui.NewAsync(func() key {
		d.viewRevision().Get()
		return key{l.history.ServiceID(), d.pluginSettings.managementDone}
	}, func(ctx context.Context, k key) (managementAvailability, error) {
		if k.done != nil {
			select {
			case <-k.done:
			case <-ctx.Done():
				return managementAvailability{}, ctx.Err()
			}
		}
		ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		cmd := managementCommand(id)
		cmd.Method = "describe"
		cmd.Request = rand.Text()
		desc, err := l.client.ManagePlugin(ctx, cmd)
		return managementAvailability{available: desc.Available, failed: err != nil}, nil
	})
}

func (d *viewState) managementGroup(k desktopkit.Kit, item api.PluginInfo) {
	d.managementRows(k, item, true)
}

func (d *viewState) managementButtons(k desktopkit.Kit, item api.PluginInfo) {
	d.managementRows(k, item, false)
}

func (d *viewState) managementRows(k desktopkit.Kit, item api.PluginInfo, standalone bool) {
	if !d.hasManagement(item) {
		return
	}
	request := d.pluginSettings.availability
	ui.Dynamic(func() {
		var result managementAvailability
		if ui.IsPending(func() { result = request.Get() }) || !result.failed && len(result.available) == 0 {
			return
		}
		rows := func() {
			if result.failed {
				k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("操作失败")}, nil, func() {
					k.Button(d.tr("重试"), desktopkit.ButtonProps{}).OnClick(func() { ui.Refresh(request) })
				})
				return
			}
			for _, op := range item.Management {
				if !slices.Contains(result.available, op.ID) {
					continue
				}
				k.SettingsRow(desktopkit.SettingsRowProps{}, nil, func() {
					k.Button(op.Label, desktopkit.ButtonProps{}).Key("management-" + op.ID).OnClick(func() { d.openManagement(item.ID, op) })
				}).Key("operation-" + op.ID)
			}
		}
		if standalone {
			k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("插件设置")}, rows).Key("management-settings")
		} else {
			rows()
		}
	})
}

func (d *viewState) openManagement(id string, op plugin.ManagementOperation) {
	previous := d.pluginSettings.managementDone
	if old := d.pluginSettings.management; old != nil {
		old.stop()
		old.clear()
	}
	l := d.live
	ctx, cancel := context.WithCancel(l.ctx)
	dialog := &managementDialog{id: id, op: op, done: make(chan struct{}), submit: make(chan bool, 1), stop: cancel}
	d.pluginSettings.managementDone = dialog.done
	d.pluginSettings.management = dialog
	d.publishView()
	go func() {
		defer close(dialog.done)
		if previous != nil {
			<-previous
		}
		if ctx.Err() != nil {
			return
		}
		result := dialog.run(ctx, l, func(snapshot engineapi.ManagementSnapshot) {
			l.postManagement(ctx, func() {
				if d.pluginSettings.management != dialog {
					return
				}
				dialog.show(snapshot)
				d.publishView()
			})
		})
		l.postManagement(ctx, func() {
			if d.pluginSettings.management != dialog {
				return
			}
			d.closeManagement(dialog)
			switch result {
			case managementSucceeded:
				d.toastSuccess(d.tr("已完成"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
			case managementFailed:
				d.toastError(d.tr("操作失败"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
			}
			if f := d.pluginSettings.form; f != nil && d.pluginSettings.id == id {
				d.refreshPluginForm(id, f, nil)
			}
		})
	}()
}

func (l *liveState) postManagement(ctx context.Context, apply func()) {
	select {
	case <-ctx.Done():
	case l.results <- apply:
		l.wake()
	}
}

type managementOutcome int

const (
	managementFailed managementOutcome = iota
	managementUnavailable
	managementSucceeded
)

func (m *managementDialog) run(ctx context.Context, l *liveState, show func(engineapi.ManagementSnapshot)) managementOutcome {
	cmd := managementCommand(m.id)
	call := func(method string) (engineapi.ManagementSnapshot, error) {
		cmd.Method = method
		cmd.Request = rand.Text()
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
		defer cancel()
		return l.client.ManagePlugin(bounded, cmd)
	}
	desc, err := call("describe")
	if err != nil || ctx.Err() != nil {
		return managementFailed
	}
	if !slices.Contains(desc.Available, m.op.ID) {
		return managementUnavailable
	}
	cmd.Subject = desc.Subject
	cmd.Operation = m.op.ID
	out, err := call("start")
	if err != nil {
		// Recover the same mutation if its first response was lost.
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
		out, err = l.client.ManagePlugin(bounded, cmd)
		cancel()
		if err != nil {
			return managementFailed
		}
	}
	cmd.Run = out.Run
	defer func() {
		if out.Status == "running" {
			_, _ = call("cancel")
		}
	}()
	for out.Status == "running" && ctx.Err() == nil {
		cmd.Revision = out.Revision
		cmd.Step = out.Step
		cmd.Acknowledge = false
		if out.Kind == "display" {
			revealed, revealErr := call("reveal")
			if revealErr != nil {
				return managementFailed
			}
			show(revealed)
			select {
			case <-ctx.Done():
				return managementFailed
			case <-time.After(time.Until(time.UnixMilli(out.Expires))):
				show(engineapi.ManagementSnapshot{})
				return managementFailed
			case <-m.submit:
				cmd.Acknowledge = true
			}
		} else {
			show(out)
			select {
			case <-ctx.Done():
				return managementFailed
			case <-time.After(350 * time.Millisecond):
			}
		}
		method := "read"
		if cmd.Acknowledge {
			method = "submit"
		}
		next, callErr := call(method)
		if callErr != nil {
			return managementFailed
		}
		out = next
	}
	if out.Status == "succeeded" {
		return managementSucceeded
	}
	return managementFailed
}

func (m *managementDialog) clear() { m.image = nil; m.text = ""; m.display = false }
func (m *managementDialog) show(out engineapi.ManagementSnapshot) {
	m.clear()
	if time.Now().UnixMilli() >= out.Expires {
		return
	}
	if out.Kind == "wait" {
		m.text = strconv.Itoa(out.Progress) + "%"
		return
	}
	m.text = out.Text
	m.display = true
	if out.QR != "" {
		if img := encodeQRMatrixImage(out.QR, qrcode.Low, 512); img != nil {
			m.image = ui.NewBitmap(img)
		}
	}
}
func (d *viewState) closeManagement(m *managementDialog) {
	m.stop()
	m.clear()
	if d.pluginSettings.management == m {
		d.pluginSettings.management = nil
		d.publishView()
	}
}

func (d *viewState) managementModal(k desktopkit.Kit) {
	ui.DynamicOn(func() *managementDialog { d.viewRevision().Get(); return d.pluginSettings.management }, func(m *managementDialog) {
		if m == nil {
			return
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(next, _ bool) {
			if !next {
				d.closeManagement(m)
			}
		})
		k.Dialog(desktopkit.DialogProps{Open: open, Title: m.op.Label, Description: m.id, Width: 420}, func() {
			ui.Column().Key("management-content").Style(s.Height(244), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.DynamicOn(func() *ui.Bitmap { d.viewRevision().Get(); return m.image }, func(b *ui.Bitmap) {
					if b != nil {
						ui.Image(b).Fit(ui.Contain).Key("management-image").Style(s.Width(184), s.Height(184)).Role(ui.RoleImage).Label(m.op.Label)
					}
				})
				ui.DynamicOn(func() string { d.viewRevision().Get(); return m.text }, func(text string) { k.Text(text, desktopkit.TextProps{}).Key("management-message") })
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				k.Button(d.tr("关闭"), desktopkit.ButtonProps{}).Key("management-close").OnClick(func() { d.closeManagement(m) })
				k.Button(d.tr("刷新"), desktopkit.ButtonProps{}).Key("management-refresh").OnClick(func() { d.openManagement(m.id, m.op) })
				k.Button(d.tr("继续"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("management-submit").Disabled(func() bool { d.viewRevision().Get(); return !m.display }).OnClick(func() {
					if m.display {
						m.clear()
						d.publishView()
						select {
						case m.submit <- true:
						default:
						}
					}
				})
			})
		})
	})
}
