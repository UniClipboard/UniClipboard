package delivery

import (
	"context"
	"slices"

	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/plugin"
)

// SyncBackendInfo describes a local runtime without secret transport addresses.
// State reports process/lifecycle availability, not remote connectivity.
type SyncBackendInfo struct {
	ID               ids.Plugin    `json:"id"`
	ImplementationID string        `json:"implementation_id"`
	TransportKind    TransportKind `json:"transport_kind"`
	Pairing          bool          `json:"pairing"`
	ExternalChannels bool          `json:"external_channels"`
	State            string        `json:"state"`
}

// ListSyncBackends returns the local runtime availability of assembled sync backends.
func (s *Service) ListSyncBackends(ctx context.Context) ([]SyncBackendInfo, error) {
	release, err := s.rt.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return nil, err
	}
	defer release()
	s.rt.Lock()
	life, mode := s.rt.Phase(), s.rt.Mode()
	defer s.rt.Unlock()
	backends := s.BackendsLocked()
	var index map[ids.Plugin]plugin.Plugin
	if s.plugins != nil {
		index = s.plugins.Index
	}
	out := make([]SyncBackendInfo, 0, len(backends))
	for _, backend := range backends {
		p := index[backend.ID()]
		if p == nil {
			continue
		}
		spec := p.Spec()
		state := "running"
		if status, ok := p.(interface{ RuntimeStatus() string }); ok {
			state = status.RuntimeStatus()
		}
		if life != lifecycle.LifecycleRunning {
			state = "stopped"
		} else if mode == lifecycle.RuntimeSuspended {
			state = "suspended"
		}
		_, pairing := p.(plugin.PeerPairing)
		out = append(out, SyncBackendInfo{
			ID:               backend.ID(),
			ImplementationID: spec.ID,
			TransportKind:    backend.Kind(),
			Pairing:          pairing && !spec.ExternalChannels && spec.TransportKind == plugin.TransportPeerSessions,
			ExternalChannels: spec.ExternalChannels,
			State:            state,
		})
	}
	slices.SortFunc(out, func(a, b SyncBackendInfo) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out, nil
}
