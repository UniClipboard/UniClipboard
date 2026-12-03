//go:build desktop_e2e

package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	paths "github.com/uniclipboard/unic/internal/localpaths"
)

func init() {
	fixture := os.Getenv("UNIC_DESKTOP_E2E_PROCESS_FIXTURE") == "1"
	nativeAdapters = false
	validateProfile = func() error {
		profile := os.Getenv("UNIC_DESKTOP_E2E_PROFILE")
		canonical, err := paths.EvalSymlinks(profile)
		if err != nil || !filepath.IsAbs(profile) || canonical != profile || os.Getenv("UNIC_HOME") != profile ||
			os.Getenv("UNIC_SOCK") != filepath.Join(profile, "unic.sock") || paths.ExplicitProfile() != "" ||
			os.Getenv("MYGO_AUTOMATION") != "" {
			return errors.New("desktop_e2e tray requires its isolated canonical profile and service socket")
		}
		marker, err := os.ReadFile(filepath.Join(profile, "e2e-owner"))
		if err != nil || string(marker) != "desktop-e2e" {
			return errors.New("desktop_e2e tray profile has no ownership marker")
		}
		sum := sha256.Sum256([]byte(profile))
		trayName = fmt.Sprintf("Unic Tray E2E %x", sum[:6])
		trayID = fmt.Sprintf("unic-e2e-tray-%x", sum[:6])
		return nil
	}
	guiEnvironment = func(profile string) []string {
		env := os.Environ()
		if fixture {
			return env
		}
		out := make([]string, 0, len(env)+1)
		for _, entry := range env {
			if !strings.HasPrefix(entry, "MYGO_AUTOMATION=") {
				out = append(out, entry)
			}
		}
		return append(out, "MYGO_AUTOMATION="+filepath.Join(profile, "automation.sock"))
	}
	if fixture {
		runHost = func(r *trayRuntime) error {
			go func() { _ = r.settings.Watch(r.ctx, nil) }()
			r.entered()
			<-r.ctx.Done()
			return nil
		}
	}
}
