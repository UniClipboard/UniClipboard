package relay

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	offerGrace   = 100 * time.Millisecond
	ackTimeout   = 30 * time.Second
	RetryBackoff = 500 * time.Millisecond
)

// Handoff uses a single encrypted payload and a single set of confirmed
// chunks for HTTP, a concurrent probe and any subsequent peer session.
type Handoff struct {
	Peer            string
	Bridge          plugin.PeerRelayHandoffBridge
	Wake            <-chan struct{}
	LargeFile       bool
	MaxSwitches     int
	MaxOfferRetries int
	Source          sizedSource
	Report          func(Progress)
}

type sizedSource interface {
	Source
	Size(int) int64
}

type Progress struct {
	CiphertextBytes         int64
	Switching, LocalWritten bool
}

// Result is evidence from the transport. A late or lost receipt is distinct
// from an explicit discard, including when closing a replaced session.
type Result struct {
	Receipt     string
	Hybrid      bool
	AwaitExpiry bool
}

var (
	ErrAckTimeout          = errors.New("timed out waiting for peer handoff confirmation")
	ErrRecoveryUnavailable = errors.New("relay failed and p2p recovery unavailable")
	ErrRefused             = errors.New("peer rejected recovery handoff")
	ErrDisconnected        = errors.New("peer disconnected during recovery handoff")
	ErrEarlyAck            = errors.New("peer failed to receive handoff transfer")
	ErrAck                 = errors.New("peer failed to commit handoff transfer")
)

type send struct {
	Session
	Source            sizedSource
	Report            func(Progress)
	offer             plugin.RelayHandoffAck
	upload            *Upload
	chunks            *Chunks
	envelope          []byte
	maxSwitches       int
	maxOfferRetries   int
	retries, switches int
	httpStart         time.Time
	probed, hybrid    bool
	progressMu        sync.Mutex
	sent              int64
}

// HTTP stays active until a verified probe wins. A failed HTTP attempt can
// still recover over the peer. A broken elective session returns to HTTP.
func (u *Upload) Send(ctx context.Context, chunks *Chunks, h Handoff) (Result, error) {
	env := u.target.Envelope
	data, err := json.Marshal(env)
	if err != nil {
		return Result{}, err
	}
	s := &send{
		Peer: h.Peer, Bridge: h.Bridge, Wake: h.Wake, LargeFile: h.LargeFile, TransferID: env.TransferID,
		Source: h.Source, Report: h.Report, upload: u, chunks: chunks, envelope: data,
		maxSwitches: h.MaxSwitches, maxOfferRetries: h.MaxOfferRetries,
	}
	defer s.Close()
	result, err := s.run(ctx)
	result.Hybrid = s.hybrid
	return result, err
}

func (s *send) run(ctx context.Context) (Result, error) {
	for {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		batch := s.upload.Batch(s.chunks, nil)
		if batch.Len() == 0 {
			return Result{}, nil
		}
		qualified, receipt, err := s.race(ctx, batch)
		if receipt != "" {
			s.hybrid = true
			return Result{Receipt: receipt}, nil
		}
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		if err != nil && !s.canSwitch(offerOnly) {
			// The failed HTTP batch may have raced with a probe losing its
			// session. Allow the replacement to recover without another probe.
			if !s.probed || s.switches >= s.maxSwitches || !s.waitSession(ctx, offerOnly) {
				if ctx.Err() != nil {
					return Result{}, ctx.Err()
				}
				return Result{}, err
			}
		}
		if !qualified && err == nil {
			continue
		}
		result, resume, failure := s.handoff(ctx, err != nil)
		if !resume {
			return result, failure
		}
	}
}

