package clipboardintegration

import (
	"context"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// copyExternal applies Engine-owned content through the same serialization
// and read-back as other explicit copies. The service then commits the input.
func (c *Clipboard) copyExternal(ctx context.Context, r *Remote, cmd api.DesktopCommand) (uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h, err := c.e.RetainContent(ctx, cmd.ContentID)
	if err != nil {
		return 0, err
	}
	lease := h.LeaseID
	defer func() { c.release(lease) }()
	s, hasFiles, err := c.snapshotOf(ctx, engineapi.ApplyTicket{ContentID: h.Content.ID, LeaseID: lease})
	defer s.ReleaseOriginalImages()
	if err != nil {
		return 0, err
	}
	old := c.held
	var retainFiles func()
	if hasFiles {
		retainFiles = func() {
			c.holdExternalFiles(s, lease)
			lease = ""
		}
	}
	back, baseline, err := c.writeSnapshot(ctx, s, retainFiles)
	defer back.ReleaseOriginalImages()
	if hasFiles && lease == "" {
		// A write whose acknowledgement is uncertain may have installed the
		// paths. Keep the new file lease until observation replaces them.
		c.release(old)
	}
	if err != nil {
		return 0, err
	}
	defer c.release(baseline)
	c.reconcileFiles(ctx, back)
	if !hasFiles {
		c.held, c.heldPaths = "", nil
		c.release(old)
	}
	var seq uint64
	err = c.rebaseWith(ctx, back, baseline, func(ctx context.Context, o engineapi.Observation) (engineapi.ObservationResult, error) {
		return engineapi.ObservationResult{}, r.call(ctx, "external-observe", api.ExternalClipboardObservation{
			Observation: o, ClientWriteID: cmd.RequestID,
		}, &seq)
	})
	return seq, err
}

func (c *Clipboard) holdExternalFiles(s clip.Snapshot, lease engineapi.LeaseID) {
	c.held, c.heldPaths = lease, snapshotFilePaths(s)
}
