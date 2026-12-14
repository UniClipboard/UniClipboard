package usecase

import (
	"context"
	"io"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/store"
)

type clipboardPeers struct{ e *Node }

func (p clipboardPeers) RecentReceipts() []clipboard.Receipt {
	p.e.lifetime.Lock()
	defer p.e.lifetime.Unlock()
	return p.e.clipboardLifecycle.RecentReceipts()
}

func trustedClipboardPeer(d store.Device) bool {
	return d.Trust == store.TrustTrusted
}

func (p clipboardPeers) TrustedRevision(peer string) (int64, bool) {
	d, err := p.e.st.Device(peer)
	return d.Revision, err == nil && trustedClipboardPeer(d)
}

func (p clipboardPeers) HasTrustedPeer() bool {
	devices, err := p.e.st.Devices()
	return err == nil && slices.ContainsFunc(devices, trustedClipboardPeer)
}

// echoSource only borrows the content already held by receive or submission.
type echoSource struct {
	e *Node
	c *content.Object
}

func (s echoSource) Summary() (string, int, int64) {
	return string(diagnosticKind(s.c)), len(s.c.Parts), s.c.Total
}

func (s echoSource) Part(index int) clipboard.Part {
	p := s.c.Parts[index]
	return clipboard.Part{MIME: p.Desc.MIME, Name: p.Desc.Name, Size: p.Desc.Size, Data: p.Data, SHA256: p.SHA256,
		RegularFile: p.Desc.Kind == content.PartFile && p.Desc.MIME != directory.ReferenceMIME}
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

func (e *Node) clipboardEchoFromPeer(ctx context.Context, c *content.Object, peer ids.Device, ephemeral bool) clipboard.Receipt {
	return clipboard.FromPeer(ctx, clipboardPeers{e}, string(peer), ephemeral, echoSource{e, c})
}

func (e *Node) suppressClipboardEcho(ctx context.Context, c *content.Object, observedAt time.Time) bool {
	e.lifetime.Lock()
	enabled := e.settings.Sync.Enabled && e.settings.Sync.Automatic
	e.lifetime.Unlock()
	return enabled && clipboard.Suppress(ctx, clipboardPeers{e}, echoSource{e, c}, observedAt)
}
