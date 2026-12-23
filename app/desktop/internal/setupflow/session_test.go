//go:build !unic_client

package setupflow

import (
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

func TestScreenBeginPromptsBeforeMigration(t *testing.T) {
	entered := 0
	discarded := false
	s := &Session{
		state: desktopmodel.SetupState{Stage: "welcome", Found: true, Source: "/synthetic/v1"},
		host: Host{Enter: func(discard bool) {
			entered++
			discarded = discard
		}},
	}

	// Found v1 -> opens confirmation modal instead of jumping straight into migration.
	s.Begin()
	if !s.state.MigrationPromptOpen {
		t.Fatal("expected MigrationPromptOpen=true when v1 data is found")
	}
	if s.state.Stage != "welcome" || entered != 0 {
		t.Fatalf("stage=%q entered=%d, want welcome and 0", s.state.Stage, entered)
	}

	// Choosing "skip" closes modal and enters the main app directly.
	s.SkipMigration()
	if s.state.MigrationPromptOpen {
		t.Fatal("expected MigrationPromptOpen=false after skipMigration")
	}
	if entered != 1 || !discarded {
		t.Fatalf("entered=%d discarded=%v, want 1 and true", entered, discarded)
	}

	// When no v1 data is found, begin enters the app directly without prompting.
	sNoV1 := &Session{
		state: desktopmodel.SetupState{Stage: "welcome", Found: false},
		host:  Host{Enter: func(bool) { entered++ }},
	}
	sNoV1.Begin()
	if sNoV1.state.MigrationPromptOpen || entered != 2 {
		t.Fatalf("prompt=%v entered=%d, want false and 2", sNoV1.state.MigrationPromptOpen, entered)
	}
}
