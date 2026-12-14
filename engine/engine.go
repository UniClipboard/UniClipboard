// Package engine is unic's public SDK: pairing, trust, sessions and sync
// policy behind typed methods, independent of any UI or system clipboard.
//
// A host (desktop daemon, mobile app) creates one Engine per data directory,
// tells it what the platform can do, and drives it through the methods below.
// The engine never touches the system clipboard or a UI; it does not promise
// to keep running in the background.
//
// The behaviour of every method is specified in docs/contracts/engine-contract.md;
// change that document together with the code.
package engine

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/receive"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/engine/internal/usecase"
)

// Engine is one running node. All methods are safe for concurrent use.
type Engine struct {
	rt     *lifecycle.Lifetime[usecase.Lifecycle, usecase.RuntimeState]
	ev     *events.Stream[usecase.EventKind, usecase.ObjectRef]
	obs    *observability.Service
	cs     *content.Store
	hist   *history.Records
	dev    *devices.Service
	offers *devices.Offers
	deliv  *delivery.Service
	sub    *submission.Service
	clip   *clipboard.Service
	recv   *receive.Service
	node   *usecase.Node
	_      [0]func() // A running Engine is a handle, never a comparable value.
}

// Subscription delivers events after an initial snapshot. Close it when done.
type Subscription struct {
	instanceID InstanceID
	sub        *events.Subscription[usecase.State, usecase.EventKind, usecase.ObjectRef]
}

const (
	OriginalImageUpgradeMessage = delivery.OriginalImageUpgradeMessage
)

// New validates opts, takes the data directory, opens the database and the
// device identity. It does not touch the network: Start does.
func New(ctx context.Context, opts Options) (*Engine, error) {
	n, err := usecase.New(ctx, startOptions(opts))
	if err != nil {
		return nil, publicError(err)
	}
	return &Engine{rt: n.Runtime(), ev: n.Events(), obs: n.Observability(), cs: n.Content(), hist: n.History(), dev: n.Devices(), offers: n.Offers(), deliv: n.Delivery(), sub: n.Submission(), clip: n.Clipboard(), recv: n.Receive(), node: n}, nil
}

func admitVal[T any](ctx context.Context, e *Engine, class lifecycle.AdmissionClass, fn func() (T, error)) (T, error) {
	var zero T
	release, gerr := e.rt.Admit(ctx, class)
	if gerr != nil {
		return zero, publicError(gerr)
	}
	defer release()
	v, err := fn()
	return v, publicError(err)
}

func (e *Engine) admitErr(ctx context.Context, class lifecycle.AdmissionClass, fn func() error) error {
	release, gerr := e.rt.Admit(ctx, class)
	if gerr != nil {
		return publicError(gerr)
	}
	defer release()
	return publicError(fn())
}

// Start brings the engine up. Success means the local services are running,
// not that any other device is reachable.
func (e *Engine) Start(ctx context.Context) error {
	return publicError(e.instance().Start(ctx))
}

// Stop shuts the network down and waits until nothing is running. Once Stop
// has begun it always runs to completion; if ctx ends first the engine stays
// in stopping and a later call can wait again. The database stays open, so
// queries still work. Stop is idempotent.
func (e *Engine) Stop(ctx context.Context) error {
	return publicError(e.instance().Stop(ctx))
}

// Close stops the engine and releases the database, the data directory lock
// and every subscription. Calls made after Close has begun fail with closed.
// Close is idempotent; if ctx ends first, call it again to keep waiting.
// Every completed wait reports the same storage and lock release result.
func (e *Engine) Close(ctx context.Context) error {
	return publicError(e.instance().Close(ctx))
}

// SetRuntimeState tells the engine whether the host lets it use the network.
// Suspended closes all sessions and fails transfers in flight; active listens
// and reconnects again. It does not grant OS permissions and is unrelated to
// the sync.enabled setting, which keeps connections up.
func (e *Engine) SetRuntimeState(ctx context.Context, state RuntimeState) error {
	return publicError(e.instance().SetRuntimeState(ctx, usecase.RuntimeState(state)))
}

// NotifyNetworkChanged tells the engine the host's network changed. It
// triggers a fresh look (resetting backoff for disconnected peers and running
// bounded liveness/warmup probes on live peer sessions): it does not mean the
// network works. A subsequent authenticated session can query for catch-up.
func (e *Engine) NotifyNetworkChanged(ctx context.Context) error {
	return publicError(e.instance().NotifyNetworkChanged(ctx))
}

