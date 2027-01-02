package history

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func targetErrorText(d *Page, code engineapi.Code, needsUpgrade bool) string {
	if code == "" {
		return ""
	}
	switch code {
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
		if needsUpgrade {
			return d.tr("请更新接收设备上的 Unic，以接收原格式图片")
		}
		return string(code)
	default:
		return string(code)
	}
}

func (d *Page) failedTargetPresentation(t delivery.Target, external, offline bool) (desktopkit.StatusTone, string, string) {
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
		return desktopkit.StatusCritical, d.tr("发送失败"), targetErrorText(d, t.Code, t.NeedsUpgrade)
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

func (d *Page) deliverySummary(sent, total int, hasExternal bool) string {
	if hasExternal {
		return fmt.Sprintf("%s %d/%d", d.tr("已发送"), sent, total)
	}
	return fmt.Sprintf(d.tr("已送达 %d/%d 台设备"), sent, total)
}

func (d *Page) TargetMeta(t delivery.Target) (name string, icon desktopkit.IconName, external, offline bool) {
	id := t.TargetID
	if id == "" {
		id = string(t.PeerID)
	}
	external = t.TargetKind == engineapi.TargetGroup || t.TargetKind == engineapi.TargetRepository

	var devInfo *engineapi.DeviceInfo
	for _, dev := range d.browser.Sources {
		if dev.ID != id && dev.DeviceID != id {
			continue
		}
		name = dev.Name
		icon = dev.Icon
		devInfo = dev.DeviceInfo
		offline = id != "" && !dev.Online
		break
	}
	for _, ch := range d.host.Directory.Channels() {
		if ch.ID == id {
			external = true
			if name == "" && ch.Name != "" {
				name = ch.Name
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
		icon = browse.DeviceKindIcon(devInfo)
	} else if icon == "" {
		icon = desktopkit.IconDesktop
	}
	return name, icon, false, offline
}

func (d *Page) TargetItem(idPrefix string, t delivery.Target) desktopkit.DeliveryTargetItem {
	name, icon, external, offline := d.TargetMeta(t)
	retryTarget := delivery.RetryTarget(t, external)
	if t.TransportRoute == engineapi.RouteLANDirect {
		name += " · " + d.tr("局域网直传")
	} else if t.BackendID == engineapi.LANInstance {
		switch t.TransportRoute {
		case engineapi.RouteRelay:
			name += " · " + d.tr("已切换到中转")
		case engineapi.RouteP2P:
			name += " · P2P"
		case engineapi.RouteHybrid:
			name += " · P2P + " + d.tr("中转")
		}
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
		item.Image = d.host.SyncImage(string(t.BackendID))
	}
	formatBytes := func(p *engineapi.TransferProgress) string {
		if p == nil || p.TotalBytes <= 0 {
			return ""
		}
		return desktopkit.FormatBytes(p.BytesSent) + " / " + desktopkit.FormatBytes(p.TotalBytes)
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

func (d *Page) historyBackendItems(v *browse.Entry) []desktopkit.DeliveryTargetItem {
	items := make([]desktopkit.DeliveryTargetItem, 0, len(v.SyncBackends))
	for _, backend := range v.SyncBackends {
		if backend.BackendID == "" {
			continue
		}
		name := d.host.ChannelName(backend.BackendID)
		if pluginName := d.host.SyncName(backend.BackendID); pluginName != "" && pluginName != name {
			name = pluginName + " · " + name
		}
		item := desktopkit.DeliveryTargetItem{
			ID:     backend.BackendID,
			Label:  name,
			Icon:   desktopkit.IconLink,
			Image:  d.host.SyncImage(backend.BackendID),
			Status: d.tr(syncStateLabel(backend.State)),
			Tone:   syncStateTone(backend.State),
		}
		if backend.ErrorCode != "" {
			item.Reason = targetErrorText(d, engineapi.Code(backend.ErrorCode), false)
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

func (d *Page) DeliveryCard(k desktopkit.Kit, v *browse.Entry, inDrawer bool, open *ui.Signal[bool]) {
	revision := d.revision.Signal()
	props := ui.NewMemoFunc(func() desktopkit.DeliveryCardProps {
		revision.Get()
		return d.deliveryCardProps(v)
	}, nil)
	ui.Show(func() bool {
		p := props.Get()
		return len(p.Items) > 0 || p.FallbackValue != ""
	}, func() {
		k.DeliveryCard(desktopkit.DeliveryCardProps{
			Read: props.Get, Compact: inDrawer, InDrawer: inDrawer, Open: open,
			ExpandLabel: d.tr("明细"), CollapseLabel: d.tr("收起"),
		}).Key("card")
	})
}

func (d *Page) deliveryCardProps(v *browse.Entry) desktopkit.DeliveryCardProps {
	if op, ok := d.host.Delivery.Record(v.ID, v.SyncTargets); ok {
		items := make([]desktopkit.DeliveryTargetItem, 0, op.Count)
		received, active, failed, discarded := 0, 0, 0, 0
		hasExternal := false
		hasCriticalFailure := false
		for t := range op.Targets {
			item := d.TargetItem(v.ID, t)
			if item.Retryable {
				_, paired := d.host.Directory.Peer(item.RetryTarget)
				item.RetryBusy = d.host.Delivery.Retrying(item.ID, op.RequestID)
				item.RetryDisabled = !paired || d.host.Delivery.Sending() && !item.RetryBusy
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
		summary := d.deliverySummary(received, op.Count, hasExternal)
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
			EntryID:   v.ID,
			ListLabel: d.tr("送达情况"),
			Summary:   summary,
			Tone:      headTone,
			Items:     items,
			OnRetry: func(target, itemID string) {
				if target != "" && v.ID == d.browser.Selected {
					d.host.Delivery.Retry(d.host.Directory.Peers(), v.ID, target, itemID, v.SyncTargets, d.historySendFinished)
					d.host.Publish()
				}
			},
		}
	}
	// Live targets can arrive before the history sync state catches up.
	if v.SyncState == "" || v.SyncState == string(engineapi.HistorySyncNotRequested) {
		return desktopkit.DeliveryCardProps{}
	}
	if items := d.historyBackendItems(v); len(items) > 0 {
		return desktopkit.DeliveryCardProps{
			EntryID:   v.ID,
			ListLabel: d.tr("同步渠道"),
			Summary:   d.tr("同步状态：") + d.tr(syncStateLabel(v.SyncState)),
			Tone:      syncStateTone(v.SyncState),
			Items:     items,
		}
	}
	return desktopkit.DeliveryCardProps{
		EntryID:        v.ID,
		FallbackPrefix: d.tr("同步状态："),
		FallbackValue:  d.tr(syncStateLabel(v.SyncState)),
		FallbackTone:   syncStateTone(v.SyncState),
	}
}
