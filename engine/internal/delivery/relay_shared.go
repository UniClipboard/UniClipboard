package delivery

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

type relaySharedResult struct {
	handled bool
	send    Fact
	err     error
}

type relaySharedMember struct {
	target *peerTarget
	ctx    context.Context
	limit  int64
}

type relaySharedBatch struct {
	backend *PeerBackend
	host    DispatchReporter
	ctx     context.Context
	size    int
	content *content.Object

	mu      sync.Mutex
	members []relaySharedMember
	done    chan struct{}
	results map[string]relaySharedResult
}

// Admit only queues that are ready together. Waiting for a busy peer while
// holding the other peers' queues could deadlock two overlapping dispatches.
func (b *PeerBackend) enqueueSharedRelay(ctx context.Context, h DispatchReporter, targets []*peerTarget) {
	if b.id != api.BackendTailcat {
		return
	}
	var groups [][]*peerTarget
	for _, target := range targets {
		route := target.relay.route
		if !route.Shared || target.relay.rejection != nil {
			continue
		}
		index := slices.IndexFunc(groups, func(group []*peerTarget) bool {
			first := group[0]
			return len(group) < relaycrypto.MaxSharedRecipients &&
				first.relay.route.RelayOrigin == route.RelayOrigin &&
				slices.Equal(first.view.Set.Parts, target.view.Set.Parts)
		})
		if index == -1 {
			groups = append(groups, []*peerTarget{target})
		} else {
			groups[index] = append(groups[index], target)
		}
	}

	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		jobs := make([]*Job[relaySharedBatch], len(group))
		for i := range group {
			jobs[i] = &group[i].job
		}
		b.scheduler.StartTogether(ctx, jobs, func(n int) *relaySharedBatch {
			// A member can leave before the batch finishes preparing its body.
			c := group[0].view.Set.Content
			b.s.cs.Hold(c)
			return &relaySharedBatch{backend: b, host: h, ctx: ctx, size: n, content: c,
				members: make([]relaySharedMember, 0, n), done: make(chan struct{}),
				results: make(map[string]relaySharedResult, n)}
		})
	}
}

func (batch *relaySharedBatch) arrive(ctx context.Context, target *peerTarget) relaySharedResult {
	span := batch.backend.s.Relay.Load().Quality(target.relay.route.RelayOrigin).Start()
	batch.mu.Lock()
	batch.members = append(batch.members, relaySharedMember{target: target, ctx: ctx})
	ready := len(batch.members) == batch.size
	batch.mu.Unlock()
	if ready {
		go func() {
			defer batch.backend.s.rt.Workers.Done()
			defer close(batch.done)
			defer batch.backend.s.cs.Drop(batch.content)
			batch.run()
		}()
	}
	select {
	case <-batch.done:
		res := batch.results[target.key.ID]
		if res.handled {
			span.End("store", relayclient.Result(res.err), target.view.Set.Total)
		}
		return res
	case <-ctx.Done():
		return relaySharedResult{}
	}
}

func (batch *relaySharedBatch) eligible(member relaySharedMember, requireOffline bool) (int64, error) {
	b := batch.backend
	target := member.target
	binding, err := b.s.st.InstanceBinding(target.key.ID, string(b.id))
	if err != nil || binding.ID != target.s.Binding || binding.AuthRevision != target.s.BindingRevision {
		return 0, fault.New(api.CodePermissionDenied, "peer no longer authorizes delivery")
	}
	route, ok := b.s.Relay.CurrentPeerRoute(target.relay.route)
	if !ok || !route.Shared {
		return 0, fault.New(api.CodeUnavailable, "peer relay route changed")
	}
	syncSettings := b.syncSettings()
	allowP2P := syncpolicy.OutboundP2P(syncSettings)
	allowLAN := syncpolicy.OutboundLanDirect(syncSettings)
	if requireOffline && ((allowP2P && b.currentSendSession(target.s).Connection != "") ||
		(allowLAN && b.lan != nil && b.lan.Transport.CanSendClip() && b.lan.Transport.Available(target.key.ID))) {
		return 0, fault.New(api.CodeUnavailable, "peer can now receive without relay")
	}
	limit, _, err := b.checkRelaySend(member.ctx, target.relay)
	if err != nil {
		return 0, err
	}
	if !target.view.Set.SupportedBy(route) {
		return 0, fault.New(api.CodeUnsupported, "peer no longer supports this relay content")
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
		batch.results[member.target.key.ID] = relaySharedResult{handled: true, err: err}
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
		return cmp.Compare(a.target.key.ID, b.target.key.ID)
	})
	ctx, cancel := context.WithTimeout(batch.ctx, relaycrypto.DefaultTTL)
	defer cancel()
	stopWatching := watchSharedMembers(members, cancel)
	defer stopWatching()
	e := batch.backend.s
	plan := members[0].target.relay
	cli, _, ok := e.Relay.OutboundClient(ctx, plan.route, true)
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
	plainSize := int64(len(header)) + RelayBodySize(plan.clip)
	chunkSize, count, err := relaycrypto.ChunkParams(plainSize)
	if err != nil {
		batch.fail(members, fault.New(api.CodeLimitExceeded, "content too large for relay chunking"))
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
	bodies, err := NewRelayChunkBodies(e.cs, e.recvDir(), plan.view.Set, chunkSize, count, plainSize)
	if err != nil {
		batch.fail(members, err)
		return
	}
	defer bodies.Close()
	seal, _, err := e.prepareRelayPayload(ctx, cli.Origin(), plan, header, chunkSize, count, true, bodies.Write)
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
		deliveries = append(deliveries, target.delivery(envelope))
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
		return fault.New(api.CodeLimitExceeded, "encrypted payload exceeds relay limit")
	}
	return nil
}

