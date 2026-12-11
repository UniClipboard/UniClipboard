package engine

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/plugins/builtinexport"
	"github.com/uniclipboard/unic/plugin"
)

// pluginRegistry owns runtime instances, their capability indexes, and the
// directories they hold. Live changes take activation before Engine.mu.
// The engine's state lock protects publication with settings and events.
// Processors, observers, and peer backends are installed at startup and
// remain fixed until shutdown.
type pluginRegistry struct {
	activation   sync.Mutex
	notifyHost   func(PluginID, string)
	instances    map[PluginID]plugin.Plugin
	closeOrder   []plugin.Plugin
	dirLocks     map[PluginID]*dirLock
	processors   []*pipelineProcessor
	actions      []*pipelineAction // published entries are immutable
	enrichers    []*pipelineEnricher
	observers    []*pipelineObserver
	syncBackends []syncBackend
	peerBackends []*peerProcBackend
}

func newPluginRegistry(extraBackends []syncBackend, notify func(PluginID, string)) pluginRegistry {
	return pluginRegistry{
		instances:    make(map[PluginID]plugin.Plugin),
		notifyHost:   notify,
		syncBackends: slices.Clone(extraBackends),
	}
}

func (r *pluginRegistry) host(id PluginID) *pluginHost {
	return &pluginHost{id: id, notify: r.notifyHost}
}

func (e *Engine) publishedPluginInstances() map[PluginID]plugin.Plugin {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pluginRegistry.snapshotInstances()
}

func (r *pluginRegistry) snapshotInstances() map[PluginID]plugin.Plugin {
	return maps.Clone(r.instances)
}

func (r *pluginRegistry) rememberInstance(id PluginID, p plugin.Plugin) {
	r.instances[id] = p
}

func (r *pluginRegistry) hasBackend(id PluginID) bool {
	return slices.ContainsFunc(r.syncBackends, func(b syncBackend) bool { return b.ID() == id })
}

func (r *pluginRegistry) finishStartup(started []plugin.Plugin, backends []syncBackend, peers []*peerProcBackend) {
	slices.SortStableFunc(r.processors, func(a, b *pipelineProcessor) int {
		return processorStageRank(a.stage) - processorStageRank(b.stage)
	})
	r.closeOrder = started
	r.syncBackends = append(r.syncBackends, backends...)
	r.peerBackends = append(r.peerBackends, peers...)
}

func (r *pluginRegistry) rollbackStartup(ctx context.Context, started []plugin.Plugin) {
	for _, p := range slices.Backward(started) {
		_ = p.Close(ctx)
	}
	r.stopObservers()
	r.processors, r.actions, r.enrichers = nil, nil, nil
}

func (r *pluginRegistry) publishStart(id PluginID, in PluginInstance, spec plugin.Spec, b *pluginBackend, lock *dirLock, perf *pluginPerfTracker) {
	r.closeOrder = append(r.closeOrder, in.Plugin)
	r.rememberInstance(id, in.Plugin)
	if b != nil {
		r.holdDirectory(id, lock)
		r.syncBackends = append(r.syncBackends, b)
		return
	}
	r.registerLiveCapabilities(spec, in.Plugin, perf)
}

func (r *pluginRegistry) removeStarted(id PluginID, old plugin.Plugin, backend *pluginBackend) *dirLock {
	r.closeOrder = slices.DeleteFunc(r.closeOrder, func(p plugin.Plugin) bool { return p == old })
	delete(r.instances, id)
	if backend == nil {
		r.removeLiveCapabilities(id)
		return nil
	}
	r.syncBackends = slices.DeleteFunc(r.syncBackends, func(b syncBackend) bool { return b == backend })
	lock := r.dirLocks[id]
	delete(r.dirLocks, id)
	return lock
}

func (r *pluginRegistry) replaceStarted(change externalReplacement, perf *pluginPerfTracker) {
	r.closeOrder[slices.Index(r.closeOrder, change.old)] = change.next
	r.rememberInstance(change.id, change.next)
	if change.nextBackend != nil {
		r.syncBackends[slices.Index(r.syncBackends, syncBackend(change.oldBackend))] = change.nextBackend
		change.nextBackend.preparing.Store(false)
		return
	}
	r.removeLiveCapabilities(change.id)
	r.registerLiveCapabilities(change.next.Spec(), change.next, perf)
}

func (r *pluginRegistry) removeLiveCapabilities(id PluginID) {
	// Cue matching can still read the previous action list outside Engine.mu.
	r.actions = slices.DeleteFunc(slices.Clone(r.actions), func(a *pipelineAction) bool { return a.plugin.id == id })
	r.enrichers = slices.DeleteFunc(r.enrichers, func(pe *pipelineEnricher) bool { return pe.id == id })
}

func (r *pluginRegistry) registerLiveCapabilities(spec plugin.Spec, p plugin.Plugin, perf *pluginPerfTracker) {
	if a, ok := p.(plugin.Actor); ok {
		r.registerActions(spec, a, perf)
	}
	if enr, ok := p.(plugin.Enricher); ok {
		r.enrichers = append(r.enrichers, newPipelineEnricher(spec, enr))
	}
}

