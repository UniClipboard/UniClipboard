package relay

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	handoffMinRemainingBytes  = 2 << 20
	handoffMinRemainingChunks = 2
	handoffSwitchOverheadCap  = 50 * time.Millisecond
	probeTimeout              = 3 * time.Second
)

func (s *send) remaining(state Snapshot) (count int, size int64) {
	for i := range s.chunks.count {
		if !state.Covered(i) {
			count++
			size += s.Source.Size(i)
		}
	}
	return count, size
}

func (s *send) eligible() bool {
	n, size := s.remaining(s.chunks.Snapshot())
	return n >= handoffMinRemainingChunks && size >= handoffMinRemainingBytes && s.canSwitch(chunkReceipt)
}

func (s *send) retryProbe(ctx context.Context) bool {
	if ctx.Err() != nil || s.retries >= s.maxOfferRetries || !s.waitSession(ctx, chunkReceipt) {
		return false
	}
	s.retries++
	return true
}

// Only negotiation may retry. Once a probe write starts, neither an error
// nor a lost acknowledgement proves the peer did not receive the chunk.
func (s *send) probe(parent, httpCtx context.Context, workers int) (bool, string) {
	for !s.eligible() {
		select {
		case <-httpCtx.Done():
			return false, ""
		case <-s.Wake:
		}
	}
	s.probed = true
	ctx, cancel := context.WithTimeout(parent, probeTimeout)
	defer cancel()
	for {
		select {
		case <-s.Wake:
		default:
		}
		if receipt, err := s.open(ctx); receipt != "" {
			return false, receipt
		} else if err != nil {
			if s.retryProbe(ctx) {
				continue
			}
			return false, ""
		}
		if !s.offer.Accept {
			if Discarded(s.offer.Reason) {
				return false, rpc.ReceiptRemoteDiscarded
			}
			return false, ""
		}
		qualified, receipt := s.tryProbe(ctx, httpCtx, workers)
		if !qualified {
			// A terminal receipt can race with a failed write or session closure.
			if receipt == "" {
				receipt = s.probeReceipt()
			}
			s.Close()
		}
		return qualified, receipt
	}
}

func (s *send) tryProbe(ctx, httpCtx context.Context, workers int) (bool, string) {
	// Check a receipt already queued by the old session before rebinding.
	select {
	case <-s.Done:
		if status := s.Poll(); status != "" {
			return false, Receipt(status)
		}
		s.Bind()
	default:
		if s.Ack == nil {
			s.Bind()
		}
	}
	have, err := relaycrypto.DecodeBitmap(s.offer.HaveBitmap, s.chunks.count)
	if err != nil {
		return false, ""
	}
	if relaycrypto.CountBits(have, s.chunks.count) == s.chunks.count {
		return false, s.waitReplayReceipt(ctx)
	}
	s.chunks.merge(have)
	index := s.selectChunk(s.chunks.Snapshot())
	if index < 0 {
		return false, ""
	}
	for !s.BindRecords() {
		if receipt := s.probeReceipt(); receipt != "" {
			return false, receipt
		}
		s.Close()
		if !s.retryProbe(ctx) {
			return false, ""
		}
		s.Bind()
	}
	started := time.Now()
	if s.write(ctx, index) != nil {
		return false, ""
	}
	for {
		select {
		case ack, open := <-s.Records:
			if !open {
				return false, ""
			}
			if receipt := s.recordChunkAck(ack); receipt != "" {
				return false, receipt
			}
			if ack.Index != index {
				continue
			}
			if ack.Status != wire.RelayChunkAckRecorded {
				return false, ""
			}
			elapsed := time.Since(started)
			s.chunks.VerifyChunk(index)
			s.hybrid = true
			s.progress(nil)
			return s.qualifies(httpCtx, index, elapsed, workers)
		case <-s.recordsClosed:
			return false, ""
		case <-ctx.Done():
			return false, ""
		}
	}
}

// A replayed commit can arrive after the offer. Keep HTTP active while
// waiting for a clip acknowledgement within the original probe budget.
func (s *send) waitReplayReceipt(ctx context.Context) string {
	if s.Ack == nil {
		return ""
	}
	select {
	case status := <-s.Ack:
		return Receipt(status)
	case <-s.Done:
	case <-ctx.Done():
	}
	return ""
}

func (s *send) recordChunkAck(ack plugin.RelayChunkAck) string {
	s.merge(ack.HaveBitmap)
	if ack.Status == wire.RelayChunkAckDiscarded {
		return rpc.ReceiptRemoteDiscarded
	}
	return ""
}

