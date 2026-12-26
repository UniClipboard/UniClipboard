package setupui

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/v1migration"
)

type completion struct {
	report v1migration.Report
	err    error
}

// AccessibilityHooks connects optional macOS Accessibility permission guidance
// to the Setup flow. Leave unset on platforms that do not require Accessibility
// permission.
type AccessibilityHooks struct {
	Check     func() bool
	OpenGuide func(language string, colors *boardui.ColorTheme, onGranted, onClosed func()) (func(), error)
	FocusHost func()
}

type a11yEventKind uint8

const (
	a11yGranted a11yEventKind = iota + 1
	a11yClosed
)

type a11yEvent struct {
	kind a11yEventKind
	gen  uint64
}

// Screen owns view-thread state. Workers publish bounded updates; they never
// mutate a view model or run application lifecycle actions.
type Screen struct {
	flow                  *setupflow.Flow
	model                 Model
	revision              *ui.Signal[uint64]
	waker                 atomic.Pointer[func()]
	fields                Fields
	toasts                desktopkit.ToastStore
	enter                 func(bool)
	cancel                context.CancelFunc
	results               chan completion
	progress              chan v1migration.Progress
	detections            chan detection
	a11yEvents            chan a11yEvent
	a11y                  AccessibilityHooks
	closeGuide            func()
	guideGen              uint64
	pendingDiscard        bool
	closeAfter            func()
	leadingWindowControls func()
	decorateRoot          func(ui.Element)
}

// SetAccessibilityHooks configures optional macOS Accessibility permission
// guidance shown before entering the main Desktop application.
func (s *Screen) SetAccessibilityHooks(hooks AccessibilityHooks) {
	s.a11y = hooks
}

// SetWindowChrome configures optional leading caption controls and root corner/border framing.
func (s *Screen) SetWindowChrome(leading func(), decorate func(ui.Element)) {
	s.leadingWindowControls = leading
	s.decorateRoot = decorate
}

type detection struct {
	source string
	found  bool
	err    error
}

func New(flow *setupflow.Flow, language string, migrationOnly bool, enter func(bool)) *Screen {
	s := &Screen{
		flow:       flow,
		model:      Model{Stage: "welcome", Language: language, MigrationOnly: migrationOnly},
		enter:      enter,
		results:    make(chan completion, 1),
		progress:   make(chan v1migration.Progress, 1),
		detections: make(chan detection, 1),
		a11yEvents: make(chan a11yEvent, 4),
	}
	if source := flow.State().Source; source != "" {
		s.model.Source, s.model.Stage = source, "confirm"
	} else if migrationOnly || flow.MigrationPending() {
		s.model.Stage = "confirm"
	}
	s.detect(s.model.Source)
	return s
}
func (s *Screen) detect(source string) {
	if s.model.Detecting {
		return
	}
	s.model.Detecting, s.model.Error = true, ""
	go func() {
		var err error
		if source == "" {
			source, err = defaultSourceDirectory()
		}
		found := false
		if err == nil {
			found, err = setupflow.Detect(source)
		}
		s.detections <- detection{source, found, err}
		s.wake()
	}()
}
func (s *Screen) begin() {
	if s.model.Entering {
		return
	}
	if s.model.Detecting {
		s.model.PendingStart = true
		return
	}
	if s.model.Found {
		s.model.MigrationPromptOpen = true
		return
	}
	s.enterApp(false)
}

func (s *Screen) confirmMigration() {
	if s.model.Entering {
		return
	}
	s.model.MigrationPromptOpen = false
	s.model.Stage = "confirm"
	if err := s.flow.SelectSource(s.model.Source); err != nil {
		s.model.Stage, s.model.Error = "invalid", "无法保存引导状态。请检查数据目录权限，然后重试。"
	}
}

func (s *Screen) skipMigration() {
	s.model.MigrationPromptOpen = false
	s.enterApp(true)
}

func (s *Screen) dismissMigrationPrompt() {
	s.model.MigrationPromptOpen = false
}
func (s *Screen) enterApp(discardPending bool) {
	if s.cancel != nil || s.model.Entering {
		return
	}
	if s.model.Stage != "accessibility" && !s.model.MigrationOnly && s.a11y.Check != nil && !s.a11y.Check() {
		s.pendingDiscard = discardPending
		s.fields.clear()
		s.model.Stage = "accessibility"
		s.model.AccessibilityGranted = false
		s.model.AccessibilityGuiding = false
		s.model.Error = ""
		return
	}
	s.finishEnter(discardPending)
}

func (s *Screen) finishEnter(discardPending bool) {
	if s.cancel != nil || s.model.Entering {
		return
	}
	s.dismissGuide()
	s.fields.clear()
	s.model.Entering, s.model.Error = true, ""
	s.enter(discardPending)
}

