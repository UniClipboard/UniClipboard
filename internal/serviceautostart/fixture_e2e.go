//go:build unic_e2e

package serviceautostart

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

func init() {
	root := os.Getenv("UNIC_E2E_SERVICE_AUTOSTART")
	if root == "" {
		return
	}
	path := func(dir string) string { return filepath.Join(root, label(dir)+".json") }
	manager.install = func(_ context.Context, dir, target string) error {
		if _, err := os.Stat(filepath.Join(root, "reject-install")); err == nil {
			return errors.New("fixture refused OS registration")
		}
		raw, err := json.Marshal(Registration{Registered: true, Enabled: true, Target: target})
		if err != nil {
			return err
		}
		return writeEntry(path(dir), raw)
	}
	manager.inspect = func(_ context.Context, dir string) (Registration, error) {
		var reg Registration
		raw, err := os.ReadFile(path(dir))
		if errors.Is(err, os.ErrNotExist) {
			return reg, nil
		}
		if err != nil {
			return reg, err
		}
		if err := json.Unmarshal(raw, &reg); err != nil {
			return reg, err
		}
		rejected, err := os.ReadFile(filepath.Join(root, "reject-verification"))
		if err == nil && (len(rejected) == 0 || string(rejected) == reg.Target) {
			return reg, errors.New("fixture refused OS registration verification")
		}
		return reg, nil
	}
	manager.uninstall = func(_ context.Context, dir string) error {
		err := os.Remove(path(dir))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	manager.disable = func(_ context.Context, dir string) error {
		raw, err := os.ReadFile(path(dir))
		if err != nil {
			return err
		}
		var reg Registration
		if err := json.Unmarshal(raw, &reg); err != nil {
			return err
		}
		reg.Enabled = false
		raw, err = json.Marshal(reg)
		if err != nil {
			return err
		}
		return writeEntry(path(dir), raw)
	}
}
