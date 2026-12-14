package engine

import (
	"context"
	"encoding/json"
	"io"

	"github.com/uniclipboard/unic/engine/internal/delivery"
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
	HistorySearchSortCreatedAt = HistorySearchSort(usecase.HistorySearchSortCreatedAt)
	HistorySearchSortRecentUse = HistorySearchSort(usecase.HistorySearchSortRecentUse)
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
	HistoryDirectory          = HistoryKind(usecase.HistoryDirectory)
	HistoryDirectoryReference = HistoryKind(usecase.HistoryDirectoryReference)
	HistoryText               = HistoryKind(usecase.HistoryText)
	HistoryImage              = HistoryKind(usecase.HistoryImage)
	HistoryFiles              = HistoryKind(usecase.HistoryFiles)
	OriginKindLocalSystem     = HistoryOriginKind(usecase.OriginKindLocalSystem)
	OriginKindRemoteDevice    = HistoryOriginKind(usecase.OriginKindRemoteDevice)
	OriginKindAction          = HistoryOriginKind(usecase.OriginKindAction)
	OriginKindExplicit        = HistoryOriginKind(usecase.OriginKindExplicit)
	OriginKindExternal        = HistoryOriginKind(usecase.OriginKindExternal)
	OriginKindMigration       = HistoryOriginKind(usecase.OriginKindMigration)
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
	result, err := e.instance().GetHistoryAnnotations(ctx, usecase.HistoryID(id))
	return convertList(result, outHistoryAnnotation), publicError(err)
}

// OpenHistoryAnnotationAsset streams one persisted annotation binary asset while
// holding a blob reference against concurrent deletion.
func (e *Engine) OpenHistoryAnnotationAsset(ctx context.Context, id HistoryID, pluginID PluginID, annType, assetKey string) (io.ReadCloser, HistoryAnnotationAsset, error) {
	result, extra, err := e.instance().OpenHistoryAnnotationAsset(ctx, usecase.HistoryID(id), ids.Plugin(pluginID), annType, assetKey)
	return result, HistoryAnnotationAsset(extra), publicError(err)
}

// EnrichHistory schedules high-priority on-demand or manual enrichment for an
// existing persisted history record.
func (e *Engine) EnrichHistory(ctx context.Context, req HistoryEnrichRequest) error {
	return publicError(e.instance().EnrichHistory(ctx, inHistoryEnrichRequest(req)))
}

func (e *Engine) GetItem(ctx context.Context, id HistoryID) (HistoryItem, error) {
	result, err := e.instance().GetItem(ctx, usecase.HistoryID(id))
	return outHistoryItem(result), publicError(err)
}

func (e *Engine) ListHistory(ctx context.Context, req ListHistoryRequest) (HistoryPage, error) {
	result, err := e.instance().ListHistory(ctx, inListHistoryRequest(req))
	return outHistoryPage(result), publicError(err)
}

// RetainHistoryContent opens a record's content for reading and returns a
// lease on it. The content keeps its blobs alive until released, even if the
// record is deleted meanwhile.
func (e *Engine) RetainHistoryContent(ctx context.Context, id HistoryID) (ContentHandle, error) {
	result, err := e.instance().RetainHistoryContent(ctx, usecase.HistoryID(id))
	return outContentHandle(result), publicError(err)
}

// RetainHistoryForSend retains a record's content unless its processors prohibited sync.
func (e *Engine) RetainHistoryForSend(ctx context.Context, id HistoryID) (ContentHandle, error) {
	result, err := e.instance().RetainHistoryForSend(ctx, usecase.HistoryID(id))
	return outContentHandle(result), publicError(err)
}

// BeginApplyHistory starts writing a stored record to the host clipboard. It
// shares BeginApply's single slot, host-ability and observation checks and the
// ReportApplyResult protocol, but needs neither network nor enabled sync nor
// trust in the original device: the record is already local. It never reruns
// processors, creates history or syncs.
func (e *Engine) BeginApplyHistory(ctx context.Context, req ApplyHistoryRequest) (ApplyTicket, error) {
	result, err := e.instance().BeginApplyHistory(ctx, inApplyHistoryRequest(req))
	return outApplyTicket(result), publicError(err)
}

// UpdateItem changes tags and/or expiry of a record when ExpectedRevision
// matches. Content is immutable. Setting the values it already has succeeds
// without a new revision or event.
func (e *Engine) UpdateItem(ctx context.Context, req UpdateItemRequest) (HistoryItem, error) {
	result, err := e.instance().UpdateItem(ctx, inUpdateItemRequest(req))
	return outHistoryItem(result), publicError(err)
}

