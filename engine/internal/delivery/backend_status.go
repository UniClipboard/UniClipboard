package delivery

import (
	"cmp"
	"context"
	"slices"

	"github.com/uniclipboard/unic/engine/api"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/plugin"
)

// ListSyncBackends returns the local runtime availability of assembled sync backends.
func (s *Service) ListSyncBackends(ctx context.Context) ([]api.SyncBackendInfo, error) {
	release, err := s.rt.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return nil, err
	}
	defer release()
	s.rt.Lock()
	life, mode := s.rt.Phase(), s.rt.Mode()
	defer s.rt.Unlock()
	backends := s.BackendsLocked()
	var index map[api.PluginID]plugin.Plugin
	if s.plugins != nil {
		index = s.plugins.Index
	}
	out := make([]api.SyncBackendInfo, 0, len(backends))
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
		out = append(out, api.SyncBackendInfo{
			ID:               backend.ID(),
			ImplementationID: spec.ID,
			TransportKind:    backend.Kind(),
			Pairing:          pairing && !spec.ExternalChannels && spec.TransportKind == plugin.TransportPeerSessions,
			ExternalChannels: spec.ExternalChannels,
			State:            state,
		})
	}
	slices.SortFunc(out, func(a, b api.SyncBackendInfo) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}
