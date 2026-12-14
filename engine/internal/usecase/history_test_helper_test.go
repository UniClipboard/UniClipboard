package usecase

import (
	"context"
	"io"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/sourceapp"
)

// Test-only adapters for legacy white-box tests in package usecase.
// Production SDK entry points call engine.Engine -> content.Store / history.Records directly.

type (
	HistoryAnnotation              = history.Annotation
	HistoryAnnotationAsset         = history.AnnotationAsset
	HistoryFilter                  = history.Filter[ids.Device]
	HistorySearchType              = history.SearchType
	HistoryTagMatch                = history.TagMatch
	HistorySearchSort              = history.Sort
	HistorySearchSource            = history.Source[ids.Device]
	HistorySearchQuery             = history.Query[ids.Device]
	HistorySearchRange             = history.Range
	HistorySearchPreview           = history.Preview
	HistorySearchCandidatesRequest = history.CandidatesRequest
	HistorySearchCounts            = history.Counts
)

const (
	HistorySearchSortCreatedAt = history.CreatedAt
	HistorySearchSortRecentUse = history.RecentUse
)

type HistoryOrigin struct {
	Kind     HistoryOriginKind
	DeviceID ids.Device
	PluginID ids.Plugin
}

type HistoryPartSummary struct {
	Available bool
	Kind      content.PartKind
	MIME      string
	Size      int64
}

type HistoryBackendSyncState struct {
	BackendID   ids.Plugin
	State       delivery.HistorySyncState
	Disposition delivery.BackendDisposition
	ErrorCode   fault.Code
}

type HistoryTargetSyncState struct {
	BackendID      ids.Plugin
	TargetKind     delivery.SyncTargetKind
	TargetID       string
	PeerID         ids.Device
	State          delivery.TargetState
	ReceiptStage   delivery.ReceiptStage
	TransportRoute delivery.TransportRoute
	ErrorCode      fault.Code
	UpdatedAtMs    int64
}

type HistoryItem struct {
	ID                HistoryID
	Revision          uint64
	Kind              HistoryKind
	Origin            HistoryOrigin
	SourceApplication *sourceapp.Application
	CreatedAtMs       int64
	UpdatedAtMs       int64
	LastUsedAtMs      int64
	ExpiresAtMs       int64
	Tags              []string
	Parts             []HistoryPartSummary
	TotalBytes        int64
	SyncState         delivery.HistorySyncState
	BackendSyncStates []HistoryBackendSyncState
	SyncTargets       []HistoryTargetSyncState
}

type ListHistoryRequest struct {
	Limit  int
	Cursor string
	Filter HistoryFilter
}

type HistoryPage struct {
	Items           []HistoryItem
	NextCursor      string
	HistoryRevision uint64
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

type HistoryImportRequest struct {
	Source, RecordID         string
	CreatedAtMs, UpdatedAtMs int64
	Tags                     []string
	Content                  content.Input
}

type HistoryImportResult struct {
	HistoryID       HistoryID
	AlreadyImported bool
}

type HistorySearchRequest struct {
	Query  HistorySearchQuery
	Cursor string
	Limit  int
}

type HistorySearchHit struct {
	Item    HistoryItem
	Preview HistorySearchPreview
}

type HistorySearchPage struct {
	Hits            []HistorySearchHit
	NextCursor      string
	HistoryRevision uint64
	EvaluatedAtMs   int64
	IndexIncomplete bool
}

type HistorySearchCandidate struct {
	Value  string
	Label  string
	Source *HistorySearchSource
}

type HistorySearchCandidatesPage struct {
	Candidates      []HistorySearchCandidate
	NextCursor      string
	HistoryRevision uint64
	EvaluatedAtMs   int64
}

type HistorySearchCountsRequest struct {
	Queries []HistorySearchQuery
}

func testHistoryItem(v history.Item) HistoryItem {
	out := HistoryItem{
		ID: HistoryID(v.ID), Revision: v.Revision, Kind: v.Kind,
		Origin:            HistoryOrigin{Kind: v.Origin.Kind, DeviceID: v.Origin.DeviceID, PluginID: v.Origin.PluginID},
		SourceApplication: v.SourceApplication,
		CreatedAtMs:       v.CreatedAtMs, UpdatedAtMs: v.UpdatedAtMs, LastUsedAtMs: v.LastUsedAtMs, ExpiresAtMs: v.ExpiresAtMs,
		Tags: v.Tags, TotalBytes: v.TotalBytes, SyncState: delivery.HistorySyncState(v.SyncState),
		Parts:             make([]HistoryPartSummary, len(v.Parts)),
		BackendSyncStates: make([]HistoryBackendSyncState, len(v.BackendSyncStates)),
		SyncTargets:       make([]HistoryTargetSyncState, len(v.SyncTargets)),
	}
	for i, p := range v.Parts {
		out.Parts[i] = HistoryPartSummary{Available: p.Available, Kind: p.Kind, MIME: p.MIME, Size: p.Size}
	}
	for i, b := range v.BackendSyncStates {
		out.BackendSyncStates[i] = HistoryBackendSyncState{
			BackendID: b.BackendID, State: delivery.HistorySyncState(b.State),
			Disposition: delivery.BackendDisposition(b.Disposition), ErrorCode: b.ErrorCode,
		}
	}
	for i, t := range v.SyncTargets {
		out.SyncTargets[i] = HistoryTargetSyncState{
			BackendID: t.BackendID, TargetKind: delivery.SyncTargetKind(t.TargetKind),
			TargetID: t.TargetID, PeerID: t.PeerID, State: delivery.TargetState(t.State),
			ReceiptStage: delivery.ReceiptStage(t.ReceiptStage), TransportRoute: delivery.TransportRoute(t.TransportRoute),
			ErrorCode: t.ErrorCode, UpdatedAtMs: t.UpdatedAtMs,
		}
	}
	return out
}

func errOrNil(err *fault.Error) error {
	if err == nil {
		return nil
	}
	return err
}

func (e *Node) RetainContent(ctx context.Context, id content.ID) (content.Handle, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return content.Handle{}, gerr
	}
	defer release()
	return e.cs.Retain(id)
}

