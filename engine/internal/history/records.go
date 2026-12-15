// Package history owns the persisted history, its queries and retention policy.
package history

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// The clock is wall time. A backward jump delays expiry but cannot revive a deletion.
var Now = time.Now
var SweepEvery = 30 * time.Second

// Records shares the profile store with the other use cases. Visibility spans
// publication of a new record and its associated engine state. Writer serializes
// mutations with reference accounting, including the last release of a blob.
// Hooks connects History to sibling owners for change publication and auditing.
type Hooks struct {
	ResolveFileRef func(string) content.FileSource
	MigrationMode  bool
	OnChanged      func(ids ...string)
	OnObserver     func(event string, ids ...string)
	OnDeletedAudit func(id string)
}

type Records struct {
	db         *store.Store
	content    *content.Store
	hooks      Hooks
	instance   string
	key        []byte
	Dir        string
	MaxBytes   int64
	Bytes      atomic.Int64
	Visibility sync.RWMutex
	Writer     sync.Mutex
	timer      *time.Timer
}

// Configure wires History's host reference resolver, migration mode flag, and
// change/audit callbacks.
func (h *Records) Configure(hooks Hooks) {
	h.hooks = hooks
}

// AttachContent connects History to Content's blob and cache ledgers so
// History surrenders retired blobs and triggers cache reclamation directly.
func (h *Records) AttachContent(cs *content.Store) {
	h.content = cs
}

// WriteSyncSummary serializes the snapshot and its merge. An empty state skips
// the write when the live operation has already finished.
func (h *Records) WriteSyncSummary(id string, summarize func(store.HistoryItem, int64) (string, map[string]store.BackendSync, []store.TargetSync)) bool {
	h.Writer.Lock()
	defer h.Writer.Unlock()
	item, err := h.db.GetHistory(id, 0, false)
	if err != nil {
		return false
	}
	nowMs := Now().UnixMilli()
	state, backends, updates := summarize(item, nowMs)
	if state == "" {
		return false
	}
	_, err = h.db.SetSyncState(id, state, backends, updates, nowMs)
	return err == nil
}

// Open prepares the history directory and removes blobs no record
// references (leftovers of an interrupted commit). Caller holds the data lock.
func Open(dataDir, instance string, st *store.Store, maxBytes int64) (*Records, []string, error) {
	dir := filepath.Join(dataDir, "history")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	const cursorKeyMeta = "history_cursor_key"
	key, err := st.Meta(cursorKeyMeta)
	if err != nil {
		return nil, nil, err
	}
	if len(key) == 0 {
		var raw [32]byte
		_, _ = rand.Read(raw[:])
		key = hex.AppendEncode(nil, raw[:])
		if err := st.SetMeta(cursorKeyMeta, key); err != nil {
			return nil, nil, err
		}
	}
	refs, err := st.ReferencedBlobs()
	if err != nil {
		return nil, nil, err
	}
	if ents, err := os.ReadDir(dir); err == nil {
		for _, ent := range ents {
			if !refs[ent.Name()] {
				_ = os.RemoveAll(filepath.Join(dir, ent.Name()))
			}
		}
	}

	h := &Records{db: st, Dir: dir, MaxBytes: maxBytes, instance: instance, key: key}
	if err := h.repairIndex(); err != nil {
		return nil, nil, err
	}
	ids := h.expireLocked()
	if len(ids) == 0 {
		h.refresh()
	}
	_, _ = st.InterruptPending(time.Now().UnixMilli())
	return h, ids, nil
}

// The lifecycle lock guards both timer operations and admission of the tick.
func (h *Records) Schedule(tick func()) {
	h.StopSweep()
	h.timer = time.AfterFunc(SweepEvery, tick)
}

func (h *Records) StopSweep() {
	if h.timer != nil {
		h.timer.Stop()
	}
}

func (h *Records) BeginPublication() func() {
	h.Visibility.Lock()
	h.Writer.Lock()
	return func() {
		h.Writer.Unlock()
		h.Visibility.Unlock()
	}
}

func (h *Records) refresh() {
	if _, size, err := h.db.HistoryTotals(); err == nil {
		h.Bytes.Store(size)
	}
}

// Retire removed payloads before publishing a lower history total. A failed
// reference check must leave the file in place.
func (h *Records) refreshLocked(blobs []string) {
	for _, name := range blobs {
		if inUse, err := h.db.BlobInUse(name); err != nil || inUse {
			continue
		}
		if h.content == nil { // Startup expiry has no live holders.
			_ = os.RemoveAll(filepath.Join(h.Dir, name))
		} else {
			h.content.Blobs.Drop(content.PayloadRef{Blob: name})
		}
	}
	h.refresh()
}

func (h *Records) expireLocked() []string {
	ids, blobs, _, err := h.db.ExpiredHistory(Now().UnixMilli())
	if err != nil || len(ids) == 0 {
		return nil
	}
	if h.content != nil {
		for _, id := range ids {
			h.content.Blobs.Drop(content.PayloadRef{InlineID: id})
		}
	}
	h.refreshLocked(blobs)
	return ids
}