// RefreshConnections explicitly checks peer sessions (measuring RTT and
// transport path where supported, tearing down half-open links, and resetting
// backoff for disconnected targets). Empty deviceID refreshes all trusted
// devices; a non-empty deviceID targets only that device.
func (e *Engine) RefreshConnections(ctx context.Context, deviceID string) ([]Device, error) {
	result, err := e.instance().RefreshConnections(ctx, deviceID)
	return convertList(result, outDevice), publicError(err)
}

// SubscribeEvents registers for events and returns, atomically with that, the
// state they continue from: Next only returns changes after Snapshot, so
// nothing falls between a query and a subscription. ctx only bounds this call.
func (e *Engine) SubscribeEvents(ctx context.Context) (*Subscription, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, publicError(gerr)
	}
	defer release()
	e.rt.Lock()
	defer e.rt.Unlock()
	sub, err := events.SubscribeWithSnapshot(e.ev, e.node.StateSnapshotLocked, usecase.State.Clone)
	if err != nil {
		return nil, publicError(err)
	}
	return &Subscription{instanceID: InstanceID(sub.Snapshot().InstanceID), sub: sub}, nil
}

// Snapshot is the state this subscription continues from.
func (s *Subscription) Snapshot() State {
	return outState(s.sub.Snapshot())
}

// Next returns the next event. When the consumer fell behind it returns one
// resync_required error and the subscription ends: subscribe again and use the
// new Snapshot. After Close it returns io.EOF. One Next at a time.
func (s *Subscription) Next(ctx context.Context) (Event, error) {
	change, err := s.sub.Next(ctx)
	if err != nil {
		return Event{}, publicError(err)
	}
	return Event{
		InstanceID: s.instanceID,
		Revision:   change.Revision,
		AtMs:       change.AtMs,
		Kind:       EventKind(change.Kind),
		Objects:    convertList(change.Objects, func(v usecase.ObjectRef) ObjectRef { return ObjectRef(v) }),
	}, nil
}

// Close ends the subscription and wakes a waiting Next. It is idempotent.
func (s *Subscription) Close() error {
	return publicError(s.sub.Close())
}

// SubmitContent sends leased content to the devices connected right now.
// Accepting the request only means the engine took it over: the operation
// tells, per device, whether it was sent, failed, or replaced by newer
// content. "Sent" means every byte was written to the connection, nothing
// more. Nothing is queued for devices that are offline, and nothing is
// resent after a reconnect.
func (e *Engine) SubmitContent(ctx context.Context, req SubmitRequest) (OperationID, error) {
	result, err := e.sub.SubmitContent(ctx, inSubmitRequest(req))
	return OperationID(result), publicError(err)
}

// GetState returns a consistent snapshot without secrets (no pairing code, no
// address, no clipboard content).
func (e *Engine) GetState(ctx context.Context) (State, error) {
	result, err := e.instance().GetState(ctx)
	return outState(result), publicError(err)
}

// GetCapabilities returns the declared, supported and effective abilities.
func (e *Engine) GetCapabilities(ctx context.Context) (Capabilities, error) {
	result, err := e.instance().GetCapabilities(ctx)
	return outCapabilities(result), publicError(err)
}

// UpdateHostCapabilities replaces the host's declaration, for example after
// the user grants a permission. It changes no trust and starts no clipboard
// access.
func (e *Engine) UpdateHostCapabilities(ctx context.Context, caps HostCapabilities) error {
	return publicError(e.instance().UpdateHostCapabilities(ctx, inHostCapabilities(caps)))
}

// UpdateSettings replaces the settings as a whole after validating all of
// them; on any error nothing changes. A name change reaches other devices on
// their next connection, a limit change applies to transfers that start
// afterwards.
func (e *Engine) UpdateSettings(ctx context.Context, req UpdateSettingsRequest) (SettingsState, error) {
	result, err := e.instance().UpdateSettings(ctx, inUpdateSettingsRequest(req))
	return outSettingsState(result), publicError(err)
}

// A few lifecycle notifications are safe on a nil handle.
func (e *Engine) instance() *usecase.Node {
	if e == nil {
		return nil
	}
	return e.node
}

// Preserve nil selections. Some calls distinguish an omitted list from
// an explicit empty selection.
func convertList[A, B any](src []A, convert func(A) B) []B {
	if src == nil {
		return nil
	}
	dst := make([]B, len(src))
	for i, v := range src {
		dst[i] = convert(v)
	}
	return dst
}

func values[B, A ~string](src []A) []B {
	return convertList(src, func(v A) B { return B(v) })
}

func convertPtr[A, B any](src *A, convert func(A) B) *B {
	if src == nil {
		return nil
	}
	dst := convert(*src)
	return &dst
}
