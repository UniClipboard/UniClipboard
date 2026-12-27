package cueview

import (
	"fmt"
	"math"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

func FormatSendTitle(lang string, s *model.SendSnapshot) string {
	if s == nil {
		return ""
	}
	tr := func(src string) string { return i18n.Translate(lang, src) }
	switch s.Phase {
	case model.SendPhaseCompleted:
		if s.TargetCount > 1 {
			return fmt.Sprintf(tr("已发送到 %d 台设备"), s.TargetCount)
		}
		if s.TargetName != "" {
			return fmt.Sprintf(tr("已发送到 %s"), s.TargetName)
		}
		return tr("已发送")
	case model.SendPhasePartial:
		return tr("部分发送")
	case model.SendPhaseFailed:
		return tr("发送失败")
	default:
		if s.TargetCount > 1 {
			return fmt.Sprintf(tr("正在发送到 %d 台设备"), s.TargetCount)
		}
		if s.TargetName != "" {
			return fmt.Sprintf(tr("正在发送到 %s"), s.TargetName)
		}
		return tr("正在发送…")
	}
}

func FormatSendBadgeText(lang string, s *model.SendSnapshot) string {
	if s == nil {
		return ""
	}
	tr := func(src string) string { return i18n.Translate(lang, src) }
	switch s.Phase {
	case model.SendPhaseCompleted:
		return tr("已发送")
	case model.SendPhasePartial:
		if s.TargetCount > 0 {
			return fmt.Sprintf("%d/%d", s.SentCount, s.TargetCount)
		}
		return tr("部分发送")
	case model.SendPhaseFailed:
		return tr("失败")
	default:
		if s.Indeterminate {
			return tr("传输中…")
		}
		return fmt.Sprintf("%d%%", int(math.Round(float64(s.Fraction)*100)))
	}
}

func FormatSendBytesText(lang string, s *model.SendSnapshot) string {
	if s == nil {
		return ""
	}
	tr := func(src string) string { return i18n.Translate(lang, src) }
	switch s.Phase {
	case model.SendPhaseCompleted:
		if s.TotalBytes > 0 {
			return humanBytes(s.TotalBytes)
		}
		if s.BytesSent > 0 {
			return humanBytes(s.BytesSent)
		}
		return ""
	case model.SendPhasePartial, model.SendPhaseFailed:
		if s.TotalBytes > 0 {
			return fmt.Sprintf("%s / %s", humanBytes(s.BytesSent), humanBytes(s.TotalBytes))
		}
		if s.BytesSent > 0 {
			return fmt.Sprintf(tr("已发送 %s"), humanBytes(s.BytesSent))
		}
		return ""
	default:
		if s.Indeterminate {
			if s.BytesSent > 0 {
				return fmt.Sprintf(tr("已发送 %s"), humanBytes(s.BytesSent))
			}
			return tr("正在发送…")
		}
		return fmt.Sprintf("%s / %s", humanBytes(s.BytesSent), humanBytes(s.TotalBytes))
	}
}
