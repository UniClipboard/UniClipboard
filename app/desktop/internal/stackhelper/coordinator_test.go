package stackhelper

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/stack"
	stackmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/stack"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

type fakeHistoryReader struct {
	mu       sync.Mutex
	items    map[string]api.HistoryItem
	previews map[string]string
}

func (f *fakeHistoryReader) GetHistory(_ context.Context, id string) (api.HistoryItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	it, ok := f.items[id]
	if !ok {
		return api.HistoryItem{}, errors.New("not found")
	}
	return it, nil
}

func (f *fakeHistoryReader) HistoryPreview(_ context.Context, item api.HistoryItem) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.previews[item.ID], nil
}

type fakeClipboard struct {
	mu      sync.Mutex
	applied []string
	failErr error
}

func (f *fakeClipboard) ApplyLocalOnly(_ context.Context, _ *api.Client, historyID string, _ bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failErr != nil {
		return "", f.failErr
	}
	f.applied = append(f.applied, historyID)
	return "marker-" + historyID, nil
}

func (f *fakeClipboard) Matches(string) bool { return true }

type fakePlatform struct {
	mu           sync.Mutex
	pasted       int
	directPasted int
	pasteErr     error
}

func (f *fakePlatform) Capture() (quickpanel.Target, error) {
	return quickpanel.Target{ID: 1, PID: 100, Name: "Notes"}, nil
}
func (f *fakePlatform) Check(quickpanel.Target) error         { return nil }
func (f *fakePlatform) Activate(quickpanel.Target) error      { return nil }
func (f *fakePlatform) Ready(quickpanel.Target) (bool, error) { return true, nil }
func (f *fakePlatform) Paste(quickpanel.Target) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pasteErr != nil {
		return f.pasteErr
	}
	f.pasted++
	return nil
}
func (f *fakePlatform) PasteDirect(quickpanel.Target) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pasteErr != nil {
		return f.pasteErr
	}
	f.directPasted++
	return nil
}
func (f *fakePlatform) OwnsForeground() bool { return false }

type fakeRegistrar struct {
	mu       sync.Mutex
	active   map[string]func()
	failKey  string
	regCount int
}

func newFakeRegistrar() *fakeRegistrar {
	return &fakeRegistrar{active: map[string]func(){}}
}

func (f *fakeRegistrar) Register(key string, fn func()) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failKey != "" && f.failKey == key {
		return errors.New("shortcut conflict")
	}
	f.active[key] = fn
	f.regCount++
	return nil
}

func (f *fakeRegistrar) Unregister(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.active, key)
}

func (f *fakeRegistrar) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.active)
}

func waitForCondition(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}

