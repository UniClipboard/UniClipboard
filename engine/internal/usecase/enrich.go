package usecase

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const enrichGlobalWorkers = 2

// The run context owns cancellation. There is no dispatcher, queue map
// or worker until an installed enricher actually matches an item.
type enrichmentScheduler struct {
	mu      sync.Mutex
	ctx     context.Context
	queue   history.EnrichmentQueue
	workers int
	wg      sync.WaitGroup
}

func (s *enrichmentScheduler) start(parent context.Context) {
	s.mu.Lock()
	s.ctx = parent
	s.mu.Unlock()
}

func (s *enrichmentScheduler) stop() {
	s.mu.Lock()
	s.ctx = nil
	s.queue = history.EnrichmentQueue{}
	s.mu.Unlock()
	s.wg.Wait()
}

func (e *Node) enqueueEnrichment(task history.Enrichment) {
	s := &e.enrich
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := s.ctx
	if ctx == nil || ctx.Err() != nil {
		return
	}
	if !s.queue.Push(task) || s.workers >= enrichGlobalWorkers {
		return
	}
	s.workers++
	s.wg.Go(func() {
		for {
			s.mu.Lock()
			job, ok := s.queue.Pop()
			if !ok || ctx.Err() != nil {
				s.workers--
				s.mu.Unlock()
				return
			}
			s.mu.Unlock()
			e.runEnrichment(ctx, job)
		}
	})
}

func (e *Node) enqueueCommitEnrichment(generation int64, historyID, kind string, tags []string) {
	_, active := e.pluginSnapshot()
	e.enqueueMatching(active, kind, tags, history.Enrichment{
		HistoryID: historyID, Trigger: plugin.EnrichTriggerOnCommit, AuditGeneration: generation,
	})
}

// A registered plugin that declines the item is still a valid selection.
func (e *Node) enqueueMatching(active activePlugins, kind string, tags []string, task history.Enrichment) bool {
	selected := task.PluginID
	found := selected == ""
	for _, in := range active {
		p := in.Enricher
		if p == nil || selected != "" && p.PluginID != selected {
			continue
		}
		found = true
		if p.Matches(kind, tags, task.Trigger) {
			task.PluginID = p.PluginID
			e.enqueueEnrichment(task)
		}
	}
	return found
}

func (e *Node) runEnrichment(ctx context.Context, task history.Enrichment) {
	_, active := e.pluginSnapshot()
	in := active.find(ids.Plugin(task.PluginID))
	if in == nil {
		return
	}
	p := in.Enricher
	if p == nil || ctx.Err() != nil || !p.Acquire(ctx) {
		return
	}
	defer p.Release()

	// Check the latest committed status after any earlier invocation has
	// published. Both the plugin and the item's tags can change in the queue.
	if task.Trigger != plugin.EnrichTriggerManual {
		rec, ok, _ := e.st.EnrichmentStatus(task.HistoryID, task.PluginID)
		if ok && p.Completed(rec.PluginVersion, rec.Status) {
			return
		}
	}
	it, loadErr := e.hist.Get(task.HistoryID, false)
	if loadErr != nil || !p.Matches(it.Kind, it.Tags, task.Trigger) || !p.AcceptsSize(it.Kind, it.TotalBytes) {
		return
	}
	src, lerr := e.loadHistoryContent(HistoryID(task.HistoryID))
	if lerr != nil {
		return
	}
	defer e.cs.Drop(src)
	item := describePipelineItem(task.HistoryID, src, pipelineOrigin{
		kind: it.OriginKind, deviceID: ids.Device(it.DeviceID), pluginID: it.PluginID,
	})
	call := p.Begin(ctx)
	if call == nil {
		return
	}
	handle, err := e.RetainContent(call, src.ID)
	if err != nil {
		return
	}
	defer func() { _ = e.ReleaseContent(context.WithoutCancel(call), handle.LeaseID) }()
	source, revoke := context.WithCancel(call)
	parts := legacyPluginParts(handle.Content.Parts)
	resultCall := p.NewCall(len(parts))
	input := &enrichmentInput{
		trigger: task.Trigger, tags: it.Tags, output: resultCall,
	}
	input.pluginSource = pluginSource{ctx: source, item: item, lease: handle.LeaseID, parts: parts, grants: &resultCall.Source, enrich: true}
	input.engine.Store(e)

	started := time.Now()
	callErr := p.Invoke(call, input)
	revoke()
	result, callErr := resultCall.Finish(callErr)
	input.engine.Store(nil)
	if ctx.Err() != nil || errors.Is(call.Err(), context.Canceled) {
		return
	}
	outcome, code := diagnosticOutcome(callErr)
	e.diagnostic(ctx, DiagnosticRecord{
		Stage: "enrich", Result: outcome, Backend: "none", ContentKind: diagnosticKind(src),
		Code: code, Duration: time.Since(started),
	})
	e.auditRecordEnrichment(task.AuditGeneration, HistoryID(task.HistoryID), ids.Plugin(task.PluginID), time.Since(started).Milliseconds(), callErr)
	e.perf.recordExec(task.PluginID, time.Since(started))

	p.Publish(func() {
		e.persistEnrichmentResult(store.SaveEnrichmentInput{
			ItemID: task.HistoryID, PluginID: task.PluginID, PluginVersion: p.Version,
			Status: result.Status, NowMs: history.Now().UnixMilli(),
		}, result)
	})
}

