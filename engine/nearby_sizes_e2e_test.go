package engine_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zeebo/blake3"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/localcontent"
)

// Run on a private multicast LAN with two isolated Engine profiles.
//
//	UNIC_LAN_E2E=1 UNIC_NEARBY_SIZES=1 go test -count=1 -parallel=2 -timeout=45m -artifacts -v ./engine -run '^TestNearbySizesEndToEnd$'
//
// Set UNIC_NEARBY_SIZES=all to include GiB files. Select one group and sender
// per fresh split-role fixture, e.g. -run '^TestNearbySizesEndToEnd$/^tree$/^from-mac$'.
func TestNearbySizesEndToEnd(t *testing.T) {
	mode := os.Getenv("UNIC_NEARBY_SIZES")
	if os.Getenv("UNIC_LAN_E2E") != "1" || (mode != "1" && mode != "all") {
		t.Skip("requires UNIC_LAN_E2E=1 and UNIC_NEARBY_SIZES=1 or all")
	}
	groups := []nearbySizeGroup{
		{"batch", []int64{0, 1 << 10, 4<<20 - 1, 4 << 20, 4<<20 + 1}},
		{"100MiB-plus-one", []int64{100<<20 + 1}},
		{"tree", nil},
		{"1GiB", []int64{1 << 30}},
		{"4GiB-plus-one", []int64{4<<30 + 1}},
	}
	// Each direction gets its own profiles, pairing deadline and disk budget.
	// The shared driver runs both initiators and cleans up before the next round.
	usedFixture := false
	for _, group := range groups {
		t.Run(group.name, func(t *testing.T) {
			if _, _, size := group.totals(); size >= 1<<30 && mode != "all" {
				t.Skip("GiB workload requires UNIC_NEARBY_SIZES=all")
			}
			for _, sender := range []string{"mac", "ios"} {
				t.Run("from-"+sender, func(t *testing.T) {
					if os.Getenv("UNIC_NEARBY_ROLE") != "" && usedFixture {
						t.Fatal("select one group and sender per split-role fixture")
					}
					usedFixture = true
					testNearbyPair(t, group.setup(sender))
				})
				if t.Failed() {
					return
				}
			}
		})
		if t.Failed() {
			return
		}
	}
}

type nearbySizeGroup struct {
	name  string
	sizes []int64
}

const (
	nearbyTreeRoot        = "資料-🌲"
	nearbyTreeFiles       = directory.MaxFiles + 1
	nearbyDuplicateWindow = time.Second
)

func (g nearbySizeGroup) totals() (roots, files int, bytes int64) {
	if g.name == "tree" {
		// One root alone exceeds ordinary preparation. A second root has
		// the same basename and one overlapping relative path with other bytes.
		return 2, nearbyTreeFiles + 1, (nearbyTreeFiles + 1) * sha256.Size
	}
	for _, size := range g.sizes {
		bytes += size
	}
	return len(g.sizes), len(g.sizes), bytes
}

