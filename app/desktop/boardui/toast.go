package boardui

import (
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// NotificationStatus selects the semantic icon and badge colors of a Toast /
// Notification card, derived from BoardUI Notification and Toast.
type NotificationStatus string

const (
	StatusNeutral     NotificationStatus = "neutral"
	StatusInformation NotificationStatus = "information"
	StatusSuccess     NotificationStatus = "success"
	StatusWarning     NotificationStatus = "warning"
	StatusError       NotificationStatus = "error"
)

// NotificationPosition anchors a Toaster stack to a viewport edge or corner.
type NotificationPosition string

const (
	PositionTopStart     NotificationPosition = "top-start"
	PositionTopCenter    NotificationPosition = "top-center"
	PositionTopEnd       NotificationPosition = "top-end"
	PositionBottomStart  NotificationPosition = "bottom-start"
	PositionBottomCenter NotificationPosition = "bottom-center"
	PositionBottomEnd    NotificationPosition = "bottom-end"
)

const (
	// DefaultToastDuration matches BoardUI's Toaster default (5000 ms).
	DefaultToastDuration = 5 * time.Second
	// DefaultToastLimit matches BoardUI's Toaster default (3 simultaneous toasts).
	DefaultToastLimit = 3
	// ToastPersistent keeps a toast on screen until dismissed or updated.
	ToastPersistent = -1 * time.Millisecond
)

// ToastAction describes a small BoardUI Button rendered beneath a toast message.
type ToastAction struct {
	Label string
	// Variant defaults to "secondary" for the first action and "primary" for subsequent actions.
	Variant  string
	Disabled bool
	Busy     bool
	// KeepOpen prevents clicking the action from automatically dismissing the toast.
	KeepOpen bool
	OnClick  func()
}

// ToastOptions configures a toast created through ToastStore.
type ToastOptions struct {
	// ID names the toast. Reusing an active ID replaces that toast in place and restarts its countdown.
	ID          string
	Description string
	Timestamp   string
	Status      NotificationStatus
	// TitleImage identifies the named item independently of the status badge.
	TitleImage ui.ImageSource
	// Loading replaces the leading status glyph with a spinner tinted to the status color.
	Loading bool
	// Progress, when non-nil, displays the 3px bottom progress bar at [0..1]
	// instead of a countdown timer bar (typically paired with ToastPersistent).
	Progress *float32
	// CloseLabel overrides ToasterProps.CloseLabel for this toast's close button.
	CloseLabel string
	Actions    []ToastAction
	// Duration overrides the Toaster default. Zero uses ToasterProps.Duration (default 5s);
	// a negative duration (ToastPersistent) disables auto-dismiss.
	Duration time.Duration
	// NonDismissible hides the close button. False (default) shows the close button.
	NonDismissible bool
	// OnDismiss runs once the toast is removed from the stack.
	OnDismiss func()
}

type toastRecord struct {
	id             string
	revision       uint64
	title          string
	description    string
	timestamp      string
	status         NotificationStatus
	titleImage     ui.ImageSource
	loading        bool
	progress       *float32
	closeLabel     string
	actions        []ToastAction
	duration       time.Duration
	nonDismissible bool
	onDismiss      func()

	// Runtime countdown state owned by Toaster during view frames.
	resolvedDuration time.Duration
	remaining        time.Duration
	lastTick         time.Time
}

func cloneFloat32Ptr(v *float32) *float32 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func float32PtrEqual(a, b *float32) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// ToastStore holds caller-owned toast items for one Toaster region.
// All methods must be called on the view thread.
type ToastStore struct {
	items   []toastRecord
	nextID  uint64
	rev     uint64
	paused  bool
	changes *ui.Signal[uint64]
}

// Show displays a toast or replaces an existing toast with the same ID.
func (store *ToastStore) Show(title string, opts ToastOptions) string {
	if store == nil {
		return ""
	}
	id := opts.ID
	if id == "" {
		store.nextID++
		id = "toast-" + strconv.FormatUint(store.nextID, 10)
	}
	status := opts.Status
	if status == "" {
		status = StatusNeutral
	}
	store.rev++
	rec := toastRecord{
		id:             id,
		revision:       store.rev,
		title:          title,
		description:    opts.Description,
		timestamp:      opts.Timestamp,
		status:         status,
		titleImage:     opts.TitleImage,
		loading:        opts.Loading,
		progress:       cloneFloat32Ptr(opts.Progress),
		closeLabel:     opts.CloseLabel,
		actions:        slices.Clone(opts.Actions),
		duration:       opts.Duration,
		nonDismissible: opts.NonDismissible,
		onDismiss:      opts.OnDismiss,
	}
	for i := range store.items {
		if store.items[i].id == id {
			store.items[i] = rec
			store.changed()
			return id
		}
	}
	store.items = append(store.items, rec)
	store.changed()
	return id
}

// Info shows an informational toast.
func (store *ToastStore) Info(title string, opts ...ToastOptions) string {
	o := firstToastOptions(opts)
	o.Status = StatusInformation
	return store.Show(title, o)
}

// Success shows a success toast.
func (store *ToastStore) Success(title string, opts ...ToastOptions) string {
	o := firstToastOptions(opts)
	o.Status = StatusSuccess
	return store.Show(title, o)
}

// Warning shows a warning toast.
func (store *ToastStore) Warning(title string, opts ...ToastOptions) string {
	o := firstToastOptions(opts)
	o.Status = StatusWarning
	return store.Show(title, o)
}

// Error shows an error toast.
func (store *ToastStore) Error(title string, opts ...ToastOptions) string {
	o := firstToastOptions(opts)
	o.Status = StatusError
	return store.Show(title, o)
}

// Update modifies an existing toast in place. An empty title keeps the existing
// title. Setting a new duration restarts its countdown.
func (store *ToastStore) Update(id, title string, opts ToastOptions) {
	if store == nil || id == "" {
		return
	}
	idx := store.indexOf(id)
	if idx < 0 {
		return
	}
	cur := store.items[idx]
	if title == "" {
		title = cur.title
	}
	if opts.Status == "" {
		opts.Status = cur.status
	}
	if opts.Duration == 0 {
		opts.Duration = cur.duration
	}
	if opts.OnDismiss == nil {
		opts.OnDismiss = cur.onDismiss
	}
	opts.ID = id
	store.Show(title, opts)
}

// SyncPersistent ensures a persistent toast with id matches title/description/
// status/actions without restarting animations or countdowns when unchanged.
func (store *ToastStore) SyncPersistent(id, title string, opts ToastOptions) {
	if store == nil || id == "" {
		return
	}
	opts.ID = id
	opts.Duration = ToastPersistent
	status := opts.Status
	if status == "" {
		status = StatusNeutral
	}
	if idx := store.indexOf(id); idx >= 0 {
		cur := &store.items[idx]
		if cur.title == title && cur.description == opts.Description && cur.timestamp == opts.Timestamp &&
			cur.status == status && cur.loading == opts.Loading && cur.nonDismissible == opts.NonDismissible &&
			float32PtrEqual(cur.progress, opts.Progress) && cur.closeLabel == opts.CloseLabel &&
			cur.duration == ToastPersistent && cur.titleImage == nil && opts.TitleImage == nil &&
			slices.EqualFunc(cur.actions, opts.Actions, sameToastAction) {
			copy(cur.actions, opts.Actions)
			cur.onDismiss = opts.OnDismiss
			return
		}
		cur.titleImage = opts.TitleImage
		// Keep revision stable when mutating a persistent toast in place so
		// action buttons do not flicker or lose focus across updates.
		cur.title = title
		cur.description = opts.Description
		cur.timestamp = opts.Timestamp
		cur.status = status
		cur.loading = opts.Loading
		cur.progress = cloneFloat32Ptr(opts.Progress)
		cur.closeLabel = opts.CloseLabel
		cur.actions = slices.Clone(opts.Actions)
		cur.nonDismissible = opts.NonDismissible
		cur.onDismiss = opts.OnDismiss
		cur.duration = ToastPersistent
		cur.resolvedDuration = 0
		cur.remaining = 0
		store.changed()
		return
	}
	store.Show(title, opts)
}

func sameToastAction(a, b ToastAction) bool {
	return a.Label == b.Label && a.Variant == b.Variant && a.Disabled == b.Disabled &&
		a.Busy == b.Busy && a.KeepOpen == b.KeepOpen
}

// Dismiss removes one toast by ID and runs its OnDismiss callback.
func (store *ToastStore) Dismiss(id string) {
	if store == nil || id == "" {
		return
	}
	idx := store.indexOf(id)
	if idx < 0 {
		return
	}
	cb := store.items[idx].onDismiss
	store.items = slices.Delete(store.items, idx, idx+1)
	store.changed()
	if cb != nil {
		cb()
	}
}

// DismissAll removes every active toast and runs their OnDismiss callbacks.
func (store *ToastStore) DismissAll() {
	if store == nil || len(store.items) == 0 {
		return
	}
	prev := store.items
	store.items = nil
	store.paused = false
	store.changed()
	for _, rec := range prev {
		if rec.onDismiss != nil {
			rec.onDismiss()
		}
	}
}

// Has reports whether an active toast with id is currently in the store.
func (store *ToastStore) Has(id string) bool {
	return store != nil && store.indexOf(id) >= 0
}

// Len returns the number of active toasts.
func (store *ToastStore) Len() int {
	if store == nil {
		return 0
	}
	if store.changes != nil {
		store.changes.Get()
	}
	return len(store.items)
}

func (store *ToastStore) changed() {
	if store.changes != nil {
		store.changes.Update(func(revision uint64) uint64 { return revision + 1 })
	}
}

func (store *ToastStore) indexOf(id string) int {
	for i := range store.items {
		if store.items[i].id == id {
			return i
		}
	}
	return -1
}

func firstToastOptions(opts []ToastOptions) ToastOptions {
	if len(opts) > 0 {
		return opts[0]
	}
	return ToastOptions{}
}

// ToasterProps configures the floating BoardUI Toast viewport.
type ToasterProps struct {
	// Position anchors the stack; defaults to PositionBottomEnd.
	Position NotificationPosition
	// Limit bounds simultaneous visible toasts; defaults to DefaultToastLimit (3).
	Limit int
	// Duration is the default auto-dismiss duration; defaults to DefaultToastDuration (5s).
	Duration time.Duration
	// Label is the accessible name of the notifications region.
	Label string
	// CloseLabel is the accessible name of each toast's dismiss button.
	CloseLabel string
	// Accessory renders an optional companion floating card (such as a release
	// announcement) stacked alongside the toast region in the same overlay
	// viewport so it never overlaps active toasts.
	Accessory func()
}

// NotificationProps renders one standalone BoardUI Notification card.
type NotificationProps struct {
	Title          string
	TitleImage     ui.ImageSource
	Description    string
	Timestamp      string
	Status         NotificationStatus
	Loading        bool
	Actions        []ToastAction
	NonDismissible bool
	CloseLabel     string
	// Progress renders the 3px bottom countdown bar when > 0 (range 0..1).
	Progress float32
	// ShowBar forces the countdown bar track when a timer is active.
	ShowBar bool
	// OnDismiss handles the standalone card’s close button.
	OnDismiss func()
	// OnAction runs after a standalone card action is activated.
	OnAction func(index int)
}

// Notification renders a standalone BoardUI Notification card.
func (k Kit) Notification(p NotificationProps) ui.Element {
	return k.notification(func() NotificationProps { return p }, func() float32 { return p.Progress })
}

func (k Kit) notification(props func() NotificationProps, progress func() float32) ui.Element {
	singleLine := func() bool { p := props(); return p.Description == "" && len(p.Actions) == 0 }
	card := ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Padding(12, 14), s.Radius(12), s.Overflow(s.Clip),
		s.Background(k.Color("background-primary-default")), border(1, k.Color("border-button-default")), k.shadowStyle("dropdown"),
		s.Align(func() s.Alignment {
			if singleLine() {
				return s.Center
			}
			return s.Start
		}))
	ui.Effect(func() {
		role := ui.RoleStatus
		if props().Status == StatusError {
			role = ui.RoleAlert
		}
		card.Role(role)
	})
	card.Children(func() {
		k.notificationBadge(props)
		ui.Column().Key("content").Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Row().Key("header").Style(s.MinWidth(0), s.PaddingRight(func() float32 {
				if props().NonDismissible {
					return 0
				}
				return 26
			}), s.Wrap(true), s.Align(s.Baseline), s.GapX(8), s.GapY(2)).Children(func() {
				ui.Show(func() bool { return props().TitleImage != nil }, func() {
					ui.Image(func() ui.ImageSource { return props().TitleImage }).Fit(ui.Contain).Key("title-image").
						Style(controlSize(16, 16), s.NoShrink(true)).AccessHidden(true)
				})
				ui.Text(func() string { return props().Title }).Key("title").Style(typeStyle("body-medium"), s.TextColor(k.Color("text-primary")))
				ui.Show(func() bool { return props().Timestamp != "" }, func() {
					ui.Text(func() string { return props().Timestamp }).Key("timestamp").Style(typeStyle("body-regular"), s.TextColor(k.Color("text-tertiary")))
				})
			})
			ui.Show(func() bool { return props().Description != "" }, func() {
				ui.Text(func() string { return props().Description }).Key("description").Style(typeStyle("body-regular"), s.TextColor(k.Color("text-secondary")))
			})
			ui.Show(func() bool { return len(props().Actions) > 0 }, func() {
				k.notificationActions(props)
			})
		})
		ui.Show(func() bool { return !props().NonDismissible }, func() {
			label := func() string {
				if label := props().CloseLabel; label != "" {
					return label
				}
				return "Dismiss notification"
			}
			k.CloseButton(CloseButtonProps{Size: "xs", Label: ui.Untrack(label)}).Key("close").Label(label).
				Style(s.Position(s.Absolute), s.Right(12), s.Top(func() float32 {
					if singleLine() {
						return 16
					}
					return 12
				})).OnClick(func() {
				if dismiss := props().OnDismiss; dismiss != nil {
					dismiss()
				}
			})
		})
		ui.Show(func() bool { return props().ShowBar }, func() {
			ui.Box().Key("countdown").Style(s.Position(s.Absolute), s.Left(0), s.Bottom(0), s.Height(3),
				s.Width(func() s.Length { return s.Percent(100 * min(1, max(0, progress()))) }),
				s.Background(k.Color("accent-600"))).PassThrough(true).AccessHidden(true)
		})
	})
	return card
}

