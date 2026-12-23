package desktopui

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/delivery"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func targetErrorText(d *viewState, err *engine.Error) string {
	if err == nil {
		return ""
	}
	switch err.Code {
	case engineapi.CodeUnavailable:
		return d.tr("暂不可用")
	case engineapi.CodeTimeout:
		return d.tr("连接超时")
	case engineapi.CodeLANUnreachable:
		return d.tr("无法通过局域网连接对端")
	case engineapi.CodeCancelled:
		return d.tr("已取消")
	case engineapi.CodeSyncDisabled:
		return d.tr("同步已暂停")
	case engineapi.CodeSourceChanged:
		return d.tr("源文件已变更或不存在")
	case engineapi.CodeLimitExceeded:
		return d.tr("超出大小限制")
	case engineapi.CodeUnsupported:
		if err.Message == engine.OriginalImageUpgradeMessage {
			return d.tr("请更新接收设备上的 Unic，以接收原格式图片")
		}
		return string(err.Code)
	default:
		return string(err.Code)
	}
}

func (d *viewState) failedTargetPresentation(t engine.TargetStatus, external, offline bool) (desktopkit.StatusTone, string, string) {
	switch delivery.FailureFor(t, external, offline) {
	case delivery.Unconfirmed:
		return desktopkit.StatusCritical, d.tr("未收到对端确认"), d.tr("本地已写出，但未收到对端确认")
	case delivery.SyncPaused:
		return desktopkit.StatusNeutral, d.tr("本机暂停同步，未发送"), ""
	case delivery.Offline:
		return desktopkit.StatusNeutral, d.tr("离线"), ""
	case delivery.Undelivered:
		return desktopkit.StatusNeutral, d.tr("未送达"), ""
	default:
		return desktopkit.StatusCritical, d.tr("发送失败"), targetErrorText(d, t.Error)
	}
}

func historySendStageLabel(stage string) string {
	switch stage {
	case "scanning":
		return "正在扫描目录…"
	case "preparing":
		return "正在准备目录…"
	case "processing":
		return "正在提交…"
	case "sending":
		return "正在发送…"
	default:
		return "正在准备发送…"
	}
}

func (d *viewState) deliverySummary(sent, total int, hasExternal bool) string {
	if hasExternal {
		return fmt.Sprintf("%s %d/%d", d.tr("已发送"), sent, total)
	}
	return fmt.Sprintf(d.tr("已送达 %d/%d 台设备"), sent, total)
}

func (d *viewState) deliveryTargetMeta(t engine.TargetStatus) (name string, icon desktopkit.IconName, external, offline bool) {
	id := t.TargetID
	if id == "" {
		id = string(t.PeerID)
	}
	external = t.TargetKind == engineapi.TargetGroup || t.TargetKind == engineapi.TargetRepository

	var devInfo *engineapi.DeviceInfo
	for _, dev := range d.devices {
		if dev.id == id || dev.deviceID == id {
			if dev.name != "" {
				name = dev.name
			}
			icon = dev.icon
			devInfo = dev.deviceInfo
			offline = id != "" && !dev.online
			break
		}
	}
	for _, ch := range d.channels {
		if ch.id == id {
			external = true
			if name == "" && ch.name != "" {
				name = ch.name
			}
			break
		}
	}

	if name == "" {
		if id != "" {
			name = id
		} else {
			name = string(t.BackendID)
		}
	}
	if external {
		return name, desktopkit.IconLink, true, false
	}
	if devInfo != nil {
		icon = deviceKindIcon(devInfo)
	} else if icon == "" {
		icon = desktopkit.IconDesktop
	}
	return name, icon, false, offline
}

