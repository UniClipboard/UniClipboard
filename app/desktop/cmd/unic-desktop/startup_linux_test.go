package main

import (
	"errors"
	"flag"
	"os"
	"testing"
	"time"
)

func TestRunDesktopNormalizesEmptyGDKBackend(t *testing.T) {
	for _, test := range []struct {
		name    string
		backend string
		present bool
		kept    bool
	}{
		{name: "unset"},
		{name: "empty", present: true},
		{name: "x11", backend: "x11", present: true, kept: true},
		{name: "wayland with fallback", backend: "wayland,x11", present: true, kept: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("UNIC_DESKTOP_PROFILE_KIND", "default")
			t.Setenv("GDK_BACKEND", test.backend)
			if !test.present {
				if err := os.Unsetenv("GDK_BACKEND"); err != nil {
					t.Fatal(err)
				}
			}

			if err := runDesktop([]string{"--help"}, time.Now()); !errors.Is(err, flag.ErrHelp) {
				t.Fatalf("runDesktop help returned %v", err)
			}
			if backend, present := os.LookupEnv("GDK_BACKEND"); backend != test.backend || present != test.kept {
				t.Fatalf("GDK_BACKEND = %q, present = %t, want %q, present = %t", backend, present, test.backend, test.kept)
			}
		})
	}
}
