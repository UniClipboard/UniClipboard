package clipboardintegration

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/localcontent"
)

// clipboardHost connects the system clipboard to the engine, following the
// observation and application protocol of the engine contract (section 8):
// it polls the clipboard and reports changes, writes received content, and
// keeps the two from echoing each other by serializing both and reporting what
// it read back after each write.
type Clipboard struct {
	offerCopy func(engineapi.LeaseID, clip.Snapshot)
	e         Engine
	board     Board
	poll      time.Duration
	emit      func(api.Event)
	events    <-chan api.Event
	logger    *slog.Logger
	diag      *captureLog
	name      func(ctx context.Context, id engineapi.DeviceID) string
	// channelName names an external channel for the event log.
	channelName func(ctx context.Context, id string) string

	mu             sync.Mutex // observation, application and explicit sends take turns
	epoch          string
	seq            uint64
	seen           string // hash of the clipboard as last read
	seenCopyID     string
	seenOLE        *clip.OLEFileCopy
	seenFiles      []clip.File
	failedCopyID   string // a terminal capture failure for one native generation
	unread         unreadItem
	readStarted    time.Time // when the last read that can set a baseline began
	launch         *launchCopies
	now            func() time.Time // for tests
	blockedCopyID  string
	uncertainWrite *unconfirmedWrite
	heldPaths      []string
	held           engineapi.LeaseID // lease on the received files now on the clipboard
	tried          map[engineapi.ReceiptID]bool
	retry          *applyRetry
	lastSuperseded engineapi.ReceiptID // suppress duplicate diagnostics across polls
	initialized    bool
	restores       map[string]*restoreRecord
}

// Only the current receipt may retry. Never rebase a retry onto a newer copy.
type applyRetry struct {
	receipt  engineapi.ReceiptID
	epoch    string
	sequence uint64
	copyID   string
	attempts int
}

func (a *applyRetry) current(c *Clipboard) bool {
	return a.epoch == c.epoch && a.sequence == c.seq && a.copyID != "" && a.copyID == c.seenCopyID
}

func (c *Clipboard) retryAfterFailure(ctx context.Context, a *applyRetry, err, reportErr error) {
	if a == nil || a.attempts >= 2 || !a.current(c) || reportErr != nil {
		return
	}
	if ctx.Err() != nil || err == nil || errors.Is(err, context.Canceled) {
		return
	}
	if capture, ok := errors.AsType[*imagecapture.Error](err); ok && capture.Code != imagecapture.Unavailable {
		return
	}
	a.attempts++
	c.retry = a
}

// unreadItem is a copy that cannot be read while there is no baseline. Once
// skipped, the baseline stands for the copy without its content.
type unreadItem struct {
	copyID  string
	since   time.Time // when the first read that failed, or whose import failed, began
	skipped bool
}

func (u unreadItem) stands(copyID string) bool { return u.skipped && u.copyID == copyID }

// launchCopies outlives the adapter, which is replaced on every reconnect.
type launchCopies struct {
	first string // the copy that was there when Unic started
	// missed is a later copy that was skipped. It may be saved nowhere, even once
	// it can be read, so only the user can replace it.
	missed string
}

func newLaunchCopies(b Board) *launchCopies {
	launch := &launchCopies{}
	if source, ok := b.(interface{ ClipboardGeneration() string }); ok {
		launch.first = source.ClipboardGeneration()
	}
	return launch
}

type unconfirmedWrite struct {
	// Set if the native write completed under this generation but its
	// read-back could not confirm it as the current snapshot.
	completedCopyID string
}

func (c *Clipboard) lost(err error) bool {
	var ee *engine.Error
	if errors.As(err, &ee) {
		switch ee.Code {
		case engineapi.CodeConflict, engineapi.CodeInvalidArgument, engineapi.CodeInvalidState, engineapi.CodeSuspended:
			return true
		}
	}
	return false
}

// importSnap leases the content of a snapshot. A failed image import must not
// become an empty change, because that would advance the native baseline.
func (c *Clipboard) importSnap(ctx context.Context, s clip.Snapshot) (engineapi.LeaseID, error) {
	c.diag.start("import")
	in, closeReaders, err := localcontent.InputWithStaging(s)
	if err != nil {
		image := hasImagePart(s)
		c.diag.record("import", "failed", err, captureDetails{image: image})
		if image {
			return "", err
		}
		return "", nil
	}
	defer closeReaders()
	h, err := c.e.ImportContent(ctx, in)
	if err != nil {
		image := hasImagePart(s)
		c.diag.record("import", "failed", err, captureDetails{image: image})
		if image {
			return "", err
		}
		var ee *engine.Error
		if errors.As(err, &ee) {
			switch ee.Code {
			case engineapi.CodeLimitExceeded, engineapi.CodeUnsupported, engineapi.CodeInvalidArgument, engineapi.CodeSourceChanged:
				return "", nil
			}
		}
		return "", err
	}
	return h.LeaseID, nil
}

// finalImport reports an import that fails again for the same content.
func finalImport(err error) bool {
	if failure, ok := errors.AsType[*imagecapture.Error](err); ok {
		return failure.Code != imagecapture.Unavailable
	}
	failure, ok := errors.AsType[*engine.Error](err)
	return ok && (failure.Code == engineapi.CodeLimitExceeded || failure.Code == engineapi.CodeUnsupported ||
		failure.Code == engineapi.CodeInvalidArgument || failure.Code == engineapi.CodeSourceChanged)
}

func hasImagePart(s clip.Snapshot) bool {
	for _, part := range s.Parts {
		if part.Format == clip.PNG || clip.IsOriginalImage(part.Format) {
			return true
		}
	}
	return false
}

func (c *Clipboard) release(l engineapi.LeaseID) {
	if l != "" {
		_ = c.e.ReleaseContent(context.Background(), l)
	}
}

