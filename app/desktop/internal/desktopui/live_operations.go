package desktopui

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	transferRecentBannerWindow = 8 * time.Second
	transferFallbackPollPeriod = 500 * time.Millisecond
	receiveToastMinBytes       = 256 * 1024 // 256 KiB
	toastIDReceivePrefix       = "receive-op:"
)

type historyRetry struct {
	targets   []engine.TargetStatus
	sources   []engine.OperationID
	seen      bool
	expiresAt time.Time
}

func (l *liveState) markOperationsDirty() {
	if l.opsChanged == nil {
		return
	}
	select {
	case l.opsChanged <- struct{}{}:
		l.wake()
	default:
	}
}

func (l *liveState) operationForHistory(id string) (engine.Operation, bool) {
	if l == nil || id == "" || l.opsByHistory == nil {
		return engine.Operation{}, false
	}
	op, ok := l.opsByHistory[id]
	return op, ok
}

func (l *liveState) loadOperations(d *viewState) {
	if l == nil || l.opsLoading || l.client == nil {
		return
	}
	now := time.Now()
	if !l.opsDirty && (l.opsNextRefresh.IsZero() || now.Before(l.opsNextRefresh)) {
		return
	}
	l.opsDirty = false
	l.opsLoading = true
	go func() {
		ctx, cancel := context.WithTimeout(l.ctx, 5*time.Second)
		ops, err := l.client.Operations(ctx, api.OperationsFilter{})
		cancel()
		apply := func() {
			l.opsLoading = false
			if err != nil {
				if l.opsNextRefresh.IsZero() || time.Now().After(l.opsNextRefresh) {
					l.opsNextRefresh = time.Now().Add(2 * time.Second)
				}
				return
			}
			l.applyOperations(ops)
		}
		select {
		case <-l.ctx.Done():
		case l.results <- apply:
			l.wake()
		}
	}()
}

func shouldShowReceiveToast(r *engine.ReceiveOperation) bool {
	if r == nil || r.State != engine.ReceiveReceiving {
		return false
	}
	if r.FileCount > 0 || r.ContentKind == "file" || r.ContentKind == "directory" || r.ContentKind == "mixed" {
		return true
	}
	return r.Progress.TotalBytes >= receiveToastMinBytes
}

func (l *liveState) applyOperations(ops []engine.Operation) {
	now := time.Now()
	byHistory := make(map[string]engine.Operation, len(ops))
	active := make([]engine.Operation, 0, len(ops))
	receives := make([]engine.Operation, 0, 2)
	seenReceives := make(map[string]struct{}, 2)
	seenRetries := make(map[engine.RequestID]struct{}, len(l.retryTargets))
	var operationsByID map[engine.OperationID]engine.Operation
	if len(l.retryTargets) > 0 {
		operationsByID = make(map[engine.OperationID]engine.Operation, len(ops))
		for _, op := range ops {
			operationsByID[op.ID] = op
		}
	}
	hasInFlight := false
	var nextExpiry time.Time

	for _, op := range ops {
		switch op.Kind {
		case engine.OperationSend:
			retry, retried := l.retryTargets[op.RequestID]
			if retried {
				seenRetries[op.RequestID] = struct{}{}
				retry.seen = true
				for _, previousID := range retry.sources {
					if previous, ok := operationsByID[previousID]; ok {
						retry.targets = mergeRetryTargets(retry.targets, previous.Targets)
					}
				}
				l.retryTargets[op.RequestID] = retry
			}
			if op.HistoryID != "" {
				if _, exists := byHistory[string(op.HistoryID)]; !exists {
					projected := op
					if retried {
						projected.Targets = mergeRetryTargets(retry.targets, op.Targets)
					}
					byHistory[string(op.HistoryID)] = projected
				}
			}
			if !op.Done() {
				hasInFlight = true
				active = append(active, op)
				continue
			}
			age := now.Sub(time.UnixMilli(op.UpdatedAtMs))
			if age >= 0 && age <= transferRecentBannerWindow {
				active = append(active, op)
				exp := time.UnixMilli(op.UpdatedAtMs).Add(transferRecentBannerWindow)
				if nextExpiry.IsZero() || exp.Before(nextExpiry) {
					nextExpiry = exp
				}
			}
		case engine.OperationReceive:
			id := string(op.ID)
			if !op.Done() {
				hasInFlight = true
				seenReceives[id] = struct{}{}
				if _, locallyDiscarded := l.discardedReceives[id]; !locallyDiscarded && shouldShowReceiveToast(op.Receive) {
					receives = append(receives, op)
				}
			}
		}
	}
	for req, retry := range l.retryTargets {
		if _, ok := seenRetries[req]; !ok && (retry.seen || (!retry.expiresAt.IsZero() && now.After(retry.expiresAt))) {
			delete(l.retryTargets, req)
		}
	}
	for id := range l.discardedReceives {
		if _, stillActive := seenReceives[id]; !stillActive {
			delete(l.discardedReceives, id)
		}
	}
	l.opsByHistory = byHistory
	l.activeOps = active
	l.activeReceives = receives
	switch {
	case hasInFlight:
		l.opsNextRefresh = now.Add(transferFallbackPollPeriod)
	case !nextExpiry.IsZero():
		l.opsNextRefresh = nextExpiry
	default:
		l.opsNextRefresh = time.Time{}
	}
}

