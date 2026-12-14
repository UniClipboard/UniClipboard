package engine

import (
	"context"
	"encoding/json"
	"io"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/usecase"
	"github.com/uniclipboard/unic/sourceapp"
)

// HistoryAnnotationAsset describes one binary attachment owned by an annotation.
type HistoryAnnotationAsset struct {
	Key  string `json:"key"`
	MIME string `json:"mime"`
	Size int64  `json:"size"`
}

// HistoryAnnotation is one persisted derived annotation for a history record.
// Annotations are local-only, ordered by configured plugin priority, and never
// included in ordinary ListHistory metadata responses.
type HistoryAnnotation struct {
	PluginID      PluginID                 `json:"plugin_id"`
	Type          string                   `json:"type"`
	PluginVersion string                   `json:"plugin_version"`
	Payload       json.RawMessage          `json:"payload"`
	Assets        []HistoryAnnotationAsset `json:"assets,omitempty"`
	UpdatedAtMs   int64                    `json:"updated_at_ms"`
}

// HistoryEnrichRequest requests high-priority on-demand or manual enrichment
// for an existing persisted history record.
type HistoryEnrichRequest struct {
	HistoryID HistoryID `json:"history_id"`
	PluginID  PluginID  `json:"plugin_id,omitempty"`
	Force     bool      `json:"force,omitempty"`
}

// ApplyHistoryRequest names a record to write to the system clipboard, with
// the observation position the host last reported (as for BeginApply).
type ApplyHistoryRequest struct {
	// UserRestore distinguishes explicit history restoration from Action application.
	UserRestore      bool
	HistoryID        HistoryID
	ExpectedEpoch    string
	ExpectedSequence uint64
}

// HistoryImportRequest is one immutable record from a local archive. Source
// and RecordID must be opaque identifiers, never paths or user content.
// Import is offline, durable, idempotent, and never invokes processors or sync.
type HistoryImportRequest struct {
	Source, RecordID         string
	CreatedAtMs, UpdatedAtMs int64
	Tags                     []string
	Content                  ContentInput
}

type HistoryImportResult struct {
	HistoryID       HistoryID `json:"history_id"`
	AlreadyImported bool      `json:"already_imported"`
}

// Search is an explicit, bounded content read. Ordinary history DTOs remain metadata-only.
type HistorySearchType string

type HistoryTagMatch string

type HistorySearchSort string

const (
	HistorySearchSortCreatedAt = HistorySearchSort(history.CreatedAt)
	HistorySearchSortRecentUse = HistorySearchSort(history.RecentUse)
)

type HistorySearchSource struct {
	Kind     string   `json:"kind"`
	DeviceID DeviceID `json:"device_id,omitempty"`
}

type HistorySearchQuery struct {
	TextTerms       []string              `json:"text_terms,omitempty"`
	Types           []HistorySearchType   `json:"types,omitempty"`
	Tags            []string              `json:"tags,omitempty"`
	TagMatch        HistoryTagMatch       `json:"tag_match,omitempty"`
	Sources         []HistorySearchSource `json:"sources,omitempty"`
	Extensions      []string              `json:"extensions,omitempty"`
	CreatedFromMs   int64                 `json:"created_from_ms,omitempty"`
	CreatedBeforeMs int64                 `json:"created_before_ms,omitempty"`
	Sort            HistorySearchSort     `json:"sort,omitempty"`
}

type HistorySearchRequest struct {
	Query  HistorySearchQuery `json:"query"`
	Cursor string             `json:"cursor,omitempty"`
	Limit  int                `json:"limit,omitempty"`
}

type HistorySearchRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type HistorySearchPreview struct {
	Text       string               `json:"text"`
	Highlights []HistorySearchRange `json:"highlights"`
	MatchKind  string               `json:"match_kind,omitempty"`
}

type HistorySearchHit struct {
	Item    HistoryItem          `json:"item"`
	Preview HistorySearchPreview `json:"preview"`
}

