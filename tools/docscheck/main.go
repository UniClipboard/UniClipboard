// Command docscheck enforces the documentation lifecycle (see docs/decisions/README.md).
//
// Errors (exit 1):
//   - live docs, code or tooling link to a file under docs/decisions/archive/;
//   - relative markdown links that do not resolve (archive files are exempt);
//   - architecture pages without valid front matter (paths exist, verification baseline exists);
//   - archived decisions without a "落地" line linking existing live docs;
//   - decision files missing from the ledger in docs/decisions/README.md;
//   - CLAUDE.md missing @AGENTS.md / @LESSONS.md mounts, or LESSONS.md entries violating format, capacity, or Seen >= 3x promotion rules.
//
// Warnings (errors with -strict):
//   - an architecture page whose code paths changed since its verification baseline.

package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

var (
	errs  []string
	warns []string
)

func errorf(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }
func warnf(format string, a ...any)  { warns = append(warns, fmt.Sprintf(format, a...)) }

func main() {
	strict := flag.Bool("strict", false, "treat staleness warnings as errors")
	pr := flag.String("pr-base", "", "base of a GitHub PR merge checkout; read review trailers from DOCSCHECK_PR_BODY")
	push := flag.String("push-base", "", "previous main commit; require merged trailers for changed architecture pages")
	flag.Parse()

	root, err := gitOut("rev-parse", "--show-toplevel")
	if err != nil {
		fmt.Fprintln(os.Stderr, "docscheck: not in a git repository:", err)
		os.Exit(2)
	}
	if err := os.Chdir(root); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	checkArchiveRefs()
	checkLinks()
	checkArchitecture(*pr, *push)
	checkDecisions()
	checkLessons()

	sort.Strings(errs)
	sort.Strings(warns)
	for _, w := range warns {
		fmt.Println("warn: ", w)
	}
	for _, e := range errs {
		fmt.Println("error:", e)
	}
	if len(errs) > 0 || (*strict && len(warns) > 0) {
		os.Exit(1)
	}
	fmt.Printf("docscheck: ok (%d warnings)\n", len(warns))
}

// ---------- helpers ----------

func gitOut(args ...string) (string, error) {
	out, err := exec.Command("git", args...).Output()
	return strings.TrimSpace(string(out)), err
}

func walk(fn func(path string)) {
	skipDirs := map[string]bool{".git": true, "dist": true, "bin": true, "node_modules": true, ".build": true, ".cache": true}
	_ = filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		fn(filepath.ToSlash(p))
		return nil
	})
}

func inArchive(p string) bool { return strings.HasPrefix(p, "docs/decisions/archive/") }

func readLines(p string) []string {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines
}

// ---------- rule: nothing live may reference archived decisions ----------

var archiveRef = regexp.MustCompile(`decisions/archive/[A-Za-z0-9._-]+\.md`)

func checkArchiveRefs() {
	allowed := func(p string) bool {
		return inArchive(p) || strings.HasPrefix(p, "docs/decisions/") ||
			strings.HasPrefix(p, ".claude/skills/") || strings.HasPrefix(p, "tools/docscheck/")
	}
	walk(func(p string) {
		if allowed(p) || !textual(p) {
			return
		}
		for i, l := range readLines(p) {
			if m := archiveRef.FindString(l); m != "" {
				errorf("%s:%d references archived decision %s; link the living doc (docs/architecture or docs/contracts) instead", p, i+1, m)
			}
		}
	})
}

func textual(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".md", ".go", ".swift", ".toml", ".yml", ".yaml", ".json", ".txt", ".lua", "":
		return true
	}
	return false
}

// ---------- rule: relative markdown links resolve ----------

var mdLink = regexp.MustCompile(`\]\(([^)\s]+)\)`)

