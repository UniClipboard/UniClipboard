// Package stack coordinates the Floating Stack collection and sequential
// paste session inside the resident Desktop Helper process.
package stack

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/stack"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// SessionShortcuts defines the temporary global shortcuts registered only while
// a Floating Stack session is active. Each action may bind multiple chords.
type SessionShortcuts struct {
	Prev  []string
	Next  []string
	Paste []string
	Exit  []string
}

// SessionShortcutsFromOverrides resolves the user's configured Floating Stack
// shortcuts from Desktop.Shortcuts into platform accelerators.
func SessionShortcutsFromOverrides(overrides map[string][]string, disabled bool) SessionShortcuts {
	if disabled {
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

// HistoryReader fetches persisted history metadata and previews from unicd.
type HistoryReader interface {
	GetHistory(ctx context.Context, id string) (api.HistoryItem, error)
	HistoryPreview(ctx context.Context, item api.HistoryItem) (string, error)
}

// ShortcutRegistrar manages OS global shortcut registration on the UI main thread.
type ShortcutRegistrar interface {
	Register(accelerator string, fn func()) error
	Unregister(accelerator string)
}

// Options configures a Floating Stack Coordinator. The host supplies its
// main-thread dispatcher, shortcut registrar and platform bindings.
type Options struct {
	History          HistoryReader
	Registrar        ShortcutRegistrar
	PasteInterceptor func(onPaste func()) (func(), error)
	Config           func() config.DesktopStack
	ShortcutsFn      func() SessionShortcuts
	RunOnMain        func(func())
	Capacity         int
	SelfWriteTTL     time.Duration
	PasteThrottle    time.Duration
	OnStateChange    func(model.Snapshot)
}

// Coordinator owns the Floating Stack session state, FIFO event ingestion,
// local sequential paste dispatch, and dynamic session shortcut lifecycle.
type Coordinator struct {
	history          HistoryReader
	paste            func(ctx context.Context, historyID string, direct bool) error
	registrar        ShortcutRegistrar
	pasteInterceptor func(onPaste func()) (func(), error)
	configFn         func() config.DesktopStack
	shortcutsFn      func() SessionShortcuts
	runOnMain        func(func())
	capacity         int
	selfWriteTTL     time.Duration
	pasteThrottle    time.Duration
	onStateChange    func(model.Snapshot)

	enqueueCh chan string

	mu                      sync.Mutex
	active                  bool
	mode                    model.Mode
	items                   []model.Entry
	index                   int
	lastEvent               model.EventKind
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
	configFn := opts.Config
	if configFn == nil {
		configFn = func() config.DesktopStack { return config.DesktopStack{} }
	}
	capacity := opts.Capacity
	if capacity <= 0 {
		capacity = model.DefaultCapacity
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
		history:                 opts.History,
		registrar:               opts.Registrar,
		pasteInterceptor:        opts.PasteInterceptor,
		configFn:                configFn,
		shortcutsFn:             opts.ShortcutsFn,
		runOnMain:               opts.RunOnMain,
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

// ResetShortcuts runs on the main thread when the compositor discards its bindings.
func (c *Coordinator) ResetShortcuts() {
	c.unregisterAllShortcuts()
	c.applyShortcuts()
}

// SetPaste attaches the local-only host action once the native session is ready.
func (c *Coordinator) SetPaste(paste func(context.Context, string, bool) error) {
	c.mu.Lock()
	c.paste = paste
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
func (c *Coordinator) Status() model.Snapshot {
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
func (c *Coordinator) ToggleEmpty(ctx context.Context) model.Snapshot {
	if c.Active() {
		return c.Exit()
	}
	return c.Start(ctx, model.StartRequest{Mode: model.ModeEmptyCollect})
}

// Start activates a Floating Stack session in empty-collect or multi-select mode.
func (c *Coordinator) Start(ctx context.Context, req model.StartRequest) model.Snapshot {
	mode := req.Mode
	if len(req.HistoryIDs) == 0 {
		mode = model.ModeEmptyCollect
	} else if mode == "" {
		mode = model.ModeMultiSelect
	}

	entries := make([]model.Entry, 0, min(len(req.HistoryIDs), c.capacity))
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
	c.lastEvent = model.EventStarted
	c.mu.Unlock()

	c.queueShortcuts()
	snap := c.Status()
	c.notify(snap)
	return snap
}

// Exit terminates the active Floating Stack session and releases temporary shortcuts.
func (c *Coordinator) Exit() model.Snapshot {
	c.mu.Lock()
	wasActive := c.active
	c.active = false
	c.mode = ""
	c.items = nil
	c.seenHistoryIDs = nil
	c.index = 0
	c.lastError = ""
	if wasActive {
		c.lastEvent = model.EventExited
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
func (c *Coordinator) Prev() model.Snapshot {
	return c.step(-1)
}

// Next cycles the top card pointer to the next item without changing focus or
// modifying the system clipboard.
func (c *Coordinator) Next() model.Snapshot {
	return c.step(1)
}

func (c *Coordinator) step(delta int) model.Snapshot {
	c.mu.Lock()
	if !c.active || len(c.items) == 0 {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return snap
	}
	n := len(c.items)
	c.index = (c.index + delta%n + n) % n
	c.lastError = ""
	c.lastEvent = model.EventNavigated
	snap := c.snapshotLocked()
	c.mu.Unlock()

	c.notify(snap)
	return snap
}

// Skip removes the current top card without writing to the clipboard or pasting.
func (c *Coordinator) Skip() model.Snapshot {
	c.mu.Lock()
	if !c.active || len(c.items) == 0 {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return snap
	}
	exited := c.removeIndexLocked(c.index, model.EventSkipped)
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
	paste := c.paste
	c.mu.Unlock()

	var err error
	if paste == nil {
		err = errors.New("floating stack: clipboard unavailable")
	} else {
		err = paste(ctx, entry.HistoryID, direct)
	}

	c.mu.Lock()
	c.pasting = ""
	var exited bool
	var remaining int
	if err != nil {
		c.lastError = err.Error()
		c.lastEvent = model.EventPasteFailed
	} else if c.active {
		c.lastPasteAt = time.Now()
		idx := c.index
		if idx < 0 || idx >= len(c.items) || c.items[idx].HistoryID != entry.HistoryID {
			idx = slices.IndexFunc(c.items, func(e model.Entry) bool { return e.HistoryID == entry.HistoryID })
		}
		if idx >= 0 {
			exited = c.removeIndexLocked(idx, model.EventPasted)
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
			c.lastEvent = model.EventDuplicateIgnored
			snap := c.snapshotLocked()
			c.mu.Unlock()
			c.notify(snap)
			return
		}
	}
	if len(c.items) >= c.capacity {
		c.lastEvent = model.EventFull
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
	c.lastEvent = model.EventEnqueued
	snap := c.snapshotLocked()
	c.mu.Unlock()

	if itemCount <= 2 {
		c.queueShortcuts()
	}
	c.notify(snap)
}

func (c *Coordinator) loadEntry(ctx context.Context, historyID string) (model.Entry, bool) {
	if c.history == nil {
		return model.Entry{HistoryID: historyID, Title: historyID, Fingerprint: "id:" + historyID}, true
	}
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	item, err := c.history.GetHistory(readCtx, historyID)
	if err != nil {
		return model.Entry{}, false
	}
	preview, _ := c.history.HistoryPreview(readCtx, item)
	title := strings.TrimSpace(preview)
	if title == "" {
		title = item.Kind
	}
	return model.Entry{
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

func (c *Coordinator) markSelfAppliedLocked(entry model.Entry) {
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

func (c *Coordinator) removeIndexLocked(idx int, normalEvent model.EventKind) (exited bool) {
	c.items = slices.Delete(c.items, idx, idx+1)
	if len(c.items) == 0 {
		c.index = 0
		if c.mode == model.ModeMultiSelect {
			c.active = false
			c.mode = ""
			c.lastEvent = model.EventCompleted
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

func (c *Coordinator) snapshotLocked() model.Snapshot {
	return model.Snapshot{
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

func (c *Coordinator) notify(snap model.Snapshot) {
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
	var snap model.Snapshot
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
	var snap model.Snapshot
	if changed {
		snap = c.snapshotLocked()
	}
	c.mu.Unlock()
	if changed {
		c.notify(snap)
	}
}
