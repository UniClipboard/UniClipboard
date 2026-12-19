package relay

import (
	"context"
	"math/bits"
	"time"

	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

const (
	StallTimeout        = 3 * time.Second
	verificationTimeout = 30 * time.Second
	windowSize          = 2
)

// Window belongs to the single P2P writer. Only its verified bits are shared
// with the HTTP workers. Partial offsets never close a gap in the manifest.
type Window struct {
	chunks            *Chunks
	pending           map[int]int64
	next              int
	remaining         int
	started           time.Time
	stallAt, VerifyAt time.Time
	Written           <-chan struct{}
	writeErr          error
	verifiedBytes     int64
	verifiedTime      time.Duration
	sampledAt         time.Time
	sampledBytes      int64
	slowSample        bool
}

// Window opens after an accepted offer. A replacement session is authoritative
// about peer coverage. It never invalidates a confirmed HTTP commit.
func (c *Chunks) Window(have []byte, now time.Time) Window {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.Verified = have
	return Window{
		chunks: c, pending: make(map[int]int64, windowSize),
		remaining: c.count - relaycrypto.CountBits(c.state.Verified, c.count),
		started:   now, sampledAt: now,
		stallAt: now.Add(StallTimeout), VerifyAt: now.Add(verificationTimeout),
	}
}

func (w *Window) Complete() bool { return w.chunks != nil && w.remaining == 0 }

func (w *Window) IssuedAll() bool { return w.chunks != nil && w.next == w.chunks.count }

func (w *Window) VerifiedRate() int64 {
	if w.verifiedTime <= 0 {
		return 0
	}
	return int64(float64(w.verifiedBytes) / w.verifiedTime.Seconds())
}

func (w *Window) Next() (int, bool) {
	if w.Written != nil || len(w.pending) == windowSize {
		return 0, false
	}
	for index := w.next; index < w.chunks.count; index++ {
		if !w.chunks.PeerHas(index) {
			w.pending[index] = 0
			w.next = index + 1
			return index, true
		}
	}
	return 0, false
}

// Hold the active window before publishing the batch to HTTP workers.
func (w *Window) holdPending() {
	for index := range w.pending {
		w.chunks.held = append(w.chunks.held, index)
	}
}

// AssistSlow compares two consecutive intervals of authenticated receiver
// progress. Partial offsets affect the estimate only, never the verified map.
func (w *Window) AssistSlow(now time.Time, uploadRate float64, size func(int) int64) bool {
	elapsed := now.Sub(w.sampledAt)
	if elapsed < time.Second || w.remaining < handoffMinRemainingChunks {
		return false
	}
	var partial int64
	for _, offset := range w.pending {
		partial += offset
	}
	progress := w.verifiedBytes + partial
	rate := float64(progress-w.sampledBytes) / elapsed.Seconds()
	w.sampledAt, w.sampledBytes = now, progress
	prior := w.slowSample
	w.slowSample = false
	if uploadRate <= 0 || rate <= 0 || elapsed >= StallTimeout || w.remaining <= len(w.pending) {
		return false
	}
	var remaining int64
	// Before HTTP starts, only this writer changes the peer bitmap.
	w.chunks.mu.Lock()
	for i := range w.chunks.count {
		if !relaycrypto.HasBit(w.chunks.state.Verified, i) {
			remaining += size(i) - relaycrypto.GCMTagSize
		}
	}
	w.chunks.mu.Unlock()
	remaining -= partial
	if remaining < handoffMinRemainingBytes {
		return false
	}
	relayETA := float64(remaining)/uploadRate + handoffSwitchOverheadCap.Seconds()
	w.slowSample = relayETA <= 0.75*float64(remaining)/rate
	if !prior || !w.slowSample {
		return false
	}
	w.holdPending()
	return true
}

// Deadline keeps the active writer's verification budget after HTTP fails.
// The first stall reserves its pending chunks. A second stall releases them.
func (w *Window) Deadline(now, storedAt time.Time, uploading, failed bool) (deadline time.Time, start bool, err error) {
	deadline = w.VerifyAt
	if !storedAt.IsZero() && storedAt.Before(deadline) {
		deadline = storedAt
	}
	if failed && w.Written != nil {
		return deadline, false, nil
	}
	if !now.Before(w.stallAt) {
		switch {
		case failed:
			return time.Time{}, false, context.DeadlineExceeded
		case uploading:
			w.chunks.ReleaseHeld()
		default:
			w.holdPending()
			start = true
		}
		w.stallAt = now.Add(StallTimeout)
	}
	if w.stallAt.Before(deadline) {
		deadline = w.stallAt
	}
	return deadline, start, nil
}

// Write signals completion separately from its error. A receipt may win
// before the write returns, in which case the owner only needs to join it.
func (w *Window) Write(ctx context.Context, session *Session, index int, data []byte) {
	done := make(chan struct{})
	w.Written = done
	go func() {
		w.writeErr = session.Bridge.SendRelayChunk(ctx, session.Peer, session.TransferID, index, data)
		close(done)
	}()
}

// WriteResult is called only after Written closes.
func (w *Window) WriteResult(relayFailed bool) error {
	w.Written = nil
	if relayFailed {
		w.stallAt = time.Now().Add(StallTimeout)
	}
	return w.writeErr
}

// Record accepts evidence for the current window only. A cumulative bitmap
// can acknowledge a lost earlier ACK, including a still-returning write.
func (w *Window) Record(ack plugin.RelayChunkAck, size func(int) int64, now time.Time) (advanced bool, status string) {
	offset, pending := w.pending[ack.Index]
	if !pending {
		return false, ""
	}
	switch ack.Status {
	case wire.RelayChunkAckProgress:
		if ack.BytesReceived <= offset || ack.BytesReceived >= size(ack.Index) {
			return false, ""
		}
		w.pending[ack.Index] = ack.BytesReceived
	case wire.RelayChunkAckCompleted:
		w.remaining = 0
		return false, ""
	case wire.RelayChunkAckDiscarded:
		return false, wire.ClipAckDiscarded
	case wire.RelayChunkAckRejected:
		return false, wire.ClipAckFailed
	case wire.RelayChunkAckRecorded, wire.RelayChunkAckDuplicate:
		if !w.recordVerified(ack.Index, ack.HaveBitmap, size, now) {
			return false, ""
		}
	default:
		return false, ""
	}
	w.stallAt = now.Add(StallTimeout)
	return true, ""
}

func (w *Window) recordVerified(chunkIdx int, bitmap string, size func(int) int64, now time.Time) bool {
	have, err := relaycrypto.DecodeBitmap(bitmap, w.chunks.count)
	if err != nil || !relaycrypto.HasBit(have, chunkIdx) {
		return false
	}
	w.chunks.merge(have)
	for i, added := range have {
		for ; added != 0; added &= added - 1 {
			index := i*8 + bits.TrailingZeros8(added)
			delete(w.pending, index)
			w.remaining--
			w.verifiedBytes += size(index) - relaycrypto.GCMTagSize
		}
	}
	w.verifiedTime = now.Sub(w.started)
	w.VerifyAt = now.Add(verificationTimeout)
	return true
}
