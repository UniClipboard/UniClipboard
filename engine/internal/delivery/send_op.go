package delivery

import (
	"context"
	"slices"

	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

// BackendTailcat is the ID of the built-in peer-to-peer backend.
const BackendTailcat ids.Plugin = "builtin.tailcat"

type TransportKind string

const (
	TransportPeerSessions TransportKind = "peer_sessions"
	TransportObjectStore  TransportKind = "object_store"
)

type CatchupSend struct {
	ID         string
	Connection string
}

// BackendView is what one backend is asked to send: the final content
// filtered by that backend's policy.
type BackendView struct {
	WorkContext      context.Context
	TraceCtx         context.Context
	Set              SendSet
	ID               string
	TsMs             int64
	SendSeq          uint64
	ReconnectCatchup CatchupSend
	Devices          []ids.Device
	ExcludeDevice    ids.Device
	Manual           bool
	BackendPolicy    policy.BackendSyncPolicy
	Filtered         *bool
}

func (v BackendView) AllowsDevice(peerID string) bool {
	id := ids.Device(peerID)
	if v.ExcludeDevice != "" && id == v.ExcludeDevice {
		return false
	}
	return len(v.Devices) == 0 || slices.Contains(v.Devices, id)
}

func (v BackendView) SendIntent() string {
	if v.Manual {
		return wire.SendIntentExplicit
	}
	return wire.SendIntentAutomatic
}

// FilterBinding narrows the immutable submission for one automatic target.
func (v *BackendView) FilterBinding(id ids.Plugin, p store.BindingPolicy, files bool) bool {
	effective := v.BackendPolicy.ForBinding(policy.Send, p)
	if effective == v.BackendPolicy {
		return true
	}
	if !files || effective.Files {
		v.Set = BuildBackendSendSet(v.Set.Content, effective, id == BackendTailcat)
		if len(v.Set.Parts) > 0 {
			return true
		}
	}
	if v.Filtered != nil {
		*v.Filtered = true
	}
	return false
}

// SendOp is Delivery's typed operation record for an outbound dispatch.
type SendOp struct {
	Send        *Task
	Unpublished bool
	Op          operations.Operation
}

func (s *SendOp) Retention() (ids.Request, int64, bool) {
	return s.Op.RequestID, s.Op.UpdatedAtMs, !s.Unpublished && s.Op.Done()
}

func (s *SendOp) Published() bool { return !s.Unpublished }

func (s *SendOp) Snapshot() operations.Operation {
	out := s.Op.Clone()
	if s.Send != nil {
		out.Targets = s.Send.Targets()
	}
	return out
}

// RecordSync projects either an active operation or its frozen terminal targets.
// Take the live snapshot inside History's writer. A terminal projection that
// wins the writer first must never be overwritten by a pending snapshot.
func (s *Service) RecordSync(id ids.History, active ids.Operation, results []BackendSubmissionResult, targets []TargetStatus) {
	if active == "" && targets == nil && !slices.ContainsFunc(results, func(r BackendSubmissionResult) bool { return r.Disposition == BackendFailed }) {
		return
	}
	updated := s.hist.WriteSyncSummary(string(id), func(item store.HistoryItem, nowMs int64) (string, map[string]store.BackendSync, []store.TargetSync) {
		if active != "" {
			s.rt.Lock()
			o := s.LookupSendLocked(active)
			if o == nil || o.Send == nil {
				s.rt.Unlock()
				return "", nil, nil
			}
			targets = o.Send.Targets()
			s.rt.Unlock()
		}
		updates := SyncTargetUpdates(targets, nowMs)
		state, backends := SummaryForHistory(item, results, updates)
		return string(state), backends, updates
	})
	if updated {
		s.historyChanged(string(id))
	}
}
