package devices

import (
	"crypto/subtle"
	"errors"
	"os"
	"path/filepath"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
)

// ErrIdentityMismatch reports that the key file on disk does not match the
// device public key registered in this profile's database.
var ErrIdentityMismatch = errors.New("device identity does not match the registered key")

// OpenIdentity loads the unified device identity (DataDir/identity). The
// public key is registered in the database on first use; afterwards the key
// file must match it. A missing, damaged or different key file is an error:
// a registered identity is never replaced by a freshly generated one.
func OpenIdentity(dataDir string, st *store.Store) (*identity.Identity, error) {
	dir := filepath.Join(dataDir, "identity")
	reg, err := st.Meta("identity.public")
	if err != nil {
		return nil, err
	}
	if reg == nil {
		id, _, err := identity.LoadOrCreate(dir)
		if err != nil {
			return nil, err
		}
		return id, st.SetMeta("identity.public", id.Public())
	}
	id, err := identity.Load(dir)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(id.Public(), reg) != 1 {
		return nil, ErrIdentityMismatch
	}
	return id, nil
}

// DefaultName is chosen once and kept, so that the name other devices see does
// not change when the host name does.
func DefaultName(st *store.Store, id string) (string, error) {
	if b, err := st.Meta("device.default_name"); err != nil {
		return "", err
	} else if b != nil {
		return string(b), nil
	}
	name, _ := os.Hostname()
	if name == "" || len(name) > 64 {
		name = "device-" + id[:6]
	}
	return name, st.SetMeta("device.default_name", []byte(name))
}

// OpenLocalIdentity opens the device identity and default device name with redacted faults.
func OpenLocalIdentity(dataDir string, st *store.Store) (*identity.Identity, string, *fault.Error) {
	ident, err := OpenIdentity(dataDir, st)
	if errors.Is(err, ErrIdentityMismatch) {
		return nil, "", fault.New(api.CodeIdentityMismatch, "the device identity does not match this data directory")
	}
	if err != nil {
		return nil, "", fault.New(api.CodeUnavailable, "cannot open the device identity")
	}
	defName, err := DefaultName(st, ident.DeviceID())
	if err != nil {
		return nil, "", fault.New(api.CodeUnavailable, "cannot read the device identity")
	}
	return ident, defName, nil
}