func (g nearbySizeGroup) setup(sender string) nearbySetup {
	return func(t *testing.T, opts *engine.Options) nearbyExercise {
		inbox := configureNearbyInbox(t, opts)
		opts.HostCapabilities.ReadFiles, opts.HostCapabilities.WriteFiles = true, true
		if g.name != "batch" {
			opts.Settings.Sync.CrossNetworkFileMaxBytes = engine.DefaultSettings().Sync.CrossNetworkFileMaxBytes
		}
		pulls := &nearbySizePulls{wave: make(chan struct{}), chunks: make(map[<-chan struct{}]nearbySizeRange)}
		resolve := opts.ResolveFileRef
		opts.ResolveFileRef = func(ref string) api.FileSource {
			source := resolve(ref)
			if file, ok := source.(localcontent.PathSource); ok {
				return nearbySizeSource{file, pulls}
			}
			return source
		}
		var adoptions atomic.Int32
		destination := opts.LANDirectDestination
		opts.LANDirectDestination = func() (api.LANDirectDestination, error) {
			dest, err := destination()
			adopt := dest.Adopt
			dest.Adopt = func(path string, tree bool) (api.PersistentFileSource, error) {
				adoptions.Add(1)
				return adopt(path, tree)
			}
			return dest, err
		}
		return func(ctx context.Context, e *engine.Engine, peer, role, initiator string, exchange func(string, string) string) {
			roots, files, total := g.totals()
			outgoing := role == sender
			backends, err := e.ListSyncBackends(ctx)
			if err != nil || len(backends) != 0 {
				t.Fatal("expected independent LAN without plugin backends")
			}
			t.Logf("group=%s sender=%s initiator=%s files=%d bytes=%d sizes=%v duplicate_window=%s",
				g.name, sender, initiator, files, total, g.sizes, nearbyDuplicateWindow)
			// Budget both copies on a shared volume before generating any input.
			// CheckDestination also keeps the production 1 GiB reserve.
			required := 2*total + 64<<20
			if os.Getenv("UNIC_NEARBY_ROLE") != "" {
				required = total + 64<<20
			}
			if err := landirect.CheckDestination(landirect.Destination{
				Dir: inbox, StateDir: t.TempDir(), PeerID: "fixture", TotalBytes: required,
			}); err != nil {
				t.Fatalf("disk preflight failed, required_bytes=%d disk_full=%t", required+1<<30, errors.Is(err, landirect.ErrDiskFull))
			}
			nearbySizeHistory(ctx, t, e, 0)
			var original os.FileInfo
			if !outgoing && g.name == "tree" {
				root := filepath.Join(inbox, nearbyTreeRoot)
				if os.Mkdir(root, 0o700) != nil || os.WriteFile(filepath.Join(root, "keep"), []byte("original"), 0o600) != nil {
					t.Fatal("seed destination collision")
				}
				original, err = os.Lstat(root)
				nearbySizeCheck(t, "stat existing root", err)
			}
			exchange("space", "1")
			var saved api.HistoryID
			var sources []string
			var digest string
			if outgoing {
				saved, sources = g.save(ctx, t, e, role)
				digest = g.digest(ctx, t, sources)
			}
			exchange("prepared", "1")
			start := time.Now()
			var advances int
			if outgoing {
				advances = g.send(ctx, t, e, peer, saved)
			}
			exchange("complete", "1")
			item := g.checkDelivery(ctx, t, e, peer, saved)
			paths := g.references(ctx, t, e, item, inbox, outgoing)
			if outgoing && !slices.Equal(paths, sources) {
				t.Fatal("the saved references no longer identify their original sources")
			}
			// The operation and single record must remain stable through the
			// duplicate window. Do not delete a row to make room for a retry.
			select {
			case <-ctx.Done():
				t.Fatal("duplicate observation interrupted")
			case <-time.After(nearbyDuplicateWindow):
			}
			current := g.checkDelivery(ctx, t, e, peer, saved)
			if current.ID != item.ID {
				t.Fatal("delivery replaced its history record")
			}
			if !outgoing {
				nearbySizeCheck(t, "delete received history", e.DeleteItem(ctx, api.DeleteItemRequest{ID: item.ID, ExpectedRevision: current.Revision}))
				nearbySizeHistory(ctx, t, e, 0)
				digest = g.digest(ctx, t, paths)
			}
			// Compare original sources before sending with published roots after
			// history cleanup. Only the digest crosses the coordination channel.
			if exchange("inventory", digest) != digest {
				t.Fatal("published entry, size, SHA-256 or BLAKE3 mismatch")
			}
			wantRoots := 0
			var observation string
			if outgoing {
				g.checkDelivery(ctx, t, e, peer, saved)
				observation = fmt.Sprintf("remote_received=1 intermediate_advances=%d", advances)
				if g.name != "tree" {
					observation += pulls.check(t, g.sizes, total)
				}
			} else {
				wantRoots = roots
				g.checkOperations(ctx, t, e, peer, saved)
				nearbySizeHistory(ctx, t, e, 0)
				observation = "committed=1 retained_after_delete=true"
			}
			if int(adoptions.Load()) != wantRoots {
				t.Fatalf("host adoptions=%d want=%d", adoptions.Load(), wantRoots)
			}
			checkNearbySizeInbox(t, inbox, wantRoots, original)
			result := fmt.Sprintf("group=%s sender=%s role=%s initiator=%s files=%d bytes=%d inventory_sha256=%s adoptions=%d history_records=1 route=lan_direct window_ms=%d elapsed_ms=%d %s",
				g.name, sender, role, initiator, files, total, digest, adoptions.Load(), nearbyDuplicateWindow.Milliseconds(), time.Since(start).Milliseconds(), observation)
			t.Log(result)
			if dir := t.ArtifactDir(); dir != "" {
				nearbySizeCheck(t, "write receipt", os.WriteFile(filepath.Join(dir, "sizes.log"), []byte(result+"\n"), 0o600))
			}
		}
	}
}

