package delivery

import (
	"context"
	"errors"
	"sync"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type peerDialerAdapter struct {
	pp   *PeerBackend
	pair plugin.PeerPairing
}

func (a peerDialerAdapter) ID() api.PluginID         { return a.pp.ID() }
func (a peerDialerAdapter) ImplementationID() string { return a.pp.ImplementationID() }

// LANPairingAddress returns a local-only exporter. Do not call it before consent.
func (a peerDialerAdapter) LANPairingAddress() func() string {
	if p, ok := a.pair.(interface{ OfflinePairingAddress() string }); ok {
		return p.OfflinePairingAddress
	}
	return nil
}

func (a peerDialerAdapter) PairingAddress(ctx context.Context, purpose string) (string, error) {
	return a.pair.PairingAddress(ctx, purpose)
}

func (a peerDialerAdapter) Dial(ctx context.Context, addr, expect string, tok []byte) (string, bool, error) {
	aid, err := a.pp.NewAttempt(addr, expect, tok)
	if err != nil {
		return "", false, fault.Retryable(fault.New(api.CodeUnavailable, "too many pairing attempts at once"))
	}
	defer a.pp.EndAttempt(aid)
	res, err := a.pair.Connect(ctx, rpc.Connect{AttemptID: aid, Address: addr, ExpectedPeerID: expect})
	if err != nil {
		if re, ok := errors.AsType[*rpc.Error](err); ok {
			switch re.Code {
			case "identity_mismatch", "bad_proof":
				return "", false, peerbackend.ErrIdentity
			case "protocol_mismatch":
				return "", false, peerbackend.ErrProtocol
			case rpc.CodeInvalidArgument:
				return "", false, peerbackend.ErrBadAddress
			}
		}
		return "", false, err
	}
	return res.PeerID, res.AwaitingRemoteApproval, nil
}

type channelPairerAdapter struct {
	pb *PluginBackend
}

func (a channelPairerAdapter) Preparing() bool { return a.pb.Preparing() }

func (a channelPairerAdapter) SupportsPairing() bool {
	_, ok := a.pb.SyncBackend().(plugin.ChannelPairer)
	return ok
}

func (a channelPairerAdapter) PairChannel(ctx context.Context, code string) ([]byte, string, error) {
	pairer := a.pb.SyncBackend().(plugin.ChannelPairer)
	return pairer.PairChannel(ctx, code)
}

// PairingDialer finds a running peer-session backend that supports pairing.
func (s *Service) PairingDialer(backend api.PluginID) devices.PeerDialer {
	for _, pp := range s.PeerProcs() {
		if pp.ID() == backend {
			if pair, ok := pp.PeerPlugin().(plugin.PeerPairing); ok {
				return peerDialerAdapter{pp: pp, pair: pair}
			}
		}
	}
	return nil
}

// ChannelPairer returns the channel pairing adapter for an external-channel backend.
func (s *Service) ChannelPairer(backend api.PluginID) devices.ChannelPairer {
	pb := s.ChannelBackend(backend)
	if pb == nil {
		return nil
	}
	return channelPairerAdapter{pb: pb}
}

// ProbeAllPeers runs bounded liveness/warmup probes across all peer-session backends.
// Returns true if any backend does not support ProbePeers and needs a network generation bump.
func (s *Service) ProbeAllPeers(ctx context.Context, targetIDs []string) bool {
	var mu sync.Mutex
	needNetGen := false
	var wg sync.WaitGroup
	for _, pb := range s.PeerProcs() {
		wg.Go(func() {
			_, supported, _ := pb.ProbePeers(ctx, targetIDs)
			if !supported {
				mu.Lock()
				needNetGen = true
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return needNetGen
}

// AuthenticateIntroduce validates the peer session and trust revision for a peer
// introduction RPC before delegating persistence to Devices.
func AuthenticateIntroduce(b *PeerBackend, r rpc.Introduce, record func(peer string, backendID api.PluginID, candidates []rpc.Candidate) error) error {
	sess, err := b.Authenticated(r.ConnectionID, r.SessionToken)
	if err != nil {
		return err
	}
	if !sess.Active() {
		return rpc.NewError(rpc.CodeInvalidState)
	}
	peer, want := sess.Peer, sess.Trust
	if rev, ok := b.TrustRevision(peer); !ok || rev != want {
		return rpc.NewError(rpc.CodePermission)
	}
	return record(peer, b.ID(), r.Candidates)
}

// BackendIDsLocked returns the IDs of all currently registered sync backends.
func (s *Service) BackendIDsLocked() []api.PluginID {
	backends := s.BackendsLocked()
	out := make([]api.PluginID, len(backends))
	for i, b := range backends {
		out[i] = b.ID()
	}
	return out
}

// HasBackendLocked reports whether a backend with id is currently registered.
func (s *Service) HasBackendLocked(id api.PluginID) bool {
	for _, b := range s.BackendsLocked() {
		if b.ID() == id {
			return true
		}
	}
	return false
}

// PluginBackendHost constructs the BackendHost adapter connecting Plugins'
// Manager to Delivery and Policy without introducing a package cycle.
func (s *Service) PluginBackendHost(
	extra []Backend,
	dev *devices.Service,
	onChannelReceive ChannelReceiveFunc,
	onMembershipLocked func(hasBackend bool),
	onReplacementLocked func(),
) plugins.BackendHost[Backend, api.BackendSyncPolicy] {
	return plugins.BackendHost[Backend, api.BackendSyncPolicy]{
		ExtraBackends:      extra,
		HasBackendLocked:   s.HasBackendLocked,
		BackendCountLocked: func() int { return len(s.BackendsLocked()) },
		SetBackendsLocked:  s.SetBackendsLocked,
		RegisterPeerBackend: func(b Backend) {
			if peer, ok := b.(*PeerBackend); ok {
				s.AddPeerProc(peer)
			}
		},
		PrepareClose: func(b Backend) {
			if pb, ok := b.(*PluginBackend); ok {
				pb.SetPreparing(true)
			}
		},
		SetPreparing: func(b Backend, preparing bool) {
			if pb, ok := b.(*PluginBackend); ok {
				pb.SetPreparing(preparing)
			}
		},
		ImageFilesAsImages: func(b Backend) bool {
			pb, ok := b.(imageChannels)
			return ok && pb.ImageFilesAsImages()
		},
		IsZero: func(b Backend) bool { return b == nil },
		StartPeerBackend: func(ctx context.Context, id api.PluginID, spec plugin.Spec, builtin bool, p plugin.Plugin, peer plugin.PeerBackend) (Backend, *fault.Error) {
			pp := s.ConnectPeerPlugin(id, spec.ID, builtin, p, peer)
			if err := peer.Bind(ctx, pp.BindMsg()); err != nil {
				return nil, plugins.InvalidPlugin(spec.ID, "Bind failed")
			}
			if err := pp.Push(ctx); err != nil {
				return nil, plugins.InvalidPlugin(spec.ID, "the initial state was refused")
			}
			return pp, nil
		},
		StartChannelBackend: func(id api.PluginID, spec plugin.Spec, p plugin.Plugin, imageFilesAsImages, live bool) Backend {
			pb := NewPluginBackend(PluginBackendDeps{
				Runtime:   s.rt,
				Store:     s.st,
				Devices:   dev,
				Obs:       s.obs,
				Settings:  func() policy.Settings { return s.pol.Settings },
				OnReceive: onChannelReceive,
			}, id, api.TransportKind(spec.TransportKind), p.(plugin.SyncBackend), spec, imageFilesAsImages)
			pb.SetPreparing(live)
			if ra, ok := p.(plugin.ReceiverAware); ok && spec.ExternalChannels {
				ra.SetReceiver(pb)
			}
			return pb
		},
		SetBackendPolicyLocked: func(id api.PluginID, p api.BackendSyncPolicy) {
			s.pol.Settings.BackendPolicies[id] = p
		},
		DeleteBackendPolicyLocked: func(id api.PluginID) {
			delete(s.pol.Settings.BackendPolicies, id)
		},
		OnMembershipChangedLocked:    onMembershipLocked,
		OnReplacementPublishedLocked: onReplacementLocked,
	}
}
