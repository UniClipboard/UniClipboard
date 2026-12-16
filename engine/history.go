package engine

import (
	"context"
	"io"
	"slices"

	"github.com/uniclipboard/unic/engine/api"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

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
func (e *Engine) EnrichHistory(ctx context.Context, req api.HistoryEnrichRequest) error {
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

func (e *Engine) ListHistory(ctx context.Context, req api.ListHistoryRequest) (api.HistoryPage, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (api.HistoryPage, error) {
		items, err := e.hist.List(req.Filter, req.Cursor, req.Limit)
		if err != nil {
			return api.HistoryPage{}, err
		}
		return api.HistoryPage{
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
func (e *Engine) BeginApplyHistory(ctx context.Context, req api.ApplyHistoryRequest) (api.ApplyTicket, error) {
	result, err := e.clip.BeginApplyHistory(ctx, req.HistoryID, req.ExpectedEpoch, req.ExpectedSequence, req.UserRestore)
	return result, publicError(err)
}

// UpdateItem changes tags and/or expiry of a record when ExpectedRevision
// matches. Content is immutable. Setting the values it already has succeeds
// without a new revision or event.
func (e *Engine) UpdateItem(ctx context.Context, req api.UpdateItemRequest) (api.HistoryItem, error) {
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
func (e *Engine) DeleteItem(ctx context.Context, req api.DeleteItemRequest) error {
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

func (e *Engine) ImportHistory(ctx context.Context, req api.HistoryImportRequest) (api.HistoryImportResult, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.HistoryImportResult, error) {
		// Archive imports reject host sources. Snapshot the file list before reading.
		req.Content.Files = slices.Clone(req.Content.Files)
		return e.hist.Import(ctx, req)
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

func (e *Engine) SearchHistory(ctx context.Context, req api.HistorySearchRequest) (api.HistorySearchPage, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return api.HistorySearchPage{}, publicError(gerr)
	}
	defer release()
	matches, failure := e.hist.Search(ctx, req.Query, req.Cursor, req.Limit)
	if failure != nil {
		return api.HistorySearchPage{}, publicError(failure)
	}
	page := api.HistorySearchPage{
		Hits: make([]api.HistorySearchHit, len(matches.Items)), NextCursor: matches.NextCursor,
		HistoryRevision: matches.Revision, EvaluatedAtMs: matches.EvaluatedAtMs, IndexIncomplete: matches.IndexIncomplete,
	}
	for i, hit := range matches.Items {
		page.Hits[i] = api.HistorySearchHit{Item: e.hist.ProjectItem(hit.Item), Preview: matches.Preview(hit)}
	}
	return page, nil
}

func (e *Engine) CountHistorySearches(ctx context.Context, req api.HistorySearchCountsRequest) (api.HistorySearchCounts, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryContent, func() (api.HistorySearchCounts, error) {
		result, err := e.hist.Count(ctx, req.Queries)
		return result, err
	})
}

func (e *Engine) ListHistorySearchCandidates(ctx context.Context, req api.HistorySearchCandidatesRequest) (api.HistorySearchCandidatesPage, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return api.HistorySearchCandidatesPage{}, publicError(gerr)
	}
	defer release()
	values, failure := e.hist.Candidates(ctx, req)
	if failure != nil {
		return api.HistorySearchCandidatesPage{}, publicError(failure)
	}
	page := api.HistorySearchCandidatesPage{
		Candidates:      make([]api.HistorySearchCandidate, len(values.Items)),
		HistoryRevision: values.Revision, EvaluatedAtMs: values.EvaluatedAtMs, NextCursor: values.NextCursor,
	}
	for i, v := range values.Items {
		c := api.HistorySearchCandidate{Value: v.Value, Label: v.Label}
		if v.Kind != "" {
			c.Source = &api.HistorySearchSource{Kind: v.Kind, DeviceID: api.DeviceID(v.DeviceID)}
		}
		page.Candidates[i] = c
	}
	return page, nil
}
