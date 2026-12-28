package setupui

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/preferences"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

// Screen retains the presentation and unsent passphrase for one setup window.
// The host can publish the first result before the window mounts.
type Screen struct {
	model                 Model
	actions               Actions
	revision              *ui.Signal[uint64]
	fields                Fields
	toasts                desktopkit.ToastStore
	leadingWindowControls func()
	decorateRoot          func(ui.Element)
}

func New(language string) *Screen { return &Screen{model: Model{Language: language}} }

// Bind supplies the role's actions once. Remove the unsent text from both
// editor representations before handing off the owned bytes.
func (s *Screen) Bind(actions Actions, start func([]byte)) {
	actions.Start = func() {
		s.fields.clear()
		start(nil)
	}
	actions.Unlock = func() {
		password := []byte(s.fields.Passphrase)
		s.fields.clear()
		start(password)
	}
	s.actions = actions
}

func (s *Screen) ClearPassphrase() { s.fields.clear() }

func (s *Screen) SetWindowChrome(leading func(), decorate func(ui.Element)) {
	s.leadingWindowControls = leading
	s.decorateRoot = decorate
}

func (s *Screen) Appearance() (string, *boardui.ColorTheme) { return s.model.Language, s.model.Colors }

// SetShortcuts updates the examples when the watched settings change.
func (s *Screen) SetShortcuts(desktop preferences.Desktop) {
	if !keycap.Mac {
		return
	}
	hints := HintsFor(desktop, s.model.Language)
	if s.model.Shortcuts != hints {
		s.model.Shortcuts = hints
		s.invalidate()
	}
}

// HintsFor resolves the shortcuts shown by the setup renderer.
func HintsFor(desktop preferences.Desktop, language string) ShortcutHints {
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
		s.invalidate()
	}
}

func (s *Screen) SetColorTheme(theme *boardui.ColorTheme) {
	if s.model.Colors != theme {
		s.model.Colors = theme
		s.invalidate()
	}
}

func problemMessage(problem desktopmodel.SetupProblem) string {
	switch problem {
	case desktopmodel.SetupDetectFailed:
		return "无法检查 v1 数据。请重试或手动选择目录。"
	case desktopmodel.SetupSourceMissing:
		return "未发现 v1 数据。请选择其他目录。"
	case desktopmodel.SetupSourceInvalid:
		return "这个目录不是受支持的 v1 数据目录。请选择其他目录。"
	case desktopmodel.SetupSaveFailed:
		return "无法保存引导状态。请检查数据目录权限，然后重试。"
	case desktopmodel.SetupPickerFailed:
		return "无法打开目录选择窗口。请重试。"
	case desktopmodel.SetupUnlockFailed:
		return "无法解锁旧数据。请核对 v1 口令后重试。"
	case desktopmodel.SetupMigrationFailed:
		return "迁移未完成。请检查数据目录、可用磁盘空间和访问权限，然后重试。"
	case desktopmodel.SetupGuideFailed:
		return "无法打开系统设置，请重试。"
	case desktopmodel.SetupEnterFailed:
		return "无法启动应用。请检查数据目录和后台服务，然后重试。"
	}
	return ""
}

func (s *Screen) Present(state desktopmodel.SetupState) {
	m := &s.model
	if state.Entering || state.Stage == "accessibility" {
		s.fields.clear()
	}
	if state.AccessibilityGranted || state.AccessibilityGuiding {
		s.toasts.Dismiss("setup-a11y-not-enabled")
	} else if state.AccessibilityDismissed && !m.AccessibilityDismissed {
		s.toasts.Info(i18n.Translate(m.Language, "尚未开启辅助功能，可点击重新开启。"), desktopkit.ToastOptions{ID: "setup-a11y-not-enabled"})
	}
	m.Stage, m.Source, m.Error = state.Stage, state.Source, problemMessage(state.Problem)
	m.Detecting, m.Found, m.PendingStart, m.Entering = state.Detecting, state.Found, state.PendingStart, state.Entering
	m.MigrationPromptOpen = state.MigrationPromptOpen
	m.AccessibilityGranted, m.AccessibilityGuiding, m.AccessibilityDismissed = state.AccessibilityGranted, state.AccessibilityGuiding, state.AccessibilityDismissed
	m.Progress, m.Report = state.Progress, state.Report
	switch state.Problem {
	case desktopmodel.SetupGuideFailed:
		s.toasts.Dismiss("setup-a11y-not-enabled")
		s.toasts.Error(i18n.Translate(m.Language, m.Error), desktopkit.ToastOptions{ID: "setup-a11y-error"})
	case desktopmodel.SetupPickerFailed, desktopmodel.SetupMigrationFailed, desktopmodel.SetupEnterFailed:
		s.toasts.Error(i18n.Translate(m.Language, m.Error), desktopkit.ToastOptions{ID: "setup-error"})
	}
	s.invalidate()
}

func (s *Screen) invalidate() {
	if s.revision != nil {
		s.revision.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (s *Screen) View(windowControls func()) {
	revision := ui.NewSignal(uint64(0))
	s.revision = revision
	ui.OnCleanup(func() {
		if s.revision == revision {
			s.revision = nil
		}
	})
	render(func() Model {
		revision.Get()
		model := s.model
		model.Toasts = &s.toasts
		model.WindowControls = windowControls
		model.LeadingWindowControls = s.leadingWindowControls
		model.DecorateRoot = s.decorateRoot
		return model
	}, &s.fields, s.actions)
}