// DeleteItem removes a record. Readers, leases and applications that already
// hold its content keep it until they finish; new requests get not_found.
func (e *Engine) DeleteItem(ctx context.Context, req DeleteItemRequest) error {
	return publicError(e.instance().DeleteItem(ctx, inDeleteItemRequest(req)))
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
	result, err := e.instance().ImportHistory(ctx, inHistoryImportRequest(req))
	return outHistoryImportResult(result), publicError(err)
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
	result, err := e.instance().SearchHistory(ctx, inHistorySearchRequest(req))
	return outHistorySearchPage(result), publicError(err)
}

func (e *Engine) CountHistorySearches(ctx context.Context, req HistorySearchCountsRequest) (HistorySearchCounts, error) {
	result, err := e.instance().CountHistorySearches(ctx, inHistorySearchCountsRequest(req))
	return HistorySearchCounts(result), publicError(err)
}

func (e *Engine) ListHistorySearchCandidates(ctx context.Context, req HistorySearchCandidatesRequest) (HistorySearchCandidatesPage, error) {
	result, err := e.instance().ListHistorySearchCandidates(ctx, usecase.HistorySearchCandidatesRequest(req))
	return outHistorySearchCandidatesPage(result), publicError(err)
}

func inApplyHistoryRequest(v ApplyHistoryRequest) usecase.ApplyHistoryRequest {
	return usecase.ApplyHistoryRequest{UserRestore: v.UserRestore, HistoryID: usecase.HistoryID(v.HistoryID), ExpectedEpoch: v.ExpectedEpoch, ExpectedSequence: v.ExpectedSequence}
}

func inDeleteItemRequest(v DeleteItemRequest) usecase.DeleteItemRequest {
	return usecase.DeleteItemRequest{ID: usecase.HistoryID(v.ID), ExpectedRevision: v.ExpectedRevision}
}

func inHistoryEnrichRequest(v HistoryEnrichRequest) usecase.HistoryEnrichRequest {
	return usecase.HistoryEnrichRequest{HistoryID: usecase.HistoryID(v.HistoryID), PluginID: ids.Plugin(v.PluginID), Force: v.Force}
}

func inHistoryFilter(v HistoryFilter) usecase.HistoryFilter {
	return usecase.HistoryFilter{
		Kinds:           values[usecase.HistoryKind](v.Kinds),
		Tags:            v.Tags,
		OriginKinds:     values[usecase.HistoryOriginKind](v.OriginKinds),
		DeviceID:        ids.Device(v.DeviceID),
		CreatedFromMs:   v.CreatedFromMs,
		CreatedBeforeMs: v.CreatedBeforeMs,
	}
}

func inHistoryImportRequest(v HistoryImportRequest) usecase.HistoryImportRequest {
	return usecase.HistoryImportRequest{
		Source:      v.Source,
		RecordID:    v.RecordID,
		CreatedAtMs: v.CreatedAtMs,
		UpdatedAtMs: v.UpdatedAtMs,
		Tags:        v.Tags,
		Content:     inContentInput(v.Content),
	}
}

func inHistorySearchCountsRequest(v HistorySearchCountsRequest) usecase.HistorySearchCountsRequest {
	return usecase.HistorySearchCountsRequest{Queries: convertList(v.Queries, inHistorySearchQuery)}
}

func inHistorySearchQuery(v HistorySearchQuery) usecase.HistorySearchQuery {
	return usecase.HistorySearchQuery{
		TextTerms:       v.TextTerms,
		Types:           values[usecase.HistorySearchType](v.Types),
		Tags:            v.Tags,
		TagMatch:        usecase.HistoryTagMatch(v.TagMatch),
		Sources:         convertList(v.Sources, inHistorySearchSource),
		Extensions:      v.Extensions,
		CreatedFromMs:   v.CreatedFromMs,
		CreatedBeforeMs: v.CreatedBeforeMs,
		Sort:            usecase.HistorySearchSort(v.Sort),
	}
}

func inHistorySearchRequest(v HistorySearchRequest) usecase.HistorySearchRequest {
	return usecase.HistorySearchRequest{Query: inHistorySearchQuery(v.Query), Cursor: v.Cursor, Limit: v.Limit}
}

func inHistorySearchSource(v HistorySearchSource) usecase.HistorySearchSource {
	return usecase.HistorySearchSource{Kind: v.Kind, DeviceID: ids.Device(v.DeviceID)}
}

func inListHistoryRequest(v ListHistoryRequest) usecase.ListHistoryRequest {
	return usecase.ListHistoryRequest{Limit: v.Limit, Cursor: v.Cursor, Filter: inHistoryFilter(v.Filter)}
}

func inUpdateItemRequest(v UpdateItemRequest) usecase.UpdateItemRequest {
	return usecase.UpdateItemRequest{ID: usecase.HistoryID(v.ID), ExpectedRevision: v.ExpectedRevision, Tags: v.Tags, ExpiresAtMs: v.ExpiresAtMs}
}

