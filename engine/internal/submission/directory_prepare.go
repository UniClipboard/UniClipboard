package submission

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"path"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/sourceapp"
)

var errDirectoryCrossNetworkLimit = policy.CrossNetworkFileLimitError()

// AutomaticDirectory reports whether a clipboard directory reference should
// start asynchronous cross-network snapshot preparation.
func AutomaticDirectory(localOnly bool, sy api.SyncSettings) bool {
	return !localOnly && sy.Enabled && sy.Files && sy.Automatic && sy.Directories.Automatic
}

// One scan belongs to one submission. Only the immutable manifest survives it.
type directoryScan struct {
	ctx      context.Context
	manifest directory.Manifest
	listings []api.DirectoryListing
	files    []api.FileInput
	probe    *directoryProbe
	active   content.DirectoryFile
	digest   hash.Hash
	limits   api.Limits
	budget   int64
	total    int64
}

func (s *directoryScan) addRoot(p *content.Part) *fault.Error {
	if p.Desc.Kind != api.PartFile {
		return fault.New(api.CodeUnsupported, "directory selections cannot contain alternate formats")
	}
	src, isDir := p.Source.(api.DirectorySource)
	s.manifest.Roots = append(s.manifest.Roots, directory.Root{Name: p.Desc.Name, Directory: isDir})
	if !isDir {
		if p.Desc.MIME == directory.ReferenceMIME {
			return fault.New(api.CodeUnsupported, "directory source adapter unavailable")
		}
		return s.add(api.DirectoryEntry{Size: p.Desc.Size, Source: p.Source}, &p.Meta)
	}
	listing, err := src.ReadDirectory(s.ctx)
	if err != nil {
		return content.SourceErr(s.ctx, err)
	}
	for _, entry := range listing.Entries {
		if err := s.add(entry, nil); err != nil {
			return err
		}
	}
	s.listings = append(s.listings, listing)
	return nil
}

// Placeholder digests have the exact encoded length of the final SHA-256.
var pendingDirectoryHash = hex.EncodeToString(make([]byte, sha256.Size))

func (s *directoryScan) add(entry api.DirectoryEntry, expected *api.FileMeta) *fault.Error {
	m := &s.manifest
	if len(m.Entries) >= directory.MaxEntries {
		return fault.New(api.CodeLimitExceeded, "too many directory entries")
	}
	v := directory.Entry{Root: len(m.Roots) - 1, Path: entry.Path, Directory: entry.Directory, Size: entry.Size}
	if !entry.Directory {
		switch {
		case entry.Source == nil:
			return fault.New(api.CodeUnsupported, "selection source is unavailable")
		case entry.Size > s.budget-s.total:
			return errDirectoryCrossNetworkLimit
		case len(s.files) >= directory.MaxFiles || entry.Size > policy.FileByteLimit(s.limits) || entry.Size < 0:
			return fault.New(api.CodeLimitExceeded, "directory file limit exceeded")
		case entry.Size > s.limits.MaxTotalBytes-s.total:
			return fault.New(api.CodeLimitExceeded, "directory total limit exceeded")
		}
		meta, err := content.DirectoryFileMeta(s.ctx, entry.Source, expected)
		if err != nil {
			return content.SourceErr(s.ctx, err)
		}
		if meta.Size != entry.Size {
			return fault.New(api.CodeSourceChanged, "source changed during preparation")
		}
		s.total += entry.Size
		v.File, v.SHA256 = len(s.files), pendingDirectoryHash
		name := m.Roots[v.Root].Name
		if v.Path != "" {
			name = path.Base(v.Path)
		}
		reader := &snapshotReader{scan: s, source: entry.Source, expected: meta, entry: len(m.Entries)}
		s.files = append(s.files, api.FileInput{Name: name, Size: v.Size, Reader: reader})
	}
	m.Entries = append(m.Entries, v)
	return nil
}

// ImportContent drains one file through EOF before starting the next.
// Only the current file needs an open handle and a SHA-256 state.
type snapshotReader struct {
	scan     *directoryScan
	source   api.FileSource
	expected api.FileMeta
	entry    int
	end      error
}

