package delivery

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"os"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/wire"
)

func (s *Service) packRelayImages(ctx context.Context, plan relayPlan) (relayPlan, func(), error) {
	if !plan.view.Set.HasTIFF() {
		return plan, func() {}, nil
	}
	if err := os.MkdirAll(s.recvDir(), 0o700); err != nil {
		return plan, nil, fault.New(api.CodeUnavailable, "cannot stage relay images")
	}
	plan.clip.Parts = slices.Clone(plan.clip.Parts)
	plan.packedImages = make(map[int]io.ReadCloser)
	cleanup := func() {
		for _, part := range plan.packedImages {
			_ = part.Close()
		}
	}
	for i, p := range plan.view.Set.Parts {
		if p.Desc.Kind != api.PartRepresentation || p.Desc.MIME != clip.TIFF {
			continue
		}
		reader, err := content.OpenPart(ctx, p)
		if err != nil {
			cleanup()
			return plan, nil, err
		}
		packed, size, packErr := wire.PackTIFF(ctx, s.recvDir(), reader, p.Desc.Size)
		_ = reader.Close()
		if packErr != nil {
			cleanup()
			if ctx.Err() != nil {
				return plan, nil, fault.Context(ctx.Err())
			}
			return plan, nil, fault.New(api.CodeUnavailable, "cannot compress relay image")
		}
		plan.packedImages[i] = packed
		plan.clip.Parts[i].PackedSize = size
	}
	return plan, cleanup, nil
}

func (p relayPlan) delivery(env relaycrypto.Envelope) relayclient.SharedDelivery {
	return relayclient.SharedDelivery{MailboxID: p.route.MailboxID, DeliveryToken: p.route.DeliveryToken, Envelope: env}
}

func (b *PeerBackend) checkRelaySend(ctx context.Context, plan relayPlan) (int64, bool, error) {
	s := b.s
	if plan.rejection != nil {
		return 0, true, plan.rejection
	}
	if err := ctx.Err(); err != nil {
		return 0, false, fault.Context(err)
	}
	allowed, err := devices.Allowed(s.st, string(b.id), plan.key.ID)
	if err != nil || !allowed || !b.SyncEnabled(plan.key.ID) {
		return 0, false, fault.New(api.CodePermissionDenied, "peer is no longer authorized")
	}
	s.rt.Lock()
	rerr := s.rt.NeedRunningLocked()
	syncSettings, lim := s.pol.Settings.Sync, s.pol.Settings.Limits
	s.rt.Unlock()
	if rerr != nil {
		return 0, false, rerr
	}
	if !syncSettings.Enabled || !syncpolicy.OutboundCloud(syncSettings) {
		return 0, syncSettings.Enabled && syncpolicy.OutboundP2P(syncSettings), fault.New(api.CodeSyncDisabled, "sync is paused")
	}
	if err := b.authorizeCatchupSend(ctx, plan.key.ID, plan.view); err != nil {
		return 0, false, err
	}
	if err := b.validateSend(plan.key.ID, plan.view, lim, syncSettings.CrossNetworkFileMaxBytes, "local sync policy did not allow this transfer"); err != nil {
		return 0, false, err
	}
	return min(plan.effectiveMax, relay.MaxBytes(syncSettings.Relay)), false, nil
}

func (s *Service) sealRelayPayload(ctx context.Context, cli *relayclient.Client, plan relayPlan, hdrBytes []byte, chunkSize, totalChunks int, saveChunk func(int, []byte) error) (relaycrypto.Envelope, *relayclient.CreatePreparation, error) {
	params, prep, err := s.prepareRelayPayload(ctx, cli, plan, hdrBytes, chunkSize, totalChunks, false, saveChunk)
	if err != nil {
		return relaycrypto.Envelope{}, nil, err
	}
	env, err := relaycrypto.SealEnvelope(s.ident, params)
	return env, prep, err
}

