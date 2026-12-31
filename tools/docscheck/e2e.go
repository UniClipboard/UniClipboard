package main

import (
	"path"
	"strings"
)

// Use Git's file set so ignored lab inputs and build output cannot create suites.
func checkE2ECatalogs(catalogs map[string]map[string]int) {
	const root = "e2e/CASES.md"
	files, err := gitOut("ls-files", "-z", "--cached", "--others", "--exclude-standard", "--",
		"e2e/", "app/desktop/e2e/cases/", "app/mobile/e2e/flows/")
	if err != nil {
		errorf("%s: cannot enumerate E2E inputs: %v", root, err)
		return
	}
	links := catalogs[root]
	for _, index := range []string{"e2e/cli/CASES.md", "app/desktop/e2e/CASES.md"} {
		if links[index] == 0 {
			errorf("%s: missing suite catalog %s", root, index)
		}
	}
	suites := make(map[string]bool)
	for target := range links {
		suites[e2eSuite(target)] = true
	}
	for file := range strings.SplitSeq(files, "\x00") {
		if suite := e2eSuite(path.Dir(file)); suite != "" && !suites[suite] {
			errorf("%s: missing suite e2e/%s", root, suite)
			suites[suite] = true
		}
		index := scriptCatalog(file)
		if index != "" && catalogs[index][file] != 1 {
			errorf("%s: expected one link to %s, found %d", index, file, catalogs[index][file])
		}
	}
}

func e2eSuite(file string) string {
	rest, ok := strings.CutPrefix(file, "e2e/")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "/")
	return name
}

func scriptCatalog(file string) string {
	switch path.Dir(file) {
	case "e2e/cli/testdata", "app/desktop/e2e/cases":
		if path.Ext(file) == ".txtar" {
			return path.Join(path.Dir(file), "../CASES.md")
		}
	case "app/mobile/e2e/flows", "e2e/mobile-to-desktop/flows":
		if path.Ext(file) == ".mjs" {
			return "e2e/CASES.md"
		}
	}
	return ""
}