func (e *Node) ReleaseContent(ctx context.Context, lease content.LeaseID) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitLeaseRelease)
	if gerr != nil {
		return gerr
	}
	defer release()
	return e.cs.Release(lease)
}

func (e *Node) ReadContent(ctx context.Context, lease content.LeaseID, part content.PartID) (*content.Reader, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	return e.cs.Read(ctx, lease, part)
}

func (e *Node) LocalFilePath(ctx context.Context, lease content.LeaseID, part content.PartID) (string, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	path, err := e.cs.LocalFilePath(lease, part)
	return path, errOrNil(err)
}

func (e *Node) FileReference(ctx context.Context, lease content.LeaseID, part content.PartID) (string, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return "", err
	}
	defer release()
	ref, ferr := e.cs.FileReference(ctx, lease, part)
	return ref, errOrNil(ferr)
}

func (e *Node) DirectoryReferences(ctx context.Context, l content.LeaseID) ([]string, error) {
	refs, err := e.cs.DirectoryReferences(ctx, l)
	return refs, errOrNil(err)
}

func (e *Node) DirectoryPaths(ctx context.Context, lease content.LeaseID) ([]string, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	return e.cs.Paths(ctx, lease, e.opts.DataDir, e.evictHistory)
}

func (e *Node) ListHistoryFolder(ctx context.Context, id HistoryID, limit int) ([]content.FolderEntry, bool, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return nil, false, gerr
	}
	defer release()
	return e.hist.ListFolder(ctx, string(id), limit)
}

func (e *Node) GetItem(ctx context.Context, id HistoryID) (HistoryItem, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return HistoryItem{}, gerr
	}
	defer release()
	it, err := e.hist.Metadata(string(id))
	if err != nil {
		return HistoryItem{}, err
	}
	return testHistoryItem(e.hist.ProjectItem(it)), nil
}

func (e *Node) ListHistory(ctx context.Context, req ListHistoryRequest) (HistoryPage, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return HistoryPage{}, gerr
	}
	defer release()
	items, err := req.Filter.List(e.hist, req.Cursor, req.Limit)
	if err != nil {
		return HistoryPage{}, err
	}
	page := HistoryPage{Items: make([]HistoryItem, len(items.Items)), NextCursor: items.NextCursor, HistoryRevision: items.Revision}
	for i, it := range items.Items {
		page.Items[i] = testHistoryItem(e.hist.ProjectItem(it))
	}
	return page, nil
}

func (e *Node) RetainHistoryContent(ctx context.Context, id HistoryID) (content.Handle, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return content.Handle{}, gerr
	}
	defer release()
	h, err := e.hist.RetainContent(string(id), false)
	return h, errOrNil(err)
}

func (e *Node) RetainHistoryForSend(ctx context.Context, id HistoryID) (content.Handle, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return content.Handle{}, gerr
	}
	defer release()
	h, err := e.hist.RetainContent(string(id), true)
	return h, errOrNil(err)
}

