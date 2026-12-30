package history

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/sourceapp"
)

// Capacity validates history capacity options against any imported floors.
func Capacity(st *store.Store, maxStored, historyMax int64) (newMaxStored, newHistoryMax, storedFloor int64, failure *fault.Error) {
	_, bytesFloor, floor, err := st.HistoryImportLimits()
	if err != nil {
		return 0, 0, 0, fault.New(api.CodeUnavailable, "cannot read history capacity")
	}
	if historyMax < 0 {
		return 0, 0, 0, fault.New(api.CodeInvalidArgument, "history options must not be negative")
	}
	maxStored = max(maxStored, floor)
	if historyMax == 0 {
		historyMax = maxStored
	}
	if floor > 0 {
		historyMax = max(historyMax, bytesFloor)
	}
	if historyMax > maxStored {
		return 0, 0, 0, fault.New(api.CodeInvalidArgument, "history MaxBytes must not exceed MaxStoredBytes")
	}
	return maxStored, historyMax, floor, nil
}

// PartAvailable reports whether a stored part's backing cache entry is still present.
func (h *Records) PartAvailable(ref string) bool {
	if id, cached := strings.CutPrefix(ref, "cache:"); cached {
		return h.content != nil && h.content.Cache != nil && h.content.Cache.Available(id)
	}
	return true
}

// LoadContent materializes a persisted history record as a Content object with
// one reference held by the caller.
func (h *Records) LoadContent(id string, forSend bool) (*content.Object, *fault.Error) {
	h.Visibility.RLock()
	h.Writer.Lock()
	c, refs, err := h.retainPartsLocked(id, forSend)
	h.Writer.Unlock()
	h.Visibility.RUnlock()
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		if h.hooks.ResolveFileRef != nil {
			if source := h.hooks.ResolveFileRef(ref.key); source != nil {
				ref.part.Source = source
			}
		}
	}
	h.content.Adopt(c, 0)
	return c, nil
}

// RetainContent materializes a record's content and hands the caller a lease.
func (h *Records) RetainContent(id string, forSend bool) (api.ContentHandle, *fault.Error) {
	c, err := h.LoadContent(id, forSend)
	if err != nil {
		return api.ContentHandle{}, err
	}
	return h.content.Give(c), nil
}

// ListFolder lists direct children of a stored directory-reference record.
func (h *Records) ListFolder(ctx context.Context, id string, limit int) ([]api.FolderEntry, bool, error) {
	c, err := h.LoadContent(id, false)
	if err != nil {
		return nil, false, err
	}
	defer h.content.Drop(c)
	p := c.DirectoryPart(directory.ReferenceMIME)
	if p == nil {
		return nil, false, fault.New(api.CodeInvalidArgument, "the record is not a folder reference")
	}
	lister, ok := p.Source.(api.FolderLister)
	if !ok {
		return nil, false, fault.New(api.CodeSourceChanged, "the folder is unavailable")
	}
	return lister.ListFolder(ctx, limit)
}

type unresolvedFile struct {
	part *content.Part
	key  string
}

func (h *Records) retainPartsLocked(id string, forSend bool) (_ *content.Object, _ []unresolvedFile, failure *fault.Error) {
	it, err := h.Get(id, true)
	if err != nil {
		return nil, nil, err
	}
	if forSend && it.SyncBlocked {
		return nil, nil, fault.New(api.CodeSyncDisabled, "history synchronization is prohibited")
	}
	c := h.content.NewObject()
	c.Source, c.Total = sourceapp.Decode(it.SourceApplication), it.TotalBytes
	defer func() {
		if failure != nil {
			h.content.Drop(c)
		}
	}()
	var refs []unresolvedFile
	var inline int64
	for index, sp := range it.Parts {
		p := &content.Part{Desc: api.PartDescriptor{ID: api.PartID("p" + strconv.Itoa(index+1)), Kind: api.PartRepresentation, MIME: sp.MIME, Size: sp.Size}}
		c.Parts = append(c.Parts, p)
		if sp.Kind == "file" {
			p.Desc.Kind, p.Desc.Name = api.PartFile, sp.Name
		}
		cacheID, cached := strings.CutPrefix(sp.Ref, "cache:")
		switch {
		case sp.Kind == "file" && cached:
			path, ok := h.content.Cache.Hold(cacheID)
			if !ok {
				return nil, nil, fault.New(api.CodeResourceExpired, "cached file content is unavailable")
			}
			p.Cache, p.Path = cacheID, path
		case sp.Kind == "file" && sp.Ref != "":
			h.content.HoldPrivateFile(c, sp.Ref)
			p.Desc.Referenced, p.Source = true, content.MissingSource{}
			p.Meta = api.FileMeta{Size: sp.Size, Version: sp.Version}
			refs = append(refs, unresolvedFile{part: p, key: sp.Ref})
		case sp.Blob != "" || sp.Kind == "file":
			p.Path = filepath.Join(h.Dir, sp.Blob, BlobName(sp))
			if err := validateHistoryBlob(p, sp); err != nil {
				return nil, nil, err
			}
			h.content.Blobs.Attach(c, content.PayloadRef{Blob: sp.Blob}, sp.Size)
		default:
			p.Data = sp.Inline
			inline += sp.Size
		}
		if sp.MIME == directory.MIME && sp.Ref != "" {
			if json.Unmarshal([]byte(sp.Ref), &p.TreeRoots) != nil {
				return nil, nil, fault.New(api.CodeInvalidArgument, "invalid stored directory roots")
			}
		}
	}
	if inline > 0 {
		h.content.Blobs.Attach(c, content.PayloadRef{InlineID: id}, inline)
	}
	return c, refs, nil
}

func validateHistoryBlob(p *content.Part, stored store.HistoryPart) *fault.Error {
	if stored.Kind == "file" {
		return nil
	}
	info, err := os.Stat(p.Path)
	if err != nil {
		return fault.New(api.CodeResourceExpired, "the stored content is gone")
	}
	if info.Size() < stored.Size {
		return fault.New(api.CodeResourceExpired, "the stored content is damaged")
	}
	if clip.IsOriginalImage(stored.MIME) {
		if info.Size() != stored.Size || !content.ValidOriginalImageDigest(stored.Version) {
			return fault.New(api.CodeResourceExpired, "the stored image is damaged")
		}
		p.SHA256 = stored.Version
	}
	return nil
}