func mergeRetryTargets(previous, current []engine.TargetStatus) []engine.TargetStatus {
	targets := slices.Clone(previous)
	for _, target := range current {
		index := slices.IndexFunc(targets, func(prior engine.TargetStatus) bool {
			return prior.BackendID == target.BackendID && prior.TargetID == target.TargetID
		})
		if index < 0 {
			targets = append(targets, target)
		} else {
			targets[index] = target
		}
	}
	return targets
}

func (d *viewState) peerDisplayName(peerID engine.DeviceID, backendID engine.PluginID) string {
	id := string(peerID)
	for _, dev := range d.devices {
		if dev.id == id || dev.deviceID == id {
			if dev.name != "" {
				return dev.name
			}
		}
	}
	if d.live != nil {
		if p, ok := d.live.peers[id]; ok && p.Name != "" {
			return p.Name
		}
	}
	if id != "" {
		return id
	}
	return string(backendID)
}

func (d *viewState) discardReceive(opID string) {
	if d.live == nil || opID == "" {
		return
	}
	l := d.live
	if l.discardedReceives == nil {
		l.discardedReceives = map[string]struct{}{}
	}
	l.discardedReceives[opID] = struct{}{}
	kept := l.activeReceives[:0]
	for _, op := range l.activeReceives {
		if string(op.ID) != opID {
			kept = append(kept, op)
		}
	}
	l.activeReceives = kept
	client := l.client
	if client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(l.ctx, 5*time.Second)
		_ = client.DiscardReceive(ctx, opID)
		cancel()
		l.markOperationsDirty()
	}()
}

func (d *viewState) receiveToastTitle(r *engine.ReceiveOperation) string {
	peer := d.peerDisplayName(r.PeerID, r.BackendID)
	switch {
	case r.ContentKind == "directory":
		return fmt.Sprintf(d.tr("正在接收来自 %s 的文件夹"), peer)
	case r.FileCount > 1:
		return fmt.Sprintf(d.tr("正在接收 %d 个文件（来自 %s）"), r.FileCount, peer)
	case r.FileCount == 1 || r.ContentKind == "file":
		return fmt.Sprintf(d.tr("正在接收来自 %s 的文件"), peer)
	case r.ContentKind == "image":
		return fmt.Sprintf(d.tr("正在接收来自 %s 的图片"), peer)
	default:
		return fmt.Sprintf(d.tr("正在接收来自 %s 的内容"), peer)
	}
}

