package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf8"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/wire"
)

const (
	contentDirPrefix = "unic-content-"
	tombCap          = 8192
)

// clearTransientInbox removes interrupted temporary writes after the profile
// lock is acquired. Retained files belong to the cache ledger, not this scan.
func clearTransientInbox(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("temporary inbox is not a plain directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() && (entry.Name() == recvDirName || strings.HasPrefix(entry.Name(), contentDirPrefix)) {
			if err := root.RemoveAll(entry.Name()); err != nil {
				return err
			}
		}
	}
	return nil
}

// tomb remembers the most recent IDs that were released or freed, so that a
// repeated release is a success and a late use says "expired", not "unknown".
type tomb struct {
	set   map[string]struct{}
	queue []string
}

func (t *tomb) add(id string) {
	if t.set == nil {
		t.set = map[string]struct{}{}
	}
	if _, ok := t.set[id]; ok {
		return
	}
	t.set[id] = struct{}{}
	t.queue = append(t.queue, id)
	if len(t.queue) > tombCap {
		delete(t.set, t.queue[0])
		t.queue = t.queue[1:]
	}
}

func (t *tomb) has(id string) bool { _, ok := t.set[id]; return ok }

type partRec struct {
	treeRoots []string
	cache     string
	desc      PartDescriptor
	data      []byte     // representation
	path      string     // file or representation the engine owns
	sha256    string     // original image digest, in lowercase hexadecimal
	src       FileSource // file the host keeps
	meta      FileMeta   // what src reported at import
}

// contentObj is stored content. It lives while anything references it: a
// lease, an open reader (and, later, operations and received items).
type contentObj struct {
	source    *SourceApplication
	copyID    string
	treeMu    sync.Mutex
	treePaths []string
	cached    []string
	id        ContentID
	parts     []*partRec
	total     int64
	owned     int64 // bytes charged to the storage quota
	dir       string
	refs      int
	// Optional clipboard image for an eligible backend send view.
	fileImagePNG []byte

	// blobs are history blobs this content reads in place; they stay on disk
	// until the content is freed even if their record is deleted.
	blobs []string
	hist  *blobTracker
}

type leaseRec struct {
	c *contentObj
}

// receivedFileHooks supplies the optional host-owned storage paths.
type receivedFileHooks struct {
	file      func(context.Context, ReceivedFile) (PersistentFileSource, error)
	directory func(context.Context, ReceivedDirectory) (StoredDirectory, error)
	lan       *lanFileStorage
}

type contentStore struct {
	inboxDir      string
	receivedFiles receivedFileHooks
	cache         *fileCache // set during construction and kept through shutdown
	mu            sync.Mutex
	contents      map[ContentID]*contentObj
	leases        map[LeaseID]*leaseRec
	gone          tomb
	stored        int64
	readers       map[*ContentReader]struct{}

	historyBytes *atomic.Int64
	limit        atomic.Int64
	ceiling      int64
	importFloor  int64
}

func newContentStore(inboxDir string, historyBytes *atomic.Int64, ceiling, floor, limit int64, receivedFiles receivedFileHooks) *contentStore {
	cs := &contentStore{
		inboxDir: inboxDir, receivedFiles: receivedFiles,
		contents: map[ContentID]*contentObj{}, leases: map[LeaseID]*leaseRec{}, readers: map[*ContentReader]struct{}{},
		historyBytes: historyBytes, ceiling: ceiling, importFloor: floor,
	}
	cs.limit.Store(limit)
	return cs
}

func (cs *contentStore) storageLimit() int64 {
	return max(min(cs.limit.Load(), cs.ceiling), cs.importFloor)
}

func (cs *contentStore) cachedBytes() int64 {
	if cs.cache == nil {
		return 0
	}
	return cs.cache.bytes.Load()
}

func (cs *contentStore) availableLocked() int64 {
	return cs.storageLimit() - cs.stored - cs.historyBytes.Load() - cs.cachedBytes()
}

// storageNeeded calculates the additional bytes a write needs. A history
// commit can credit the staged content it is about to replace.
func (cs *contentStore) storageNeeded(n int64, staged *contentObj) int64 {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	available := cs.availableLocked()
	if staged != nil {
		available += staged.owned
	}
	return n - available
}

func (cs *contentStore) tryReserve(n int64) bool {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if n > cs.availableLocked() {
		return false
	}
	cs.stored += n
	return true
}

