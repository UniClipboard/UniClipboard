package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestValidateClaudeEntry(t *testing.T) {
	t.Parallel()

	if errs := validateClaudeEntry([]string{"@AGENTS.md", "@LESSONS.md"}); len(errs) != 0 {
		t.Fatalf("expected valid CLAUDE.md, got errors: %v", errs)
	}
	if errs := validateClaudeEntry([]string{"@AGENTS.md"}); len(errs) != 1 {
		t.Fatalf("expected missing @LESSONS.md error, got: %v", errs)
	}
	if errs := validateClaudeEntry(nil); len(errs) != 2 {
		t.Fatalf("expected 2 errors for empty CLAUDE.md, got: %v", errs)
	}
}

func TestValidateLessonsEmptySection(t *testing.T) {
	t.Parallel()

	lines := []string{
		"# Active Lessons",
		"## Active Lessons",
		"<!-- empty -->",
	}
	if errs := validateLessons(lines); len(errs) != 0 {
		t.Fatalf("expected empty Active Lessons section to pass, got: %v", errs)
	}
}

func TestValidateLessonsValidEntries(t *testing.T) {
	t.Parallel()

	lines := []string{
		"# Active Lessons",
		"## Active Lessons",
		"### L-001: Use /private/tmp on macOS",
		"- **Rule**: Set TMPDIR=/private/tmp when running go test on macOS.",
		"- **Why**: Default TMPDIR exceeds Unix socket path limits.",
		"- **Evidence**: `abc1234` (2026-12-01) — socket bind failure in tests",
		"- **Seen**: 2× (2026-12-01, 2026-12-03)",
	}
	if errs := validateLessons(lines); len(errs) != 0 {
		t.Fatalf("expected valid lessons, got: %v", errs)
	}
}

func TestValidateLessonsPromotionThreshold(t *testing.T) {
	t.Parallel()

	lines := []string{
		"## Active Lessons",
		"### L-002: Always close SQLite rows",
		"- **Rule**: Defer rows.Close and check rows.Err.",
		"- **Why**: Prevents connection leaks and linter failures.",
		"- **Evidence**: `abc1234` (2026-12-01)",
		"- **Seen**: 3× (2026-12-01, 2026-12-02, 2026-12-03)",
	}
	errs := validateLessons(lines)
	if len(errs) != 1 || !strings.Contains(errs[0], "promotion threshold") {
		t.Fatalf("expected promotion threshold error, got: %v", errs)
	}
}

func TestValidateLessonsDuplicateDateAndMismatch(t *testing.T) {
	t.Parallel()

	lines := []string{
		"## Active Lessons",
		"### L-003: Check duplicate dates",
		"- **Rule**: Do not count same-day repeats twice.",
		"- **Why**: Prevents premature promotion.",
		"- **Evidence**: `abc1234` (2026-12-01)",
		"- **Seen**: 2× (2026-12-01, 2026-12-01)",
	}
	errs := validateLessons(lines)
	if len(errs) != 1 || !strings.Contains(errs[0], "duplicate Seen date") {
		t.Fatalf("expected duplicate date error, got: %v", errs)
	}
}

func TestValidateLessonsCapacityCap(t *testing.T) {
	t.Parallel()

	lines := []string{"## Active Lessons"}
	for i := 1; i <= maxActiveLessons+1; i++ {
		lines = append(lines,
			fmt.Sprintf("### L-%03d: Lesson %d", i, i),
			"- **Rule**: Keep lessons concise.",
			"- **Why**: Context budget.",
			"- **Evidence**: `abc1234` (2026-12-01)",
			"- **Seen**: 1× (2026-12-01)",
		)
	}
	errs := validateLessons(lines)
	if len(errs) != 1 || !strings.Contains(errs[0], "max 25") {
		t.Fatalf("expected capacity cap error, got: %v", errs)
	}
}
