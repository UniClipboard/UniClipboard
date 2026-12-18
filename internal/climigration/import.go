//go:build !unic_client

package climigration

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/uniclipboard/unic/engine"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/servicelaunch"
	"github.com/uniclipboard/unic/internal/v1migration"
)

type ImportError struct {
	Reason string
	Err    error
}

func (e *ImportError) Error() string { return e.Err.Error() }
func (e *ImportError) Unwrap() error { return e.Err }

// ValidateSource checks structure, directory separation, and a previous
// pre-unlock binding before either host asks for credentials.
func ValidateSource(source, target string, dryRun bool) (string, error) {
	info, err := os.Stat(filepath.Join(source, "vault", "keyslot.json"))
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return "", &ImportError{"source_invalid", v1migration.ErrFormat}
	}
	if err = v1migration.ValidateDirectories(source, target); err != nil {
		return "", &ImportError{"source_target_overlap", err}
	}
	if dryRun {
		return "", nil
	}
	fingerprint, err := KeyslotSHA256(source)
	if err != nil {
		return "", &ImportError{"source_invalid", err}
	}
	if state, err := Read(target); err == nil && !state.sourceMatches(fingerprint, "") {
		return "", &ImportError{"source_mismatch", ErrSourceMismatch}
	}
	return fingerprint, nil
}

// Import runs and verifies an unlocked source, then publishes completion under
// exclusive target ownership. The caller closes the source on every exit.
func Import(ctx context.Context, source *v1migration.Source, sourceDir, sourceService, fingerprint string, opts v1migration.RunOptions, publish func(string, State) error) (v1migration.Report, error) {
	var empty v1migration.Report
	if opts.DryRun {
		return source.Run(ctx, opts)
	}
	if err := os.MkdirAll(opts.Target, 0700); err != nil {
		return empty, &ImportError{"target_unavailable", errors.New("cannot create migration target directory")}
	}
	target, err := paths.EvalSymlinks(opts.Target)
	if err != nil {
		return empty, &ImportError{"target_unavailable", errors.New("cannot resolve migration target")}
	}
	opts.Target = target
	unlock, err := servicelaunch.LockContext(ctx, target)
	if err != nil {
		if ctx.Err() != nil {
			return empty, &ImportError{"cancelled", ctx.Err()}
		}
		return empty, &ImportError{"lock_failed", errors.New("cannot acquire profile transition lock")}
	}
	defer unlock()
	if err = ctx.Err(); err != nil {
		return empty, &ImportError{"cancelled", err}
	}
	id := source.ID()
	// A verified import can repair a corrupt receipt. Check any valid pending
	// binding again under the lock before opening or writing target storage.
	previous, _ := Profile(target)
	if previous.Status == "pending" && previous.SourceID == "" && previous.KeyslotSHA256 != "" {
		current, err := KeyslotSHA256(sourceDir)
		if err != nil || current != fingerprint {
			return empty, &ImportError{"source_mismatch", ErrSourceMismatch}
		}
	}
	if !previous.sourceMatches(fingerprint, id) {
		return empty, &ImportError{"source_mismatch", ErrSourceMismatch}
	}
	// Probe existing storage before recording an attempt and leave a running
	// owner's receipt alone. Publish pending before creating a new database so
	// an interrupted import cannot look like an old Desktop profile.
	if _, err = os.Stat(filepath.Join(target, "unic.db")); err == nil {
		probe, err := engine.New(ctx, engine.Options{DataDir: target, MigrationMode: true})
		if err != nil {
			return empty, &ImportError{"target_unavailable", err}
		}
		if err = probe.Close(context.Background()); err != nil {
			return empty, &ImportError{"target_unavailable", errors.New("cannot close migration target probe")}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return empty, &ImportError{"target_unavailable", errors.New("cannot inspect migration target")}
	}
	pending := State{Status: "pending", Initialized: previous.Ready(), Outcome: previous.Outcome, ResumeDesktop: previous.ResumeDesktop, Source: sourceDir,
		SourceService: sourceService, SourceID: id, KeyslotSHA256: fingerprint}
	if err = Write(target, pending); err != nil {
		return empty, &ImportError{"state_unavailable", errors.New("cannot update migration state")}
	}
	report, err := source.Run(ctx, opts)
	if err != nil || report.Status == "partial" {
		return report, err
	}
	if err = ctx.Err(); err != nil {
		return empty, &ImportError{"cancelled", err}
	}
	if report.Status != "complete" {
		return empty, &ImportError{"migration_failed", errors.New("migration did not complete")}
	}
	if err = source.Close(); err != nil {
		return empty, &ImportError{"source_close_failed", errors.New("cannot close source; migration remains incomplete")}
	}
	probe, err := engine.New(ctx, engine.Options{DataDir: target, MigrationMode: true})
	if err != nil {
		return empty, &ImportError{"target_unavailable", err}
	}
	if publish == nil {
		publish = Write
	}
	if err = publish(target, State{Status: "complete", Outcome: "imported", SourceID: id}); err != nil {
		_ = probe.Close(context.Background())
		return empty, &ImportError{"state_unavailable", errors.New("cannot publish migration state")}
	}
	if err = probe.Close(context.Background()); err != nil {
		return empty, &ImportError{"target_unavailable", errors.New("cannot close migration target probe")}
	}
	return report, nil
}
