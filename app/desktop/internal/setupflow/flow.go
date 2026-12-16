// Package setupflow owns first-install persistence and offline v1 migration.
// It has no graphical dependency and never starts a service or clipboard adapter.
package setupflow

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/climigration"
	"github.com/uniclipboard/unic/internal/servicelaunch"
	"github.com/uniclipboard/unic/internal/v1migration"
)

var ErrTargetBusy = errors.New("migration target is in use")
var ErrSetupRequired = errors.New("profile setup is required; run unic-desktop or unic init to initialize")
var ErrMigrationPending = errors.New("v1 migration is pending; run unic-desktop or unic migrate to finish migration")

// CheckAdmission checks whether target is initialized and ready for standalone
// Desktop activation (such as unic-desktop --quick-panel) without creating
// directories or writing marker files.
func CheckAdmission(target string) error {
	target, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	st, err := os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		return ErrSetupRequired
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("invalid profile directory")
	}
	profile, err := climigration.Profile(target)
	if err != nil {
		return err
	}
	_, exists, err := readDesktopState(target)
	if err != nil {
		return err
	}
	if profile.ResumeDesktop {
		return ErrMigrationPending
	}
	if profile.Ready() {
		return nil
	}
	if profile.Status == "pending" {
		return ErrMigrationPending
	}
	if exists {
		return ErrSetupRequired
	}
	if dbStat, dbErr := os.Stat(filepath.Join(target, "unic.db")); dbErr == nil {
		if !dbStat.Mode().IsRegular() || dbStat.Size() == 0 {
			return errors.New("invalid existing v2 database")
		}
		// A writer publishes first-import intent before creating the database.
		// Recheck after finding storage to cover that transition.
		profile, err := climigration.Profile(target)
		if err != nil {
			return err
		}
		if profile.ResumeDesktop || profile.Status == "pending" && !profile.Ready() {
			return ErrMigrationPending
		}
		return nil
	} else if !errors.Is(dbErr, os.ErrNotExist) {
		return dbErr
	}
	return ErrSetupRequired
}

// State contains navigation intent only. Secrets and migration records stay out.
type State struct {
	Complete                        bool     `json:"complete,omitempty"` // Legacy Desktop setup receipt.
	Source                          string   `json:"source,omitempty"`
	DismissedAnnouncements          []string `json:"dismissed_announcements,omitempty"`
	DismissedLightweightClosePrompt bool     `json:"dismissed_lightweight_close_prompt,omitempty"`
}

type Flow struct {
	mu      sync.Mutex
	target  string
	state   State
	profile climigration.State
}

func readDesktopState(target string) (State, bool, error) {
	var state State
	raw, err := os.ReadFile(filepath.Join(target, climigration.DesktopFilename))
	if errors.Is(err, os.ErrNotExist) {
		return state, false, nil
	}
	if err != nil {
		return state, false, err
	}
	if err = json.Unmarshal(raw, &state); err != nil {
		return state, false, errors.New("invalid desktop setup state")
	}
	return state, true, nil
}

// Open loads shared setup and the Desktop's navigation preferences. Preserve
// the established Desktop database convention only when both receipts are absent.
func Open(target string) (*Flow, error) {
	target, err := filepath.Abs(target)
	if err != nil {
		return nil, err
	}
	state, exists, err := readDesktopState(target)
	if err != nil {
		return nil, err
	}
	profile, err := climigration.Profile(target)
	if err != nil {
		return nil, err
	}
	f := &Flow{target: target, state: state, profile: profile}
	if profile.Status == "pending" && profile.Source != "" {
		f.state.Source = profile.Source
	}
	if exists || profile.Status != "" {
		return f, nil
	}
	if st, err := os.Stat(filepath.Join(target, "unic.db")); err == nil {
		if !st.Mode().IsRegular() || st.Size() == 0 {
			return nil, errors.New("invalid existing v2 database")
		}
		profile, err = climigration.Profile(target)
		if err != nil {
			return nil, err
		}
		if profile.Status != "" {
			f.profile = profile
			f.state.Source = profile.Source
			return f, nil
		}
		f.state.Complete = true
		f.profile = climigration.State{Status: "complete", Outcome: "fresh"}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err = f.save(); err != nil {
		return nil, err
	}
	return f, nil
}

func (f *Flow) path() string { return filepath.Join(f.target, climigration.DesktopFilename) }
func (f *Flow) State() State {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.state
	st.DismissedAnnouncements = slices.Clone(f.state.DismissedAnnouncements)
	return st
}
func (f *Flow) Required() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.profile.Ready() || f.profile.ResumeDesktop
}

func (f *Flow) MigrationPending() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.profile.Status == "pending"
}

