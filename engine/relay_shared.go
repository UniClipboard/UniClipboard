package engine

import (
	"cmp"
	"context"
	"errors"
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
	host    backendHost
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
func (b *peerProcBackend) enqueueSharedRelay(ctx context.Context, h backendHost, sends []scheduledPeerSend) {
	if b.id == BackendTailcat {
		b.sends.enqueueSharedRelay(ctx, b, h, sends)
	}
}

func (s *peerSendQueues) enqueueSharedRelay(ctx context.Context, b *peerProcBackend, h backendHost, sends []scheduledPeerSend) {
	var groups [][]scheduledPeerSend
	s.mu.Lock()
	for _, send := range sends {
		route := send.target.relay.route
		if !route.Shared || send.target.relay.rejection != nil ||
			s.byPeer[send.target.key.id] != nil || send.job.submissionError() != nil {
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
		if len(group) < 2 || !b.sendHost.work.admit(len(group)+1) {
			continue
		}
		batch := &relaySharedBatch{
			backend: b, host: h, ctx: ctx, size: len(group),
			content: group[0].target.view.set.c,
			members: make([]relaySharedMember, 0, len(group)), done: make(chan struct{}),
			results: make(map[string]relaySharedResult, len(group)),
		}
		// Individual jobs can report cancellation before the batch stops
		// preparing its body. Keep the shared view alive independently.
		b.relaySend.payload.content.retain(batch.content)
		for _, send := range group {
			send.job.ctx, send.job.shared = ctx, batch
			s.startLocked(send.target.key.id, send.job, b.sendHost.work)
		}
	}
	s.mu.Unlock()
}

func (batch *relaySharedBatch) arrive(ctx context.Context, target plannedPeerSend) relaySharedResult {
	batch.mu.Lock()
	batch.members = append(batch.members, relaySharedMember{target: target, ctx: ctx})
	ready := len(batch.members) == batch.size
	batch.mu.Unlock()
	if ready {
		go func() {
			defer batch.backend.sendHost.work.finish()
			defer close(batch.done)
			defer batch.backend.relaySend.payload.content.unref(batch.content)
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

func (batch *relaySharedBatch) eligible(member relaySharedMember, requireOffline bool) (int64, error) {
	b := batch.backend
	target := member.target
	binding, err := b.instanceBinding(target.key.id)
	if err != nil || binding.ID != target.s.bindingID || binding.AuthRevision != target.s.bindingAuthRev {
		return 0, newErr(CodePermissionDenied, "peer no longer authorizes delivery")
	}
	route, ok := b.relaySend.outbound.currentPeerRoute(target.relay.route)
	if !ok || !route.Shared {
		return 0, newErr(CodeUnavailable, "peer relay route changed")
	}
	if requireOffline && (b.currentSendSession(target.s).conn != "" ||
		b.lan.canSendClip() && b.lan.clipCandidate(target.key.id)) {
		return 0, newErr(CodeUnavailable, "peer can now receive without relay")
	}
	limit, _, err := b.checkRelaySend(member.ctx, target.relay)
	if err != nil {
		return 0, err
	}
	if containsOriginalImage(target.view.set) && !route.OriginalImages ||
		containsV2OriginalImage(target.view.set) && !route.OriginalImagesV2 {
		return 0, newErr(CodeUnsupported, "peer no longer supports this relay content")
	}
	if route.MaxBytes > 0 {
		limit = min(limit, route.MaxBytes)
	}
	return limit, nil
}

func (batch *relaySharedBatch) activeMembers(members []relaySharedMember, ciphertextSize int64) []relaySharedMember {
	active := make([]relaySharedMember, 0, len(members))
	for _, member := range members {
		if limit, err := batch.eligible(member, true); err == nil && ciphertextSize <= limit {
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
	relay := batch.backend.relaySend
	plan := members[0].target.relay
	cli, _, ok := relay.outbound.outboundClient(ctx, plan.route, true)
	if !ok {
		return
	}
	capCtx, stopProbe := context.WithTimeout(ctx, 2*time.Second)
	supported := cli.SupportsShared(capCtx)
	stopProbe()
	if !supported {
		return
	}

	plan, release, err := relay.payload.packRelayImages(ctx, plan)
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
	bodies, err := relay.payload.relayChunkBodies(plan, chunkSize, count, plainSize)
	if err != nil {
		batch.fail(members, err)
		return
	}
	defer bodies.close()
	seal, _, err := relay.payload.prepareRelayPayload(ctx, cli.Origin(), plan, header, chunkSize, count, true, bodies.write)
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
		envelope, err := relaycrypto.SealEnvelope(relay.payload.signer, seal)
		if err != nil {
			batch.fail(members, err)
			return
		}
		deliveries = append(deliveries, relayclient.SharedDelivery{
			MailboxID: target.route.MailboxID, DeliveryToken: target.route.DeliveryToken, Envelope: envelope,
		})
	}
	// Give each queue its ordinary route selection if a member withdrew or
	// reconnected while the group envelopes were being prepared.
	if len(batch.activeMembers(members, encryptedSize)) != len(members) {
		return
	}
	if err := batch.upload(ctx, cli, deliveries, members, bodies, encryptedSize); err != nil {
		batch.fail(members, err)
		return
	}
	batch.publish(ctx, cli, deliveries[0], members, encryptedSize)
}

func (batch *relaySharedBatch) publicationError(member relaySharedMember, size int64) error {
	limit, err := batch.eligible(member, false)
	if err != nil {
		return err
	}
	if size > limit {
		return newErr(CodeLimitExceeded, "encrypted payload exceeds relay limit")
	}
	return nil
}

func (batch *relaySharedBatch) publish(ctx context.Context, cli *relayclient.Client, anchor relayclient.SharedDelivery, members []relaySharedMember, size int64) {
	excluded := make(map[string]error, len(members))
	exclude := make([]string, 0, len(members))
	for _, member := range members {
		if err := batch.publicationError(member, size); err != nil {
			id := member.target.key.id
			exclude = append(exclude, id)
			excluded[id] = err
		}
	}
	published, err := cli.PublishSharedTransfer(ctx, anchor, exclude)
	var withdrawn []relaySharedMember
	for _, member := range members {
		id := member.target.key.id
		delivered := slices.Contains(published.Delivered, id)
		reason, rejected := published.Rejected[id]
		failure := excluded[id]
		if failure == nil {
			failure = batch.publicationError(member, size)
			// A pending publication can finish after the sender's last poll.
			// Ask Relay to withdraw it for a target that became invalid.
			if failure != nil && (delivered || !rejected && err != nil) {
				withdrawn = append(withdrawn, member)
			}
		}
		if failure != nil {
			batch.results[id] = relaySharedResult{handled: true, err: failure}
			continue
		}
		if !delivered {
			batch.results[id] = relaySharedResult{handled: true, err: sharedPublicationFailure(reason, err)}
			continue
		}
		batch.results[id] = relaySharedResult{handled: true, send: relaySendResult{
			state: TargetSent, receiptStage: ReceiptStageRelayStored, route: RouteRelay,
		}}
	}
	removeWithdrawnSharedDeliveries(cli, withdrawn)
}

func sharedPublicationFailure(reason string, publishErr error) error {
	switch reason {
	case "forbidden":
		return newErr(CodePermissionDenied, "relay delivery authorization ended")
	case "payload_too_large":
		return newErr(CodeLimitExceeded, "encrypted payload exceeds the recipient relay limit")
	case "mailbox_full":
		return newErr(CodeResourceExhausted, "recipient relay mailbox is full")
	case "already_exists":
		return newErr(CodeConflict, "recipient relay mailbox already has this transfer")
	case "expired":
		return newErr(CodeResourceExpired, "relay transfer expired during publication")
	case "excluded":
		return newErr(CodeCancelled, "relay delivery was excluded")
	}
	var reject *relayclient.Error
	if errors.As(publishErr, &reject) && reject.Status >= 400 && reject.Status < 500 {
		return newErr(Code(reject.Code), "relay rejected shared publication")
	}
	return newErr(CodeUnavailable, "relay did not confirm delivery to this recipient")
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
			_ = cli.WithdrawSharedDelivery(ctx, target.route.MailboxID, target.route.DeliveryToken, target.clip.ID)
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

func (batch *relaySharedBatch) upload(ctx context.Context, cli *relayclient.Client, deliveries []relayclient.SharedDelivery, members []relaySharedMember, bodies relayBodies, size int64) error {
	created, err := cli.CreateSharedTransfer(ctx, deliveries)
	if err != nil {
		return err
	}
	anchor := deliveries[0]
	grants := make(map[int]relayclient.ChunkUploadGrant, len(created.UploadURLs))
	for _, grant := range created.UploadURLs {
		grants[grant.Index] = grant
	}
	var uploaded int64
	for i := range anchor.Envelope.TotalChunks {
		chunk, err := bodies.read(i)
		if err != nil {
			return err
		}
		var supplied *relayclient.ChunkUploadGrant
		if grant, ok := grants[i]; ok {
			supplied = &grant
		}
		if err := cli.UploadSharedChunk(ctx, anchor, i, chunk, supplied); err != nil {
			return err
		}
		uploaded += int64(len(chunk))
		if uploaded < size {
			batch.reportUploadProgress(members, uploaded, size)
		}
	}
	return nil
}

func (batch *relaySharedBatch) reportUploadProgress(members []relaySharedMember, uploaded, size int64) {
	for _, member := range members {
		if member.ctx.Err() != nil {
			continue
		}
		set := member.target.view.set
		// The relay counts encrypted bytes, while progress represents the
		// uncompressed view. The final update waits for mailbox publication.
		sent := int64(float64(uploaded) / float64(size) * float64(set.total))
		batch.host.ReportProgress(member.target.key, "", TransferProgress{
			BytesSent: sent, TotalBytes: set.total, PartCount: len(set.parts),
		})
	}
}