type HistorySearchPage struct {
	Hits            []HistorySearchHit `json:"hits"`
	NextCursor      string             `json:"next_cursor,omitempty"`
	HistoryRevision uint64             `json:"history_revision,string"`
	EvaluatedAtMs   int64              `json:"evaluated_at_ms"`
	IndexIncomplete bool               `json:"index_incomplete,omitempty"`
}

type HistorySearchCandidatesRequest struct {
	Field  string `json:"field"`
	Prefix string `json:"prefix,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type HistorySearchCandidate struct {
	Value  string               `json:"value"`
	Label  string               `json:"label"`
	Source *HistorySearchSource `json:"source,omitempty"`
}

type HistorySearchCandidatesPage struct {
	Candidates      []HistorySearchCandidate `json:"candidates"`
	NextCursor      string                   `json:"next_cursor,omitempty"`
	HistoryRevision uint64                   `json:"history_revision,string"`
	EvaluatedAtMs   int64                    `json:"evaluated_at_ms"`
}

type HistorySearchCountsRequest struct {
	Queries []HistorySearchQuery `json:"queries"`
}

type HistorySearchCounts struct {
	Counts          []uint64 `json:"counts"`
	HistoryRevision uint64   `json:"history_revision,string"`
	EvaluatedAtMs   int64    `json:"evaluated_at_ms"`
}

type HistoryKind string

type HistoryOriginKind string

type HistorySyncState string

const (
	HistoryDirectory          = HistoryKind(history.Directory)
	HistoryDirectoryReference = HistoryKind(history.DirectoryReference)
	HistoryText               = HistoryKind(history.Text)
	HistoryImage              = HistoryKind(history.Image)
	HistoryFiles              = HistoryKind(history.Files)
	OriginKindLocalSystem     = HistoryOriginKind(history.LocalSystem)
	OriginKindRemoteDevice    = HistoryOriginKind(history.RemoteDevice)
	OriginKindAction          = HistoryOriginKind(history.Action)
	OriginKindExplicit        = HistoryOriginKind(history.Explicit)
	OriginKindExternal        = HistoryOriginKind(history.External)
	OriginKindMigration       = HistoryOriginKind(history.Migration)
	HistorySyncNotRequested   = HistorySyncState(delivery.HistorySyncNotRequested)
	HistorySyncPending        = HistorySyncState(delivery.HistorySyncPending)
	HistorySyncSent           = HistorySyncState(delivery.HistorySyncSent)
	HistorySyncPartial        = HistorySyncState(delivery.HistorySyncPartial)
	HistorySyncFailed         = HistorySyncState(delivery.HistorySyncFailed)
	HistorySyncInterrupted    = HistorySyncState(delivery.HistorySyncInterrupted)
)

type HistoryOrigin struct {
	Kind     HistoryOriginKind `json:"kind"`
	DeviceID DeviceID          `json:"device_id,omitempty"`
	PluginID PluginID          `json:"plugin_id,omitempty"`
}

type HistoryPartSummary struct {
	Available bool     `json:"available"`
	Kind      PartKind `json:"kind"`
	MIME      string   `json:"mime,omitempty"`
	Size      int64    `json:"size"`
}

// HistoryBackendSyncState is one backend's part in a record's sync. State is
// about the targets actually tried; Disposition is the decision taken at
// commit; ErrorCode a stable failure class. Nothing here says the other side
// received or applied anything.
type HistoryBackendSyncState struct {
	BackendID   PluginID           `json:"backend_id"`
	State       HistorySyncState   `json:"state"`
	Disposition BackendDisposition `json:"disposition"`
	ErrorCode   Code               `json:"error_code,omitempty"`
}

// HistoryTargetSyncState is the persisted delivery summary for one target
// device or channel on a history record. It omits transient byte progress,
// addresses, tokens, filenames, and content.
type HistoryTargetSyncState struct {
	BackendID      PluginID       `json:"backend_id"`
	TargetKind     SyncTargetKind `json:"target_kind"`
	TargetID       string         `json:"target_id"`
	PeerID         DeviceID       `json:"peer_id,omitempty"`
	State          TargetState    `json:"state"`
	ReceiptStage   ReceiptStage   `json:"receipt_stage,omitempty"`
	TransportRoute TransportRoute `json:"transport_route,omitempty"`
	ErrorCode      Code           `json:"error_code,omitempty"`
	UpdatedAtMs    int64          `json:"updated_at_ms,omitempty"`
}

type HistoryItem struct {
	ID                HistoryID              `json:"id"`
	Revision          uint64                 `json:"revision,string"`
	Kind              HistoryKind            `json:"kind"`
	Origin            HistoryOrigin          `json:"origin"`
	SourceApplication *sourceapp.Application `json:"source_application,omitempty"`
	CreatedAtMs       int64                  `json:"created_at_ms"`
	UpdatedAtMs       int64                  `json:"updated_at_ms"`
	LastUsedAtMs      int64                  `json:"last_used_at_ms,omitempty"`
	ExpiresAtMs       int64                  `json:"expires_at_ms"`
	Tags              []string               `json:"tags"`
	Parts             []HistoryPartSummary   `json:"parts"`
	TotalBytes        int64                  `json:"total_bytes"`
	SyncState         HistorySyncState       `json:"sync_state"`
	// BackendSyncStates is sorted by BackendID; empty when nothing was tried.
	BackendSyncStates []HistoryBackendSyncState `json:"backend_sync_states"`
	// SyncTargets is sorted by (BackendID, TargetKind, TargetID); empty when no
	// per-target delivery summary has been recorded.
	SyncTargets []HistoryTargetSyncState `json:"sync_targets"`
}

type HistoryFilter struct {
	Kinds           []HistoryKind
	Tags            []string
	OriginKinds     []HistoryOriginKind
	DeviceID        DeviceID
	CreatedFromMs   int64
	CreatedBeforeMs int64
}

type ListHistoryRequest struct {
	Limit  int // 0: 50; 1..200
	Cursor string
	Filter HistoryFilter
}

type HistoryPage struct {
	Items           []HistoryItem `json:"items"`
	NextCursor      string        `json:"next_cursor,omitempty"`
	HistoryRevision uint64        `json:"history_revision,string"`
}

type UpdateItemRequest struct {
	ID               HistoryID
	ExpectedRevision uint64
	Tags             *[]string
	ExpiresAtMs      *int64
}

type DeleteItemRequest struct {
	ID               HistoryID
	ExpectedRevision uint64
}

// HistoryOptions sets the storage budget at New. Cleanup rules are live Settings.
type HistoryOptions struct {
	MaxBytes int64 // optional additional history-only ceiling; defaults to ResourcePolicy.MaxStoredBytes
}

// GetHistoryAnnotations returns persisted derived annotations for an existing,
// non-expired history record, ordered by configured plugin priority.
func (e *Engine) GetHistoryAnnotations(ctx context.Context, id HistoryID) ([]HistoryAnnotation, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return nil, publicError(gerr)
	}
	defer release()
	result, err := e.hist.ListAnnotations(string(id), e.node.EnricherPriority())
	return convertList(result, outHistoryAnnotation), publicError(err)
}

// OpenHistoryAnnotationAsset streams one persisted annotation binary asset while
// holding a blob reference against concurrent deletion.
func (e *Engine) OpenHistoryAnnotationAsset(ctx context.Context, id HistoryID, pluginID PluginID, annType, assetKey string) (io.ReadCloser, HistoryAnnotationAsset, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return nil, HistoryAnnotationAsset{}, publicError(gerr)
	}
	defer release()
	result, extra, err := e.hist.OpenAnnotationAsset(string(id), ids.Plugin(pluginID), annType, assetKey)
	return result, HistoryAnnotationAsset(extra), publicError(err)
}

// EnrichHistory schedules high-priority on-demand or manual enrichment for an
// existing persisted history record.
func (e *Engine) EnrichHistory(ctx context.Context, req HistoryEnrichRequest) error {
	return publicError(e.instance().EnrichHistory(ctx, inHistoryEnrichRequest(req)))
}

func (e *Engine) GetItem(ctx context.Context, id HistoryID) (HistoryItem, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return HistoryItem{}, publicError(gerr)
	}
	defer release()
	it, err := e.hist.Metadata(string(id))
	if err != nil {
		return HistoryItem{}, publicError(err)
	}
	return outHistoryItem(e.hist.ProjectItem(it)), nil
}

func (e *Engine) ListHistory(ctx context.Context, req ListHistoryRequest) (HistoryPage, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return HistoryPage{}, publicError(gerr)
	}
	defer release()
	items, err := inHistoryFilter(req.Filter).List(e.hist, req.Cursor, req.Limit)
	if err != nil {
		return HistoryPage{}, publicError(err)
	}
	page := HistoryPage{Items: make([]HistoryItem, len(items.Items)), NextCursor: items.NextCursor, HistoryRevision: items.Revision}
	for i, it := range items.Items {
		page.Items[i] = outHistoryItem(e.hist.ProjectItem(it))
	}
	return page, nil
}

// RetainHistoryContent opens a record's content for reading and returns a
// lease on it. The content keeps its blobs alive until released, even if the
// record is deleted meanwhile.
func (e *Engine) RetainHistoryContent(ctx context.Context, id HistoryID) (ContentHandle, error) {
	return e.retainHistory(ctx, id, false)
}

// RetainHistoryForSend retains a record's content unless its processors prohibited sync.
func (e *Engine) RetainHistoryForSend(ctx context.Context, id HistoryID) (ContentHandle, error) {
	return e.retainHistory(ctx, id, true)
}

func (e *Engine) retainHistory(ctx context.Context, id HistoryID, forSend bool) (ContentHandle, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return ContentHandle{}, publicError(gerr)
	}
	defer release()
	handle, err := e.hist.RetainContent(string(id), forSend)
	return outContentHandle(handle), publicError(err)
}

// BeginApplyHistory starts writing a stored record to the host clipboard. It
// shares BeginApply's single slot, host-ability and observation checks and the
// ReportApplyResult protocol, but needs neither network nor enabled sync nor
// trust in the original device: the record is already local. It never reruns
// processors, creates history or syncs.
func (e *Engine) BeginApplyHistory(ctx context.Context, req ApplyHistoryRequest) (ApplyTicket, error) {
	result, err := e.clip.BeginApplyHistory(ctx, inApplyHistoryRequest(req))
	return outApplyTicket(result), publicError(err)
}

// UpdateItem changes tags and/or expiry of a record when ExpectedRevision
// matches. Content is immutable. Setting the values it already has succeeds
// without a new revision or event.
func (e *Engine) UpdateItem(ctx context.Context, req UpdateItemRequest) (HistoryItem, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return HistoryItem{}, publicError(gerr)
	}
	defer release()
	it, _, err := e.hist.Update(string(req.ID), req.ExpectedRevision, req.Tags, req.ExpiresAtMs)
	if err != nil {
		return HistoryItem{}, publicError(err)
	}
	return outHistoryItem(e.hist.ProjectItem(it)), nil
}

// DeleteItem removes a record. Readers, leases and applications that already
// hold its content keep it until they finish; new requests get not_found.
func (e *Engine) DeleteItem(ctx context.Context, req DeleteItemRequest) error {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return publicError(gerr)
	}
	defer release()
	return publicError(e.hist.Delete(string(req.ID), req.ExpectedRevision))
}

func (e *Engine) LookupHistoryImport(ctx context.Context, source, record string) (HistoryID, bool, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return "", false, publicError(gerr)
	}
	defer release()
	result, extra, err := e.hist.LookupImport(source, record)
	return HistoryID(result), extra, publicError(err)
}

func (e *Engine) ImportHistory(ctx context.Context, req HistoryImportRequest) (HistoryImportResult, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return HistoryImportResult{}, publicError(gerr)
	}
	defer release()
	result, err := e.hist.Import(ctx, history.ImportRequest{
		Source: req.Source, RecordID: req.RecordID,
		CreatedAtMs: req.CreatedAtMs, UpdatedAtMs: req.UpdatedAtMs,
		Tags: req.Tags, Content: inContentInput(req.Content),
	})
	return HistoryImportResult{HistoryID: HistoryID(result.HistoryID), AlreadyImported: result.AlreadyImported}, publicError(err)
}

// ImportHistoryTags preserves definitions even when no recoverable history
// currently refers to them. Existing associations are never changed.
func (e *Engine) ImportHistoryTags(ctx context.Context, names []string) error {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return publicError(gerr)
	}
	defer release()
	return publicError(e.hist.ImportTags(names))
}

func (e *Engine) ListHistoryTags(ctx context.Context) ([]string, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, publicError(gerr)
	}
	defer release()
	result, err := e.hist.Tags()
	return result, publicError(err)
}

func (e *Engine) SearchHistory(ctx context.Context, req HistorySearchRequest) (HistorySearchPage, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return HistorySearchPage{}, publicError(gerr)
	}
	defer release()
	matches, failure := inHistorySearchQuery(req.Query).Search(ctx, e.hist, req.Cursor, req.Limit)
	if failure != nil {
		return HistorySearchPage{}, publicError(failure)
	}
	page := HistorySearchPage{
		Hits: make([]HistorySearchHit, len(matches.Items)), NextCursor: matches.NextCursor,
		HistoryRevision: matches.Revision, EvaluatedAtMs: matches.EvaluatedAtMs, IndexIncomplete: matches.IndexIncomplete,
	}
	for i, hit := range matches.Items {
		page.Hits[i] = HistorySearchHit{Item: outHistoryItem(e.hist.ProjectItem(hit.Item)), Preview: outHistorySearchPreview(matches.Preview(hit))}
	}
	return page, nil
}

func (e *Engine) CountHistorySearches(ctx context.Context, req HistorySearchCountsRequest) (HistorySearchCounts, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return HistorySearchCounts{}, publicError(gerr)
	}
	defer release()
	result, err := history.Count(ctx, e.hist, convertList(req.Queries, inHistorySearchQuery))
	return HistorySearchCounts(result), publicError(err)
}

func (e *Engine) ListHistorySearchCandidates(ctx context.Context, req HistorySearchCandidatesRequest) (HistorySearchCandidatesPage, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return HistorySearchCandidatesPage{}, publicError(gerr)
	}
	defer release()
	values, failure := e.hist.Candidates(ctx, history.CandidatesRequest(req))
	if failure != nil {
		return HistorySearchCandidatesPage{}, publicError(failure)
	}
	page := HistorySearchCandidatesPage{
		Candidates:      make([]HistorySearchCandidate, len(values.Items)),
		HistoryRevision: values.Revision, EvaluatedAtMs: values.EvaluatedAtMs, NextCursor: values.NextCursor,
	}
	for i, v := range values.Items {
		c := HistorySearchCandidate{Value: v.Value, Label: v.Label}
		if v.Kind != "" {
			c.Source = &HistorySearchSource{Kind: v.Kind, DeviceID: DeviceID(v.DeviceID)}
		}
		page.Candidates[i] = c
	}
	return page, nil
}

func inApplyHistoryRequest(v ApplyHistoryRequest) clipboard.ApplyHistoryRequest {
	return clipboard.ApplyHistoryRequest{UserRestore: v.UserRestore, HistoryID: ids.History(v.HistoryID), ExpectedEpoch: v.ExpectedEpoch, ExpectedSequence: v.ExpectedSequence}
}

func inHistoryEnrichRequest(v HistoryEnrichRequest) usecase.HistoryEnrichRequest {
	return usecase.HistoryEnrichRequest{HistoryID: usecase.HistoryID(v.HistoryID), PluginID: ids.Plugin(v.PluginID), Force: v.Force}
}

func inHistoryFilter(v HistoryFilter) history.Filter[ids.Device] {
	return history.Filter[ids.Device]{
		Kinds:           values[history.Kind](v.Kinds),
		Tags:            v.Tags,
		OriginKinds:     values[history.OriginKind](v.OriginKinds),
		DeviceID:        ids.Device(v.DeviceID),
		CreatedFromMs:   v.CreatedFromMs,
		CreatedBeforeMs: v.CreatedBeforeMs,
	}
}

func inHistorySearchQuery(v HistorySearchQuery) history.Query[ids.Device] {
	return history.Query[ids.Device]{
		TextTerms: v.TextTerms,
		Types:     values[history.SearchType](v.Types),
		Tags:      v.Tags,
		TagMatch:  history.TagMatch(v.TagMatch),
		Sources: convertList(v.Sources, func(s HistorySearchSource) history.Source[ids.Device] {
			return history.Source[ids.Device]{Kind: s.Kind, DeviceID: ids.Device(s.DeviceID)}
		}),
		Extensions:      v.Extensions,
		CreatedFromMs:   v.CreatedFromMs,
		CreatedBeforeMs: v.CreatedBeforeMs,
		Sort:            history.Sort(v.Sort),
	}
}

func outHistoryAnnotation(v history.Annotation) HistoryAnnotation {
	return HistoryAnnotation{
		PluginID:      PluginID(v.PluginID),
		Type:          v.Type,
		PluginVersion: v.PluginVersion,
		Payload:       v.Payload,
		Assets:        convertList(v.Assets, func(v history.AnnotationAsset) HistoryAnnotationAsset { return HistoryAnnotationAsset(v) }),
		UpdatedAtMs:   v.UpdatedAtMs,
	}
}

func outHistoryBackendSyncState(v history.BackendSyncState) HistoryBackendSyncState {
	return HistoryBackendSyncState{BackendID: PluginID(v.BackendID), State: HistorySyncState(v.State), Disposition: BackendDisposition(v.Disposition), ErrorCode: Code(v.ErrorCode)}
}

func outHistoryItem(v history.Item) HistoryItem {
	return HistoryItem{
		ID:                HistoryID(v.ID),
		Revision:          v.Revision,
		Kind:              HistoryKind(v.Kind),
		Origin:            HistoryOrigin{Kind: HistoryOriginKind(v.Origin.Kind), DeviceID: DeviceID(v.Origin.DeviceID), PluginID: PluginID(v.Origin.PluginID)},
		SourceApplication: v.SourceApplication,
		CreatedAtMs:       v.CreatedAtMs,
		UpdatedAtMs:       v.UpdatedAtMs,
		LastUsedAtMs:      v.LastUsedAtMs,
		ExpiresAtMs:       v.ExpiresAtMs,
		Tags:              v.Tags,
		Parts: convertList(v.Parts, func(p history.PartSummary) HistoryPartSummary {
			return HistoryPartSummary{Available: p.Available, Kind: PartKind(p.Kind), MIME: p.MIME, Size: p.Size}
		}),
		TotalBytes:        v.TotalBytes,
		SyncState:         HistorySyncState(v.SyncState),
		BackendSyncStates: convertList(v.BackendSyncStates, outHistoryBackendSyncState),
		SyncTargets:       convertList(v.SyncTargets, outHistoryTargetSyncState),
	}
}

func outHistorySearchPreview(v history.Preview) HistorySearchPreview {
	return HistorySearchPreview{Text: v.Text, Highlights: convertList(v.Highlights, func(r history.Range) HistorySearchRange { return HistorySearchRange(r) }), MatchKind: v.MatchKind}
}

func outHistoryTargetSyncState(v history.TargetSyncState) HistoryTargetSyncState {
	return HistoryTargetSyncState{
		BackendID:      PluginID(v.BackendID),
		TargetKind:     SyncTargetKind(v.TargetKind),
		TargetID:       v.TargetID,
		PeerID:         DeviceID(v.PeerID),
		State:          TargetState(v.State),
		ReceiptStage:   ReceiptStage(v.ReceiptStage),
		TransportRoute: TransportRoute(v.TransportRoute),
		ErrorCode:      Code(v.ErrorCode),
		UpdatedAtMs:    v.UpdatedAtMs,
	}
}
