package receive

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/wire"
)

const transferChannel = "transfer"

type TransferInbox struct {
	Dir  string
	done func(clip.Snapshot, string, bool)
}

// AdmitTransfer decides whether the engine accepts a temporary transfer offer.
func (s *Service) AdmitTransfer(ctx context.Context, offer api.TransferOffer) (*TransferInbox, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	if offer.TransferID == "" || offer.View == "" || len(offer.Parts) == 0 || len(offer.Parts) > wire.MaxParts {
		return nil, fault.New(api.CodeInvalidArgument, "invalid transfer offer")
	}
	var total int64
	parts := make([]ReceivePart, len(offer.Parts))
	for i, p := range offer.Parts {
		if p.Size < 0 || (!p.File && p.Size == 0) || (p.File && (p.Name == "" || len(p.Name) > 255)) {
			return nil, fault.New(api.CodeInvalidArgument, "invalid transfer offer")
		}
		if (p.File && p.Size > wire.MaxFileBytes) || (!p.File && p.Size > wire.MaxPartBytes) {
			return nil, fault.New(api.CodeLimitExceeded, "transfer part is too large")
		}
		total += p.Size
		parts[i] = ReceivePart{File: p.File, Size: p.Size, MIME: strings.ToLower(strings.TrimSpace(p.MIME))}
	}
	if total > wire.MaxTotal {
		return nil, fault.New(api.CodeLimitExceeded, "transfer is too large")
	}
	adm, ok := s.AdmitReceive(ReceiveRequest{
		Backend: api.TransferBackendID, Channel: transferChannel, Ephemeral: true,
		Transfer: offer.TransferID, View: offer.View, Total: total, Parts: parts,
	})
	if !ok {
		return nil, fault.New(api.CodePermissionDenied, "the engine did not accept this transfer")
	}
	dir := filepath.Join(s.RecvDir(), ids.Hex(16))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		adm.Done(clip.Snapshot{}, "", false)
		return nil, fault.New(api.CodeUnavailable, "cannot prepare the transfer inbox")
	}
	return &TransferInbox{Dir: dir, done: adm.Done}, nil
}

// Complete hands the received content to the pipeline.
func (in *TransferInbox) Complete(c api.TransferContent) {
	// Installed parts outlive Complete. The caller may reuse each buffer on return.
	var snap clip.Snapshot
	for _, r := range c.Representations {
		snap.Parts = append(snap.Parts, clip.Part{Format: r.MIME, Data: slices.Clone(r.Data)})
	}
	for _, f := range c.Files {
		snap.Files = append(snap.Files, clip.File{Name: f.Name, Path: f.Path, Size: f.Size})
	}
	in.done(snap, in.Dir, true)
}

// Abort drops the transfer and releases what admission reserved.
func (in *TransferInbox) Abort() { in.done(clip.Snapshot{}, in.Dir, false) }
