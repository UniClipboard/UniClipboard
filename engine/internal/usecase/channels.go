package usecase

import (
	"context"
	"errors"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// External channels (decision 0009): peers of a backend that cannot prove a
// unic identity. A channel has no key and no fingerprint; it is authorized
// only by being enabled, and removing it is local unless the backend can
// also leave the remote group.

// Channel is one external channel. It carries no address, credential or
// remote context.
type Channel struct {
	ID           string                  `json:"id"`
	BackendID    ids.Plugin              `json:"backend_id"`
	TargetKind   delivery.SyncTargetKind `json:"target_kind"`
	Name         string                  `json:"name,omitempty"`          // set by the user
	ReportedName string                  `json:"reported_name,omitempty"` // what the backend calls it; untrusted text
	Enabled      bool                    `json:"enabled"`
	AutoApply    bool                    `json:"auto_apply"` // received content is written to the clipboard
	// RemoteRevocation says removing the channel also leaves the remote group.
	// When false, removal is local only and the UI must say so.
	RemoteRevocation bool   `json:"remote_revocation"`
	Revision         int64  `json:"revision"`
	UpdatedMs        int64  `json:"updated_ms"`
	LastActiveMs     int64  `json:"last_active_ms,omitempty"`
	LastError        string `json:"last_error,omitempty"` // a stable class, never raw backend text
}

// DisplayName is the user's name for the channel, else what the backend reports.
func (c Channel) DisplayName() string {
	if c.Name != "" {
		return c.Name
	}
	return c.ReportedName
}

// Peer kinds of the mixed peer list.
const (
	PeerDevice  = "device"
	PeerChannel = "channel"
)

// Peer is one entry of the list users see: a device or an external channel.
type Peer struct {
	Kind    string   `json:"kind"`
	Device  *Device  `json:"device,omitempty"`
	Channel *Channel `json:"channel,omitempty"`
}

// AddChannelRequest enables a channel after the user paired with the remote
// service natively. RemoteContext identifies the group/account (a secret);
// adding the same context twice returns the existing channel.
type AddChannelRequest struct {
	BackendID     ids.Plugin
	RemoteContext []byte
	ReportedName  string
}

type RenameChannelRequest struct {
	ID               string
	ExpectedRevision int64
	Name             string
}

type SetChannelEnabledRequest struct {
	ID               string
	ExpectedRevision int64
	Enabled          bool
}

type SetChannelAutoApplyRequest struct {
	ID               string
	ExpectedRevision int64
	AutoApply        bool
}

type RemoveChannelRequest struct {
	ID               string
	ExpectedRevision int64
}

func channelStoreErr(err error) *fault.Error {
	switch {
	case errors.Is(err, store.ErrChannelNotFound):
		return fault.New(fault.NotFound, "no such channel")
	case errors.Is(err, store.ErrChannelConflict):
		return fault.New(fault.Conflict, "the channel changed; reload it")
	}
	return fault.Retryable(fault.New(fault.Unavailable, "the channel database failed"))
}

// channelBackend finds an installed external-channel backend.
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

func (e *Node) toChannel(c store.Channel) Channel {
	out := Channel{ID: c.ID, BackendID: ids.Plugin(c.InstanceID), TargetKind: delivery.TargetGroup, Name: c.Name, ReportedName: c.ReportedName,
		Enabled: c.Enabled, AutoApply: c.AutoApply, Revision: c.Revision, UpdatedMs: c.UpdatedMs, LastActiveMs: c.LastActiveMs, LastError: c.LastError}
	if b := e.channelBackend(ids.Plugin(c.InstanceID)); b != nil {
		out.RemoteRevocation = b.spec.RemoteRevocation
	}
	return out
}

func (e *Node) channelChanged(id string) {
	e.lifetime.Lock()
	e.commitObjsLocked([]ObjectRef{{Type: "channel", ID: id}}, EventDevices)
	e.lifetime.Unlock()
}

// enabledChannels are the IDs of the enabled channels of this backend.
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

// PairChannelRequest chooses a provider instance and its six-digit code.
// An empty code explicitly resumes the instance's existing provider pairing.
type PairChannelRequest struct {
	BackendID ids.Plugin
	Code      string
}

// PairChannel pairs through the selected provider and records its private group
// context. Retrying an existing group preserves the user's channel settings.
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
		var re *rpc.Error
		if errors.As(err, &re) {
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
	e.plugins.changes.Lock()
	defer e.plugins.changes.Unlock()
	if b.preparing.Load() {
		return Channel{}, fault.New(fault.Unavailable, "the backend changed during pairing")
	}
	return e.addChannel(ctx, AddChannelRequest{BackendID: req.BackendID, RemoteContext: remote, ReportedName: name}, generation, false)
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
		return "", channelStoreErr(lookupErr)
	case !c.Enabled:
		return "", nil
	default:
		return c.ID, nil
	}
}

