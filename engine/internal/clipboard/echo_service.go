package clipboard

import (
	"context"
	"io"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/store"
)

type clipboardPeers struct{ s *Service }

func (p clipboardPeers) RecentReceipts() []Receipt {
	p.s.rt.Lock()
	defer p.s.rt.Unlock()
	return p.s.state.RecentReceipts()
}

func trustedClipboardPeer(d store.Device) bool {
	return d.Trust == store.TrustTrusted
}

func (p clipboardPeers) TrustedRevision(peer string) (int64, bool) {
	d, err := p.s.st.Device(peer)
	return d.Revision, err == nil && trustedClipboardPeer(d)
}

func (p clipboardPeers) HasTrustedPeer() bool {
	devs, err := p.s.st.Devices()
	return err == nil && slices.ContainsFunc(devs, trustedClipboardPeer)
}

type echoSource struct {
	c *content.Object
}

func (s echoSource) Summary() (string, int, int64) {
	return string(observability.DiagnosticKind(s.c)), len(s.c.Parts), s.c.Total
}

func (s echoSource) Part(index int) Part {
	p := s.c.Parts[index]
	return Part{
		MIME: p.Desc.MIME, Name: p.Desc.Name, Size: p.Desc.Size, Data: p.Data, SHA256: p.SHA256,
		RegularFile: p.Desc.Kind == content.PartFile && p.Desc.MIME != directory.ReferenceMIME,
	}
}

func (s echoSource) WriteFile(ctx context.Context, index int, dst io.Writer) bool {
	p := s.c.Parts[index]
	r, err := content.OpenPart(ctx, p)
	if err != nil {
		return false
	}
	_, readErr := io.CopyN(dst, content.ContextReader{Context: ctx, Reader: r}, p.Desc.Size)
	extraErr := content.ExpectEOF(ctx, r)
	closeErr := r.Close()
	return readErr == nil && extraErr == nil && closeErr == nil
}

func (s echoSource) ReadImage(ctx context.Context, index int) []byte {
	p := s.c.Parts[index]
	r, err := content.OpenPart(ctx, p)
	if err != nil {
		return nil
	}
	data, readErr := io.ReadAll(io.LimitReader(content.ContextReader{Context: ctx, Reader: r}, p.Desc.Size+1))
	_ = r.Close()
	if readErr != nil {
		return nil
	}
	return data
}

// EchoFromPeer computes the echo-suppression fingerprint for a remote receive.
func (s *Service) EchoFromPeer(ctx context.Context, c *content.Object, peer ids.Device, ephemeral bool) Receipt {
	return FromPeer(ctx, clipboardPeers{s}, string(peer), ephemeral, echoSource{c})
}

// SuppressEcho reports whether an automatic local observation echoes a recent remote receive.
func (s *Service) SuppressEcho(ctx context.Context, c *content.Object, observedAt time.Time) bool {
	s.rt.Lock()
	enabled := s.pol.Settings.Sync.Enabled && s.pol.Settings.Sync.Automatic
	s.rt.Unlock()
	return enabled && Suppress(ctx, clipboardPeers{s}, echoSource{c}, observedAt)
}
