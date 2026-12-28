package history

import (
	"context"
	"fmt"
	"image"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
)

func (d *Page) RunAction(id, key string) {
	if d.browser.Busy() {
		return
	}
	action := d.browser.History.PrepareAction(d.host.Actions(), id, key)
	title, pluginLabel := d.tr(action.Title), d.actionPluginLabel(action.PluginID)
	selected, save := d.browser.Selected, d.saveExportFile
	d.browser.Invalidate()
	d.host.Writer.StartBusy("正在处理…")
	d.host.Message("")
	d.browser.Toasts.Info(fmt.Sprintf(d.tr("正在执行「%s」…"), title), desktopkit.ToastOptions{
		ID: toastIDActionRun, Loading: true, Duration: desktopkit.ToastPersistent, NonDismissible: true,
		Actions: []desktopkit.ToastAction{{
			Label: d.tr("取消"), Variant: "secondary", KeepOpen: true, OnClick: action.Cancel,
		}},
	})
	if !d.host.Writer.EnqueueWithin(func(ctx context.Context) func() {
		out := action.Execute(ctx, title, save)
		qr := encodeActionQRImage(out.URL)
		return func() {
			if d.browser.Context.Err() != nil {
				action.Cancel()
				return
			}
			action.Finish(&out, d.browser.OpenExternalURL, d.openFile)
			d.host.Writer.StopBusy()
			d.browser.History.Changed()
			d.showHistoryAction(title, pluginLabel, selected, out, qr)
		}
	}, history.ActionTimeout) {
		action.Cancel()
		d.host.Writer.StopBusy()
		d.browser.Toasts.Dismiss(toastIDActionRun)
	}
}

func (d *Page) showHistoryAction(title, pluginLabel, selected string, out history.ActionOutcome, qr *image.NRGBA) {
	switch out.Kind {
	case history.Failed:
		message := d.host.Writer.ErrorMessage(out.Err)
		d.host.Message(message)
		d.host.Notice("操作失败")
		d.browser.Toasts.Update(toastIDActionRun, fmt.Sprintf(d.tr("「%s」执行失败"), title), desktopkit.ToastOptions{
			Description: d.tr(message), Status: desktopkit.ToastError, Duration: 4 * time.Second,
		})
	case history.Cancelled:
		d.host.Message("")
		d.host.Notice("")
		if out.Notify {
			d.browser.Toasts.Update(toastIDActionRun, fmt.Sprintf(d.tr("已取消「%s」"), title), desktopkit.ToastOptions{
				Status: desktopkit.ToastWarning, Duration: 3 * time.Second,
			})
		} else {
			d.browser.Toasts.Dismiss(toastIDActionRun)
		}
	case history.Opened:
		if out.Notify {
			d.browser.Toasts.Update(toastIDActionRun, fmt.Sprintf(d.tr("已执行「%s」"), title), desktopkit.ToastOptions{
				Status: desktopkit.ToastSuccess, Duration: 3 * time.Second,
			})
		} else {
			d.browser.Toasts.Dismiss(toastIDActionRun)
		}
	case history.Notice:
		d.browser.Toasts.Update(toastIDActionRun, out.Text, desktopkit.ToastOptions{
			Status: desktopkit.ToastSuccess, Duration: 3 * time.Second,
		})
	case history.ExportCancelled:
		d.host.Message("")
		d.host.Notice("")
		d.browser.Toasts.Dismiss(toastIDActionRun)
	case history.Exported:
		d.host.Message("")
		d.host.Notice("")
		successTitle := d.tr("已导出文件")
		if out.ExportImage {
			successTitle = d.tr("已导出图片")
		}
		savedPath := out.ExportPath
		d.browser.Toasts.Update(toastIDActionRun, successTitle, desktopkit.ToastOptions{
			Description: filepath.Base(savedPath), Status: desktopkit.ToastSuccess, Duration: 5 * time.Second,
			Actions: []desktopkit.ToastAction{{
				Label: d.RevealLabel(), Variant: "secondary",
				OnClick: func() { _ = d.revealHistoryPath(savedPath) },
			}},
		})
	case history.Committed:
		d.showCommittedAction(title, pluginLabel, selected, out, qr)
	}
}

func (d *Page) showCommittedAction(title, pluginLabel, selected string, out history.ActionOutcome, qr *image.NRGBA) {
	if out.Select && out.HistoryID != "" {
		d.focusHistoryItem(out.HistoryID)
	}
	d.host.Message("")
	d.host.Notice("")
	if out.Copied && (d.browser.Selected == selected || out.Select) {
		d.host.Notice("已复制")
	}
	if out.ApplyFailed {
		d.browser.Toasts.Update(toastIDActionRun, d.tr("已保存到历史，但未能写入剪贴板。"), desktopkit.ToastOptions{
			Status: desktopkit.ToastWarning, Duration: 4 * time.Second,
		})
		if !out.Present {
			d.host.Message(browse.ActionApplyFailed)
			d.host.Notice("操作失败")
		}
	} else if !out.Present && out.Notify {
		msg := fmt.Sprintf(d.tr("已完成「%s」"), title)
		if out.Copied {
			msg = fmt.Sprintf(d.tr("已完成「%s」· 已复制"), title)
		}
		d.browser.Toasts.Update(toastIDActionRun, msg, desktopkit.ToastOptions{Status: desktopkit.ToastSuccess, Duration: 4 * time.Second})
	} else {
		d.browser.Toasts.Dismiss(toastIDActionRun)
	}
	if out.Present {
		d.actionResult = actionResultState{
			open: true, title: title, plugin: pluginLabel, historyID: out.HistoryID,
			text: out.Text, url: out.URL, qr: newActionResultQR(qr), copied: out.Copied,
			applyFailed: out.ApplyFailed, truncated: out.Truncated,
		}
	}
}