func (r *snapshotReader) Read(b []byte) (int, error) {
	if r.end != nil {
		return 0, r.end
	}
	s := r.scan
	if s.active.Reader == nil {
		if _, err := s.active.Open(s.ctx, r.source, &r.expected); err != nil {
			return 0, content.InputErr(s.ctx, err)
		}
		if err := s.probe.observe(s.ctx, "file"); err != nil {
			return 0, err
		}
		s.digest.Reset()
	}
	n, err := s.active.Reader.Read(b)
	_, _ = s.digest.Write(b[:n])
	if errors.Is(err, io.EOF) {
		s.active.Close()
		if _, check := content.DirectoryFileMeta(s.ctx, r.source, &r.expected); check != nil {
			err = content.InputErr(s.ctx, check)
		} else {
			s.manifest.Entries[r.entry].SHA256 = hex.EncodeToString(s.digest.Sum(nil))
		}
	}
	// CopyN can consume the final bytes and suppress their accompanying error.
	// Preserve it for the mandatory end-of-input check.
	r.end = err
	return n, err
}

func (s *directoryScan) input(source *sourceapp.Application) (api.ContentInput, *fault.Error) {
	m := &s.manifest
	sizes := make([]int64, len(s.files))
	for i, file := range s.files {
		sizes[i] = file.Size
	}
	if err := m.Validate(sizes); err != nil {
		return api.ContentInput{}, fault.New(api.CodeInvalidArgument, "invalid selected directory structure")
	}
	initial, _ := json.Marshal(m)
	if len(initial) > directory.MaxManifest {
		return api.ContentInput{}, fault.New(api.CodeLimitExceeded, "directory manifest limit exceeded")
	}
	return api.ContentInput{
		Representations:   []api.RepresentationInput{{MIME: directory.MIME, Size: int64(len(initial)), Reader: bytes.NewReader(initial)}},
		SourceApplication: source,
		Files:             s.files,
	}, nil
}

// prepareDirectory consumes no input reference and returns one new content
// reference. All payload bytes are reserved and copied by ImportContent.
func (s *Service) prepareDirectory(ctx context.Context, c *content.Object, entry *operations.SubmissionEntry, req *SubmitRequest) (*content.Object, *fault.Error) {
	s.rt.Lock()
	sy := s.pol.Settings.Sync
	scan := directoryScan{
		ctx: ctx, probe: &s.directoryProbe,
		limits: s.pol.Settings.Limits, budget: sy.CrossNetworkFileMaxBytes,
	}
	backends := s.deliv.BackendsLocked()
	backendIDs := make([]api.PluginID, len(backends))
	for i, b := range backends {
		backendIDs[i] = b.ID()
	}
	allowed := len(backends) != 0 && s.pol.CapturePolicyLocked(backendIDs).Files
	if !allowed && req.BackendIDs == nil && sy.Enabled && sy.Files && policy.OutboundLanDirect(sy) && s.pol.BackendPolicyLocked(api.LANInstance).Files {
		allowed = s.deliv.HasLANRecipient(req.DeviceIDs)
	}
	s.rt.Unlock()
	switch {
	case !sy.Enabled || !sy.Files:
		return nil, fault.New(api.CodeSyncDisabled, "directory send is disabled")
	case !allowed:
		return nil, fault.New(api.CodeSyncDisabled, "directory send is disabled by backend policy")
	case scan.budget == 0:
		return nil, errDirectoryCrossNetworkLimit
	}
	s.setSubmissionStage(entry, "scanning")
	if err := s.directoryProbe.observe(ctx, "scan"); err != nil {
		return nil, fault.Context(err)
	}
	if len(c.Parts) > directory.MaxRoots {
		return nil, fault.New(api.CodeLimitExceeded, "too many selected roots")
	}
	for _, p := range c.Parts {
		if err := scan.addRoot(p); err != nil {
			return nil, err
		}
	}
	in, failure := scan.input(c.Source)
	if failure != nil {
		return nil, failure
	}
	s.setSubmissionStage(entry, "preparing")
	if err := s.directoryProbe.observe(ctx, "snapshot"); err != nil {
		return nil, fault.Context(err)
	}
	return s.importDirectory(&scan, in)
}

func (s *Service) importDirectory(scan *directoryScan, in api.ContentInput) (*content.Object, *fault.Error) {
	ctx := scan.ctx
	scan.digest = sha256.New()
	defer scan.active.Close()
	h, err := s.ImportContent(ctx, in)
	if err != nil {
		return nil, fault.As(err)
	}
	defer func() { _ = s.cs.Release(h.LeaseID) }()
	for _, listing := range scan.listings {
		if listing.Verify == nil {
			return nil, fault.New(api.CodeInvalidArgument, "invalid directory listing")
		}
		if err := listing.Verify(ctx); err != nil {
			return nil, content.SourceErr(ctx, err)
		}
	}
	// This private lease has not escaped. Import placed the sole representation
	// before the files in exactly the order validated by the manifest.
	c, failure := s.cs.Lookup(h.LeaseID, true)
	if failure != nil {
		return nil, failure
	}
	c.SealDirectory(scan.manifest)
	return c, nil
}