func nearbySizeCheck(t *testing.T, stage string, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if sdk, ok := errors.AsType[*engine.Error](err); ok {
		t.Fatalf("%s code=%s", stage, sdk.Code)
	}
	t.Fatalf("%s failed (%T)", stage, err)
}

func nearbySizeHistory(ctx context.Context, t *testing.T, e *engine.Engine, want int) []api.HistoryItem {
	t.Helper()
	page, err := e.ListHistory(ctx, api.ListHistoryRequest{Limit: 2})
	nearbySizeCheck(t, "read history", err)
	if len(page.Items) != want || page.NextCursor != "" {
		t.Fatalf("history records=%d want=%d", len(page.Items), want)
	}
	return page.Items
}

func (g nearbySizeGroup) save(ctx context.Context, t *testing.T, e *engine.Engine, role string) (api.HistoryID, []string) {
	var snapshot clip.Snapshot
	if g.name == "tree" {
		for index, count := range []int{nearbyTreeFiles, 1} {
			root := filepath.Join(t.TempDir(), nearbyTreeRoot)
			dir := filepath.Join(root, "子目录", "δ")
			nearbySizeCheck(t, "create nested empty directory", os.MkdirAll(filepath.Join(dir, "空"), 0o700))
			for i := range count {
				nearbySizeCheck(t, "tree deadline", ctx.Err())
				name := fmt.Sprintf("項目-%04d.bin", i)
				data := sha256.Sum256(fmt.Appendf(nil, "%s-%d-%d", role, index, i))
				nearbySizeCheck(t, "write tree file", os.WriteFile(filepath.Join(dir, name), data[:], 0o600))
			}
			snapshot.Files = append(snapshot.Files, clip.File{Name: nearbyTreeRoot, Path: root, Directory: true})
		}
	} else {
		dir := t.TempDir()
		for i, size := range g.sizes {
			name := fmt.Sprintf("part-%d.bin", i)
			path := filepath.Join(dir, name)
			file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			nearbySizeCheck(t, "create persistent source", err)
			// Distinct deterministic ranges expose reordering and offset wrap.
			stream := rand.NewChaCha8(sha256.Sum256([]byte(role + g.name + name)))
			_, writeErr := io.CopyN(file, stream, size)
			closeErr := file.Close()
			nearbySizeCheck(t, "write persistent source", writeErr)
			nearbySizeCheck(t, "close persistent source", closeErr)
			snapshot.Files = append(snapshot.Files, clip.File{Name: name, Path: path, Size: size})
		}
	}
	input, err := localcontent.Input(snapshot)
	nearbySizeCheck(t, "build persistent input", err)
	h, err := e.ImportContent(ctx, input)
	nearbySizeCheck(t, "import persistent input", err)
	// A synthetic local observation keeps directory references unprepared.
	// Rejoin asynchronous admission with the same sequence after lease release.
	observation := api.Observation{Epoch: role, Sequence: 2, Mode: api.ObserveChange, CopyID: g.name, LocalOnly: true, LeaseID: h.LeaseID}
	saved, err := e.ObserveClipboard(ctx, observation)
	releaseErr := e.ReleaseContent(context.Background(), h.LeaseID)
	nearbySizeCheck(t, "save local reference", err)
	nearbySizeCheck(t, "release imported source", releaseErr)
	if saved.Disposition == api.DispPreparing {
		saved, err = e.ObserveClipboard(ctx, observation)
		nearbySizeCheck(t, "finish saving local reference", err)
	}
	if saved.Disposition != api.DispLocalOnly || saved.OperationID != "" || saved.HistoryID == "" || nearbySizeHistory(ctx, t, e, 1)[0].ID != saved.HistoryID {
		t.Fatalf("expected one local reference without dispatch, disposition=%s", saved.Disposition)
	}
	paths := make([]string, len(snapshot.Files))
	for i, file := range snapshot.Files {
		paths[i] = file.Path
	}
	return saved.HistoryID, paths
}

