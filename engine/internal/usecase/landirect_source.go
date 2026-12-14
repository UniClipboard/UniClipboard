package usecase

import (
	"context"
	"errors"
	"io"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/landirect"
)

func lanSourceError(ctx context.Context, err error) *fault.Error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, lan.ErrManifestSize):
		return fault.New(fault.LimitExceeded, lan.ErrManifestSize.Error())
	case errors.Is(err, lan.ErrRandomAccess):
		return fault.New(fault.Unsupported, lan.ErrRandomAccess.Error())
	default:
		return content.SourceErr(ctx, err)
	}
}

func (e *Node) lanPartOpener(part *content.Part) lan.Opener {
	return func(ctx context.Context) (io.ReadCloser, error) {
		f, err := content.OpenPart(ctx, part)
		if err != nil {
			return nil, err
		}
		return f, nil
	}
}

func lanDirectoryFileOpener(ctx context.Context, entry content.DirectoryEntry) (lan.Opener, *fault.Error) {
	if entry.Directory {
		return nil, nil
	}
	if entry.Source == nil {
		return nil, fault.New(fault.InvalidArgument, "LAN Direct file source is missing")
	}
	f, meta, err := entry.Source.Open(ctx)
	if err != nil {
		return nil, content.SourceErr(ctx, err)
	}
	_ = f.Close()
	if meta.Size != entry.Size {
		return nil, fault.New(fault.SourceChanged, "LAN Direct source changed")
	}
	return func(ctx context.Context) (io.ReadCloser, error) {
		r, current, err := entry.Source.Open(ctx)
		if err != nil {
			return nil, err
		}
		if current != meta {
			_ = r.Close()
			return nil, landirect.ErrSourceChanged
		}
		return r, nil
	}, nil
}

func addLANDirectory(ctx context.Context, c *lan.Catalog, root string, source content.DirectorySource) *fault.Error {
	var list content.DirectoryListing
	var err error
	if direct, ok := source.(content.LANDirectorySource); ok {
		list, err = direct.ReadLANDirectory(ctx)
	} else {
		list, err = source.ReadDirectory(ctx)
	}
	if err != nil {
		return content.SourceErr(ctx, err)
	}
	for _, entry := range list.Entries {
		name := root
		if entry.Path != "" {
			name += "/" + entry.Path
		}
		open, openErr := lanDirectoryFileOpener(ctx, entry)
		if openErr != nil {
			return openErr
		}
		if addErr := c.Add(ctx, name, entry.Size, entry.Directory, open); addErr != nil {
			return lanSourceError(ctx, addErr)
		}
	}
	if list.Verify != nil {
		if err := list.Verify(ctx); err != nil {
			return content.SourceErr(ctx, err)
		}
	}
	return nil
}

func (e *Node) planLANFiles(ctx context.Context, payload *content.Object) (*lan.Catalog, *fault.Error) {
	manifest, err := content.Manifest(payload)
	if err != nil {
		return nil, err
	}
	c := &lan.Catalog{}
	var files []lan.Opener
	for _, part := range payload.Parts {
		if part.Desc.Kind != content.PartFile {
			continue
		}
		if manifest != nil {
			files = append(files, e.lanPartOpener(part))
			continue
		}
		root := c.Root(part.Desc.Name)
		if part.Desc.MIME == directory.ReferenceMIME {
			source, ok := part.Source.(content.DirectorySource)
			if !ok {
				return nil, fault.New(fault.Unsupported, "LAN Direct directory source is unavailable")
			}
			if err := addLANDirectory(ctx, c, root, source); err != nil {
				return nil, err
			}
		} else if err := c.Add(ctx, root, part.Desc.Size, false, e.lanPartOpener(part)); err != nil {
			return nil, lanSourceError(ctx, err)
		}
	}
	if manifest != nil {
		if err := c.Snapshot(ctx, manifest, files); err != nil {
			return nil, lanSourceError(ctx, err)
		}
	}
	return c, nil
}
