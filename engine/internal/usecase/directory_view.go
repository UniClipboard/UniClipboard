package usecase

import (
	"context"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
)

// DirectoryPaths materializes a leased immutable tree for a platform clipboard.
// Hard links reuse retained payload bytes; cross-filesystem copies are charged.
func (e *Node) DirectoryPaths(ctx context.Context, lease content.LeaseID) ([]string, error) {
	release, gateErr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gateErr != nil {
		return nil, gateErr
	}
	defer release()
	return e.cs.Paths(ctx, lease, e.opts.DataDir, e.evictHistory)
}
