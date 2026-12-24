package opening

import (
	"context"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

// Prepare only once per admission. The opening projects its own fields on
// optimistic acceptance and again after the service reports its revision.
func (l *Binding) SubmitSettings(edit form.Edit, fields refresh.Set, success string, after func(), project func(bool)) {
	if l.Busy {
		return
	}
	request, err := l.Settings.Prepare(edit)
	if err != nil {
		l.Message = l.ErrorMessage(err)
		l.ToastWarning(l.Browse.Tr(l.Message), desktopkit.ToastOptions{ID: LiveMessage})
		l.Events.Request(refresh.Config)
		l.Owner.Post()
		return
	}
	if l.MutateWithResult(fields, func(ctx context.Context) func() error {
		finish := request.Save(ctx)
		return func() error {
			err := finish()
			if project != nil {
				project(true)
			}
			return err
		}
	}, success, after) {
		if project != nil {
			project(false)
		}
	} else {
		request.Cancel()
	}
}

func (l *Binding) ToggleFavorites(ids []string) {
	if len(ids) == 0 || l.Busy {
		return
	}
	work, on := l.Browse.History.PrepareFavorites(ids, l.Browse.ApplyTags)
	if work == nil {
		l.HistorySelectionChanged()
		return
	}
	success := l.Browse.Tr("取消收藏")
	if on {
		success = l.Browse.Tr("已收藏")
	}
	l.Mutate(refresh.History, work, success)
}

func (l *Binding) HistorySelectionChanged() {
	l.Message = "历史已变化。请刷新后重试。"
	l.ToastWarning(l.Browse.Tr(l.Message), desktopkit.ToastOptions{ID: LiveMessage})
}

func (l *Binding) Delete(ids []string, onSuccess func()) {
	if len(ids) == 0 || l.Busy {
		return
	}
	l.SubmitDeletion(l.Browse.History.PrepareDelete(ids), onSuccess)
}

func (l *Binding) SubmitDeletion(work func(context.Context) error, onSuccess func()) {
	if l.Busy {
		return
	}
	if work == nil {
		l.HistorySelectionChanged()
		return
	}
	l.MutateOnSuccess(refresh.History, work, "已删除", onSuccess)
}

func (l *Binding) ToastSuccess(title string, opts ...desktopkit.ToastOptions) {
	if title == "" {
		return
	}
	l.Toasts.Success(title, opts...)
}

func (l *Binding) ToastWarning(title string, opts ...desktopkit.ToastOptions) {
	if title == "" {
		return
	}
	l.Toasts.Warning(title, opts...)
}

func (l *Binding) ToastError(title string, opts ...desktopkit.ToastOptions) {
	if title == "" {
		return
	}
	l.Toasts.Error(title, opts...)
}

const ActionApplyFailed = "动作结果已保存到历史记录。未能复制到剪贴板。"
const LiveMessage = "live-message"
