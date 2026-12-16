package cue

import (
	"fmt"
	"math"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// ReceiveCueMinBytes is the minimum payload size for non-file inbound transfers
// to display the Receive Progress Cue (matches desktopui's 256 KiB threshold).
const ReceiveCueMinBytes = 256 * 1024

// ReceivePhase describes the lifecycle phase of a receive-progress Cue.
type ReceivePhase uint8

const (
	ReceivePhaseNone ReceivePhase = iota
	ReceivePhaseReceiving
	ReceivePhaseCompleted
	ReceivePhaseFailed
)

// ReceiveSnapshot is the immutable, privacy-safe view model of an inbound
// transfer shown in the Floating Pill. It never contains filenames, paths,
// clipboard text, or device addresses.
type ReceiveSnapshot struct {
	OperationID     string
	Phase           ReceivePhase
	CancelledByPeer bool
	PeerName        string
	ContentKind     string
	FileCount       int
	BytesReceived   int64
	TotalBytes      int64
	Indeterminate   bool
	Fraction        float32
}

// ShouldShowReceiveCue reports whether an active inbound transfer warrants
// displaying the floating Receive Progress Cue.
func ShouldShowReceiveCue(r *engineapi.ReceiveOperation) bool {
	if r == nil || r.State != engineapi.ReceiveReceiving {
		return false
	}
	if r.FileCount > 0 || r.ContentKind == "file" || r.ContentKind == "directory" || r.ContentKind == "mixed" {
		return true
	}
	return r.Progress.TotalBytes >= ReceiveCueMinBytes
}

// ReceiveSnapshotFromOperation converts an engine receive operation and a
// resolved peer display name into a privacy-safe ReceiveSnapshot.
func ReceiveSnapshotFromOperation(op engine.Operation, peerName string) (ReceiveSnapshot, bool) {
	if op.Kind != engineapi.OperationReceive || op.Receive == nil {
		return ReceiveSnapshot{}, false
	}
	r := op.Receive
	var phase ReceivePhase
	switch r.State {
	case engineapi.ReceiveReceiving:
		phase = ReceivePhaseReceiving
	case engineapi.ReceiveCommitted:
		phase = ReceivePhaseCompleted
	case engineapi.ReceiveFailed:
		phase = ReceivePhaseFailed
	default:
		return ReceiveSnapshot{}, false
	}
	name := strings.TrimSpace(peerName)
	if name == "" {
		name = string(r.PeerID)
	}
	indet := r.Progress.TotalBytes <= 0
	var frac float32
	if phase == ReceivePhaseCompleted {
		frac = 1
	} else if !indet {
		v := float64(r.Progress.BytesReceived) / float64(r.Progress.TotalBytes)
		frac = float32(math.Max(0, math.Min(1, v)))
	}
	return ReceiveSnapshot{
		OperationID:     string(op.ID),
		Phase:           phase,
		CancelledByPeer: phase == ReceivePhaseFailed && op.Error != nil && op.Error.Code == engineapi.CodeCancelled,
		PeerName:        name,
		ContentKind:     r.ContentKind,
		FileCount:       r.FileCount,
		BytesReceived:   r.Progress.BytesReceived,
		TotalBytes:      r.Progress.TotalBytes,
		Indeterminate:   indet,
		Fraction:        frac,
	}, true
}

func formatReceiveTitle(lang string, r *ReceiveSnapshot) string {
	if r == nil {
		return ""
	}
	tr := func(s string) string { return i18n.Translate(lang, s) }
	if r.Phase == ReceivePhaseFailed {
		if r.CancelledByPeer {
			return tr("对端已取消发送")
		}
		return tr("接收中断，连接已断开")
	}
	peer := r.PeerName
	if peer == "" {
		peer = "…"
	}
	if r.Phase == ReceivePhaseCompleted {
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

func formatReceiveBadgeText(lang string, r *ReceiveSnapshot) string {
	if r == nil {
		return ""
	}
	tr := func(s string) string { return i18n.Translate(lang, s) }
	switch r.Phase {
	case ReceivePhaseCompleted:
		return tr("已接收")
	case ReceivePhaseFailed:
		return tr("失败")
	default:
		if r.Indeterminate {
			return tr("传输中…")
		}
		return fmt.Sprintf("%d%%", int(math.Round(float64(r.Fraction)*100)))
	}
}

func formatReceiveBytesText(lang string, r *ReceiveSnapshot) string {
	if r == nil {
		return ""
	}
	tr := func(s string) string { return i18n.Translate(lang, s) }
	switch r.Phase {
	case ReceivePhaseCompleted:
		if r.TotalBytes > 0 {
			return fmt.Sprintf(tr("%s · 已写入剪贴板"), humanBytes(r.TotalBytes))
		}
		if r.BytesReceived > 0 {
			return fmt.Sprintf(tr("%s · 已写入剪贴板"), humanBytes(r.BytesReceived))
		}
		return tr("已写入剪贴板")
	case ReceivePhaseFailed:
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