func (cs *contentStore) releaseStored(n int64) {
	cs.mu.Lock()
	cs.stored -= n
	cs.mu.Unlock()
}

// registerLocked publishes freshly built content and assigns its first reference
// to the caller. The caller has already reserved any owned bytes.
func (cs *contentStore) registerLocked(c *contentObj) {
	c.refs = 1
	cs.contents[c.id] = c
}

func (cs *contentStore) register(c *contentObj) {
	cs.mu.Lock()
	cs.registerLocked(c)
	cs.mu.Unlock()
}

// adoptLeaseLocked gives an existing reference to a lease.
func (cs *contentStore) adoptLeaseLocked(c *contentObj, lease LeaseID) {
	cs.leases[lease] = &leaseRec{c: c}
}

func (cs *contentStore) retainLeaseLocked(c *contentObj, lease LeaseID) {
	cs.retainLocked(c)
	cs.adoptLeaseLocked(c, lease)
}

func (cs *contentStore) retainLease(c *contentObj, lease LeaseID) {
	cs.mu.Lock()
	cs.retainLeaseLocked(c, lease)
	cs.mu.Unlock()
}

func (cs *contentStore) retainLocked(c *contentObj) {
	c.refs++
}

func (cs *contentStore) retain(c *contentObj) {
	cs.mu.Lock()
	cs.retainLocked(c)
	cs.mu.Unlock()
}

// unrefLocked drops one reference; at zero the content is forgotten and its
// owned directory is returned for the caller to delete outside the lock.
func (cs *contentStore) unrefLocked(c *contentObj) (dir string) {
	c.refs--
	if c.refs > 0 {
		return ""
	}
	delete(cs.contents, c.id)
	cs.gone.add(string(c.id))
	cs.stored -= c.owned
	if len(c.cached) > 0 && cs.cache != nil {
		cs.cache.release(c.cached)
	}
	if len(c.blobs) > 0 {
		c.hist.release(c.blobs) // leaf lock; may unlink doomed blobs
	}
	return c.dir
}

func (cs *contentStore) unref(c *contentObj) {
	cs.mu.Lock()
	dir := cs.unrefLocked(c)
	cs.mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func (cs *contentStore) descriptor(c *contentObj) ContentDescriptor {
	d := ContentDescriptor{SourceApplication: c.source.Clone(), ID: c.id, TotalSize: c.total, Parts: make([]PartDescriptor, len(c.parts))}
	for i, p := range c.parts {
		d.Parts[i] = p.desc
	}
	return d
}

// ctxReader makes reads stop when ctx ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// expectEOF checks that r has nothing more to give.
func expectEOF(ctx context.Context, r io.Reader) *Error {
	var b [1]byte
	for i := 0; i < 100; i++ {
		n, err := ctxReader{ctx, r}.Read(b[:])
		if n > 0 {
			return newErr(CodeInvalidArgument, "the input is longer than its declared size")
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return inputErr(ctx, err)
		}
	}
	return newErr(CodeInvalidArgument, "the input does not end")
}

func inputErr(ctx context.Context, err error) *Error {
	var ee *Error
	if errors.As(err, &ee) {
		return ee
	}
	if ctx.Err() != nil {
		return ctxErr(ctx.Err())
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return newErr(CodeInvalidArgument, "the input is shorter than its declared size")
	}
	return newErr(CodeInvalidArgument, "the input could not be read")
}

// sourceErr classifies a FileSource failure without forwarding its text.
func sourceErr(ctx context.Context, err error) *Error {
	var ee *Error
	switch {
	case errors.As(err, &ee):
		return ee
	case ctx.Err() != nil:
		return ctxErr(ctx.Err())
	case errors.Is(err, fs.ErrNotExist):
		return newErr(CodeSourceChanged, "the file is gone")
	case errors.Is(err, fs.ErrPermission):
		return newErr(CodeSourceChanged, "the file can no longer be opened (permission)")
	}
	return newErr(CodeUnavailable, "cannot open the file")
}

type writeErr struct {
	w   io.Writer
	err error
}

func (w *writeErr) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err != nil {
		w.err = err
	}
	return n, err
}

func (e *Engine) newID() string { return string(e.instance) + "-" + randHex(8) }

// foreign reports whether id was made by another instance.
func (e *Engine) foreign(id string) bool { return !strings.HasPrefix(id, string(e.instance)+"-") }