func (s *Screen) startAccessibilityGuide() {
	if s.model.Entering || s.model.AccessibilityGranted {
		return
	}
	if s.a11y.Check != nil && s.a11y.Check() {
		s.model.AccessibilityGranted = true
		s.model.AccessibilityDismissed = false
		return
	}
	if s.a11y.OpenGuide == nil {
		return
	}
	// Replace any lingering guide session cleanly so the user can always retry.
	s.guideGen++
	gen := s.guideGen
	s.dismissGuide()
	s.toasts.Dismiss("setup-a11y-not-enabled")
	closeFn, err := s.a11y.OpenGuide(s.model.Language, s.model.Colors, func() {
		select {
		case s.a11yEvents <- a11yEvent{kind: a11yGranted, gen: gen}:
			s.wake()
		default:
		}
	}, func() {
		select {
		case s.a11yEvents <- a11yEvent{kind: a11yClosed, gen: gen}:
			s.wake()
		default:
		}
	})
	if err != nil {
		s.toasts.Error(i18n.Translate(s.model.Language, "无法打开系统设置，请重试。"), desktopkit.ToastOptions{ID: "setup-a11y-error"})
		return
	}
	s.closeGuide = closeFn
	s.model.AccessibilityGuiding = true
	s.model.AccessibilityDismissed = false
}

func (s *Screen) skipAccessibility() {
	s.finishEnter(s.pendingDiscard)
}

func (s *Screen) dismissGuide() {
	if s.closeGuide != nil {
		fn := s.closeGuide
		s.closeGuide = nil
		s.model.AccessibilityGuiding = false
		fn()
	}
}

// SetShortcuts updates the examples when the watched settings change.
func (s *Screen) SetShortcuts(desktop config.Desktop) {
	if !keycap.Mac {
		return
	}
	hints := HintsFor(desktop, s.model.Language)
	if s.model.Shortcuts != hints {
		s.model.Shortcuts = hints
		s.publish()
	}
}

// HintsFor resolves the shortcuts shown by the setup renderer.
func HintsFor(desktop config.Desktop, language string) ShortcutHints {
	tr := func(label string) string { return i18n.Translate(language, label) }
	hints := ShortcutHints{
		Panel:  keycap.PanelHint(&desktop, tr),
		Next:   keycap.First(desktop.Shortcuts, desktopkeys.StackNext),
		Paste:  keycap.First(desktop.Shortcuts, desktopkeys.StackPaste),
		Accept: keycap.First(desktopkeys.ResolvePanelDefaults(desktop.Shortcuts), desktopkeys.PanelPaste),
	}
	if desktop.Stack.InterceptPasteOrDefault() {
		hints.Paste = "⌘V"
	}
	return hints
}

