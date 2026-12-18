package clipboard

import (
	"bufio"
	"context"
	"io"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/internal/imagecapture"
	"github.com/uniclipboard/unic/internal/store"
)

func (s *PeerState) RecentReceipts() []Receipt {
	s.rt.Lock()
	defer s.rt.Unlock()
	return s.state.RecentReceipts()
}

func trustedClipboardPeer(d store.Device) bool {
	return d.Trust == store.TrustTrusted
}

func (s *PeerState) TrustedRevision(peer string) (int64, bool) {
	d, err := s.st.Device(peer)
	return d.Revision, err == nil && trustedClipboardPeer(d)
}

func (s *PeerState) HasTrustedPeer() bool {
	devs, err := s.st.Devices()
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
		RegularFile: p.Desc.Kind == api.PartFile && p.Desc.MIME != directory.ReferenceMIME,
	}
}

func (s echoSource) WriteFile(ctx context.Context, index int, dst io.Writer) bool {
	p := s.c.Parts[index]
	r, err := content.OpenPart(ctx, p)
	if err != nil {
		return false
	}
	var source io.Reader = content.ContextReader{Context: ctx, Reader: r}
	// A single image file is also eligible for an intentional same-image
	// copy. Do not classify it as a text/file echo based on bytes alone.
	if len(s.c.Parts) == 1 {
		reader := bufio.NewReaderSize(source, 512)
		header, _ := reader.Peek(512)
		if imagecapture.HeaderMIME(header, p.Desc.Size) != "" {
			_ = r.Close()
			return false
		}
		source = reader
	}
	_, readErr := io.CopyN(dst, source, p.Desc.Size)
	extraErr := content.ExpectEOF(ctx, source)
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
func (s *PeerState) EchoFromPeer(ctx context.Context, c *content.Object, peer api.DeviceID, ephemeral bool) Receipt {
	return FromPeer(ctx, s, string(peer), ephemeral, echoSource{c})
}

// SuppressEcho reports whether an automatic local observation echoes a recent remote receive.
func (s *PeerState) SuppressEcho(ctx context.Context, c *content.Object, observedAt time.Time) bool {
	s.rt.Lock()
	enabled := s.pol.Settings.Sync.Enabled && s.pol.Settings.Sync.Automatic
	s.rt.Unlock()
	return enabled && Suppress(ctx, s, echoSource{c}, observedAt)
}
