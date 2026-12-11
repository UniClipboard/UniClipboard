package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"os"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
)

type relayPayloadContent interface {
	relayContentRefs
	tryReserve(int64) bool
	releaseStored(int64)
}

// relayPayloadBuilder stages and signs transfer bodies using the existing
// content quota and device identity.
type relayPayloadBuilder struct {
	dir     string
	content relayPayloadContent
	signer  *identity.Identity
}

func hasTIFF(set sendSet) bool {
	return slices.ContainsFunc(set.parts, func(p *partRec) bool {
		return p.desc.Kind == PartRepresentation && p.desc.MIME == clip.TIFF
	})
}

func relayBodySize(message wire.Clip) int64 {
	var size int64
	for _, part := range message.Parts {
		size += part.BodySize()
	}
	return size
}

func (payload relayPayloadBuilder) packRelayImages(ctx context.Context, plan relayPlan) (relayPlan, func(), error) {
	if !hasTIFF(plan.view.set) {
		return plan, func() {}, nil
	}
	if err := os.MkdirAll(payload.dir, 0o700); err != nil {
		return plan, nil, newErr(CodeUnavailable, "cannot stage relay images")
	}
	plan.clip.Parts = slices.Clone(plan.clip.Parts)
	plan.packedImages = make(map[int]io.ReadCloser)
	cleanup := func() {
		for _, part := range plan.packedImages {
			_ = part.Close()
		}
	}
	for i, p := range plan.view.set.parts {
		if p.desc.Kind != PartRepresentation || p.desc.MIME != clip.TIFF {
			continue
		}
		reader, err := openPart(ctx, p)
		if err != nil {
			cleanup()
			return plan, nil, err
		}
		packed, size, packErr := wire.PackTIFF(ctx, payload.dir, reader, p.desc.Size)
		_ = reader.Close()
		if packErr != nil {
			cleanup()
			if ctx.Err() != nil {
				return plan, nil, ctxErr(ctx.Err())
			}
			return plan, nil, newErr(CodeUnavailable, "cannot compress relay image")
		}
		plan.packedImages[i] = packed
		plan.clip.Parts[i].PackedSize = size
	}
	return plan, cleanup, nil
}

// relayBodies preserves the existing memory path for ordinary content and
// stages original-image ciphertext on disk for both relay uploads and handoff.
type relayBodies struct {
	memory  [][]byte
	file    *os.File
	stride  int64
	total   int64
	release func()
}

func (payload relayPayloadBuilder) relayChunkBodies(plan relayPlan, chunkSize, count int, plainTotal int64) (relayBodies, error) {
	if !containsOriginalImage(plan.view.set) {
		return relayBodies{memory: make([][]byte, count)}, nil
	}
	total := plainTotal + int64(count)*relaycrypto.GCMTagSize
	if !payload.content.tryReserve(total) {
		return relayBodies{}, newErr(CodeResourceExhausted, "not enough storage to stage relay image")
	}
	release := func() {
		payload.content.releaseStored(total)
	}
	if err := os.MkdirAll(payload.dir, 0o700); err != nil {
		release()
		return relayBodies{}, newErr(CodeUnavailable, "cannot stage relay image")
	}
	file, err := os.CreateTemp(payload.dir, "outgoing-relay-image-")
	if err != nil {
		release()
		return relayBodies{}, newErr(CodeUnavailable, "cannot stage relay image")
	}
	return relayBodies{file: file, stride: int64(chunkSize) + relaycrypto.GCMTagSize, total: total, release: release}, nil
}

func (b relayBodies) close() {
	if b.file != nil {
		_ = b.file.Close()
		_ = os.Remove(b.file.Name())
		b.release()
	}
}

func (b relayBodies) size(index int) int64 {
	if b.file == nil {
		return int64(len(b.memory[index]))
	}
	return min(b.stride, b.total-int64(index)*b.stride)
}

func (b relayBodies) write(index int, data []byte) error {
	if b.file == nil {
		b.memory[index] = data
		return nil
	}
	if _, err := b.file.WriteAt(data, int64(index)*b.stride); err != nil {
		return newErr(CodeUnavailable, "cannot stage relay image")
	}
	return nil
}

func (b relayBodies) read(index int) ([]byte, error) {
	if b.file == nil {
		return b.memory[index], nil
	}
	data := make([]byte, b.size(index))
	if _, err := b.file.ReadAt(data, int64(index)*b.stride); err != nil {
		return nil, newErr(CodeUnavailable, "cannot read relay image chunk")
	}
	return data, nil
}