// ImportContent stores content so it can be sent. Original encoded image
// representations are stored in private files. Other representations are copied into memory.
// Files are copied (Reader) or kept where they are (Source). It returns a lease
// the caller must release. On any error nothing is left behind.
func (e *Engine) ImportContent(ctx context.Context, in ContentInput) (ContentHandle, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return ContentHandle{}, gerr
	}
	defer release()
	return e.importContent(ctx, in)
}

func (e *Engine) importContent(ctx context.Context, in ContentInput) (ContentHandle, error) {
	e.mu.Lock()
	lim := e.settings.value.Limits
	e.mu.Unlock()

	if in.SourceApplication.Validate() != nil {
		return ContentHandle{}, newErr(CodeInvalidArgument, "invalid source application metadata")
	}
	if len(in.Representations)+len(in.Files) == 0 {
		return ContentHandle{}, newErr(CodeInvalidArgument, "the content is empty")
	}
	if len(in.Representations)+len(in.Files) > wire.MaxParts && !localFileReferences(in) {
		return ContentHandle{}, newErr(CodeLimitExceeded, "too many parts")
	}
	var total, owned int64
	seen := map[string]bool{}
	mimes := make([]string, len(in.Representations))
	for i, r := range in.Representations {
		m := strings.ToLower(strings.TrimSpace(r.MIME))
		switch {
		case !contains(coreFormats, m) && m != directory.MIME:
			return ContentHandle{}, newErr(CodeUnsupported, "unsupported format")
		case seen[m]:
			return ContentHandle{}, newErr(CodeInvalidArgument, "a format appears twice")
		case r.Reader == nil || r.Size <= 0:
			return ContentHandle{}, newErr(CodeInvalidArgument, "a representation is empty")
		case r.Size > representationLimit(m):
			return ContentHandle{}, newErr(CodeLimitExceeded, "a representation is over the size limit")
		}
		seen[m], mimes[i] = true, m
		total += r.Size
		owned += r.Size
	}
	names := make([]string, len(in.Files))
	for i, f := range in.Files {
		switch {
		case strings.TrimSpace(f.Name) == "" || len(f.Name) > 255:
			return ContentHandle{}, newErr(CodeInvalidArgument, "a file needs a name of at most 255 bytes")
		case (f.Reader == nil) == (f.Source == nil):
			return ContentHandle{}, newErr(CodeInvalidArgument, "give a file either a Reader or a Source")
		case f.Size < 0:
			return ContentHandle{}, newErr(CodeInvalidArgument, "negative file size")
		case f.Reader != nil && f.Size > wire.MaxFileBytes:
			return ContentHandle{}, newErr(CodeLimitExceeded, "a file is over the size limit")
		case f.Size > math.MaxInt64-total:
			return ContentHandle{}, newErr(CodeLimitExceeded, "the content is over the size limit")
		}
		names[i] = wire.SafeName(f.Name)
		total += f.Size
		if f.Reader != nil {
			owned += f.Size
		}
	}
	if owned > wire.MaxTotal || owned > lim.MaxTotalBytes {
		return ContentHandle{}, newErr(CodeLimitExceeded, "the content is over the size limit")
	}

	owned += int64(len(in.SourceApplication.Encode()))
	cs := e.cs
	if !e.reserveStored(owned, false) { // history may give way, received entries are not touched
		return ContentHandle{}, retryable(newErr(CodeResourceExhausted, "not enough storage for this content"))
	}
	var fileImagePNG []byte
	if len(in.Files) == 1 && len(in.FileImagePNG) > 0 && len(in.FileImagePNG) <= maxImageFileBytes && e.wantsClipboardFileImage() {
		if _, isDirectory := in.Files[0].Source.(DirectorySource); !isDirectory {
			if _, err := png.DecodeConfig(bytes.NewReader(in.FileImagePNG)); err == nil {
				size := int64(len(in.FileImagePNG))
				if cs.tryReserve(size) {
					owned += size
					fileImagePNG = in.FileImagePNG
				}
			}
		}
	}

	c := &contentObj{copyID: in.ObservationKey, source: in.SourceApplication.Clone(), id: ContentID(e.newID()), total: total, owned: owned}
	c.fileImagePNG = bytes.Clone(fileImagePNG)
	ok := false
	defer func() {
		if !ok {
			if len(c.cached) > 0 {
				cs.cache.release(c.cached)
			}
			cs.releaseStored(owned)
			if c.dir != "" {
				_ = os.RemoveAll(c.dir)
			}
		}
	}()

	n := 0
	nextPart := func() PartID { n++; return PartID(fmt.Sprintf("p%d", n)) }
	for i, r := range in.Representations {
		if clip.IsOriginalImage(mimes[i]) {
			r.MIME = mimes[i]
			p, err := e.importOriginalImage(ctx, c, nextPart(), r)
			if err != nil {
				return ContentHandle{}, err
			}
			c.parts = append(c.parts, p)
			continue
		}
		buf := make([]byte, r.Size)
		if _, err := io.ReadFull(ctxReader{ctx, r.Reader}, buf); err != nil {
			return ContentHandle{}, inputErr(ctx, err)
		}
		if eerr := expectEOF(ctx, r.Reader); eerr != nil {
			return ContentHandle{}, eerr
		}
		switch mimes[i] {
		case MimeText, MimeHTML:
			if !utf8.Valid(buf) {
				return ContentHandle{}, newErr(CodeInvalidArgument, "text is not valid UTF-8")
			}
		case MimePNG:
			if _, err := png.DecodeConfig(bytes.NewReader(buf)); err != nil {
				return ContentHandle{}, newErr(CodeInvalidArgument, "the image is not a valid PNG")
			}
		}
		c.parts = append(c.parts, &partRec{data: buf, desc: PartDescriptor{ID: nextPart(), Kind: PartRepresentation, MIME: mimes[i], Size: r.Size}})
	}
	for i, f := range in.Files {
		mime := strings.ToLower(strings.TrimSpace(f.MIME))
		if _, ok := f.Source.(DirectorySource); ok {
			if f.Size != 0 {
				return ContentHandle{}, newErr(CodeInvalidArgument, "directory reference size must be zero")
			}
			mime = directory.ReferenceMIME
		}
		if mime == "" {
			mime = "application/octet-stream"
		}
		p := &partRec{desc: PartDescriptor{ID: nextPart(), Kind: PartFile, MIME: mime, Name: names[i], Size: f.Size}}
		if f.Source != nil {
			rc, meta, err := f.Source.Open(ctx)
			if err != nil {
				return ContentHandle{}, sourceErr(ctx, err)
			}
			_ = rc.Close()
			if meta.Size != f.Size {
				return ContentHandle{}, newErr(CodeInvalidArgument, "a file's size differs from the declared size")
			}
			p.src, p.meta, p.desc.Referenced = f.Source, meta, true
			if source, ok := f.Source.(PersistentFileSource); ok && cs.cache != nil {
				if id, found := cs.cache.pinPath(source.PersistentRef()); found {
					p.cache = id
					c.cached = append(c.cached, id)
				}
			}
		} else {
			if err := e.ensureContentDir(c); err != nil {
				return ContentHandle{}, err
			}
			sub := filepath.Join(c.dir, fmt.Sprintf("f%d", i))
			if err := os.Mkdir(sub, 0o700); err != nil {
				return ContentHandle{}, newErr(CodeUnavailable, "cannot store the file")
			}
			path := filepath.Join(sub, names[i])
			if eerr := e.copyIn(ctx, path, f.Reader, f.Size); eerr != nil {
				return ContentHandle{}, eerr
			}
			p.path = path
		}
		c.parts = append(c.parts, p)
	}

	cs.mu.Lock()
	lease := LeaseID(e.newID())
	cs.registerLocked(c)
	cs.adoptLeaseLocked(c, lease)
	h := ContentHandle{Content: cs.descriptor(c), LeaseID: lease}
	cs.mu.Unlock()
	ok = true
	return h, nil
}

