package engine

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

type scheduledPeerSend struct {
	target plannedPeerSend
	job    *peerJob
}

type relaySharedResult struct {
	handled bool
	send    relaySendResult
	err     error
}

type relaySharedMember struct {
	target plannedPeerSend
	ctx    context.Context
	limit  int64
}

type relaySharedBatch struct {
	backend *peerProcBackend
	ctx     context.Context
	size    int
	content *contentObj

	mu      sync.Mutex
	members []relaySharedMember
	done    chan struct{}
	results map[string]relaySharedResult
}

// Admit only queues that are ready together. Waiting for a busy peer while
// holding the other peers' queues could deadlock two overlapping dispatches.
func (b *peerProcBackend) enqueueSharedRelay(ctx context.Context, sends []scheduledPeerSend) {
	if b.id != BackendTailcat {
		return
	}
	var groups [][]scheduledPeerSend
	b.queueMu.Lock()
	for _, send := range sends {
		route := send.target.relay.route
		if !route.Shared || send.target.relay.rejection != nil ||
			b.q[send.target.key.id] != nil || send.job.submissionError() != nil {
			continue
		}
		index := slices.IndexFunc(groups, func(group []scheduledPeerSend) bool {
			first := group[0].target
			return len(group) < relaycrypto.MaxSharedRecipients &&
				first.relay.route.RelayOrigin == route.RelayOrigin &&
				slices.Equal(first.view.set.parts, send.target.view.set.parts)
		})
		if index == -1 {
			groups = append(groups, []scheduledPeerSend{send})
		} else {
			groups[index] = append(groups[index], send)
		}
	}

	for _, group := range groups {
		if len(group) < 2 || !b.e.startPeerWorkers(len(group)+1) {
			continue
		}
		batch := &relaySharedBatch{
			backend: b, ctx: ctx, size: len(group),
			content: group[0].target.view.set.c,
			members: make([]relaySharedMember, 0, len(group)), done: make(chan struct{}),
			results: make(map[string]relaySharedResult, len(group)),
		}
		// Individual jobs can report cancellation before the batch stops
		// preparing its body. Keep the shared view alive independently.
		b.e.cs.mu.Lock()
		batch.content.refs++
		b.e.cs.mu.Unlock()
		if b.q == nil {
			b.q = make(map[string]*peerQueue)
		}
		for _, send := range group {
			id := send.target.key.id
			send.job.ctx, send.job.shared = ctx, batch
			active, cancel := context.WithCancelCause(ctx)
			queue := &peerQueue{active: send.job, cancel: cancel}
			b.q[id] = queue
			go b.runPeerQueue(active, cancel, id, queue, send.job)
		}
	}
	b.queueMu.Unlock()
}

func (batch *relaySharedBatch) arrive(ctx context.Context, target plannedPeerSend) relaySharedResult {
	batch.mu.Lock()
	batch.members = append(batch.members, relaySharedMember{target: target, ctx: ctx})
	ready := len(batch.members) == batch.size
	batch.mu.Unlock()
	if ready {
		go func() {
			defer batch.backend.e.opWG.Done()
			defer close(batch.done)
			defer batch.backend.e.cs.unref(batch.content)
			batch.run()
		}()
	}
	select {
	case <-batch.done:
		return batch.results[target.key.id]
	case <-ctx.Done():
		return relaySharedResult{}
	}
}

func (batch *relaySharedBatch) eligible(member relaySharedMember, requireOffline bool) (int64, bool) {
	b := batch.backend
	target := member.target
	binding, err := b.e.st.InstanceBinding(target.key.id, string(b.id))
	if err != nil || binding.ID != target.s.bindingID || binding.AuthRevision != target.s.bindingAuthRev {
		return 0, false
	}
	route, err := b.e.st.RelayRoute(target.key.id)
	if err != nil || !route.Shared || route.RelayOrigin != target.relay.route.RelayOrigin ||
		route.MailboxID != target.relay.route.MailboxID || route.DeliveryToken != target.relay.route.DeliveryToken {
		return 0, false
	}
	if requireOffline && (b.currentSendSession(target.s).conn != "" ||
		b.lan.canSendClip() && b.lan.clipCandidate(target.key.id)) {
		return 0, false
	}
	limit, _, err := b.checkRelaySend(member.ctx, target.relay)
	if containsOriginalImage(target.view.set) && !route.OriginalImages ||
		containsV2OriginalImage(target.view.set) && !route.OriginalImagesV2 {
		return 0, false
	}
	if route.MaxBytes > 0 {
		limit = min(limit, route.MaxBytes)
	}
	return limit, err == nil
}

func (batch *relaySharedBatch) activeMembers(members []relaySharedMember, ciphertextSize int64) []relaySharedMember {
	active := make([]relaySharedMember, 0, len(members))
	for _, member := range members {
		if limit, ok := batch.eligible(member, true); ok && ciphertextSize <= limit {
			member.limit = limit
			active = append(active, member)
		}
	}
	return active
}

func (batch *relaySharedBatch) fail(members []relaySharedMember, err error) {
	for _, member := range members {
		batch.results[member.target.key.id] = relaySharedResult{handled: true, err: err}
	}
}

