package relay

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

var (
	ErrDiscarded  = errors.New("discarded relay assembly")
	ErrChunkIndex = errors.New("chunk index out of range")
	ErrChunkSize  = errors.New("chunk size differs from the signed envelope")
)

// Assembly shares verified bytes between mailbox downloads and peer writes.
// A write may arrive before the operation is published or after cancellation.
// Check ownership again after decryption, before touching the staging file.
type Assembly struct {
	relaycrypto.VerifiedEnvelope
	cipher                            *relaycrypto.ChunkCipher
	discarded                         func() bool
	wake                              chan struct{}
	mu                                sync.Mutex
	stage                             *os.File
	single, inline                    []byte
	have, available                   []byte
	count                             int
	size                              int64
	peer, recorded, announced, closed bool
	downloadIndex                     int
	cancelDownload                    context.CancelFunc
	grant                             *relayclient.PresignedDownload
	progress                          func(int64, int)
	measure                           func(bool, int, time.Duration)
}

func OpenCipher(identity relaycrypto.Signer, origin string, ve relaycrypto.VerifiedEnvelope, peer bool) (*relaycrypto.ChunkCipher, error) {
	env := ve.Envelope
	key, err := relaycrypto.OpenCEK(identity, origin, ve)
	if err != nil {
		return nil, err
	}
	if env.V != relaycrypto.SharedVersion {
		return relaycrypto.NewChunkCipher(key, env.TransferID, env.SenderID, env.RecipientID, env.TotalChunks)
	}
	if peer {
		return nil, errors.New("shared transfer cannot switch to a peer")
	}
	return relaycrypto.NewSharedChunkCipher(key, env.TransferID, env.SenderID, origin, env.TotalChunks)
}

func NewAssembly(dir string, ve relaycrypto.VerifiedEnvelope, cipher *relaycrypto.ChunkCipher, discarded func() bool, measure func(bool, int, time.Duration)) (*Assembly, error) {
	count := ve.Envelope.TotalChunks
	bits, err := relaycrypto.NewBitmap(count)
	if err != nil {
		return nil, err
	}
	a := &Assembly{VerifiedEnvelope: ve, cipher: cipher, discarded: discarded, measure: measure, have: bits, available: make([]byte, len(bits)), downloadIndex: -1, wake: make(chan struct{}, 1)}
	if count > 1 {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		a.stage, err = os.CreateTemp(dir, "relay-*")
		if err != nil {
			return nil, err
		}
	}
	return a, nil
}

func (a *Assembly) Close() {
	a.mu.Lock()
	a.closed = true
	stage := a.stage
	a.stage, a.single, a.inline, a.grant = nil, nil, nil, nil
	a.mu.Unlock()
	if stage != nil {
		_ = stage.Close()
		_ = os.Remove(stage.Name())
	}
}

func (a *Assembly) Announced() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.announced
}

func (a *Assembly) UsedPeer() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.peer
}

func (a *Assembly) Wake() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Announce merges new availability without losing a chunk received through
// the other route. An offer with no HTTP commits does not authorize polling.
func (a *Assembly) Announce(bitmap, inline []byte, peer, announced bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.peer = a.peer || peer
	a.announced = a.announced || announced
	for i := range min(len(a.available), len(bitmap)) {
		a.available[i] |= bitmap[i]
	}
	if len(inline) > 0 && len(inline) <= relaycrypto.MaxInlineMaxBytes && a.inline == nil && a.acceptsInline() {
		a.inline = slices.Clone(inline)
	}
	a.Wake()
}

func (a *Assembly) acceptsInline() bool {
	return a.Envelope.TotalChunks == 1 && !a.closed && !a.discarded() && a.count == 0
}