func (d *viewState) syncReceiveToasts() {
	l := d.live
	activeIDs := map[string]struct{}{}
	if l != nil {
		for _, op := range l.activeReceives {
			if op.Receive == nil {
				continue
			}
			opID := string(op.ID)
			toastID := toastIDReceivePrefix + opID
			activeIDs[toastID] = struct{}{}
			if d.receiveToastIDs == nil {
				d.receiveToastIDs = map[string]struct{}{}
			}
			d.receiveToastIDs[toastID] = struct{}{}

			var progress *float32
			desc := d.tr("正在接收…")
			if op.Receive.Progress.TotalBytes > 0 {
				frac := float32(math.Max(0, math.Min(1, float64(op.Receive.Progress.BytesReceived)/float64(op.Receive.Progress.TotalBytes))))
				progress = &frac
				pct := int(math.Round(float64(frac) * 100))
				desc = fmt.Sprintf("%d%% · %s / %s", pct, humanBytes(op.Receive.Progress.BytesReceived), humanBytes(op.Receive.Progress.TotalBytes))
			}
			d.toasts.SyncPersistent(toastID, d.receiveToastTitle(op.Receive), desktopkit.ToastOptions{
				Status:      desktopkit.ToastInformation,
				Loading:     true,
				Description: desc,
				Progress:    progress,
				CloseLabel:  d.tr("放弃接收"),
				OnDismiss: func() {
					if d.suppressReceiveToastDiscard {
						return
					}
					d.discardReceive(opID)
				},
			})
		}
	}
	for toastID := range d.receiveToastIDs {
		if _, ok := activeIDs[toastID]; ok {
			continue
		}
		d.suppressReceiveToastDiscard = true
		d.toasts.Dismiss(toastID)
		d.suppressReceiveToastDiscard = false
		delete(d.receiveToastIDs, toastID)
	}
}

func targetErrorText(d *viewState, err *engine.Error) string {
	if err == nil {
		return ""
	}
	switch err.Code {
	case engine.CodeUnavailable:
		return d.tr("暂不可用")
	case engine.CodeTimeout:
		return d.tr("连接超时")
	case engine.CodeCancelled:
		return d.tr("已取消")
	case engine.CodeSyncDisabled:
		return d.tr("同步已暂停")
	case engine.CodeSourceChanged:
		return d.tr("源文件已变更或不存在")
	case engine.CodeLimitExceeded:
		return d.tr("超出大小限制")
	case engine.CodeUnsupported:
		if err.Message == engine.OriginalImageUpgradeMessage {
			return d.tr("请更新接收设备上的 Unic，以接收原格式图片")
		}
		return string(err.Code)
	default:
		return string(err.Code)
	}
}

func deviceSendBlockedBySyncPolicy(t engine.TargetStatus) bool {
	return t.TargetKind == engine.TargetDevice && t.Error != nil && t.Error.Code == engine.CodeSyncDisabled &&
		t.ReceiptStage == "" && (t.Progress == nil || t.Progress.BytesSent == 0)
}

func (d *viewState) failedTargetPresentation(t engine.TargetStatus, external bool) (desktopkit.StatusTone, string, string) {
	if t.ReceiptStage == engine.ReceiptStageLocalWritten {
		return desktopkit.StatusCritical, d.tr("未收到对端确认"), d.tr("本地已写出，但未收到对端确认")
	}
	if deviceSendBlockedBySyncPolicy(t) {
		return desktopkit.StatusNeutral, d.tr("本机暂停同步，未发送"), ""
	}
	if !external && t.TargetKind == engine.TargetDevice && t.Error != nil && t.Error.Code == engine.CodeUnavailable {
		id := t.TargetID
		if id == "" {
			id = string(t.PeerID)
		}
		for _, dev := range d.devices {
			if id != "" && (dev.id == id || dev.deviceID == id) && !dev.online {
				return desktopkit.StatusNeutral, d.tr("离线"), ""
			}
		}
		return desktopkit.StatusNeutral, d.tr("未送达"), ""
	}
	return desktopkit.StatusCritical, d.tr("发送失败"), targetErrorText(d, t.Error)
}

