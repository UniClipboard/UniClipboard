package usecase

import (
	"context"
	"slices"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

// prepareCatchupCandidate reserves the original sequence before history commits
// and before a dispatch can discover that all targets are offline.
func (e *Node) prepareCatchupCandidate(ctx context.Context, req SubmitRequest, pc *processedContent) {
	if req.Origin != OriginClipboard || req.localOnly || req.history != "" || len(req.DeviceIDs) != 0 || len(req.BackendIDs) != 0 ||
		!pc.policy.Persist || !pc.policy.Sync || !catchupText(pc.c) {
		return
	}
	e.lifetime.Lock()
	s := e.settings
	enabled := e.needRunningLocked() == nil && s.Sync.Enabled && s.Sync.Automatic && e.policyLocked(BackendTailcat).Text && pc.c.Total <= s.Limits.MaxTotalBytes &&
		slices.ContainsFunc(e.peerProcs, func(b *peerProcBackend) bool { return b.id == BackendTailcat })
	e.lifetime.Unlock()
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

func catchupText(c *content.Object) bool {
	return len(c.Parts) == 1 && c.Parts[0].Desc.Kind == content.PartRepresentation && c.Parts[0].Desc.MIME == clip.Text && c.Total <= wire.MaxPartBytes
}

func (e *Node) catchupCandidate(ctx context.Context, binding store.Binding) (store.CatchupCandidate, error) {
	return e.st.CatchupCandidate(ctx, binding, history.Now().UnixMilli())
}