func (d *viewState) deliveryTargetItem(idPrefix string, t engine.TargetStatus) desktopkit.DeliveryTargetItem {
	name, icon, external, offline := d.deliveryTargetMeta(t)
	retryTarget := delivery.RetryTarget(t, external)
	if t.TransportRoute == engineapi.RouteLANDirect {
		name += " · " + d.tr("局域网直传")
	}
	item := desktopkit.DeliveryTargetItem{
		ID:           delivery.ItemID(idPrefix, t),
		Label:        name,
		Icon:         icon,
		External:     external,
		ChannelLabel: d.tr("渠道"),
		RetryLabel:   d.tr("重试"),
		Retryable:    retryTarget != "", RetryTarget: retryTarget,
	}
	if external {
		item.Image = d.syncPluginImage(string(t.BackendID))
	}
	formatBytes := func(p *engineapi.TransferProgress) string {
		if p == nil || p.TotalBytes <= 0 {
			return ""
		}
		return humanBytes(p.BytesSent) + " / " + humanBytes(p.TotalBytes)
	}
	switch t.State {
	case engineapi.TargetQueued:
		item.Tone = desktopkit.StatusNeutral
		item.Status = d.tr("排队中")
	case engineapi.TargetSending:
		item.Tone = desktopkit.StatusInfo
		item.Active = true
		if t.ReceiptStage == engineapi.ReceiptStageLocalWritten {
			item.Status = d.tr("等待对端确认…")
			item.Bytes = formatBytes(t.Progress)
		} else if t.Progress != nil && t.Progress.TotalBytes > 0 {
			pct := math.Max(0, math.Min(100, float64(t.Progress.BytesSent)*100/float64(t.Progress.TotalBytes)))
			item.Value = &pct
			item.Status = fmt.Sprintf("%d%%", int(math.Round(pct)))
			item.Bytes = formatBytes(t.Progress)
		} else {
			item.Status = d.tr("正在传输")
		}
	case engineapi.TargetSent:
		item.Tone = desktopkit.StatusPositive
		switch t.ReceiptStage {
		case engineapi.ReceiptStageRemoteReceived:
			item.Confirmed = true
			item.Status = d.tr("对端已接收")
		case engineapi.ReceiptStageRelayStored:
			item.Status = d.tr("已暂存中转")
		default:
			item.Status = d.tr("已发送")
		}
	case engineapi.TargetDiscarded:
		item.Tone = desktopkit.StatusWarning
		item.Status = d.tr("对端未接纳")
	case engineapi.TargetSuperseded:
		item.Tone = desktopkit.StatusNeutral
		item.Status = d.tr("已被新内容替代")
	case engineapi.TargetInterrupted:
		item.Tone = desktopkit.StatusWarning
		item.Status = d.tr("已中断")
	case engineapi.TargetFailed:
		item.Tone, item.Status, item.Reason = d.failedTargetPresentation(t, external, offline)
	default:
		item.Tone = desktopkit.StatusNeutral
		item.Status = string(t.State)
	}
	return item
}

func syncStateTone(s string) desktopkit.StatusTone {
	switch s {
	case "sent":
		return desktopkit.StatusPositive
	case "pending":
		return desktopkit.StatusInfo
	case "partial", "interrupted":
		return desktopkit.StatusWarning
	case "failed":
		return desktopkit.StatusCritical
	default:
		return desktopkit.StatusNeutral
	}
}

func (d *viewState) historyBackendItems(v *entry) []desktopkit.DeliveryTargetItem {
	items := make([]desktopkit.DeliveryTargetItem, 0, len(v.syncBackends))
	for _, backend := range v.syncBackends {
		if backend.BackendID == "" {
			continue
		}
		name := d.channelDisplayName(backend.BackendID)
		if pluginName := d.syncPluginName(backend.BackendID); pluginName != "" && pluginName != name {
			name = pluginName + " · " + name
		}
		item := desktopkit.DeliveryTargetItem{
			ID:     backend.BackendID,
			Label:  name,
			Icon:   desktopkit.IconLink,
			Image:  d.syncPluginImage(backend.BackendID),
			Status: d.tr(syncStateLabel(backend.State)),
			Tone:   syncStateTone(backend.State),
		}
		if backend.ErrorCode != "" {
			item.Reason = targetErrorText(d, &engine.Error{Code: engineapi.Code(backend.ErrorCode)})
		}
		switch engineapi.BackendDisposition(backend.Disposition) {
		case engineapi.BackendDisabled:
			item.Reason = d.tr("同步已暂停")
		case engineapi.BackendAutoFileTooLarge:
			item.Reason = d.tr("超出大小限制")
		}
		items = append(items, item)
	}
	return items
}

