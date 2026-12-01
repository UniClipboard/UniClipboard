// Package climigration owns profile initialization and v1 import state for CLI and Desktop.
package climigration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// State records only initialization intent. It contains no credentials or content.
type State struct {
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
	Filename        = "cli-migration.json"
	DesktopFilename = "desktop-setup.json"
)

// Ready includes profiles that have a pending optional import after initialization.
func (s State) Ready() bool { return s.Status == "complete" || s.Initialized }

// Read fails closed on corrupt or unrecognized state.
func Read(dir string) (State, error) {
	raw, err := os.ReadFile(filepath.Join(dir, Filename))
	if errors.Is(err, os.ErrNotExist) {
		return State{}, nil
	}
	if err != nil {
		return State{}, errors.New("cannot read CLI migration state; check data-directory permissions")
	}
	var state State
	if json.Unmarshal(raw, &state) != nil || (state.Status != "pending" && state.Status != "complete") ||
		(state.Status == "complete" && state.Outcome != "imported" && state.Outcome != "no_source" && state.Outcome != "fresh") {
		return State{}, errors.New("invalid CLI initialization state; run `unic init` or `unic migrate`")
	}
	return state, nil
}

// Profile also recognizes completed Desktop setup from before the shared receipt.
// It leaves any pending import intact.
func Profile(dir string) (State, error) {
	state, err := Read(dir)
	if err != nil {
		return state, err
	}
	if state.Status == "complete" || state.Initialized && state.Outcome != "" && state.Source != "" {
		return state, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, DesktopFilename))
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
		state = State{Status: "complete", Outcome: "fresh"}
	}
	return state, nil
}

// Required reports whether profile initialization is missing.
func Required(dir string) error {
	state, err := Profile(dir)
	if err != nil {
		return err
	}
	if !state.Ready() {
		return &RequiredError{}
	}
	return nil
}

// Complete records a user decision to use the profile without v1 history or to
// abandon an incomplete import. Callers hold the profile transition lock.
func Complete(dir, outcome string) error {
	return Write(dir, State{Status: "complete", Outcome: outcome})
}

type RequiredError struct{}

func (*RequiredError) Error() string {
	return "profile is not initialized yet; run `unic init` to get started (or `unic migrate` to import UniClipboard v1 history)"
}

// Write publishes one receipt atomically. Callers serialize with the
// profile transition lock and close the importer before publishing completion.
func Write(dir string, state State) error {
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
	if err = os.Rename(tmp.Name(), filepath.Join(dir, Filename)); err != nil {
		return fmt.Errorf("publish CLI migration state: %w", err)
	}
	return nil
}

// ErrSourceMismatch prevents another source from completing a pending import.
var ErrSourceMismatch = errors.New("complete the pending source before importing a different source")

// KeyslotSHA256 computes the hex SHA-256 digest of source/vault/keyslot.json without modifying state.
func KeyslotSHA256(source string) (string, error) {
	f, err := os.Open(filepath.Join(source, "vault", "keyslot.json"))
	if err != nil {
		return "", errors.New("cannot read the v1 key slot")
	}
	raw, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || len(raw) > 8<<20 {
		return "", errors.New("cannot read the v1 key slot")
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Begin records a real CLI or Desktop import before credentials. Callers must
// validate directory separation and hold the shared profile transition lock.
// sourceMatches checks any prior source binding. A verified source identity
// takes precedence over the key-slot fingerprint so a source can be moved.
func (s State) sourceMatches(fingerprint, sourceID string) bool {
	if s.Status != "pending" {
		return true
	}
	if s.SourceID != "" {
		return sourceID == "" || s.SourceID == sourceID
	}
	return s.KeyslotSHA256 == "" || s.KeyslotSHA256 == fingerprint
}