func localFileReferences(in ContentInput) bool {
	if len(in.Representations) != 0 || in.FileImagePNG != nil {
		return false
	}
	for _, file := range in.Files {
		if _, ok := file.Source.(PersistentFileSource); !ok || file.Reader != nil {
			return false
		}
	}
	return true
}

// createNewFile makes a file that must not exist yet. It is a variable so that
// tests can make the disk fail.
var createNewFile = func(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
}

// copyIn writes exactly size bytes of r to a new file at path.
func (e *Engine) copyIn(ctx context.Context, path string, r io.Reader, size int64) *Error {
	f, err := createNewFile(path)
	if err != nil {
		return newErr(CodeUnavailable, "cannot store the file")
	}
	w := &writeErr{w: f}
	_, cerr := io.CopyN(w, ctxReader{ctx, r}, size)
	if clerr := f.Close(); cerr == nil && w.err == nil {
		w.err = clerr
	}
	switch {
	case w.err != nil && errors.Is(w.err, syscall.ENOSPC):
		return retryable(newErr(CodeResourceExhausted, "the disk is full"))
	case w.err != nil:
		return newErr(CodeUnavailable, "cannot store the file")
	case cerr != nil:
		return inputErr(ctx, cerr)
	}
	return expectEOF(ctx, r)
}

