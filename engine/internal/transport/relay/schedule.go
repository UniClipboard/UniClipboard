package relay

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

const MaxWorkers = 3

// Continue takes ownership of the initial peer bitmap. HTTP can queue work
// outside the active window before the writer releases the held chunks.
func Continue(count int, verified []byte) *Chunks {
	c := NewChunks(count)
	c.state.Verified = verified
	c.release = make(chan struct{})
	return c
}

// ReleaseHeld is called by the P2P loop on another stall or when it stops.
func (c *Chunks) ReleaseHeld() {
	select {
	case <-c.release:
	default:
		close(c.release)
	}
}

// Batch is one pass over missing chunks. A handoff can start another pass
// with the same grants and confirmed chunks, without retrying completed work.
type Batch struct {
	upload  *Upload
	chunks  *Chunks
	ready   int
	indices []int
	Workers int
}

func (u *Upload) Batch(chunks *Chunks, sent []byte) Batch {
	b := Batch{upload: u, chunks: chunks}
	var held []int
	chunks.mu.Lock()
	for i := range chunks.count {
		if chunks.state.Covered(i) || relaycrypto.HasBit(sent, i) {
			continue
		}
		if slices.Contains(chunks.held, i) {
			held = append(held, i)
		} else {
			b.indices = append(b.indices, i)
		}
	}
	chunks.mu.Unlock()
	b.ready = len(b.indices)
	b.indices = append(b.indices, held...)
	b.Workers = min(MaxWorkers, b.Len())
	// Shared publication and the last few gaps after a P2P handoff keep
	// their existing sequential commit order.
	if u.shared() || sent != nil {
		b.Workers = min(1, b.Workers)
	}
	return b
}

func (b Batch) Len() int { return len(b.indices) }

func (b Batch) send(ctx context.Context, pos int, src Source) (bool, error) {
	index := b.indices[pos]
	if pos >= b.ready {
		if b.chunks.PeerHas(index) {
			return false, nil
		}
		select {
		case <-b.chunks.release:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	// The peer may have acknowledged this chunk while it was queued or held.
	if !b.chunks.start(index) {
		return false, nil
	}
	if b.chunks.release != nil && pos == 0 {
		ctx = relayclient.WithLogChunkSuccess(ctx)
	}
	err := b.upload.put(ctx, b.chunks, index, src)
	b.chunks.finish(index, err == nil)
	return err == nil, err
}

// Run serializes progress notifications and joins all in-flight requests on
// failure. The parent context (including a concurrent P2P probe) survives.
func (b Batch) Run(ctx context.Context, src Source, progress func(int)) error {
	if b.Len() == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		next     atomic.Int64
		once     sync.Once
		firstErr error
		report   sync.Mutex
		wg       sync.WaitGroup
	)
	worker := func() {
		for {
			pos := int(next.Add(1)) - 1
			if pos >= b.Len() {
				return
			}
			if err := ctx.Err(); err != nil {
				once.Do(func() { firstErr = err })
				return
			}
			committed, err := b.send(ctx, pos, src)
			if err != nil {
				once.Do(func() {
					firstErr = err
					cancel()
				})
				return
			}
			if progress != nil && (committed || b.chunks.release != nil) {
				report.Lock()
				progress(b.indices[pos])
				report.Unlock()
			}
		}
	}
	for range b.Workers - 1 {
		wg.Go(worker)
	}
	worker()
	wg.Wait()
	return firstErr
}