func (e *Node) AddChannel(ctx context.Context, req AddChannelRequest) (Channel, error) {
	return e.addChannel(ctx, req, e.auditGeneration(), false)
}

// EnsureDefaultChannel registers a manifest default unless explicitly removed.
// A previously disabled channel is left unchanged.
func (e *Node) EnsureDefaultChannel(ctx context.Context, req AddChannelRequest) error {
	_, err := e.addChannel(ctx, req, e.auditGeneration(), true)
	return err
}

func (e *Node) addChannel(ctx context.Context, req AddChannelRequest, generation int64, automatic bool) (Channel, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Channel{}, gerr
	}
	defer release()
	if e.channelBackend(req.BackendID) == nil {
		return Channel{}, fault.New(fault.NotFound, "no such external-channel backend")
	}
	if len(req.RemoteContext) == 0 || len(req.RemoteContext) > 256 || !validDeviceName(req.ReportedName) {
		return Channel{}, fault.New(fault.InvalidArgument, "invalid remote context or name")
	}
	id := e.instance.Next()
	add := e.st.AddChannel
	if automatic {
		add = e.st.EnsureChannel
	}
	c, err := add(id, string(req.BackendID), req.RemoteContext, req.ReportedName)
	if err != nil {
		return Channel{}, channelStoreErr(err)
	}
	if c.ID == "" {
		return Channel{}, nil
	}
	if c.ID == id {
		e.auditChannelChange(generation, audit.StepChannelAdded, c.ID, c.InstanceID)
	}
	e.channelChanged(c.ID)
	return e.toChannel(c), nil
}

func (e *Node) ListChannels(ctx context.Context) ([]Channel, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	return e.channelList()
}

func (e *Node) channelList() ([]Channel, *fault.Error) {
	cs, err := e.st.Channels()
	if err != nil {
		return nil, channelStoreErr(err)
	}
	out := make([]Channel, len(cs))
	for i, c := range cs {
		out[i] = e.toChannel(c)
	}
	return out, nil
}

func (e *Node) GetChannel(ctx context.Context, id string) (Channel, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return Channel{}, gerr
	}
	defer release()
	c, err := e.st.Channel(id)
	if err != nil {
		return Channel{}, channelStoreErr(err)
	}
	return e.toChannel(c), nil
}

// ListPeers is the mixed list users see: devices first, then channels, each
// oldest first. Callers that need the difference read Kind.
func (e *Node) ListPeers(ctx context.Context) ([]Peer, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	ds, derr := e.deviceList()
	if derr != nil {
		return nil, derr
	}
	cs, cerr := e.channelList()
	if cerr != nil {
		return nil, cerr
	}
	out := make([]Peer, 0, len(ds)+len(cs))
	for i := range ds {
		out = append(out, Peer{Kind: PeerDevice, Device: &ds[i]})
	}
	for i := range cs {
		out = append(out, Peer{Kind: PeerChannel, Channel: &cs[i]})
	}
	return out, nil
}

