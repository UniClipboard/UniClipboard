// Package setupflow combines Desktop setup persistence with offline v1 migration.
package setupflow

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/uniclipboard/unic/app/desktop/internal/setupstate"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/climigration"
	"github.com/uniclipboard/unic/internal/v1migration"
)

var ErrTargetBusy = errors.New("migration target is in use")
var ErrSetupRequired = setupstate.ErrSetupRequired
var ErrMigrationPending = setupstate.ErrMigrationPending

type State = setupstate.State

type Flow struct {
	*setupstate.Flow
}

func CheckAdmission(target string) error {
	return setupstate.CheckAdmission(target)
}

func Open(target string) (*Flow, error) {
	state, err := setupstate.Open(target)
	if err != nil {
		return nil, err
	}
	return &Flow{Flow: state}, nil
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
	return f.SetSource(source)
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
	fingerprint, err := climigration.ValidateSource(sourceDir, f.Target(), false)
	if err != nil {
		return failed, err
	}
	// Check an existing target before prompting for credentials. The common
	// importer checks exclusive ownership again after unlock.
	if _, err = os.Stat(filepath.Join(f.Target(), "unic.db")); err == nil {
		probe, err := engine.New(ctx, engine.Options{DataDir: f.Target(), MigrationMode: true})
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
	if profile, err := climigration.Profile(f.Target()); err == nil && profile.Status == "pending" && profile.SourceService != "" {
		service = profile.SourceService
	}
	source, err := v1migration.Open(ctx, sourceDir, service, password, secrets)
	if err != nil {
		return failed, err
	}
	defer func() { _ = source.Close() }()
	report, err := climigration.Import(ctx, source, sourceDir, service, fingerprint, v1migration.RunOptions{Target: f.Target(), Progress: progress}, nil)
	if errors.Is(err, context.Canceled) {
		report.Status = "cancelled"
	} else if err != nil && report.Status == "" {
		report.Status = "failed"
	}
	return report, desktopImportError(err)
}

func desktopImportError(err error) error {
	var ee *engine.Error
	if errors.As(err, &ee) && ee.Code == engine.CodeInUse {
		return ErrTargetBusy
	}
	return err
}