// remember sets the baseline. Everything known about a failed read belongs to
// the baseline before it.
//
// Keep the native sequence for conditional writes even when OLE maintenance
// does not represent a new user copy. Retain only the current file list.
func (c *Clipboard) remember(s clip.Snapshot, hash string) {
	c.failedCopyID, c.unread = "", unreadItem{}
	if s.CopyID != c.launch.missed {
		c.launch.missed = ""
	}
	c.seen, c.seenCopyID = hash, s.CopyID
	c.seenOLE, c.seenFiles = s.OLEFile, nil
	if s.OLEFile != nil && s.OLEFile.Owner != 0 {
		c.seenFiles = slices.Clone(s.Files)
	}
}

// rebase starts a new observation epoch with the clipboard as it is now, which
// sends nothing. lease, if not empty, is the content of snap already imported.
func (c *Clipboard) rebase(ctx context.Context, snap clip.Snapshot, lease engineapi.LeaseID, haveLease bool) error {
	if !haveLease {
		l, err := c.importSnap(ctx, snap)
		if err != nil {
			return err
		}
		lease = l
		defer c.release(lease)
	}
	return c.rebaseWith(ctx, snap, lease, c.e.ObserveClipboard)
}

func (c *Clipboard) rebaseWith(ctx context.Context, snap clip.Snapshot, lease engineapi.LeaseID, observe func(context.Context, engineapi.Observation) (engineapi.ObservationResult, error)) error {
	c.diag.start("baseline")
	epoch := "e-" + randID()
	_, err := observe(ctx, engineapi.Observation{Epoch: epoch, Sequence: 1, Mode: engineapi.ObserveBaseline, LeaseID: lease, CopyID: c.observationID(snap)})
	if err != nil {
		c.diag.record("baseline", "failed", err, captureDetails{image: hasImagePart(snap)})
		c.epoch = ""
		return err
	}
	c.diag.record("baseline", "baseline", nil, captureDetails{image: hasImagePart(snap)})
	c.epoch, c.seq = epoch, 1
	c.remember(snap, snap.ObservationHash())
	c.blockedCopyID = ""
	return nil
}

// skipUnread keeps a copy that cannot be read from holding up the first
// baseline. A final failure is skipped at once and not read again. Any other
// failure gets startReadLimit, counted from readStarted of the first one, but
// only where a copy ID names one copy for good. Elsewhere the same copy could
// come back under a new ID and look like a new one. c.mu held.
func (c *Clipboard) skipUnread(ctx context.Context, copyID string, cause error, final bool) {
	if c.epoch == "" && copyID != "" && c.uncertainWrite == nil {
		if c.unread.copyID != copyID {
			c.unread = unreadItem{copyID: copyID, since: c.readStarted}
		}
		if final || c.namesCopies() && c.now().Sub(c.unread.since) >= startReadLimit {
			c.startWithout(ctx, copyID, cause)
		}
	}
	if final {
		c.failedCopyID = copyID
	}
}

// startWithout sets a baseline for a copy whose content is unknown. A baseline
// is never saved or sent. If the copy can be read later, completeUnread adds its
// content.
func (c *Clipboard) startWithout(ctx context.Context, copyID string, cause error) {
	if err := c.rebase(ctx, clip.Snapshot{CopyID: copyID}, "", true); err != nil {
		return
	}
	c.unread = unreadItem{copyID: copyID, skipped: true}
	if copyID != c.launch.first {
		c.launch.missed = copyID
	}
	c.diag.result("baseline", "skipped", cause)
}

// completeUnread adds the content of a skipped copy to the baseline that already
// stands for it. The Engine is not told. It would need a new epoch for that, and
// then refuse text that a reconnecting device is still sending.
func (c *Clipboard) completeUnread(s clip.Snapshot) bool {
	if c.epoch == "" || !c.unread.stands(s.CopyID) {
		return false
	}
	c.remember(s, s.ObservationHash())
	return true
}

// readCopy reads the clipboard and notes when it began, for the time limit in
// skipUnread. c.mu held.
func (c *Clipboard) readCopy() (clip.Snapshot, string, error) {
	c.readStarted = c.now()
	return readForCapture(c.board)
}

func (c *Clipboard) namesCopies() bool {
	native, ok := c.board.(copyIdentity)
	return ok && native.HasCopyID()
}

func (c *Clipboard) generation() string {
	if source, ok := c.board.(interface{ ClipboardGeneration() string }); ok {
		return source.ClipboardGeneration()
	}
	return ""
}

func (c *Clipboard) observeCaptureBlock(ctx context.Context, copyID, marker string) {
	if c.completeUnread(clip.Snapshot{CopyID: copyID}) {
		c.blockedCopyID = copyID
		return
	}
	if c.epoch == "" {
		if err := c.rebase(ctx, clip.Snapshot{CopyID: copyID}, "", true); err != nil {
			c.epoch = ""
			return
		}
		c.blockedCopyID = copyID
		return
	}
	if copyID == c.blockedCopyID {
		return
	}
	// Advance the observation without a content lease. Keep any clipboard file
	// lease until a readable snapshot confirms which files remain in use.
	c.seq++
	if _, err := c.e.ObserveClipboard(ctx, engineapi.Observation{Epoch: c.epoch, Sequence: c.seq, Mode: engineapi.ObserveChange}); err != nil {
		if c.lost(err) {
			c.epoch = ""
		}
		return
	}
	c.remember(clip.Snapshot{CopyID: copyID}, "")
	c.blockedCopyID = copyID
	if recorder, ok := c.e.(interface {
		RecordCaptureBlock(context.Context, engineapi.CaptureBlockReport) (string, error)
	}); ok {
		_, _ = recorder.RecordCaptureBlock(ctx, engineapi.CaptureBlockReport{OSMarker: marker})
	}
}