func (k Kit) notificationBadge(props func() NotificationProps) {
	foreground := func() s.Color { _, fg := k.notificationStatusColors(props().Status); return fg }
	ui.Box().Key("visual").Style(controlSize(28, 28), s.Radius(14), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
		s.Background(func() s.Color { bg, _ := k.notificationStatusColors(props().Status); return bg })).Children(func() {
		ui.Show(func() bool { return props().Loading }, func() {
			ui.Spinner().Key("spin").Style(controlSize(16, 16), s.TextColor(foreground)).AccessHidden(true)
		}, func() {
			ui.Icon(func() *ui.SVG { return notificationIconSVG(props().Status) }).Key("ico").
				Style(controlSize(16, 16), s.TextColor(foreground)).AccessHidden(true)
		})
	})
}

func (k Kit) notificationActions(props func() NotificationProps) {
	ui.Row().Key("actions").Style(s.MarginTop(6), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.For(func() []int {
			items := make([]int, len(props().Actions))
			for i := range items {
				items[i] = i
			}
			return items
		}, func(i int) int { return i }, func(i int) {
			action := func() ToastAction {
				actions := props().Actions
				if i < len(actions) {
					return actions[i]
				}
				return ToastAction{Disabled: true}
			}
			buttonProps := func() ButtonProps {
				act := action()
				if act.Variant == "" {
					act.Variant = "primary"
					if i == 0 {
						act.Variant = "secondary"
					}
				}
				return ButtonProps{Size: "small", Variant: act.Variant, Disabled: act.Disabled, Busy: act.Busy}
			}
			button := k.DressButtonLive(ui.ButtonBase().Key(i), func() string { return action().Label }, buttonProps)
			button.OnClick(func() {
				act := action()
				if act.Disabled || act.Busy {
					return
				}
				if act.OnClick != nil {
					act.OnClick()
				}
				if fn := props().OnAction; fn != nil {
					fn(i)
				}
			})
		})
	})
}

