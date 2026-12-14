package usecase

import (
	"context"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/directory"
)

// DirectoryReferences returns only opaque host roots through an explicit lease call.
func (e *Node) DirectoryReferences(ctx context.Context, l content.LeaseID) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, fault.Context(err)
	}
	c, _ := e.cs.Lookup(l, false)
	if c == nil {
		return nil, fault.New(fault.ResourceExpired, "directory lease expired")
	}
	if p := c.DirectoryPart(directory.MIME); p != nil {
		return append([]string(nil), p.TreeRoots...), nil
	}
	return nil, nil
}

// ListHistoryFolder lists the direct children of a directory-reference record
// as they are now. The read is bounded by limit and never follows links.
func (e *Node) ListHistoryFolder(ctx context.Context, id HistoryID, limit int) ([]content.FolderEntry, bool, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return nil, false, gerr
	}
	defer release()
	c, lerr := e.loadHistoryContent(id)
	if lerr != nil {
		return nil, false, lerr
	}
	defer e.cs.Drop(c)
	p := c.DirectoryPart(directory.ReferenceMIME)
	if p == nil {
		return nil, false, fault.New(fault.InvalidArgument, "the record is not a folder reference")
	}
	l, ok := p.Source.(content.FolderLister)
	if !ok {
		return nil, false, fault.New(fault.SourceChanged, "the folder is unavailable")
	}
	return l.ListFolder(ctx, limit)
}