// Keep the native generation unmodified for conditional writes.
func (c *Clipboard) observationID(s clip.Snapshot) string {
	if !s.ImageCandidate() {
		return c.copyID(s)
	}
	// A Wayland selection generation also distinguishes a fresh image copy,
	// even though it does not support conditional clipboard writes.
	if len(s.WriteMarker) == clip.WriteMarkerSize {
		return clip.ImageWritePrefix + s.WriteMarker + ":" + s.CopyID
	}
	return s.CopyID
}

func (c *Clipboard) copyID(s clip.Snapshot) string {
	if c.namesCopies() {
		return s.CopyID
	}
	return ""
}

// tick looks at the clipboard once.
func (c *Clipboard) tick(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tickLocked(ctx)
}

func (c *Clipboard) tickLocked(ctx context.Context) {
	c.diag.start("poll")
	var beforeGeneration string
	if c.uncertainWrite == nil {
		beforeGeneration = c.generation()
		if beforeGeneration != "" {
			if beforeGeneration == c.failedCopyID {
				c.skipUnread(ctx, beforeGeneration, nil, true)
				return
			}
			if c.epoch != "" && beforeGeneration == c.seenCopyID && !c.unread.stands(beforeGeneration) {
				return
			}
		}
	}
	c.diag.start("read")
	s, marker, err := c.readCopy()
	defer s.ReleaseOriginalImages()
	if err != nil {
		phase := "read"
		failure, image := errors.AsType[*imagecapture.Error](err)
		if image {
			phase = "image"
		}
		c.diag.record(phase, "failed", err, captureDetails{image: image})
		if beforeGeneration == "" || beforeGeneration != c.generation() {
			return
		}
		// Only a terminal image failure suppresses another read of this
		// generation. Without a baseline, an unavailable image can still arrive.
		final := image && (c.epoch != "" || failure.Code != imagecapture.Unavailable)
		c.skipUnread(ctx, beforeGeneration, err, final)
		return
	}
	if marker != "" {
		c.diag.result("read", "blocked", nil)
		c.observeCaptureBlock(ctx, s.CopyID, marker)
		return
	}
	if c.diag != nil && hasImagePart(s) {
		c.diag.record("read", "succeeded", nil, captureDetails{image: true})
	}
	c.observeSnapshotLocked(ctx, s)
}

func (c *Clipboard) observeBaseline(ctx context.Context, s clip.Snapshot) bool {
	if c.completeUnread(s) {
		return true
	}
	err := c.rebase(ctx, s, "", false)
	if err == nil {
		return true
	}
	final := hasImagePart(s) && finalImport(err)
	if final || !c.lost(err) { // A suspended Engine says nothing about the copy.
		c.skipUnread(ctx, s.CopyID, err, final)
	}
	return false
}

func (c *Clipboard) observeSnapshotLocked(ctx context.Context, s clip.Snapshot) {
	c.reconcileFiles(ctx, s)
	if c.held != "" && !sameHeldPaths(s, c.heldPaths) {
		c.release(c.held)
		c.held, c.heldPaths = "", nil
	}
	c.blockedCopyID = ""
	copyID := c.copyID(s)
	if pending := c.uncertainWrite; pending != nil && pending.completedCopyID != "" && copyID != "" && copyID != pending.completedCopyID {
		// A later stable generation belongs to a separate clipboard change.
		c.uncertainWrite = nil
	}
	localOnly := c.uncertainWrite != nil
	if c.epoch == "" || c.unread.stands(s.CopyID) {
		baseline := s
		if localOnly {
			baseline = clip.Snapshot{}
		}
		if !c.observeBaseline(ctx, baseline) || !localOnly {
			return
		}
	}
	h := s.ObservationHash()
	changed := h != c.seen
	newCopy := s.CopyID != "" && s.CopyID != c.seenCopyID
	if !changed && !newCopy && !localOnly {
		return
	}
	if !changed && newCopy && !localOnly && s.OLEFile.Continues(c.seenOLE) && slices.Equal(s.Files, c.seenFiles) {
		c.remember(s, h)
		return
	}
	if newCopy && !localOnly && len(s.Files) == 1 && !s.Files[0].Directory {
		source, canRead := c.board.(interface{ ReadFileImage(string) []byte })
		interest, canAsk := c.e.(interface {
			WantsClipboardFileImage(context.Context) (bool, error)
		})
		if canRead && canAsk {
			if wanted, err := interest.WantsClipboardFileImage(ctx); err == nil && wanted {
				s.FileImagePNG = source.ReadFileImage(s.CopyID)
			}
		}
	}
	if !changed && c.observationID(s) == "" && len(s.FileImagePNG) == 0 && !localOnly {
		c.diag.result("observe", "unchanged", nil)
		c.seenCopyID = s.CopyID
		return
	}
	lease, err := c.importSnap(ctx, s)
	if err != nil {
		if hasImagePart(s) {
			c.failedCopyID = s.CopyID
		}
		return
	}
	defer c.release(lease)
	details := captureDetails{image: c.diag != nil && hasImagePart(s)}
	if details.image {
		c.diag.record("import", "succeeded", nil, details)
	}
	c.seq++
	c.diag.start("observe")
	res, err := c.e.ObserveClipboard(ctx, engineapi.Observation{
		Epoch: c.epoch, Sequence: c.seq, Mode: engineapi.ObserveChange, LeaseID: lease,
		CopyID: c.observationID(s), LocalOnly: localOnly, AppleHandoff: s.AppleHandoff,
	})
	if err == nil {
		details.persisted = res.HistoryID != ""
		c.diag.record("observe", string(res.Disposition), nil, details)
		if c.offerCopy != nil && lease != "" && !localOnly {
			c.offerCopy(lease, s)
		}
		c.remember(s, h)
		c.uncertainWrite = nil
		if res.Disposition == engineapi.DispSubmitted {
			c.emit(api.Event{Kind: "sent", Info: describe(s)})
		}
	} else {
		c.diag.record("observe", "failed", err, details)
		if c.lost(err) {
			c.epoch = ""
		}
	}
}