func (batch *relaySharedBatch) run() {
	members := batch.activeMembers(batch.members, 0)
	if len(members) < 2 {
		return
	}
	// A deterministic anchor remains fixed across the entire attempt. The
	// upload lifetime belongs to the dispatch, independently of that peer.
	slices.SortFunc(members, func(a, b relaySharedMember) int {
		return cmp.Compare(a.target.key.id, b.target.key.id)
	})
	ctx, cancel := context.WithTimeout(batch.ctx, relaycrypto.DefaultTTL)
	defer cancel()
	stopWatching := watchSharedMembers(members, cancel)
	defer stopWatching()
	e := batch.backend.e
	plan := members[0].target.relay
	cli, _, ok := e.relay.outboundClient(ctx, plan.route, true)
	if !ok {
		return
	}
	capCtx, stopProbe := context.WithTimeout(ctx, 2*time.Second)
	supported := cli.SupportsShared(capCtx)
	stopProbe()
	if !supported {
		return
	}

	plan, release, err := e.packRelayImages(ctx, plan)
	if err != nil {
		batch.fail(members, err)
		return
	}
	defer release()
	header, err := relaycrypto.EncodePlaintextHeader(plan.clip)
	if err != nil {
		batch.fail(members, err)
		return
	}
	plainSize := int64(len(header)) + relayBodySize(plan.clip)
	chunkSize, count, err := relaycrypto.ChunkParams(plainSize)
	if err != nil {
		batch.fail(members, newErr(CodeLimitExceeded, "content too large for relay chunking"))
		return
	}
	encryptedSize := plainSize + int64(count)*relaycrypto.GCMTagSize
	members = batch.activeMembers(members, encryptedSize)
	if len(members) < 2 {
		return
	}
	// All members are checked against the exact encrypted size. The payload
	// originates from the common immutable view, even if the anchor changes.
	plan.effectiveMax = members[0].limit
	bodies, err := e.relayChunkBodies(plan, chunkSize, count, plainSize)
	if err != nil {
		batch.fail(members, err)
		return
	}
	defer bodies.close()
	seal, _, err := e.prepareRelayPayload(ctx, cli.Origin(), plan, header, chunkSize, count, true, bodies.write)
	if err != nil {
		batch.fail(members, err)
		return
	}
	defer clear(seal.CEK)
	members = batch.activeMembers(members, encryptedSize)
	if len(members) < 2 {
		return
	}
	stopWatching()
	stopUploadWatch := watchSharedMembers(members, cancel)
	defer stopUploadWatch()
	deliveries := make([]relayclient.SharedDelivery, 0, len(members))
	for _, member := range members {
		target := member.target.relay
		seal.RecipientPK = target.peerPK
		envelope, err := relaycrypto.SealEnvelope(e.ident, seal)
		if err != nil {
			batch.fail(members, err)
			return
		}
		deliveries = append(deliveries, relayclient.SharedDelivery{
			MailboxID: target.route.MailboxID, DeliveryToken: target.route.DeliveryToken, Envelope: envelope,
		})
	}
	published, err := batch.upload(ctx, cli, deliveries, members, bodies, encryptedSize)
	if err != nil {
		batch.fail(members, err)
		return
	}
	var withdrawn []relaySharedMember
	for _, member := range members {
		target := member.target
		if !slices.Contains(published, target.key.id) {
			batch.fail([]relaySharedMember{member}, newErr(CodePermissionDenied, "relay did not authorize delivery"))
			continue
		}
		if limit, ok := batch.eligible(member, false); !ok || encryptedSize > limit {
			withdrawn = append(withdrawn, member)
			batch.fail([]relaySharedMember{member}, newErr(CodePermissionDenied, "peer no longer authorizes delivery"))
			continue
		}
		batch.results[target.key.id] = relaySharedResult{handled: true, send: relaySendResult{
			state: TargetSent, receiptStage: ReceiptStageRelayStored, route: RouteRelay,
		}}
	}
	removeWithdrawnSharedDeliveries(cli, withdrawn)
}

func removeWithdrawnSharedDeliveries(cli *relayclient.Client, members []relaySharedMember) {
	if len(members) == 0 {
		return
	}
	// Publication can race a single target's cancellation. Remove only
	// that target's mailbox reference, even if its peer job has exited.
	ctx, cancel := context.WithTimeout(context.Background(), relayCleanupTimeout)
	defer cancel()
	var deletes sync.WaitGroup
	for _, member := range members {
		target := member.target.relay
		deletes.Go(func() {
			_ = cli.DeleteTransferAsSender(ctx, target.route.MailboxID, target.route.DeliveryToken, target.clip.ID)
		})
	}
	deletes.Wait()
}

func watchSharedMembers(members []relaySharedMember, cancel context.CancelFunc) func() {
	stops := make([]func() bool, 0, len(members))
	for _, member := range members {
		stops = append(stops, context.AfterFunc(member.ctx, func() {
			if !slices.ContainsFunc(members, func(m relaySharedMember) bool { return m.ctx.Err() == nil }) {
				cancel()
			}
		}))
	}
	return func() {
		for _, stop := range stops {
			stop()
		}
	}
}

func (batch *relaySharedBatch) upload(ctx context.Context, cli *relayclient.Client, deliveries []relayclient.SharedDelivery, members []relaySharedMember, bodies relayBodies, size int64) ([]string, error) {
	created, err := cli.CreateSharedTransfer(ctx, deliveries)
	if err != nil {
		return nil, err
	}
	anchor := deliveries[0]
	grants := make(map[int]relayclient.ChunkUploadGrant, len(created.UploadURLs))
	for _, grant := range created.UploadURLs {
		grants[grant.Index] = grant
	}
	for i := range anchor.Envelope.TotalChunks {
		chunk, err := bodies.read(i)
		if err != nil {
			return nil, err
		}
		var supplied *relayclient.ChunkUploadGrant
		if grant, ok := grants[i]; ok {
			supplied = &grant
		}
		if err := cli.UploadSharedChunk(ctx, anchor, i, chunk, supplied); err != nil {
			return nil, err
		}
	}

	exclude := make([]string, 0, len(members))
	for _, member := range members {
		if limit, ok := batch.eligible(member, false); !ok || size > limit {
			exclude = append(exclude, member.target.key.id)
		}
	}
	return cli.PublishSharedTransfer(ctx, anchor, exclude)
}