func (d *viewState) renderDeliverySection(k desktopkit.Kit, v *entry, inDrawer bool, open *ui.Signal[bool]) {
	revision := d.viewRevision()
	props := ui.NewMemoFunc(func() desktopkit.DeliveryCardProps {
		revision.Get()
		return d.deliveryCardProps(v)
	}, nil)
	ui.Column().Style(style.Gap(6)).Children(func() {
		k.DeliveryCard(desktopkit.DeliveryCardProps{
			Read: props.Get, Compact: inDrawer, InDrawer: inDrawer, Open: open,
			ExpandLabel: d.tr("明细"), CollapseLabel: d.tr("收起"),
		}).Key("card")
	})
}

func (d *viewState) deliveryCardProps(v *entry) desktopkit.DeliveryCardProps {
	if op, ok := d.live.delivery.Record(v.id, v.syncTargets); ok {
		items := make([]desktopkit.DeliveryTargetItem, 0, len(op.Targets))
		received, active, failed, discarded := 0, 0, 0, 0
		hasExternal := false
		hasCriticalFailure := false
		for _, t := range op.Targets {
			item := d.deliveryTargetItem(v.id, t)
			if item.Retryable {
				_, paired := d.live.devices.Peer(item.RetryTarget)
				item.RetryBusy = d.live.delivery.Retrying(item.ID, op.RequestID)
				item.RetryDisabled = !paired || d.live.delivery.Sending() && !item.RetryBusy
			}
			hasExternal = hasExternal || item.External
			items = append(items, item)
			switch t.State {
			case engineapi.TargetSent:
				received++
			case engineapi.TargetQueued, engineapi.TargetSending:
				active++
			case engineapi.TargetFailed:
				failed++
				hasCriticalFailure = hasCriticalFailure || item.Tone == desktopkit.StatusCritical
			case engineapi.TargetDiscarded, engineapi.TargetInterrupted:
				discarded++
			}
		}
		summary := d.deliverySummary(received, len(op.Targets), hasExternal)
		if active > 0 {
			summary = fmt.Sprintf(d.tr("正在传输到 %d 台设备"), active)
			if hasExternal {
				summary = d.tr("正在传输…")
			}
		}
		headTone := desktopkit.StatusPositive
		switch {
		case active > 0:
			headTone = desktopkit.StatusInfo
		case hasCriticalFailure:
			headTone = desktopkit.StatusCritical
		case discarded > 0:
			headTone = desktopkit.StatusWarning
		case failed > 0:
			headTone = desktopkit.StatusNeutral
		}
		return desktopkit.DeliveryCardProps{
			EntryID:   v.id,
			ListLabel: d.tr("送达情况"),
			Summary:   summary,
			Tone:      headTone,
			Items:     items,
			OnRetry: func(target, itemID string) {
				if target != "" && v.id == d.selected {
					d.live.delivery.Retry(d.live.devices.Peers(), v.id, target, itemID, v.syncTargets, d.historySendFinished)
					d.publishView()
				}
			},
		}
	}
	if items := d.historyBackendItems(v); len(items) > 0 {
		return desktopkit.DeliveryCardProps{
			EntryID:   v.id,
			ListLabel: d.tr("同步渠道"),
			Summary:   d.tr("同步状态：") + d.tr(syncStateLabel(v.syncState)),
			Tone:      syncStateTone(v.syncState),
			Items:     items,
		}
	}
	return desktopkit.DeliveryCardProps{
		EntryID:        v.id,
		FallbackPrefix: d.tr("同步状态："),
		FallbackValue:  d.tr(syncStateLabel(v.syncState)),
		FallbackTone:   syncStateTone(v.syncState),
	}
}
