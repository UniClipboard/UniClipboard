package browse

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
)

func DetailMessage(problem history.Problem) string {
	switch problem {
	case history.ReadFailed:
		return "读取内容失败。"
	case history.InvalidImage:
		return "图片无法预览。"
	case history.NoPreview:
		return "此内容没有可显示的预览。"
	case history.DirectoryUnavailable:
		return "目录内容不可用。"
	case history.FileUnavailable:
		return "文件内容不可用。"
	case history.ContentUnavailable:
		return "内容已不可用。"
	case history.TooLarge:
		return "内容超过预览大小限制。"
	}
	return ""
}

// ActionApplyFailed reports a committed history record with a failed copy.
const ActionApplyFailed = "动作结果已保存到历史记录。未能复制到剪贴板。"