func TestEmptyCollectFIFOAutoEnqueueDedupCapacityAndLoopBack(t *testing.T) {
	hist := &fakeHistoryReader{
		items: map[string]api.HistoryItem{
			"h1":     {ID: "h1", Kind: "text", TotalBytes: 5},
			"h2":     {ID: "h2", Kind: "text", TotalBytes: 5},
			"h2_dup": {ID: "h2_dup", Kind: "text", TotalBytes: 5},
			"h3":     {ID: "h3", Kind: "text", TotalBytes: 5},
			"h4":     {ID: "h4", Kind: "text", TotalBytes: 5},
		},
		previews: map[string]string{
			"h1":     "alpha",
			"h2":     "beta",
			"h2_dup": "beta",
			"h3":     "gamma",
			"h4":     "delta",
		},
	}
	clip := &fakeClipboard{}
	plat := &fakePlatform{}
	reg := newFakeRegistrar()
	shortcuts := stack.SessionShortcuts{Prev: []string{"p"}, Next: []string{"n"}, Paste: []string{"v"}, Exit: []string{"e"}}

	ctx := t.Context()

	coord := stack.New(stack.Options{
		History:          hist,
		Registrar:        reg,
		PasteInterceptor: func(func()) (func(), error) { return nil, quickpanel.ErrUnsupported },
		RunOnMain:        func(fn func()) { fn() },
		ShortcutsFn:      func() stack.SessionShortcuts { return shortcuts },
		Capacity:         3,
	})
	coord.SetPaste(Paster{Clipboard: clip, Platform: plat, RunOnMain: func(fn func()) { fn() }}.Paste)
	go coord.Run(ctx)

	// Toggle on empty stack.
	snap := coord.ToggleEmpty(ctx)
	if !snap.Active || snap.Mode != stackmodel.ModeEmptyCollect || len(snap.Items) != 0 {
		t.Fatalf("unexpected empty start snapshot: %+v", snap)
	}
	if !snap.ShortcutsActive || reg.count() != 2 {
		t.Fatalf("expected 2 shortcuts registered on empty stack (paste+exit), active=%v count=%d", snap.ShortcutsActive, reg.count())
	}

	// Enqueue h1 -> h2 -> h2_dup (tail duplicate) -> h3 -> h4 (over capacity 3).
	coord.Observe(api.Event{Kind: "history", Info: "h1"})
	coord.Observe(api.Event{Kind: "history", Info: "h2"})
	coord.Observe(api.Event{Kind: "history", Info: "h2_dup"})
	coord.Observe(api.Event{Kind: "history", Info: "h3"})
	coord.Observe(api.Event{Kind: "history", Info: "h4"})

	waitForCondition(t, func() bool {
		s := coord.Status()
		return len(s.Items) == 3 && s.LastEvent == stackmodel.EventFull
	})

	snap = coord.Status()
	gotIDs := []string{snap.Items[0].HistoryID, snap.Items[1].HistoryID, snap.Items[2].HistoryID}
	if !slices.Equal(gotIDs, []string{"h1", "h2", "h3"}) {
		t.Fatalf("FIFO queue = %v, want [h1 h2 h3]", gotIDs)
	}
	if snap.Index != 0 {
		t.Fatalf("top pointer moved during enqueue: index=%d, want 0", snap.Index)
	}

	// Paste all 3 cards in FIFO order; also simulate self-write echo for h1.
	if err := coord.PasteCurrent(ctx); err != nil {
		t.Fatalf("paste h1 failed: %v", err)
	}
	coord.Observe(api.Event{Kind: "history", Info: "h1"})
	if err := coord.PasteCurrent(ctx); err != nil {
		t.Fatalf("paste h2 failed: %v", err)
	}
	if err := coord.PasteCurrent(ctx); err != nil {
		t.Fatalf("paste h3 failed: %v", err)
	}

	// Empty-collect mode returns to active empty listening after pasting final card.
	snap = coord.Status()
	if !snap.Active || len(snap.Items) != 0 || snap.Mode != stackmodel.ModeEmptyCollect {
		t.Fatalf("expected empty-collect to remain active with 0 items, got %+v", snap)
	}
	if !slices.Equal(clip.applied, []string{"h1", "h2", "h3"}) {
		t.Fatalf("applied = %v, want [h1 h2 h3]", clip.applied)
	}

	// Toggle off exits session and releases all shortcuts.
	snap = coord.ToggleEmpty(ctx)
	if snap.Active || reg.count() != 0 {
		t.Fatalf("expected inactive with 0 shortcuts after toggle off, active=%v count=%d", snap.Active, reg.count())
	}
}

func TestMultiSelectNavigatePasteAutoExitAndFailurePreservesCard(t *testing.T) {
	hist := &fakeHistoryReader{
		items: map[string]api.HistoryItem{
			"a": {ID: "a", Kind: "text", TotalBytes: 1},
			"b": {ID: "b", Kind: "text", TotalBytes: 1},
			"c": {ID: "c", Kind: "text", TotalBytes: 1},
		},
		previews: map[string]string{"a": "A", "b": "B", "c": "C"},
	}
	clip := &fakeClipboard{}
	plat := &fakePlatform{}
	reg := newFakeRegistrar()
	shortcuts := stack.SessionShortcuts{Prev: []string{"p"}, Next: []string{"n"}, Paste: []string{"v"}, Exit: []string{"e"}}

	coord := stack.New(stack.Options{
		History:          hist,
		Registrar:        reg,
		PasteInterceptor: func(func()) (func(), error) { return nil, quickpanel.ErrUnsupported },
		RunOnMain:        func(fn func()) { fn() },
		ShortcutsFn:      func() stack.SessionShortcuts { return shortcuts },
	})
	coord.SetPaste(Paster{Clipboard: clip, Platform: plat, RunOnMain: func(fn func()) { fn() }}.Paste)

	ctx := context.Background()
	snap := coord.Start(ctx, stackmodel.StartRequest{Mode: stackmodel.ModeMultiSelect, HistoryIDs: []string{"a", "b", "c"}})
	if !snap.Active || len(snap.Items) != 3 {
		t.Fatalf("unexpected multi-select start: %+v", snap)
	}

	// Next moves to "b" without writing clipboard.
	snap = coord.Next()
	if snap.Index != 1 || len(clip.applied) != 0 {
		t.Fatalf("expected index 1 with no clipboard write, index=%d applied=%v", snap.Index, clip.applied)
	}

	// Simulate paste failure: "b" must stay in queue.
	plat.pasteErr = errors.New("focus lost")
	if err := coord.PasteCurrent(ctx); err == nil {
		t.Fatal("expected paste error")
	}
	snap = coord.Status()
	if len(snap.Items) != 3 || snap.LastEvent != stackmodel.EventPasteFailed || snap.Error == "" {
		t.Fatalf("expected card preserved on paste failure, got %+v", snap)
	}

	// Recover paste: should paste b -> c -> a and auto-exit on completion.
	plat.pasteErr = nil
	for range 3 {
		if err := coord.PasteCurrent(ctx); err != nil {
			t.Fatalf("unexpected paste error: %v", err)
		}
	}
	snap = coord.Status()
	if snap.Active || snap.LastEvent != stackmodel.EventCompleted || reg.count() != 0 {
		t.Fatalf("expected completed auto-exit with 0 shortcuts, snap=%+v reg=%d", snap, reg.count())
	}
	if !slices.Equal(clip.applied, []string{"b", "b", "c", "a"}) {
		t.Fatalf("applied = %v, want [b b c a]", clip.applied)
	}
}