func outHistoryAnnotation(v usecase.HistoryAnnotation) HistoryAnnotation {
	return HistoryAnnotation{
		PluginID:      PluginID(v.PluginID),
		Type:          v.Type,
		PluginVersion: v.PluginVersion,
		Payload:       v.Payload,
		Assets:        convertList(v.Assets, func(v usecase.HistoryAnnotationAsset) HistoryAnnotationAsset { return HistoryAnnotationAsset(v) }),
		UpdatedAtMs:   v.UpdatedAtMs,
	}
}

func outHistoryBackendSyncState(v usecase.HistoryBackendSyncState) HistoryBackendSyncState {
	return HistoryBackendSyncState{BackendID: PluginID(v.BackendID), State: HistorySyncState(v.State), Disposition: BackendDisposition(v.Disposition), ErrorCode: Code(v.ErrorCode)}
}

func outHistoryImportResult(v usecase.HistoryImportResult) HistoryImportResult {
	return HistoryImportResult{HistoryID: HistoryID(v.HistoryID), AlreadyImported: v.AlreadyImported}
}

func outHistoryItem(v usecase.HistoryItem) HistoryItem {
	return HistoryItem{
		ID:                HistoryID(v.ID),
		Revision:          v.Revision,
		Kind:              HistoryKind(v.Kind),
		Origin:            outHistoryOrigin(v.Origin),
		SourceApplication: v.SourceApplication,
		CreatedAtMs:       v.CreatedAtMs,
		UpdatedAtMs:       v.UpdatedAtMs,
		LastUsedAtMs:      v.LastUsedAtMs,
		ExpiresAtMs:       v.ExpiresAtMs,
		Tags:              v.Tags,
		Parts:             convertList(v.Parts, outHistoryPartSummary),
		TotalBytes:        v.TotalBytes,
		SyncState:         HistorySyncState(v.SyncState),
		BackendSyncStates: convertList(v.BackendSyncStates, outHistoryBackendSyncState),
		SyncTargets:       convertList(v.SyncTargets, outHistoryTargetSyncState),
	}
}

func outHistoryOrigin(v usecase.HistoryOrigin) HistoryOrigin {
	return HistoryOrigin{Kind: HistoryOriginKind(v.Kind), DeviceID: DeviceID(v.DeviceID), PluginID: PluginID(v.PluginID)}
}

func outHistoryPage(v usecase.HistoryPage) HistoryPage {
	return HistoryPage{Items: convertList(v.Items, outHistoryItem), NextCursor: v.NextCursor, HistoryRevision: v.HistoryRevision}
}

func outHistoryPartSummary(v usecase.HistoryPartSummary) HistoryPartSummary {
	return HistoryPartSummary{Available: v.Available, Kind: PartKind(v.Kind), MIME: v.MIME, Size: v.Size}
}

func outHistorySearchCandidate(v usecase.HistorySearchCandidate) HistorySearchCandidate {
	return HistorySearchCandidate{Value: v.Value, Label: v.Label, Source: convertPtr(v.Source, outHistorySearchSource)}
}

func outHistorySearchCandidatesPage(v usecase.HistorySearchCandidatesPage) HistorySearchCandidatesPage {
	return HistorySearchCandidatesPage{Candidates: convertList(v.Candidates, outHistorySearchCandidate), NextCursor: v.NextCursor, HistoryRevision: v.HistoryRevision, EvaluatedAtMs: v.EvaluatedAtMs}
}

func outHistorySearchHit(v usecase.HistorySearchHit) HistorySearchHit {
	return HistorySearchHit{Item: outHistoryItem(v.Item), Preview: outHistorySearchPreview(v.Preview)}
}

func outHistorySearchPage(v usecase.HistorySearchPage) HistorySearchPage {
	return HistorySearchPage{
		Hits:            convertList(v.Hits, outHistorySearchHit),
		NextCursor:      v.NextCursor,
		HistoryRevision: v.HistoryRevision,
		EvaluatedAtMs:   v.EvaluatedAtMs,
		IndexIncomplete: v.IndexIncomplete,
	}
}

func outHistorySearchPreview(v usecase.HistorySearchPreview) HistorySearchPreview {
	return HistorySearchPreview{Text: v.Text, Highlights: convertList(v.Highlights, func(v usecase.HistorySearchRange) HistorySearchRange { return HistorySearchRange(v) }), MatchKind: v.MatchKind}
}

func outHistorySearchSource(v usecase.HistorySearchSource) HistorySearchSource {
	return HistorySearchSource{Kind: v.Kind, DeviceID: DeviceID(v.DeviceID)}
}

func outHistoryTargetSyncState(v usecase.HistoryTargetSyncState) HistoryTargetSyncState {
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