type toastKey struct {
	id       string
	revision uint64
}

// Toaster registers the floating stack and its countdown lifecycle.
func (k Kit) Toaster(store *ToastStore, p ToasterProps) {
	if store == nil {
		return
	}
	if store.changes == nil {
		store.changes = ui.NewSignal(uint64(0))
	}
	ctx := ui.Current()
	limit := p.Limit
	if limit <= 0 {
		limit = DefaultToastLimit
	}
	duration := p.Duration
	if duration == 0 {
		duration = DefaultToastDuration
	}
	held := map[toastKey]bool{}
	progressTick := ui.NewSignal(uint64(0))
	var cancel func()
	var tick func()
	tick = func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		delay := store.advance(ctx.Now(), limit, duration, ctx.Preferences().ReduceMotion)
		progressTick.Update(func(v uint64) uint64 { return v + 1 })
		if delay > 0 {
			cancel = ctx.After(delay, tick)
		}
	}
	changeHeld := func(key toastKey, value bool) {
		if value {
			held[key] = true
		} else {
			delete(held, key)
		}
		paused := len(held) > 0 && len(store.items) > 0
		if paused != store.paused {
			store.advance(ctx.Now(), limit, duration, ctx.Preferences().ReduceMotion)
			store.paused = paused
			tick()
		}
	}
	ui.Watch(store.changes.Get, func(_, _ uint64) { tick() })
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
		store.paused = false
	})
	k.toastOverlay(ctx, store, p, progressTick, changeHeld)
}

