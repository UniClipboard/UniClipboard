package setupstate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// profileState reads and writes the shared CLI initialization receipt. Keep its
// wire fields and validation aligned with internal/climigration/state.go. This
// package must stay independent of the CLI importer and its locked sources.
type profileState struct {
	Status        string `json:"status"`
	Outcome       string `json:"outcome,omitempty"`
	Initialized   bool   `json:"initialized,omitempty"`
	ResumeDesktop bool   `json:"resume_desktop,omitempty"`
	Source        string `json:"source,omitempty"`
	SourceService string `json:"source_service,omitempty"`
	SourceID      string `json:"source_id,omitempty"`
	KeyslotSHA256 string `json:"keyslot_sha256,omitempty"`
}

const (
	profileFilename = "cli-migration.json"
	desktopFilename = "desktop-setup.json"
)

// Ready includes profiles that have a pending optional import after initialization.
func (s profileState) Ready() bool { return s.Status == "complete" || s.Initialized }

// readProfileReceipt fails closed on corrupt or unrecognized state.
func readProfileReceipt(dir string) (profileState, error) {
	raw, err := os.ReadFile(filepath.Join(dir, profileFilename))
	if errors.Is(err, os.ErrNotExist) {
		return profileState{}, nil
	}
	if err != nil {
		return profileState{}, errors.New("cannot read CLI migration state; check data-directory permissions")
	}
	var state profileState
	if json.Unmarshal(raw, &state) != nil || (state.Status != "pending" && state.Status != "complete") ||
		(state.Status == "complete" && state.Outcome != "imported" && state.Outcome != "no_source" && state.Outcome != "fresh") {
		return profileState{}, errors.New("invalid CLI initialization state; run `unic init` or `unic migrate`")
	}
	return state, nil
}

// readProfile also recognizes completed Desktop setup from before the shared receipt.
// It leaves any pending import intact.
func readProfile(dir string) (profileState, error) {
	state, err := readProfileReceipt(dir)
	if err != nil {
		return state, err
	}
	if state.Status == "complete" || state.Initialized && state.Outcome != "" && state.Source != "" {
		return state, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, desktopFilename))
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	var desktop struct {
		Complete bool   `json:"complete"`
		Source   string `json:"source"`
	}
	if err = json.Unmarshal(raw, &desktop); err != nil {
		return state, errors.New("invalid desktop setup state")
	}
	if state.Status == "pending" {
		state.Initialized = state.Initialized || desktop.Complete
		if desktop.Complete && state.Outcome == "" {
			state.Outcome = "fresh"
		}
		if state.Source == "" {
			state.Source = desktop.Source
		}
	} else if desktop.Complete {
		state = profileState{Status: "complete", Outcome: "fresh"}
	}
	return state, nil
}

// writeProfile publishes one receipt atomically. Callers serialize with the
// profile transition lock and close the importer before publishing completion.
func writeProfile(dir string, state profileState) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cli-migration-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err = tmp.Write(append(raw, '\n')); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(tmp.Name(), filepath.Join(dir, profileFilename)); err != nil {
		return fmt.Errorf("publish CLI migration state: %w", err)
	}
	return nil
}
