package engine

import (
	"context"
	"io"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/history"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

// HistoryEnrichRequest requests high-priority on-demand or manual enrichment
// for an existing persisted history record.
type HistoryEnrichRequest struct {
	HistoryID api.HistoryID `json:"history_id"`
	PluginID  api.PluginID  `json:"plugin_id,omitempty"`
	Force     bool          `json:"force,omitempty"`
}

// ApplyHistoryRequest names a record to write to the system clipboard, with
// the observation position the host last reported (as for BeginApply).
type ApplyHistoryRequest struct {
	// UserRestore distinguishes explicit history restoration from Action application.
	UserRestore      bool
	HistoryID        api.HistoryID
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

type HistorySearchRequest struct {
	Query  api.HistorySearchQuery `json:"query"`
	Cursor string                 `json:"cursor,omitempty"`
	Limit  int                    `json:"limit,omitempty"`
}

type HistorySearchHit struct {
	Item    api.HistoryItem          `json:"item"`
	Preview api.HistorySearchPreview `json:"preview"`
}

type HistorySearchPage struct {
	Hits            []HistorySearchHit `json:"hits"`
	NextCursor      string             `json:"next_cursor,omitempty"`
	HistoryRevision uint64             `json:"history_revision,string"`
	EvaluatedAtMs   int64              `json:"evaluated_at_ms"`
	IndexIncomplete bool               `json:"index_incomplete,omitempty"`
}

type HistorySearchCandidate struct {
	Value  string                   `json:"value"`
	Label  string                   `json:"label"`
	Source *api.HistorySearchSource `json:"source,omitempty"`
}

type HistorySearchCandidatesPage struct {
	Candidates      []HistorySearchCandidate `json:"candidates"`
	NextCursor      string                   `json:"next_cursor,omitempty"`
	HistoryRevision uint64                   `json:"history_revision,string"`
	EvaluatedAtMs   int64                    `json:"evaluated_at_ms"`
}

type HistorySearchCountsRequest struct {
	Queries []api.HistorySearchQuery `json:"queries"`
}

type ListHistoryRequest struct {
	Limit  int // 0: 50; 1..200
	Cursor string
	Filter api.HistoryFilter
}

type HistoryPage struct {
	Items           []api.HistoryItem `json:"items"`
	NextCursor      string            `json:"next_cursor,omitempty"`
	HistoryRevision uint64            `json:"history_revision,string"`
}

type UpdateItemRequest struct {
	ID               api.HistoryID
	ExpectedRevision uint64
	Tags             *[]string
	ExpiresAtMs      *int64
}

type DeleteItemRequest struct {
	ID               api.HistoryID
	ExpectedRevision uint64
}

// GetHistoryAnnotations returns persisted derived annotations for an existing,
// non-expired history record, ordered by configured plugin priority.
func (e *Engine) GetHistoryAnnotations(ctx context.Context, id api.HistoryID) ([]api.HistoryAnnotation, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryContent, func() ([]api.HistoryAnnotation, error) {
		result, err := e.hist.ListAnnotations(string(id), e.plugs.EnricherPriority())
		return result, err
	})
}

// OpenHistoryAnnotationAsset streams one persisted annotation binary asset while
// holding a blob reference against concurrent deletion.
func (e *Engine) OpenHistoryAnnotationAsset(ctx context.Context, id api.HistoryID, pluginID api.PluginID, annType, assetKey string) (io.ReadCloser, api.HistoryAnnotationAsset, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return nil, api.HistoryAnnotationAsset{}, publicError(gerr)
	}
	defer release()
	result, extra, err := e.hist.OpenAnnotationAsset(string(id), pluginID, annType, assetKey)
	return result, extra, publicError(err)
}

// EnrichHistory schedules high-priority on-demand or manual enrichment for an
// existing persisted history record.
func (e *Engine) EnrichHistory(ctx context.Context, req HistoryEnrichRequest) error {
	return publicError(e.enrich.EnrichHistory(ctx, req.HistoryID, req.PluginID, req.Force))
}

func (e *Engine) GetItem(ctx context.Context, id api.HistoryID) (api.HistoryItem, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (api.HistoryItem, error) {
		it, err := e.hist.Metadata(string(id))
		if err != nil {
			return api.HistoryItem{}, err
		}
		return e.hist.ProjectItem(it), nil
	})
}

func (e *Engine) ListHistory(ctx context.Context, req ListHistoryRequest) (HistoryPage, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (HistoryPage, error) {
		items, err := e.hist.List(req.Filter, req.Cursor, req.Limit)
		if err != nil {
			return HistoryPage{}, err
		}
		return HistoryPage{
			Items:           convertList(items.Items, e.hist.ProjectItem),
			NextCursor:      items.NextCursor,
			HistoryRevision: items.Revision,
		}, nil
	})
}

// RetainHistoryContent opens a record's content for reading and returns a
// lease on it. The content keeps its blobs alive until released, even if the
// record is deleted meanwhile.
func (e *Engine) RetainHistoryContent(ctx context.Context, id api.HistoryID) (api.ContentHandle, error) {
	return e.retainHistory(ctx, id, false)
}