func checkLinks() {
	walk(func(p string) {
		if !strings.HasSuffix(p, ".md") || inArchive(p) || strings.HasPrefix(p, ".claude/") || strings.HasPrefix(p, "app/") && strings.Contains(p, "/.build/") {
			return
		}
		inFence := false
		for i, l := range readLines(p) {
			if strings.HasPrefix(strings.TrimSpace(l), "```") {
				inFence = !inFence
			}
			if inFence {
				continue
			}
			for _, m := range mdLink.FindAllStringSubmatch(l, -1) {
				t := m[1]
				if strings.Contains(t, "://") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "mailto:") {
					continue
				}
				if j := strings.IndexAny(t, "#?"); j >= 0 {
					t = t[:j]
				}
				if t == "" {
					continue
				}
				var target string
				if strings.HasPrefix(t, "/") {
					target = strings.TrimPrefix(t, "/")
				} else {
					target = filepath.Join(filepath.Dir(p), t)
				}
				if _, err := os.Stat(target); err != nil {
					errorf("%s:%d broken link %s", p, i+1, m[1])
				}
			}
		}
	})
}

// ---------- rule: architecture pages ----------

type frontMatter struct {
	paths    []string
	verified string
}

func parseFrontMatter(lines []string) (*frontMatter, bool) {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return nil, false
	}
	fm := &frontMatter{}
	section := ""
	for i := 1; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], " \t")
		if l == "---" {
			return fm, true
		}
		switch {
		case strings.HasPrefix(l, "paths:"):
			section = "paths"
		case strings.HasPrefix(l, "verified:"):
			fm.verified = strings.TrimSpace(strings.TrimPrefix(l, "verified:"))
			section = ""
		case strings.HasPrefix(strings.TrimSpace(l), "- ") && section == "paths":
			fm.paths = append(fm.paths, strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "- ")), "`\"'"))
		case strings.TrimSpace(l) == "":
		default:
			section = ""
		}
	}
	return nil, false
}

func architecturePages() []string {
	var pages []string
	walk(func(p string) {
		if strings.HasPrefix(p, "docs/architecture/") && strings.HasSuffix(p, ".md") && filepath.Base(p) != "README.md" {
			pages = append(pages, p)
		}
	})
	return pages
}

const verificationTrailer = "Docs-Verified"
const verificationTrailerFormat = "%(trailers:key=" + verificationTrailer + ",valueonly,unfold,separator=%x1f)"

type verificationCommit struct {
	parents []string
	pages   string
}

func verificationHistory() (map[string]string, error) {
	format := "%H%x00%P%x00" + verificationTrailerFormat
	log, err := gitOut("log", "--topo-order", "--format="+format)
	if err != nil {
		return nil, err
	}
	commits := make(map[string]verificationCommit)
	head, _, _ := strings.Cut(log, "\x00")
	for record := range strings.SplitSeq(log, "\n") {
		fields := strings.SplitN(record, "\x00", 3)
		if len(fields) != 3 {
			continue
		}
		commits[fields[0]] = verificationCommit{parents: strings.Fields(fields[1]), pages: fields[2]}
	}
	baselines := make(map[string]string)
	for sha := head; sha != ""; {
		commit := commits[sha]
		for value := range strings.SplitSeq(commit.pages, "\x1f") {
			page := strings.TrimSpace(value)
			if page != "" && baselines[page] == "" {
				baselines[page] = sha
			}
		}
		if len(commit.parents) == 2 {
			reviewed := commits[commit.parents[1]].pages
			recordMergedVerifications(baselines, sha, commit.parents[0], commit.parents[1], reviewed)
		}
		if len(commit.parents) == 0 {
			break
		}
		sha = commit.parents[0]
	}
	return baselines, nil
}

// Carry a merged branch tip's review onto the first-parent history only when
// the page and its tracked paths match the reviewed tree.
func recordMergedVerifications(baselines map[string]string, merge, firstParent, reviewedTip, trailers string) {
	if trailers == "" {
		return
	}
	introduced, err := gitOut("rev-list", "-1", reviewedTip, "--not", firstParent)
	if err != nil || introduced == "" {
		return
	}
	for value := range strings.SplitSeq(trailers, "\x1f") {
		page := strings.TrimSpace(value)
		if page == "" || baselines[page] != "" {
			continue
		}
		content, err := gitOut("show", reviewedTip+":"+page)
		if err != nil {
			continue
		}
		fm, ok := parseFrontMatter(strings.Split(content, "\n"))
		if ok && len(fm.paths) > 0 && reviewedPathsMatch(reviewedTip, merge, page, fm.paths) {
			baselines[page] = merge
		}
	}
}