func (e *Node) UpdateItem(ctx context.Context, req UpdateItemRequest) (HistoryItem, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return HistoryItem{}, gerr
	}
	defer release()
	it, _, err := e.hist.Update(string(req.ID), req.ExpectedRevision, req.Tags, req.ExpiresAtMs)
	if err != nil {
		return HistoryItem{}, err
	}
	return testHistoryItem(e.hist.ProjectItem(it)), nil
}

func (e *Node) DeleteItem(ctx context.Context, req DeleteItemRequest) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	return errOrNil(e.hist.Delete(string(req.ID), req.ExpectedRevision))
}

func (e *Node) LookupHistoryImport(ctx context.Context, source, record string) (HistoryID, bool, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return "", false, err
	}
	defer release()
	id, known, serr := e.hist.LookupImport(source, record)
	return HistoryID(id), known, errOrNil(serr)
}

func (e *Node) ImportHistory(ctx context.Context, req HistoryImportRequest) (HistoryImportResult, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if err != nil {
		return HistoryImportResult{}, err
	}
	defer release()
	res, ferr := e.hist.Import(ctx, history.ImportRequest{
		Source: req.Source, RecordID: req.RecordID,
		CreatedAtMs: req.CreatedAtMs, UpdatedAtMs: req.UpdatedAtMs,
		Tags: req.Tags, Content: req.Content,
	})
	return HistoryImportResult{HistoryID: HistoryID(res.HistoryID), AlreadyImported: res.AlreadyImported}, errOrNil(ferr)
}

func (e *Node) ImportHistoryTags(ctx context.Context, names []string) error {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if err != nil {
		return err
	}
	defer release()
	return e.hist.ImportTags(names)
}

func (e *Node) ListHistoryTags(ctx context.Context) ([]string, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return nil, err
	}
	defer release()
	return e.hist.Tags()
}

func (e *Node) SearchHistory(ctx context.Context, req HistorySearchRequest) (HistorySearchPage, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if err != nil {
		return HistorySearchPage{}, err
	}
	defer release()
	matches, failure := req.Query.Search(ctx, e.hist, req.Cursor, req.Limit)
	if failure != nil {
		return HistorySearchPage{}, failure
	}
	page := HistorySearchPage{Hits: make([]HistorySearchHit, len(matches.Items)), NextCursor: matches.NextCursor,
		HistoryRevision: matches.Revision, EvaluatedAtMs: matches.EvaluatedAtMs, IndexIncomplete: matches.IndexIncomplete}
	for i, hit := range matches.Items {
		page.Hits[i] = HistorySearchHit{Item: testHistoryItem(e.hist.ProjectItem(hit.Item)), Preview: matches.Preview(hit)}
	}
	return page, nil
}

func (e *Node) CountHistorySearches(ctx context.Context, req HistorySearchCountsRequest) (HistorySearchCounts, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if err != nil {
		return HistorySearchCounts{}, err
	}
	defer release()
	return history.Count(ctx, e.hist, req.Queries)
}

func (e *Node) ListHistorySearchCandidates(ctx context.Context, req HistorySearchCandidatesRequest) (HistorySearchCandidatesPage, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if err != nil {
		return HistorySearchCandidatesPage{}, err
	}
	defer release()
	values, failure := e.hist.Candidates(ctx, req)
	if failure != nil {
		return HistorySearchCandidatesPage{}, failure
	}
	page := HistorySearchCandidatesPage{Candidates: make([]HistorySearchCandidate, len(values.Items)),
		HistoryRevision: values.Revision, EvaluatedAtMs: values.EvaluatedAtMs, NextCursor: values.NextCursor}
	for i, v := range values.Items {
		c := HistorySearchCandidate{Value: v.Value, Label: v.Label}
		if v.Kind != "" {
			c.Source = &HistorySearchSource{Kind: v.Kind, DeviceID: ids.Device(v.DeviceID)}
		}
		page.Candidates[i] = c
	}
	return page, nil
}

func (e *Node) GetHistoryAnnotations(ctx context.Context, id HistoryID) ([]HistoryAnnotation, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	anns, err := e.hist.ListAnnotations(string(id), e.EnricherPriority())
	return anns, errOrNil(err)
}

func (e *Node) OpenHistoryAnnotationAsset(ctx context.Context, id HistoryID, pluginID ids.Plugin, annType, assetKey string) (io.ReadCloser, HistoryAnnotationAsset, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return nil, HistoryAnnotationAsset{}, gerr
	}
	defer release()
	r, asset, err := e.hist.OpenAnnotationAsset(string(id), pluginID, annType, assetKey)
	return r, asset, errOrNil(err)
}
