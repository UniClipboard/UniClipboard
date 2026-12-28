//go:build !unic_client

package setupflow

import (
	"context"
	"errors"
	"sync"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/internal/v1migration"
)

// Host posts worker results in order to the role's serial owner. The guide
// reports grants and dismissals on that same owner.
type Host struct {
	Post          func(func())
	Publish       func(desktopmodel.SetupState)
	Enter         func(discardPending bool)
	DefaultSource func() (string, error)
	PickSource    func(current string) (string, error)
	ReadSecret    func(context.Context, string, string) ([]byte, error)
	CheckAccess   func() bool
	OpenGuide     func(onGranted, onClosed func()) (func(), error)
	FocusHost     func()
}

// Session owns one first-install or later-migration flow. Only the role
// owner mutates its state. Neither detection nor migration needs a renderer.
type Session struct {
	flow           *Flow
	host           Host
	state          desktopmodel.SetupState
	migrationOnly  bool
	cancel         context.CancelFunc
	closeAfter     func()
	closed         bool
	closeGuide     func()
	guideGen       uint64
	pendingDiscard bool
}

func NewSession(flow *Flow, migrationOnly bool, host Host) *Session {
	s := &Session{flow: flow, migrationOnly: migrationOnly, host: host}
	s.state.Stage = "welcome"
	s.state.Source = flow.State().Source
	if s.state.Source != "" || migrationOnly || flow.MigrationPending() {
		s.state.Stage = "confirm"
	}
	return s
}

func (s *Session) State() desktopmodel.SetupState { return s.state }

func (s *Session) publish() {
	if !s.closed && s.host.Publish != nil {
		s.host.Publish(s.state)
	}
}

// DetectSource starts the initial read at role startup, before mount.
func (s *Session) DetectSource() { s.detect(s.state.Source) }
func (s *Session) Redetect()     { s.detect("") }

func (s *Session) detect(source string) {
	if s.closed || s.state.Detecting || s.state.Entering || s.cancel != nil {
		return
	}
	s.state.Detecting, s.state.Problem = true, desktopmodel.SetupOK
	s.publish()
	find, post := s.host.DefaultSource, s.host.Post
	go func() {
		var err error
		if source == "" {
			source, err = find()
		}
		found := false
		if err == nil {
			found, err = Detect(source)
		}
		post(func() { s.detected(source, found, err) })
	}()
}

func (s *Session) detected(source string, found bool, err error) {
	if s.closed || !s.state.Detecting {
		return
	}
	s.state.Detecting, s.state.Source, s.state.Found = false, source, found
	if s.state.Stage != "accessibility" && !s.state.Entering {
		if err != nil {
			s.state.Problem = desktopmodel.SetupDetectFailed
			if s.state.Stage != "welcome" {
				s.state.Stage = "invalid"
			}
		} else if s.state.Stage != "welcome" && !found {
			s.state.Stage, s.state.Problem = "invalid", desktopmodel.SetupSourceMissing
		}
		if s.state.PendingStart {
			s.state.PendingStart = false
			s.Begin()
			return
		}
	}
	s.publish()
}

func (s *Session) Begin() {
	if s.closed || s.state.Entering || s.state.Stage != "welcome" {
		return
	}
	switch {
	case s.state.Detecting:
		s.state.PendingStart = true
	case s.state.Found:
		s.state.MigrationPromptOpen = true
	default:
		s.enterApp(false)
		return
	}
	s.publish()
}

func (s *Session) ConfirmMigration() {
	if s.closed || s.state.Entering || !s.state.MigrationPromptOpen {
		return
	}
	s.state.MigrationPromptOpen = false
	s.state.Stage = "confirm"
	if err := s.flow.SelectSource(s.state.Source); err != nil {
		s.state.Stage, s.state.Problem = "invalid", desktopmodel.SetupSaveFailed
	}
	s.publish()
}

func (s *Session) SkipMigration() {
	if !s.state.MigrationPromptOpen {
		return
	}
	s.state.MigrationPromptOpen = false
	s.enterApp(true)
}

func (s *Session) DismissMigrationPrompt() {
	s.state.MigrationPromptOpen = false
	s.publish()
}

func (s *Session) Enter() {
	if s.state.Stage == "accessibility" {
		s.enterApp(s.pendingDiscard)
		return
	}
	s.enterApp(s.state.Stage != "complete")
}

func (s *Session) enterApp(discardPending bool) {
	if s.closed || s.cancel != nil || s.state.Entering {
		return
	}
	s.state.Problem = desktopmodel.SetupOK
	if s.state.Stage != "accessibility" && !s.migrationOnly && s.host.CheckAccess != nil && !s.host.CheckAccess() {
		s.pendingDiscard = discardPending
		s.state.Stage = "accessibility"
		s.state.AccessibilityGranted = false
		s.state.AccessibilityGuiding = false
		s.publish()
		return
	}
	s.dismissGuide()
	s.state.Entering = true
	s.publish()
	s.host.Enter(discardPending)
}

func (s *Session) EnterFailed() {
	s.state.Entering, s.state.Problem = false, desktopmodel.SetupEnterFailed
	s.publish()
}