func (d *viewState) transferTargetItem(idPrefix string, t engine.TargetStatus) desktopkit.TransferStatusItem {
	name, _, external, _ := d.deliveryTargetMeta(t)
	item := desktopkit.TransferStatusItem{
		ID:    idPrefix + ":" + string(t.BackendID) + ":" + t.TargetID,
		Label: name,
	}
	if external {
		item.Image = d.syncPluginImage(string(t.BackendID))
	}
	formatBytes := func(p *engine.TransferProgress) string {
		if p == nil || p.TotalBytes <= 0 {
			return ""
		}
		return humanBytes(p.BytesSent) + " / " + humanBytes(p.TotalBytes)
	}
	switch t.State {
	case engine.TargetQueued:
		item.Tone = desktopkit.StatusNeutral
		item.Status = d.tr("排队中")
	case engine.TargetSending:
		item.Tone = desktopkit.StatusInfo
		if t.ReceiptStage == engine.ReceiptStageLocalWritten {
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
	case engine.TargetSent:
		item.Tone = desktopkit.StatusPositive
		switch t.ReceiptStage {
		case engine.ReceiptStageRemoteReceived:
			item.Status = d.tr("对端已接收")
		case engine.ReceiptStageRelayStored:
			item.Status = d.tr("已暂存中转")
		default:
			item.Status = d.tr("已发送")
		}
	case engine.TargetDiscarded:
		item.Tone = desktopkit.StatusWarning
		item.Status = d.tr("对端未接纳")
	case engine.TargetSuperseded:
		item.Tone = desktopkit.StatusNeutral
		item.Status = d.tr("已被新内容替代")
	case engine.TargetInterrupted:
		item.Tone = desktopkit.StatusWarning
		item.Status = d.tr("已中断")
	case engine.TargetFailed:
		item.Tone, item.Status, item.Reason = d.failedTargetPresentation(t, external)
	default:
		item.Tone = desktopkit.StatusNeutral
		item.Status = string(t.State)
	}
	return item
}

func (d *viewState) toolbarTransferStatus(c *ui.Context, k desktopkit.Kit) {
	l := d.live
	if l == nil {
		return
	}
	items := make([]desktopkit.TransferStatusItem, 0, 4)
	var totalBytes, sentBytes int64
	activeCount, receivedCount, failedCount, discardedCount, pausedCount := 0, 0, 0, 0, 0
	hasExternal := false
	hasCriticalFailure := false
	pending := l.sendCancel != nil
	for _, op := range l.activeOps {
		if op.RequestID == l.sendRequest {
			pending = false
		}
		for _, t := range op.Targets {
			item := d.transferTargetItem(string(op.ID), t)
			items = append(items, item)
			hasExternal = hasExternal || t.TargetKind == engine.TargetGroup || t.TargetKind == engine.TargetRepository
			switch t.State {
			case engine.TargetQueued, engine.TargetSending:
				activeCount++
				if t.Progress != nil && t.Progress.TotalBytes > 0 {
					totalBytes += t.Progress.TotalBytes
					sentBytes += t.Progress.BytesSent
				}
			case engine.TargetSent:
				receivedCount++
			case engine.TargetDiscarded:
				discardedCount++
			case engine.TargetFailed:
				failedCount++
				if deviceSendBlockedBySyncPolicy(t) {
					pausedCount++
				}
				hasCriticalFailure = hasCriticalFailure || item.Tone == desktopkit.StatusCritical
			}
		}
	}
	if len(items) == 0 && !pending {
		ui.Box(c.Key("transfer-status-placeholder")).Size(desktopkit.TransferStatusSize, desktopkit.TransferStatusSize).
			Shrink(0).PassThrough().AccessHidden(true)
		return
	}
	props := desktopkit.TransferStatusProps{
		Label: d.tr("传输进度"),
		Title: d.tr("传输进度"),
		Items: items,
	}
	if l.sendCancel != nil && !l.sendCancelling {
		props.CancelLabel = d.tr("取消发送")
		props.OnCancel = func() {
			l.sendCancelling = true
			l.sendCancel()
		}
	}
	sentSummary := d.deliverySummary(receivedCount, len(items), hasExternal)
	switch {
	case l.sendCancelling:
		props.Tone = desktopkit.StatusInfo
		props.Status = d.tr("正在取消…")
	case pending:
		props.Tone = desktopkit.StatusInfo
		props.Status = d.tr(historySendStageLabel(l.sendStage))
	case activeCount > 0:
		props.Tone = desktopkit.StatusInfo
		props.Status = d.tr("正在传输…")
		props.Summary = fmt.Sprintf(d.tr("正在传输到 %d 台设备"), activeCount)
		if hasExternal {
			props.Summary = props.Status
		}
		if totalBytes > 0 {
			pct := math.Max(0, math.Min(100, float64(sentBytes)*100/float64(totalBytes)))
			props.Value = &pct
		}
	case hasCriticalFailure:
		props.Tone = desktopkit.StatusCritical
		props.Status = d.tr("发送失败")
		props.Summary = sentSummary
	case discardedCount > 0 && receivedCount == 0:
		props.Tone = desktopkit.StatusWarning
		props.Status = d.tr("对端未接纳")
	case discardedCount > 0:
		props.Tone = desktopkit.StatusWarning
		props.Status = d.tr("部分发送")
		props.Summary = sentSummary
	case pausedCount > 0 && pausedCount == len(items):
		props.Tone = desktopkit.StatusNeutral
		props.Status = d.tr("本机暂停同步，未发送")
	case failedCount > 0:
		props.Tone = desktopkit.StatusNeutral
		props.Status = d.tr("未送达")
		if receivedCount > 0 {
			props.Status = d.tr("部分发送")
		}
		props.Summary = sentSummary
	default:
		props.Tone = desktopkit.StatusPositive
		props.Status = d.tr("对端已接收")
		if hasExternal {
			props.Status = d.tr("已发送")
		}
		props.Summary = sentSummary
	}
	k.TransferStatus(c.Key("transfer-status"), props)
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

func (d *viewState) deliveryTargetMeta(t engine.TargetStatus) (name string, icon desktopkit.IconName, external bool, retryTarget string) {
	id := t.TargetID
	if id == "" {
		id = string(t.PeerID)
	}
	external = t.TargetKind == engine.TargetGroup || t.TargetKind == engine.TargetRepository

	var devInfo *engine.DeviceInfo
	for _, dev := range d.devices {
		if dev.id == id || dev.deviceID == id {
			if dev.name != "" {
				name = dev.name
			}
			icon = dev.icon
			devInfo = dev.deviceInfo
			if dev.id != "" && dev.id != "local" {
				retryTarget = dev.id
			}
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
	if d.live != nil {
		if p, ok := d.live.peers[id]; ok {
			if p.Kind == "external" {
				external = true
			}
			if name == "" && p.Name != "" {
				name = p.Name
			}
			if devInfo == nil && p.DeviceInfo != nil {
				norm := engine.NormalizeDeviceInfo(*p.DeviceInfo)
				devInfo = &norm
			}
			if !external && retryTarget == "" && p.ID != "" {
				retryTarget = p.ID
			}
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
		return name, desktopkit.IconLink, true, ""
	}
	if retryTarget == "" {
		if t.PeerID != "" {
			retryTarget = string(t.PeerID)
		} else if t.TargetKind == engine.TargetDevice && t.TargetID != "" {
			retryTarget = t.TargetID
		}
	}
	if devInfo != nil {
		icon = deviceKindIcon(devInfo)
	} else if icon == "" {
		icon = desktopkit.IconDesktop
	}
	return name, icon, false, retryTarget
}

func (d *viewState) deliveryTargetItem(idPrefix string, t engine.TargetStatus) desktopkit.DeliveryTargetItem {
	name, icon, external, retryTarget := d.deliveryTargetMeta(t)
	item := desktopkit.DeliveryTargetItem{
		ID:           idPrefix + ":" + string(t.BackendID) + ":" + t.TargetID,
		Label:        name,
		Icon:         icon,
		External:     external,
		ChannelLabel: d.tr("渠道"),
		RetryLabel:   d.tr("重试"),
	}
	if external {
		item.Image = d.syncPluginImage(string(t.BackendID))
	}
	formatBytes := func(p *engine.TransferProgress) string {
		if p == nil || p.TotalBytes <= 0 {
			return ""
		}
		return humanBytes(p.BytesSent) + " / " + humanBytes(p.TotalBytes)
	}
	switch t.State {
	case engine.TargetQueued:
		item.Tone = desktopkit.StatusNeutral
		item.Status = d.tr("排队中")
	case engine.TargetSending:
		item.Tone = desktopkit.StatusInfo
		item.Active = true
		if t.ReceiptStage == engine.ReceiptStageLocalWritten {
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
	case engine.TargetSent:
		item.Tone = desktopkit.StatusPositive
		switch t.ReceiptStage {
		case engine.ReceiptStageRemoteReceived:
			item.Confirmed = true
			item.Status = d.tr("对端已接收")
		case engine.ReceiptStageRelayStored:
			item.Status = d.tr("已暂存中转")
		default:
			item.Status = d.tr("已发送")
		}
	case engine.TargetDiscarded:
		item.Tone = desktopkit.StatusWarning
		item.Status = d.tr("对端未接纳")
		if retryTarget != "" {
			item.Retryable = true
			item.RetryTarget = retryTarget
		}
	case engine.TargetSuperseded:
		item.Tone = desktopkit.StatusNeutral
		item.Status = d.tr("已被新内容替代")
	case engine.TargetInterrupted:
		item.Tone = desktopkit.StatusWarning
		item.Status = d.tr("已中断")
		if retryTarget != "" {
			item.Retryable = true
			item.RetryTarget = retryTarget
		}
	case engine.TargetFailed:
		item.Tone, item.Status, item.Reason = d.failedTargetPresentation(t, external)
		if retryTarget != "" {
			item.Retryable = true
			item.RetryTarget = retryTarget
		}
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
			item.Reason = targetErrorText(d, &engine.Error{Code: engine.Code(backend.ErrorCode)})
		}
		switch engine.BackendDisposition(backend.Disposition) {
		case engine.BackendDisabled:
			item.Reason = d.tr("同步已暂停")
		case engine.BackendAutoFileTooLarge:
			item.Reason = d.tr("超出大小限制")
		}
		items = append(items, item)
	}
	return items
}

func persistedOperationForEntry(v *entry) (engine.Operation, bool) {
	if v == nil || len(v.syncTargets) == 0 {
		return engine.Operation{}, false
	}
	targets := make([]engine.TargetStatus, 0, len(v.syncTargets))
	for _, t := range v.syncTargets {
		if t.BackendID == "" || t.TargetID == "" {
			continue
		}
		st := engine.TargetStatus{
			BackendID:      engine.PluginID(t.BackendID),
			TargetKind:     engine.SyncTargetKind(t.TargetKind),
			TargetID:       t.TargetID,
			PeerID:         engine.DeviceID(t.PeerID),
			State:          engine.TargetState(t.State),
			ReceiptStage:   engine.ReceiptStage(t.ReceiptStage),
			TransportRoute: engine.TransportRoute(t.TransportRoute),
		}
		if t.ErrorCode != "" {
			st.Error = &engine.Error{Code: engine.Code(t.ErrorCode)}
		}
		targets = append(targets, st)
	}
	if len(targets) == 0 {
		return engine.Operation{}, false
	}
	return engine.Operation{
		Kind:      engine.OperationSend,
		HistoryID: engine.HistoryID(v.id),
		Targets:   targets,
	}, true
}

func (d *viewState) renderDeliverySection(c *ui.Context, k desktopkit.Kit, v *entry, inDrawer bool) {
	ui.Column(c).Gap(6).Children(func() {
		if d.live != nil {
			op, ok := d.live.operationForHistory(v.id)
			if !ok || len(op.Targets) == 0 {
				op, ok = persistedOperationForEntry(v)
			}
			if ok && len(op.Targets) > 0 {
				items := make([]desktopkit.DeliveryTargetItem, 0, len(op.Targets))
				received, active, failed, discarded := 0, 0, 0, 0
				hasExternal := false
				hasCriticalFailure := false
				for _, t := range op.Targets {
					item := d.deliveryTargetItem(v.id, t)
					item.RetryBusy = item.ID == d.live.sendRetryItem && (op.RequestID == "" || op.RequestID != d.live.sendRequest)
					hasExternal = hasExternal || item.External
					items = append(items, item)
					switch t.State {
					case engine.TargetSent:
						received++
					case engine.TargetQueued, engine.TargetSending:
						active++
					case engine.TargetFailed:
						failed++
						hasCriticalFailure = hasCriticalFailure || item.Tone == desktopkit.StatusCritical
					case engine.TargetDiscarded, engine.TargetInterrupted:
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
				res := k.DeliveryCard(c.Key("card"), desktopkit.DeliveryCardProps{
					EntryID:       v.id,
					ListLabel:     d.tr("送达情况"),
					Summary:       summary,
					Tone:          headTone,
					ExpandLabel:   d.tr("明细"),
					CollapseLabel: d.tr("收起"),
					Compact:       inDrawer,
					InDrawer:      inDrawer,
					Items:         items,
				})
				if res.RetryTarget != "" && v.id == d.selected {
					d.startHistorySend(v.id, res.RetryTarget, res.RetryItemID, op)
				}
				return
			}
			if items := d.historyBackendItems(v); len(items) > 0 {
				k.DeliveryCard(c.Key("backends"), desktopkit.DeliveryCardProps{
					EntryID:       v.id,
					ListLabel:     d.tr("同步渠道"),
					Summary:       d.tr("同步状态：") + d.tr(syncStateLabel(v.syncState)),
					Tone:          syncStateTone(v.syncState),
					ExpandLabel:   d.tr("明细"),
					CollapseLabel: d.tr("收起"),
					Compact:       inDrawer,
					InDrawer:      inDrawer,
					Items:         items,
				})
				return
			}
			k.DeliveryCard(c.Key("card"), desktopkit.DeliveryCardProps{
				EntryID:        v.id,
				InDrawer:       inDrawer,
				FallbackPrefix: d.tr("同步状态："),
				FallbackValue:  d.tr(syncStateLabel(v.syncState)),
				FallbackTone:   syncStateTone(v.syncState),
			})
			return
		}
		rows := []desktopkit.InsetListRow{}
		for _, peer := range d.devices {
			if peer.id == "local" {
				continue
			}
			rows = append(rows, desktopkit.InsetListRow{ID: peer.id, Title: peer.name, Status: func() { k.Icon(c, desktopkit.IconInfo, 16).TextColor(k.Color("text-secondary")) }})
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			k.Text(c, d.tr("送达"), desktopkit.TextProps{Emphasized: true})
			k.Text(c, fmt.Sprintf(d.tr("0/%d 台设备"), len(rows)), desktopkit.TextProps{Role: desktopkit.RoleCallout, Tone: desktopkit.ToneSecondary})
		})
		k.InsetList(c, desktopkit.InsetListProps{Label: d.tr("送达情况"), Rows: rows})
		k.Text(c, d.tr("本地加密存储 · 设备之间端到端加密"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
	})
}