func (g nearbySizeGroup) send(ctx context.Context, t *testing.T, e *engine.Engine, peer string, saved api.HistoryID) int {
	_, files, total := g.totals()
	r, err := e.SendHistory(ctx, api.SendHistoryRequest{
		RequestID: api.RequestID(g.name), HistoryID: saved, DeviceIDs: []api.DeviceID{api.DeviceID(peer)}, CancelOnContext: true,
	})
	nearbySizeCheck(t, "send from history", err)
	if r.SyncError != nil {
		t.Fatalf("history send disposition=%s code=%s", r.SyncDisposition, r.SyncError.Code)
	}
	if r.Phase != api.SubmissionCommitted || r.HistoryID != saved || r.SyncDisposition != api.SyncQueued || r.OperationID == "" {
		t.Fatalf("expected a queued send on the original record, disposition=%s", r.SyncDisposition)
	}
	var last int64
	var advances int
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		op, err := e.GetOperation(ctx, r.OperationID)
		nearbySizeCheck(t, "poll delivery", err)
		if len(op.Targets) != 1 {
			t.Fatalf("expected one target, got %d", len(op.Targets))
		}
		target := op.Targets[0]
		if target.Error != nil {
			t.Fatalf("transfer failed code=%s verified=%d", target.Error.Code, last)
		}
		if p := target.Progress; p != nil {
			if p.TotalBytes != total || p.BytesSent < last || p.BytesSent > total || p.PartCount != files {
				t.Fatalf("invalid progress previous=%d current=%d total=%d files=%d", last, p.BytesSent, p.TotalBytes, p.PartCount)
			}
			if p.BytesSent > last && p.BytesSent < total {
				advances++
			}
			last = p.BytesSent
		}
		if op.Done() {
			if op.Outcome != api.OutcomeSuccess || target.ReceiptStage != api.ReceiptStageRemoteReceived ||
				last != total || (total > 16<<20 && advances == 0) {
				t.Fatalf("outcome=%s verified=%d expected=%d intermediate_advances=%d", op.Outcome, last, total, advances)
			}
			// The durable sync summary is published asynchronously.
			item, err := e.GetItem(ctx, saved)
			nearbySizeCheck(t, "read sender summary", err)
			if item.SyncState == api.HistorySyncSent {
				return advances
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("delivery or persisted receipt timed out, verified=%d", last)
		case <-tick.C:
		}
	}
}