func (s *Session) StartAccessibilityGuide() {
	if s.closed || s.state.Stage != "accessibility" || s.state.Entering || s.state.AccessibilityGranted {
		return
	}
	s.state.Problem = desktopmodel.SetupOK
	if s.host.CheckAccess != nil && s.host.CheckAccess() {
		s.state.AccessibilityGranted, s.state.AccessibilityDismissed = true, false
		s.publish()
		return
	}
	if s.host.OpenGuide == nil {
		return
	}
	s.dismissGuide()
	gen := s.guideGen
	closeFn, err := s.host.OpenGuide(func() { s.guideEvent(gen, true) }, func() { s.guideEvent(gen, false) })
	if err != nil {
		s.state.Problem = desktopmodel.SetupGuideFailed
		s.publish()
		return
	}
	s.closeGuide = closeFn
	s.state.AccessibilityGuiding, s.state.AccessibilityDismissed = true, false
	s.publish()
}

func (s *Session) guideEvent(gen uint64, granted bool) {
	if s.closed || s.guideGen != gen || s.state.Stage != "accessibility" || s.state.Entering {
		return
	}
	if !granted {
		s.closeGuide = nil
		s.guideGen++
		granted = s.state.AccessibilityGranted || s.host.CheckAccess != nil && s.host.CheckAccess()
	}
	s.state.AccessibilityGranted = granted
	s.state.AccessibilityGuiding = false
	s.state.AccessibilityDismissed = !granted
	s.publish()
	if s.host.FocusHost != nil {
		s.host.FocusHost()
	}
}

func (s *Session) dismissGuide() {
	s.guideGen++
	if s.closeGuide != nil {
		fn := s.closeGuide
		s.closeGuide = nil
		s.state.AccessibilityGuiding = false
		fn()
	}
}

func (s *Session) Pick() {
	if s.closed || s.cancel != nil || s.state.Detecting || s.state.Entering {
		return
	}
	selected, err := s.host.PickSource(s.state.Source)
	if s.closed {
		return
	}
	if err != nil {
		s.state.Problem = desktopmodel.SetupPickerFailed
		s.publish()
		return
	}
	if selected != "" {
		s.state.Stage = "confirm"
		s.detect(selected)
	}
}

// Start takes ownership of the optional passphrase. It never enters a state
// snapshot or a queued result, including on admission failure.
func (s *Session) Start(password []byte) {
	if s.closed || s.cancel != nil || s.state.Entering || s.state.Detecting {
		clear(password)
		return
	}
	s.state.Problem = desktopmodel.SetupOK
	if err := s.flow.SelectSource(s.state.Source); err != nil {
		clear(password)
		s.state.Stage, s.state.Problem = "invalid", desktopmodel.SetupSourceInvalid
		s.publish()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.state.Stage = cancel, "credentials"
	s.state.Report, s.state.Progress = desktopmodel.MigrationReport{}, desktopmodel.MigrationProgress{}
	s.publish()

	flow, readSecret, post := s.flow, s.host.ReadSecret, s.host.Post
	progress := s.progressReporter(post)
	go func() {
		defer cancel()
		report, err := flow.Run(ctx, password, func(service, account string) ([]byte, error) {
			return readSecret(ctx, service, account)
		}, progress)
		clear(password)
		if ctx.Err() != nil {
			report.Status, err = "cancelled", ctx.Err()
		}
		post(func() { s.completed(report, err) })
	}()
}

// A long import can report each record. Keep only its latest progress while
// one owner callback is pending. Completion always gets its own callback.
func (s *Session) progressReporter(post func(func())) func(v1migration.Progress) {
	var mu sync.Mutex
	var latest v1migration.Progress
	var pending bool
	deliver := func() {
		mu.Lock()
		p := latest
		pending = false
		mu.Unlock()
		if s.cancel == nil {
			return
		}
		s.state.Progress = desktopmodel.MigrationProgress(p)
		if s.state.Stage != "stopping" {
			s.state.Stage = p.Stage
		}
		s.publish()
	}
	return func(p v1migration.Progress) {
		mu.Lock()
		latest = p
		enqueue := !pending
		pending = true
		mu.Unlock()
		if enqueue {
			post(deliver)
		}
	}
}

func (s *Session) completed(r v1migration.Report, err error) {
	s.cancel = nil
	s.state.Report = desktopmodel.MigrationReport{
		Imported: r.Imported, Skipped: r.Skipped, Verified: r.Verified,
		Failed: r.Failed, MissingParts: r.MissingParts, VerificationFailed: r.VerificationFailed,
		ColorFailures: r.ColorFailures, ColorsMissing: r.ColorsMissing, PreferenceFailures: r.PreferenceFailures,
	}
	s.state.Stage = r.Status
	switch {
	case errors.Is(err, v1migration.ErrUnlock):
		s.state.Stage, s.state.Problem = "password", desktopmodel.SetupUnlockFailed
	case errors.Is(err, ErrTargetBusy):
		s.state.Stage = "conflict"
	case err != nil && !errors.Is(err, context.Canceled):
		s.state.Stage, s.state.Problem = "failed", desktopmodel.SetupMigrationFailed
	}
	s.publish()
	if done := s.closeAfter; done != nil {
		s.closed, s.closeAfter = true, nil
		done()
	}
}

func (s *Session) Stop() {
	if s.cancel != nil {
		s.state.Stage = "stopping"
		s.cancel()
		s.publish()
	}
}

// RequestClose keeps the host alive until migration releases storage.
func (s *Session) RequestClose(done func()) bool {
	s.dismissGuide()
	if s.cancel == nil {
		s.closed = true
		return true
	}
	s.closeAfter = done
	s.Stop()
	return false
}