func (k Kit) toastOverlay(ctx *ui.Context, store *ToastStore, p ToasterProps, progressTick *ui.Signal[uint64], changeHeld func(toastKey, bool)) {
	pos := normalizeToastPosition(p.Position)
	isTop := pos == PositionTopStart || pos == PositionTopCenter || pos == PositionTopEnd
	align := s.End
	switch pos {
	case PositionTopStart, PositionBottomStart:
		align = s.Start
	case PositionTopCenter, PositionBottomCenter:
		align = s.Center
	}
	justify := s.End
	if isTop {
		justify = s.Start
	}
	label := p.Label
	if label == "" {
		label = "Notifications"
	}
	inset := func() float32 {
		if w := ctx.Size().Get().Width; w > 0 && w < 640 {
			return 12
		}
		return 24
	}
	ui.Overlay(func() {
		ui.Column().Key("boardui.toaster").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			s.ZIndex(130), s.Padding(func() s.Edges { return s.Pad(inset()) }), s.Align(align), s.Justify(justify)).
			PassThrough(true).Children(func() {
			if p.Accessory != nil && !isTop {
				p.Accessory()
			}
			ui.Column().Key("stack").Role(ui.RoleRegion).Label(label).PassThrough(true).Style(s.Gap(8), s.Width(func() float32 {
				w := ctx.Size().Get().Width
				if w > 0 {
					return min(440, max(260, w-2*inset()))
				}
				return 440
			})).Children(func() {
				ui.For(func() []toastKey {
					store.changes.Get()
					keys := make([]toastKey, 0, len(store.items))
					for _, rec := range store.items {
						keys = append(keys, toastKey{rec.id, rec.revision})
					}
					return keys
				}, func(key toastKey) toastKey { return key }, func(key toastKey) {
					k.toastRow(ctx, store, key, p.CloseLabel, isTop, progressTick, changeHeld)
				})
			})
			if p.Accessory != nil && isTop {
				p.Accessory()
			}
		})
	})
}

