// Package sourcecapture freezes working tree inputs for isolated builds.
package sourcecapture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

type Identity struct {
	Head     string            `json:"head"`
	Files    map[string]string `json:"sha256"`
	BuildVCS bool              `json:"build_vcs"`
	CGO      bool              `json:"cgo"`
	Links    map[string]string `json:"materialized_links,omitempty"`
}

func digest(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func git(ctx context.Context, root string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	return cmd.Output()
}

func sourceFiles(ctx context.Context, root string, tracked, untracked []string) ([]string, error) {
	files := map[string]bool{}
	for _, args := range [][]string{
		append([]string{"ls-files", "-z", "--"}, tracked...),
		append([]string{"ls-files", "-z", "--others", "--exclude-standard", "--"}, untracked...),
	} {
		b, err := git(ctx, root, args...)
		if err != nil {
			return nil, err
		}
		for f := range strings.SplitSeq(string(b), "\x00") {
			if f != "" && !strings.Contains(f, "/__pycache__/") {
				files[f] = true
			}
		}
	}
	out := make([]string, 0, len(files))
	for f := range files {
		out = append(out, f)
	}
	sort.Strings(out)
	return out, nil
}

// Capture copies selected Git paths and verifies them again after copying.
// Empty tracked pathspecs select the entire index.
func Capture(ctx context.Context, root, dest string, tracked, untracked []string) (Identity, error) {
	result := Identity{Files: map[string]string{}, Links: map[string]string{}}
	b, err := git(ctx, root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return result, err
	}
	result.Head = strings.TrimSpace(string(b))
	files, err := sourceFiles(ctx, root, tracked, untracked)
	if err != nil {
		return result, err
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return result, err
	}
	for _, name := range files {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if err := result.copyFile(canonical, dest, name); err != nil {
			return result, err
		}
	}
	again, err := sourceFiles(ctx, root, tracked, untracked)
	if err != nil || !slices.Equal(files, again) {
		return result, errors.New("source_changed_while_snapshotting")
	}
	if err := result.verify(ctx, canonical); err != nil {
		return result, fmt.Errorf("source_changed_while_snapshotting: %w", err)
	}
	return result, nil
}

func (s Identity) copyFile(root, dest, name string) error {
	path := filepath.Join(root, filepath.FromSlash(name))
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		s.Files[name] = "deleted"
		return nil
	}
	if err != nil {
		return errors.New("source_stat_failed")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return errors.New("source_link_resolution_failed")
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil || !filepath.IsLocal(relative) {
		return errors.New("source_link_leaves_repository")
	}
	if resolved != path {
		s.Links[name] = filepath.ToSlash(relative)
		info, err = os.Stat(resolved)
		if err != nil {
			return errors.New("source_link_stat_failed")
		}
	}
	if !info.Mode().IsRegular() {
		return errors.New("source_requires_regular_files")
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return errors.New("source_read_failed")
	}
	s.Files[name] = digest(data)
	to := filepath.Join(dest, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	return os.WriteFile(to, data, info.Mode().Perm())
}

// Check verifies the files recorded at capture time.
func Check(root string, s Identity) error {
	return s.verify(context.Background(), root)
}

func (s Identity) verify(ctx context.Context, root string) error {
	for name, sha := range s.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if sha == "deleted" && os.IsNotExist(err) {
			continue
		}
		if err != nil || digest(data) != sha {
			return errors.New("frozen_source_changed")
		}
	}
	return nil
}
