package engine

import (
	"context"
	"slices"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

// prepareCatchupCandidate reserves the original sequence before history commits
// and before a dispatch can discover that all targets are offline.
func (e *Engine) prepareCatchupCandidate(ctx context.Context, req submissionCommand, pc *processedContent) {
	if req.origin != OriginClipboard || req.localOnly || req.history != "" || len(req.deviceIDs) != 0 || len(req.backendIDs) != 0 ||
		!pc.policy.Persist || !pc.policy.Sync || !catchupText(pc.c) {
		return
	}
	e.mu.Lock()
	s := e.settings.value
	enabled := e.needRunningLocked() == nil && s.Sync.Enabled && s.Sync.Automatic && e.policyLocked(BackendTailcat).Text && pc.c.total <= s.Limits.MaxTotalBytes &&
		slices.ContainsFunc(e.pluginRegistry.peerBackends, func(b *peerProcBackend) bool { return b.id == BackendTailcat })
	e.mu.Unlock()
	if !enabled {
		return
	}
	seq, err := e.st.NextSendSequence(ctx)
	if err != nil {
		return // history and its regular send path remain independent
	}
	pc.sendSequence = seq
	pc.catchupCandidate = store.CatchupCandidate{ID: wire.NewID(), Sequence: seq}
}

func catchupText(c *contentObj) bool {
	return len(c.parts) == 1 && c.parts[0].desc.Kind == PartRepresentation && c.parts[0].desc.MIME == clip.Text && c.total <= wire.MaxPartBytes
}

func (e *Engine) catchupCandidate(ctx context.Context, binding store.Binding) (store.CatchupCandidate, error) {
	return e.st.CatchupCandidate(ctx, binding, historyNow().UnixMilli())
}