func (a *Assembly) Ready(index int, grant *relayclient.PresignedDownload) {
	if index < 0 || index >= a.Envelope.TotalChunks {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.announced = true
	relaycrypto.SetBit(a.available, index)
	if grant != nil && a.acceptsInline() && grant.Size == a.Envelope.TotalCiphertextBytes && a.downloadIndex != index {
		a.grant = grant
	}
	a.Wake()
}

// Offer requests missing chunks that are not yet on Relay. An abandoned
// probe must leave all advertised HTTP chunks eligible for download.
func (a *Assembly) Offer(uploaded []byte) plugin.RelayHandoffAck {
	a.mu.Lock()
	defer a.mu.Unlock()
	ack := plugin.RelayHandoffAck{TransferID: a.Envelope.TransferID}
	if a.discarded() {
		ack.Reason = "discarded"
		return ack
	}
	want := make([]byte, len(a.have))
	for i := range a.Envelope.TotalChunks {
		if !relaycrypto.HasBit(a.have, i) && !relaycrypto.HasBit(uploaded, i) {
			relaycrypto.SetBit(want, i)
		}
	}
	ack.Accept = true
	ack.HaveBitmap = relaycrypto.EncodeBitmap(a.have)
	ack.WantP2PBitmap = relaycrypto.EncodeBitmap(want)
	return ack
}

func (a *Assembly) PeerChunk(index int, data []byte, elapsed time.Duration) plugin.RelayChunkAck {
	accepted, err := a.write(index, data, true, elapsed)
	ack := plugin.RelayChunkAck{TransferID: a.Envelope.TransferID, Index: index}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case errors.Is(err, ErrDiscarded):
		ack.Status = wire.RelayChunkAckDiscarded
	case err != nil:
		ack.Status = wire.RelayChunkAckRejected
	case accepted:
		ack.Status = wire.RelayChunkAckRecorded
	default:
		// An active assembly only knows which chunks were written. The receive
		// service owns the committed outcome after admission and deduplication.
		ack.Status = wire.RelayChunkAckDuplicate
	}
	if err == nil {
		ack.HaveBitmap = relaycrypto.EncodeBitmap(a.have)
	}
	return ack
}

func (a *Assembly) write(index int, data []byte, peer bool, elapsed time.Duration) (bool, error) {
	if a.discarded() {
		return false, ErrDiscarded
	}
	if index < 0 || index >= a.Envelope.TotalChunks {
		return false, ErrChunkIndex
	}
	a.mu.Lock()
	ignored := a.closed || relaycrypto.HasBit(a.have, index)
	a.mu.Unlock()
	if ignored {
		return false, nil
	}
	plain, err := a.cipher.OpenChunk(index, data, a.ChunkHashes[index])
	if err != nil {
		return false, err
	}
	stride := int64(a.Envelope.ChunkSize + relaycrypto.GCMTagSize)
	want := min(stride, a.Envelope.TotalCiphertextBytes-int64(index)*stride) - relaycrypto.GCMTagSize
	if int64(len(plain)) != want {
		return false, ErrChunkSize
	}
	a.mu.Lock()
	if a.discarded() {
		a.mu.Unlock()
		return false, ErrDiscarded
	}
	if a.closed || relaycrypto.HasBit(a.have, index) {
		a.mu.Unlock()
		return false, nil
	}
	if a.stage != nil {
		if _, err := a.stage.WriteAt(plain, int64(index)*int64(a.Envelope.ChunkSize)); err != nil {
			a.mu.Unlock()
			return false, err
		}
	} else {
		a.single = plain
	}
	relaycrypto.SetBit(a.have, index)
	a.count++
	a.size += int64(len(plain))
	if a.measure != nil {
		a.measure(peer, len(data), elapsed)
	}
	if peer {
		a.recorded = true
		if index == a.downloadIndex {
			a.cancelDownload()
		}
	}
	progress, size := a.progress, a.size
	a.mu.Unlock()
	a.Wake()
	// The caller may take the publication lock. Do not hold the assembly
	// lock while notifying it.
	if progress != nil {
		progress(size, index)
	}
	return true, nil
}

func (a *Assembly) reader() io.Reader {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	a.grant = nil
	if a.stage != nil {
		return io.NewSectionReader(a.stage, 0, a.size)
	}
	return bytes.NewReader(a.single)
}
