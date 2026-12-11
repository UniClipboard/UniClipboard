package engine

import (
	"context"
	"log/slog"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// peerSendPolicy is the Engine state a send can act on. Each authorization
// takes a fresh snapshot. Credentials and unrelated settings stay in Engine.
type peerSendPolicy struct {
	running      *Error
	syncEnabled  bool
	automatic    bool
	lanEnabled   bool
	relayEnabled bool
	relayMax     int64
	fileMax      int64
	limits       Limits
}

type peerSendWork struct {
	admit   func(int) bool
	finish  func()
	watch   func(context.Context, func()) func()
	cleanup func(func(context.Context)) bool
}

type peerSendHost struct {
	policy          func() peerSendPolicy
	backendPolicy   func() BackendSyncPolicy
	trafficEnabled  func() bool
	sendContext     func() context.Context
	hedgeResult     func(hedgeIdentity, string) string
	classifyFailure func(error) (DiagnosticResult, Code)
	work            peerSendWork
	telemetry       peerSendTelemetry
}

type peerSendTelemetry struct {
	logger      *slog.Logger
	diagnostic  func(context.Context, DiagnosticRecord)
	logFailure  func(context.Context, DiagnosticStage, DiagnosticResult, DiagnosticBackend, DiagnosticContentKind, Code)
	startSpan   func(context.Context, context.Context, TraceSpanSpec) (context.Context, func(TraceSpanFinish))
	traceParent func(context.Context) string
}

func (e *Engine) peerSendHooks(id PluginID) peerSendHost {
	return peerSendHost{
		policy:          e.peerSendPolicy,
		backendPolicy:   func() BackendSyncPolicy { return e.policyOf(id) },
		trafficEnabled:  e.peerTrafficEnabled,
		sendContext:     e.peerSendContext,
		hedgeResult:     e.hedgeResult,
		classifyFailure: e.classifyPeerSendFailure,
		work: peerSendWork{
			admit: e.startPeerWorkers, finish: e.lifecycle.opWG.Done,
			watch: e.watchPeerSend, cleanup: e.cleanUpAfterPeerReceipt,
		},
		telemetry: peerSendTelemetry{
			logger: e.log, diagnostic: e.diagnostic, logFailure: e.logPipelineFailure,
			startSpan: func(ctx, parent context.Context, spec TraceSpanSpec) (context.Context, func(TraceSpanFinish)) {
				return e.startSpan(e.inheritTrace(ctx, parent), spec)
			},
			traceParent: e.traceParent,
		},
	}
}

func (e *Engine) peerSendPolicy() peerSendPolicy {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.settings.value.Sync
	return peerSendPolicy{
		running: e.needRunningLocked(), syncEnabled: s.Enabled, automatic: s.Automatic,
		lanEnabled: s.LanDirect.Enabled, relayEnabled: s.Relay.Enabled,
		relayMax: relayMaxBytes(s.Relay), fileMax: s.CrossNetworkFileMaxBytes, limits: e.settings.value.Limits,
	}
}

func (e *Engine) peerTrafficEnabled() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lifecycle.life == LifecycleRunning && e.lifecycle.runtime == RuntimeActive && e.settings.value.Sync.Enabled
}

func (e *Engine) peerSendContext() context.Context {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lifecycle.sendCtx
}

func (e *Engine) classifyPeerSendFailure(cause error) (DiagnosticResult, Code) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return diagnosticOutcome(e.sendFailure(cause))
}

// watchPeerSend is for children of an already-admitted send worker. Keep
// cancellation reporting alive if the active worker finishes first.
func (e *Engine) watchPeerSend(ctx context.Context, onCancel func()) func() {
	work := &e.lifecycle.opWG
	work.Add(1)
	unlink := context.AfterFunc(ctx, func() {
		defer work.Done()
		onCancel()
	})
	return func() {
		if unlink() {
			work.Done()
		}
	}
}

func (e *Engine) cleanUpAfterPeerReceipt(cleanup func(context.Context)) bool {
	e.mu.Lock()
	runCtx := e.lifecycle.runCtx
	e.mu.Unlock()
	if runCtx == nil || !e.startPeerWork() {
		return false
	}
	go func() {
		defer e.lifecycle.opWG.Done()
		cleanup(runCtx)
	}()
	return true
}

// peerRelayOutbound exposes the mailbox and send-slot operations used by
// outbound work. The peer send path does not own the Relay receive state.
type peerRelayOutbound interface {
	snapshotClient() (*relayclient.Client, string, int64, bool)
	directory(context.Context, bool) (string, []string, bool)
	outboundClient(context.Context, store.RelayRoute, bool) (*relayclient.Client, int64, bool)
	currentPeerRoute(store.RelayRoute) (store.RelayRoute, bool)
	watchPeerUp(string) (<-chan struct{}, func())
	acquireOnlineSend(*contentObj) bool
	releaseOnlineSend(*contentObj)
	clientLimits(*relayclient.Client) (int64, bool)
}

type peerRelayRoutes interface {
	Devices() ([]store.Device, error)
	Device(string) (store.Device, error)
	RelayRoute(string) (store.RelayRoute, error)
}

type peerRelaySender struct {
	outbound      peerRelayOutbound
	routes        peerRelayRoutes
	payload       relayPayloadBuilder
	handoffBridge func() plugin.PeerRelayHandoffBridge
}

func (e *Engine) peerRelayHooks(id PluginID) peerRelaySender {
	if e.relay == nil {
		return peerRelaySender{}
	}
	return peerRelaySender{
		outbound: e.relay, routes: e.st,
		payload: relayPayloadBuilder{dir: e.recvDir(), content: e.cs, signer: e.ident},
		handoffBridge: func() plugin.PeerRelayHandoffBridge {
			return e.relayHandoffBridge(id)
		},
	}
}
