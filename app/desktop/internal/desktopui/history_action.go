package desktopui

import (
	"context"
	"fmt"
	"image"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
)

const actionApplyFailed = "动作结果已保存到历史记录。未能复制到剪贴板。"

func (d *viewState) runHistoryAction(id, key string) {
	l := d.live
	if l == nil || l.busy {
		return
	}
	action := l.read.History.PrepareAction(l.actions, id, key)
	title, pluginLabel := d.tr(action.Title), d.actionPluginLabel(action.PluginID)
	selected, save := d.live.read.Selected, d.saveExportFile
	l.read.Invalidate()
	l.startBusy("正在处理…")
	l.message = ""
	d.live.toasts.Info(fmt.Sprintf(d.tr("正在执行「%s」…"), title), desktopkit.ToastOptions{
		ID: toastIDActionRun, Loading: true, Duration: desktopkit.ToastPersistent, NonDismissible: true,
		Actions: []desktopkit.ToastAction{{
			Label: d.tr("取消"), Variant: "secondary", KeepOpen: true, OnClick: action.Cancel,
		}},
	})
	if !l.enqueueWithin(func(ctx context.Context) func() {
		out := action.Execute(ctx, title, save)
		qr := encodeActionQRImage(out.URL)
		return func() {
			if l.Context.Err() != nil {
				action.Cancel()
				return
			}
			action.Finish(&out, d.live.read.OpenExternalURL, d.openFile)
			l.stopBusy()
			l.read.History.Changed()
			d.showHistoryAction(title, pluginLabel, selected, out, qr)
		}
	}, history.ActionTimeout) {
		action.Cancel()
		l.stopBusy()
		d.toastDismiss(toastIDActionRun)
	}
}

func (d *viewState) showHistoryAction(title, pluginLabel, selected string, out history.ActionOutcome, qr *image.NRGBA) {
	l := d.live
	switch out.Kind {
	case history.Failed:
		l.message = l.errorMessage(out.Err)
		d.live.notice = "操作失败"
		d.live.toasts.Update(toastIDActionRun, fmt.Sprintf(d.tr("「%s」执行失败"), title), desktopkit.ToastOptions{
			Description: d.tr(l.message), Status: desktopkit.ToastError, Duration: 4 * time.Second,
		})
	case history.Cancelled:
		l.message, d.live.notice = "", ""
		if out.Notify {
			d.live.toasts.Update(toastIDActionRun, fmt.Sprintf(d.tr("已取消「%s」"), title), desktopkit.ToastOptions{
				Status: desktopkit.ToastWarning, Duration: 3 * time.Second,
			})
		} else {
			d.toastDismiss(toastIDActionRun)
		}
	case history.Opened:
		if out.Notify {
			d.live.toasts.Update(toastIDActionRun, fmt.Sprintf(d.tr("已执行「%s」"), title), desktopkit.ToastOptions{
				Status: desktopkit.ToastSuccess, Duration: 3 * time.Second,
			})
		} else {
			d.toastDismiss(toastIDActionRun)
		}
	case history.Notice:
		d.live.toasts.Update(toastIDActionRun, out.Text, desktopkit.ToastOptions{
			Status: desktopkit.ToastSuccess, Duration: 3 * time.Second,
		})
	case history.ExportCancelled:
		l.message, d.live.notice = "", ""
		d.toastDismiss(toastIDActionRun)
	case history.Exported:
		l.message, d.live.notice = "", ""
		successTitle := d.tr("已导出文件")
		if out.ExportImage {
			successTitle = d.tr("已导出图片")
		}
		savedPath := out.ExportPath
		d.live.toasts.Update(toastIDActionRun, successTitle, desktopkit.ToastOptions{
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
	d.live.message, d.live.notice = "", ""
	if out.Copied && (d.live.read.Selected == selected || out.Select) {
		d.live.notice = "已复制"
	}
	if out.ApplyFailed {
		d.live.toasts.Update(toastIDActionRun, d.tr("已保存到历史，但未能写入剪贴板。"), desktopkit.ToastOptions{
			Status: desktopkit.ToastWarning, Duration: 4 * time.Second,
		})
		if !out.Present {
			d.live.message = actionApplyFailed
			d.live.notice = "操作失败"
		}
	} else if !out.Present && out.Notify {
		msg := fmt.Sprintf(d.tr("已完成「%s」"), title)
		if out.Copied {
			msg = fmt.Sprintf(d.tr("已完成「%s」· 已复制"), title)
		}
		d.live.toasts.Update(toastIDActionRun, msg, desktopkit.ToastOptions{Status: desktopkit.ToastSuccess, Duration: 4 * time.Second})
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