// Older receivers can report a completed chunk set before the receive
// commits. Only a clip acknowledgement can establish remote receipt.
func (s *send) probeReceipt() string {
	if receipt := s.drain(); receipt != "" {
		return receipt
	}
	return Receipt(s.Poll())
}

// Prefer an idle missing chunk, then an in-flight chunk, then a committed
// one. Within the same tier pick the largest chunk and then highest index.
func (s *send) selectChunk(state Snapshot) int {
	want, err := relaycrypto.DecodeBitmap(s.offer.WantP2PBitmap, s.chunks.count)
	if err != nil {
		return -1
	}
	best, tier := -1, 3
	for i := s.chunks.count - 1; i >= 0; i-- {
		if !relaycrypto.HasBit(want, i) || relaycrypto.HasBit(state.Verified, i) {
			continue
		}
		order := 0
		if relaycrypto.HasBit(state.Committed, i) {
			order = 2
		} else if relaycrypto.HasBit(state.InFlight, i) {
			order = 1
		}
		if order < tier || order == tier && s.Source.Size(i) > s.Source.Size(best) {
			best, tier = i, order
		}
	}
	return best
}

// Re-evaluate a still-fresh verified probe without uploading another chunk.
func (s *send) qualifies(ctx context.Context, index int, elapsed time.Duration, workers int) (bool, string) {
	fresh := time.NewTimer(probeTimeout)
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	defer fresh.Stop()
	if s.faster(index, elapsed, workers) {
		return true, ""
	}
	for {
		select {
		case <-ctx.Done():
			return false, ""
		case <-fresh.C:
			return false, ""
		case <-s.recordsClosed:
			if receipt := s.probeReceipt(); receipt != "" {
				return false, receipt
			}
			s.Close()
			if ctx.Err() != nil || !s.waitSession(ctx, chunkReceipt) {
				return false, ""
			}
			s.Bind()
			if !s.BindRecords() {
				return false, ""
			}
		case <-tick.C:
			if s.faster(index, elapsed, workers) {
				return true, ""
			}
		}
	}
}

func (s *send) faster(index int, elapsed time.Duration, workers int) bool {
	state := s.chunks.Snapshot()
	count, size := s.remaining(state)
	var verified int
	var bytes int64
	for i := range s.chunks.count {
		if i != index && relaycrypto.HasBit(state.Verified, i) {
			verified++
			bytes += s.Source.Size(i)
		}
	}
	last := state.LastCommit
	if last.IsZero() {
		last = s.httpStart
	}
	return shouldSwitchToP2P(elapsed, s.Source.Size(index), count, size, s.httpStart, last, verified, bytes, relaycrypto.CountBits(state.InFlight, s.chunks.count), workers)
}

// shouldSwitchToP2P compares verified single-chunk P2P probe timing against
// receiver-verified Relay progress and active stall duration, returning true
// only when remaining chunks have a shorter estimated completion time over P2P (0040).
func shouldSwitchToP2P(
	probeDur time.Duration,
	probeBytes int64,
	remChunks int,
	remBytes int64,
	httpBatchStart time.Time,
	httpLastProgressAt time.Time,
	relayRecvChunks int,
	relayRecvBytes int64,
	httpInflightCount int,
	httpWorkers int,
) bool {
	if remChunks < handoffMinRemainingChunks || remBytes < handoffMinRemainingBytes || probeBytes <= 0 {
		return false
	}
	probeDur = max(probeDur, 100*time.Microsecond)
	switchOverhead := min(probeDur, handoffSwitchOverheadCap)
	p2pBps := float64(probeBytes) / probeDur.Seconds()
	p2pETA := time.Duration(float64(remBytes)/p2pBps*float64(time.Second)) + switchOverhead

	now := time.Now()
	httpElapsed := max(now.Sub(httpBatchStart), 100*time.Microsecond)
	workers := max(1, httpWorkers)

	var relayETA time.Duration
	if relayRecvBytes > 0 && relayRecvChunks > 0 {
		relayBps := float64(relayRecvBytes) / httpElapsed.Seconds()
		relayETA = time.Duration(float64(remBytes) / relayBps * float64(time.Second))
		sinceLast := now.Sub(httpLastProgressAt)
		if httpInflightCount > 0 && sinceLast > probeDur {
			stallETA := time.Duration(float64(sinceLast) * float64(remChunks) / float64(workers))
			if stallETA > relayETA {
				relayETA = stallETA
			}
		}
	} else {
		if httpElapsed < probeDur {
			return false
		}
		relayETA = time.Duration(float64(httpElapsed) * float64(remChunks) / float64(workers))
	}
	return p2pETA < relayETA
}