// RetainContent gives the caller a new lease on content that still exists, for
// example one held by the received list.
func (e *Engine) RetainContent(ctx context.Context, id ContentID) (ContentHandle, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return ContentHandle{}, gerr
	}
	defer release()
	cs := e.cs
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c := cs.contents[id]
	if c == nil {
		if e.foreign(string(id)) || cs.gone.has(string(id)) {
			return ContentHandle{}, newErr(CodeResourceExpired, "the content is no longer available")
		}
		return ContentHandle{}, newErr(CodeNotFound, "no such content")
	}
	lease := LeaseID(e.newID())
	cs.retainLeaseLocked(c, lease)
	return ContentHandle{Content: cs.descriptor(c), LeaseID: lease}, nil
}

// ReleaseContent gives up one lease. It is idempotent per lease. Content is
// deleted when nothing references it any more; transfers and open readers keep
// it alive until they finish.
func (e *Engine) ReleaseContent(ctx context.Context, lease LeaseID) error {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	return e.releaseContent(lease)
}

func (cs *contentStore) releaseLeaseLocked(lease LeaseID) (dir string, released bool) {
	l := cs.leases[lease]
	if l == nil {
		return "", false
	}
	delete(cs.leases, lease)
	cs.gone.add(string(lease))
	return cs.unrefLocked(l.c), true
}

func (e *Engine) releaseContent(lease LeaseID) error {
	cs := e.cs
	cs.mu.Lock()
	dir, released := cs.releaseLeaseLocked(lease)
	if !released {
		defer cs.mu.Unlock()
		switch {
		case e.foreign(string(lease)):
			return newErr(CodeResourceExpired, "the lease belongs to an earlier instance")
		case cs.gone.has(string(lease)):
			return nil
		}
		return newErr(CodeNotFound, "no such lease")
	}
	cs.mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	return nil
}

// leased finds the part of a leased content. cs.mu must be held.
func (e *Engine) leasedLocked(lease LeaseID, part PartID) (*contentObj, *partRec, *Error) {
	l := e.cs.leases[lease]
	if l == nil {
		switch {
		case e.foreign(string(lease)) || e.cs.gone.has(string(lease)):
			return nil, nil, newErr(CodeResourceExpired, "the lease is no longer valid")
		}
		return nil, nil, newErr(CodeNotFound, "no such lease")
	}
	for _, p := range l.c.parts {
		if p.desc.ID == part {
			return l.c, p, nil
		}
	}
	return nil, nil, newErr(CodeNotFound, "no such part")
}

// ContentReader streams the bytes of one part. Close it.
type ContentReader struct {
	cs   *contentStore
	c    *contentObj
	mu   sync.Mutex
	rc   io.ReadCloser
	done bool
	dead bool // the engine closed
}

func (r *ContentReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	dead, done := r.dead, r.done
	r.mu.Unlock()
	switch {
	case dead:
		return 0, errClosed
	case done:
		return 0, io.ErrClosedPipe
	}
	return r.rc.Read(p)
}

func (r *ContentReader) canReadAt() bool {
	_, ok := r.rc.(io.ReaderAt)
	return ok
}

func (r *ContentReader) readAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	dead, done := r.dead, r.done
	r.mu.Unlock()
	switch {
	case dead:
		return 0, errClosed
	case done:
		return 0, io.ErrClosedPipe
	}
	ra, ok := r.rc.(io.ReaderAt)
	if !ok {
		return 0, newErr(CodeUnsupported, "content reader does not support random access")
	}
	return ra.ReadAt(p, off)
}

// Close releases the reader's hold on the content. It is idempotent.
func (r *ContentReader) Close() error {
	r.mu.Lock()
	if r.done {
		r.mu.Unlock()
		return nil
	}
	r.done = true
	r.mu.Unlock()
	err := r.rc.Close()
	r.cs.mu.Lock()
	delete(r.cs.readers, r)
	dir := r.cs.unrefLocked(r.c)
	r.cs.mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	return err
}