// RetainHistoryForSend retains a record's content unless its processors prohibited sync.
func (e *Engine) RetainHistoryForSend(ctx context.Context, id api.HistoryID) (api.ContentHandle, error) {
	return e.retainHistory(ctx, id, true)
}

func (e *Engine) retainHistory(ctx context.Context, id api.HistoryID, forSend bool) (api.ContentHandle, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryContent, func() (api.ContentHandle, error) {
		handle, err := e.hist.RetainContent(string(id), forSend)
		return handle, err
	})
}

// BeginApplyHistory starts writing a stored record to the host clipboard. It
// shares BeginApply's single slot, host-ability and observation checks and the
// ReportApplyResult protocol, but needs neither network nor enabled sync nor
// trust in the original device: the record is already local. It never reruns
// processors, creates history or syncs.
func (e *Engine) BeginApplyHistory(ctx context.Context, req ApplyHistoryRequest) (api.ApplyTicket, error) {
	result, err := e.clip.BeginApplyHistory(ctx, req.HistoryID, req.ExpectedEpoch, req.ExpectedSequence, req.UserRestore)
	return result, publicError(err)
}

// UpdateItem changes tags and/or expiry of a record when ExpectedRevision
// matches. Content is immutable. Setting the values it already has succeeds
// without a new revision or event.
func (e *Engine) UpdateItem(ctx context.Context, req UpdateItemRequest) (api.HistoryItem, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.HistoryItem, error) {
		it, _, err := e.hist.Update(string(req.ID), req.ExpectedRevision, req.Tags, req.ExpiresAtMs)
		if err != nil {
			return api.HistoryItem{}, err
		}
		return e.hist.ProjectItem(it), nil
	})
}

// DeleteItem removes a record. Readers, leases and applications that already
// hold its content keep it until they finish; new requests get not_found.
func (e *Engine) DeleteItem(ctx context.Context, req DeleteItemRequest) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		return e.hist.Delete(string(req.ID), req.ExpectedRevision)
	})
}

func (e *Engine) LookupHistoryImport(ctx context.Context, source, record string) (api.HistoryID, bool, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return "", false, publicError(gerr)
	}
	defer release()
	result, extra, err := e.hist.LookupImport(source, record)
	return api.HistoryID(result), extra, publicError(err)
}

func (e *Engine) ImportHistory(ctx context.Context, req HistoryImportRequest) (api.HistoryImportResult, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.HistoryImportResult, error) {
		result, err := e.hist.Import(ctx, history.ImportRequest{
			Source: req.Source, RecordID: req.RecordID,
			CreatedAtMs: req.CreatedAtMs, UpdatedAtMs: req.UpdatedAtMs,
			Tags: req.Tags, Content: inContentInput(req.Content),
		})
		return result, err
	})
}

// ImportHistoryTags preserves definitions even when no recoverable history
// currently refers to them. Existing associations are never changed.
func (e *Engine) ImportHistoryTags(ctx context.Context, names []string) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		return e.hist.ImportTags(names)
	})
}

func (e *Engine) ListHistoryTags(ctx context.Context) ([]string, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() ([]string, error) {
		return e.hist.Tags()
	})
}

func (e *Engine) SearchHistory(ctx context.Context, req HistorySearchRequest) (HistorySearchPage, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return HistorySearchPage{}, publicError(gerr)
	}
	defer release()
	matches, failure := e.hist.Search(ctx, req.Query, req.Cursor, req.Limit)
	if failure != nil {
		return HistorySearchPage{}, publicError(failure)
	}
	page := HistorySearchPage{
		Hits: make([]HistorySearchHit, len(matches.Items)), NextCursor: matches.NextCursor,
		HistoryRevision: matches.Revision, EvaluatedAtMs: matches.EvaluatedAtMs, IndexIncomplete: matches.IndexIncomplete,
	}
	for i, hit := range matches.Items {
		page.Hits[i] = HistorySearchHit{Item: e.hist.ProjectItem(hit.Item), Preview: matches.Preview(hit)}
	}
	return page, nil
}

func (e *Engine) CountHistorySearches(ctx context.Context, req HistorySearchCountsRequest) (api.HistorySearchCounts, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryContent, func() (api.HistorySearchCounts, error) {
		result, err := e.hist.Count(ctx, req.Queries)
		return result, err
	})
}

func (e *Engine) ListHistorySearchCandidates(ctx context.Context, req api.HistorySearchCandidatesRequest) (HistorySearchCandidatesPage, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return HistorySearchCandidatesPage{}, publicError(gerr)
	}
	defer release()
	values, failure := e.hist.Candidates(ctx, req)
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
			c.Source = &api.HistorySearchSource{Kind: v.Kind, DeviceID: api.DeviceID(v.DeviceID)}
		}
		page.Candidates[i] = c
	}
	return page, nil
}
