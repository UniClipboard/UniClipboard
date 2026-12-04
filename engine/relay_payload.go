package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
)

// sealRelayPayload opens the committed view before sending any wire bytes and
// produces the signed manifest for the chosen chunk layout.
func (e *Engine) sealRelayPayload(ctx context.Context, origin string, plan relayPlan, hdrBytes []byte, chunkSize, totalChunks int, saveChunk func(int, []byte) error) (relaycrypto.Envelope, *relayclient.CreatePreparation, error) {
	checked := time.Now()
	// Open all parts upfront so source_changed is detected before upload starts.
	hs := make([]io.ReadCloser, len(plan.view.set.parts))
	closeAll := func() {
		for _, rc := range hs {
			if rc != nil {
				_ = rc.Close()
			}
		}
	}
	defer closeAll()
	for i, p := range plan.view.set.parts {
		if p.data != nil {
			hs[i] = io.NopCloser(bytes.NewReader(p.data))
			continue
		}
		octx, cancel := context.WithTimeout(ctx, 30*time.Second)
		rc, oerr := e.openPart(octx, p)
		cancel()
		if oerr != nil {
			return relaycrypto.Envelope{}, nil, oerr
		}
		hs[i] = rc
	}
	opened := time.Now()

	plainTotal := int64(len(hdrBytes)) + plan.view.set.total

	cek := make([]byte, relaycrypto.CEKSize)
	if _, err := rand.Read(cek); err != nil {
		return relaycrypto.Envelope{}, nil, newErr(CodeInternal, "random key generation failed")
	}
	cc, err := relaycrypto.NewChunkCipher(cek, plan.clip.ID, e.ident.DeviceID(), plan.peerID, totalChunks)
	if err != nil {
		return relaycrypto.Envelope{}, nil, err
	}

	// Build unified sequential plaintext reader: header || part[0] || ...
	readers := make([]io.Reader, 0, 1+len(hs))
	readers = append(readers, bytes.NewReader(hdrBytes))
	for i, rc := range hs {
		readers = append(readers, io.LimitReader(rc, plan.view.set.parts[i].desc.Size))
	}
	seq := io.MultiReader(readers...)

	// Encrypt chunks sequentially to compute exact chunk_hashes for the signed envelope.
	hashes := make([][32]byte, totalChunks)
	var totalCT int64
	buf := make([]byte, chunkSize)
	for i := 0; i < totalChunks; i++ {
		if err := ctx.Err(); err != nil {
			return relaycrypto.Envelope{}, nil, ctxErr(err)
		}
		want := chunkSize
		if rem := plainTotal - int64(i)*int64(chunkSize); rem < int64(want) {
			want = int(rem)
		}
		if _, err := io.ReadFull(seq, buf[:want]); err != nil {
			return relaycrypto.Envelope{}, nil, err
		}
		ct, hsum, err := cc.SealChunk(i, buf[:want])
		if err != nil {
			return relaycrypto.Envelope{}, nil, err
		}
		if err := saveChunk(i, ct); err != nil {
			return relaycrypto.Envelope{}, nil, err
		}
		hashes[i] = hsum
		totalCT += int64(len(ct))
	}
	if totalCT > plan.effectiveMax+int64(wire.MaxControl)+int64(totalChunks)*relaycrypto.GCMTagSize {
		return relaycrypto.Envelope{}, nil, newErr(CodeLimitExceeded, "encrypted payload exceeds relay limit")
	}

	now := time.Now()
	env, err := relaycrypto.SealEnvelope(e.ident, relaycrypto.SealEnvelopeInput{
		RelayOrigin:          origin,
		TransferID:           plan.clip.ID,
		RecipientPK:          plan.peerPK,
		CreatedMs:            now.UnixMilli(),
		ExpiresMs:            now.Add(relaycrypto.DefaultTTL).UnixMilli(),
		ChunkSize:            chunkSize,
		TotalChunks:          totalChunks,
		TotalCiphertextBytes: totalCT,
		ChunkHashes:          hashes,
		CEK:                  cek,
	})
	if err != nil {
		return relaycrypto.Envelope{}, nil, err
	}

	return env, &relayclient.CreatePreparation{Open: opened.Sub(checked), Encrypt: time.Since(opened)}, nil
}