func (g nearbySizeGroup) checkOperations(ctx context.Context, t *testing.T, e *engine.Engine, peer string, saved api.HistoryID) {
	_, files, total := g.totals()
	state, err := e.GetState(ctx)
	nearbySizeCheck(t, "read transfer state", err)
	if len(state.Received) != 0 {
		t.Fatal("host inbox transfer also created an ordinary clipboard receipt")
	}
	var transfers int
	for _, op := range state.Operations {
		if op.Kind == api.OperationPairing {
			continue
		}
		transfers++
		if !op.Done() || op.Error != nil {
			t.Fatal("expected a successful terminal operation")
		}
		if saved != "" {
			if op.Kind != api.OperationSend || op.HistoryID != saved || op.Outcome != api.OutcomeSuccess || len(op.Targets) != 1 {
				t.Fatal("unexpected send operation")
			}
			target := op.Targets[0]
			if target.TargetID != peer || target.TargetKind != api.TargetDevice || target.BackendID != api.LANInstance ||
				target.State != api.TargetSent || target.TransportRoute != api.RouteLANDirect || target.ReceiptStage != api.ReceiptStageRemoteReceived {
				t.Fatal("missing independent LAN remote receipt")
			}
			continue
		}
		r := op.Receive
		if op.Kind != api.OperationReceive || r == nil || r.State != api.ReceiveCommitted || string(r.PeerID) != peer ||
			r.BackendID != api.LANInstance || r.TransportRoute != api.RouteLANDirect || r.FileCount != files ||
			r.Progress.TotalBytes != total || r.Progress.BytesReceived != total || r.Progress.PartCount != files {
			t.Fatal("missing committed LAN receive or incorrect payload counts")
		}
	}
	if transfers != 1 {
		t.Fatalf("transfer operations=%d want=1", transfers)
	}
}

func (g nearbySizeGroup) checkDelivery(ctx context.Context, t *testing.T, e *engine.Engine, peer string, saved api.HistoryID) api.HistoryItem {
	g.checkOperations(ctx, t, e, peer, saved)
	item := nearbySizeHistory(ctx, t, e, 1)[0]
	roots, _, total := g.totals()
	kind := api.HistoryFiles
	if g.name == "tree" {
		kind, total = api.HistoryDirectoryReference, 0
	}
	if item.Kind != kind || len(item.Parts) != roots || item.TotalBytes != total {
		t.Fatal("wrong historical reference kind, root count or size")
	}
	if saved == "" {
		if item.Origin.Kind != api.OriginKindRemoteDevice || string(item.Origin.DeviceID) != peer || len(item.SyncTargets) != 0 {
			t.Fatal("wrong receiver origin or unexpected return send")
		}
		return item
	}
	if item.ID != saved || item.SyncState != api.HistorySyncSent || len(item.SyncTargets) != 1 {
		t.Fatal("history send replaced the record or lost its target")
	}
	target := item.SyncTargets[0]
	if target.TargetID != peer || target.TargetKind != api.TargetDevice || target.BackendID != api.LANInstance ||
		target.TransportRoute != api.RouteLANDirect || target.State != api.TargetSent || target.ReceiptStage != api.ReceiptStageRemoteReceived {
		t.Fatal("missing persisted independent LAN receipt")
	}
	return item
}

func (g nearbySizeGroup) references(ctx context.Context, t *testing.T, e *engine.Engine, item api.HistoryItem, inbox string, outgoing bool) []string {
	h, err := e.RetainHistoryContent(ctx, item.ID)
	nearbySizeCheck(t, "reopen historical content", err)
	defer func() {
		nearbySizeCheck(t, "release historical content", e.ReleaseContent(context.Background(), h.LeaseID))
	}()
	roots, _, _ := g.totals()
	if len(h.Content.Parts) != roots {
		t.Fatal("history lost top-level references")
	}
	var paths []string
	for i, part := range h.Content.Parts {
		if !part.Referenced || part.Kind != api.PartFile {
			t.Fatal("expected a persistent host reference")
		}
		path, err := e.FileReference(ctx, h.LeaseID, part.ID)
		nearbySizeCheck(t, "resolve host reference", err)
		if g.name == "tree" {
			var ok bool
			path, ok = localcontent.DirectoryPath(path)
			if !ok || part.MIME != directory.ReferenceMIME || !strings.Contains(filepath.Base(path), nearbyTreeRoot) {
				t.Fatal("lost Unicode directory reference")
			}
		} else if part.Size != g.sizes[i] || part.Name != fmt.Sprintf("part-%d.bin", i) || filepath.Base(path) != part.Name {
			t.Fatalf("wrong file name or byte count at index %d", i)
		}
		if !filepath.IsAbs(path) || slices.Contains(paths, path) || (!outgoing && filepath.Dir(path) != inbox) {
			t.Fatal("aliased root or wrong receive destination")
		}
		paths = append(paths, path)
	}
	return paths
}