func TestShortcutRegistrationRollbackAndWaylandFallback(t *testing.T) {
	reg := newFakeRegistrar()
	reg.failKey = "v"
	shortcuts := stack.SessionShortcuts{Prev: []string{"p"}, Next: []string{"n"}, Paste: []string{"v"}, Exit: []string{"e"}}

	coord := stack.New(stack.Options{
		Registrar:        reg,
		PasteInterceptor: func(func()) (func(), error) { return nil, quickpanel.ErrUnsupported },
		RunOnMain:        func(fn func()) { fn() },
		ShortcutsFn:      func() stack.SessionShortcuts { return shortcuts },
	})
	snap := coord.Start(context.Background(), stackmodel.StartRequest{Mode: stackmodel.ModeEmptyCollect})
	if !snap.Active || snap.ShortcutsActive || reg.count() != 0 {
		t.Fatalf("expected partial registration rolled back, active=%v shortcuts=%v count=%d", snap.Active, snap.ShortcutsActive, reg.count())
	}
	coord.Stop()

	// Wayland default shortcuts are empty so first version falls back to control bar.
	wl := stack.SessionShortcutsFromOverrides(nil, true)
	if len(wl.Prev) != 0 || len(wl.Next) != 0 || len(wl.Paste) != 0 || len(wl.Exit) != 0 {
		t.Fatalf("expected empty session shortcuts on Wayland, got %+v", wl)
	}
}

func TestPasteInterceptLifecycleThrottleAndDirectPaste(t *testing.T) {
	hist := &fakeHistoryReader{
		items: map[string]api.HistoryItem{
			"h1": {ID: "h1", Kind: "text", TotalBytes: 1},
			"h2": {ID: "h2", Kind: "text", TotalBytes: 1},
		},
		previews: map[string]string{"h1": "one", "h2": "two"},
	}
	clip := &fakeClipboard{}
	plat := &fakePlatform{}
	reg := newFakeRegistrar()
	shortcuts := stack.SessionShortcuts{Prev: []string{"p"}, Next: []string{"n"}, Paste: []string{"v"}, Exit: []string{"e"}}

	var mu sync.Mutex
	var triggerFn func()
	var interceptActive bool
	var unregCount int
	interceptor := func(onPaste func()) (func(), error) {
		mu.Lock()
		triggerFn = onPaste
		interceptActive = true
		mu.Unlock()
		return func() {
			mu.Lock()
			interceptActive = false
			triggerFn = nil
			unregCount++
			mu.Unlock()
		}, nil
	}

	ctx := t.Context()
	coord := stack.New(stack.Options{
		History:          hist,
		Registrar:        reg,
		PasteInterceptor: interceptor,
		RunOnMain:        func(fn func()) { fn() },
		ShortcutsFn:      func() stack.SessionShortcuts { return shortcuts },
		PasteThrottle:    50 * time.Millisecond,
	})
	coord.SetPaste(Paster{Clipboard: clip, Platform: plat, RunOnMain: func(fn func()) { fn() }}.Paste)
	go coord.Run(ctx)

	// Empty-collect start (0 items): paste interceptor must NOT be armed.
	snap := coord.Start(ctx, stackmodel.StartRequest{Mode: stackmodel.ModeEmptyCollect})
	if snap.PasteInterceptActive || interceptActive {
		t.Fatal("paste interceptor must remain inactive while stack is empty")
	}

	// Enqueue 2 items: interceptor arms automatically on 0 -> 1.
	coord.Observe(api.Event{Kind: "history", Info: "h1"})
	coord.Observe(api.Event{Kind: "history", Info: "h2"})
	waitForCondition(t, func() bool {
		s := coord.Status()
		return len(s.Items) == 2 && s.PasteInterceptActive
	})

	// Fire intercepted Cmd+V / Ctrl+V: uses PasteDirect, throttles immediate duplicate.
	mu.Lock()
	fn := triggerFn
	mu.Unlock()
	fn()
	waitForCondition(t, func() bool {
		return len(coord.Status().Items) == 1
	})
	// Immediate second trigger within 50ms throttle is ignored.
	fn()
	time.Sleep(15 * time.Millisecond)
	if len(coord.Status().Items) != 1 {
		t.Fatalf("expected rapid second trigger throttled, items=%d", len(coord.Status().Items))
	}

	// Wait past throttle and fire again: pastes h2, returns to empty stack, disarms interceptor!
	time.Sleep(50 * time.Millisecond)
	fn()
	waitForCondition(t, func() bool {
		s := coord.Status()
		return s.Active && len(s.Items) == 0 && !s.PasteInterceptActive
	})

	mu.Lock()
	stillActive := interceptActive
	unregs := unregCount
	mu.Unlock()
	if stillActive || unregs != 1 {
		t.Fatalf("expected interceptor cleanly unregistered on empty stack: active=%v unregs=%d", stillActive, unregs)
	}
	plat.mu.Lock()
	direct := plat.directPasted
	plat.mu.Unlock()
	if direct != 2 {
		t.Fatalf("expected 2 PasteDirect calls, got %d", direct)
	}
}