// SaveEnrichment owns the single transaction for every outcome. Only an
// accepted result replaces previous annotations and derived search data.
func (e *Node) persistEnrichmentResult(in store.SaveEnrichmentInput, result plugin.EnrichmentResult) {
	h := e.hist
	if in.Status == plugin.EnrichStatusOK {
		// Only uncommitted descriptors remain on the rollback list.
		defer func() { discardAnnotationAssets(e.cs.Blobs, in.Annotations) }()
		if !e.stageEnrichment(&in, result) {
			return
		}
	}
	h.Writer.Lock()
	_, _, oldBlobs, changed, err := e.st.SaveEnrichment(in)
	if err == nil && in.Status == plugin.EnrichStatusOK {
		in.Annotations = nil // Ownership passed to the store.
		h.DropRetiredBlobs(h.RefreshLocked(oldBlobs))
	}
	h.Writer.Unlock()
	if err == nil && changed {
		e.historyChanged(in.ItemID)
	}
}

func discardAnnotationAssets(blobs *content.Blobs, annotations []store.Annotation) {
	for _, ann := range annotations {
		for _, asset := range ann.Assets {
			blobs.Drop(asset.Blob)
		}
	}
}

func (e *Node) stageEnrichment(in *store.SaveEnrichmentInput, result plugin.EnrichmentResult) bool {
	tags, err := history.NormalizeTags(result.AddTags)
	if err != nil {
		return false
	}
	h := e.hist
	in.AddTags, in.MaxTags = tags, history.MaxTags
	in.Annotations = make([]store.Annotation, len(result.Annotations))
	var stored int64
	for i, ann := range result.Annotations {
		dest := &in.Annotations[i]
		dest.Type, dest.PayloadJSON = ann.Type, slices.Clone(ann.PayloadJSON)
		stored += int64(len(ann.PayloadJSON))
		dest.Assets = make([]store.AnnotationAsset, 0, len(ann.Assets))
		for _, asset := range ann.Assets {
			blob, writeErr := writeAnnotationBlob(h.Dir, asset.Data)
			if writeErr != nil {
				return false
			}
			size := int64(len(asset.Data))
			stored += size
			dest.Assets = append(dest.Assets, store.AnnotationAsset{
				Key: asset.Key, MIME: asset.MIME, Blob: blob, ByteSize: size,
			})
		}
	}
	// Derived content must fit without evicting the item being enriched.
	if stored > 0 && (e.cs.Shortfall(stored) > 0 || h.Bytes.Load()+stored > h.MaxBytes) {
		return false
	}
	h.IndexEnrichment(in, result.SearchDocs, e.cs.Limit())
	return true
}

func writeAnnotationBlob(dir string, data []byte) (string, error) {
	name := "ann-" + ids.Hex(16)
	tmp, err := os.CreateTemp(dir, ".ann-*")
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(dir, name))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return name, nil
}

type enrichmentInput struct {
	pluginSource
	trigger string
	tags    []string
	output  *plugins.EnrichmentCall
}

func (c *enrichmentInput) Trigger() string               { return c.trigger }
func (c *enrichmentInput) HasHistoryTag(tag string) bool { return slices.Contains(c.tags, tag) }
func (c *enrichmentInput) SetResult(result plugin.EnrichmentResult) error {
	return c.output.SetResult(result)
}

// ---- Public Engine annotation & enrichment APIs ----