// Digest each root separately so two equally named trees cannot silently merge.
// Include empty directories and all relative names. Allow only top-level
// collision renames. The sorted root hashes are independent of publish order.
func (g nearbySizeGroup) digest(ctx context.Context, t *testing.T, paths []string) string {
	buf := make([]byte, 128<<10)
	var sums []string
	var files, dirs int
	var total int64
	for _, root := range paths {
		inventory := sha256.New()
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			if entry.IsDir() {
				dirs++
				_, _ = fmt.Fprintf(inventory, "dir %q\n", filepath.ToSlash(rel))
				return nil
			}
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() {
				return errors.New("unexpected non-regular entry")
			}
			if rel == "." {
				rel = filepath.Base(root)
			}
			file, err := os.Open(path)
			if err != nil {
				return err
			}
			sha, b3 := sha256.New(), blake3.New()
			n, readErr := io.CopyBuffer(io.MultiWriter(sha, b3), io.LimitReader(file, info.Size()+1), buf)
			closeErr := file.Close()
			if readErr != nil || closeErr != nil || n != info.Size() {
				return errors.New("incomplete file read")
			}
			_, _ = fmt.Fprintf(inventory, "file %q %d %x %x\n", filepath.ToSlash(rel), n, sha.Sum(nil), b3.Sum(nil))
			files++
			total += n
			return nil
		})
		nearbySizeCheck(t, "hash file inventory", err)
		sums = append(sums, fmt.Sprintf("%x", inventory.Sum(nil)))
	}
	wantDirs := 0
	if g.name == "tree" {
		wantDirs = 8 // Two roots, each with two nested directories and an empty leaf.
	}
	if _, wantFiles, wantBytes := g.totals(); files != wantFiles || total != wantBytes || dirs != wantDirs {
		t.Fatalf("inventory files=%d bytes=%d dirs=%d want_files=%d want_bytes=%d want_dirs=%d", files, total, dirs, wantFiles, wantBytes, wantDirs)
	}
	slices.Sort(sums)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(sums, "\n"))))
}

func checkNearbySizeInbox(t *testing.T, inbox string, roots int, original os.FileInfo) {
	t.Helper()
	if original != nil {
		roots++
		dir := filepath.Join(inbox, nearbyTreeRoot)
		current, err := os.Lstat(dir)
		if err != nil || !os.SameFile(original, current) {
			t.Fatal("pre-existing directory was replaced")
		}
		children, err := os.ReadDir(dir)
		if err != nil || len(children) != 1 || children[0].Name() != "keep" || !children[0].Type().IsRegular() {
			t.Fatal("published into the pre-existing directory")
		}
		content, err := os.ReadFile(filepath.Join(dir, "keep"))
		if err != nil || string(content) != "original" {
			t.Fatal("pre-existing file changed")
		}
	}
	entries, err := os.ReadDir(inbox)
	if err != nil || len(entries) != roots {
		t.Fatalf("inbox entries=%d want=%d including any pre-existing roots", len(entries), roots)
	}
}