func TestRefreshConfigUpdatesDisplayModeAndInterceptToggle(t *testing.T) {
	hist := &fakeHistoryReader{
		items:    map[string]api.HistoryItem{"h1": {ID: "h1", Kind: "text", TotalBytes: 3}},
		previews: map[string]string{"h1": "one"},
	}
	reg := newFakeRegistrar()
	shortcuts := stack.SessionShortcuts{Prev: []string{"p"}, Next: []string{"n"}, Paste: []string{"v"}, Exit: []string{"e"}}

	var mu sync.Mutex
	interceptEnabled := true
	displayMode := "cursor"
	var interceptActive bool

	coord := stack.New(stack.Options{
		History:   hist,
		Registrar: reg,
		PasteInterceptor: func(func()) (func(), error) {
			mu.Lock()
			interceptActive = true
			mu.Unlock()
			return func() {
				mu.Lock()
				interceptActive = false
				mu.Unlock()
			}, nil
		},
		Config: func() config.DesktopStack {
			mu.Lock()
			defer mu.Unlock()
			v := interceptEnabled
			return config.DesktopStack{
				DisplayMode:    displayMode,
				InterceptPaste: &v,
			}
		},
		RunOnMain:   func(fn func()) { fn() },
		ShortcutsFn: func() stack.SessionShortcuts { return shortcuts },
	})
	coord.SetPaste(Paster{Clipboard: &fakeClipboard{}, Platform: &fakePlatform{}, RunOnMain: func(fn func()) { fn() }}.Paste)

	ctx := t.Context()
	snap := coord.Start(ctx, stackmodel.StartRequest{Mode: stackmodel.ModeMultiSelect, HistoryIDs: []string{"h1"}})
	if snap.DisplayModePref != "cursor" || !snap.PasteInterceptActive {
		t.Fatalf("initial snap = %+v, want cursor + intercept active", snap)
	}

	// Turn off intercept_paste and switch to cue; RefreshConfig must disarm immediately.
	mu.Lock()
	interceptEnabled = false
	displayMode = "cue"
	mu.Unlock()
	coord.RefreshConfig()
	snap = coord.Status()
	if snap.DisplayModePref != "cue" || snap.PasteInterceptActive {
		t.Fatalf("after refresh off: snap = %+v, want cue + intercept inactive", snap)
	}
	mu.Lock()
	stillActive := interceptActive
	mu.Unlock()
	if stillActive {
		t.Fatal("expected paste interceptor disarmed after RefreshConfig")
	}

	// Re-enable intercept_paste; RefreshConfig must re-arm while items remain.
	mu.Lock()
	interceptEnabled = true
	mu.Unlock()
	coord.RefreshConfig()
	snap = coord.Status()
	if !snap.PasteInterceptActive {
		t.Fatalf("after refresh on: snap = %+v, want intercept active", snap)
	}
	coord.Stop()
}

