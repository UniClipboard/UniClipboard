package desktopui

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	transferRecentBannerWindow  = 8 * time.Second
	transferFallbackPollPeriod  = 500 * time.Millisecond
	transferAntiFlickerBytes    = 1024 * 1024 // 1 MiB (aligned with mobile)
	transferReceiveMinBytes     = 256 * 1024  // 256 KiB for generic receive payloads
	transferAntiFlickerDuration = 300 * time.Millisecond
)

type transferSpeedSample struct {
	bytes    int64
	at       time.Time
	speedBps float64
}

type historyRetry struct {
	targets         []engine.TargetStatus
	sources         []engineapi.OperationID
	cardID          string
	cardCreatedAtMs int64
	seen            bool
	expiresAt       time.Time
}

func (l *liveState) transferCardID(op engine.Operation) string {
	if l != nil {
		if id := l.retryTargets[op.RequestID].cardID; id != "" {
			return id
		}
	}
	return string(op.ID)
}

func (l *liveState) isPreparingTransferRetry(op engine.Operation) bool {
	if l == nil || l.sendCancel == nil || op.RequestID == l.sendRequest {
		return false
	}
	id := l.retryTargets[l.sendRequest].cardID
	return id != "" && id == l.transferCardID(op)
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

func transferOpHasFailure(op engine.Operation) bool {
	if op.Kind == engineapi.OperationReceive {
		return op.Receive != nil && op.Receive.State == engineapi.ReceiveFailed
	}
	for _, t := range op.Targets {
		if t.State == engineapi.TargetFailed || t.State == engineapi.TargetDiscarded || t.State == engineapi.TargetInterrupted {
			return true
		}
	}
	return false
}

func shouldTrackReceiveOp(op engine.Operation, now time.Time) bool {
	r := op.Receive
	if r == nil || r.State == engineapi.ReceiveDiscarded {
		return false
	}
	if r.State == engineapi.ReceiveFailed {
		return true
	}
	if r.FileCount > 0 || r.ContentKind == "file" || r.ContentKind == "directory" || r.ContentKind == "mixed" || r.ContentKind == "image" {
		return true
	}
	if r.Progress.TotalBytes >= transferReceiveMinBytes {
		return true
	}
	endMs := now.UnixMilli()
	if op.Done() && op.UpdatedAtMs > 0 {
		endMs = op.UpdatedAtMs
	}
	return op.CreatedAtMs > 0 && endMs-op.CreatedAtMs >= transferAntiFlickerDuration.Milliseconds()
}

func shouldTrackSendOp(op engine.Operation, manualReqID engineapi.RequestID, now time.Time) bool {
	if len(op.Targets) == 0 {
		return false
	}
	if manualReqID != "" && op.RequestID == manualReqID {
		return true
	}
	if transferOpHasFailure(op) {
		return true
	}
	for _, t := range op.Targets {
		if t.Progress != nil && t.Progress.TotalBytes >= transferAntiFlickerBytes {
			return true
		}
	}
	endMs := now.UnixMilli()
	if op.Done() && op.UpdatedAtMs > 0 {
		endMs = op.UpdatedAtMs
	}
	return op.CreatedAtMs > 0 && endMs-op.CreatedAtMs >= transferAntiFlickerDuration.Milliseconds()
}

func (l *liveState) updateTransferSpeed(opID string, bytes int64, now time.Time, active bool) float64 {
	if l.transferSpeeds == nil {
		l.transferSpeeds = map[string]transferSpeedSample{}
	}
	if !active {
		delete(l.transferSpeeds, opID)
		return 0
	}
	prev, ok := l.transferSpeeds[opID]
	if !ok {
		l.transferSpeeds[opID] = transferSpeedSample{bytes: bytes, at: now}
		return 0
	}
	dt := now.Sub(prev.at)
	dBytes := bytes - prev.bytes
	if dt >= 180*time.Millisecond && dBytes >= 0 {
		instant := float64(dBytes) / dt.Seconds()
		smoothed := instant
		if prev.speedBps > 0 {
			smoothed = prev.speedBps*0.65 + instant*0.35
		}
		l.transferSpeeds[opID] = transferSpeedSample{bytes: bytes, at: now, speedBps: smoothed}
		return smoothed
	}
	return prev.speedBps
}

func (l *liveState) applyOperations(ops []engine.Operation) {
	now := time.Now()
	byHistory := make(map[string]engine.Operation, len(ops))
	active := make([]engine.Operation, 0, len(ops))
	tracked := make([]engine.Operation, 0, len(ops))
	prevTracked := make(map[string]struct{}, len(l.transferOps))
	for _, op := range l.transferOps {
		prevTracked[string(op.ID)] = struct{}{}
	}
	seenReceives := make(map[string]struct{}, 2)
	seenRetries := make(map[engineapi.RequestID]struct{}, len(l.retryTargets))
	operationsByID, retrySources := indexTransferRetrySources(ops, l.retryTargets)
	hasInFlight := false
	var nextExpiry time.Time

	for _, op := range ops {
		id := string(op.ID)
		_, isDismissed := l.dismissedTransfers[id]
		_, wasTracked := prevTracked[id]

		switch op.Kind {
		case engineapi.OperationSend:
			projected := op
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
				if age >= 0 && age <= transferRecentBannerWindow {
					active = append(active, op)
					exp := time.UnixMilli(op.UpdatedAtMs).Add(transferRecentBannerWindow)
					if nextExpiry.IsZero() || exp.Before(nextExpiry) {
						nextExpiry = exp
					}
				}
			}
			if _, replaced := retrySources[op.ID]; replaced {
				// Keep an active source eligible if the service evicts its
				// completed retry while another target is still sending.
				if op.Done() {
					if l.dismissedTransfers == nil {
						l.dismissedTransfers = make(map[string]struct{})
					}
					l.dismissedTransfers[id] = struct{}{}
					delete(l.transferSpeeds, id)
				}
				continue
			}
			if !isDismissed && (shouldTrackSendOp(op, l.sendRequest, now) || retried && len(op.Targets) > 0) {
				if retry.cardID != "" {
					projected.CreatedAtMs = retry.cardCreatedAtMs
				}
				if retried && projected.Done() && slices.ContainsFunc(projected.Targets, isSendingTarget) {
					projected.Phase = engineapi.PhaseSending
				}
				if !projected.Done() || wasTracked || transferOpHasFailure(projected) || now.Sub(time.UnixMilli(op.UpdatedAtMs)) <= transferRecentBannerWindow {
					if sent, lan := lanSendProgress(projected.Targets); lan {
						l.updateTransferSpeed(id, sent, now, !projected.Done())
					}
					tracked = append(tracked, projected)
				}
			}
		case engineapi.OperationReceive:
			if !op.Done() {
				hasInFlight = true
				seenReceives[id] = struct{}{}
			}
			if _, locallyDiscarded := l.discardedReceives[id]; locallyDiscarded {
				continue
			}
			if !isDismissed && shouldTrackReceiveOp(op, now) {
				if !op.Done() || wasTracked || transferOpHasFailure(op) || now.Sub(time.UnixMilli(op.UpdatedAtMs)) <= transferRecentBannerWindow {
					if op.Receive != nil {
						l.updateTransferSpeed(id, op.Receive.Progress.BytesReceived, now, !op.Done())
					}
					tracked = append(tracked, op)
				}
			}
		}
	}

	// Keep unified chronological order (newest CreatedAtMs first) so completing a
	// task never reorders or teleports its row inside the popover.
	sort.SliceStable(tracked, func(i, j int) bool {
		ci, cj := tracked[i].CreatedAtMs, tracked[j].CreatedAtMs
		if ci == 0 {
			ci = tracked[i].UpdatedAtMs
		}
		if cj == 0 {
			cj = tracked[j].UpdatedAtMs
		}
		if ci != cj {
			return ci > cj
		}
		return l.transferCardID(tracked[i]) > l.transferCardID(tracked[j])
	})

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
	l.transferOps = tracked
	if hasInFlight {
		l.transferAutoHideAt = time.Time{}
	}
	switch {
	case hasInFlight:
		l.opsNextRefresh = now.Add(transferFallbackPollPeriod)
	case !nextExpiry.IsZero():
		l.opsNextRefresh = nextExpiry
	default:
		l.opsNextRefresh = time.Time{}
	}
}