func openRelayPartReaders(ctx context.Context, plan relayPlan) ([]io.ReadCloser, error) {
	hs := make([]io.ReadCloser, len(plan.view.Set.Parts))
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
			closeAllReaders(hs)
			return nil, oerr
		}
		hs[i] = rc
	}
	return hs, nil
}

func closeAllReaders(hs []io.ReadCloser) {
	for _, rc := range hs {
		if rc != nil {
			_ = rc.Close()
		}
	}
}

func sealRelayChunks(ctx context.Context, seq io.Reader, cc *relaycrypto.ChunkCipher, plainTotal int64, chunkSize, totalChunks int, saveChunk func(int, []byte) error) ([][32]byte, int64, error) {
	hashes := make([][32]byte, totalChunks)
	var totalCT int64
	buf := make([]byte, chunkSize)
	for i := range totalChunks {
		if err := ctx.Err(); err != nil {
			return nil, 0, fault.Context(err)
		}
		want := int(min(int64(chunkSize), plainTotal-int64(i)*int64(chunkSize)))
		if _, err := io.ReadFull(seq, buf[:want]); err != nil {
			return nil, 0, err
		}
		ct, hsum, err := cc.SealChunk(i, buf[:want])
		if err != nil {
			return nil, 0, err
		}
		if err := saveChunk(i, ct); err != nil {
			return nil, 0, err
		}
		hashes[i] = hsum
		totalCT += int64(len(ct))
	}
	return hashes, totalCT, nil
}

func (s *Service) prepareRelayPayload(ctx context.Context, cli *relayclient.Client, plan relayPlan, hdrBytes []byte, chunkSize, totalChunks int, shared bool, saveChunk func(int, []byte) error) (relaycrypto.SealEnvelopeInput, *relayclient.CreatePreparation, error) {
	origin := cli.Origin()
	checked := time.Now()
	hs, err := openRelayPartReaders(ctx, plan)
	if err != nil {
		return relaycrypto.SealEnvelopeInput{}, nil, err
	}
	defer closeAllReaders(hs)
	opened := time.Now()

	plainTotal := int64(len(hdrBytes)) + RelayBodySize(plan.clip)
	cek := make([]byte, relaycrypto.CEKSize)
	if _, err := rand.Read(cek); err != nil {
		return relaycrypto.SealEnvelopeInput{}, nil, fault.New(api.CodeInternal, "random key generation failed")
	}
	var cc *relaycrypto.ChunkCipher
	if shared {
		cc, err = relaycrypto.NewSharedChunkCipher(cek, plan.clip.ID, s.ident.DeviceID(), origin, totalChunks)
	} else {
		cc, err = relaycrypto.NewChunkCipher(cek, plan.clip.ID, s.ident.DeviceID(), plan.key.ID, totalChunks)
	}
	if err != nil {
		return relaycrypto.SealEnvelopeInput{}, nil, err
	}

	readers := make([]io.Reader, 0, 1+len(hs))
	readers = append(readers, bytes.NewReader(hdrBytes))
	for i, rc := range hs {
		readers = append(readers, io.LimitReader(rc, plan.clip.Parts[i].BodySize()))
	}
	hashes, totalCT, err := sealRelayChunks(ctx, io.MultiReader(readers...), cc, plainTotal, chunkSize, totalChunks, saveChunk)
	if err != nil {
		return relaycrypto.SealEnvelopeInput{}, nil, err
	}
	if totalCT > plan.effectiveMax {
		return relaycrypto.SealEnvelopeInput{}, nil, fault.New(api.CodeLimitExceeded, "encrypted payload exceeds relay limit")
	}

	ttl := cli.EnvelopeTTL(ctx)
	now := time.Now()
	params := relaycrypto.SealEnvelopeInput{
		RelayOrigin:          origin,
		TransferID:           plan.clip.ID,
		RecipientPK:          plan.peerPK,
		CreatedMs:            now.UnixMilli(),
		ExpiresMs:            now.Add(ttl).UnixMilli(),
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