// Run observes the clipboard and applies received content until ctx ends.
func (c *Clipboard) Run(ctx context.Context) {
	if !c.Ready() {
		t := time.NewTimer(c.poll)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
	c.Initialize(ctx)
	events := c.events
	if local, ok := c.e.(interface {
		receiptEvents(context.Context) <-chan api.Event
	}); ok {
		events = local.receiptEvents(ctx)
	}
	t := time.NewTicker(c.poll)
	defer t.Stop()
	var changes <-chan struct{}
	var retryListener <-chan time.Time
	source, ok := c.board.(interface {
		ClipboardChanges(context.Context) <-chan struct{}
	})
	if ok {
		changes = source.ClipboardChanges(ctx)
	}
	defer func() { c.mu.Lock(); defer c.mu.Unlock(); c.release(c.held); c.held = "" }()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.tryApply(ctx)
			c.tick(ctx)
		case ev, ok := <-events:
			if !ok {
				events = nil
			} else if ev.Kind == "received" {
				c.applyReceived(ctx, false)
			}
		case <-retryListener:
			retryListener = nil
			changes = source.ClipboardChanges(ctx)
		case _, ok := <-changes:
			if !ok {
				if ctx.Err() != nil {
					return
				}
				c.diag.result("listener", "failed", nil)
				retryListener = time.After(5 * time.Second)
				changes = nil
				continue
			}
			// As on a timer tick, check pending receipts before advancing the
			// baseline. A newer local copy must win even if both hints are ready.
			c.applyReceived(ctx, false)
			c.tick(ctx)
		}
	}
}

// tryApply puts the newest received content on the clipboard, unless the
// clipboard moved on since it was last observed (then the user's newer copy
// wins).
func (c *Clipboard) tryApply(ctx context.Context) {
	c.applyReceived(ctx, true)
}

// Receipt events include our own apply results. Only a poll may retry.
func (c *Clipboard) applyReceived(ctx context.Context, poll bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.nextReceipt(ctx)
	if r == nil {
		return
	}
	attempt := c.retry
	c.retry = nil
	retrying := attempt != nil && attempt.receipt == r.ReceiptID
	if retrying {
		if !attempt.current(c) {
			c.logApplySkip(ctx, "local_changed")
			return
		}
		if r.ApplyState != engineapi.ApplyDeferred && r.ApplyState != engineapi.ApplyAvailable {
			return
		}
		if !poll {
			c.retry = attempt
			return
		}
	} else if r.ApplyState != engineapi.ApplyAvailable || c.tried[r.ReceiptID] {
		return
	}
	c.tried[r.ReceiptID] = true
	if r.ChannelID != "" && !r.AutoApply {
		c.logApplySkip(ctx, "channel_disabled")
		return // the user turned automatic writing off for this channel; it stays in the list and history
	}

	// Pick up whatever the user copied since the last poll first.
	epoch, sequence, blocked, skipped := c.epoch, c.seq, c.blockedCopyID, c.unread
	c.tickLocked(ctx) // starts an epoch if there is none, or reports a newer copy
	switch {
	case c.epoch == "":
		c.logApplySkip(ctx, "baseline_unavailable")
		return
	case c.uncertainWrite != nil:
		c.logApplySkip(ctx, "unverified_write")
		return
	case blocked != c.blockedCopyID && !skipped.stands(c.blockedCopyID) || epoch != "" && (epoch != c.epoch || sequence != c.seq):
		c.logApplySkip(ctx, "local_changed")
		return
	}
	if !retrying {
		attempt = &applyRetry{receipt: r.ReceiptID, epoch: c.epoch, sequence: c.seq, copyID: c.seenCopyID}
	} else if !attempt.current(c) {
		c.logApplySkip(ctx, "local_changed")
		return
	}
	tk, err := c.e.BeginApply(ctx, engineapi.ApplyRequest{ReceiptID: r.ReceiptID, ExpectedEpoch: c.epoch, ExpectedSequence: c.seq, Automatic: true})
	if err != nil {
		if c.lost(err) {
			c.epoch = ""
		}
		ee, _ := errors.AsType[*engine.Error](err)
		switch {
		case ee != nil && ee.Code == engineapi.CodeSyncDisabled:
			c.logApplySkip(ctx, "sync_disabled")
		case ee != nil && ee.Code == engineapi.CodeConflict:
			c.logApplySkip(ctx, "begin_conflict")
		default:
			c.logApplySkip(ctx, "begin_failed")
			c.diag.result("apply", "failed", err)
		}
		return
	}
	category, ok := c.writeTicket(ctx, tk, "received", attempt)
	if !ok {
		return
	}
	// The list entry has done its job. Without it, only the lease on files that
	// are on the clipboard keeps the content, as it did before the list existed.
	_ = c.e.DismissReceived(ctx, r.ReceiptID)
	who := ""
	if r.ChannelID != "" {
		who = c.channelName(ctx, r.ChannelID)
	} else {
		who = c.name(ctx, r.PeerID)
	}
	c.emit(api.Event{Kind: "received", Peer: who, Info: category})
}

func (c *Clipboard) nextReceipt(ctx context.Context) *engineapi.ReceivedContent {
	c.diag.start("received")
	rs, err := c.e.ListReceived(ctx)
	if err != nil {
		c.diag.result("received", "failed", err)
		return nil
	}
	if len(rs) == 0 {
		c.retry = nil
		c.lastSuperseded = ""
		return nil
	}
	live := map[engineapi.ReceiptID]bool{}
	for _, r := range rs {
		live[r.ReceiptID] = true
	}
	for id := range c.tried {
		if !live[id] {
			delete(c.tried, id)
		}
	}
	i := slices.IndexFunc(rs, func(candidate engineapi.ReceivedContent) bool {
		return !candidate.AutoApplySuperseded
	})
	if i == 0 {
		c.lastSuperseded = ""
	} else if id := rs[0].ReceiptID; id != c.lastSuperseded {
		c.lastSuperseded = id
		if !c.tried[id] {
			c.logApplySkip(ctx, "superseded")
		}
	}
	if i < 0 {
		c.retry = nil
		return nil
	}
	return &rs[i]
}

