package usecase

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"os"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
)

func hasTIFF(set sendSet) bool { return set.HasTIFF() }

func relayBodySize(message wire.Clip) int64 { return delivery.RelayBodySize(message) }

func (e *Node) packRelayImages(ctx context.Context, plan relayPlan) (relayPlan, func(), error) {
	if !hasTIFF(plan.view.Set) {
		return plan, func() {}, nil
	}
	if err := os.MkdirAll(e.recvDir(), 0o700); err != nil {
		return plan, nil, fault.New(fault.Unavailable, "cannot stage relay images")
	}
	plan.clip.Parts = slices.Clone(plan.clip.Parts)
	plan.packedImages = make(map[int]io.ReadCloser)
	cleanup := func() {
		for _, part := range plan.packedImages {
			_ = part.Close()
		}
	}
	for i, p := range plan.view.Set.Parts {
		if p.Desc.Kind != content.PartRepresentation || p.Desc.MIME != clip.TIFF {
			continue
		}
		reader, err := content.OpenPart(ctx, p)
		if err != nil {
			cleanup()
			return plan, nil, err
		}
		packed, size, packErr := wire.PackTIFF(ctx, e.recvDir(), reader, p.Desc.Size)
		_ = reader.Close()
		if packErr != nil {
			cleanup()
			if ctx.Err() != nil {
				return plan, nil, fault.Context(ctx.Err())
			}
			return plan, nil, fault.New(fault.Unavailable, "cannot compress relay image")
		}
		plan.packedImages[i] = packed
		plan.clip.Parts[i].PackedSize = size
	}
	return plan, cleanup, nil
}

type relayBodies = delivery.RelayBodies

func (e *Node) relayChunkBodies(plan relayPlan, chunkSize, count int, plainTotal int64) (relayBodies, error) {
	return delivery.NewRelayChunkBodies(e.cs, e.recvDir(), plan.view.Set, chunkSize, count, plainTotal)
}

func (e *Node) reserveRelayFile(chunkSize int, total int64) (relayBodies, bool) {
	return delivery.ReserveRelayFile(e.cs, chunkSize, total)
}

func (p relayPlan) delivery(env relaycrypto.Envelope) relayclient.SharedDelivery {
	return relayclient.SharedDelivery{MailboxID: p.route.MailboxID, DeliveryToken: p.route.DeliveryToken, Envelope: env}
}

func (b *peerProcBackend) checkRelaySend(ctx context.Context, plan relayPlan) (int64, bool, error) {
	e := b.e
	if plan.rejection != nil {
		return 0, true, plan.rejection
	}
	if err := ctx.Err(); err != nil {
		return 0, false, fault.Context(err)
	}
	// Re-verify authorization, sync switches and limits before opening parts.
	allowed, err := devices.Allowed(e.st, string(b.id), plan.key.ID)
	if err != nil || !allowed || !b.SyncEnabled(plan.key.ID) {
		return 0, false, fault.New(fault.PermissionDenied, "peer is no longer authorized")
	}
	e.lifetime.Lock()
	rerr := e.needRunningLocked()
	syncSettings, lim := e.settings.Sync, e.settings.Limits
	e.lifetime.Unlock()
	if rerr != nil {
		return 0, false, rerr
	}
	if !syncSettings.Enabled || !syncSettings.Relay.Enabled {
		return 0, syncSettings.Enabled, fault.New(fault.SyncDisabled, "sync is paused")
	}
	if err := b.authorizeCatchupSend(ctx, plan.key.ID, plan.view); err != nil {
		return 0, false, err
	}
	if err := b.validateSend(plan.key.ID, plan.view, lim, syncSettings.CrossNetworkFileMaxBytes, "local sync policy did not allow this transfer"); err != nil {
		return 0, false, err
	}
	return min(plan.effectiveMax, delivery.RelayMaxBytes(syncSettings.Relay)), false, nil
}

// sealRelayPayload opens the committed view before sending any wire bytes and
// produces the signed manifest for the chosen chunk layout.
func (e *Node) sealRelayPayload(ctx context.Context, origin string, plan relayPlan, hdrBytes []byte, chunkSize, totalChunks int, saveChunk func(int, []byte) error) (relaycrypto.Envelope, *relayclient.CreatePreparation, error) {
	params, timing, err := e.prepareRelayPayload(ctx, origin, plan, hdrBytes, chunkSize, totalChunks, false, saveChunk)
	if err != nil {
		return relaycrypto.Envelope{}, nil, err
	}
	env, err := relaycrypto.SealEnvelope(e.ident, params)
	return env, timing, err
}

func (e *Node) prepareRelayPayload(ctx context.Context, origin string, plan relayPlan, hdrBytes []byte, chunkSize, totalChunks int, shared bool, saveChunk func(int, []byte) error) (relaycrypto.SealEnvelopeInput, *relayclient.CreatePreparation, error) {
	checked := time.Now()
	// Open all parts upfront so source_changed is detected before upload starts.
	hs := make([]io.ReadCloser, len(plan.view.Set.Parts))
	closeAll := func() {
		for _, rc := range hs {
			if rc != nil {
				_ = rc.Close()
			}
		}
	}
	defer closeAll()
	for i, p := range plan.view.Set.Parts {
		if packed := plan.packedImages[i]; packed != nil {
			hs[i] = packed
			continue
		}
		if p.Data != nil {
			hs[i] = io.NopCloser(bytes.NewReader(p.Data))
			continue
		}
		octx, cancel := context.WithTimeout(ctx, 30*time.Second)
		rc, oerr := content.OpenPart(octx, p)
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
		return relaycrypto.SealEnvelopeInput{}, nil, fault.New(fault.Internal, "random key generation failed")
	}
	var cc *relaycrypto.ChunkCipher
	var err error
	if shared {
		cc, err = relaycrypto.NewSharedChunkCipher(cek, plan.clip.ID, e.ident.DeviceID(), origin, totalChunks)
	} else {
		cc, err = relaycrypto.NewChunkCipher(cek, plan.clip.ID, e.ident.DeviceID(), plan.key.ID, totalChunks)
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
			return relaycrypto.SealEnvelopeInput{}, nil, fault.Context(err)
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
		return relaycrypto.SealEnvelopeInput{}, nil, fault.New(fault.LimitExceeded, "encrypted payload exceeds relay limit")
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