func (f *Flow) SelectSource(source string) error {
	found, err := Detect(source)
	if err != nil {
		return err
	}
	if !found {
		return v1migration.ErrFormat
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	next := f.state
	next.Source = source
	return f.update(next)
}
func (f *Flow) Complete(ctx context.Context, discardPending bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	unlock, err := servicelaunch.LockContext(ctx, f.target)
	if err != nil {
		return err
	}
	defer unlock()
	profile, err := climigration.Profile(f.target)
	if err != nil {
		return err
	}
	if profile.Status == "pending" && (!discardPending || f.profile.Status != "pending") {
		return ErrMigrationPending
	}
	if !profile.Ready() || profile.Status == "pending" && profile.ResumeDesktop {
		if err = climigration.Complete(f.target, "fresh"); err != nil {
			return err
		}
		profile = climigration.State{Status: "complete", Outcome: "fresh"}
	}
	f.profile = profile
	return nil
}

const maxDismissedAnnouncements = 200

// DismissAnnouncement records a remote FlareRelease announcement ID as dismissed
// for this profile so it does not reappear in the sidebar across launches.
func (f *Flow) DismissAnnouncement(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if slices.Contains(f.state.DismissedAnnouncements, id) {
		return nil
	}
	next := f.state
	ids := append(slices.Clone(f.state.DismissedAnnouncements), id)
	if len(ids) > maxDismissedAnnouncements {
		ids = ids[len(ids)-maxDismissedAnnouncements:]
	}
	next.DismissedAnnouncements = ids
	return f.update(next)
}

// DismissLightweightClosePrompt records that the user opted out of future
// lightweight-mode window-close confirmation dialogs for this profile.
func (f *Flow) DismissLightweightClosePrompt() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state.DismissedLightweightClosePrompt {
		return nil
	}
	next := f.state
	next.DismissedLightweightClosePrompt = true
	return f.update(next)
}

// BeginMigration persists pending intent for a later import before the host
// opens the migration screen. Cancellation or process exit must not lose it.
// The host first stops and waits for its normal runtime.
func (f *Flow) BeginMigration(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	unlock, err := servicelaunch.LockContext(ctx, f.target)
	if err != nil {
		return err
	}
	defer unlock()
	profile, err := climigration.Profile(f.target)
	if err != nil {
		return err
	}
	if profile.Status != "pending" {
		profile = climigration.State{Status: "pending", Initialized: profile.Ready(), Outcome: profile.Outcome, Source: f.state.Source}
	}
	profile.ResumeDesktop = true
	if err = climigration.Write(f.target, profile); err != nil {
		return err
	}
	f.profile = profile
	return nil
}

func (f *Flow) update(next State) error {
	previous := f.state
	f.state = next
	if err := f.save(); err != nil {
		f.state = previous
		return err
	}
	return nil
}
func (f *Flow) save() error {
	if err := os.MkdirAll(f.target, 0700); err != nil {
		return err
	}
	raw, err := json.Marshal(f.state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(f.target, ".desktop-setup-*")
	if err != nil {
		return err
	}
	// A successful rename already removed the temporary pathname.
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(append(raw, '\n'))
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), f.path())
}

// Detect checks only public directory structure, never credentials or history.
// Missing directories are not errors. A present but invalid profile is an error.
func Detect(source string) (bool, error) {
	st, err := os.Stat(source)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !st.IsDir() {
		return false, v1migration.ErrFormat
	}
	slot, err := os.Stat(filepath.Join(source, "vault", "keyslot.json"))
	if err != nil {
		return false, v1migration.ErrFormat
	}
	if !slot.Mode().IsRegular() {
		return false, v1migration.ErrFormat
	}
	return true, nil
}

// Run is synchronous. The host cancels and waits for it before starting normal
// activity or exiting. A supplied SecretReader is the legacy credential adapter.
func (f *Flow) Run(ctx context.Context, password []byte, secrets v1migration.SecretReader, progress func(v1migration.Progress)) (v1migration.Report, error) {
	failed := v1migration.Report{Status: "failed"}
	if err := ctx.Err(); err != nil {
		failed.Status = "cancelled"
		return failed, err
	}
	sourceDir := f.State().Source
	fingerprint, err := climigration.ValidateSource(sourceDir, f.target, false)
	if err != nil {
		return failed, err
	}
	// Check an existing target before prompting for credentials. The common
	// importer checks exclusive ownership again after unlock.
	if _, err = os.Stat(filepath.Join(f.target, "unic.db")); err == nil {
		probe, err := engine.New(ctx, engine.Options{DataDir: f.target, MigrationMode: true})
		if err != nil {
			return failed, desktopImportError(err)
		}
		if err = probe.Close(context.Background()); err != nil {
			return failed, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return failed, err
	}
	service := "UniClipboard"
	if profile, err := climigration.Profile(f.target); err == nil && profile.Status == "pending" && profile.SourceService != "" {
		service = profile.SourceService
	}
	source, err := v1migration.Open(ctx, sourceDir, service, password, secrets)
	if err != nil {
		return failed, err
	}
	defer func() { _ = source.Close() }()
	report, err := climigration.Import(ctx, source, sourceDir, service, fingerprint, v1migration.RunOptions{Target: f.target, Progress: progress}, nil)
	if errors.Is(err, context.Canceled) {
		report.Status = "cancelled"
	} else if err != nil && report.Status == "" {
		report.Status = "failed"
	}
	return report, desktopImportError(err)
}

func desktopImportError(err error) error {
	var ee *engine.Error
	if errors.As(err, &ee) && ee.Code == engineapi.CodeInUse {
		return ErrTargetBusy
	}
	return err
}