func (c *Clipboard) logApplySkip(ctx context.Context, reason string) {
	if c.logger != nil {
		c.logger.InfoContext(ctx, "desktop.clipboard_apply", "trigger", "received", "result", "skipped", "reason", reason)
	}
}

// checkBeforeWrite closes the ticket on conflict and returns a diagnostic reason.
func (c *Clipboard) checkBeforeWrite(ctx context.Context, tk engineapi.ApplyTicket, attempt *applyRetry) (expected, reason string) {
	generation := c.generation()
	current, marker, readErr := readForCapture(c.board)
	expected = c.copyID(current)
	retrying := attempt != nil && attempt.attempts > 0
	conflict := readErr != nil || (retrying && current.CopyID != attempt.copyID) || current.ObservationHash() != c.seen || (expected != "" && expected != c.seenCopyID) ||
		((marker != "" || c.blockedCopyID != "") && current.CopyID != c.blockedCopyID)
	// The copy from startup can be replaced like any other baseline, even though
	// its content is unknown. A newer copy never can.
	if generation == c.launch.first && marker == "" && c.unread.stands(generation) && c.generation() == generation &&
		(readErr != nil || current.CopyID == generation) {
		conflict, expected = false, c.copyID(clip.Snapshot{CopyID: generation})
	}
	// A user can restore something over a readable copy. Received content waits.
	if attempt != nil && c.launch.missed != "" && c.launch.missed == current.CopyID {
		conflict = true
	}
	current.ReleaseOriginalImages()
	if conflict || ctx.Err() != nil {
		reason = "prewrite_changed"
		if ctx.Err() != nil {
			reason = "prewrite_cancelled"
		} else if readErr != nil {
			reason = "prewrite_read_failed"
		}
		reportErr := c.e.ReportApplyResult(context.WithoutCancel(ctx), engineapi.ApplyResult{Token: tk.Token, Outcome: engineapi.ApplyOutcomeDeferred, ErrorCode: "conflict"})
		c.retryAfterFailure(ctx, attempt, readErr, reportErr)
		c.release(tk.LeaseID)
		if readErr == nil && ctx.Err() == nil {
			c.tickLocked(ctx)
		}
		return "", reason
	}
	return expected, ""
}

// writeTicket writes the ticket's content to the clipboard and reports the
// result with what was read back as baseline, so the write does not bounce
// back. It returns the applied content category on success. The ticket is
// closed either way. c.mu held.
func (c *Clipboard) writeTicket(ctx context.Context, tk engineapi.ApplyTicket, trigger string, attempt *applyRetry) (string, bool) {
	started := time.Now()
	outcome, reason := engineapi.ApplyOutcomeFailed, "snapshot_failed"
	if c.logger != nil {
		defer func() {
			level := slog.LevelDebug
			if outcome == engineapi.ApplyOutcomeFailed {
				level = slog.LevelWarn
			} else if trigger == "received" {
				level = slog.LevelInfo
			}
			c.logger.Log(ctx, level, "desktop.clipboard_apply", "trigger", trigger,
				"result", string(outcome), "reason", reason, "duration_ms", time.Since(started).Milliseconds())
		}()
	}
	snap, hasFiles, err := c.snapshotOf(ctx, tk)
	defer snap.ReleaseOriginalImages()
	if err != nil || ctx.Err() != nil {
		_ = c.e.ReportApplyResult(context.WithoutCancel(ctx), engineapi.ApplyResult{Token: tk.Token, Outcome: engineapi.ApplyOutcomeFailed, ErrorCode: "write_failed"})
		c.release(tk.LeaseID)
		return "", false
	}
	expected, reason := c.checkBeforeWrite(ctx, tk, attempt)
	if reason != "" {
		outcome = engineapi.ApplyOutcomeDeferred
		return "", false
	}
	if snap.ImageCandidate() {
		snap.WriteMarker = rand.Text()[:clip.WriteMarkerSize]
	}
	var written string
	var writeErr error
	if attempt != nil && attempt.attempts > 0 {
		written, writeErr = retryWrite(ctx, c.board, snap, attempt.copyID)
	} else if c.unread.skipped && expected != "" {
		// Nothing of this copy or a newer one is saved yet, so check again
		// inside the write.
		written, writeErr = retryWrite(ctx, c.board, snap, expected)
	} else {
		written, writeErr = writeBoard(c.board, snap, expected)
	}
	if writeErr != nil && written == "" {
		c.diag.result("apply", "failed", writeErr)
		reason = "native_write_failed"
		if expected != "" {
			outcome = engineapi.ApplyOutcomeDeferred
		}
		reportErr := c.e.ReportApplyResult(ctx, engineapi.ApplyResult{Token: tk.Token, Outcome: outcome, ErrorCode: "write_failed"})
		if expected != "" {
			c.retryAfterFailure(ctx, attempt, writeErr, reportErr)
		}
		c.release(tk.LeaseID)
		c.tickLocked(ctx)
		return "", false
	}

	// The system may add representations of its own to what was written; what
	// is on the clipboard now is the baseline, so that it does not bounce back.
	back, marker, rerr := c.readCopy()
	defer back.ReleaseOriginalImages()
	if reason = applyReadbackFailure(snap, back, written, marker, writeErr, rerr); reason != "" {
		c.endUnverifiedApply(ctx, tk, snap, back, rerr)
		if marker != "" && rerr == nil {
			c.observeCaptureBlock(ctx, back.CopyID, marker)
		} else {
			c.observeAfterUnverifiedWrite(ctx, back, rerr, written, writeErr)
		}
		return "", false
	}
	c.reconcileFiles(ctx, back)
	c.uncertainWrite = nil
	// The clipboard can now outlive the ticket, including when reporting fails.
	old := c.held
	if hasFiles {
		c.holdExternalFiles(snap, tk.LeaseID)
	} else {
		c.held, c.heldPaths = "", nil
		defer c.release(tk.LeaseID)
	}
	c.release(old)
	if snap.WriteMarker != back.WriteMarker {
		back.WriteMarker = ""
	}
	base, err := c.importSnap(ctx, back)
	if err != nil {
		reason = "baseline_import_failed"
		_ = c.e.ReportApplyResult(ctx, engineapi.ApplyResult{Token: tk.Token, Outcome: engineapi.ApplyOutcomeFailed, ErrorCode: "unavailable"})
		c.epoch = ""
		return "", false
	}
	c.seq++
	err = c.e.ReportApplyResult(ctx, engineapi.ApplyResult{
		Token: tk.Token, Outcome: engineapi.ApplyOutcomeApplied, BaselineLeaseID: base,
		Epoch: c.epoch, Sequence: c.seq, CopyID: c.observationID(back),
	})
	c.release(base)
	if err != nil {
		// The user copied something while we wrote, or the engine voided the
		// ticket. Look at the clipboard as it really is.
		reason = "apply_result_rejected"
		_ = c.e.ReportApplyResult(ctx, engineapi.ApplyResult{Token: tk.Token, Outcome: engineapi.ApplyOutcomeFailed, ErrorCode: "conflict"})
		c.epoch = ""
		return "", false
	}
	c.remember(back, back.ObservationHash())
	c.blockedCopyID = ""
	outcome, reason = engineapi.ApplyOutcomeApplied, ""
	return describe(snap), true
}