// Observe the real persistent source reopened by SendHistory. The HTTP/2
// handler passes the request context to Open. Its cancellation channel
// distinguishes streams without retaining request metadata or file paths.
type nearbySizeSource struct {
	localcontent.PathSource
	pulls *nearbySizePulls
}

type nearbySizeReader struct {
	*os.File
	pulls *nearbySizePulls
	done  <-chan struct{}
	size  int64
}

func (s nearbySizeSource) Open(ctx context.Context) (io.ReadCloser, api.FileMeta, error) {
	r, meta, err := s.PathSource.Open(ctx)
	if err != nil {
		return nil, meta, err
	}
	file, ok := r.(*os.File)
	if !ok {
		_ = r.Close()
		return nil, meta, errors.New("expected an open host file")
	}
	return &nearbySizeReader{file, s.pulls, ctx.Done(), meta.Size}, meta, nil
}

type nearbySizeRange struct{ start, bytes int64 }

// Each flat group has one chunked file and at most one small-file batch.
type nearbySizePulls struct {
	mu         sync.Mutex
	wave       chan struct{}
	chunks     map[<-chan struct{}]nearbySizeRange
	active     int
	peak       int
	batch      <-chan struct{}
	batchBytes int64
}

func (r *nearbySizeReader) ReadAt(buf []byte, off int64) (int, error) {
	const chunk = 4 << 20
	p := r.pulls
	p.mu.Lock()
	if r.size <= chunk {
		defer p.mu.Unlock()
		if p.batch != nil && p.batch != r.done {
			return 0, errors.New("small files did not share one request")
		}
		p.batch = r.done
		n, err := r.File.ReadAt(buf, off)
		p.batchBytes += int64(n)
		return n, err
	}
	span, seen := p.chunks[r.done]
	if !seen {
		span.start = off
		p.chunks[r.done] = span
		p.active++
		p.peak = max(p.peak, p.active)
	}
	wait := !seen && r.size >= 4*chunk && len(p.chunks) <= 4
	if wait && len(p.chunks) == 4 {
		close(p.wave)
	}
	p.mu.Unlock()
	// Hold only the first read of the first four requests. A sequential
	// downloader cannot satisfy this barrier by opening ranges one at a time.
	if wait {
		select {
		case <-p.wave:
		case <-r.done:
			return 0, context.Canceled
		case <-time.After(10 * time.Second):
			return 0, errors.New("four concurrent chunk pulls did not arrive")
		}
	}
	if off != span.start+span.bytes {
		return 0, errors.New("non-contiguous range")
	}
	n, err := r.File.ReadAt(buf, off)
	span.bytes += int64(n)
	p.mu.Lock()
	p.chunks[r.done] = span
	if span.bytes == min(chunk, r.size-span.start) {
		p.active--
	}
	p.mu.Unlock()
	return n, err
}

func (p *nearbySizePulls) check(t *testing.T, sizes []int64, total int64) string {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	const chunk = 4 << 20
	size := sizes[len(sizes)-1]
	if p.active != 0 || p.peak > 4 || (size >= 4*chunk && p.peak != 4) {
		t.Fatalf("unexpected concurrent chunk pulls peak=%d pending=%d", p.peak, p.active)
	}
	if p.batchBytes != total-size || (total > size && p.batch == nil) || int64(len(p.chunks)) != (size+chunk-1)/chunk {
		t.Fatalf("unexpected batch bytes=%d chunk requests=%d", p.batchBytes, len(p.chunks))
	}
	seen := make(map[int64]bool)
	for _, span := range p.chunks {
		if span.start < 0 || span.start >= size || span.start%chunk != 0 || seen[span.start] || span.bytes != min(chunk, size-span.start) {
			t.Fatalf("invalid chunk start=%d bytes=%d", span.start, span.bytes)
		}
		seen[span.start] = true
	}
	return fmt.Sprintf(" chunk_requests=%d batch_bytes=%d peak_chunk_pulls=%d", len(p.chunks), p.batchBytes, p.peak)
}
