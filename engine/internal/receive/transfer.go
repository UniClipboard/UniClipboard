package receive

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/wire"
)

// TransferBackendID names the origin of content that arrived over a temporary transfer.
const TransferBackendID ids.Plugin = "unic.transfer"

const transferChannel = "transfer"

type TransferPart struct {
	File bool
	MIME string
	Name string
	Size int64
}

type TransferOffer struct {
	TransferID, View string
	Parts            []TransferPart
}

type TransferRepresentation struct {
	MIME string
	Data []byte
}

type TransferFile struct {
	Name string
	Path string
	Size int64
}

type TransferContent struct {
	Representations []TransferRepresentation
	Files           []TransferFile
}

type TransferInbox struct {
	Dir  string
	done func(clip.Snapshot, string, bool)
}

// AdmitTransfer decides whether the engine accepts a temporary transfer offer.
func (s *Service) AdmitTransfer(ctx context.Context, offer TransferOffer) (*TransferInbox, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	if offer.TransferID == "" || offer.View == "" || len(offer.Parts) == 0 || len(offer.Parts) > wire.MaxParts {
		return nil, fault.New(fault.InvalidArgument, "invalid transfer offer")
	}
	var total int64
	parts := make([]ReceivePart, len(offer.Parts))
	for i, p := range offer.Parts {
		if p.Size < 0 || (!p.File && p.Size == 0) || (p.File && (p.Name == "" || len(p.Name) > 255)) {
			return nil, fault.New(fault.InvalidArgument, "invalid transfer offer")
		}
		if (p.File && p.Size > wire.MaxFileBytes) || (!p.File && p.Size > wire.MaxPartBytes) {
			return nil, fault.New(fault.LimitExceeded, "transfer part is too large")
		}
		total += p.Size
		parts[i] = ReceivePart{File: p.File, Size: p.Size, MIME: strings.ToLower(strings.TrimSpace(p.MIME))}
	}
	if total > wire.MaxTotal {
		return nil, fault.New(fault.LimitExceeded, "transfer is too large")
	}
	adm, ok := s.AdmitReceive(ReceiveRequest{
		Backend: TransferBackendID, Channel: transferChannel, Ephemeral: true,
		Transfer: offer.TransferID, View: offer.View, Total: total, Parts: parts,
	})
	if !ok {
		return nil, fault.New(fault.PermissionDenied, "the engine did not accept this transfer")
	}
	dir := filepath.Join(s.RecvDir(), ids.Hex(16))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		adm.Done(clip.Snapshot{}, "", false)
		return nil, fault.New(fault.Unavailable, "cannot prepare the transfer inbox")
	}
	return &TransferInbox{Dir: dir, done: adm.Done}, nil
}

// Complete hands the received content to the pipeline.
func (in *TransferInbox) Complete(c TransferContent) {
	var snap clip.Snapshot
	for _, r := range c.Representations {
		snap.Parts = append(snap.Parts, clip.Part{Format: r.MIME, Data: r.Data})
	}
	for _, f := range c.Files {
		snap.Files = append(snap.Files, clip.File{Name: f.Name, Path: f.Path, Size: f.Size})
	}
	in.done(snap, in.Dir, true)
}

// Abort drops the transfer and releases what admission reserved.
func (in *TransferInbox) Abort() { in.done(clip.Snapshot{}, in.Dir, false) }
