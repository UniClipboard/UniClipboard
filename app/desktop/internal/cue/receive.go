package cue

import (
	"fmt"
	"math"

	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

func formatReceiveTitle(lang string, r *cuemodel.ReceiveSnapshot) string {
	if r == nil {
		return ""
	}
	tr := func(s string) string { return i18n.Translate(lang, s) }
	if r.Phase == cuemodel.ReceivePhaseFailed {
		if r.CancelledByPeer {
			return tr("对端已取消发送")
		}
		return tr("接收中断，连接已断开")
	}
	peer := r.PeerName
	if peer == "" {
		peer = "…"
	}
	if r.Phase == cuemodel.ReceivePhaseCompleted {
		switch {
		case r.ContentKind == "directory":
			return fmt.Sprintf(tr("已接收来自 %s 的文件夹"), peer)
		case r.FileCount > 1:
			return fmt.Sprintf(tr("已接收 %d 个文件（来自 %s）"), r.FileCount, peer)
		case r.FileCount == 1 || r.ContentKind == "file":
			return fmt.Sprintf(tr("已接收来自 %s 的文件"), peer)
		case r.ContentKind == "image":
			return fmt.Sprintf(tr("已接收来自 %s 的图片"), peer)
		default:
			return fmt.Sprintf(tr("已接收来自 %s 的内容"), peer)
		}
	}
	switch {
	case r.ContentKind == "directory":
		return fmt.Sprintf(tr("正在接收来自 %s 的文件夹"), peer)
	case r.FileCount > 1:
		return fmt.Sprintf(tr("正在接收 %d 个文件（来自 %s）"), r.FileCount, peer)
	case r.FileCount == 1 || r.ContentKind == "file":
		return fmt.Sprintf(tr("正在接收来自 %s 的文件"), peer)
	case r.ContentKind == "image":
		return fmt.Sprintf(tr("正在接收来自 %s 的图片"), peer)
	default:
		return fmt.Sprintf(tr("正在接收来自 %s 的内容"), peer)
	}
}

func formatReceiveBadgeText(lang string, r *cuemodel.ReceiveSnapshot) string {
	if r == nil {
		return ""
	}
	tr := func(s string) string { return i18n.Translate(lang, s) }
	switch r.Phase {
	case cuemodel.ReceivePhaseCompleted:
		return tr("已接收")
	case cuemodel.ReceivePhaseFailed:
		return tr("失败")
	default:
		if r.Indeterminate {
			return tr("传输中…")
		}
		return fmt.Sprintf("%d%%", int(math.Round(float64(r.Fraction)*100)))
	}
}

func formatReceiveBytesText(lang string, r *cuemodel.ReceiveSnapshot) string {
	if r == nil {
		return ""
	}
	tr := func(s string) string { return i18n.Translate(lang, s) }
	switch r.Phase {
	case cuemodel.ReceivePhaseCompleted:
		if r.TotalBytes > 0 {
			return fmt.Sprintf(tr("%s · 已写入剪贴板"), humanBytes(r.TotalBytes))
		}
		if r.BytesReceived > 0 {
			return fmt.Sprintf(tr("%s · 已写入剪贴板"), humanBytes(r.BytesReceived))
		}
		return tr("已写入剪贴板")
	case cuemodel.ReceivePhaseFailed:
		if r.TotalBytes > 0 {
			return fmt.Sprintf("%s / %s", humanBytes(r.BytesReceived), humanBytes(r.TotalBytes))
		}
		if r.BytesReceived > 0 {
			return fmt.Sprintf(tr("已接收 %s"), humanBytes(r.BytesReceived))
		}
		return ""
	default:
		if r.Indeterminate {
			if r.BytesReceived > 0 {
				return fmt.Sprintf(tr("已接收 %s"), humanBytes(r.BytesReceived))
			}
			return tr("正在接收…")
		}
		return fmt.Sprintf("%s / %s", humanBytes(r.BytesReceived), humanBytes(r.TotalBytes))
	}
}

func humanBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.1f GB", float64(n)/float64(gb))
	case n >= mb:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