func (r *pluginRegistry) channelBackend(id PluginID) *pluginBackend {
	for _, b := range r.syncBackends {
		if pb, ok := b.(*pluginBackend); ok && pb.id == id && pb.spec.ExternalChannels {
			return pb
		}
	}
	return nil
}

func (r *pluginRegistry) findEnricher(id PluginID) *pipelineEnricher {
	for _, pe := range r.enrichers {
		if pe.id == id {
			return pe
		}
	}
	return nil
}

func (r *pluginRegistry) startedByImplementation(id PluginID) plugin.Plugin {
	for _, p := range r.closeOrder {
		if p.Spec().ID == string(id) {
			return p
		}
	}
	return nil
}

// openPluginDirectory obtains a private runtime.lock. The caller holds it
// during preparation and transfers it to the registry on publication.
func openPluginDirectory(dataDir string, id PluginID) (string, *dirLock, *Error) {
	if len(id) > 128 || !pluginIDRe.MatchString(string(id)) {
		return "", nil, invalidPlugin(string(id), "invalid ID")
	}
	dir, lock, err := openInstanceDir(dataDir, string(id))
	if errors.Is(err, errLocked) {
		return "", nil, newErr(CodeInUse, "the backend instance is used by another process")
	}
	if err != nil {
		return "", nil, newErr(CodeUnavailable, "cannot prepare the backend directory")
	}
	return dir, lock, nil
}

func (r *pluginRegistry) openStartupDirectory(dataDir string, id PluginID) (string, *Error) {
	dir, lock, err := openPluginDirectory(dataDir, id)
	if err != nil {
		return "", err
	}
	r.holdDirectory(id, lock)
	return dir, nil
}

func (r *pluginRegistry) holdDirectory(id PluginID, lock *dirLock) {
	if r.dirLocks == nil {
		r.dirLocks = make(map[PluginID]*dirLock)
	}
	r.dirLocks[id] = lock
}

func (r *pluginRegistry) releaseDirectories() error {
	var err error
	for _, l := range r.dirLocks {
		err = errors.Join(err, l.release())
	}
	return err
}

func (r *pluginRegistry) close(ctx context.Context) {
	r.stopObservers()
	for _, p := range slices.Backward(r.closeOrder) {
		_ = p.Close(ctx)
	}
	r.closeOrder = nil
}

func (r *pluginRegistry) registerCapabilities(in PluginInstance, spec plugin.Spec, perf *pluginPerfTracker) {
	if p, ok := in.Plugin.(plugin.Processor); ok {
		events := []pipelineEvent{pipelineCaptured, pipelineReceived}
		if len(in.Events) != 0 {
			events = nil
			for _, ev := range in.Events {
				if ev == plugin.EventCaptured || ev == plugin.EventReceived {
					events = append(events, pipelineEvent(ev))
				}
			}
		}
		r.processors = append(r.processors, newStagedPipelineProcessor(spec.ID, spec.ProcessorStage, events, in.OnError == "block_sync", func(ctx context.Context, c *processingContext) error {
			started := time.Now()
			err := p.Process(ctx, processView{c})
			perf.recordExec(spec.ID, time.Since(started))
			return err
		}))
	}
	if o, ok := in.Plugin.(plugin.Observer); ok {
		events := observerEvents
		if len(in.Events) != 0 {
			events = slices.DeleteFunc(slices.Clone(in.Events), func(ev string) bool { return !slices.Contains(observerEvents, ev) })
		}
		r.observers = append(r.observers, newPipelineObserver(spec.ID, events, o.OnEvent))
	}
	r.registerLiveCapabilities(spec, in.Plugin, perf)
}

func (r *pluginRegistry) registerActions(spec plugin.Spec, a plugin.Actor, perf *pluginPerfTracker) {
	ap := newActionPlugin(PluginID(spec.ID))
	_, originalImages := a.(*builtinexport.Plugin)
	pluginOrder := len(r.actions)
	for _, as := range spec.Actions {
		effect := plugin.EffectiveActionEffect(as.Effect)
		postActions := slices.Clone(as.PostActions)
		if (effect == plugin.ActionEffectOpenURL || effect == plugin.ActionEffectNotify || effect == plugin.ActionEffectExportFile) && len(postActions) == 0 {
			postActions = []string{plugin.ActionPostNone}
		}
		var cueRegex *regexp.Regexp
		if as.Cue != nil && as.Cue.Match != nil && as.Cue.Match.Regex != "" {
			cueRegex = regexp.MustCompile(as.Cue.Match.Regex)
		}
		r.actions = append(r.actions, &pipelineAction{
			plugin:         ap,
			pluginOrder:    pluginOrder,
			originalImages: originalImages,
			id:             as.ID,
			title:          as.Title,
			icon:           as.Icon,
			accepts:        slices.Clone(as.Accepts),
			effect:         effect,
			placements:     slices.Clone(as.Placements),
			postActions:    postActions,
			cue:            cloneActionCueSpec(as.Cue),
			cueRegex:       cueRegex,
			timeout:        time.Duration(as.TimeoutMS) * time.Millisecond,
			run: func(ctx context.Context, c *actionContext) error {
				started := time.Now()
				err := a.Run(ctx, actionView{c: c, id: as.ID, originalImages: originalImages})
				perf.recordExec(spec.ID, time.Since(started))
				return err
			},
		})
	}
}