func (batch *relaySharedBatch) settleMember(member relaySharedMember, size int64, excluded map[string]error, published relayclient.SharedPublishResult, err error) bool {
	id := member.target.key.ID
	delivered := slices.Contains(published.Delivered, id)
	reason, rejected := published.Rejected[id]
	failure := excluded[id]
	withdraw := false
	if failure == nil {
		failure = batch.publicationError(member, size)
		// A pending publication can finish after the sender's last poll.
		// Ask Relay to withdraw it for a target that became invalid.
		withdraw = failure != nil && (delivered || !rejected && err != nil)
	}
	switch {
	case failure != nil:
		batch.results[id] = relaySharedResult{handled: true, err: failure}
	case !delivered:
		batch.results[id] = relaySharedResult{handled: true, err: sharedPublicationFailure(reason, err)}
	default:
		batch.results[id] = relaySharedResult{handled: true, send: Fact{
			Receipt: api.ReceiptStageRelayStored, Route: api.RouteRelay,
		}}
	}
	return withdraw
}

func (batch *relaySharedBatch) publish(ctx context.Context, cli *relayclient.Client, anchor relayclient.SharedDelivery, members []relaySharedMember, size int64) {
	excluded := make(map[string]error, len(members))
	exclude := make([]string, 0, len(members))
	for _, member := range members {
		if err := batch.publicationError(member, size); err != nil {
			id := member.target.key.ID
			exclude = append(exclude, id)
			excluded[id] = err
		}
	}
	published, err := cli.PublishSharedTransfer(ctx, anchor, exclude)
	var withdrawn []relaySharedMember
	for _, member := range members {
		if batch.settleMember(member, size, excluded, published, err) {
			withdrawn = append(withdrawn, member)
		}
	}
	removeWithdrawnSharedDeliveries(cli, withdrawn)
}

var sharedFailureReasons = map[string]struct {
	code api.Code
	msg  string
}{
	"forbidden":         {api.CodePermissionDenied, "relay delivery authorization ended"},
	"payload_too_large": {api.CodeLimitExceeded, "encrypted payload exceeds the recipient relay limit"},
	"mailbox_full":      {api.CodeResourceExhausted, "recipient relay mailbox is full"},
	"already_exists":    {api.CodeConflict, "recipient relay mailbox already has this transfer"},
	"expired":           {api.CodeResourceExpired, "relay transfer expired during publication"},
	"excluded":          {api.CodeCancelled, "relay delivery was excluded"},
}

func sharedPublicationFailure(reason string, publishErr error) error {
	if spec, ok := sharedFailureReasons[reason]; ok {
		return fault.New(spec.code, spec.msg)
	}
	var reject *relayclient.Error
	if errors.As(publishErr, &reject) && reject.Status >= 400 && reject.Status < 500 {
		return fault.New(api.Code(reject.Code), "relay rejected shared publication")
	}
	return fault.New(api.CodeUnavailable, "relay did not confirm delivery to this recipient")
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

func (batch *relaySharedBatch) upload(ctx context.Context, cli *relayclient.Client, deliveries []relayclient.SharedDelivery, members []relaySharedMember, bodies RelayBodies, size int64) error {
	created, err := cli.CreateSharedTransfer(ctx, deliveries)
	if err != nil {
		return err
	}
	upload := relay.NewUpload(cli, deliveries[0], created.UploadURLs)
	chunks := relay.NewChunks(deliveries[0].Envelope.TotalChunks)
	var uploaded int64
	return upload.Batch(chunks, nil).Run(ctx, bodies, func(index int) {
		uploaded += bodies.Size(index)
		if uploaded < size {
			batch.reportUploadProgress(members, uploaded, size)
		}
	})
}

func (batch *relaySharedBatch) reportUploadProgress(members []relaySharedMember, uploaded, size int64) {
	for _, member := range members {
		if member.ctx.Err() != nil {
			continue
		}
		set := member.target.view.Set
		// The relay counts encrypted bytes, while progress represents the
		// uncompressed view. The final update waits for mailbox publication.
		sent := int64(float64(uploaded) / float64(size) * float64(set.Total))
		batch.host.Report(member.target.key, Update{Progress: &api.TransferProgress{
			BytesSent: sent, TotalBytes: set.Total, PartCount: len(set.Parts),
		}})
	}
}