func (k Kit) toastRow(ctx *ui.Context, store *ToastStore, key toastKey, defaultCloseLabel string, isTop bool, progressTick *ui.Signal[uint64], changeHeld func(toastKey, bool)) {
	read := func() toastRecord {
		if i := store.indexOf(key.id); i >= 0 && store.items[i].revision == key.revision {
			return store.items[i]
		}
		return toastRecord{}
	}
	initial := read()
	record := func() toastRecord {
		store.changes.Get()
		if current := read(); current.id != "" {
			return current
		}
		return initial
	}
	card := k.notification(func() NotificationProps {
		rec := record()
		closeLabel := rec.closeLabel
		if closeLabel == "" {
			closeLabel = defaultCloseLabel
		}
		return NotificationProps{
			Title: rec.title, TitleImage: rec.titleImage, Description: rec.description, Timestamp: rec.timestamp,
			Status: rec.status, Loading: rec.loading, Actions: rec.actions, NonDismissible: rec.nonDismissible,
			CloseLabel: closeLabel, ShowBar: rec.progress != nil || rec.duration != ToastPersistent,
			OnDismiss: func() {
				if read().id != "" {
					store.Dismiss(key.id)
				}
			},
			OnAction: func(i int) {
				current := read()
				if i < len(current.actions) && !current.actions[i].KeepOpen {
					store.Dismiss(key.id)
				}
			},
		}
	}, func() float32 {
		progressTick.Get()
		rec := record()
		if rec.progress != nil {
			return *rec.progress
		}
		if rec.resolvedDuration > 0 {
			return float32(rec.remaining) / float32(rec.resolvedDuration)
		}
		return 1
	})
	hover, focus := false, false
	card.OnHover(func(value bool) { hover = value; changeHeld(key, hover || focus) })
	ui.Watch(card.FocusWithin, func(value, _ bool) { focus = value; changeHeld(key, hover || focus) })
	ui.OnCleanup(func() { changeHeld(key, false) })
	if !ctx.Preferences().ReduceMotion {
		enterY, exitY := float32(12), float32(8)
		if isTop {
			enterY, exitY = -enterY, -exitY
		}
		card.Style(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 250 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 180 * time.Millisecond, ExitEase: ui.EaseOut, Position: true, Pose: true, Opacity: true}),
			s.Enter(s.Opacity(0), s.Y(enterY), s.Scale(.97), s.Blur(4)),
			s.Exit(s.Opacity(0), s.Y(exitY), s.Scale(.96), s.Blur(3)))
	}
}

