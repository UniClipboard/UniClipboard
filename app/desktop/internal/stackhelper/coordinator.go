// Package stackhelper coordinates the Floating Stack collection and sequential
// paste session inside the resident Desktop Helper process.
package stackhelper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// DefaultCapacity is the maximum number of queued history references held in a
// Floating Stack session before auto-enqueue pauses.
const DefaultCapacity = 50

// Mode identifies how a Floating Stack session was entered and what happens
// after pasting the final card.
type Mode string

const (
	// ModeEmptyCollect enters with 0 items (or empty multi-select) and returns
	// to empty listening after pasting the final card until explicitly exited.
	ModeEmptyCollect Mode = "empty_collect"
	// ModeMultiSelect enters with pre-selected items from Quick Panel and
	// exits automatically after pasting the final card.
	ModeMultiSelect Mode = "multi_select"
)

// EventKind describes the most recent state transition for UI micro-interactions.
type EventKind string

const (
	EventNone             EventKind = ""
	EventStarted          EventKind = "started"
	EventEnqueued         EventKind = "enqueued"
	EventDuplicateIgnored EventKind = "duplicate_ignored"
	EventFull             EventKind = "full"
	EventNavigated        EventKind = "navigated"
	EventPasted           EventKind = "pasted"
	EventSkipped          EventKind = "skipped"
	EventCompleted        EventKind = "completed"
	EventExited           EventKind = "exited"
	EventPasteFailed      EventKind = "paste_failed"
)

