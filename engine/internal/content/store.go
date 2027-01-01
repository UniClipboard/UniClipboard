package content

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"image/png"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/privateinbox"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
	"github.com/uniclipboard/unic/sourceapp"
)

const (
	DirPrefix       = "unic-content-"
	DefaultFileMIME = "application/octet-stream"
	tombCap         = 8192
)

// ClearTransientInbox removes interrupted temporary writes after the profile
// lock is acquired. Retained files belong to the cache ledger, not this scan.
func ClearTransientInbox(dir string) error {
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
		if entry.IsDir() && (entry.Name() == ReceiveDir || strings.HasPrefix(entry.Name(), DirPrefix)) {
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

type Part struct {
	TreeRoots           []string
	Cache               string
	Desc                api.PartDescriptor
	Data                []byte // representation
	Path                string // file or representation the engine owns
	SHA256              string // original image or verified cached file digest, in lowercase hexadecimal
	PNGChunkCRCs        string
	PNGWidth, PNGHeight int            // from required import validation, never decode again for clipboard comparison
	Source              api.FileSource // file the host keeps
	Meta                api.FileMeta   // source identity observed at import

	FileWidth, FileHeight int // dimensions from the existing received file stream, if available
}

// Object lives while a lease, reader, operation or received item holds it.
type Object struct {
	Source    *sourceapp.Application
	CopyID    string
	tree      *directorySnapshot // validated once under treeMu, immutable after installation
	treeMu    sync.Mutex
	treePaths []string
	ID        api.ContentID
	Parts     []*Part
	Total     int64
	owned     int64 // bytes charged to the storage quota
	Dir       string
	refs      int
	// Optional clipboard image for an eligible backend send view.
	FileImagePNG []byte

	// The object pins its history payloads until its final reference closes.
	payloads    []PayloadRef
	privateRefs []string
}

// Store protects live references and their storage charges. CreateNewFile
// supplies the exclusive writer for this profile, including history writes.
type Store struct {
	CreateNewFile   func(string) (io.WriteCloser, error)
	instance        ids.Instance
	inbox           string
	capacity, floor int64
	limit           atomic.Int64
	historyBytes    *atomic.Int64
	Cache           *Cache
	PrivateInbox    *privateinbox.Inbox
	Blobs           *Blobs
	mu              sync.Mutex
	contents        map[api.ContentID]*Object
	leases          map[api.LeaseID]*Object
	gone            tomb
	stored          int64
	readers         map[*Reader]*Object
	open            sync.WaitGroup // Reader.Close can run outside the Engine call gate.
}

func NewStore(instance ids.Instance, inbox string, blobs *Blobs, historyBytes *atomic.Int64, capacity, floor int64) *Store {
	return &Store{CreateNewFile: createNewFile,
		instance: instance, inbox: inbox, historyBytes: historyBytes, capacity: capacity, floor: floor,
		Blobs:    blobs,
		contents: make(map[api.ContentID]*Object),
		leases:   make(map[api.LeaseID]*Object),
		readers:  make(map[*Reader]*Object),
	}
}

func (cs *Store) Drop(c *Object) {
	cs.mu.Lock()
	cs.unrefAndUnlock(c)
}

// The last holder removes the object and its charge in one critical section.
// File removal and cache database work must run outside the content lock.
func (cs *Store) unrefAndUnlock(c *Object) {
	c.refs--
	if c.refs > 0 {
		cs.mu.Unlock()
		return
	}
	if cs.contents[c.ID] == c {
		delete(cs.contents, c.ID)
		cs.gone.add(string(c.ID))
	}
	cs.stored -= c.owned
	cs.mu.Unlock()
	cs.Cache.Release(c.Parts)
	cs.discardLocal(c)
}

func (cs *Store) HoldPrivateFile(c *Object, ref string) {
	if cs.PrivateInbox.Hold(ref) {
		c.privateRefs = append(c.privateRefs, ref)
	}
}

func (cs *Store) discardLocal(c *Object) {
	for _, ref := range c.privateRefs {
		cs.PrivateInbox.Release(ref)
	}
	if len(c.payloads) != 0 {
		cs.Blobs.Release(c.payloads...)
	}
	if c.Dir != "" {
		_ = os.RemoveAll(c.Dir)
	}
}

// A builder owns the first reference. Until publication it can be
// rolled back with the same release operation as a live object.
func (cs *Store) NewObject() *Object {
	return &Object{ID: api.ContentID(cs.instance.Next()), refs: 1}
}

// DetachOwned transfers bytes already persisted into history blobs off a live
// content object so those bytes are charged once via history/retired blobs.
func (cs *Store) DetachOwned(c *Object, n int64) {
	if n <= 0 {
		return
	}
	cs.mu.Lock()
	drop := min(n, c.owned)
	c.owned -= drop
	cs.stored -= drop
	cs.mu.Unlock()
}

// Adopt replaces an upper-bound reservation with the actual charge.
func (cs *Store) Adopt(c *Object, reserved int64) {
	cs.mu.Lock()
	cs.stored -= reserved - c.owned
	cs.contents[c.ID] = c
	cs.mu.Unlock()
}

// Hold requires the caller to already own a live reference.
func (cs *Store) Hold(c *Object) {
	cs.mu.Lock()
	c.refs++
	cs.mu.Unlock()
}

func (cs *Store) Shared(c *Object) bool {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return c.refs > 1
}

func (cs *Store) issueLocked(c *Object) api.LeaseID {
	id := api.LeaseID(cs.instance.Next())
	cs.leases[id] = c
	return id
}

// Share adds a lease while the caller keeps its reference.
func (cs *Store) Share(c *Object) api.LeaseID {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c.refs++
	return cs.issueLocked(c)
}

// Give transfers the caller's existing reference to the returned lease.
func (cs *Store) Give(c *Object) api.ContentHandle {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.contents[c.ID] = c
	return api.ContentHandle{Content: c.Descriptor(), LeaseID: cs.issueLocked(c)}
}

func (c *Object) Descriptor() api.ContentDescriptor {
	d := api.ContentDescriptor{SourceApplication: c.Source.Clone(), ID: c.ID, TotalSize: c.Total, Parts: make([]api.PartDescriptor, len(c.Parts))}
	for i, p := range c.Parts {
		d.Parts[i] = p.Desc
	}
	return d
}

// Lazily resolved application IDs may denote an empty clipboard. An explicit
// part or read always requires a real lease.
func (cs *Store) Lookup(id api.LeaseID, hold bool) (*Object, *fault.Error) {
	if id == "" {
		return nil, nil
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c, err := cs.leasedLocked(id)
	if hold && err == nil {
		c.refs++
	}
	return c, err
}

func (cs *Store) leasedLocked(id api.LeaseID) (*Object, *fault.Error) {
	if c := cs.leases[id]; c != nil {
		return c, nil
	}
	if cs.instance.Foreign(string(id)) || cs.gone.has(string(id)) {
		return nil, fault.New(api.CodeResourceExpired, "the lease is no longer valid")
	}
	return nil, fault.New(api.CodeNotFound, "no such lease")
}

// Live allocations, history rows and cache files draw from one budget.
// The history and cache owners publish their durable totals atomically.
func (cs *Store) SetLimit(n int64) { cs.limit.Store(max(min(n, cs.capacity), cs.floor)) }

func (cs *Store) Limit() int64 { return cs.limit.Load() }

func (cs *Store) shortfallLocked(n int64) int64 {
	return cs.stored + cs.historyBytes.Load() + cs.Blobs.RetiredBytes() + cs.Cache.Bytes() + n - cs.limit.Load()
}

// DirectoryReferences returns only opaque host roots through an explicit lease call.
func (cs *Store) DirectoryReferences(ctx context.Context, lease api.LeaseID) ([]string, *fault.Error) {
	if err := ctx.Err(); err != nil {
		return nil, fault.Context(err)
	}
	c, _ := cs.Lookup(lease, false)
	if c == nil {
		return nil, fault.New(api.CodeResourceExpired, "directory lease expired")
	}
	if p := c.DirectoryPart(directory.MIME); p != nil {
		return append([]string(nil), p.TreeRoots...), nil
	}
	return nil, nil
}

// LocalFilePath returns the absolute path of an engine-managed file part
// while lease is held. Referenced files and in-memory parts return Unsupported.
func (cs *Store) LocalFilePath(lease api.LeaseID, part api.PartID) (string, *fault.Error) {
	c, p, perr := cs.RetainPart(lease, part)
	if perr != nil {
		return "", perr
	}
	defer cs.Drop(c)
	if p.Desc.Kind != api.PartFile || p.Path == "" || p.Source != nil {
		return "", fault.New(api.CodeUnsupported, "this file is managed by the host; use FileReference")
	}
	return p.Path, nil
}

// FileReference validates the host source and returns its opaque persistent ref.
func (cs *Store) FileReference(ctx context.Context, lease api.LeaseID, part api.PartID) (string, *fault.Error) {
	c, p, perr := cs.RetainPart(lease, part)
	if perr != nil {
		return "", perr
	}
	defer cs.Drop(c)
	source, ok := p.Source.(api.PersistentFileSource)
	if !ok || p.Desc.Kind != api.PartFile {
		return "", fault.New(api.CodeUnsupported, "this file has no host reference")
	}
	reader, oerr := OpenPart(ctx, p)
	if oerr != nil {
		return "", oerr
	}
	_ = reader.Close()
	return source.PersistentRef(), nil
}

// A history commit can replace live content of the same size in place.
func (cs *Store) ReplacementShortfall(c *Object, n int64) int64 {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.shortfallLocked(n - c.owned)
}

func (cs *Store) Shortfall(n int64) int64 {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.shortfallLocked(n)
}

// Reserve returns the number of bytes that must be reclaimed on failure.
func (cs *Store) Reserve(n int64) int64 {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if shortage := cs.shortfallLocked(n); shortage > 0 {
		return shortage
	}
	cs.stored += n
	return 0
}

// ReserveWithReclaim never holds the store lock when it requests eviction.
func (cs *Store) ReserveWithReclaim(n int64, reclaim func(int64) bool) bool {
	if n > cs.Limit() {
		return false
	}
	for {
		shortage := cs.Reserve(n)
		if shortage == 0 {
			return true
		}
		if !reclaim(shortage) {
			return false
		}
	}
}

func (cs *Store) Refund(n int64) {
	if n == 0 {
		return
	}
	cs.mu.Lock()
	cs.stored -= n
	cs.mu.Unlock()
}

// Usage snapshots live storage and the number of published objects.
func (cs *Store) Usage() (int64, int) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.stored, len(cs.contents)
}

// ContextReader makes reads stop when ctx ends.
type ContextReader struct {
	Context context.Context
	Reader  io.Reader
}

func (c ContextReader) Read(p []byte) (int, error) {
	if err := c.Context.Err(); err != nil {
		return 0, err
	}
	return c.Reader.Read(p)
}

func ReadInput(ctx context.Context, r io.Reader, size int64) ([]byte, *fault.Error) {
	buf := make([]byte, size)
	if _, err := io.ReadFull(ContextReader{ctx, r}, buf); err != nil {
		return nil, InputErr(ctx, err)
	}
	if err := ExpectEOF(ctx, r); err != nil {
		return nil, err
	}
	return buf, nil
}

// ExpectEOF checks that r has nothing more to give.
func ExpectEOF(ctx context.Context, r io.Reader) *fault.Error {
	var b [1]byte
	for range 100 {
		n, err := ContextReader{ctx, r}.Read(b[:])
		if n > 0 {
			return fault.New(api.CodeInvalidArgument, "the input is longer than its declared size")
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return InputErr(ctx, err)
		}
	}
	return fault.New(api.CodeInvalidArgument, "the input does not end")
}

func InputErr(ctx context.Context, err error) *fault.Error {
	if ee, ok := errors.AsType[*fault.Error](err); ok {
		return ee
	}
	if ctx.Err() != nil {
		return fault.Context(ctx.Err())
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return fault.New(api.CodeInvalidArgument, "the input is shorter than its declared size")
	}
	return fault.New(api.CodeInvalidArgument, "the input could not be read")
}

// SourceErr classifies a FileSource failure without forwarding its text.
func SourceErr(ctx context.Context, err error) *fault.Error {
	var ee *fault.Error
	switch {
	case errors.As(err, &ee):
		return ee
	case ctx.Err() != nil:
		return fault.Context(ctx.Err())
	case errors.Is(err, fs.ErrNotExist):
		return fault.New(api.CodeSourceChanged, "the file is gone")
	case errors.Is(err, fs.ErrPermission):
		return fault.New(api.CodeSourceChanged, "the file can no longer be opened (permission)")
	}
	return fault.New(api.CodeUnavailable, "cannot open the file")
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

// An ordinary import may carry an internal directory manifest. Offline
// archives accept only core representations, with the same reader limits.
func RepresentationFormats(reps []api.RepresentationInput, allowDirectory bool) ([]string, *fault.Error) {
	formats := make([]string, 0, len(reps))
	for _, r := range reps {
		m := strings.ToLower(strings.TrimSpace(r.MIME))
		switch {
		case !slices.Contains(CoreFormats, m) && (!allowDirectory || m != directory.MIME):
			return nil, fault.New(api.CodeUnsupported, "unsupported format")
		case slices.Contains(formats, m):
			return nil, fault.New(api.CodeInvalidArgument, "a format appears twice")
		case r.Reader == nil || r.Size <= 0:
			return nil, fault.New(api.CodeInvalidArgument, "a representation is empty")
		case r.Size > RepresentationLimit(m):
			return nil, fault.New(api.CodeLimitExceeded, "a representation is over the size limit")
		}
		formats = append(formats, m)
	}
	return formats, nil
}

// Plan the complete charge before opening a host source or consuming a reader.
// Referenced bytes count towards the descriptor, never the resident quota.
type importPlan struct {
	formats      []string
	total, owned int64
}

func planImport(in api.ContentInput, limit int64) (importPlan, *fault.Error) {
	if in.SourceApplication.Validate() != nil {
		return importPlan{}, fault.New(api.CodeInvalidArgument, "invalid source application metadata")
	}
	if len(in.Representations)+len(in.Files) == 0 {
		return importPlan{}, fault.New(api.CodeInvalidArgument, "the content is empty")
	}
	if len(in.Representations)+len(in.Files) > wire.MaxParts && !localFileReferences(in) {
		return importPlan{}, fault.New(api.CodeLimitExceeded, "too many parts")
	}
	mimes, validationErr := RepresentationFormats(in.Representations, true)
	if validationErr != nil {
		return importPlan{}, validationErr
	}
	var total int64
	for _, r := range in.Representations {
		total += r.Size
	}
	owned := total
	for _, f := range in.Files {
		switch {
		case strings.TrimSpace(f.Name) == "" || len(f.Name) > 255:
			return importPlan{}, fault.New(api.CodeInvalidArgument, "a file needs a name of at most 255 bytes")
		case (f.Reader == nil) == (f.Source == nil):
			return importPlan{}, fault.New(api.CodeInvalidArgument, "give a file either a Reader or a Source")
		case f.Size < 0:
			return importPlan{}, fault.New(api.CodeInvalidArgument, "negative file size")
		case f.Reader != nil && f.Size > wire.MaxFileBytes:
			return importPlan{}, fault.New(api.CodeLimitExceeded, "a file is over the size limit")
		case f.Size > math.MaxInt64-total:
			return importPlan{}, fault.New(api.CodeLimitExceeded, "the content is over the size limit")
		}
		total += f.Size
		if f.Reader != nil {
			owned += f.Size
		}
	}
	if owned > min(wire.MaxTotal, limit) {
		return importPlan{}, fault.New(api.CodeLimitExceeded, "the content is over the size limit")
	}

	owned += int64(len(in.SourceApplication.Encode()))

	return importPlan{formats: mimes, total: total, owned: owned}, nil
}

func (cs *Store) Import(ctx context.Context, in api.ContentInput, limit int64, reclaim func(int64) bool, wantsFileImage func() bool) (api.ContentHandle, error) {
	plan, err := planImport(in, limit)
	if err != nil {
		return api.ContentHandle{}, err
	}
	if !cs.ReserveWithReclaim(plan.owned, reclaim) {
		return api.ContentHandle{}, fault.Retryable(fault.New(api.CodeResourceExhausted, "not enough storage for this content"))
	}
	c := cs.NewObject()
	c.CopyID, c.Source, c.Total, c.owned = in.ObservationKey, in.SourceApplication.Clone(), plan.total, plan.owned
	c.Parts = make([]*Part, 0, len(in.Files)+len(plan.formats))
	// A host reader may panic. Do not leak its reservation if the host recovers.
	defer func() {
		if c != nil {
			cs.Drop(c)
		}
	}()
	if cs.reserveFileImage(in, wantsFileImage) {
		c.FileImagePNG = bytes.Clone(in.FileImagePNG)
		c.owned += int64(len(c.FileImagePNG))
	}
	if err := cs.readParts(ctx, c, in, plan.formats); err != nil {
		return api.ContentHandle{}, err
	}
	h := cs.Give(c)
	c = nil // the caller now holds the reservation
	return h, nil
}

// Append only complete parts so one release can roll back a partial import.
func (cs *Store) readParts(ctx context.Context, c *Object, in api.ContentInput, formats []string) *fault.Error {
	for i, r := range in.Representations {
		r.MIME = formats[i]
		p, err := cs.importRepresentation(ctx, c, r)
		if err != nil {
			return err
		}
		c.Parts = append(c.Parts, p)
	}
	for i, file := range in.Files {
		p, err := cs.importFile(ctx, c, i, file)
		if err != nil {
			return err
		}
		c.Parts = append(c.Parts, p)
	}
	return nil
}

func (c *Object) NextPart() api.PartID { return api.PartID("p" + strconv.Itoa(len(c.Parts)+1)) }

func (cs *Store) importRepresentation(ctx context.Context, c *Object, r api.RepresentationInput) (*Part, *fault.Error) {
	if clip.IsOriginalImage(r.MIME) {
		return cs.importOriginalImage(ctx, c, c.NextPart(), r)
	}
	if file, ok := r.Reader.(clip.PNGReadback); ok && r.MIME == MimePNG {
		return cs.importPNGReadback(ctx, c, file.File, r.Size)
	}
	buf, err := ReadInput(ctx, r.Reader, r.Size)
	if err != nil {
		return nil, err
	}
	part := &Part{Data: buf, Desc: api.PartDescriptor{ID: c.NextPart(), Kind: api.PartRepresentation, MIME: r.MIME, Size: r.Size}}
	switch r.MIME {
	case MimeText, MimeHTML:
		if !utf8.Valid(buf) {
			return nil, fault.New(api.CodeInvalidArgument, "text is not valid UTF-8")
		}
	case MimePNG:
		return validatePNGPart(part, bytes.NewReader(buf))
	}
	return part, nil
}

// The renderer owns the private source until import returns. A separate
// link keeps the PNG readable after the host removes its clipboard file.
func (cs *Store) importPNGReadback(ctx context.Context, c *Object, file *os.File, size int64) (*Part, *fault.Error) {
	if err := cs.ensureContentDir(c); err != nil {
		return nil, err
	}
	id := c.NextPart()
	path := filepath.Join(c.Dir, string(id))
	if err := os.Link(file.Name(), path); err != nil {
		// App cache and Engine storage can be on different file systems.
		if err := cs.CopyIn(ctx, path, file, size); err != nil {
			return nil, err
		}
	}
	part := &Part{Path: path, Desc: api.PartDescriptor{ID: id, Kind: api.PartRepresentation, MIME: MimePNG, Size: size}}
	return validatePNGPart(part, file)
}

func validatePNGPart(part *Part, src io.ReaderAt) (*Part, *fault.Error) {
	size := part.Desc.Size
	cfg, err := png.DecodeConfig(io.NewSectionReader(src, 0, size))
	if err != nil {
		return nil, fault.New(api.CodeInvalidArgument, "the image is not a valid PNG")
	}
	part.PNGWidth, part.PNGHeight = cfg.Width, cfg.Height
	part.PNGChunkCRCs = clip.PNGChunkCRCsAt(src, size)
	return part, nil
}

func (cs *Store) importFile(ctx context.Context, c *Object, i int, f api.FileInput) (*Part, *fault.Error) {
	mime := cmp.Or(strings.ToLower(strings.TrimSpace(f.MIME)), DefaultFileMIME)
	if _, ok := f.Source.(api.DirectorySource); ok {
		if f.Size != 0 {
			return nil, fault.New(api.CodeInvalidArgument, "directory reference size must be zero")
		}
		mime = directory.ReferenceMIME
	}
	p := &Part{Desc: api.PartDescriptor{ID: c.NextPart(), Kind: api.PartFile, MIME: mime, Name: wire.SafeName(f.Name), Size: f.Size}}
	if f.Source != nil {
		rc, meta, err := f.Source.Open(ctx)
		if err != nil {
			return nil, SourceErr(ctx, err)
		}
		_ = rc.Close()
		if meta.Size != f.Size {
			return nil, fault.New(api.CodeInvalidArgument, "a file's size differs from the declared size")
		}
		p.Source, p.Meta, p.Desc.Referenced = f.Source, meta, true
		if source, ok := f.Source.(api.PersistentFileSource); ok && cs.Cache != nil {
			ref := source.PersistentRef()
			p.Cache, _ = cs.Cache.pinPath(ref)
			cs.HoldPrivateFile(c, ref)
		}

		return p, nil
	}
	if err := cs.ensureContentDir(c); err != nil {
		return nil, err
	}
	sub := filepath.Join(c.Dir, "f"+strconv.Itoa(i))
	if err := os.Mkdir(sub, 0o700); err != nil {
		return nil, fault.New(api.CodeUnavailable, "cannot store the file")
	}
	path := filepath.Join(sub, p.Desc.Name)
	if eerr := cs.CopyIn(ctx, path, f.Reader, f.Size); eerr != nil {
		return nil, eerr
	}
	p.Path = path
	return p, nil
}

// The optional clipboard image must never evict history to make room.
func (cs *Store) reserveFileImage(in api.ContentInput, wantsFileImage func() bool) bool {
	if len(in.Files) != 1 || len(in.FileImagePNG) == 0 || len(in.FileImagePNG) > rpc.MaxSyncBytes || !wantsFileImage() {
		return false
	}
	if _, isDirectory := in.Files[0].Source.(api.DirectorySource); isDirectory {
		return false
	}
	_, err := png.DecodeConfig(bytes.NewReader(in.FileImagePNG))
	return err == nil && cs.Reserve(int64(len(in.FileImagePNG))) == 0
}

func localFileReferences(in api.ContentInput) bool {
	if len(in.Representations) != 0 || in.FileImagePNG != nil {
		return false
	}
	for _, file := range in.Files {
		if _, ok := file.Source.(api.PersistentFileSource); !ok || file.Reader != nil {
			return false
		}
	}
	return true
}

// Never replace an existing file or follow its symlink.
func createNewFile(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
}

// CopyIn writes exactly size bytes of r to a new file at path.
func (cs *Store) CopyIn(ctx context.Context, path string, r io.Reader, size int64) *fault.Error {
	f, err := cs.CreateNewFile(path)
	if err != nil {
		return fault.New(api.CodeUnavailable, "cannot store the file")
	}
	w := &writeErr{w: f}
	_, cerr := io.CopyN(w, ContextReader{ctx, r}, size)
	if clerr := f.Close(); cerr == nil && w.err == nil {
		w.err = clerr
	}
	switch {
	case errors.Is(w.err, syscall.ENOSPC):
		return fault.Retryable(fault.New(api.CodeResourceExhausted, "the disk is full"))
	case w.err != nil:
		return fault.New(api.CodeUnavailable, "cannot store the file")
	case cerr != nil:
		return InputErr(ctx, cerr)
	}
	return ExpectEOF(ctx, r)
}

func (cs *Store) Retain(id api.ContentID) (api.ContentHandle, error) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c := cs.contents[id]
	if c == nil {
		if cs.instance.Foreign(string(id)) || cs.gone.has(string(id)) {
			return api.ContentHandle{}, fault.New(api.CodeResourceExpired, "the content is no longer available")
		}
		return api.ContentHandle{}, fault.New(api.CodeNotFound, "no such content")
	}
	c.refs++
	return api.ContentHandle{Content: c.Descriptor(), LeaseID: cs.issueLocked(c)}, nil
}

func (cs *Store) Release(lease api.LeaseID) error {
	cs.mu.Lock()
	c := cs.leases[lease]
	if c == nil {
		defer cs.mu.Unlock()
		switch {
		case cs.instance.Foreign(string(lease)):
			return fault.New(api.CodeResourceExpired, "the lease belongs to an earlier instance")
		case cs.gone.has(string(lease)):
			return nil
		}
		return fault.New(api.CodeNotFound, "no such lease")
	}
	delete(cs.leases, lease)
	cs.gone.add(string(lease))
	cs.unrefAndUnlock(c)
	return nil
}

// Hold the selected object across I/O so the host may release its lease.
func (cs *Store) RetainPart(lease api.LeaseID, part api.PartID) (*Object, *Part, *fault.Error) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c, err := cs.leasedLocked(lease)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range c.Parts {
		if p.Desc.ID == part {
			c.refs++
			return c, p, nil
		}
	}
	return nil, nil, fault.New(api.CodeNotFound, "no such part")
}

// Reader streams the bytes of one part. Close it.
type Reader struct {
	store  *Store
	rc     io.ReadCloser
	mu     sync.Mutex
	closed error
}

func (r *Reader) readError() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

func (r *Reader) Read(p []byte) (int, error) {
	if err := r.readError(); err != nil {
		return 0, err
	}
	return r.rc.Read(p)
}

func (r *Reader) CanReadAt() bool {
	_, ok := r.rc.(io.ReaderAt)
	return ok
}

func (r *Reader) ReadAt(p []byte, off int64) (int, error) {
	if err := r.readError(); err != nil {
		return 0, err
	}
	ra, ok := r.rc.(io.ReaderAt)
	if !ok {
		return 0, fault.New(api.CodeUnsupported, "content reader does not support random access")
	}
	return ra.ReadAt(p, off)
}

// Close releases the reader's hold on the content. It is idempotent.
func (r *Reader) Close() error {
	return r.closeWith(io.ErrClosedPipe)
}

func (r *Reader) closeWith(reason error) error {
	r.mu.Lock()
	if r.closed != nil {
		r.mu.Unlock()
		return nil
	}
	cs := r.store
	defer cs.open.Done()
	r.closed = reason
	r.mu.Unlock()
	err := r.rc.Close()
	cs.mu.Lock()
	if c := cs.readers[r]; c != nil {
		delete(cs.readers, r)
		cs.unrefAndUnlock(c)
	} else {
		cs.mu.Unlock() // shutdown took ownership of all remaining content
	}
	return err
}

func (cs *Store) Read(ctx context.Context, lease api.LeaseID, part api.PartID) (*Reader, error) {
	c, p, perr := cs.RetainPart(lease, part)
	if perr != nil {
		return nil, perr
	}

	rc, oerr := OpenPart(ctx, p)
	if oerr != nil {
		cs.Drop(c)
		return nil, oerr
	}
	r := &Reader{store: cs, rc: rc}
	cs.mu.Lock()
	cs.open.Add(1)
	cs.readers[r] = c
	cs.mu.Unlock()
	return r, nil
}

type nopCloserReaderAt struct {
	*bytes.Reader
}

func (nopCloserReaderAt) Close() error { return nil }

func OpenPart(ctx context.Context, p *Part) (io.ReadCloser, *fault.Error) {
	switch {
	case p.Data != nil:
		return nopCloserReaderAt{bytes.NewReader(p.Data)}, nil
	case p.Source != nil:
		rc, meta, err := p.Source.Open(ctx)
		if err != nil {
			return nil, SourceErr(ctx, err)
		}
		if meta != p.Meta {
			_ = rc.Close()
			return nil, fault.New(api.CodeSourceChanged, "the file changed after it was added")
		}
		return rc, nil
	}
	f, err := os.Open(p.Path)
	if err != nil {
		return nil, fault.New(api.CodeResourceExpired, "the stored file is gone")
	}
	return f, nil
}

// All calls and jobs have drained. Detach once so a concurrent reader Close
// cannot drop an object a second time or touch storage after shutdown.
func (cs *Store) Close() {
	defer cs.PrivateInbox.Close()
	if cs.Cache != nil {
		defer func() { _ = cs.Cache.root.Close() }()
	}
	cs.mu.Lock()
	readers, contents := cs.readers, cs.contents
	cs.readers, cs.contents, cs.leases = nil, nil, nil
	cs.stored = 0
	cs.mu.Unlock()
	for r := range readers {
		_ = r.closeWith(fault.EngineClosed)
	}
	// Finish all stream releases, including a concurrent Close that already
	// detached its reader, before closing persistent storage.
	cs.open.Wait()
	// Preserve the durable cache for startup clipboard reconciliation.
	for _, c := range contents {
		cs.discardLocal(c)
	}
}