func (r *ContentReader) abort() {
	r.mu.Lock()
	r.dead = true
	r.mu.Unlock()
	_ = r.rc.Close()
}

// ReadContent opens one part of leased content for reading. The reader holds
// its own reference, so releasing the lease does not cut a read short. For a
// referenced file the host's file is opened again and checked against what it
// was at import (source_changed if it differs).
func (e *Engine) ReadContent(ctx context.Context, lease LeaseID, part PartID) (*ContentReader, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	cs := e.cs
	cs.mu.Lock()
	c, p, perr := e.leasedLocked(lease, part)
	if perr != nil {
		cs.mu.Unlock()
		return nil, perr
	}
	cs.retainLocked(c)
	cs.mu.Unlock()

	rc, oerr := openPart(ctx, p)
	if oerr != nil {
		cs.unref(c)
		return nil, oerr
	}
	r := &ContentReader{cs: cs, c: c, rc: rc}
	cs.mu.Lock()
	cs.readers[r] = struct{}{}
	cs.mu.Unlock()
	return r, nil
}

type nopCloserReaderAt struct {
	*bytes.Reader
}

func (nopCloserReaderAt) Close() error { return nil }

func openPart(ctx context.Context, p *partRec) (io.ReadCloser, *Error) {
	switch {
	case p.data != nil:
		return nopCloserReaderAt{bytes.NewReader(p.data)}, nil
	case p.src != nil:
		rc, meta, err := p.src.Open(ctx)
		if err != nil {
			return nil, sourceErr(ctx, err)
		}
		if meta != p.meta {
			_ = rc.Close()
			return nil, newErr(CodeSourceChanged, "the file changed after it was added")
		}
		return rc, nil
	}
	f, err := os.Open(p.path)
	if err != nil {
		return nil, newErr(CodeResourceExpired, "the stored file is gone")
	}
	return f, nil
}

// LocalFilePath returns the absolute path of a part the engine stores itself
// (a received file), so a host can hand it to the system without copying. The
// path is valid while the lease is held; it is host-local data and never
// appears in a DTO, event or log. Referenced files and in-memory parts return
// unsupported: the host already has the former, and reads the latter.
func (e *Engine) LocalFilePath(ctx context.Context, lease LeaseID, part PartID) (string, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	e.cs.mu.Lock()
	_, p, perr := e.leasedLocked(lease, part)
	if perr != nil {
		e.cs.mu.Unlock()
		return "", perr
	}
	path := p.path
	kind := p.desc.Kind
	src := p.src
	e.cs.mu.Unlock()
	if kind != PartFile || path == "" || src != nil {
		return "", newErr(CodeUnsupported, "this file is managed by the host; use FileReference")
	}

	return path, nil
}

// FileReference returns the opaque host reference after checking the source.
// Only the host may interpret this explicit, lease-protected value as a URI or path.
func (e *Engine) FileReference(ctx context.Context, lease LeaseID, part PartID) (string, error) {
	release, err := e.enter(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	e.cs.mu.Lock()
	c, p, perr := e.leasedLocked(lease, part)
	if perr != nil {
		e.cs.mu.Unlock()
		return "", perr
	}
	source, ok := p.src.(PersistentFileSource)
	if !ok || p.desc.Kind != PartFile {
		e.cs.mu.Unlock()
		return "", newErr(CodeUnsupported, "this file has no host reference")
	}
	e.cs.retainLocked(c)
	e.cs.mu.Unlock()
	defer e.cs.unref(c)
	reader, oerr := openPart(ctx, p)
	if oerr != nil {
		return "", oerr
	}
	_ = reader.Close()
	return source.PersistentRef(), nil
}

// close ends active reads, removes transient payloads, and closes the file cache.
func (cs *contentStore) close() {
	cs.mu.Lock()
	rs := make([]*ContentReader, 0, len(cs.readers))
	for r := range cs.readers {
		rs = append(rs, r)
	}
	var dirs []string
	for _, c := range cs.contents {
		if c.dir != "" {
			dirs = append(dirs, c.dir)
		}
	}
	cs.mu.Unlock()
	for _, r := range rs {
		r.abort()
	}
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
	if cs.cache != nil {
		_ = cs.cache.root.Close()
	}
}
