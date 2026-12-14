package content

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"slices"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/directory"
)

// MimeDirectory identifies a structured tree manifest, not a text alternative.
const MimeDirectory = directory.MIME

func DirectoryReference(c *Object) bool { return c.DirectoryPart(directory.ReferenceMIME) != nil }

func (c *Object) DirectoryPart(mime string) *Part {
	for _, p := range c.Parts {
		if p.Desc.MIME == mime {
			return p
		}
	}
	return nil
}

// File indices refer to the file subset, not to the full part list. Keep the
// association when a staged payload becomes a cache or host reference.
type directorySnapshot struct {
	manifest *directory.Manifest
	part     *Part
	files    []*Part
}

// SealDirectory replaces the provisional digest table before a locally
// imported snapshot leaves the preparation scope.
func (c *Object) SealDirectory(m directory.Manifest) {
	data, _ := json.Marshal(m)
	c.Parts[0].Data = data
	c.tree = &directorySnapshot{manifest: &m, part: c.Parts[0], files: c.Parts[1:]}
}

// Manifest installs the immutable index before any caller can use
// it. Ordinary file batches do not allocate a size list or a directory index.
func Manifest(c *Object) (*directory.Manifest, *fault.Error) {
	c.treeMu.Lock()
	defer c.treeMu.Unlock()
	if c.tree != nil {
		return c.tree.manifest, nil
	}
	var part *Part
	for _, p := range c.Parts {
		if p.Desc.MIME != directory.MIME {
			continue
		}
		if part != nil {
			return nil, fault.New(fault.InvalidArgument, "duplicate directory manifest")
		}
		if p.Data != nil || p.Path != "" {
			part = p
		}
	}
	if part == nil {
		return nil, nil
	}
	data := part.Data
	if data == nil {
		if part.Desc.Size < 0 || part.Desc.Size > directory.MaxManifest {
			return nil, fault.New(fault.InvalidArgument, "invalid directory manifest")
		}
		var err *fault.Error
		data, err = ReadBlob(part.Path, part.Desc.Size)
		if err != nil {
			return nil, err
		}
	}
	var files []*Part
	var sizes []int64
	for _, p := range c.Parts {
		if p.Desc.Kind == PartFile {
			files = append(files, p)
			sizes = append(sizes, p.Desc.Size)
		}
	}
	m, err := directory.Decode(data, sizes)
	if err != nil {
		return nil, fault.New(fault.InvalidArgument, "invalid directory manifest")
	}
	c.tree = &directorySnapshot{manifest: m, part: part, files: files}
	return m, nil
}

// verifyDirectory checks all member hashes before any receive publication.
func verifyDirectory(ctx context.Context, c *Object) *fault.Error {
	m, err := Manifest(c)
	if err != nil || m == nil {
		return err
	}
	digest := sha256.New()
	for _, entry := range m.Entries {
		if entry.Directory {
			continue
		}
		r, err := OpenPart(ctx, c.tree.files[entry.File])
		if err != nil {
			return err
		}
		digest.Reset()
		if err := readDirectoryMember(ctx, digest, r, entry.Size); err != nil || hex.EncodeToString(digest.Sum(nil)) != entry.SHA256 {
			return fault.New(fault.InvalidArgument, "directory payload integrity failed")
		}
	}
	return nil
}

// Verification and cross-device copies use the same bounded read, including
// the trailing byte check. Consume ownership of r on every exit.
func readDirectoryMember(ctx context.Context, dst io.Writer, r io.ReadCloser, size int64) *fault.Error {
	defer func() { _ = r.Close() }()
	if _, err := io.CopyN(dst, ContextReader{ctx, r}, size); err != nil {
		return InputErr(ctx, err)
	}
	return ExpectEOF(ctx, r)
}

// Keep the SDK callback and its borrowed readers inside one lifetime.
func offerDirectory(ctx context.Context, tree *directorySnapshot, storeDirectory func(context.Context, ReceivedDirectory) (StoredDirectory, error)) (StoredDirectory, error) {
	files := LendDirectory(func(i int) (io.ReadCloser, error) {
		if i < 0 || i >= len(tree.files) {
			return nil, fault.New(fault.InvalidArgument, "invalid directory member")
		}
		r, err := OpenPart(ctx, tree.files[i])
		if err != nil {
			return nil, err
		}
		return r, nil
	})
	defer files.Close()
	m := tree.manifest
	return storeDirectory(ctx, ReceivedDirectory{
		Manifest: directory.Manifest{Roots: slices.Clone(m.Roots), Entries: slices.Clone(m.Entries)},
		OpenFile: files.Open,
	})
}

func storeReceivedDirectory(ctx context.Context, c *Object, m *directory.Manifest, storeDirectory func(context.Context, ReceivedDirectory) (StoredDirectory, error)) (failure *fault.Error) {
	unavailable := fault.New(fault.Unavailable, "custom directory storage failed")
	defer func() {
		if recover() != nil {
			failure = unavailable
		}
	}()
	if storeDirectory == nil {
		return fault.New(fault.Unsupported, "host cannot store directories")
	}
	tree := c.tree
	stored, err := offerDirectory(ctx, tree, storeDirectory)
	if err != nil || len(stored.Files) != len(tree.files) || len(stored.Roots) != len(m.Roots) {
		return unavailable
	}
	roots, _ := json.Marshal(stored.Roots)
	if len(roots) > 65536 {
		return fault.New(fault.LimitExceeded, "custom directory roots exceed limit")
	}
	// Validate the whole result before transferring ownership of any member.
	metas := make([]FileMeta, len(tree.files))
	for i, src := range stored.Files {
		if src == nil || src.PersistentRef() == "" {
			return unavailable
		}
		meta, err := DirectoryFileMeta(ctx, src, nil)
		if err != nil {
			return unavailable
		}
		if meta.Size != tree.files[i].Desc.Size {
			return fault.New(fault.SourceChanged, "custom directory member changed")
		}
		metas[i] = meta
	}
	for i, p := range tree.files {
		p.Source, p.Meta, p.Path, p.Desc.Referenced = stored.Files[i], metas[i], "", true
		c.owned -= p.Desc.Size
	}
	tree.part.TreeRoots = slices.Clone(stored.Roots)
	return nil
}

// FolderEntry is one direct child of a listed folder.
type FolderEntry struct {
	Name      string
	Directory bool
	Size      int64
}

// FolderLister is implemented by a host directory source that can list one
// level of the live folder. It never recurses.
type FolderLister interface {
	ListFolder(ctx context.Context, limit int) (entries []FolderEntry, truncated bool, err error)
}