func (e *Node) channelOp(ctx context.Context, id string, rev int64, step audit.StepType, do func() (store.Channel, error)) (Channel, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Channel{}, gerr
	}
	defer release()
	if id == "" || rev == 0 {
		return Channel{}, fault.New(fault.InvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	generation := e.auditGeneration()
	e.lifetime.Lock()
	c, err := do()
	e.lifetime.Unlock()
	if err != nil {
		return Channel{}, channelStoreErr(err)
	}
	e.auditChannelChange(generation, step, c.ID, c.InstanceID)
	e.channelChanged(c.ID)
	return e.toChannel(c), nil
}

func (e *Node) RenameChannel(ctx context.Context, req RenameChannelRequest) (Channel, error) {
	if !validDeviceName(req.Name) {
		return Channel{}, fault.New(fault.InvalidArgument, "name: at most 64 characters, one line")
	}
	return e.channelOp(ctx, req.ID, req.ExpectedRevision, audit.StepChannelUpdated, func() (store.Channel, error) {
		return e.st.SetChannelName(req.ID, req.ExpectedRevision, req.Name)
	})
}

// SetChannelEnabled pauses or resumes the channel. Once it returns, the
// channel is no longer offered to the backend.
func (e *Node) SetChannelEnabled(ctx context.Context, req SetChannelEnabledRequest) (Channel, error) {
	step := audit.StepChannelDisabled
	if req.Enabled {
		step = audit.StepChannelEnabled
	}
	return e.channelOp(ctx, req.ID, req.ExpectedRevision, step, func() (store.Channel, error) {
		return e.st.SetChannelEnabled(req.ID, req.ExpectedRevision, req.Enabled)
	})
}

func (e *Node) SetChannelAutoApply(ctx context.Context, req SetChannelAutoApplyRequest) (Channel, error) {
	step := audit.StepChannelAutoApplyOff
	if req.AutoApply {
		step = audit.StepChannelAutoApplyOn
	}
	return e.channelOp(ctx, req.ID, req.ExpectedRevision, step, func() (store.Channel, error) {
		return e.st.SetChannelAutoApply(req.ID, req.ExpectedRevision, req.AutoApply)
	})
}

// RemoveChannel removes the channel. The channel is disabled first, so nothing
// more is sent. If the backend can leave the remote group it does so before
// the record is deleted; a failure keeps the record, so a later retry still
// can. Without remote revocation, removal is local only.
func (e *Node) RemoveChannel(ctx context.Context, req RemoveChannelRequest) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	if req.ID == "" || req.ExpectedRevision == 0 {
		return fault.New(fault.InvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	c, err := e.st.Channel(req.ID)
	if err != nil {
		return channelStoreErr(err)
	}
	if c.Revision != req.ExpectedRevision {
		return channelStoreErr(store.ErrChannelConflict)
	}
	generation := e.auditGeneration()
	if b := e.channelBackend(ids.Plugin(c.InstanceID)); b != nil && b.spec.RemoteRevocation {
		var rerr error
		c, rerr = e.leaveRemoteChannel(ctx, generation, b, c)
		if rerr != nil {
			return rerr
		}
	}
	e.lifetime.Lock()
	err = e.st.RemoveChannel(c.ID, c.Revision)
	e.lifetime.Unlock()
	if err != nil {
		return channelStoreErr(err)
	}
	e.auditChannelChange(generation, audit.StepChannelRemoved, c.ID, c.InstanceID)
	e.channelChanged(c.ID)
	return nil
}

func (e *Node) leaveRemoteChannel(ctx context.Context, generation int64, b *pluginBackend, c store.Channel) (store.Channel, error) {
	if c.Enabled {
		e.lifetime.Lock()
		nc, err := e.st.SetChannelEnabled(c.ID, c.Revision, false) // stop sending before leaving
		e.lifetime.Unlock()
		if err != nil {
			return c, channelStoreErr(err)
		}
		c = nc
		e.auditChannelChange(generation, audit.StepChannelDisabled, c.ID, c.InstanceID)
		e.channelChanged(c.ID)
	}
	if lv, ok := b.sb.(plugin.ChannelLeaver); ok {
		if lerr := lv.LeaveChannel(ctx, c.ID); lerr != nil {
			_ = e.st.ReportChannel(c.ID, c.LastActiveMs, "remove_failed")
			e.channelChanged(c.ID)
			return c, fault.Retryable(fault.New(fault.Unavailable, "the backend could not leave the remote group"))
		}
	}
	return c, nil
}

// channelAllowed reports whether the channel may deliver content now: it
// exists, belongs to the backend and is enabled.
func (e *Node) channelAllowed(backend ids.Plugin, id string) (bool, error) {
	c, err := e.st.Channel(id)
	if errors.Is(err, store.ErrChannelNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return c.Enabled && ids.Plugin(c.InstanceID) == backend, nil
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
	allowed, err := e.channelAllowed(b.id, channelID)
	if err != nil || !allowed {
		return false, err
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	policy := e.policyLocked(b.id)
	return e.lifetime.Active() && e.settings.Sync.Enabled &&
		(mime == "" || allowsAny([]receivePart{{mime: mime}}, policy)), nil
}

// Receive implements plugin.Receiver for an external-channel backend. The
// content goes through the same admission, received pipeline, history and
// dedup as content from a device, tagged with the channel instead.
func (b *pluginBackend) Receive(ctx context.Context, channelID string, r plugin.Received) error {
	declined := fault.New(fault.Unavailable, "the content was declined")
	if b.preparing.Load() {
		return declined
	}
	if ok, err := b.e.channelAllowed(b.id, channelID); err != nil || !ok || len(r.Parts) == 0 || len(r.Parts) > 16 {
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
