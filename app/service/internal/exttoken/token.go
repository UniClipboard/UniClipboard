// Package exttoken manages the profile's external clipboard bearer credential.
package exttoken

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rogpeppe/go-internal/lockedfile"
)

const (
	// Filename is the profile-local bearer credential.
	Filename = "external-api.token"
	prefix   = "unic_ext_"
)

var errToken = errors.New("external API token file is unavailable or invalid")

// Read loads the token without creating it.
func Read(dir string) (string, error) {
	path := filepath.Join(dir, Filename)
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", os.ErrNotExist
	}
	if err != nil || !st.Mode().IsRegular() || !privateFile(path, st) {
		return "", errToken
	}
	f, err := os.Open(path)
	if err != nil {
		return "", errToken
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil || !os.SameFile(st, info) {
		return "", errToken
	}
	raw, err := io.ReadAll(io.LimitReader(f, 128))
	if err != nil {
		return "", errToken
	}
	token := strings.TrimSuffix(string(raw), "\n")
	encoded, ok := strings.CutPrefix(token, prefix)
	if !ok {
		return "", errToken
	}
	bytes, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(bytes) != 32 || len(encoded) != 43 {
		return "", errToken
	}
	return token, nil
}

// Update shows or rotates a token, creating it on first use. All writers
// serialize through the same profile lock and atomically replace the file.
func Update(dir string, rotate bool) (string, error) {
	unlock, err := lockedfile.MutexAt(filepath.Join(dir, ".external-api-token.lock")).Lock()
	if err != nil {
		return "", errToken
	}
	defer unlock()
	if !rotate {
		token, err := Read(dir)
		if !errors.Is(err, os.ErrNotExist) {
			return token, err
		}
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", errToken
	}
	token := prefix + base64.RawURLEncoding.EncodeToString(random[:])
	f, err := os.CreateTemp(dir, ".external-api-token-*")
	if err != nil {
		return "", errToken
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if err = protect(f.Name(), false); err == nil {
		_, err = f.WriteString(token + "\n")
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, Filename))
	}
	if err != nil {
		return "", errToken
	}
	return token, nil
}

// CreateStaging prepares a private empty directory for request uploads.
func CreateStaging(path string) error {
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		return err
	}
	if err := protect(path, true); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}