func StoreError(err error) *fault.Error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fault.Context(err)
	case errors.Is(err, store.ErrNotFound):
		return fault.New(api.CodeNotFound, "no such history item")
	case errors.Is(err, store.ErrConflict):
		return fault.New(api.CodeConflict, "the history item changed; reload it")
	}
	return fault.Retryable(fault.New(api.CodeUnavailable, "the history database failed"))
}

// Get does not acquire a publication lock. A caller retaining parts must
// already hold both locks until the content store has pinned its references.
func (h *Records) Get(id string, inline bool) (store.HistoryItem, *fault.Error) {
	item, err := h.db.GetHistory(id, Now().UnixMilli(), inline)
	if err != nil {
		return store.HistoryItem{}, StoreError(err)
	}
	return item, nil
}

func (h *Records) Metadata(id string) (store.HistoryItem, *fault.Error) {
	h.Visibility.RLock()
	defer h.Visibility.RUnlock()
	return h.Get(id, false)
}

func (h *Records) Touch(id string) bool {
	now := Now().UnixMilli()
	h.Writer.Lock()
	defer h.Writer.Unlock()
	changed, _, err := h.db.TouchHistoryLastUsed(id, now)
	return err == nil && changed
}

func checkRevision(id string, expected uint64) *fault.Error {
	if id == "" || expected == 0 {
		return fault.New(api.CodeInvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	return nil
}

func (h *Records) Update(id string, expected uint64, newTags *[]string, expires *int64) (store.HistoryItem, bool, *fault.Error) {
	if err := checkRevision(id, expected); err != nil {
		return store.HistoryItem{}, false, err
	}
	if newTags == nil && expires == nil {
		return store.HistoryItem{}, false, fault.New(api.CodeInvalidArgument, "nothing to update")
	}
	now := Now().UnixMilli()
	var tags *[]string
	if newTags != nil {
		n, terr := NormalizeTags(*newTags)
		if terr != nil {
			return store.HistoryItem{}, false, terr
		}
		tags = &n
	}
	if x := expires; x != nil && (*x < 0 || (*x > 0 && *x <= now)) {
		return store.HistoryItem{}, false, fault.New(api.CodeInvalidArgument, "ExpiresAtMs must be 0 or in the future")
	}
	h.Writer.Lock()
	it, changed, _, err := h.db.UpdateHistory(id, expected, tags, expires, now)
	h.Writer.Unlock()
	if err != nil {
		return store.HistoryItem{}, false, StoreError(err)
	}
	if changed {
		h.hooks.OnChanged(id)
		h.hooks.OnObserver(plugin.EventUpdated, id)
	}
	return it, changed, nil
}

// Delete removes one record, surrenders retired blobs, and announces the deletion.
func (h *Records) Delete(id string, expected uint64) *fault.Error {
	if err := checkRevision(id, expected); err != nil {
		return err
	}
	h.Writer.Lock()
	_, err := h.remove([]Eviction{{ID: id}}, expected)
	h.Writer.Unlock()
	if err != nil {
		return err
	}
	h.hooks.OnChanged(id)
	h.hooks.OnObserver(plugin.EventDeleted, id)
	h.hooks.OnDeletedAudit(id)
	return nil
}

func (h *Records) ImportTags(names []string) error {
	if !h.hooks.MigrationMode {
		return fault.New(api.CodeInvalidState, "tag import requires an offline migration session")
	}
	tags, err := NormalizeTags(names)
	if err != nil {
		return err
	}
	h.Writer.Lock()
	defer h.Writer.Unlock()
	if err := h.db.ImportHistoryTags(tags); err != nil {
		return StoreError(err)
	}
	return nil
}

func (h *Records) Tags() ([]string, error) {
	h.Visibility.RLock()
	tags, serr := h.db.ListHistoryTags()
	h.Visibility.RUnlock()
	if serr != nil {
		return nil, StoreError(serr)
	}
	return slices.DeleteFunc(tags, func(tag string) bool { return tag == plugin.TagFavorite }), nil
}

func (h *Records) LookupImport(source, record string) (string, bool, *fault.Error) {
	id, known, err := h.db.LookupHistoryImport(source, record)
	if err != nil {
		return "", false, StoreError(err)
	}
	return id, known, nil
}

// Check idempotency before tags or content. Known entries consume no readers.
func (h *Records) CheckImportLocked(source, record string, created, updated int64) (string, bool, *fault.Error) {
	if source == "" || len(source) > 256 || record == "" || len(record) > 256 || created < 0 || updated < 0 {
		return "", false, fault.New(api.CodeInvalidArgument, "invalid history import metadata")
	}
	return h.LookupImport(source, record)
}

func (h *Records) ImportLocked(item *store.HistoryItem) *fault.Error {
	h.Index(item, h.MaxBytes)
	if _, _, err := h.db.InsertHistory(*item); err != nil {
		return StoreError(err)
	}
	h.refresh()
	return nil
}