func (c *Clipboard) endUnverifiedApply(ctx context.Context, ticket engineapi.ApplyTicket, snap, back clip.Snapshot, readErr error) {
	_ = c.e.ReportApplyResult(ctx, engineapi.ApplyResult{Token: ticket.Token, Outcome: engineapi.ApplyOutcomeFailed, ErrorCode: "conflict"})
	paths := snapshotFilePaths(snap)
	if len(paths) > 0 && (readErr != nil || sameHeldPaths(back, paths)) {
		// A partly successful write may still have installed file paths.
		if readErr == nil {
			c.reconcileFiles(ctx, back)
		}
		old := c.held
		c.held, c.heldPaths = ticket.LeaseID, paths
		c.release(old)
	} else {
		c.release(ticket.LeaseID)
	}
}

func (c *Clipboard) observeAfterUnverifiedWrite(ctx context.Context, back clip.Snapshot, readErr error, written string, writeErr error) {
	if written != "" {
		c.uncertainWrite = &unconfirmedWrite{}
		if writeErr == nil {
			c.uncertainWrite.completedCopyID = written
		}
	}
	if readErr == nil {
		c.observeSnapshotLocked(ctx, back)
	} else if c.uncertainWrite == nil {
		c.epoch = ""
	}
}

// UseHistory puts a stored record on the clipboard. Like received content it
// is applied under the observation protocol, so the write is not taken for a
// new copy; unlike it, nothing is synced and no record is added.
type restoreRecord struct {
	history engineapi.HistoryID
	at      time.Time
	result  engineapi.RestoreSyncResult
	err     error
}

// UseHistory applies an Action result locally. It never triggers restore sync.
func (c *Clipboard) UseHistory(ctx context.Context, id engineapi.HistoryID) error {
	_, err := c.useHistory(ctx, engineapi.ApplyHistoryRequest{HistoryID: id}, "")
	return err
}

// CopyHistoryImage requests a local image without granting restore sync.
func (c *Clipboard) CopyHistoryImage(ctx context.Context, id engineapi.HistoryID) error {
	_, err := c.useHistory(ctx, engineapi.ApplyHistoryRequest{HistoryID: id, AsImage: true}, "")
	return err
}

func (c *Clipboard) RestoreHistory(ctx context.Context, id engineapi.HistoryID, request string) (engineapi.RestoreSyncResult, error) {
	return c.useHistory(ctx, engineapi.ApplyHistoryRequest{HistoryID: id, UserRestore: true}, request)
}

func (c *Clipboard) useHistory(ctx context.Context, req engineapi.ApplyHistoryRequest, request string) (engineapi.RestoreSyncResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !req.UserRestore {
		return c.applyHistory(ctx, req)
	}
	id := req.HistoryID
	var out engineapi.RestoreSyncResult
	if request == "" || len(request) > 128 {
		return out, &engine.Error{Code: engineapi.CodeInvalidArgument, Message: "restore request_id is required (at most 128 bytes)"}
	}
	if c.restores == nil {
		c.restores = map[string]*restoreRecord{}
	}
	now := time.Now()
	for key, r := range c.restores {
		if now.Sub(r.at) >= 30*time.Minute {
			delete(c.restores, key)
		}
	}
	if old := c.restores[request]; old != nil {
		if old.history != id {
			return out, &engine.Error{Code: engineapi.CodeConflict, Message: "restore request_id already names another item"}
		}
		return old.result, old.err
	}
	if len(c.restores) >= 1024 {
		return out, &engine.Error{Code: engineapi.CodeResourceExhausted, Message: "restore request cache is full"}
	}
	out, err := c.applyHistory(ctx, req)
	c.restores[request] = &restoreRecord{history: id, at: time.Now(), result: out, err: err}
	return out, err
}

