package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPRVerificationSurvivesMergeWithoutPRBody(t *testing.T) {
	repo := t.TempDir()
	t.Chdir(repo)
	t.Setenv("GIT_DIR", filepath.Join(repo, ".git"))
	t.Setenv("GIT_WORK_TREE", repo)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(repo, ".git", "index"))
	t.Setenv("GIT_AUTHOR_NAME", "Docs Check")
	t.Setenv("GIT_AUTHOR_EMAIL", "docscheck@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "Docs Check")
	t.Setenv("GIT_COMMITTER_EMAIL", "docscheck@example.invalid")
	t.Cleanup(func() { errs, warns = nil, nil })

	page := "docs/architecture/example.md"
	trailer := verificationTrailer + ": " + page
	t.Setenv("DOCSCHECK_PR_BODY", "Review the architecture page.\n\n"+trailer+"\n")

	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}

	git("init", "--quiet", "--initial-branch=main")
	git("-c", "commit.gpgSign=false", "commit", "--quiet", "--allow-empty", "-m", "Base")
	base := git("rev-parse", "HEAD")
	if err := os.MkdirAll(filepath.Dir(page), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(page, []byte("---\npaths:\n  - docs\n---\n# Example page\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "--", page)
	tree := git("write-tree")
	unreviewed := git("commit-tree", tree, "-p", base, "-m", "Update architecture page")
	reviewed := git("commit-tree", tree, "-p", unreviewed, "-m", "Record architecture review", "-m", trailer)

	for _, tc := range []struct {
		name string
		tip  string
		ok   bool
	}{
		{name: "PR body only", tip: unreviewed},
		{name: "trailer on branch tip", tip: reviewed, ok: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			merge := git("commit-tree", tree, "-p", base, "-p", tc.tip, "-m", "Merge pull request")
			git("reset", "--hard", merge)

			errs, warns = nil, nil
			checkArchitecture(base, "", "")
			if !tc.ok {
				if len(errs) != 1 || !strings.Contains(errs[0], "branch tip commit") {
					t.Fatalf("expected missing branch tip trailer error, got %v", errs)
				}
				return
			}
			if len(errs) > 0 || len(warns) > 0 {
				t.Fatalf("PR check returned errors %v and warnings %v", errs, warns)
			}

			checkArchitecture("", base, "")
			if len(errs) > 0 || len(warns) > 0 {
				t.Fatalf("push check returned errors %v and warnings %v", errs, warns)
			}
		})
	}
}