func reviewedPathsMatch(reviewed, merged, page string, paths []string) bool {
	args := append([]string{"diff", "--name-only", reviewed, merged, "--", page}, paths...)
	changed, err := gitOut(args...)
	return err == nil && changed == ""
}

// Recover the original baseline from the last first-parent change to the old
// field. Its parent still has the field if that change removed it.
func legacyBaseline(page string) string {
	change, err := gitOut("log", "-1", "--first-parent", "-G^verified: ", "--format=%H", "--", page)
	if err != nil || change == "" {
		return ""
	}
	for _, revision := range []string{change, change + "^1"} {
		if verified := legacyMarker(revision, page); verified != "" {
			return verified
		}
	}
	return ""
}

func legacyMarker(revision, page string) string {
	content, err := gitOut("show", revision+":"+page)
	if err != nil {
		return ""
	}
	fm, ok := parseFrontMatter(strings.Split(content, "\n"))
	if !ok {
		return ""
	}
	return fm.verified
}

func prVerifications(base string, pages []string) map[string]bool {
	reviewed := make(map[string]bool)
	if base == "" {
		return reviewed
	}
	cmd := exec.Command("git", "interpret-trailers", "--parse")
	cmd.Stdin = strings.NewReader(os.Getenv("DOCSCHECK_PR_BODY"))
	out, err := cmd.Output()
	if err != nil {
		errorf("parse PR body trailers: %v", err)
		return reviewed
	}
	if len(out) == 0 {
		return reviewed
	}
	tipTrailers, err := gitOut("show", "-s", "--format="+verificationTrailerFormat, "HEAD^2")
	if err != nil {
		errorf("read PR branch tip trailers: %v", err)
		return reviewed
	}
	tipPages := strings.Split(tipTrailers, "\x1f")
	known := make(map[string]bool, len(pages))
	for _, page := range pages {
		known[page] = true
	}
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || !strings.EqualFold(key, verificationTrailer) {
			continue
		}
		page := strings.TrimSpace(value)
		if !known[page] {
			errorf("PR %s names an unknown architecture page %q", verificationTrailer, page)
			continue
		}
		reviewed[page] = true
		if !slices.ContainsFunc(tipPages, func(value string) bool { return strings.TrimSpace(value) == page }) {
			errorf("%s: copy the %s trailer to the PR branch tip commit", page, verificationTrailer)
		}
	}
	return reviewed
}

// A page that still had the old marker on the base can migrate without
// claiming a new review. Subsequent edits must have a trailer.
func changedArchitecturePages(base string, pages []string) []string {
	if base == "" {
		return nil
	}
	changed, err := gitOut("diff", "--name-only", base, "HEAD", "--", "docs/architecture")
	if err != nil {
		errorf("find changed architecture pages: %v", err)
		return nil
	}
	changes := make(map[string]bool)
	for _, page := range strings.Split(changed, "\n") {
		changes[page] = true
	}
	var result []string
	for _, page := range pages {
		if changes[page] && legacyMarker(base, page) == "" {
			result = append(result, page)
		}
	}
	return result
}

func checkMergedVerifications(base string, pages []string, baselines map[string]string) {
	for _, page := range changedArchitecturePages(base, pages) {
		baseline := baselines[page]
		if baseline != "" {
			newCommit, err := gitOut("rev-list", "-1", baseline, "--not", base)
			if err != nil {
				errorf("%s: check merged verification: %v", page, err)
				continue
			}
			changed, err := gitOut("diff", "--name-only", baseline, "HEAD", "--", page)
			if err != nil {
				errorf("%s: compare merged verification: %v", page, err)
				continue
			}
			if newCommit != "" && changed == "" {
				continue
			}
		}
		errorf("%s: merged changes need a %s trailer", page, verificationTrailer)
	}
}