func (s *send) race(ctx context.Context, batch Batch) (bool, string, error) {
	update := func(int) { s.progress(nil) }
	if s.Bridge == nil || s.probed || s.switches >= s.maxSwitches {
		return false, "", batch.Run(ctx, s.Source, update)
	}
	if s.httpStart.IsZero() {
		s.httpStart = time.Now()
	}
	httpCtx, stopHTTP := context.WithCancel(ctx)
	probeCtx, stopProbe := context.WithCancel(ctx)
	var wg sync.WaitGroup
	var qualified bool
	var receipt string
	wg.Go(func() {
		qualified, receipt = s.probe(probeCtx, httpCtx, batch.Workers)
		if qualified || receipt != "" {
			stopHTTP()
		}
	})
	err := batch.Run(httpCtx, s.Source, update)
	stopHTTP()
	// On HTTP failure let a probe already in flight finish within its budget.
	if err == nil {
		stopProbe()
	}
	wg.Wait()
	stopProbe()
	if qualified || receipt != "" {
		return qualified, receipt, nil
	}
	if s.probed && err == nil {
		// An abandoned probe must leave HTTP responsible for all missing commits.
		s.chunks.clearPeer()
	}
	return false, "", err
}

func (s *send) canSwitch(required ackRequirement) bool {
	return s.switches < s.maxSwitches && s.Ready(required)
}

func (s *send) waitSession(ctx context.Context, required ackRequirement) bool {
	_, ok := s.Wait(ctx, required, offerGrace)
	return ok
}

func (s *send) merge(encoded string) {
	if bitmap, err := relaycrypto.DecodeBitmap(encoded, s.chunks.count); err == nil {
		s.chunks.merge(bitmap)
	}
}

func (s *send) progress(sent []byte) {
	covered := s.chunks.Covered()
	var done int64
	for i := range s.chunks.count {
		if relaycrypto.HasBit(covered, i) || relaycrypto.HasBit(sent, i) {
			done += s.Source.Size(i)
		}
	}
	s.progressMu.Lock()
	defer s.progressMu.Unlock()
	s.sent = max(done, s.sent)
	s.Report(Progress{CiphertextBytes: s.sent})
}

func (s *send) write(ctx context.Context, index int) error {
	data, err := s.Source.ReadChunk(index)
	if err != nil {
		return err
	}
	return s.Bridge.SendRelayChunk(ctx, s.Peer, s.TransferID, index, data)
}

func (s *send) drain() string {
	var receipt string
	for {
		select {
		case ack, ok := <-s.Records:
			if !ok {
				return receipt
			}
			if terminal := s.recordChunkAck(ack); receipt == "" {
				receipt = terminal
			}
		default:
			return receipt
		}
	}
}

func (s *send) open(ctx context.Context) (string, error) {
	s.Bind()
	var err error
	s.offer, err = s.Bridge.SendRelayHandoffOffer(ctx, s.Peer, plugin.RelayHandoffOffer{
		TransferID: s.TransferID, EnvelopeJSON: s.envelope, RelayUploadedBitmap: relaycrypto.EncodeBitmap(s.chunks.Snapshot().Committed),
	})
	if err != nil || !s.offer.Accept {
		// A final clip acknowledgement can arrive while the offer fails.
		receipt := Receipt(s.Poll())
		s.Close()
		return receipt, err
	}
	return "", nil
}

func (s *send) retryOffer(ctx context.Context, reason string, err error) bool {
	if ctx.Err() != nil || s.retries >= s.maxOfferRetries {
		return false
	}
	if failure, ok := errors.AsType[*rpc.Error](err); ok && failure.Code == rpc.CodeUnavailable {
		s.retries++
		return s.waitSession(ctx, offerOnly)
	}
	if err != nil || reason != "resource_exhausted" {
		return false
	}
	s.retries++
	timer := time.NewTimer(time.Duration(s.retries) * RetryBackoff)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *send) recover(ctx context.Context, recovery bool) (bool, string, error) {
	for s.canSwitch(offerOnly) {
		receipt, err := s.open(ctx)
		switch {
		case receipt != "":
			s.hybrid = true
			return false, receipt, nil
		case err == nil && s.offer.Accept:
			// Only the new offer describes this assembly. transfer merges its
			// bitmap before sending. Keep independent HTTP commits intact.
			s.chunks.clearPeer()
			if s.Ack == nil {
				s.Bind()
			}
			s.BindRecords()
			return true, "", nil
		case err == nil && Discarded(s.offer.Reason):
			s.hybrid = true
			return false, rpc.ReceiptRemoteDiscarded, nil
		case !recovery:
			return false, "", nil
		case s.retryOffer(ctx, s.offer.Reason, err):
			continue
		case ctx.Err() != nil:
			return false, "", ctx.Err()
		case err != nil:
			return false, "", err
		default:
			return false, "", ErrRefused
		}
	}
	if recovery {
		return false, "", ErrRecoveryUnavailable
	}
	return false, "", nil
}

