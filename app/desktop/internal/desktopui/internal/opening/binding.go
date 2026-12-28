// Package opening binds shared window actions without mounting a workspace.
package opening

import (
	"context"
	"errors"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/wake"
	"github.com/uniclipboard/unic/internal/localdata"
)

// Binding owns one observer's presentation, deadlines and command admission.
// Each entry installs its observer after binding the feature callbacks.
// Only the main window contributes deadlines for mounted workspaces.
type Binding struct {
	Owner             *wake.Owner
	WorkspaceDeadline func(time.Time) time.Time

	Browse     *browse.View
	Toasts     desktopkit.ToastStore
	Notice     string
	Context    context.Context
	Events     window.Events
	Delivery   delivery.Session
	Devices    devmodel.Session
	Settings   form.Session
	Reason     func(error) string
	Busy       bool
	BusySince  time.Time
	BusyNotice string
	Message    string
}

func New(browser window.Browser) *Binding {
	l := &Binding{Context: browser.Context, Events: browser.Events, Delivery: browser.Delivery,
		Devices: browser.Devices, Settings: browser.Settings, Reason: browser.Reason,
		Owner: wake.New(browser.Context)}
	l.Browse = &browse.View{Context: browser.Context, History: browser.History, Details: browser.Details, Settings: browser.Settings,
		Post: browser.Events.Post, Toasts: &l.Toasts, Busy: func() bool { return l.Busy },
		Items: map[string]localdata.HistoryItem{}, Scope: desktopkit.NavState{Value: "all"}}
	return l
}

func (l *Binding) Drain() {
	l.Events.Drain()
	if !l.Browse.Loaded {
		return
	}
	if !l.Busy && !l.Browse.History.Busy() {
		l.Events.Refresh()
	}
	l.Browse.LoadCatalogue()
}

func (l *Binding) Enqueue(job func(context.Context) func()) bool {
	return l.EnqueueWithin(job, 15*time.Second)
}

func (l *Binding) EnqueueWithin(job func(context.Context) func(), budget time.Duration) bool {
	if l.Events.Enqueue(job, budget) {
		return true
	}
	if l.Context.Err() == nil {
		l.Message = "操作正在处理中，请稍后重试。"
	}
	return false
}

func (l *Binding) ErrorMessage(err error) string {
	if errors.Is(err, history.ErrImageCopyUnconfirmed) {
		return "无法确认图片已复制。请检查剪贴板，或选择“复制文件”。"
	}
	if errors.Is(err, history.ErrCopyUnsupported) {
		return "此设备不支持复制该内容。"
	}
	if errors.Is(err, history.ErrCopy) {
		return "复制失败，请重试。"
	}
	return reasonMessage(l.Reason(err))
}

func reasonMessage(reason string) string {
	switch reason {
	case "config_apply_failed":
		return "设置已保存，但未能生效。请检查设置后重试。"
	case "action_apply_failed":
		return browse.ActionApplyFailed
	case "conflict":
		return "数据已变化。请刷新后重试。"
	case "invalid":
		return "配对码或票据格式无效，请检查后重试。"
	case "incomplete":
		return "请输入完整的 6 位配对码或完整票据。"
	case "expired":
		return "配对码或票据已过期，请让对方刷新后重试。"
	case "rate-limited":
		return "尝试次数过多，请稍后再试。"
	case "unsupported":
		return "当前选择的本地同步渠道与该票据不兼容，请切换为对应的同步渠道。"
	case "unavailable":
		return "对应同步渠道或网络当前不可用，请检查网络连接与插件状态。"
	case "identity_mismatch":
		return "设备身份校验不匹配，请核对指纹或重新配对。"
	case "timeout":
		return "连接超时，请确认双方网络可达后重试。"
	}
	return "操作未能确认完成。请刷新数据后检查结果。"
}

func (l *Binding) StartBusy(notice string) {
	l.Busy = true
	l.BusySince = time.Now()
	l.BusyNotice = notice
}

func (l *Binding) StopBusy() {
	l.Busy = false
	l.BusySince = time.Time{}
	l.BusyNotice = ""
}

func (l *Binding) ShowBusy() bool {
	if !l.Busy {
		return false
	}
	if l.BusySince.IsZero() {
		return true
	}
	return time.Since(l.BusySince) >= desktopkit.LazyLoadDelay
}

// mutate queues one user intent. Writes are never automatically replayed.
func (l *Binding) Mutate(fields refresh.Set, work func(context.Context) error, success string) {
	l.MutateOnSuccess(fields, work, success, nil)
}

func (l *Binding) MutateOnSuccess(fields refresh.Set, work func(context.Context) error, success string, onSuccess func()) {
	l.MutateWithResult(fields, func(ctx context.Context) func() error {
		err := work(ctx)
		return func() error { return err }
	}, success, onSuccess)
}

// Reconcile worker results on the serial owner before releasing the shared
// admission guard. A full queue never leaves an optimistic edit behind.
func (l *Binding) MutateWithResult(fields refresh.Set, work func(context.Context) func() error, success string, onSuccess func()) bool {
	if l.Busy {
		return false
	}
	selected := l.Browse.Selected
	l.Events.Invalidate(fields)
	if fields&refresh.History != 0 || l.Browse.History.Busy() && !l.Browse.Loaded {
		l.Browse.Invalidate()
	}
	l.StartBusy("正在处理…")
	l.Message = ""
	if !l.Enqueue(func(ctx context.Context) func() {
		finish := work(ctx)
		return func() {
			err := finish()
			l.StopBusy()
			l.Events.Changed(fields)
			if err != nil {
				l.Message = l.ErrorMessage(err)
				l.Notice = "操作失败"
				l.ToastError(l.Browse.Tr(l.Message), desktopkit.ToastOptions{ID: desktopkit.LiveMessage})
			} else {
				l.Message = ""
				l.Notice = success
				if onSuccess != nil {
					onSuccess()
				}
			}
			if l.Browse.Selected != selected {
				l.Notice = ""
			}
		}
	}) {
		l.StopBusy()
		return false
	}
	l.Schedule()
	return true
}
