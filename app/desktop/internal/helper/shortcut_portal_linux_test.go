package helper

import (
	"strings"
	"testing"
)

func TestResolvePortalDesktopAppID(t *testing.T) {
	t.Parallel()

	if strings.HasSuffix(linuxDesktopAppID, ".desktop") {
		t.Fatalf("linuxDesktopAppID %q must not end in .desktop (breaks KDE kglobalacceld)", linuxDesktopAppID)
	}

	gotDefault := resolvePortalDesktopAppID(func(string) string { return "" })
	if gotDefault != "app.uniclipboard.Unic" {
		t.Fatalf("default app ID = %q, want %q", gotDefault, "app.uniclipboard.Unic")
	}

	gotGIO := resolvePortalDesktopAppID(func(k string) string {
		if k == "GIO_LAUNCHED_DESKTOP_FILE" {
			return "/usr/share/applications/app.uniclipboard.Unic.desktop"
		}
		return ""
	})
	if gotGIO != "app.uniclipboard.Unic" {
		t.Fatalf("GIO app ID = %q, want %q", gotGIO, "app.uniclipboard.Unic")
	}

	gotBAMF := resolvePortalDesktopAppID(func(k string) string {
		if k == "BAMF_DESKTOP_FILE_HINT" {
			return "/usr/share/applications/custom.unic.desktop"
		}
		return ""
	})
	if gotBAMF != "custom.unic" {
		t.Fatalf("BAMF app ID = %q, want %q", gotBAMF, "custom.unic")
	}
}

func TestAlignPortalDesktopEntryEnv(t *testing.T) {
	t.Parallel()

	env := map[string]string{}
	alignPortalDesktopEntryEnv("app.uniclipboard.Unic", func(k string) string { return env[k] }, func(k, v string) error {
		env[k] = v
		return nil
	})
	if env["GIO_LAUNCHED_DESKTOP_FILE"] != "app.uniclipboard.Unic.desktop" {
		t.Fatalf("GIO_LAUNCHED_DESKTOP_FILE = %q, want %q", env["GIO_LAUNCHED_DESKTOP_FILE"], "app.uniclipboard.Unic.desktop")
	}

	existing := map[string]string{"BAMF_DESKTOP_FILE_HINT": "/usr/share/applications/custom.desktop"}
	alignPortalDesktopEntryEnv("app.uniclipboard.Unic", func(k string) string { return existing[k] }, func(k, v string) error {
		existing[k] = v
		return nil
	})
	if existing["GIO_LAUNCHED_DESKTOP_FILE"] != "" {
		t.Fatalf("expected existing desktop hint to be preserved, got GIO_LAUNCHED_DESKTOP_FILE=%q", existing["GIO_LAUNCHED_DESKTOP_FILE"])
	}
}