// GetHistoryAnnotations returns persisted derived annotations for an existing,
// non-expired history record, ordered by configured plugin priority.
func (e *Node) GetHistoryAnnotations(ctx context.Context, id HistoryID) ([]HistoryAnnotation, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	if id == "" {
		return nil, fault.New(fault.InvalidArgument, "history ID is required")
	}
	e.hist.Visibility.RLock()
	anns, err := e.st.ListAnnotations(string(id), history.Now().UnixMilli())
	e.hist.Visibility.RUnlock()
	if err != nil {
		return nil, history.StoreError(err)
	}
	out := make([]HistoryAnnotation, 0, len(anns))
	for _, a := range anns {
		ha := HistoryAnnotation{
			PluginID:      ids.Plugin(a.PluginID),
			Type:          a.Type,
			PluginVersion: a.PluginVersion,
			Payload:       a.PayloadJSON,
			UpdatedAtMs:   a.UpdatedMs,
		}
		for _, asset := range a.Assets {
			ha.Assets = append(ha.Assets, HistoryAnnotationAsset{
				Key:  asset.Key,
				MIME: asset.MIME,
				Size: asset.ByteSize,
			})
		}
		out = append(out, ha)
	}
	if len(out) < 2 {
		return out, nil
	}
	_, active := e.pluginSnapshot()
	order := make(map[ids.Plugin]int)
	for _, in := range active {
		if in.Enricher != nil {
			order[in.id] = len(order) + 1
		}
	}
	// Annotations from unregistered plugins follow the active ones.
	rank := func(id ids.Plugin) int { return cmp.Or(order[id], len(order)+1) }
	slices.SortStableFunc(out, func(a, b HistoryAnnotation) int {
		return cmp.Or(rank(a.PluginID)-rank(b.PluginID), cmp.Compare(a.PluginID, b.PluginID), strings.Compare(a.Type, b.Type))
	})
	return out, nil
}

type heldBlobFile struct {
	*os.File
	tracker *content.Blobs
	blob    string
	once    sync.Once
}

func (f *heldBlobFile) Close() error {
	var err error
	f.once.Do(func() {
		err = f.File.Close()
		f.tracker.Release([]string{f.blob})
	})
	return err
}

// OpenHistoryAnnotationAsset streams one persisted annotation binary asset while
// holding a blob reference against concurrent deletion.
func (e *Node) OpenHistoryAnnotationAsset(ctx context.Context, id HistoryID, pluginID ids.Plugin, annType, assetKey string) (io.ReadCloser, HistoryAnnotationAsset, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return nil, HistoryAnnotationAsset{}, gerr
	}
	defer release()
	if id == "" || pluginID == "" || !rpc.ValidAnnotationType(annType) || !rpc.ValidEnrichAssetKey(assetKey) {
		return nil, HistoryAnnotationAsset{}, fault.New(fault.InvalidArgument, "invalid annotation asset parameters")
	}
	e.hist.Visibility.RLock()
	defer e.hist.Visibility.RUnlock()
	asset, err := e.st.GetAnnotationAsset(string(id), string(pluginID), annType, assetKey, history.Now().UnixMilli())
	if err != nil {
		return nil, HistoryAnnotationAsset{}, history.StoreError(err)
	}
	if asset.Blob == "" {
		return nil, HistoryAnnotationAsset{}, fault.New(fault.NotFound, "annotation asset not found")
	}
	e.cs.Blobs.Hold([]string{asset.Blob})
	f, err := os.Open(e.cs.Blobs.Path(asset.Blob))
	if err != nil {
		e.cs.Blobs.Release([]string{asset.Blob})
		return nil, HistoryAnnotationAsset{}, fault.New(fault.ResourceExpired, "annotation asset unavailable")
	}
	meta := HistoryAnnotationAsset{Key: asset.Key, MIME: asset.MIME, Size: asset.ByteSize}
	return &heldBlobFile{File: f, tracker: e.cs.Blobs, blob: asset.Blob}, meta, nil
}

// EnrichHistory schedules high-priority on-demand or manual enrichment for an
// existing persisted history record.
func (e *Node) EnrichHistory(ctx context.Context, req HistoryEnrichRequest) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	if req.HistoryID == "" {
		return fault.New(fault.InvalidArgument, "history ID is required")
	}
	e.lifetime.Lock()
	if err := e.needRunningLocked(); err != nil {
		e.lifetime.Unlock()
		return err
	}
	active := e.plugins.ordered
	e.lifetime.Unlock()

	it, loadErr := e.hist.Metadata(string(req.HistoryID))
	if loadErr != nil {
		return loadErr
	}
	trigger := plugin.EnrichTriggerOnDemand
	if req.Force {
		trigger = plugin.EnrichTriggerManual
	}

	if !e.enqueueMatching(active, it.Kind, it.Tags, history.Enrichment{
		HistoryID: string(req.HistoryID), PluginID: string(req.PluginID),
		Trigger: trigger, AuditGeneration: e.auditGeneration(),
	}) {
		return fault.New(fault.NotFound, "no such enricher plugin")
	}
	return nil
}