func (b *peerProcBackend) checkRelaySend(ctx context.Context, plan relayPlan) (int64, bool, error) {
	if plan.rejection != nil {
		return 0, true, plan.rejection
	}
	if err := ctx.Err(); err != nil {
		return 0, false, ctxErr(err)
	}
	// Re-verify authorization, sync switches and limits before opening parts.
	if _, allowed := b.trustRevision(plan.peerID); !allowed || !b.syncEnabled(plan.peerID) {
		return 0, false, newErr(CodePermissionDenied, "peer is no longer authorized")
	}
	runtime := b.sendHost.policy()
	if runtime.running != nil {
		return 0, false, runtime.running
	}
	if !runtime.syncEnabled || !runtime.relayEnabled {
		return 0, runtime.syncEnabled, newErr(CodeSyncDisabled, "sync is paused")
	}
	if err := b.authorizeCatchupSend(ctx, plan.peerID, plan.view); err != nil {
		return 0, false, err
	}
	if err := b.checkPeerSendParts(plan.peerID, plan.view, runtime, "local sync policy did not allow this transfer"); err != nil {
		return 0, false, err
	}
	return min(plan.effectiveMax, runtime.relayMax), false, nil
}

// sealRelayPayload opens the committed view before sending any wire bytes and
// produces the signed manifest for the chosen chunk layout.
func (payload relayPayloadBuilder) sealRelayPayload(ctx context.Context, origin string, plan relayPlan, hdrBytes []byte, chunkSize, totalChunks int, saveChunk func(int, []byte) error) (relaycrypto.Envelope, *relayclient.CreatePreparation, error) {
	params, timing, err := payload.prepareRelayPayload(ctx, origin, plan, hdrBytes, chunkSize, totalChunks, false, saveChunk)
	if err != nil {
		return relaycrypto.Envelope{}, nil, err
	}
	env, err := relaycrypto.SealEnvelope(payload.signer, params)
	return env, timing, err
}

func (payload relayPayloadBuilder) prepareRelayPayload(ctx context.Context, origin string, plan relayPlan, hdrBytes []byte, chunkSize, totalChunks int, shared bool, saveChunk func(int, []byte) error) (relaycrypto.SealEnvelopeInput, *relayclient.CreatePreparation, error) {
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
		if packed := plan.packedImages[i]; packed != nil {
			hs[i] = packed
			continue
		}
		if p.data != nil {
			hs[i] = io.NopCloser(bytes.NewReader(p.data))
			continue
		}
		octx, cancel := context.WithTimeout(ctx, 30*time.Second)
		rc, oerr := openPart(octx, p)
		cancel()
		if oerr != nil {
			return relaycrypto.SealEnvelopeInput{}, nil, oerr
		}
		hs[i] = rc
	}
	opened := time.Now()

	plainTotal := int64(len(hdrBytes)) + relayBodySize(plan.clip)

	cek := make([]byte, relaycrypto.CEKSize)
	if _, err := rand.Read(cek); err != nil {
		return relaycrypto.SealEnvelopeInput{}, nil, newErr(CodeInternal, "random key generation failed")
	}
	var cc *relaycrypto.ChunkCipher
	var err error
	if shared {
		cc, err = relaycrypto.NewSharedChunkCipher(cek, plan.clip.ID, payload.signer.DeviceID(), origin, totalChunks)
	} else {
		cc, err = relaycrypto.NewChunkCipher(cek, plan.clip.ID, payload.signer.DeviceID(), plan.peerID, totalChunks)
	}
	if err != nil {
		return relaycrypto.SealEnvelopeInput{}, nil, err
	}

	// Build unified sequential plaintext reader: header || part[0] || ...
	readers := make([]io.Reader, 0, 1+len(hs))
	readers = append(readers, bytes.NewReader(hdrBytes))
	for i, rc := range hs {
		readers = append(readers, io.LimitReader(rc, plan.clip.Parts[i].BodySize()))
	}
	seq := io.MultiReader(readers...)

	// Encrypt chunks sequentially to compute exact chunk_hashes for the signed envelope.
	hashes := make([][32]byte, totalChunks)
	var totalCT int64
	buf := make([]byte, chunkSize)
	for i := 0; i < totalChunks; i++ {
		if err := ctx.Err(); err != nil {
			return relaycrypto.SealEnvelopeInput{}, nil, ctxErr(err)
		}
		want := chunkSize
		if rem := plainTotal - int64(i)*int64(chunkSize); rem < int64(want) {
			want = int(rem)
		}
		if _, err := io.ReadFull(seq, buf[:want]); err != nil {
			return relaycrypto.SealEnvelopeInput{}, nil, err
		}
		ct, hsum, err := cc.SealChunk(i, buf[:want])
		if err != nil {
			return relaycrypto.SealEnvelopeInput{}, nil, err
		}
		if err := saveChunk(i, ct); err != nil {
			return relaycrypto.SealEnvelopeInput{}, nil, err
		}
		hashes[i] = hsum
		totalCT += int64(len(ct))
	}
	if totalCT > plan.effectiveMax {
		return relaycrypto.SealEnvelopeInput{}, nil, newErr(CodeLimitExceeded, "encrypted payload exceeds relay limit")
	}

	now := time.Now()
	params := relaycrypto.SealEnvelopeInput{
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
	}
	if shared {
		params.Version = relaycrypto.SharedVersion
	}
	return params, &relayclient.CreatePreparation{Open: opened.Sub(checked), Encrypt: time.Since(opened)}, nil
}
