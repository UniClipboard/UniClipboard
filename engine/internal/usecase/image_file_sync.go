package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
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
	var eligible []*delivery.PluginBackend
	for _, b := range e.syncBackends {
		if p, ok := b.(*delivery.PluginBackend); ok && p.ImageFilesAsImages() &&
			!p.Preparing() && e.policyLocked(p.ID()).Images {
			eligible = append(eligible, p)
		}
	}
	e.lifetime.Unlock()
	for _, p := range eligible {
		if !p.Preparing() && len(p.EnabledChannels()) > 0 {
			return true
		}
	}
	return false
}

func (e *Node) imageFileSendSet(ctx context.Context, c *content.Object) (sendSet, *fault.Error) {
	return delivery.ImageFileSendSet(ctx, c)
}
