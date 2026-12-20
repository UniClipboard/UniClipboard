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
	op       plugin.ManagementOperation
	id       string
	stop     context.CancelFunc
	done     chan struct{}
	submit   chan struct{}
	text     string
	image    *ui.Bitmap
	signedIn bool
}

func (d *viewState) hasManagement(item api.PluginInfo) bool {
	return len(item.Management) > 0 && item.Configured && item.RunningVersion != "" && !item.Restart && d.live != nil
}

func (d *viewState) managementGroup(k desktopkit.Kit, item api.PluginInfo) {
	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("插件设置")}, func() { d.managementButtons(k, item) }).Key("management-settings")
}

func (d *viewState) managementButtons(k desktopkit.Kit, item api.PluginInfo) {
	if !d.hasManagement(item) {
		return
	}
	for _, op := range item.Management {
		k.SettingsRow(desktopkit.SettingsRowProps{}, nil, func() {
			k.Button(op.Label, desktopkit.ButtonProps{}).Key("management-" + op.ID).OnClick(func() { d.openManagement(item.ID, op) })
		}).Key("operation-" + op.ID)
	}
}

func (d *viewState) openManagement(id string, op plugin.ManagementOperation) {
	previous := d.pluginSettings.managementDone
	if old := d.pluginSettings.management; old != nil {
		old.stop()
		old.clear()
	}
	l := d.live
	ctx, cancel := context.WithCancel(l.ctx)
	dialog := &managementDialog{id: id, op: op, done: make(chan struct{}), stop: cancel}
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
		success := dialog.run(ctx, l, func(snapshot engineapi.ManagementSnapshot, submit chan struct{}) {
			l.postManagement(ctx, func() {
				if d.pluginSettings.management != dialog {
					return
				}
				dialog.show(snapshot, submit)
				d.publishView()
			})
		})
		l.postManagement(ctx, func() {
			if d.pluginSettings.management != dialog {
				return
			}
			if success && dialog.loginQR() {
				dialog.clear()
				dialog.signedIn = true
				dialog.text = d.tr("登录成功")
				d.publishView()
			} else {
				d.closeManagement(dialog)
				if success {
					d.toastSuccess(d.tr("已完成"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
				} else {
					d.toastError(d.tr("操作失败"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
				}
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

func (m *managementDialog) run(ctx context.Context, l *liveState, show func(engineapi.ManagementSnapshot, chan struct{})) bool {
	cmd := engineapi.ManagementCommand{Instance: engineapi.PluginID(m.id), Authorization: rand.Text() + rand.Text(), Profile: "instance-display-wait-v1"}
	call := func(method string) (engineapi.ManagementSnapshot, error) {
		cmd.Method = method
		cmd.Request = rand.Text()
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
		defer cancel()
		return l.client.ManagePlugin(bounded, cmd)
	}
	desc, err := call("describe")
	if err != nil || ctx.Err() != nil || !slices.Contains(desc.Available, m.op.ID) {
		return false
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
			return false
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
				return false
			}
			submit := make(chan struct{})
			show(revealed, submit)
			select {
			case <-ctx.Done():
				return false
			case <-time.After(time.Until(time.UnixMilli(out.Expires))):
				show(engineapi.ManagementSnapshot{}, nil)
				return false
			case <-submit:
				if ctx.Err() != nil || time.Now().UnixMilli() >= out.Expires {
					return false
				}
				cmd.Acknowledge = true
			}
		} else {
			show(out, nil)
			select {
			case <-ctx.Done():
				return false
			case <-time.After(350 * time.Millisecond):
			}
		}
		method := "read"
		if cmd.Acknowledge {
			method = "submit"
		}
		next, callErr := call(method)
		if callErr != nil {
			return false
		}
		out = next
	}
	return out.Status == "succeeded"
}

func (m *managementDialog) clear()        { m.image = nil; m.text = ""; m.submit = nil }
func (m *managementDialog) loginQR() bool { return m.op.ID == "login" && m.image != nil }

func (m *managementDialog) show(out engineapi.ManagementSnapshot, submit chan struct{}) {
	if out.Kind == "wait" && m.loginQR() && time.Now().UnixMilli() < out.Expires {
		return
	}
	m.clear()
	if time.Now().UnixMilli() >= out.Expires {
		return
	}
	if out.Kind == "wait" {
		m.text = strconv.Itoa(out.Progress) + "%"
		return
	}
	m.text = out.Text
	m.submit = submit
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
						ui.Image(b).Fit(ui.Contain).Key("management-image").Style(s.Width(184), s.Height(184)).Role(ui.RoleImage).Label(m.op.Label).DrawOver(func(_ *ui.Painter, r ui.Rect) {
							// The display/wait profile only acknowledges display. The phone authorizes login.
							if r.W > 0 && r.H > 0 && d.pluginSettings.management == m && m.image == b && m.loginQR() && m.submit != nil {
								close(m.submit)
								m.submit = nil
							}
						})
					}
				})
				ui.DynamicOn(func() string { d.viewRevision().Get(); return m.text }, func(text string) { k.Text(text, desktopkit.TextProps{}).Key("management-message") })
			})
			d.managementControls(k, m)
		})
	})
}

func (d *viewState) managementControls(k desktopkit.Kit, m *managementDialog) {
	ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
		k.Button(d.tr("关闭"), desktopkit.ButtonProps{}).Key("management-close").OnClick(func() { d.closeManagement(m) })
		ui.DynamicOn(func() bool { d.viewRevision().Get(); return m.signedIn }, func(done bool) {
			if !done {
				k.Button(d.tr("刷新"), desktopkit.ButtonProps{}).Key("management-refresh").OnClick(func() { d.openManagement(m.id, m.op) })
			}
		})
		ui.DynamicOn(func() bool { d.viewRevision().Get(); return m.submit != nil && !m.loginQR() }, func(manual bool) {
			if manual {
				k.Button(d.tr("继续"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("management-submit").OnClick(func() {
					if m.submit != nil && !m.loginQR() {
						close(m.submit)
						m.clear()
						d.publishView()
					}
				})
			}
		})
	})
}
