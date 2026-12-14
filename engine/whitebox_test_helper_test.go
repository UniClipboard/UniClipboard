package engine

import (
	"encoding/base64"
	"errors"
	"slices"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/receive"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/store"
)

// White-box test aliases and helpers pointing directly to the domain owners.
type (
	syncBackend     = delivery.Backend
	backendView     = delivery.BackendView
	peerProcBackend = delivery.PeerBackend
	receiveRequest  = receive.ReceiveRequest
	receivePart     = receive.ReceivePart
	receipt         = receive.Receipt
	pipelineOrigin  = plugins.PipelineOrigin
)

const (
	pipelineCaptured    = plugins.PipelineCaptured
	pipelineReceived    = plugins.PipelineReceived
	observerQueue       = plugins.ObserverQueue
	contentDirPrefix    = content.DirPrefix
	recvDirName         = content.ReceiveDir
	historyInlineMax    = history.InlineMaxBytes
	hedgeSilence        = delivery.HedgeSilence
	hedgeDeadline       = delivery.HedgeDeadline
	relayCleanupTimeout = relay.CleanupTimeout
)

var b64 = base64.StdEncoding

func randHex(n int) string                   { return ids.Hex(n) }
func contains(s []string, v string) bool     { return slices.Contains(s, v) }
func newErr(c Code, msg string) *fault.Error { return fault.New(fault.Code(c), msg) }
func asError(err error) *Error {
	if e, ok := errors.AsType[*Error](err); ok && e != nil {
		return e
	}
	return outError(fault.As(err))
}
func deviceStoreErr(err error) error { return publicError(devices.StoreError(err)) }

func (e *Engine) syncPeerStates()                    { e.deliv.SyncPeerStates() }
func (e *Engine) peerProcs() []*delivery.PeerBackend { return e.deliv.PeerProcs() }
func (e *Engine) retryCandidates()                   { e.dev.RetryCandidates() }
func (e *Engine) anyConnected(id string) bool        { return e.deliv.PeerConnected("", id) }
func (e *Engine) channelBackend(id PluginID) *delivery.PluginBackend {
	return e.deliv.ChannelBackend(ids.Plugin(id))
}
func (e *Engine) deviceChanged(id string) {
	e.rt.Lock()
	e.ev.Publish([]events.ObjectRef{{Type: "device", ID: id}}, events.Devices)
	e.rt.Unlock()
}
func (e *Engine) loadDevice(id string) (Device, error) {
	d, err := e.dev.GetDevice(id)
	return outDevice(d), publicError(err)
}
func (e *Engine) toBinding(b store.Binding) DeviceBinding {
	return outDeviceBinding(e.dev.ProjectBinding(b))
}
