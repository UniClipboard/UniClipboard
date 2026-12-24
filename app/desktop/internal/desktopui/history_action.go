package desktopui

import (
	"context"
	"fmt"
	"image"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
)

func (d *viewState) runHistoryAction(id, key string) {
	l := d.live
	if l == nil || l.Busy {
		return
	}
	action := l.Browse.History.PrepareAction(l.actions, id, key)
	title, pluginLabel := d.tr(action.Title), d.actionPluginLabel(action.PluginID)
	selected, save := d.live.Browse.Selected, d.saveExportFile
	l.Browse.Invalidate()
	l.StartBusy("正在处理…")
	l.Message = ""
	d.live.Toasts.Info(fmt.Sprintf(d.tr("正在执行「%s」…"), title), desktopkit.ToastOptions{
		ID: toastIDActionRun, Loading: true, Duration: desktopkit.ToastPersistent, NonDismissible: true,
		Actions: []desktopkit.ToastAction{{
			Label: d.tr("取消"), Variant: "secondary", KeepOpen: true, OnClick: action.Cancel,
		}},
	})
	if !l.EnqueueWithin(func(ctx context.Context) func() {
		out := action.Execute(ctx, title, save)
		qr := encodeActionQRImage(out.URL)
		return func() {
			if l.Context.Err() != nil {
				action.Cancel()
				return
			}
			action.Finish(&out, d.live.Browse.OpenExternalURL, d.openFile)
			l.StopBusy()
			l.Browse.History.Changed()
			d.showHistoryAction(title, pluginLabel, selected, out, qr)
		}
	}, history.ActionTimeout) {
		action.Cancel()
		l.StopBusy()
		d.toastDismiss(toastIDActionRun)
	}
}

func (d *viewState) showHistoryAction(title, pluginLabel, selected string, out history.ActionOutcome, qr *image.NRGBA) {
	l := d.live
	switch out.Kind {
	case history.Failed:
		l.Message = l.ErrorMessage(out.Err)
		d.live.Notice = "操作失败"
		d.live.Toasts.Update(toastIDActionRun, fmt.Sprintf(d.tr("「%s」执行失败"), title), desktopkit.ToastOptions{
			Description: d.tr(l.Message), Status: desktopkit.ToastError, Duration: 4 * time.Second,
		})
	case history.Cancelled:
		l.Message, d.live.Notice = "", ""
		if out.Notify {
			d.live.Toasts.Update(toastIDActionRun, fmt.Sprintf(d.tr("已取消「%s」"), title), desktopkit.ToastOptions{
				Status: desktopkit.ToastWarning, Duration: 3 * time.Second,
			})
		} else {
			d.toastDismiss(toastIDActionRun)
		}
	case history.Opened:
		if out.Notify {
			d.live.Toasts.Update(toastIDActionRun, fmt.Sprintf(d.tr("已执行「%s」"), title), desktopkit.ToastOptions{
				Status: desktopkit.ToastSuccess, Duration: 3 * time.Second,
			})
		} else {
			d.toastDismiss(toastIDActionRun)
		}
	case history.Notice:
		d.live.Toasts.Update(toastIDActionRun, out.Text, desktopkit.ToastOptions{
			Status: desktopkit.ToastSuccess, Duration: 3 * time.Second,
		})
	case history.ExportCancelled:
		l.Message, d.live.Notice = "", ""
		d.toastDismiss(toastIDActionRun)
	case history.Exported:
		l.Message, d.live.Notice = "", ""
		successTitle := d.tr("已导出文件")
		if out.ExportImage {
			successTitle = d.tr("已导出图片")
		}
		savedPath := out.ExportPath
		d.live.Toasts.Update(toastIDActionRun, successTitle, desktopkit.ToastOptions{
			Description: filepath.Base(savedPath), Status: desktopkit.ToastSuccess, Duration: 5 * time.Second,
			Actions: []desktopkit.ToastAction{{
				Label: d.revealInFolderLabel(), Variant: "secondary",
				OnClick: func() { _ = d.revealHistoryPath(savedPath) },
			}},
		})
	case history.Committed:
		d.showCommittedAction(title, pluginLabel, selected, out, qr)
	}
}

func (d *viewState) showCommittedAction(title, pluginLabel, selected string, out history.ActionOutcome, qr *image.NRGBA) {
	if out.Select && out.HistoryID != "" {
		d.focusHistoryItem(out.HistoryID)
	}
	d.live.Message, d.live.Notice = "", ""
	if out.Copied && (d.live.Browse.Selected == selected || out.Select) {
		d.live.Notice = "已复制"
	}
	if out.ApplyFailed {
		d.live.Toasts.Update(toastIDActionRun, d.tr("已保存到历史，但未能写入剪贴板。"), desktopkit.ToastOptions{
			Status: desktopkit.ToastWarning, Duration: 4 * time.Second,
		})
		if !out.Present {
			d.live.Message = opening.ActionApplyFailed
			d.live.Notice = "操作失败"
		}
	} else if !out.Present && out.Notify {
		msg := fmt.Sprintf(d.tr("已完成「%s」"), title)
		if out.Copied {
			msg = fmt.Sprintf(d.tr("已完成「%s」· 已复制"), title)
		}
		d.live.Toasts.Update(toastIDActionRun, msg, desktopkit.ToastOptions{Status: desktopkit.ToastSuccess, Duration: 4 * time.Second})
	} else {
		d.toastDismiss(toastIDActionRun)
	}
	if out.Present {
		d.actionResult = actionResultState{
			open: true, title: title, plugin: pluginLabel, historyID: out.HistoryID,
			text: out.Text, url: out.URL, qr: newActionResultQR(qr), copied: out.Copied,
			applyFailed: out.ApplyFailed, truncated: out.Truncated,
		}
	}
}