func (store *ToastStore) advance(now time.Time, limit int, defaultDuration time.Duration, reduceMotion bool) time.Duration {
	var dismissed []toastRecord
	if len(store.items) > limit {
		cut := len(store.items) - limit
		dismissed = slices.Clone(store.items[:cut])
		clear(store.items[:cut])
		store.items = store.items[cut:]
	}
	kept := store.items[:0]
	var next time.Duration
	step := 33 * time.Millisecond
	if reduceMotion {
		step = 100 * time.Millisecond
	}
	for _, rec := range store.items {
		store.updateToastTime(&rec, defaultDuration, now)
		rec.lastTick = now
		if rec.resolvedDuration > 0 {
			if rec.remaining <= 0 {
				dismissed = append(dismissed, rec)
				continue
			}
			if !store.paused {
				delay := min(step, max(time.Millisecond, rec.remaining))
				if next == 0 || delay < next {
					next = delay
				}
			}
		}
		kept = append(kept, rec)
	}
	clear(store.items[len(kept):])
	store.items = kept
	if len(store.items) == 0 {
		store.paused = false
	}
	if len(dismissed) > 0 {
		store.changed()
	}
	for _, rec := range dismissed {
		if rec.onDismiss != nil {
			rec.onDismiss()
		}
	}
	return next
}

func (store *ToastStore) updateToastTime(rec *toastRecord, defaultDuration time.Duration, now time.Time) {
	if rec.lastTick.IsZero() {
		d := rec.duration
		if d == 0 {
			d = defaultDuration
		}
		if d > 0 {
			rec.resolvedDuration, rec.remaining = d, d
		}
	} else if rec.resolvedDuration > 0 && !store.paused {
		rec.remaining -= max(0, now.Sub(rec.lastTick))
	}
}

func normalizeToastPosition(pos NotificationPosition) NotificationPosition {
	switch pos {
	case PositionTopStart, "top-left":
		return PositionTopStart
	case PositionTopCenter:
		return PositionTopCenter
	case PositionTopEnd, "top-right":
		return PositionTopEnd
	case PositionBottomStart, "bottom-left":
		return PositionBottomStart
	case PositionBottomCenter:
		return PositionBottomCenter
	case PositionBottomEnd, "bottom-right", "":
		return PositionBottomEnd
	default:
		panic("boardui: unknown toast position " + string(pos))
	}
}

