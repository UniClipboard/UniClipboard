package desktopui

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	historyDeliveryRecentWindow = 8 * time.Second
	historyDeliveryPollPeriod   = 500 * time.Millisecond
)

type historyRetry struct {
	targets   []engine.TargetStatus
	sources   []engineapi.OperationID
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

func (l *liveState) loadOperations(_ *viewState) {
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

func (l *liveState) applyOperations(ops []engine.Operation) {
	now := time.Now()
	byHistory := make(map[string]engine.Operation, len(ops))
	active := make([]engine.Operation, 0, len(ops))
	seenRetries := make(map[engineapi.RequestID]struct{}, len(l.retryTargets))
	operationsByID := indexRetryOperations(ops, l.retryTargets)
	hasInFlight := false
	var nextExpiry time.Time

	for _, op := range ops {
		switch op.Kind {
		case engineapi.OperationSend:
			projected := op
			if retry, retried := l.retryTargets[op.RequestID]; retried {
				seenRetries[op.RequestID] = struct{}{}
				retry.seen = true
				for _, previousID := range retry.sources {
					if previous, ok := operationsByID[previousID]; ok {
						retry.targets = mergeRetryTargets(retry.targets, previous.Targets)
					}
				}
				l.retryTargets[op.RequestID] = retry
				projected.Targets = mergeRetryTargets(retry.targets, op.Targets)
			}
			if op.HistoryID != "" {
				if _, exists := byHistory[string(op.HistoryID)]; !exists {
					byHistory[string(op.HistoryID)] = projected
				}
			}
			if !op.Done() {
				hasInFlight = true
				active = append(active, op)
			} else {
				age := now.Sub(time.UnixMilli(op.UpdatedAtMs))
				if age >= 0 && age <= historyDeliveryRecentWindow {
					active = append(active, op)
					exp := time.UnixMilli(op.UpdatedAtMs).Add(historyDeliveryRecentWindow)
					if nextExpiry.IsZero() || exp.Before(nextExpiry) {
						nextExpiry = exp
					}
				}
			}
		case engineapi.OperationReceive:
			if !op.Done() {
				hasInFlight = true
			}
		}
	}

	for req, retry := range l.retryTargets {
		if _, ok := seenRetries[req]; !ok && (retry.seen || (!retry.expiresAt.IsZero() && now.After(retry.expiresAt))) {
			delete(l.retryTargets, req)
		}
	}
	l.opsByHistory = byHistory
	l.activeOps = active
	switch {
	case hasInFlight:
		l.opsNextRefresh = now.Add(historyDeliveryPollPeriod)
	case !nextExpiry.IsZero():
		l.opsNextRefresh = nextExpiry
	default:
		l.opsNextRefresh = time.Time{}
	}
}

func indexRetryOperations(ops []engine.Operation, retries map[engineapi.RequestID]historyRetry) map[engineapi.OperationID]engine.Operation {
	if len(retries) == 0 {
		return nil
	}
	index := make(map[engineapi.OperationID]engine.Operation, len(ops))
	for _, op := range ops {
		index[op.ID] = op
	}
	return index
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

func deviceSendBlockedBySyncPolicy(t engine.TargetStatus) bool {
	return t.TargetKind == engineapi.TargetDevice && t.Error != nil && t.Error.Code == engineapi.CodeSyncDisabled &&
		t.ReceiptStage == "" && (t.Progress == nil || t.Progress.BytesSent == 0)
}

func (d *viewState) failedTargetPresentation(t engine.TargetStatus, external bool) (desktopkit.StatusTone, string, string) {
	if t.ReceiptStage == engineapi.ReceiptStageLocalWritten {
		return desktopkit.StatusCritical, d.tr("未收到对端确认"), d.tr("本地已写出，但未收到对端确认")
	}
	if deviceSendBlockedBySyncPolicy(t) {
		return desktopkit.StatusNeutral, d.tr("本机暂停同步，未发送"), ""
	}
	if !external && t.TargetKind == engineapi.TargetDevice && t.Error != nil && t.Error.Code == engineapi.CodeUnavailable {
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
	external = t.TargetKind == engineapi.TargetGroup || t.TargetKind == engineapi.TargetRepository

	var devInfo *engineapi.DeviceInfo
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
		} else if t.TargetKind == engineapi.TargetDevice && t.TargetID != "" {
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

func deliveryTargetItemID(idPrefix string, t engine.TargetStatus) string {
	return idPrefix + ":" + string(t.BackendID) + ":" + t.TargetID
}

func (d *viewState) deliveryTargetItem(idPrefix string, t engine.TargetStatus) desktopkit.DeliveryTargetItem {
	name, icon, external, retryTarget := d.deliveryTargetMeta(t)
	if t.TransportRoute == engineapi.RouteLANDirect {
		name += " · " + d.tr("局域网直传")
	}
	item := desktopkit.DeliveryTargetItem{
		ID:           deliveryTargetItemID(idPrefix, t),
		Label:        name,
		Icon:         icon,
		External:     external,
		ChannelLabel: d.tr("渠道"),
		RetryLabel:   d.tr("重试"),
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
		if retryTarget != "" {
			item.Retryable = true
			item.RetryTarget = retryTarget
		}
	case engineapi.TargetSuperseded:
		item.Tone = desktopkit.StatusNeutral
		item.Status = d.tr("已被新内容替代")
	case engineapi.TargetInterrupted:
		item.Tone = desktopkit.StatusWarning
		item.Status = d.tr("已中断")
		if retryTarget != "" {
			item.Retryable = true
			item.RetryTarget = retryTarget
		}
	case engineapi.TargetFailed:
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
			BackendID:      engineapi.PluginID(t.BackendID),
			TargetKind:     engineapi.SyncTargetKind(t.TargetKind),
			TargetID:       t.TargetID,
			PeerID:         engineapi.DeviceID(t.PeerID),
			State:          engineapi.TargetState(t.State),
			ReceiptStage:   engineapi.ReceiptStage(t.ReceiptStage),
			TransportRoute: engineapi.TransportRoute(t.TransportRoute),
		}
		if t.ErrorCode != "" {
			st.Error = &engine.Error{Code: engineapi.Code(t.ErrorCode)}
		}
		targets = append(targets, st)
	}
	if len(targets) == 0 {
		return engine.Operation{}, false
	}
	return engine.Operation{
		Kind:      engineapi.OperationSend,
		HistoryID: engineapi.HistoryID(v.id),
		Targets:   targets,
	}, true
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
					d.startHistorySend(v.id, target, itemID, op)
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