func (c *Clipboard) applyHistory(ctx context.Context, req engineapi.ApplyHistoryRequest) (engineapi.RestoreSyncResult, error) {
	var out engineapi.RestoreSyncResult
	c.tickLocked(ctx)
	if c.epoch == "" || c.uncertainWrite != nil {
		return out, &engine.Error{Code: engineapi.CodeUnavailable, Message: "the clipboard is not available"}
	}
	req.ExpectedEpoch, req.ExpectedSequence = c.epoch, c.seq
	tk, err := c.e.BeginApplyHistory(ctx, req)
	if err != nil {
		if c.lost(err) {
			c.epoch = ""
		}
		return out, err
	}
	if req.AsImage && !tk.DerivePNG {
		_ = c.e.ReportApplyResult(ctx, engineapi.ApplyResult{Token: tk.Token, Outcome: engineapi.ApplyOutcomeFailed, ErrorCode: "unsupported"})
		c.release(tk.LeaseID)
		return out, &engine.Error{Code: engineapi.CodeUnsupported, Message: "image copy was not authorized"}
	}
	// Only a restore needs the original beyond the local write.
	var held engineapi.ContentHandle
	if req.UserRestore {
		held, err = c.e.RetainContent(ctx, tk.ContentID)
		if err != nil {
			_ = c.e.ReportApplyResult(ctx, engineapi.ApplyResult{Token: tk.Token, Outcome: engineapi.ApplyOutcomeFailed})
			c.release(tk.LeaseID)
			return out, err
		}
		defer c.release(held.LeaseID)
	}
	if _, ok := c.writeTicket(ctx, tk, "history", nil); !ok {
		return out, &engine.Error{Code: engineapi.CodeUnavailable, Message: "could not write the clipboard"}
	}
	out.LocalApplied, out.SyncDisposition = true, engineapi.SyncNotRequested
	if req.UserRestore {
		result, serr := c.e.SyncRestoredHistory(ctx, tk.Token, held.LeaseID)
		if serr != nil {
			out.SyncDisposition = engineapi.SyncFailed
			out.SyncError = &engineapi.SyncError{Code: engineapi.CodeUnavailable, Message: "local restore succeeded; sync could not start"}
			return out, nil
		}
		out = result
	}
	return out, nil
}

// snapshotOf reads the ticket's content into a snapshot for the clipboard.
// Files win over the text some file managers put next to them.
func (c *Clipboard) snapshotOf(ctx context.Context, tk engineapi.ApplyTicket) (s clip.Snapshot, hasFiles bool, err error) {
	h, err := c.e.RetainContent(ctx, tk.ContentID)
	if err != nil {
		return s, false, err
	}
	defer c.release(h.LeaseID)
	if tk.DerivePNG {
		s, err = DerivePNGSnapshot(ctx, c.e, h)
		return s, false, err
	}
	for _, p := range h.Content.Parts {
		if p.MIME == directory.MIME {
			s.Files, err = c.directoryFiles(ctx, tk.LeaseID)
			return s, err == nil, err
		}
	}
	for _, p := range h.Content.Parts {
		if p.Kind != engineapi.PartFile {
			continue
		}
		var path string
		var err error
		if p.Referenced {
			var ref string
			ref, err = c.e.FileReference(ctx, tk.LeaseID, p.ID)
			if err == nil {
				path, err = desktopFilePath(ref)
			}
		} else {
			path, err = c.e.LocalFilePath(ctx, tk.LeaseID, p.ID)
		}
		if err != nil {
			return s, false, err
		}
		s.Files = append(s.Files, clip.File{Name: p.Name, Path: path, Size: p.Size})
	}
	if len(s.Files) > 0 {
		return s, true, nil
	}
	for _, p := range h.Content.Parts {
		if clip.IsOriginalImage(p.MIME) {
			if !supportsOriginalImages(c.board) {
				continue
			}
			part, err := readOriginalImage(ctx, c.e, h.LeaseID, p)
			if err != nil {
				s.ReleaseOriginalImages()
				return clip.Snapshot{}, false, err
			}
			s.Parts = append(s.Parts, part)
			continue
		}
		data, err := readPart(ctx, c.e, h.LeaseID, p)
		if err != nil {
			s.ReleaseOriginalImages()
			return clip.Snapshot{}, false, err
		}
		s.Parts = append(s.Parts, clip.Part{Format: p.MIME, Data: data})
	}
	if s.Empty() {
		return s, false, &engine.Error{Code: engineapi.CodeUnsupported, Message: "nothing to write to the clipboard"}
	}
	return s, false, nil
}

func (c *Clipboard) directoryFiles(ctx context.Context, lease engineapi.LeaseID) (files []clip.File, err error) {
	provider, ok := c.e.(interface {
		DirectoryPaths(context.Context, engineapi.LeaseID) ([]string, error)
	})
	if !ok {
		return nil, &engine.Error{Code: engineapi.CodeUnsupported, Message: "directory apply unavailable"}
	}
	var paths []string
	if host, ok := c.e.(interface {
		DirectoryReferences(context.Context, engineapi.LeaseID) ([]string, error)
	}); ok {
		refs, err := host.DirectoryReferences(ctx, lease)
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			path, err := desktopFilePath(ref)
			if err != nil {
				return nil, err
			}
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		paths, err = provider.DirectoryPaths(ctx, lease)
	}
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		files = append(files, clip.File{Name: filepath.Base(path), Path: path})
	}
	return files, nil
}

// Send puts s on the clipboard on behalf of the user (CLI, GUI) and sends it
// to the connected devices, once, even if the clipboard already held it. The
// write is read back and becomes the baseline before the send, so the poll
// does not report it a second time.
func (c *Clipboard) Send(ctx context.Context, s clip.Snapshot) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	back, lease, err := c.writeSnapshot(ctx, s, nil)
	defer back.ReleaseOriginalImages()
	if err != nil {
		return err
	}
	defer c.release(lease)
	// Import the new snapshot before releasing the old clipboard lease: both
	// snapshots may refer to the same managed file. Rebase hides this write
	// from polling, so polling cannot release the replaced lease for us.
	c.reconcileFiles(ctx, back)
	if c.blockedCopyID != "" || back.ObservationHash() != c.seen {
		c.release(c.held)
		c.held = ""
	}
	if err := c.rebase(ctx, back, lease, true); err != nil {
		return err
	}
	if lease == "" {
		return nil // nothing the engine can carry: the clipboard is set, nothing to send
	}
	op, err := c.e.SubmitClipboard(ctx, api.AdapterSubmit{
		RequestID: engineapi.RequestID("send-" + randID()), LeaseID: lease, Origin: engineapi.OriginExplicit,
	})
	if err != nil {
		if ee, ok := errors.AsType[*engine.Error](err); ok && (ee.Code == engineapi.CodeNoTargets || ee.Code == engineapi.CodeSyncDisabled) {
			return nil // The local copy succeeded without a transfer.
		}
		return err
	}
	if op != "" {
		c.emit(api.Event{Kind: "sent", Info: describe(back)})
	}
	return nil
}