func checkArchitecture(prBase, pushBase string) {
	pages := architecturePages()
	baselines, err := verificationHistory()
	if err != nil {
		errorf("read architecture verification history: %v", err)
		return
	}
	reviewed := prVerifications(prBase, pages)
	for _, page := range changedArchitecturePages(prBase, pages) {
		if !reviewed[page] {
			errorf("%s: add %s to the PR body after checking the page against code", page, verificationTrailer)
		}
	}
	checkMergedVerifications(pushBase, pages, baselines)
	for _, p := range pages {
		fm, ok := parseFrontMatter(readLines(p))
		if !ok {
			errorf("%s: missing front matter (--- paths: [...] ---)", p)
			continue
		}
		if len(fm.paths) == 0 {
			errorf("%s: front matter has no `paths`", p)
			continue
		}
		for _, cp := range fm.paths {
			if _, err := os.Stat(cp); err != nil {
				errorf("%s: path %q in front matter does not exist", p, cp)
			}
		}
		if fm.verified != "" {
			errorf("%s: remove the legacy verified field and use a %s trailer", p, verificationTrailer)
		}
		baseline := baselines[p]
		if reviewed[p] {
			// Pull request checkouts have a synthetic merge commit with the PR
			// head as the second parent. Require the reviewed scope to match.
			if !reviewedPathsMatch("HEAD^2", "HEAD", p, fm.paths) {
				errorf("%s: the PR head differs from the merge preview under the reviewed paths; update the branch and review again", p)
				continue
			}
			baseline = "HEAD"
		}
		if baseline == "" {
			baseline = legacyBaseline(p)
		}
		if baseline == "" {
			errorf("%s: no %s verification baseline", p, verificationTrailer)
			continue
		}
		if _, err := gitOut("cat-file", "-e", baseline+"^{commit}"); err != nil {
			warnf("%s: legacy verification commit %q is unavailable; review the page and record a %s trailer", p, baseline, verificationTrailer)
			continue
		}
		args := append([]string{"diff", "--name-only", baseline, "--"}, fm.paths...)
		out, err := gitOut(args...)
		if err != nil {
			errorf("%s: compare tracked paths against %s: %v", p, baseline, err)
			continue
		}
		if out != "" {
			files := strings.Split(out, "\n")
			more := ""
			if len(files) > 3 {
				more = fmt.Sprintf(" (+%d more)", len(files)-3)
				files = files[:3]
			}
			warnf("%s: stale — code changed since %s: %s%s", p, short(baseline), strings.Join(files, ", "), more)
		}
	}
}

func short(s string) string {
	if len(s) > 9 {
		return s[:9]
	}
	return s
}

// ---------- rule: decisions ----------

var decisionNum = regexp.MustCompile(`^(\d{4})-`)

func checkDecisions() {
	ledger := strings.Join(readLines("docs/decisions/README.md"), "\n")
	if ledger == "" {
		errorf("docs/decisions/README.md (the ledger) is missing")
	}
	for _, dir := range []string{"proposed", "archive"} {
		entries, _ := os.ReadDir(filepath.Join("docs/decisions", dir))
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".md") || !decisionNum.MatchString(name) {
				continue
			}
			p := "docs/decisions/" + dir + "/" + name
			if !strings.Contains(ledger, dir+"/"+name) {
				errorf("%s is not listed in the ledger docs/decisions/README.md", p)
			}
			lines := readLines(p)
			status, landed := "", ""
			for _, l := range lines {
				if strings.HasPrefix(l, "- 状态") && status == "" {
					status = l
				}
				if strings.HasPrefix(l, "- 落地") && landed == "" {
					landed = l
				}
			}
			if dir == "archive" {
				if !strings.Contains(status, "已归档") {
					errorf("%s: status line must say 已归档", p)
				}
				ok := false
				for _, m := range mdLink.FindAllStringSubmatch(landed, -1) {
					t := m[1]
					if j := strings.Index(t, "#"); j >= 0 {
						t = t[:j]
					}
					full := filepath.ToSlash(filepath.Join(filepath.Dir(p), t))
					if _, err := os.Stat(full); err == nil &&
						(strings.HasPrefix(full, "docs/architecture/") || strings.HasPrefix(full, "docs/contracts/")) {
						ok = true
					}
				}
				if !ok {
					errorf("%s: archived decision needs a `- 落地：` line linking existing docs/architecture or docs/contracts pages", p)
				}
			} else if strings.Contains(status, "已归档") {
				errorf("%s: status says 已归档 but file is still in proposed/", p)
			}
		}
	}
}