func (k Kit) notificationStatusColors(status NotificationStatus) (bg, fg s.Color) {
	switch status {
	case StatusNeutral, "":
		return k.Color("background-tertiary-default"), k.Color("text-secondary")
	case StatusInformation:
		return k.Color("notification-information-background"), k.Color("notification-information-foreground")
	case StatusSuccess:
		return k.Color("notification-success-background"), k.Color("notification-success-foreground")
	case StatusWarning:
		return k.Color("status-yellow-background"), k.Color("status-yellow-text")
	case StatusError:
		return k.Color("notification-error-background"), k.Color("notification-error-foreground")
	default:
		panic("boardui: unknown notification status " + string(status))
	}
}

// Official Remix Icon 4.9.0 filled glyphs used by BoardUI Notification/Toast
// (RiNotification3Fill, RiInformationFill, RiCheckboxCircleFill, RiAlertFill, RiErrorWarningFill).
var notificationIconSources = map[NotificationStatus]string{
	StatusNeutral:     `<svg viewBox="0 0 24 24" fill="currentColor" xmlns="http://www.w3.org/2000/svg"><path d="M20 17H22V19H2V17H4V10C4 5.58172 7.58172 2 12 2C16.4183 2 20 5.58172 20 10V17ZM9 21H15V23H9V21Z"/></svg>`,
	StatusInformation: `<svg viewBox="0 0 24 24" fill="currentColor" xmlns="http://www.w3.org/2000/svg"><path d="M12 22C6.47715 22 2 17.5228 2 12C2 6.47715 6.47715 2 12 2C17.5228 2 22 6.47715 22 12C22 17.5228 17.5228 22 12 22ZM11 11V17H13V11H11ZM11 7V9H13V7H11Z"/></svg>`,
	StatusSuccess:     `<svg viewBox="0 0 24 24" fill="currentColor" xmlns="http://www.w3.org/2000/svg"><path d="M12 22C17.5228 22 22 17.5228 22 12C22 6.47715 17.5228 2 12 2C6.47715 2 2 6.47715 2 12C2 17.5228 6.47715 22 12 22ZM17.4571 9.45711L11 15.9142L6.79289 11.7071L8.20711 10.2929L11 13.0858L16.0429 8.04289L17.4571 9.45711Z"/></svg>`,
	StatusWarning:     `<svg viewBox="0 0 24 24" fill="currentColor" xmlns="http://www.w3.org/2000/svg"><path d="M12.8659 3.00017L22.3922 19.5002C22.6684 19.9785 22.5045 20.5901 22.0262 20.8662C21.8742 20.954 21.7017 21.0002 21.5262 21.0002H2.47363C1.92135 21.0002 1.47363 20.5525 1.47363 20.0002C1.47363 19.8246 1.51984 19.6522 1.60761 19.5002L11.1339 3.00017C11.41 2.52187 12.0216 2.358 12.4999 2.63414C12.6519 2.72191 12.7782 2.84815 12.8659 3.00017ZM10.9999 16.0002V18.0002H12.9999V16.0002H10.9999ZM10.9999 9.00017V14.0002H12.9999V9.00017H10.9999Z"/></svg>`,
	StatusError:       `<svg viewBox="0 0 24 24" fill="currentColor" xmlns="http://www.w3.org/2000/svg"><path d="M12 22C6.47715 22 2 17.5228 2 12C2 6.47715 6.47715 2 12 2C17.5228 2 22 6.47715 22 12C22 17.5228 17.5228 22 12 22ZM11 15V17H13V15H11ZM11 7V13H13V7H11Z"/></svg>`,
}

var (
	notificationIconOnce  sync.Once
	notificationIconCache map[NotificationStatus]*ui.SVG
)

func notificationIconSVG(status NotificationStatus) *ui.SVG {
	notificationIconOnce.Do(func() {
		notificationIconCache = make(map[NotificationStatus]*ui.SVG, len(notificationIconSources))
		for st, src := range notificationIconSources {
			svg, err := ui.ParseSVG([]byte(src))
			if err != nil {
				panic(fmt.Sprintf("boardui: notification icon %s: %v", st, err))
			}
			notificationIconCache[st] = svg
		}
	})
	if svg, ok := notificationIconCache[status]; ok {
		return svg
	}
	return notificationIconCache[StatusNeutral]
}