func (s *send) handoff(ctx context.Context, recovery bool) (Result, bool, error) {
	// An elective switch already owns the qualified probe's registrations.
	needOffer := recovery
	for {
		if needOffer {
			accepted, receipt, err := s.recover(ctx, recovery)
			if !accepted {
				return Result{Receipt: receipt}, receipt == "" && err == nil, err
			}
		}
		s.switches++
		s.hybrid = true
		s.Report(Progress{Switching: true})
		result, broken, err := s.transfer(ctx)
		s.Close()
		if !broken || recovery || ctx.Err() != nil {
			return result, false, err
		}
		if s.switches >= s.maxSwitches || !s.waitSession(ctx, offerOnly) {
			return Result{}, true, nil
		}
		needOffer = true
	}
}

func (s *send) requested() []int {
	want, err := relaycrypto.DecodeBitmap(s.offer.WantP2PBitmap, s.chunks.count)
	if err != nil {
		return nil
	}
	state := s.chunks.Snapshot()
	var indices []int
	for i := range s.chunks.count {
		if relaycrypto.HasBit(want, i) && !state.Covered(i) {
			indices = append(indices, i)
		}
	}
	return indices
}

func received(status string, failure error) (Result, bool, error) {
	if receipt := Receipt(status); receipt != "" {
		return Result{Receipt: receipt}, false, nil
	}
	return Result{AwaitExpiry: true}, false, failure
}

func (s *send) broken(ctx context.Context, err error) (Result, bool, error) {
	s.drain()
	if status := s.Poll(); status != "" {
		return received(status, ErrEarlyAck)
	}
	if ctx.Err() != nil {
		return Result{}, false, ctx.Err()
	}
	return Result{}, true, err
}

func (s *send) transfer(ctx context.Context) (Result, bool, error) {
	s.merge(s.offer.HaveBitmap)
	s.drain()
	sent, _ := relaycrypto.NewBitmap(s.chunks.count)
	s.progress(sent)
	for _, index := range s.requested() {
		s.drain()
		if s.chunks.PeerHas(index) {
			continue
		}
		if status := s.Poll(); status != "" {
			return received(status, ErrEarlyAck)
		}
		if err := s.write(ctx, index); err != nil {
			return s.broken(ctx, err)
		}
		relaycrypto.SetBit(sent, index)
		s.progress(sent)
	}
	// A peer may ask for only some gaps. Fill the others through Relay.
	gaps := s.upload.Batch(s.chunks, sent)
	if err := gaps.Run(ctx, s.Source, func(int) { s.progress(sent) }); err != nil {
		return Result{}, false, err
	}
	if s.Ack == nil {
		return Result{Receipt: rpc.ReceiptLocalWritten}, false, nil
	}
	s.Report(Progress{LocalWritten: true})
	timer := time.NewTimer(ackTimeout)
	defer timer.Stop()
	select {
	case status := <-s.Ack:
		return received(status, ErrAck)
	case <-s.Done:
		return s.broken(ctx, ErrDisconnected)
	case <-ctx.Done():
		return Result{}, false, ctx.Err()
	case <-timer.C:
		return Result{AwaitExpiry: true}, false, ErrAckTimeout
	}
}
