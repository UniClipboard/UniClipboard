package cue

import (
	"fmt"
	"math"

	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

func formatSendTitle(lang string, s *cuemodel.SendSnapshot) string {
	if s == nil {
		return ""
	}
	tr := func(src string) string { return i18n.Translate(lang, src) }
	switch s.Phase {
	case cuemodel.SendPhaseCompleted:
		if s.TargetCount > 1 {
			return fmt.Sprintf(tr("已发送到 %d 台设备"), s.TargetCount)
		}
		if s.TargetName != "" {
			return fmt.Sprintf(tr("已发送到 %s"), s.TargetName)
		}
		return tr("已发送")
	case cuemodel.SendPhasePartial:
		return tr("部分发送")
	case cuemodel.SendPhaseFailed:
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

func formatSendBadgeText(lang string, s *cuemodel.SendSnapshot) string {
	if s == nil {
		return ""
	}
	tr := func(src string) string { return i18n.Translate(lang, src) }
	switch s.Phase {
	case cuemodel.SendPhaseCompleted:
		return tr("已发送")
	case cuemodel.SendPhasePartial:
		if s.TargetCount > 0 {
			return fmt.Sprintf("%d/%d", s.SentCount, s.TargetCount)
		}
		return tr("部分发送")
	case cuemodel.SendPhaseFailed:
		return tr("失败")
	default:
		if s.Indeterminate {
			return tr("传输中…")
		}
		return fmt.Sprintf("%d%%", int(math.Round(float64(s.Fraction)*100)))
	}
}

func formatSendBytesText(lang string, s *cuemodel.SendSnapshot) string {
	if s == nil {
		return ""
	}
	tr := func(src string) string { return i18n.Translate(lang, src) }
	switch s.Phase {
	case cuemodel.SendPhaseCompleted:
		if s.TotalBytes > 0 {
			return humanBytes(s.TotalBytes)
		}
		if s.BytesSent > 0 {
			return humanBytes(s.BytesSent)
		}
		return ""
	case cuemodel.SendPhasePartial, cuemodel.SendPhaseFailed:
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
