package history

import (
	"cmp"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// ListAnnotations returns persisted annotations ordered by plugin priority.
func (h *Records) ListAnnotations(id string, pluginOrder map[api.PluginID]int) ([]api.HistoryAnnotation, *fault.Error) {
	if id == "" {
		return nil, fault.New(api.CodeInvalidArgument, "history ID is required")
	}
	h.Visibility.RLock()
	anns, err := h.db.ListAnnotations(id, Now().UnixMilli())
	h.Visibility.RUnlock()
	if err != nil {
		return nil, StoreError(err)
	}
	out := make([]api.HistoryAnnotation, 0, len(anns))
	for _, a := range anns {
		ha := api.HistoryAnnotation{
			PluginID:      api.PluginID(a.PluginID),
			Type:          a.Type,
			PluginVersion: a.PluginVersion,
			Payload:       a.PayloadJSON,
			UpdatedAtMs:   a.UpdatedMs,
		}
		for _, asset := range a.Assets {
			ha.Assets = append(ha.Assets, api.HistoryAnnotationAsset{
				Key: asset.Key, MIME: asset.MIME, Size: asset.ByteSize,
			})
		}
		out = append(out, ha)
	}
	if len(out) < 2 {
		return out, nil
	}
	rank := func(pid api.PluginID) int { return cmp.Or(pluginOrder[pid], len(pluginOrder)+1) }
	slices.SortStableFunc(out, func(a, b api.HistoryAnnotation) int {
		return cmp.Or(rank(a.PluginID)-rank(b.PluginID), cmp.Compare(a.PluginID, b.PluginID), strings.Compare(a.Type, b.Type))
	})
	return out, nil
}

type heldBlobFile struct {
	*os.File
	tracker *content.Blobs
	ref     content.PayloadRef
	once    sync.Once
}

func (f *heldBlobFile) Close() error {
	var err error
	f.once.Do(func() {
		err = f.File.Close()
		f.tracker.Release(f.ref)
	})
	return err
}

// OpenAnnotationAsset streams one persisted annotation binary asset while
// pinning its blob against concurrent deletion.
func (h *Records) OpenAnnotationAsset(id string, pluginID api.PluginID, annType, assetKey string) (io.ReadCloser, api.HistoryAnnotationAsset, *fault.Error) {
	if id == "" || pluginID == "" || !rpc.ValidAnnotationType(annType) || !rpc.ValidEnrichAssetKey(assetKey) {
		return nil, api.HistoryAnnotationAsset{}, fault.New(api.CodeInvalidArgument, "invalid annotation asset parameters")
	}
	h.Visibility.RLock()
	defer h.Visibility.RUnlock()
	h.Writer.Lock()
	defer h.Writer.Unlock()
	asset, err := h.db.GetAnnotationAsset(id, string(pluginID), annType, assetKey, Now().UnixMilli())
	if err != nil {
		return nil, api.HistoryAnnotationAsset{}, StoreError(err)
	}
	if asset.Blob == "" {
		return nil, api.HistoryAnnotationAsset{}, fault.New(api.CodeNotFound, "annotation asset not found")
	}
	ref := content.PayloadRef{Blob: asset.Blob}
	h.content.Blobs.Hold(ref, asset.ByteSize)
	f, err := os.Open(h.content.Blobs.Path(asset.Blob))
	if err != nil {
		h.content.Blobs.Release(ref)
		return nil, api.HistoryAnnotationAsset{}, fault.New(api.CodeResourceExpired, "annotation asset unavailable")
	}
	meta := api.HistoryAnnotationAsset{Key: asset.Key, MIME: asset.MIME, Size: asset.ByteSize}
	return &heldBlobFile{File: f, tracker: h.content.Blobs, ref: ref}, meta, nil
}

// SaveEnrichment persists one enrichment outcome atomically under History's Writer lock.
func (h *Records) SaveEnrichment(in store.SaveEnrichmentInput, result plugin.EnrichmentResult) bool {
	if in.Status == plugin.EnrichStatusOK {
		defer func() { discardAnnotationAssets(h.content.Blobs, in.Annotations) }()
		if !h.stageEnrichment(&in, result) {
			return false
		}
	}
	h.Writer.Lock()
	_, _, oldBlobs, changed, err := h.db.SaveEnrichment(in)
	if err == nil && in.Status == plugin.EnrichStatusOK {
		in.Annotations = nil
		h.refreshLocked(oldBlobs)
	}
	h.Writer.Unlock()
	if err == nil && changed {
		h.hooks.OnChanged(in.ItemID)
		return true
	}
	return false
}

func discardAnnotationAssets(blobs *content.Blobs, annotations []store.Annotation) {
	for _, ann := range annotations {
		for _, asset := range ann.Assets {
			blobs.Drop(content.PayloadRef{Blob: asset.Blob})
		}
	}
}

func (h *Records) stageEnrichment(in *store.SaveEnrichmentInput, result plugin.EnrichmentResult) bool {
	tags, err := NormalizeTags(result.AddTags)
	if err != nil {
		return false
	}
	in.AddTags, in.MaxTags = tags, MaxTags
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
	if stored > 0 && (h.content.Shortfall(stored) > 0 || h.Bytes.Load()+stored > h.MaxBytes) {
		return false
	}
	h.IndexEnrichment(in, result.SearchDocs, h.content.Limit())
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