// writeSnapshot writes once and imports the verified baseline. The caller
// may retain file content immediately after the platform accepts the write.
// c.mu is held.
func (c *Clipboard) writeSnapshot(ctx context.Context, s clip.Snapshot, retainFiles func()) (clip.Snapshot, engineapi.LeaseID, error) {
	written, writeErr := writeBoard(c.board, s, "")
	if retainFiles != nil && (writeErr == nil || written != "") {
		retainFiles()
	}
	if writeErr != nil && written == "" {
		return clip.Snapshot{}, "", writeErr
	}
	back, marker, err := c.readCopy()
	if err != nil {
		back.ReleaseOriginalImages()
		c.observeAfterUnverifiedWrite(ctx, back, err, written, writeErr)
		return clip.Snapshot{}, "", &engine.Error{Code: engineapi.CodeUnavailable, Message: "clipboard read-back failed"}
	}
	if writeErr != nil || marker != "" || !matchesWrittenSnapshot(s, back, written) {
		if marker != "" {
			c.observeCaptureBlock(ctx, back.CopyID, marker)
		} else {
			c.observeAfterUnverifiedWrite(ctx, back, nil, written, writeErr)
		}
		back.ReleaseOriginalImages()
		return clip.Snapshot{}, "", &engine.Error{Code: engineapi.CodeConflict, Message: "clipboard changed during copy"}
	}
	c.uncertainWrite = nil
	lease, err := c.importSnap(ctx, back)
	if err != nil && written != "" {
		c.epoch = ""
	}
	return back, lease, err
}

func (c *Clipboard) reconcileFiles(ctx context.Context, snap clip.Snapshot) {
	c.diag.start("reconcile")
	if err := c.e.ReconcileClipboardFiles(ctx, snapshotFilePaths(snap)); err != nil {
		c.diag.result("reconcile", "failed", err)
	}
}

func snapshotFilePaths(snap clip.Snapshot) []string {
	paths := make([]string, 0, len(snap.Files))
	for _, file := range snap.Files {
		paths = append(paths, file.Path)
	}
	return paths
}

func (c *Clipboard) Initialize(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.initialized {
		return
	}
	c.initialized = true
	c.tried = map[engineapi.ReceiptID]bool{}
	c.diag.start("received")
	rs, err := c.e.ListReceived(ctx)
	if err != nil {
		c.diag.result("received", "failed", err)
		c.initialized = false
		return
	}
	for _, r := range rs {
		c.tried[r.ReceiptID] = true
	}
	c.tickLocked(ctx)
}
func (c *Clipboard) retryInitialize(ctx context.Context) {
	c.mu.Lock()
	initialized := c.initialized
	c.mu.Unlock()
	if !initialized {
		c.Initialize(ctx)
		return
	}
	c.tick(ctx)
}

func (c *Clipboard) Ready() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.epoch != "" }

func matchesWrittenSnapshot(want, back clip.Snapshot, copyID string) bool {
	return (copyID == "" || back.CopyID == copyID) && sameWrittenSnapshot(want, back)
}

func applyReadbackFailure(want, back clip.Snapshot, copyID, marker string, writeErr, readErr error) string {
	switch {
	case writeErr != nil:
		return "partial_write"
	case readErr != nil:
		return "readback_failed"
	case marker != "":
		return "readback_blocked"
	case copyID != "" && back.CopyID != copyID:
		return "readback_generation_changed"
	case sameWrittenSnapshot(want, back):
		return ""
	case len(want.Files) > 0 && len(want.Files) != len(back.Files):
		return "readback_file_count_mismatch"
	case len(want.Files) > 0:
		return "readback_file_path_mismatch"
	default:
		return "readback_content_mismatch"
	}
}

func sameWrittenSnapshot(want, back clip.Snapshot) bool {
	if len(want.Files) > 0 {
		if len(want.Files) != len(back.Files) {
			return false
		}
		for i, f := range want.Files {
			if f.Path != back.Files[i].Path {
				return false
			}
		}
		return true
	}
	for _, p := range want.Parts {
		found := false
		for _, q := range back.Parts {
			if p.Format == q.Format && sameRepresentation(p, q) {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func sameRepresentation(want, back clip.Part) bool {
	if want.Path == "" && back.Path == "" {
		return bytes.Equal(want.Data, back.Data)
	}
	size := func(p clip.Part) int64 {
		if p.Path != "" {
			return p.Size
		}
		return int64(len(p.Data))
	}
	return size(want) == size(back) && clip.ImageDigest(want.Data, want.SHA256) == clip.ImageDigest(back.Data, back.SHA256)
}

func (c *Clipboard) IgnoreReceipts(ids []engineapi.ReceiptID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range ids {
		c.tried[id] = true
	}
}

func sameHeldPaths(s clip.Snapshot, paths []string) bool {
	if len(paths) == 0 || len(s.Files) == 0 {
		return false
	}
	protected := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		if p != "" {
			protected[filepath.Clean(p)] = struct{}{}
		}
	}
	for _, f := range s.Files {
		if f.Path == "" {
			continue
		}
		if _, ok := protected[filepath.Clean(f.Path)]; ok {
			return true
		}
	}
	return false
}
