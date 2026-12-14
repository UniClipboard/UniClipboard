package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

// WantsClipboardFileImage reports whether an automatic clipboard copy can use
// an optional PNG alternative for a file.
func (e *Node) WantsClipboardFileImage(ctx context.Context) (bool, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return false, err
	}
	defer release()
	return e.wantsClipboardFileImage(), nil
}

func (e *Node) wantsClipboardFileImage() bool {
	e.lifetime.Lock()
	if !e.lifetime.Active() ||
		!e.settings.Sync.Enabled || !e.settings.Sync.Automatic {
		e.lifetime.Unlock()
		return false
	}
	var eligible []*pluginBackend
	for _, b := range e.syncBackends {
		if p, ok := b.(*pluginBackend); ok && p.imageFilesAsImages &&
			!p.preparing.Load() && e.policyLocked(p.id).Images {
			eligible = append(eligible, p)
		}
	}
	e.lifetime.Unlock()
	for _, p := range eligible {
		if !p.preparing.Load() && len(p.enabledChannels()) > 0 {
			return true
		}
	}
	return false
}

// imageFileSendSet projects a single image file into a backend send view.
func (e *Node) imageFileSendSet(ctx context.Context, c *content.Object) (sendSet, *fault.Error) {
	part, hash, err := content.ImageFilePNG(ctx, c)
	if err != nil || part == nil {
		return sendSet{}, err
	}
	return sendSet{c: c, parts: []*content.Part{part}, hash: hash, total: part.Desc.Size}, nil
}
