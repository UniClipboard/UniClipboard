package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxActiveLessons       = 25
	lessonPromoteThreshold = 3
)

var (
	lessonHeadingRe = regexp.MustCompile(`^###\s+(L-\d{3,}):\s+(.+)$`)
	lessonSeenRe    = regexp.MustCompile(`^(\d+)×\s*\(([^)]+)\)$`)
)

type lessonEntry struct {
	id       string
	title    string
	line     int
	rule     string
	why      string
	evidence string
	seen     string
}

func checkLessons() {
	claudeLines, err := readFileLines("CLAUDE.md")
	if err != nil {
		errorf("CLAUDE.md: %v", err)
	} else {
		for _, msg := range validateClaudeEntry(claudeLines) {
			errorf("CLAUDE.md: %s", msg)
		}
	}

	lessonLines, err := readFileLines("LESSONS.md")
	if err != nil {
		errorf("LESSONS.md: %v", err)
		return
	}
	for _, msg := range validateLessons(lessonLines) {
		errorf("LESSONS.md: %s", msg)
	}
}

func readFileLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n"), nil
}

func validateClaudeEntry(lines []string) []string {
	var hasAgents, hasLessons bool
	for _, l := range lines {
		switch strings.TrimSpace(l) {
		case "@AGENTS.md":
			hasAgents = true
		case "@LESSONS.md":
			hasLessons = true
		}
	}
	var out []string
	if !hasAgents {
		out = append(out, "missing @AGENTS.md mount")
	}
	if !hasLessons {
		out = append(out, "missing @LESSONS.md mount")
	}
	return out
}

func validateLessons(lines []string) []string {
	entries, foundSection, parseErrs := parseActiveLessons(lines)
	out := append([]string(nil), parseErrs...)
	if !foundSection {
		return append(out, "missing `## Active Lessons` section")
	}
	if len(entries) > maxActiveLessons {
		out = append(out, fmt.Sprintf("has %d active lessons (max %d); prune stale entries or promote recurring ones", len(entries), maxActiveLessons))
	}

	seenIDs := make(map[string]int, len(entries))
	for _, e := range entries {
		if prev, dup := seenIDs[e.id]; dup {
			out = append(out, fmt.Sprintf("line %d: duplicate lesson ID %s (first seen on line %d)", e.line, e.id, prev))
		} else {
			seenIDs[e.id] = e.line
		}
		out = append(out, validateLessonEntry(e)...)
	}
	return out
}

func parseActiveLessons(lines []string) ([]lessonEntry, bool, []string) {
	var (
		entries      []lessonEntry
		parseErrs    []string
		foundSection bool
		inSection    bool
		inFence      bool
		current      *lessonEntry
	)

	flush := func() {
		if current != nil {
			entries = append(entries, *current)
			current = nil
		}
	}

	for i, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			if trimmed == "## Active Lessons" {
				foundSection = true
				inSection = true
				continue
			}
			if inSection {
				flush()
				break
			}
			continue
		}
		if !inSection {
			continue
		}
		if strings.HasPrefix(trimmed, "### ") {
			flush()
			m := lessonHeadingRe.FindStringSubmatch(trimmed)
			if m == nil {
				parseErrs = append(parseErrs, fmt.Sprintf("line %d: invalid lesson heading %q (expected `### L-NNN: <title>`)", i+1, trimmed))
				continue
			}
			current = &lessonEntry{id: m[1], title: strings.TrimSpace(m[2]), line: i + 1}
			continue
		}
		if current != nil {
			applyLessonField(current, trimmed)
		}
	}
	flush()
	return entries, foundSection, parseErrs
}

func applyLessonField(e *lessonEntry, line string) {
	switch {
	case strings.HasPrefix(line, "- **Rule**:"):
		e.rule = strings.TrimSpace(strings.TrimPrefix(line, "- **Rule**:"))
	case strings.HasPrefix(line, "- **Why**:"):
		e.why = strings.TrimSpace(strings.TrimPrefix(line, "- **Why**:"))
	case strings.HasPrefix(line, "- **Evidence**:"):
		e.evidence = strings.TrimSpace(strings.TrimPrefix(line, "- **Evidence**:"))
	case strings.HasPrefix(line, "- **Seen**:"):
		e.seen = strings.TrimSpace(strings.TrimPrefix(line, "- **Seen**:"))
	}
}

func validateLessonEntry(e lessonEntry) []string {
	var out []string
	if e.rule == "" {
		out = append(out, fmt.Sprintf("%s (line %d): missing `- **Rule**:` field", e.id, e.line))
	}
	if e.why == "" {
		out = append(out, fmt.Sprintf("%s (line %d): missing `- **Why**:` field", e.id, e.line))
	}
	if e.evidence == "" {
		out = append(out, fmt.Sprintf("%s (line %d): missing `- **Evidence**:` field", e.id, e.line))
	}
	if e.seen == "" {
		out = append(out, fmt.Sprintf("%s (line %d): missing `- **Seen**:` field", e.id, e.line))
		return out
	}
	return append(out, validateSeenField(e)...)
}

func validateSeenField(e lessonEntry) []string {
	m := lessonSeenRe.FindStringSubmatch(e.seen)
	if m == nil {
		return []string{fmt.Sprintf("%s (line %d): invalid Seen %q (expected `N× (YYYY-MM-DD, ...)`)", e.id, e.line, e.seen)}
	}
	count, err := strconv.Atoi(m[1])
	if err != nil || count < 1 {
		return []string{fmt.Sprintf("%s (line %d): Seen count must be >= 1, got %q", e.id, e.line, m[1])}
	}

	rawDates := strings.Split(m[2], ",")
	seenDates := make(map[string]bool, len(rawDates))
	var out []string
	for _, raw := range rawDates {
		d := strings.TrimSpace(raw)
		if _, err := time.Parse("2006-01-02", d); err != nil {
			out = append(out, fmt.Sprintf("%s (line %d): invalid Seen date %q (expected YYYY-MM-DD)", e.id, e.line, d))
			continue
		}
		if seenDates[d] {
			out = append(out, fmt.Sprintf("%s (line %d): duplicate Seen date %q (same-day repeats must not increment Seen)", e.id, e.line, d))
			continue
		}
		seenDates[d] = true
	}
	if len(rawDates) != count {
		out = append(out, fmt.Sprintf("%s (line %d): Seen count %d× does not match %d listed dates", e.id, e.line, count, len(rawDates)))
	}
	if count >= lessonPromoteThreshold {
		out = append(out, fmt.Sprintf("%s (line %d): Seen %d× reached promotion threshold (>= %d); promote to Layer 2 standards and remove from LESSONS.md", e.id, e.line, count, lessonPromoteThreshold))
	}
	return out
}