// Entry is a lightweight history reference in the Floating Stack queue.
type Entry struct {
	HistoryID   string `json:"history_id"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	TotalBytes  int64  `json:"total_bytes,omitempty"`
	Fingerprint string `json:"-"`
}

// StartRequest starts a Floating Stack session via Helper IPC or local call.
type StartRequest struct {
	Mode       Mode     `json:"mode,omitempty"`
	HistoryIDs []string `json:"history_ids,omitempty"`
}

// Snapshot is the immutable projection of the current Floating Stack session.
type Snapshot struct {
	Active          bool    `json:"active"`
	Mode            Mode    `json:"mode,omitempty"`
	DisplayModePref string  `json:"display_mode_pref,omitempty"`
	Items           []Entry `json:"items,omitempty"`
	Index           int     `json:"index"`
	Capacity        int     `json:"capacity"`
	Full            bool    `json:"full"`
	ShortcutsActive bool    `json:"shortcuts_active"`
	// Only advertise accelerators after the session registrar accepts them.
	PasteKey             string    `json:"paste_key,omitempty"`
	ExitKey              string    `json:"exit_key,omitempty"`
	ShortcutsPending     bool      `json:"-"`
	PasteInterceptActive bool      `json:"paste_intercept_active"`
	LastEvent            EventKind `json:"last_event,omitempty"`
	Error                string    `json:"error,omitempty"`
}

// SessionShortcuts holds the normalized accelerator strings for an active session.
// SessionShortcuts defines the temporary global shortcuts registered only while
// a Floating Stack session is active. Each action may bind multiple chords.
type SessionShortcuts struct {
	Prev  []string
	Next  []string
	Paste []string
	Exit  []string
}

// DefaultSessionShortcuts returns the platform default session shortcuts.
// Wayland returns empty bindings so the first version uses the clickable bottom
// control bar fallback without repeated portal prompts.
func DefaultSessionShortcuts() SessionShortcuts {
	return defaultSessionShortcutsFor(runtime.GOOS, isWaylandSession())
}

// SessionShortcutsFromOverrides resolves the user's configured Floating Stack
// shortcuts from Desktop.Shortcuts into platform accelerators.
func SessionShortcutsFromOverrides(overrides map[string][]string) SessionShortcuts {
	if runtime.GOOS == "linux" && isWaylandSession() {
		return SessionShortcuts{}
	}
	resolve := func(actionID string) []string {
		for _, act := range desktopkeys.ActionsForPlatform() {
			if act.ID != actionID {
				continue
			}
			raw := desktopkeys.Bindings(overrides, act)
			out := make([]string, 0, len(raw))
			for _, b := range raw {
				norm, err := desktopkeys.Normalize(b)
				if err != nil || strings.Contains(norm, " ") {
					continue
				}
				acc := desktopkeys.Accelerator(desktopkeys.Physical(norm))
				if acc != "" && !slices.Contains(out, acc) {
					out = append(out, acc)
				}
			}
			return out
		}
		return nil
	}
	return SessionShortcuts{
		Prev:  resolve(desktopkeys.StackPrev),
		Next:  resolve(desktopkeys.StackNext),
		Paste: resolve(desktopkeys.StackPaste),
		Exit:  resolve(desktopkeys.StackExit),
	}
}

func defaultSessionShortcutsFor(goos string, wayland bool) SessionShortcuts {
	if goos == "linux" && wayland {
		return SessionShortcuts{}
	}
	paste := desktopkeys.Accelerator("ctrl+alt+shift+v")
	if goos == "darwin" {
		paste = desktopkeys.Accelerator("super+ctrl+shift+v")
	}
	return SessionShortcuts{
		Prev:  []string{desktopkeys.Accelerator("shift+arrowleft"), desktopkeys.Accelerator("shift+arrowup")},
		Next:  []string{desktopkeys.Accelerator("shift+arrowright"), desktopkeys.Accelerator("shift+arrowdown")},
		Paste: []string{paste},
		Exit:  []string{desktopkeys.Accelerator("escape")},
	}
}

func isWaylandSession() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	return strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") || os.Getenv("WAYLAND_DISPLAY") != ""
}

// HistoryReader fetches persisted history metadata and previews from unicd.
type HistoryReader interface {
	GetHistory(ctx context.Context, id string) (api.HistoryItem, error)
	HistoryPreview(ctx context.Context, item api.HistoryItem) (string, error)
}

// ClipboardApplier writes one history entry to the local system clipboard
// without triggering cross-device sync.
type ClipboardApplier interface {
	ApplyLocalOnly(ctx context.Context, client *api.Client, historyID string, plain bool) (string, error)
	Matches(marker string) bool
}

// ShortcutRegistrar manages OS global shortcut registration on the UI main thread.
type ShortcutRegistrar interface {
	Register(accelerator string, fn func()) error
	Unregister(accelerator string)
}

// Options configures a Floating Stack Coordinator.
type Options struct {
	Client           *api.Client
	History          HistoryReader
	Clipboard        ClipboardApplier
	Platform         quickpanel.Platform
	Registrar        ShortcutRegistrar
	PasteInterceptor func(onPaste func()) (func(), error)
	Config           func() config.DesktopStack
	ShortcutsFn      func() SessionShortcuts
	RunOnMain        func(func())
	Shortcuts        *SessionShortcuts
	Capacity         int
	SelfWriteTTL     time.Duration
	PasteThrottle    time.Duration
	OnStateChange    func(Snapshot)
}

// Coordinator owns the Floating Stack session state, FIFO event ingestion,
// local sequential paste dispatch, and dynamic session shortcut lifecycle.
type Coordinator struct {
	client           *api.Client
	history          HistoryReader
	clipboard        ClipboardApplier
	platform         quickpanel.Platform
	registrar        ShortcutRegistrar
	pasteInterceptor func(onPaste func()) (func(), error)
	configFn         func() config.DesktopStack
	shortcutsFn      func() SessionShortcuts
	runOnMain        func(func())
	capacity         int
	selfWriteTTL     time.Duration
	pasteThrottle    time.Duration
	onStateChange    func(Snapshot)

	enqueueCh chan string

	mu                      sync.Mutex
	active                  bool
	mode                    Mode
	items                   []Entry
	index                   int
	lastEvent               EventKind
	lastError               string
	pasting                 string
	lastPasteAt             time.Time
	stopped                 bool
	shortcutsPending        bool
	shortcutsActive         bool
	pasteKey, exitKey       string
	pasteInterceptActive    bool
	selfAppliedIDs          map[string]time.Time
	selfAppliedFingerprints map[string]time.Time
	// History events also report metadata updates; one record enters a session once.
	seenHistoryIDs map[string]struct{}

	shortcutQueued      atomic.Bool
	registeredKeys      []sessionKey // UI main thread only
	unregisterIntercept func()       // UI main thread only
}

// New constructs a Floating Stack Coordinator.
func New(opts Options) *Coordinator {
	history := opts.History
	if history == nil && opts.Client != nil {
		history = opts.Client
	}
	registrar := opts.Registrar
	pasteInterceptor := opts.PasteInterceptor
	if pasteInterceptor == nil {
		pasteInterceptor = quickpanel.RegisterPasteIntercept
	}
	configFn := opts.Config
	if configFn == nil {
		configFn = func() config.DesktopStack { return config.DesktopStack{} }
	}
	runOnMain := opts.RunOnMain
	if runOnMain == nil {
		runOnMain = func(fn func()) { fn() }
	}
	shortcutsFn := opts.ShortcutsFn
	if shortcutsFn == nil {
		shortcuts := DefaultSessionShortcuts()
		if opts.Shortcuts != nil {
			shortcuts = *opts.Shortcuts
		}
		shortcutsFn = func() SessionShortcuts { return shortcuts }
	}
	capacity := opts.Capacity
	if capacity <= 0 {
		capacity = DefaultCapacity
	}
	ttl := opts.SelfWriteTTL
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	throttle := opts.PasteThrottle
	if throttle <= 0 {
		throttle = 150 * time.Millisecond
	}
	return &Coordinator{
		client:                  opts.Client,
		history:                 history,
		clipboard:               opts.Clipboard,
		platform:                opts.Platform,
		registrar:               registrar,
		pasteInterceptor:        pasteInterceptor,
		configFn:                configFn,
		shortcutsFn:             shortcutsFn,
		runOnMain:               runOnMain,
		capacity:                capacity,
		selfWriteTTL:            ttl,
		pasteThrottle:           throttle,
		onStateChange:           opts.OnStateChange,
		enqueueCh:               make(chan string, 64),
		selfAppliedIDs:          map[string]time.Time{},
		selfAppliedFingerprints: map[string]time.Time{},
	}
}

// SetRegistrar replaces the shortcut registrar used for dynamic session
// bindings (for example to disable portal shortcut churn on Wayland so
// Floating Stack falls back to its clickable control bar).
func (c *Coordinator) SetRegistrar(registrar ShortcutRegistrar) {
	c.mu.Lock()
	c.registrar = registrar
	c.mu.Unlock()
}

func (c *Coordinator) currentRegistrar() ShortcutRegistrar {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.registrar
}

// SetRuntime attaches the native platform and clipboard applier once the
// Helper UI runtime is ready.
func (c *Coordinator) SetRuntime(platform quickpanel.Platform, clipboard ClipboardApplier) {
	c.mu.Lock()
	c.platform = platform
	c.clipboard = clipboard
	c.mu.Unlock()
}

// Run processes queued history commit events in strict FIFO order until ctx ends.
func (c *Coordinator) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-c.enqueueCh:
			c.handleHistoryEvent(ctx, id)
		}
	}
}

// Observe receives events from unicd's /v1/events stream.
func (c *Coordinator) Observe(ev api.Event) {
	if ev.Kind != "history" || ev.Info == "" {
		return
	}
	c.mu.Lock()
	active := c.active && !c.stopped
	c.mu.Unlock()
	if !active {
		return
	}
	select {
	case c.enqueueCh <- ev.Info:
	default:
	}
}

// Status returns a snapshot of the current Floating Stack session.
func (c *Coordinator) Status() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

// Active reports whether a Floating Stack session is currently running.
func (c *Coordinator) Active() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active
}

// ToggleEmpty starts an empty-stack collection session if inactive, or exits
// the current Floating Stack session if already active.
func (c *Coordinator) ToggleEmpty(ctx context.Context) Snapshot {
	if c.Active() {
		return c.Exit()
	}
	return c.Start(ctx, StartRequest{Mode: ModeEmptyCollect})
}

// Start activates a Floating Stack session in empty-collect or multi-select mode.
func (c *Coordinator) Start(ctx context.Context, req StartRequest) Snapshot {
	mode := req.Mode
	if len(req.HistoryIDs) == 0 {
		mode = ModeEmptyCollect
	} else if mode == "" {
		mode = ModeMultiSelect
	}

	entries := make([]Entry, 0, min(len(req.HistoryIDs), c.capacity))
	for _, id := range req.HistoryIDs {
		if len(entries) >= c.capacity {
			break
		}
		if id == "" {
			continue
		}
		entry, ok := c.loadEntry(ctx, id)
		if ok {
			entries = append(entries, entry)
		}
	}

	c.mu.Lock()
	if c.stopped {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return snap
	}
	c.shortcutsPending = true
	c.active = true
	c.mode = mode
	c.items = entries
	c.seenHistoryIDs = make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		c.seenHistoryIDs[entry.HistoryID] = struct{}{}
	}
	c.index = 0
	c.lastError = ""
	c.lastEvent = EventStarted
	c.mu.Unlock()

	c.queueShortcuts()
	snap := c.Status()
	c.notify(snap)
	return snap
}

// Exit terminates the active Floating Stack session and releases temporary shortcuts.
func (c *Coordinator) Exit() Snapshot {
	c.mu.Lock()
	wasActive := c.active
	c.active = false
	c.mode = ""
	c.items = nil
	c.seenHistoryIDs = nil
	c.index = 0
	c.lastError = ""
	if wasActive {
		c.lastEvent = EventExited
	}
	snap := c.snapshotLocked()
	c.mu.Unlock()

	c.queueShortcuts()
	if wasActive {
		c.notify(snap)
	}
	return snap
}

// Prev cycles the top card pointer to the previous item without changing focus
// or modifying the system clipboard.
func (c *Coordinator) Prev() Snapshot {
	return c.step(-1)
}

// Next cycles the top card pointer to the next item without changing focus or
// modifying the system clipboard.
func (c *Coordinator) Next() Snapshot {
	return c.step(1)
}

func (c *Coordinator) step(delta int) Snapshot {
	c.mu.Lock()
	if !c.active || len(c.items) == 0 {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return snap
	}
	n := len(c.items)
	c.index = (c.index + delta%n + n) % n
	c.lastError = ""
	c.lastEvent = EventNavigated
	snap := c.snapshotLocked()
	c.mu.Unlock()

	c.notify(snap)
	return snap
}

// Skip removes the current top card without writing to the clipboard or pasting.
func (c *Coordinator) Skip() Snapshot {
	c.mu.Lock()
	if !c.active || len(c.items) == 0 {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return snap
	}
	exited := c.removeIndexLocked(c.index, EventSkipped)
	remaining := len(c.items)
	snap := c.snapshotLocked()
	c.mu.Unlock()

	if exited || remaining <= 1 {
		c.queueShortcuts()
	}
	c.notify(snap)
	return snap
}

// PasteCurrent applies the current top card to the local clipboard (without
// triggering cross-device sync) and dispatches a paste chord to the active app.
func (c *Coordinator) PasteCurrent(ctx context.Context) error {
	return c.pasteCurrent(ctx, false)
}

func (c *Coordinator) onInterceptedPaste() {
	c.mu.Lock()
	if !c.active || len(c.items) == 0 || c.pasting != "" || c.stopped || time.Since(c.lastPasteAt) < c.pasteThrottle {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	go func() { _ = c.pasteCurrent(context.Background(), true) }()
}

func (c *Coordinator) pasteCurrent(ctx context.Context, direct bool) error {
	c.mu.Lock()
	if !c.active || len(c.items) == 0 || c.pasting != "" || c.stopped {
		c.mu.Unlock()
		return nil
	}
	entry := c.items[c.index]
	c.pasting = entry.HistoryID
	c.lastError = ""
	c.markSelfAppliedLocked(entry)
	c.mu.Unlock()

	err := c.dispatchPaste(ctx, entry, direct)

	c.mu.Lock()
	c.pasting = ""
	var exited bool
	var remaining int
	if err != nil {
		c.lastError = err.Error()
		c.lastEvent = EventPasteFailed
	} else if c.active {
		c.lastPasteAt = time.Now()
		idx := c.index
		if idx < 0 || idx >= len(c.items) || c.items[idx].HistoryID != entry.HistoryID {
			idx = slices.IndexFunc(c.items, func(e Entry) bool { return e.HistoryID == entry.HistoryID })
		}
		if idx >= 0 {
			exited = c.removeIndexLocked(idx, EventPasted)
		}
		remaining = len(c.items)
	}
	snap := c.snapshotLocked()
	c.mu.Unlock()

	if exited || (err == nil && remaining <= 1) {
		c.queueShortcuts()
	}
	c.notify(snap)
	return err
}

// RefreshConfig reconciles paste-key interception and notifies the active
// overlay immediately when Desktop.Stack settings change.
func (c *Coordinator) RefreshConfig() {
	c.queueShortcuts()
	if snap := c.Status(); snap.Active {
		c.notify(snap)
	}
}

// Stop releases all dynamic session shortcuts on the UI main thread during shutdown.
func (c *Coordinator) Stop() {
	c.mu.Lock()
	c.stopped = true
	c.active = false
	c.items = nil
	c.seenHistoryIDs = nil
	c.index = 0
	c.mu.Unlock()
	c.applyShortcuts()
}

// Applying limits the Linux window fallback to the in-flight Stack paste.
// Do not return a queue snapshot or its previews to authorize a write.
func (c *Coordinator) Applying(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return id != "" && c.active && !c.stopped && c.pasting == id &&
		c.index >= 0 && c.index < len(c.items) && c.items[c.index].HistoryID == id
}

func (c *Coordinator) dispatchPaste(ctx context.Context, entry Entry, direct bool) error {
	c.mu.Lock()
	clipboard := c.clipboard
	platform := c.platform
	c.mu.Unlock()
	if clipboard == nil {
		return errors.New("floating stack: clipboard unavailable")
	}
	if platform == nil {
		return errors.New("floating stack: platform unavailable")
	}

	target, err := c.captureTarget(ctx, platform)
	if err != nil {
		return err
	}
	if err := platform.Check(target); err != nil {
		return err
	}
	if preparer, ok := platform.(quickpanel.PastePreparer); ok {
		if err := preparer.PreparePaste(ctx); err != nil {
			return err
		}
	}

	applyCtx, cancelApply := context.WithTimeout(ctx, 5*time.Second)
	marker, err := clipboard.ApplyLocalOnly(applyCtx, c.client, entry.HistoryID, false)
	cancelApply()
	if err != nil {
		return err
	}

	if direct {
		if dp, ok := platform.(quickpanel.DirectPaster); ok {
			if !clipboard.Matches(marker) {
				return quickpanel.ErrClipboard
			}
			return c.pasteDirectToTarget(ctx, dp, target)
		}
	}
	if err := c.waitReady(ctx, platform, target); err != nil {
		return err
	}
	if !clipboard.Matches(marker) {
		return quickpanel.ErrClipboard
	}
	return c.pasteToTarget(ctx, platform, target)
}

func (c *Coordinator) pasteDirectToTarget(ctx context.Context, dp quickpanel.DirectPaster, target quickpanel.Target) error {
	ch := make(chan error, 1)
	c.runOnMain(func() {
		ch <- dp.PasteDirect(target)
	})
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Coordinator) captureTarget(ctx context.Context, platform quickpanel.Platform) (quickpanel.Target, error) {
	type res struct {
		target quickpanel.Target
		err    error
	}
	ch := make(chan res, 1)
	c.runOnMain(func() {
		t, err := platform.Capture()
		ch <- res{target: t, err: err}
	})
	select {
	case r := <-ch:
		return r.target, r.err
	case <-ctx.Done():
		return quickpanel.Target{}, ctx.Err()
	}
}

func (c *Coordinator) pasteToTarget(ctx context.Context, platform quickpanel.Platform, target quickpanel.Target) error {
	ch := make(chan error, 1)
	c.runOnMain(func() {
		ch <- platform.Paste(target)
	})
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Coordinator) waitReady(ctx context.Context, platform quickpanel.Platform, target quickpanel.Target) error {
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		ready, err := platform.Ready(target)
		if err != nil {
			return err
		}
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return quickpanel.ErrFocus
		case <-ticker.C:
		}
	}
}

func (c *Coordinator) handleHistoryEvent(ctx context.Context, historyID string) {
	c.mu.Lock()
	if !c.active || c.stopped {
		c.mu.Unlock()
		return
	}
	now := time.Now()
	c.pruneSelfAppliedLocked(now)
	if exp, ok := c.selfAppliedIDs[historyID]; ok && now.Before(exp) {
		c.mu.Unlock()
		return
	}
	if _, seen := c.seenHistoryIDs[historyID]; seen {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()

	entry, ok := c.loadEntry(ctx, historyID)
	if !ok {
		return
	}

	c.mu.Lock()
	if !c.active || c.stopped {
		c.mu.Unlock()
		return
	}
	now = time.Now()
	c.pruneSelfAppliedLocked(now)
	if _, seen := c.seenHistoryIDs[entry.HistoryID]; seen {
		c.mu.Unlock()
		return
	}
	if exp, ok := c.selfAppliedIDs[entry.HistoryID]; ok && now.Before(exp) {
		c.mu.Unlock()
		return
	}
	if entry.Fingerprint != "" {
		if exp, ok := c.selfAppliedFingerprints[entry.Fingerprint]; ok && now.Before(exp) {
			c.mu.Unlock()
			return
		}
	}
	if len(c.items) > 0 {
		tail := c.items[len(c.items)-1]
		if tail.HistoryID == entry.HistoryID || (entry.Fingerprint != "" && tail.Fingerprint == entry.Fingerprint) {
			c.lastEvent = EventDuplicateIgnored
			snap := c.snapshotLocked()
			c.mu.Unlock()
			c.notify(snap)
			return
		}
	}
	if len(c.items) >= c.capacity {
		c.lastEvent = EventFull
		snap := c.snapshotLocked()
		c.mu.Unlock()
		c.notify(snap)
		return
	}
	wasEmpty := len(c.items) == 0
	c.items = append(c.items, entry)
	c.seenHistoryIDs[entry.HistoryID] = struct{}{}
	// Preserve top pointer when non-empty; point to 0 when transitioning from empty.
	if wasEmpty {
		c.index = 0
	}
	itemCount := len(c.items)
	c.lastEvent = EventEnqueued
	snap := c.snapshotLocked()
	c.mu.Unlock()

	if itemCount <= 2 {
		c.queueShortcuts()
	}
	c.notify(snap)
}

func (c *Coordinator) loadEntry(ctx context.Context, historyID string) (Entry, bool) {
	if c.history == nil {
		return Entry{HistoryID: historyID, Title: historyID, Fingerprint: "id:" + historyID}, true
	}
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	item, err := c.history.GetHistory(readCtx, historyID)
	if err != nil {
		return Entry{}, false
	}
	preview, _ := c.history.HistoryPreview(readCtx, item)
	title := strings.TrimSpace(preview)
	if title == "" {
		title = item.Kind
	}
	return Entry{
		HistoryID:   item.ID,
		Kind:        item.Kind,
		Title:       title,
		TotalBytes:  item.TotalBytes,
		Fingerprint: entryFingerprint(item, preview),
	}, true
}

func entryFingerprint(item api.HistoryItem, preview string) string {
	if preview != "" {
		return fmt.Sprintf("%s:%d:%s", item.Kind, item.TotalBytes, preview)
	}
	return "id:" + item.ID
}

func (c *Coordinator) markSelfAppliedLocked(entry Entry) {
	exp := time.Now().Add(c.selfWriteTTL)
	c.selfAppliedIDs[entry.HistoryID] = exp
	if entry.Fingerprint != "" {
		c.selfAppliedFingerprints[entry.Fingerprint] = exp
	}
}

func (c *Coordinator) pruneSelfAppliedLocked(now time.Time) {
	for id, exp := range c.selfAppliedIDs {
		if !now.Before(exp) {
			delete(c.selfAppliedIDs, id)
		}
	}
	for fp, exp := range c.selfAppliedFingerprints {
		if !now.Before(exp) {
			delete(c.selfAppliedFingerprints, fp)
		}
	}
}

func (c *Coordinator) removeIndexLocked(idx int, normalEvent EventKind) (exited bool) {
	c.items = slices.Delete(c.items, idx, idx+1)
	if len(c.items) == 0 {
		c.index = 0
		if c.mode == ModeMultiSelect {
			c.active = false
			c.mode = ""
			c.lastEvent = EventCompleted
			return true
		}
		// Empty-collect mode returns to empty listening stack after final paste.
		c.lastEvent = normalEvent
		return false
	}
	if c.index >= len(c.items) {
		c.index = 0
	}
	c.lastEvent = normalEvent
	return false
}

func (c *Coordinator) snapshotLocked() Snapshot {
	return Snapshot{
		Active:               c.active,
		Mode:                 c.mode,
		DisplayModePref:      c.configFn().DisplayModeOrDefault(),
		Items:                slices.Clone(c.items),
		Index:                c.index,
		Capacity:             c.capacity,
		Full:                 len(c.items) >= c.capacity,
		ShortcutsActive:      c.shortcutsActive,
		PasteKey:             c.pasteKey,
		ExitKey:              c.exitKey,
		ShortcutsPending:     c.active && c.shortcutsPending,
		PasteInterceptActive: c.pasteInterceptActive,
		LastEvent:            c.lastEvent,
		Error:                c.lastError,
	}
}

func (c *Coordinator) notify(snap Snapshot) {
	if c.onStateChange != nil {
		c.onStateChange(snap)
	}
}

func (c *Coordinator) queueShortcuts() {
	if !c.shortcutQueued.CompareAndSwap(false, true) {
		return
	}
	c.runOnMain(func() {
		c.shortcutQueued.Store(false)
		c.applyShortcuts()
	})
}

// A key reassigned to another action needs a new callback, even if the
// ordered list of accelerator strings did not change.
type sessionKey struct{ key, action string }

func (c *Coordinator) applyShortcuts() {
	c.mu.Lock()
	wantActive := c.active && !c.stopped
	itemCount := len(c.items)
	wantIntercept := wantActive && itemCount > 0 && c.configFn().InterceptPasteOrDefault()
	c.mu.Unlock()

	c.syncPasteIntercept(wantIntercept)

	if !wantActive {
		c.unregisterAllShortcuts()
		c.publishRegisteredKeys(nil)
		return
	}
	sc := c.shortcutsFn()
	if len(sc.Prev) == 0 && len(sc.Next) == 0 && len(sc.Paste) == 0 && len(sc.Exit) == 0 {
		// Platform (e.g. Wayland) has no session shortcut bindings; fall back to control bar.
		c.unregisterAllShortcuts()
		c.publishRegisteredKeys(nil)
		return
	}

	type binding struct {
		sessionKey
		fn func()
	}
	var desired []binding
	seen := make(map[string]bool, len(sc.Prev)+len(sc.Next)+len(sc.Paste)+len(sc.Exit))
	addGroup := func(action string, keys []string, fn func()) {
		for _, k := range keys {
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			desired = append(desired, binding{sessionKey{k, action}, fn})
		}
	}
	// Only grab Prev/Next navigation keys when at least 2 items are queued so
	// single-modifier chords like Shift+Arrows do not interfere while empty or on the last card.
	if itemCount >= 2 {
		addGroup(desktopkeys.StackPrev, sc.Prev, func() { c.Prev() })
		addGroup(desktopkeys.StackNext, sc.Next, func() { c.Next() })
	}
	addGroup(desktopkeys.StackPaste, sc.Paste, func() { go func() { _ = c.PasteCurrent(context.Background()) }() })
	addGroup(desktopkeys.StackExit, sc.Exit, func() { c.Exit() })

	desiredKeys := make([]sessionKey, len(desired))
	for i, b := range desired {
		desiredKeys[i] = b.sessionKey
	}
	if slices.Equal(c.registeredKeys, desiredKeys) {
		c.publishRegisteredKeys(desiredKeys)
		return
	}

	c.unregisterAllShortcuts()
	registrar := c.currentRegistrar()
	if registrar == nil {
		c.publishRegisteredKeys(nil)
		return
	}
	for i, b := range desired {
		if err := registrar.Register(b.key, b.fn); err != nil {
			c.unregisterKeys(desiredKeys[:i])
			c.publishRegisteredKeys(nil)
			return
		}
	}

	c.mu.Lock()
	stillActive := c.active && !c.stopped
	c.mu.Unlock()
	if !stillActive {
		c.unregisterKeys(desiredKeys)
		c.publishRegisteredKeys(nil)
		return
	}
	c.registeredKeys = desiredKeys
	c.publishRegisteredKeys(desiredKeys)
}

func (c *Coordinator) syncPasteIntercept(want bool) {
	if !want {
		if c.unregisterIntercept != nil {
			c.unregisterIntercept()
			c.unregisterIntercept = nil
		}
		c.setPasteInterceptActive(false)
		return
	}
	if c.unregisterIntercept != nil || c.pasteInterceptor == nil {
		return
	}
	unreg, err := c.pasteInterceptor(c.onInterceptedPaste)
	if err != nil || unreg == nil {
		c.setPasteInterceptActive(false)
		return
	}
	c.mu.Lock()
	stillWant := c.active && !c.stopped && len(c.items) > 0
	c.mu.Unlock()
	if !stillWant {
		unreg()
		c.setPasteInterceptActive(false)
		return
	}
	c.unregisterIntercept = unreg
	c.setPasteInterceptActive(true)
}

func (c *Coordinator) setPasteInterceptActive(active bool) {
	c.mu.Lock()
	changed := c.pasteInterceptActive != active
	c.pasteInterceptActive = active
	var snap Snapshot
	if changed {
		snap = c.snapshotLocked()
	}
	c.mu.Unlock()
	if changed {
		c.notify(snap)
	}
}

func (c *Coordinator) unregisterAllShortcuts() {
	if len(c.registeredKeys) == 0 {
		return
	}
	c.unregisterKeys(c.registeredKeys)
	c.registeredKeys = nil
}

func (c *Coordinator) unregisterKeys(keys []sessionKey) {
	registrar := c.currentRegistrar()
	for _, key := range keys {
		registrar.Unregister(key.key)
	}
}

func (c *Coordinator) publishRegisteredKeys(keys []sessionKey) {
	active := len(keys) > 0
	var paste, exit string
	if runtime.GOOS == "darwin" {
		for _, k := range keys {
			switch k.action {
			case desktopkeys.StackPaste:
				if paste == "" {
					paste = k.key
				}
			case desktopkeys.StackExit:
				if exit == "" {
					exit = k.key
				}
			}
		}
	}
	c.mu.Lock()
	// A failed first attempt must also publish the fallback bar.
	changed := c.shortcutsPending || c.shortcutsActive != active || c.pasteKey != paste || c.exitKey != exit
	c.pasteKey, c.exitKey = paste, exit
	c.shortcutsPending = false
	c.shortcutsActive = active
	var snap Snapshot
	if changed {
		snap = c.snapshotLocked()
	}
	c.mu.Unlock()
	if changed {
		c.notify(snap)
	}
}
