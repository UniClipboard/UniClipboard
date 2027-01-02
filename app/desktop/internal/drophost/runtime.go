package drophost

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/delivery"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/drop"
	"github.com/uniclipboard/unic/engine"
	eng "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// One implementation is selected at window creation. The send method reports progress
// synchronously and returns the final result after the last progress event.
type dropRuntime interface {
	devices(context.Context) ([]model.Device, error)
	send(ctx context.Context, id string, snap clip.Snapshot, history string, progress func(model.Feedback)) model.Feedback
}

type serviceRuntime struct{ client *api.Client }

func connection(bindings []eng.DeviceBinding) string {
	var online, relay string
	var authorized, enabled bool
	for _, b := range bindings {
		if b.State != eng.BindingAuthorized {
			continue
		}
		authorized = true
		if !b.SyncEnabled {
			continue
		}
		enabled = true
		if b.RelayRouteReady {
			relay = "离线可中转"
		}
		if b.Connection != eng.Connected {
			continue
		}
		if b.InstanceID == eng.LANInstance {
			return "局域网直连"
		}
		switch b.ConnectionPath {
		case "direct":
			online = "P2P 直连"
		case "derp":
			if online != "P2P 直连" {
				online = "P2P 中继"
			}
		case "peer_relay":
			if online == "" || online == "已连接" {
				online = "节点中继"
			}
		default:
			if online == "" {
				online = "已连接"
			}
		}
	}
	if online != "" {
		return online
	}
	if relay != "" {
		return relay
	}
	if authorized && !enabled {
		return "同步已暂停"
	}
	return "离线"
}

func (s serviceRuntime) devices(call context.Context) ([]model.Device, error) {
	status, err := s.client.Status(call)
	// Rank the opening snapshot once. LastSeen is the latest binding activity.
	slices.SortStableFunc(status.Peers, func(a, b api.PeerStatus) int {
		if a.Connected != b.Connected {
			if a.Connected {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.LastSeen, a.LastSeen)
	})
	var peers []model.Device
	for _, p := range status.Peers {
		if p.ID == "" || p.ID == status.ID || p.ID == "local" || p.ID == "all" || (p.Kind != "" && p.Kind != "device") {
			continue
		}
		name := p.Name
		if name == "" {
			name = "Unic"
		}
		kind := eng.DeviceKindUnknown
		if p.DeviceInfo != nil {
			kind = p.DeviceInfo.Kind
		}
		peers = append(peers, model.Device{ID: p.ID, Name: name, Link: connection(p.Bindings), Fingerprint: p.Fingerprint, Kind: kind})
	}

	return peers, err
}

func (s serviceRuntime) send(ctx context.Context, id string, snap clip.Snapshot, history string, progress func(model.Feedback)) model.Feedback {
	out, err := delivery.SubmitDrop(ctx, s.client, id, snap, history)
	f := model.Feedback{ID: id, Message: "送达未确认"}
	switch {
	case out.Error != nil:
		f.Message = problem(out.Error.Code)
	case errors.Is(err, delivery.ErrDropUnavailable):
		f.Message = "设备不可用，请检查同步设置"
	case err != nil:
		if reject, ok := errors.AsType[*api.Error](err); ok {
			f.Message = problem(eng.Code(reject.Reason))
		}
	case out.SyncError != nil:
		f.Message = problem(out.SyncError.Code)
	case out.SyncDisposition == eng.SyncDisabled:
		f.Message = "同步已暂停"
	case out.OperationID != "" && out.RequestID != "":
		f = s.observe(ctx, id, out, progress)
	default:
		f.Message = "无法发送"
	}

	return f
}

func (s serviceRuntime) observe(ctx context.Context, id string, out engine.SubmissionResult, progress func(model.Feedback)) model.Feedback {
	unknown := model.Feedback{ID: id, Message: "送达未确认"}
	for ctx.Err() == nil {
		op, err := s.client.Operation(ctx, string(out.OperationID))
		if err != nil || op.ID != out.OperationID || op.RequestID != out.RequestID {
			return unknown
		}
		f := receipt(id, op, string(out.HistoryID))
		if op.Done() {
			return f
		}
		progress(f)
		select {
		case <-ctx.Done():
			return unknown
		case <-time.After(150 * time.Millisecond):
		}
	}
	return unknown
}

func matchesDevice(t engine.TargetStatus, id string) bool {
	if t.TargetKind != "" && t.TargetKind != eng.TargetDevice {
		return false
	}
	if t.PeerID != "" && string(t.PeerID) != id {
		return false
	}
	if t.TargetID != "" && t.TargetID != id {
		return false
	}
	return t.PeerID != "" || t.TargetID != ""
}

func receipt(id string, op engine.Operation, history string) model.Feedback {
	f := model.Feedback{ID: id, Message: "送达未确认"}
	for _, t := range op.Targets {
		if !matchesDevice(t, id) {
			continue
		}
		switch t.TransportRoute {
		case eng.RouteLANDirect:
			f.RouteLabel = "局域网直连"
		case eng.RouteP2P:
			f.RouteLabel = "P2P"
		case eng.RouteHybrid:
			f.RouteLabel = "P2P + 中转"
		case eng.RouteRelay:
			f.RouteLabel = "中转"
			if t.BackendID == eng.LANInstance {
				f.RouteLabel = "已切换到中转"
			}
		}
		if t.Progress != nil && t.Progress.TotalBytes > 0 {
			f.Total = t.Progress.TotalBytes
			f.Sent = min(max(0, t.Progress.BytesSent), f.Total)
		}
		if !op.Done() {
			f.Message = "正在发送"
			if f.Total > 0 && f.Total == f.Sent {
				f.Message = "等待确认"
			}
			return f
		}
		switch t.ReceiptStage {
		case eng.ReceiptStageRemoteReceived:
			f.Message = "已送达"
			f.Receipt = t.ReceiptStage
		case eng.ReceiptStageRelayStored:
			f.Message = "中转待取"
			f.Receipt = t.ReceiptStage
		case eng.ReceiptStageRemoteDiscarded:
			f.Message = "对方未接收"
			if t.Error != nil && t.Error.Code == eng.CodeLimitExceeded {
				f.Message = problem(t.Error.Code)
			}
		case eng.ReceiptStageLocalWritten: // Body written, receipt unknown. Never retry automatically.
		default:
			if t.State == eng.TargetFailed && t.Error != nil {
				f.Message = problem(t.Error.Code)
				if t.Error.Code == eng.CodeLANUnreachable {
					f.Retry = history
				}
			}
		}
		return f
	}
	return f
}

func problem(code eng.Code) string {
	switch code {
	case eng.CodeLimitExceeded:
		return "超过传输上限，请尝试局域网直连"
	case eng.CodeResourceExhausted:
		return "可用空间或额度不足"
	case eng.CodePermissionDenied:
		return "没有发送权限"
	case eng.CodeLANUnreachable:
		return "局域网连接不可用"
	case eng.CodeSyncDisabled:
		return "同步已暂停"
	default:
		return "无法发送"
	}
}