func indexTransferRetrySources(ops []engine.Operation, retries map[engineapi.RequestID]historyRetry) (map[engineapi.OperationID]engine.Operation, map[engineapi.OperationID]struct{}) {
	if len(retries) == 0 {
		return nil, nil
	}
	index := make(map[engineapi.OperationID]engine.Operation, len(ops))
	sources := make(map[engineapi.OperationID]struct{})
	for _, op := range ops {
		index[op.ID] = op
		if op.Kind != engineapi.OperationSend || len(op.Targets) == 0 {
			continue
		}
		for _, source := range retries[op.RequestID].sources {
			sources[source] = struct{}{}
		}
	}
	return index, sources
}

func isSendingTarget(t engine.TargetStatus) bool {
	return t.State == engineapi.TargetQueued || t.State == engineapi.TargetSending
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

func (d *viewState) peerDisplayName(peerID engineapi.DeviceID, backendID engineapi.PluginID) string {
	id := string(peerID)
	for _, dev := range d.devices {
		if dev.id == id || dev.deviceID == id {
			if dev.name != "" {
				return dev.name
			}
		}
	}

	if p, ok := d.live.peers[id]; ok && p.Name != "" {
		return p.Name
	}

	if id != "" {
		return id
	}
	return string(backendID)
}

func (d *viewState) discardReceive(opID string) {
	if opID == "" {
		return
	}
	l := d.live
	if l.discardedReceives == nil {
		l.discardedReceives = map[string]struct{}{}
	}
	if l.dismissedTransfers == nil {
		l.dismissedTransfers = map[string]struct{}{}
	}
	l.discardedReceives[opID] = struct{}{}
	l.dismissedTransfers[opID] = struct{}{}
	l.transferOps = slices.DeleteFunc(l.transferOps, func(op engine.Operation) bool {
		return string(op.ID) == opID
	})
	if len(l.transferOps) == 0 && l.sendCancel == nil {
		d.transferPopoverOpen = false
	}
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

func (d *viewState) dismissTransferOp(cardID string) {
	l := d.live
	if l == nil || cardID == "" {
		return
	}
	if l.dismissedTransfers == nil {
		l.dismissedTransfers = map[string]struct{}{}
	}
	l.transferOps = slices.DeleteFunc(l.transferOps, func(op engine.Operation) bool {
		if l.transferCardID(op) != cardID || l.isPreparingTransferRetry(op) {
			return false
		}
		l.dismissedTransfers[string(op.ID)] = struct{}{}
		return true
	})
	if len(l.transferOps) == 0 && l.sendCancel == nil {
		d.transferPopoverOpen = false
		l.transferAutoHideAt = time.Time{}
	}
}

func (d *viewState) clearFinishedTransfers() {
	l := d.live
	if l == nil {
		return
	}
	if l.dismissedTransfers == nil {
		l.dismissedTransfers = map[string]struct{}{}
	}
	kept := l.transferOps[:0]
	for _, op := range l.transferOps {
		if !op.Done() || l.isPreparingTransferRetry(op) {
			kept = append(kept, op)
			continue
		}
		l.dismissedTransfers[string(op.ID)] = struct{}{}
	}
	l.transferOps = kept
	l.transferAutoHideAt = time.Time{}
	if len(l.transferOps) == 0 && l.sendCancel == nil {
		d.transferPopoverOpen = false
	}
}

func (d *viewState) reconcileTransferAutoHide(now time.Time) (autoHideSec int) {
	l := d.live
	if l == nil {
		return 0
	}
	pending := l.sendCancel != nil
	hasActive := pending
	hasFailed := false
	for _, op := range l.transferOps {
		if !op.Done() {
			hasActive = true
		} else if transferOpHasFailure(op) {
			hasFailed = true
		}
	}
	if hasActive || hasFailed || len(l.transferOps) == 0 {
		l.transferAutoHideAt = time.Time{}
		return 0
	}
	if d.transferPopoverOpen {
		// Pause auto-hide countdown while the popover is open.
		l.transferAutoHideAt = time.Time{}
		return 0
	}
	if l.transferAutoHideAt.IsZero() {
		l.transferAutoHideAt = now.Add(transferRecentBannerWindow)
	}
	rem := l.transferAutoHideAt.Sub(now)
	if rem <= 0 {
		// Auto-hide expired: dismiss finished batch so the next transfer starts fresh.
		if l.dismissedTransfers == nil {
			l.dismissedTransfers = map[string]struct{}{}
		}
		for _, op := range l.transferOps {
			l.dismissedTransfers[string(op.ID)] = struct{}{}
		}
		l.transferOps = nil
		l.transferAutoHideAt = time.Time{}
		d.transferPopoverOpen = false
		return 0
	}
	if l.opsNextRefresh.IsZero() || now.Add(500*time.Millisecond).Before(l.opsNextRefresh) {
		l.opsNextRefresh = now.Add(500 * time.Millisecond)
	}
	return int(math.Ceil(rem.Seconds()))
}

func (d *viewState) sidebarTransferVisible() bool {
	l := d.live
	if l == nil {
		return false
	}
	d.reconcileTransferAutoHide(time.Now())
	return l.sendCancel != nil || len(l.transferOps) > 0
}

func (d *viewState) transferSidebarBadgeTone() *desktopkit.StatusTone {
	l := d.live
	if l == nil {
		return nil
	}
	d.reconcileTransferAutoHide(time.Now())
	if l.sendCancel != nil {
		info := desktopkit.StatusInfo
		return &info
	}
	hasActive, hasFailed := false, false
	for _, op := range l.transferOps {
		if !op.Done() {
			hasActive = true
		} else if transferOpHasFailure(op) {
			hasFailed = true
		}
	}
	switch {
	case hasFailed:
		crit := desktopkit.StatusCritical
		return &crit
	case hasActive:
		info := desktopkit.StatusInfo
		return &info
	default:
		return nil
	}
}

func (d *viewState) receiveTaskTitle(r *engineapi.ReceiveOperation) string {
	peer := d.peerDisplayName(r.PeerID, r.BackendID)
	switch {
	case r.ContentKind == "directory":
		return fmt.Sprintf(d.tr("来自 %s 的文件夹"), peer)
	case r.FileCount > 1:
		return fmt.Sprintf(d.tr("%d 个文件（来自 %s）"), r.FileCount, peer)
	case r.FileCount == 1 || r.ContentKind == "file":
		return fmt.Sprintf(d.tr("来自 %s 的文件"), peer)
	case r.ContentKind == "image":
		return fmt.Sprintf(d.tr("来自 %s 的图片"), peer)
	default:
		return fmt.Sprintf(d.tr("来自 %s 的内容"), peer)
	}
}

func (d *viewState) sendTaskTitleAndKind(op engine.Operation) (string, desktopkit.TransferTaskKind) {
	if op.HistoryID == "" {
		return d.tr("发送内容"), desktopkit.TransferKindFile
	}
	id := string(op.HistoryID)
	for i := range d.entries {
		if d.entries[i].id == id {
			return d.entries[i].title, transferKindFromContentKind(d.entries[i].kind)
		}
	}

	if det, ok := d.live.details[id]; ok && strings.TrimSpace(det.title) != "" {
		return det.title, transferKindFromContentKind(det.kind)
	}
	if item, ok := d.live.items[id]; ok {
		return d.tr("剪贴板内容"), transferKindFromHistoryItem(item)
	}
	return d.tr("发送内容"), desktopkit.TransferKindFile
}

func transferKindFromContentKind(k desktopkit.ContentKind) desktopkit.TransferTaskKind {
	switch k {
	case desktopkit.KindFolder:
		return desktopkit.TransferKindFolder
	case desktopkit.KindImage:
		return desktopkit.TransferKindImage
	case desktopkit.KindText, desktopkit.KindCode:
		return desktopkit.TransferKindText
	default:
		return desktopkit.TransferKindFile
	}
}

func transferKindFromHistoryItem(item api.HistoryItem) desktopkit.TransferTaskKind {
	switch item.Kind {
	case "directory":
		return desktopkit.TransferKindFolder
	case "image":
		return desktopkit.TransferKindImage
	case "text", "html", "rtf":
		return desktopkit.TransferKindText
	default:
		return desktopkit.TransferKindFile
	}
}

func receiveTaskKind(r *engineapi.ReceiveOperation) desktopkit.TransferTaskKind {
	if r == nil {
		return desktopkit.TransferKindFile
	}
	switch r.ContentKind {
	case "directory":
		return desktopkit.TransferKindFolder
	case "image":
		return desktopkit.TransferKindImage
	case "text", "html", "rtf":
		return desktopkit.TransferKindText
	default:
		return desktopkit.TransferKindFile
	}
}

func (d *viewState) peerConnectionRouteLabel(peerID engineapi.DeviceID) string {
	id := string(peerID)
	for _, dev := range d.devices {
		if dev.id != id && dev.deviceID != id {
			continue
		}
		for _, b := range dev.bindings {
			switch b.connectionPath {
			case "direct":
				return d.tr("直连")
			case "derp", "peer_relay":
				return d.tr("中转")
			}
		}
	}
	return ""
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

func (d *viewState) transferTargetRow(idPrefix string, historyID engineapi.HistoryID, t engine.TargetStatus) desktopkit.TransferTargetRow {
	name, _, external, retryTarget := d.deliveryTargetMeta(t)
	row := desktopkit.TransferTargetRow{
		ID:         idPrefix + ":" + string(t.BackendID) + ":" + t.TargetID,
		Name:       name,
		Progress:   -1,
		RetryLabel: d.tr("重发"),
	}
	canRetry := !external && retryTarget != "" && historyID != ""
	switch t.State {
	case engineapi.TargetQueued:
		row.Tone = desktopkit.StatusNeutral
		row.Status = d.tr("排队中")
		row.Queued = true
		row.Progress = 8
	case engineapi.TargetSending:
		row.Tone = desktopkit.StatusInfo
		if t.ReceiptStage == engineapi.ReceiptStageLocalWritten {
			row.Status = d.tr("等待确认…")
			row.Progress = 94
		} else if t.Progress != nil && t.Progress.TotalBytes > 0 {
			pct := math.Max(0, math.Min(100, float64(t.Progress.BytesSent)*100/float64(t.Progress.TotalBytes)))
			row.Progress = pct
			row.Status = fmt.Sprintf("%d%%", int(math.Round(pct)))
		} else {
			row.Status = d.tr("传输中")
			row.Progress = -1
		}
	case engineapi.TargetSent:
		row.Tone = desktopkit.StatusPositive
		row.Progress = 100
		row.Muted = true
		switch t.ReceiptStage {
		case engineapi.ReceiptStageRemoteReceived:
			row.Status = d.tr("已接收")
		case engineapi.ReceiptStageRelayStored:
			row.Status = d.tr("已暂存中转")
		default:
			row.Status = d.tr("已发送")
		}
	case engineapi.TargetDiscarded:
		row.Tone = desktopkit.StatusWarning
		row.Status = d.tr("对端未接纳")
		row.Progress = 100
		if canRetry {
			row.RetryTarget = retryTarget
		}
	case engineapi.TargetSuperseded:
		row.Tone = desktopkit.StatusNeutral
		row.Status = d.tr("已被新内容替代")
		row.Muted = true
		row.Progress = 100
	case engineapi.TargetInterrupted:
		row.Tone = desktopkit.StatusWarning
		row.Status = d.tr("传输中断")
		row.Progress = 100
		if canRetry {
			row.RetryTarget = retryTarget
		}
	case engineapi.TargetFailed:
		row.Tone, row.Status = d.calmFailedTargetPresentation(t, external)
		if row.Tone == desktopkit.StatusNeutral {
			row.Muted = true
		} else if canRetry {
			row.RetryTarget = retryTarget
		}
		if t.Progress != nil && t.Progress.TotalBytes > 0 {
			row.Progress = math.Max(12, math.Min(100, float64(t.Progress.BytesSent)*100/float64(t.Progress.TotalBytes)))
		} else {
			row.Progress = 100
		}
	default:
		row.Tone = desktopkit.StatusNeutral
		row.Status = string(t.State)
		row.Muted = true
		row.Progress = 100
	}
	return row
}

func (d *viewState) calmFailedTargetPresentation(t engine.TargetStatus, external bool) (desktopkit.StatusTone, string) {
	if deviceSendBlockedBySyncPolicy(t) {
		return desktopkit.StatusNeutral, d.tr("已暂停同步")
	}
	if !external && t.TargetKind == engineapi.TargetDevice && t.Error != nil && t.Error.Code == engineapi.CodeUnavailable {
		id := t.TargetID
		if id == "" {
			id = string(t.PeerID)
		}
		for _, dev := range d.devices {
			if id != "" && (dev.id == id || dev.deviceID == id) && !dev.online {
				return desktopkit.StatusNeutral, d.tr("离线")
			}
		}
		return desktopkit.StatusWarning, d.tr("未送达")
	}
	if t.ReceiptStage == engineapi.ReceiptStageLocalWritten {
		return desktopkit.StatusWarning, d.tr("暂未响应")
	}
	if t.Error != nil && t.Error.Code == engineapi.CodeTimeout {
		return desktopkit.StatusWarning, d.tr("暂未响应")
	}
	if reason := targetErrorText(d, t.Error); reason != "" {
		return desktopkit.StatusWarning, reason
	}
	return desktopkit.StatusWarning, d.tr("未送达")
}

func (d *viewState) transferRelativeTime(updatedAtMs int64) string {
	if updatedAtMs <= 0 {
		return d.tr("刚刚")
	}
	diff := time.Since(time.UnixMilli(updatedAtMs))
	if diff < time.Minute {
		return d.tr("刚刚")
	}
	mins := int(diff.Minutes())
	if mins < 60 {
		return fmt.Sprintf(d.tr("%d 分钟前"), mins)
	}
	return fmt.Sprintf(d.tr("%d 小时前"), int(diff.Hours()))
}

func (d *viewState) buildTransferTaskItem(op engine.Operation) (desktopkit.TransferTaskItem, *float64) {
	if op.Kind == engineapi.OperationReceive && op.Receive != nil {
		return d.buildReceiveTaskItem(op)
	}
	return d.buildSendTaskItem(op)
}

func (d *viewState) buildReceiveTaskItem(op engine.Operation) (desktopkit.TransferTaskItem, *float64) {
	l := d.live
	id := string(op.ID)
	r := op.Receive
	active := !op.Done()
	failed := r.State == engineapi.ReceiveFailed
	peer := d.peerDisplayName(r.PeerID, r.BackendID)
	sub := fmt.Sprintf(d.tr("来自 %s"), peer)
	if r.TransportRoute == engineapi.RouteLANDirect {
		sub = d.tr("局域网直传") + " · " + sub
	} else if route := d.peerConnectionRouteLabel(r.PeerID); route != "" {
		sub += " · " + route
	}
	item := desktopkit.TransferTaskItem{
		ID:          id,
		Direction:   desktopkit.TransferDirReceive,
		Kind:        receiveTaskKind(r),
		Title:       d.receiveTaskTitle(r),
		Subtitle:    sub,
		CancelLabel: d.tr("放弃接收"),
		RemoveLabel: d.tr("移除记录"),
	}
	var pctPtr *float64
	if r.Progress.TotalBytes > 0 {
		pct := math.Max(0, math.Min(100, float64(r.Progress.BytesReceived)*100/float64(r.Progress.TotalBytes)))
		pctPtr = &pct
		item.Progress = pctPtr
	}
	switch {
	case active:
		item.State = desktopkit.TransferStateActive
		item.StatusTone = desktopkit.StatusInfo
		item.CanCancel = true
		if pctPtr != nil {
			item.StatusText = fmt.Sprintf("%d%%", int(math.Round(*pctPtr)))
			item.MetaLeft = humanBytes(r.Progress.BytesReceived) + " / " + humanBytes(r.Progress.TotalBytes)
		} else {
			item.StatusText = d.tr("接收中…")
			item.MetaLeft = d.tr("正在接收…")
		}
		if l != nil {
			if sample, ok := l.transferSpeeds[id]; ok && sample.speedBps >= 1024 {
				item.MetaRight = humanBytes(int64(sample.speedBps)) + "/s"
			}
		}
	case failed:
		item.State = desktopkit.TransferStateFailed
		item.StatusTone = desktopkit.StatusWarning
		item.TimeText = d.transferRelativeTime(op.UpdatedAtMs)
		reason := targetErrorText(d, op.Error)
		if reason == "" {
			reason = d.tr("传输中断")
		}
		item.SummaryPrefix = fmt.Sprintf(d.tr("来自 %s · "), peer)
		item.SummaryHighlight = reason
		item.SummaryHighlightTone = desktopkit.StatusWarning
		item.CanRemove = true
	default:
		item.State = desktopkit.TransferStateDone
		item.StatusTone = desktopkit.StatusPositive
		item.TimeText = d.transferRelativeTime(op.UpdatedAtMs)
		full := 100.0
		item.Progress = &full
		if r.Progress.TotalBytes > 0 {
			item.Subtitle = humanBytes(r.Progress.TotalBytes) + " · " + d.tr("已保存到历史")
		} else {
			item.Subtitle = d.tr("已保存到历史")
		}
		item.CanRemove = true
	}
	return item, pctPtr
}

type sendTargetsSummary struct {
	rows            []desktopkit.TransferTargetRow
	pctPtr          *float64
	activeCount     int
	sentCount       int
	failedCount     int
	skippedCount    int
	discardedCount  int
	firstFailedRow  *desktopkit.TransferTargetRow
	firstSkippedRow *desktopkit.TransferTargetRow
	hasExternal     bool
	hasLAN          bool
	activeExternal  bool
	activeLAN       bool
	hasRetryable    bool
}

func lanSendProgress(targets []engine.TargetStatus) (sent int64, lan bool) {
	for _, t := range targets {
		if t.TransportRoute != engineapi.RouteLANDirect {
			continue
		}
		lan = true
		if t.Progress != nil {
			sent += t.Progress.BytesSent
		}
	}
	return sent, lan
}

func (d *viewState) summarizeSendTargets(op engine.Operation, cardID string, preparingRetry bool) sendTargetsSummary {
	s := sendTargetsSummary{rows: make([]desktopkit.TransferTargetRow, 0, len(op.Targets))}
	var sentBytes, totalBytes int64
	for _, t := range op.Targets {
		if preparingRetry && deliveryTargetItemID(string(op.HistoryID), t) == d.live.sendRetryItem {
			t.State = engineapi.TargetQueued
			t.Progress = nil
		}
		row := d.transferTargetRow(cardID, op.HistoryID, t)
		s.rows = append(s.rows, row)
		rowRef := &s.rows[len(s.rows)-1]
		_, _, external, retryTarget := d.deliveryTargetMeta(t)
		s.hasExternal = s.hasExternal || external
		s.hasLAN = s.hasLAN || t.TransportRoute == engineapi.RouteLANDirect
		switch t.State {
		case engineapi.TargetQueued, engineapi.TargetSending:
			s.activeCount++
			s.activeExternal = s.activeExternal || external
			s.activeLAN = s.activeLAN || t.TransportRoute == engineapi.RouteLANDirect
			if t.Progress != nil && t.Progress.TotalBytes > 0 {
				totalBytes += t.Progress.TotalBytes
				sentBytes += t.Progress.BytesSent
			}
		case engineapi.TargetSent:
			s.sentCount++
			if !preparingRetry && cardID == string(op.ID) && t.Progress != nil && t.Progress.TotalBytes > 0 {
				totalBytes += t.Progress.TotalBytes
				sentBytes += t.Progress.TotalBytes
			}
		case engineapi.TargetSuperseded:
			s.skippedCount++
			if s.firstSkippedRow == nil {
				s.firstSkippedRow = rowRef
			}
		case engineapi.TargetDiscarded:
			s.discardedCount++
			if s.firstFailedRow == nil {
				s.firstFailedRow = rowRef
			}
			s.hasRetryable = s.hasRetryable || (retryTarget != "" && op.HistoryID != "")
		case engineapi.TargetFailed, engineapi.TargetInterrupted:
			if row.Tone == desktopkit.StatusNeutral {
				s.skippedCount++
				if s.firstSkippedRow == nil {
					s.firstSkippedRow = rowRef
				}
			} else {
				s.failedCount++
				if s.firstFailedRow == nil {
					s.firstFailedRow = rowRef
				}
				s.hasRetryable = s.hasRetryable || (retryTarget != "" && op.HistoryID != "")
			}
		}
	}
	if totalBytes > 0 {
		pct := math.Max(0, math.Min(100, float64(sentBytes)*100/float64(totalBytes)))
		s.pctPtr = &pct
	}
	return s
}

func (d *viewState) buildSendTaskItem(op engine.Operation) (desktopkit.TransferTaskItem, *float64) {
	l := d.live
	title, kind := d.sendTaskTitleAndKind(op)
	cardID := l.transferCardID(op)
	preparingRetry := l.isPreparingTransferRetry(op)
	sum := d.summarizeSendTargets(op, cardID, preparingRetry)
	isCurrentManualSend := l != nil && l.sendCancel != nil && op.RequestID == l.sendRequest
	hasLAN := sum.hasLAN
	item := desktopkit.TransferTaskItem{
		ID:          cardID,
		Direction:   desktopkit.TransferDirSend,
		Kind:        kind,
		Title:       title,
		Progress:    sum.pctPtr,
		Targets:     sum.rows,
		CancelLabel: d.tr("取消发送"),
		RetryLabel:  d.tr("重发"),
		RemoveLabel: d.tr("移除记录"),
		ExpandLabel: d.tr("展开设备详情"),
	}
	switch {
	case preparingRetry:
		item.State = desktopkit.TransferStateActive
		item.StatusTone = desktopkit.StatusInfo
		item.StatusText = d.pendingTransferStatus()
		item.Subtitle = d.deliverySummary(sum.sentCount, len(op.Targets), sum.hasExternal)
		item.CanCancel = !l.sendCancelling
	case !op.Done():
		item.State = desktopkit.TransferStateActive
		item.StatusTone = desktopkit.StatusInfo
		targetCount, hasExternal := len(op.Targets), sum.hasExternal
		if cardID != string(op.ID) {
			targetCount, hasExternal, hasLAN = max(1, sum.activeCount), sum.activeExternal, sum.activeLAN
		}
		item.Subtitle = fmt.Sprintf(d.tr("发送到 %d 台设备"), targetCount)
		if hasExternal {
			item.Subtitle = d.tr("正在传输…")
		}
		if l != nil {
			if sample, ok := l.transferSpeeds[string(op.ID)]; ok && sample.speedBps >= 1024 {
				item.Subtitle += " · " + humanBytes(int64(sample.speedBps)) + "/s"
			}
		}
		if hasLAN {
			item.Subtitle += " · " + d.tr("局域网直传")
		}
		if isCurrentManualSend && l.sendCancelling {
			item.StatusText = d.tr("正在取消…")
		} else if sum.pctPtr != nil {
			item.StatusText = fmt.Sprintf("%d%%", int(math.Round(*sum.pctPtr)))
		} else {
			item.StatusText = d.tr("传输中…")
		}
		item.CanCancel = isCurrentManualSend && !l.sendCancelling
	case sum.failedCount > 0 || sum.discardedCount > 0:
		item.State = desktopkit.TransferStateFailed
		item.StatusTone = desktopkit.StatusWarning
		item.TimeText = d.transferRelativeTime(op.UpdatedAtMs)
		undelivered := sum.failedCount + sum.discardedCount
		if sum.sentCount > 0 {
			item.SummaryPrefix = fmt.Sprintf(d.tr("%d/%d 台已送达 · "), sum.sentCount, len(op.Targets))
		}
		if sum.firstFailedRow != nil {
			reason := sum.firstFailedRow.Status
			if sum.firstFailedRow.Reason != "" {
				reason = sum.firstFailedRow.Reason
			}
			hl := sum.firstFailedRow.Name
			if undelivered > 1 {
				hl += fmt.Sprintf(d.tr(" 等 %d 台"), undelivered)
			}
			if reason != "" {
				hl += " " + reason
			}
			item.SummaryHighlight = hl
		} else {
			item.SummaryHighlight = d.tr("未送达")
		}
		item.SummaryHighlightTone = desktopkit.StatusWarning
		item.CanRetry = sum.hasRetryable && (l == nil || l.sendCancel == nil)
		item.CanRemove = true
	case sum.skippedCount > 0:
		item.State = desktopkit.TransferStateSkipped
		item.StatusTone = desktopkit.StatusNeutral
		item.TimeText = d.transferRelativeTime(op.UpdatedAtMs)
		if sum.sentCount > 0 {
			item.SummaryPrefix = fmt.Sprintf(d.tr("已送达 %d 台 · "), sum.sentCount)
		}
		if sum.firstSkippedRow != nil {
			item.SummaryHighlight = sum.firstSkippedRow.Name + " " + sum.firstSkippedRow.Status
		}
		item.SummaryHighlightTone = desktopkit.StatusNeutral
		item.CanRemove = true
	default:
		item.State = desktopkit.TransferStateDone
		item.StatusTone = desktopkit.StatusPositive
		item.TimeText = d.transferRelativeTime(op.UpdatedAtMs)
		item.Subtitle = d.deliverySummary(sum.sentCount, len(op.Targets), sum.hasExternal)
		item.CanRemove = true
	}
	return item, sum.pctPtr
}

func (d *viewState) retryTransferOp(cardID string) {
	d.retryTransferTarget(cardID, "")
}

func (d *viewState) retryTransferTarget(cardID, onlyTarget string) {
	l := d.live
	if l == nil || l.sendCancel != nil {
		return
	}
	for _, op := range l.transferOps {
		if l.transferCardID(op) != cardID || op.Kind != engineapi.OperationSend || op.HistoryID == "" {
			continue
		}
		for _, t := range op.Targets {
			if t.State != engineapi.TargetFailed && t.State != engineapi.TargetDiscarded && t.State != engineapi.TargetInterrupted {
				continue
			}
			_, _, external, retryTarget := d.deliveryTargetMeta(t)
			if external || retryTarget == "" {
				continue
			}
			if onlyTarget != "" && retryTarget != onlyTarget {
				continue
			}
			itemID := deliveryTargetItemID(string(op.HistoryID), t)
			d.startHistorySend(string(op.HistoryID), retryTarget, itemID, op)
			return
		}
	}
}

type transferAggregate struct {
	items           []desktopkit.TransferTaskItem
	activeSendCount int
	activeRecvCount int
	activeCount     int
	doneCount       int
	failedCount     int
	avgProgress     *float64
}

func (d *viewState) collectTransferAggregate(pendingManual bool) transferAggregate {
	l := d.live
	agg := transferAggregate{items: make([]desktopkit.TransferTaskItem, 0, len(l.transferOps)+1)}
	var pctSum float64
	pctCount := 0

	if pendingManual && !slices.ContainsFunc(l.transferOps, l.isPreparingTransferRetry) {
		agg.activeCount++
		agg.activeSendCount++
		st := d.pendingTransferStatus()
		agg.items = append(agg.items, desktopkit.TransferTaskItem{
			ID:          "pending-manual-send",
			Direction:   desktopkit.TransferDirSend,
			Kind:        desktopkit.TransferKindFile,
			State:       desktopkit.TransferStateActive,
			Title:       d.tr("发送内容"),
			StatusText:  st,
			StatusTone:  desktopkit.StatusInfo,
			Subtitle:    st,
			CanCancel:   !l.sendCancelling,
			CancelLabel: d.tr("取消发送"),
		})
	}

	for _, op := range l.transferOps {
		item, pctPtr := d.buildTransferTaskItem(op)
		agg.items = append(agg.items, item)
		switch item.State {
		case desktopkit.TransferStateActive:
			agg.activeCount++
			if item.Direction == desktopkit.TransferDirReceive {
				agg.activeRecvCount++
			} else {
				agg.activeSendCount++
			}
			if pctPtr != nil {
				pctSum += *pctPtr
				pctCount++
			}
		case desktopkit.TransferStateFailed:
			agg.doneCount++
			agg.failedCount++
		default:
			agg.doneCount++
		}
	}
	if pctCount > 0 {
		avg := pctSum / float64(pctCount)
		agg.avgProgress = &avg
	}
	return agg
}

func (d *viewState) cancelTransferByID(id string) {
	l := d.live
	if l == nil {
		return
	}
	if id == "pending-manual-send" {
		if l.sendCancel != nil && !l.sendCancelling {
			l.sendCancelling = true
			l.sendCancel()
		}
		return
	}
	for _, op := range l.transferOps {
		if l.transferCardID(op) != id {
			continue
		}
		if op.Kind == engineapi.OperationReceive {
			d.discardReceive(id)
		} else if l.sendCancel != nil && !l.sendCancelling &&
			(op.RequestID == l.sendRequest || l.isPreparingTransferRetry(op)) {
			l.sendCancelling = true
			l.sendCancel()
		}
		return
	}
}

func (d *viewState) pendingTransferStatus() string {
	if d.live.sendCancelling {
		return d.tr("正在取消…")
	}
	return d.tr(historySendStageLabel(d.live.sendStage))
}

func (d *viewState) applyTransferActiveSummary(props *desktopkit.TransferCenterProps, agg transferAggregate) {
	props.CountLabel = fmt.Sprintf(d.tr("进行中 %d"), agg.activeCount)
	props.Tone = desktopkit.StatusInfo
	props.Progress = agg.avgProgress

	switch {
	case agg.activeSendCount > 0 && agg.activeRecvCount > 0:
		props.Direction = desktopkit.TransferDirBoth
		props.Tooltip = d.formatTransferTooltip("收发进行中 · %d 项 (%d%%)", "收发进行中 · %d 项", agg.activeCount, agg.avgProgress)
	case agg.activeRecvCount > 0:
		props.Direction = desktopkit.TransferDirReceive
		props.Tooltip = d.formatTransferTooltip("正在接收 · %d 项 (%d%%)", "正在接收 · %d 项", agg.activeRecvCount, agg.avgProgress)
	default:
		props.Direction = desktopkit.TransferDirSend
		props.Tooltip = d.formatTransferTooltip("正在发送 · %d 项 (%d%%)", "正在发送 · %d 项", agg.activeSendCount, agg.avgProgress)
	}

	if agg.activeCount > 1 {
		props.Badge = strconv.Itoa(agg.activeCount)
		props.BadgeTone = desktopkit.StatusInfo
		props.FooterLeft = fmt.Sprintf(d.tr("%d 项正在传输"), agg.activeCount)
		props.CancelAllLabel = d.tr("全部取消")
		props.OnCancelAll = func() {
			d.cancelAllActiveTransfers()
			d.publishView()
		}
	}
}

func (d *viewState) cancelAllActiveTransfers() {
	l := d.live
	if l == nil {
		return
	}
	if l.sendCancel != nil && !l.sendCancelling {
		l.sendCancelling = true
		l.sendCancel()
	}
	for _, op := range l.transferOps {
		if !op.Done() && op.Kind == engineapi.OperationReceive {
			d.discardReceive(string(op.ID))
		}
	}
}

func (d *viewState) formatTransferTooltip(withPct, withoutPct string, count int, pct *float64) string {
	if pct != nil {
		return fmt.Sprintf(d.tr(withPct), count, int(math.Round(*pct)))
	}
	return fmt.Sprintf(d.tr(withoutPct), count)
}

func (d *viewState) sidebarTransferCenter(k desktopkit.Kit, compactStrip bool) {
	open := ui.NewSignal(d.transferPopoverOpen)
	props := ui.NewSignalFunc(desktopkit.TransferCenterProps{}, nil)
	ui.Watch(d.viewRevision().Get, func(_, _ uint64) {
		next := d.transferCenterProps()
		open.Set(d.transferPopoverOpen)
		props.Set(next)
		if next.Visible && d.live != nil && d.live.ctx != nil {
			d.live.scheduleWake(d)
		}
	})
	ui.Watch(open.Get, func(on, _ bool) {
		if d.transferPopoverOpen != on {
			d.transferPopoverOpen = on
			d.publishView()
		}
	})
	k.TransferCenter(desktopkit.TransferCenterProps{Open: open, CompactStrip: compactStrip, Read: props.Get})
}

func (d *viewState) transferCenterProps() desktopkit.TransferCenterProps {
	l := d.live
	if l == nil {
		return desktopkit.TransferCenterProps{}
	}
	autoHideSec := d.reconcileTransferAutoHide(time.Now())
	pendingManual := l.sendCancel != nil
	for _, op := range l.transferOps {
		if op.RequestID == l.sendRequest {
			pendingManual = false
			break
		}
	}
	if len(l.transferOps) == 0 && !pendingManual {
		d.transferPopoverOpen = false
		return desktopkit.TransferCenterProps{}
	}

	agg := d.collectTransferAggregate(pendingManual)
	props := desktopkit.TransferCenterProps{
		Visible:            true,
		TriggerLabel:       d.tr("传输任务"),
		Title:              d.tr("传输动态"),
		ActiveCount:        agg.activeCount,
		TotalCount:         len(agg.items),
		DoneCount:          agg.doneCount,
		FailedCount:        agg.failedCount,
		Tasks:              agg.items,
		ClearFinishedLabel: d.tr("清空"),
		CloseLabel:         d.tr("关闭"),
		SectionActiveLabel: d.tr("进行中"),
		SectionRecentLabel: d.tr("最近"),
		EmptyLabel:         d.tr("最近没有传输动态"),
		OnCancelTask: func(id string) {
			d.cancelTransferByID(id)
			d.publishView()
		},
		OnRetryTask: func(id string) {
			d.retryTransferOp(id)
			d.publishView()
		},
		OnRetryTarget: func(taskID, targetID string) {
			d.retryTransferTarget(taskID, targetID)
			d.publishView()
		},
		OnRemoveTask: func(id string) {
			d.dismissTransferOp(id)
			d.publishView()
		},
		OnClearFinished: func() {
			d.clearFinishedTransfers()
			d.publishView()
		},
	}

	switch {
	case agg.activeCount > 0:
		d.applyTransferActiveSummary(&props, agg)
	case agg.failedCount > 0:
		props.Tone = desktopkit.StatusCritical
		props.Badge = strconv.Itoa(agg.failedCount)
		props.BadgeTone = desktopkit.StatusCritical
		props.Tooltip = fmt.Sprintf(d.tr("%d 项传输未送达，点击查看"), agg.failedCount)
		props.FooterHint = d.tr("未送达的传输仍会保留，可在此移除。")
	default:
		props.Tone = desktopkit.StatusPositive
		if autoHideSec > 0 {
			props.Tooltip = fmt.Sprintf(d.tr("传输已完成（%ds 后自动收起）"), autoHideSec)
		} else {
			props.Tooltip = d.tr("传输已完成")
		}
	}

	return props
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
