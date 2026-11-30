package desktopui

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

type lightweightCloseState struct {
	open         bool
	dontAskAgain bool
	dismissed    bool
	onConfirm    func(dontAskAgain bool)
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
	s.d.lightweightClose.dontAskAgain = false
	if s.d.live != nil {
		s.d.live.wake()
	}
	return false
}

func (d *viewState) lightweightCloseDialog(c *ui.Context, k desktopkit.Kit) {
	if !d.lightweightClose.open {
		return
	}
	r := k.AlertDialog(c, desktopkit.AlertDialogProps{
		Open:         &d.lightweightClose.open,
		Title:        d.tr("轻量模式已开启"),
		Description:  d.tr("关闭窗口后仅保留后台同步服务，如需重新打开请点击应用图标。彻底停止服务可在设置中退出或运行 unic daemon stop。"),
		ConfirmLabel: d.tr("知道了"),
		CancelLabel:  d.tr("回到正常模式"),
		Suppression: &desktopkit.AlertSuppression{
			Label:   d.tr("不再提示"),
			Checked: &d.lightweightClose.dontAskAgain,
		},
	}, nil)
	if r.Confirmed {
		dontAsk := d.lightweightClose.dontAskAgain
		d.lightweightClose.dontAskAgain = false
		if dontAsk {
			d.lightweightClose.dismissed = true
		}
		if d.lightweightClose.onConfirm != nil {
			d.lightweightClose.onConfirm(dontAsk)
		}
		return
	}
	if r.Cancelled {
		d.lightweightClose.dontAskAgain = false
		if d.live != nil {
			cfg := d.live.config.Config
			cfg.Desktop.Mode = "normal"
			d.saveLiveConfig(cfg)
		} else {
			d.choices["mode"] = "normal"
		}
		return
	}
	if !d.lightweightClose.open {
		d.lightweightClose.dontAskAgain = false
	}
}
