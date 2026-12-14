package usecase

import (
	"context"
	"errors"

	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type PairChannelRequest struct {
	BackendID ids.Plugin
	Code      string
}

func (e *Node) channelBackend(id ids.Plugin) *pluginBackend {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	for _, b := range e.syncBackends {
		if pb, ok := b.(*pluginBackend); ok && pb.id == id && pb.spec.ExternalChannels {
			return pb
		}
	}
	return nil
}

func (b *pluginBackend) enabledChannels() []string {
	cs, err := b.e.st.Channels()
	if err != nil {
		return nil
	}
	var out []string
	for _, c := range cs {
		if c.Enabled && ids.Plugin(c.InstanceID) == b.id {
			out = append(out, c.ID)
		}
	}
	return out
}

func (e *Node) PairChannel(ctx context.Context, req PairChannelRequest) (Channel, error) {
	if (rpc.ChannelPair{Code: req.Code}).Validate() != nil {
		return Channel{}, fault.New(fault.InvalidArgument, "channel pairing requires six ASCII digits")
	}
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Channel{}, gerr
	}
	b := e.channelBackend(req.BackendID)
	release()
	if b == nil {
		return Channel{}, fault.New(fault.NotFound, "no such external-channel backend")
	}
	if b.preparing.Load() {
		return Channel{}, fault.New(fault.Unavailable, "the backend is changing versions")
	}
	pairer, ok := b.sb.(plugin.ChannelPairer)
	if !ok {
		return Channel{}, fault.New(fault.Unsupported, "this backend does not support channel pairing")
	}
	generation := e.auditGeneration()
	remote, name, err := pairer.PairChannel(ctx, req.Code)
	if ctx.Err() != nil {
		return Channel{}, fault.Context(ctx.Err())
	}
	if err != nil {
		if re, ok := errors.AsType[*rpc.Error](err); ok {
			switch re.Code {
			case rpc.CodeUnsupported:
				return Channel{}, fault.New(fault.Unsupported, "this backend does not support channel pairing")
			case rpc.CodeInvalidArgument:
				return Channel{}, fault.New(fault.InvalidArgument, "the provider rejected channel pairing")
			case rpc.CodeConflict:
				return Channel{}, fault.New(fault.Conflict, "the backend already has a pairing or pairing is in progress")
			case rpc.CodeInvalidState:
				return Channel{}, fault.New(fault.InvalidState, "the backend has no pairing to resume")
			}
		}
		return Channel{}, fault.New(fault.Unavailable, "channel pairing could not complete")
	}
	e.plugins.Changes.Lock()
	defer e.plugins.Changes.Unlock()
	if b.preparing.Load() {
		return Channel{}, fault.New(fault.Unavailable, "the backend changed during pairing")
	}
	release, gerr = e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Channel{}, gerr
	}
	defer release()
	ch, ferr := e.dev.AddChannel(AddChannelRequest{BackendID: req.BackendID, RemoteContext: remote, ReportedName: name}, generation, false)
	if ferr != nil {
		return Channel{}, ferr
	}
	return ch, nil
}

func (b *pluginBackend) ResolveChannel(ctx context.Context, remote []byte) (string, error) {
	if b.preparing.Load() {
		return "", nil
	}
	release, err := b.e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return "", err
	}
	defer release()
	b.e.lifetime.Lock()
	enabled := b.e.lifetime.Active() && b.e.settings.Sync.Enabled
	b.e.lifetime.Unlock()
	if !enabled {
		return "", nil
	}
	c, lookupErr := b.e.st.ChannelByContext(string(b.id), remote)
	switch {
	case errors.Is(lookupErr, store.ErrChannelNotFound):
		return "", nil
	case lookupErr != nil:
		return "", devices.ChannelStoreError(lookupErr)
	case !c.Enabled:
		return "", nil
	default:
		return c.ID, nil
	}
}

func (b *pluginBackend) AuthorizeChannel(ctx context.Context, channelID, mime string) (bool, error) {
	if b.preparing.Load() {
		return false, nil
	}
	e := b.e
	release, gateErr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gateErr != nil {
		return false, gateErr
	}
	defer release()
	allowed, err := e.dev.ChannelAllowed(b.id, channelID)
	if err != nil || !allowed {
		return false, err
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	policy := e.policyLocked(b.id)
	return e.lifetime.Active() && e.settings.Sync.Enabled &&
		(mime == "" || allowsAny([]receivePart{{mime: mime}}, policy)), nil
}

func (b *pluginBackend) Receive(ctx context.Context, channelID string, r plugin.Received) error {
	declined := fault.New(fault.Unavailable, "the content was declined")
	if b.preparing.Load() {
		return declined
	}
	if ok, err := b.e.dev.ChannelAllowed(b.id, channelID); err != nil || !ok || len(r.Parts) == 0 || len(r.Parts) > 16 {
		return declined
	}
	req := receiveRequest{sourceApplication: r.SourceApplication, backend: b.id, channel: channelID, source: ids.Device(channelID), origin: channelID, transfer: r.Transfer, view: r.View}
	var snap clip.Snapshot
	for _, p := range r.Parts {
		if p.MIME == "" || len(p.Data) == 0 {
			return declined
		}
		req.total += int64(len(p.Data))
		req.parts = append(req.parts, receivePart{mime: p.MIME, size: int64(len(p.Data))})
		snap.Parts = append(snap.Parts, clip.Part{Format: p.MIME, Data: p.Data})
	}
	adm, ok := b.e.admitReceive(req)
	if !ok {
		return declined
	}
	adm.Done(snap, "", true)
	return nil
}