func (s *Screen) SetLanguage(language string) {
	if s.model.Language != language {
		s.model.Language = language
		s.publish()
	}
}
func (s *Screen) EnterFailed(message string) {
	defer s.publish()
	s.model.Entering, s.model.Error = false, message
	if message != "" {
		s.toasts.Error(i18n.Translate(s.model.Language, message), desktopkit.ToastOptions{ID: "setup-error"})
	}
}
func (s *Screen) pick() {
	if s.cancel != nil || s.model.Detecting || s.model.Entering {
		return
	}
	selected, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: i18n.Translate(s.model.Language, "选择 v1 数据目录"), Directory: true, DefaultPath: s.model.Source})
	if err != nil {
		s.model.Error = "无法打开目录选择窗口。请重试。"
		s.toasts.Error(i18n.Translate(s.model.Language, s.model.Error), desktopkit.ToastOptions{ID: "setup-error"})
		return
	}
	if len(selected) > 0 {
		s.model.Stage = "confirm"
		s.detect(selected[0])
	}
}
func (s *Screen) start(password []byte) {
	if s.cancel != nil || s.model.Entering {
		clear(password)
		return
	}
	s.fields.clear()
	s.model.Error = ""
	if err := s.flow.SelectSource(s.model.Source); err != nil {
		clear(password)
		s.model.Stage, s.model.Error = "invalid", "这个目录不是受支持的 v1 数据目录。请选择其他目录。"
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.model.Stage = cancel, "credentials"
	s.model.Report, s.model.Progress = v1migration.Report{}, v1migration.Progress{}
	go func() {
		defer clear(password)
		defer cancel()
		report, err := s.flow.Run(ctx, password, func(service, account string) ([]byte, error) { return readSourceSecret(ctx, service, account) }, func(p v1migration.Progress) {
			select {
			case <-s.progress:
			default:
			}
			s.progress <- p
			s.wake()
		})
		if ctx.Err() != nil {
			report.Status, err = "cancelled", ctx.Err()
		}
		s.results <- completion{report, err}
		s.wake()
	}()
}
func (s *Screen) stop() {
	if s.cancel != nil {
		s.model.Stage = "stopping"
		s.cancel()
	}
}

// RequestClose preserves pending setup and waits for migration to release all
// storage resources before the host exits. The host keeps the window alive.
func (s *Screen) RequestClose(done func()) bool {
	defer s.publish()
	s.fields.clear()
	s.dismissGuide()
	if s.cancel == nil {
		return true
	}
	s.closeAfter = done
	s.stop()
	return false
}
func (s *Screen) wake() {
	if wake := s.waker.Load(); wake != nil {
		(*wake)()
	}
}

func (s *Screen) publish() {
	if s.revision != nil {
		s.revision.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (s *Screen) View(windowControls func()) {
	c := ui.Current()
	revision := ui.NewSignal(uint64(0))
	s.revision = revision
	var posted atomic.Bool
	wake := func() {
		if !posted.CompareAndSwap(false, true) {
			return
		}
		c.Post(func() {
			posted.Store(false)
			if s.revision == revision {
				s.poll()
			}
		})
	}
	s.waker.Store(&wake)
	ui.OnCleanup(func() {
		s.waker.CompareAndSwap(&wake, nil)
		if s.revision == revision {
			s.revision = nil
		}
	})
	// The first detection may have completed before the window mounted.
	s.poll()

	live := func(action func()) func() {
		return func() {
			defer s.publish()
			action()
		}
	}
	render(func() Model {
		revision.Get()
		model := s.model
		model.Toasts = &s.toasts
		model.WindowControls = windowControls
		model.LeadingWindowControls = s.leadingWindowControls
		model.DecorateRoot = s.decorateRoot
		return model
	}, &s.fields, Actions{
		Begin: live(s.begin), Redetect: live(func() { s.detect("") }), Pick: live(s.pick),
		Start: live(func() { s.start(nil) }), Unlock: live(func() { s.start([]byte(s.fields.Passphrase)) }),
		Stop:                   live(s.stop),
		ConfirmMigration:       live(s.confirmMigration),
		SkipMigration:          live(s.skipMigration),
		DismissMigrationPrompt: live(s.dismissMigrationPrompt),
		Enter: live(func() {
			if s.model.Stage == "accessibility" {
				s.finishEnter(s.pendingDiscard)
				return
			}
			s.enterApp(s.model.Stage != "complete")
		}),
		StartAccessibilityGuide: live(s.startAccessibilityGuide),
		SkipAccessibility:       live(s.skipAccessibility),
	})
}
func (s *Screen) poll() {
	defer s.publish()
	select {
	case d := <-s.detections:
		s.model.Detecting, s.model.Source, s.model.Found = false, d.source, d.found
		if s.model.Stage == "accessibility" {
			break
		}
		if d.err != nil {
			s.model.Error = "无法检查 v1 数据。请重试或手动选择目录。"
			if s.model.Stage != "welcome" {
				s.model.Stage = "invalid"
			}
		} else if s.model.Stage != "welcome" && !d.found {
			s.model.Stage, s.model.Error = "invalid", "未发现 v1 数据。请选择其他目录。"
		}
		if s.model.PendingStart {
			s.model.PendingStart = false
			s.begin()
		}
	default:
	}
	select {
	case p := <-s.progress:
		s.model.Progress = p
		if s.cancel != nil && s.model.Stage != "stopping" {
			s.model.Stage = p.Stage
		}
	default:
	}
	select {
	case r := <-s.results:
		s.cancel = nil
		s.model.Report, s.model.Stage = r.report, r.report.Status
		if errors.Is(r.err, v1migration.ErrUnlock) {
			s.model.Stage, s.model.Error = "password", "无法解锁旧数据。请核对 v1 口令后重试。"
		} else if errors.Is(r.err, setupflow.ErrTargetBusy) {
			s.model.Stage = "conflict"
		} else if r.err != nil && !errors.Is(r.err, context.Canceled) {
			s.model.Stage, s.model.Error = "failed", "迁移未完成。请检查数据目录、可用磁盘空间和访问权限，然后重试。"
			s.toasts.Error(i18n.Translate(s.model.Language, s.model.Error), desktopkit.ToastOptions{ID: "setup-error"})
		}
		if s.closeAfter != nil {
			done := s.closeAfter
			s.closeAfter = nil
			done()
		}
	default:
	}
	for {
		select {
		case ev := <-s.a11yEvents:
			if ev.gen != s.guideGen {
				continue
			}
			switch ev.kind {
			case a11yGranted:
				s.model.AccessibilityGranted = true
				s.model.AccessibilityGuiding = false
				s.model.AccessibilityDismissed = false
				s.toasts.Dismiss("setup-a11y-not-enabled")
				if s.a11y.FocusHost != nil {
					s.a11y.FocusHost()
				}
			case a11yClosed:
				s.closeGuide = nil
				s.model.AccessibilityGuiding = false
				if !s.model.AccessibilityGranted && s.a11y.Check != nil && s.a11y.Check() {
					s.model.AccessibilityGranted = true
					s.model.AccessibilityDismissed = false
				} else if !s.model.AccessibilityGranted {
					s.model.AccessibilityDismissed = true
					s.toasts.Info(i18n.Translate(s.model.Language, "尚未开启辅助功能，可点击重新开启。"), desktopkit.ToastOptions{ID: "setup-a11y-not-enabled"})
				}
				if s.a11y.FocusHost != nil {
					s.a11y.FocusHost()
				}
			}
		default:
			return
		}
	}
}

// SetColorTheme selects code-defined setup colors on the view thread.
func (s *Screen) SetColorTheme(theme *boardui.ColorTheme) {
	if s.model.Colors != theme {
		s.model.Colors = theme
		s.publish()
	}
}
