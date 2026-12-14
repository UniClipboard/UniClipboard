package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/content"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

// ImportContent stores content so it can be sent. Original encoded image
// representations are stored in private files. Other representations are copied into memory.
// Files are copied (Reader) or kept where they are (Source). It returns a lease
// the caller must release. On any error nothing is left behind.
func (e *Node) ImportContent(ctx context.Context, in content.Input) (content.Handle, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return content.Handle{}, gerr
	}
	defer release()
	return e.importContent(ctx, in)
}

func (e *Node) importContent(ctx context.Context, in content.Input) (content.Handle, error) {
	e.lifetime.Lock()
	limit := e.settings.Limits.MaxTotalBytes
	e.lifetime.Unlock()
	return e.cs.Import(ctx, in, limit, e.evictHistory, e.wantsClipboardFileImage)
}

// RetainContent gives the caller a new lease on content that still exists, for
// example one held by the received list.
func (e *Node) RetainContent(ctx context.Context, id content.ID) (content.Handle, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return content.Handle{}, gerr
	}
	defer release()
	return e.cs.Retain(id)
}

// ReleaseContent gives up one lease. It is idempotent per lease. Content is
// deleted when nothing references it any more; transfers and open readers keep
// it alive until they finish.
func (e *Node) ReleaseContent(ctx context.Context, lease content.LeaseID) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitLeaseRelease)
	if gerr != nil {
		return gerr
	}
	defer release()
	return e.cs.Release(lease)
}

// ReadContent opens one part of leased content for reading. The reader holds
// its own reference, so releasing the lease does not cut a read short. For a
// referenced file the host's file is opened again and checked against what it
// was at import (source_changed if it differs).
func (e *Node) ReadContent(ctx context.Context, lease content.LeaseID, part content.PartID) (*content.Reader, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	return e.cs.Read(ctx, lease, part)
}

// LocalFilePath returns the absolute path of a part the engine stores itself
// (a received file), so a host can hand it to the system without copying. The
// path is valid while the lease is held; it is host-local data and never
// appears in a DTO, event or log. Referenced files and in-memory parts return
// unsupported: the host already has the former, and reads the latter.
func (e *Node) LocalFilePath(ctx context.Context, lease content.LeaseID, part content.PartID) (string, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	path, err := e.cs.LocalFilePath(lease, part)
	if err != nil {
		return "", err
	}
	return path, nil
}

// FileReference returns the opaque host reference after checking the source.
// Only the host may interpret this explicit, lease-protected value as a URI or path.
func (e *Node) FileReference(ctx context.Context, lease content.LeaseID, part content.PartID) (string, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return "", err
	}
	defer release()
	ref, ferr := e.cs.FileReference(ctx, lease, part)
	if ferr != nil {
		return "", ferr
	}
	return ref, nil
}
