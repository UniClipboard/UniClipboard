package delivery

import (
	"context"
	"os"
	"slices"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

// OriginalImageUpgradeMessage identifies the upgrade hint on an unsupported
// original-image target for clients that localize the Engine error.
const OriginalImageUpgradeMessage = "the receiving device needs a newer version to receive original images"

// UnsupportedOriginalImage returns the stable unsupported fault for original images.
func UnsupportedOriginalImage() *fault.Error {
	return fault.New(api.CodeUnsupported, OriginalImageUpgradeMessage)
}

// SendSet is what will go out: the parts of a content that the sync settings
// allow, fixed at submission.
type SendSet struct {
	Content *content.Object
	Parts   []*content.Part
	facts   []policy.PartInfo // Same order as Parts, shared by immutable views.
	Hash    string
	Total   int64
}

func (s SendSet) HasLargeFile() bool {
	if s.Total <= wire.LegacyMaxFileBytes {
		return false
	}
	for _, part := range s.Parts {
		if part.Desc.Kind == api.PartFile && part.Desc.Size > wire.LegacyMaxFileBytes {
			return true
		}
	}
	return false
}

func (s SendSet) ContainsOriginalImage() bool {
	return slices.ContainsFunc(s.Parts, func(p *content.Part) bool {
		return p.Desc.Kind == api.PartRepresentation && clip.IsOriginalImage(p.Desc.MIME)
	})
}

func (s SendSet) ContainsV2OriginalImage() bool {
	return slices.ContainsFunc(s.Parts, func(p *content.Part) bool {
		return p.Desc.Kind == api.PartRepresentation && clip.IsV2OriginalImage(p.Desc.MIME)
	})
}

func (s SendSet) HasTIFF() bool {
	return slices.ContainsFunc(s.Parts, func(p *content.Part) bool {
		return p.Desc.Kind == api.PartRepresentation && p.Desc.MIME == clip.TIFF
	})
}

func (s SendSet) SupportedBy(route store.RelayRoute) bool {
	return (route.OriginalImages || !s.ContainsOriginalImage()) &&
		(route.OriginalImagesV2 || !s.ContainsV2OriginalImage())
}

func policyParts(parts []*content.Part) []policy.PartInfo {
	out := make([]policy.PartInfo, len(parts))
	for i, p := range parts {
		out[i] = policy.PartInfo{
			IsFile: p.Desc.Kind == api.PartFile,
			MIME:   p.Desc.MIME,
			Size:   p.Desc.Size,
		}
	}
	return out
}

func PolicyLimits(lim api.Limits, crossNetworkMax int64) policy.Limits {
	return policy.Limits{
		MaxTotalBytes:            lim.MaxTotalBytes,
		MaxFileBytes:             policy.FileByteLimit(lim),
		CrossNetworkFileMaxBytes: crossNetworkMax,
	}
}

// Select narrows a view. Per-device policy can never restore an omitted part.
func (s SendSet) Select(sy api.BackendSyncPolicy, originals bool) SendSet {
	return s.selectFormats(sy, func(string) bool { return originals })
}

func (s SendSet) selectFormats(sy api.BackendSyncPolicy, originalAllowed func(string) bool) SendSet {
	indices := policy.Rules(sy).SelectParts(policy.Send, s.facts, originalAllowed)
	if len(indices) != len(s.Parts) {
		parts := make([]*content.Part, len(indices))
		facts := make([]policy.PartInfo, len(indices))
		for i, j := range indices {
			parts[i], facts[i] = s.Parts[j], s.facts[j]
		}
		s.Parts, s.facts, s.Hash = parts, facts, ""
	}
	if s.Hash == "" {
		s.Total = 0
		for _, p := range s.facts {
			s.Total += p.Size
		}
		s.Hash = content.HashParts(s.Parts)
	}
	return s
}

// ContentParts describes the original parts before applying backend policy.
func ContentParts(c *content.Object) SendSet {
	return SendSet{Content: c, Parts: c.Parts, facts: policyParts(c.Parts)}
}

func ImageFileSendSet(ctx context.Context, c *content.Object) (SendSet, *fault.Error) {
	part, hash, err := content.ImageFilePNG(ctx, c)
	if err != nil || part == nil {
		return SendSet{}, err
	}
	parts := []*content.Part{part}
	return SendSet{Content: c, Parts: parts, facts: policyParts(parts), Hash: hash, Total: part.Desc.Size}, nil
}

func RelayBodySize(message wire.Clip) int64 {
	var size int64
	for _, part := range message.Parts {
		size += part.BodySize()
	}
	return size
}

// RelayBodies owns the ciphertext for a send. Original images and online
// continuations stage it on disk under the same storage reservation.
type RelayBodies struct {
	Memory [][]byte
	File   *os.File
	Stride int64
	Total  int64
	Budget *content.Store
}

func ReserveRelayFile(cs *content.Store, chunkSize int, total int64) (RelayBodies, bool) {
	if cs.Reserve(total) != 0 {
		return RelayBodies{}, false
	}
	return RelayBodies{Stride: int64(chunkSize) + relaycrypto.GCMTagSize, Total: total, Budget: cs}, true
}

func NewRelayChunkBodies(cs *content.Store, recvDir string, set SendSet, chunkSize, count int, plainTotal int64) (RelayBodies, error) {
	if !set.ContainsOriginalImage() {
		return RelayBodies{Memory: make([][]byte, count)}, nil
	}
	bodies, ok := ReserveRelayFile(cs, chunkSize, plainTotal+int64(count)*relaycrypto.GCMTagSize)
	if !ok {
		return RelayBodies{}, fault.New(api.CodeResourceExhausted, "not enough storage to stage relay image")
	}
	if err := bodies.Open(recvDir, "outgoing-relay-image-"); err != nil {
		bodies.Close()
		return RelayBodies{}, fault.New(api.CodeUnavailable, "cannot stage relay image")
	}
	return bodies, nil
}

func (b *RelayBodies) Open(dir, pattern string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, pattern)
	b.File = file
	return err
}

func (b *RelayBodies) Close() {
	if b.File != nil {
		_ = b.File.Close()
		_ = os.Remove(b.File.Name())
	}
	if b.Budget != nil {
		b.Budget.Refund(b.Total)
	}
}

func (b RelayBodies) Size(index int) int64 {
	if b.File == nil {
		return int64(len(b.Memory[index]))
	}
	return min(b.Stride, b.Total-int64(index)*b.Stride)
}

func (b RelayBodies) Write(index int, data []byte) error {
	if b.File == nil {
		b.Memory[index] = data
		return nil
	}
	if _, err := b.File.WriteAt(data, int64(index)*b.Stride); err != nil {
		return fault.New(api.CodeUnavailable, "cannot stage relay image")
	}
	return nil
}

func (b RelayBodies) ReadChunk(index int) ([]byte, error) {
	if b.File == nil {
		return b.Memory[index], nil
	}
	data := make([]byte, b.Size(index))
	if _, err := b.File.ReadAt(data, int64(index)*b.Stride); err != nil {
		return nil, fault.New(api.CodeUnavailable, "cannot read relay image chunk")
	}
	return data, nil
}
