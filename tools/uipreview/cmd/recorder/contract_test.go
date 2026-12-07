package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestPreviewPagesStayInSync guards against silent drift between:
//  1. desktopui/view.go workspace pages (renderWorkspaceShell switch d.page)
//  2. desktopdemo/demo.go allowed -page values
//  3. tools/uipreview/plan.mjs VALID_PAGES
func TestPreviewPagesStayInSync(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..", "..", "..")

	viewPages := extractWorkspaceSwitchPages(t, filepath.Join(root, "app", "desktop", "internal", "desktopui", "view.go"))
	demoPages := extractQuotedSlicePages(t, filepath.Join(root, "app", "desktop", "internal", "desktopdemo", "demo.go"), `slices\.Contains\(\[\]string\{([^}]+)\},\s*opt\.page\)`)
	planPages := extractQuotedSlicePages(t, filepath.Join(root, "tools", "uipreview", "plan.mjs"), `VALID_PAGES\s*=\s*new Set\(\[([^\]]+)\]\)`)

	// Every main workspace page in view.go must be supported by desktopdemo and plan.mjs.
	for _, p := range viewPages {
		if !slices.Contains(demoPages, p) {
			t.Errorf("workspace page %q from desktopui/view.go is missing from desktopdemo/demo.go (%v)", p, demoPages)
		}
		if !slices.Contains(planPages, p) {
			t.Errorf("workspace page %q from desktopui/view.go is missing from tools/uipreview/plan.mjs VALID_PAGES (%v)", p, planPages)
		}
	}

	// desktopdemo and plan.mjs must declare the exact same page set (including quick-panel).
	slices.Sort(demoPages)
	slices.Sort(planPages)
	if !slices.Equal(demoPages, planPages) {
		t.Errorf("desktopdemo pages %v != plan.mjs VALID_PAGES %v", demoPages, planPages)
	}
}

func extractWorkspaceSwitchPages(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	src := string(raw)
	idx := strings.Index(src, "switch d.page {")
	if idx < 0 {
		t.Fatalf("could not locate 'switch d.page {' in %s", path)
	}
	end := strings.Index(src[idx:], "default:")
	if end < 0 {
		t.Fatalf("could not locate 'default:' in switch d.page of %s", path)
	}
	block := src[idx : idx+end]
	re := regexp.MustCompile(`case\s+"([^"]+)"\s*:`)
	matches := re.FindAllStringSubmatch(block, -1)
	if len(matches) == 0 {
		t.Fatalf("no case pages found in switch d.page of %s", path)
	}
	pages := make([]string, 0, len(matches))
	for _, m := range matches {
		pages = append(pages, m[1])
	}
	return pages
}

func extractQuotedSlicePages(t *testing.T, path, pattern string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	re := regexp.MustCompile(pattern)
	m := re.FindSubmatch(raw)
	if len(m) < 2 {
		t.Fatalf("pattern %q not found in %s", pattern, path)
	}
	itemRe := regexp.MustCompile(`"([^"]+)"`)
	items := itemRe.FindAllStringSubmatch(string(m[1]), -1)
	pages := make([]string, 0, len(items))
	for _, it := range items {
		pages = append(pages, it[1])
	}
	return pages
}