func TestNavShortcutsOnlyRegisteredWithAtLeastTwoItemsAndMultiBindings(t *testing.T) {
	hist := &fakeHistoryReader{
		items: map[string]api.HistoryItem{
			"h1": {ID: "h1", Kind: "text", TotalBytes: 1},
			"h2": {ID: "h2", Kind: "text", TotalBytes: 1},
		},
		previews: map[string]string{"h1": "one", "h2": "two"},
	}
	reg := newFakeRegistrar()
	shortcuts := stack.SessionShortcuts{
		Prev:  []string{"shift+left", "shift+up"},
		Next:  []string{"shift+right", "shift+down"},
		Paste: []string{"v"},
		Exit:  []string{"e"},
	}

	ctx := t.Context()
	coord := stack.New(stack.Options{
		History:          hist,
		Registrar:        reg,
		PasteInterceptor: func(func()) (func(), error) { return nil, quickpanel.ErrUnsupported },
		RunOnMain:        func(fn func()) { fn() },
		ShortcutsFn:      func() stack.SessionShortcuts { return shortcuts },
	})
	coord.SetPaste(Paster{Clipboard: &fakeClipboard{}, Platform: &fakePlatform{}, RunOnMain: func(fn func()) { fn() }}.Paste)
	go coord.Run(ctx)

	// Start with 1 item: only paste + exit registered (2 keys); nav keys NOT registered.
	coord.Start(ctx, stackmodel.StartRequest{Mode: stackmodel.ModeEmptyCollect})
	coord.Observe(api.Event{Kind: "history", Info: "h1"})
	waitForCondition(t, func() bool { return len(coord.Status().Items) == 1 })
	if reg.count() != 2 {
		t.Fatalf("with 1 item: reg.count() = %d, want 2 (paste+exit only)", reg.count())
	}

	// Enqueue 2nd item: all 4 nav keys + paste + exit registered (6 keys).
	coord.Observe(api.Event{Kind: "history", Info: "h2"})
	waitForCondition(t, func() bool { return len(coord.Status().Items) == 2 && reg.count() == 6 })

	// Skip down to 1 item: nav keys immediately unregistered (back to 2 keys).
	coord.Skip()
	if reg.count() != 2 {
		t.Fatalf("after dropping to 1 item: reg.count() = %d, want 2", reg.count())
	}

	// Exit: all shortcuts unregistered.
	coord.Exit()
	if reg.count() != 0 {
		t.Fatalf("after exit: reg.count() = %d, want 0", reg.count())
	}
}

// A delayed registration must neither flash the fallback bar, lose the real
// fallback on failure, nor reopen a session dismissed before registration.
func TestDelayedStackShortcutRegistration(t *testing.T) {
	for _, scenario := range []string{"success", "failure", "dismiss"} {
		t.Run(scenario, func(t *testing.T) {
			reg := newFakeRegistrar()
			if scenario == "failure" {
				reg.failKey = "v"
			}
			var apply func()
			var states []bool
			c := stack.New(stack.Options{
				Registrar: reg, ShortcutsFn: func() stack.SessionShortcuts {
					return stack.SessionShortcuts{Paste: []string{"v"}, Exit: []string{"e"}}
				},
				RunOnMain: func(fn func()) { apply = fn },
				OnStateChange: func(s stackmodel.Snapshot) {
					if s.Active && !s.ShortcutsPending {
						states = append(states, s.ShortcutsActive)
					}
				},
			})
			c.ToggleEmpty(t.Context())
			if len(states) != 0 {
				t.Fatal("overlay published before registration")
			}
			if scenario == "dismiss" {
				c.Exit()
			}
			apply()
			want := []bool{scenario == "success"}
			if scenario == "dismiss" {
				want = nil
			}
			if !slices.Equal(states, want) {
				t.Fatalf("overlay shortcut states %v, want %v", states, want)
			}
		})
	}
}

func TestSetRegistrarSwapsShortcutBackendForPortalFallback(t *testing.T) {
	initial := newFakeRegistrar()
	failing := newFakeRegistrar()
	failing.failKey = "v"

	c := stack.New(stack.Options{
		Registrar: initial,
		ShortcutsFn: func() stack.SessionShortcuts {
			return stack.SessionShortcuts{Paste: []string{"v"}, Exit: []string{"e"}}
		},
		RunOnMain: func(fn func()) { fn() },
	})
	c.SetRegistrar(failing)
	snap := c.ToggleEmpty(t.Context())
	if initial.count() != 0 {
		t.Fatalf("initial registrar should not be called after SetRegistrar, got count=%d", initial.count())
	}
	if snap.ShortcutsPending || snap.ShortcutsActive {
		t.Fatalf("expected control-bar fallback (ShortcutsPending=false, ShortcutsActive=false), got %+v", snap)
	}
}
