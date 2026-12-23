package desktopui

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

type lightweightCloseState struct {
	open      bool
	dismissed bool
	onConfirm func(dontAskAgain bool)
}

// SetLightweightCloseHandler configures whether the lightweight-mode close
// confirmation dialog is suppressed and registers the confirmation callback.
func (s *Desktop) SetLightweightCloseHandler(dismissed bool, onConfirm func(dontAskAgain bool)) {
	s.d.lightweightClose.dismissed = dismissed
	s.d.lightweightClose.onConfirm = onConfirm
}

// RequestLightweightClose reports whether a user-initiated main window close in
// lightweight mode may proceed immediately. When false, it opens the
// confirmation dialog and the caller must prevent the window close.
func (s *Desktop) RequestLightweightClose() bool {
	if s.d.lightweightClose.dismissed || s.d.lightweightClose.onConfirm == nil {
		return true
	}
	s.d.lightweightClose.open = true

	s.d.live.wake()

	return false
}

func (d *viewState) lightweightCloseDialog(k desktopkit.Kit) {
	state := &d.lightweightClose
	open := ui.NewSignal(state.open)
	suppressed := ui.NewSignal(false)
	ui.Watch(func() bool {
		d.viewRevision().Get()
		return state.open
	}, func(requested, _ bool) {
		open.Set(requested)
	})
	ui.Watch(open.Get, func(shown, wasShown bool) {
		if !shown && wasShown {
			state.open = false
			suppressed.Set(false)
			d.publishView()
		}
	})
	k.AlertDialog(desktopkit.AlertDialogProps{
		Open:              open,
		Title:             d.tr("轻量模式已开启"),
		Description:       d.tr("关闭窗口后仅保留后台同步服务，如需重新打开请点击应用图标。彻底停止服务可在设置中退出或运行 unic daemon stop。"),
		ConfirmLabel:      d.tr("知道了"),
		CancelLabel:       d.tr("回到正常模式"),
		KeepOpenOnConfirm: true,
		Suppression: &desktopkit.AlertSuppression{
			Label:   d.tr("不再提示"),
			Checked: suppressed,
		},
		OnConfirm: func() {
			dontAsk := suppressed.Peek()
			if dontAsk {
				state.dismissed = true
			}
			state.open = false
			open.Set(false)
			if state.onConfirm != nil {
				state.onConfirm(dontAsk)
			}
		},
		OnCancel: func() {
			state.open = false
			d.editSettings(settings.Mode("normal"))
			d.live.wake()
			d.publishView()
		},
	}, nil)
}
