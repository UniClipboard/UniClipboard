// Package snapshot freezes benchmark inputs without switching the checkout.
package snapshot

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/e2e/sourcecapture"
)

var ErrRevision = errors.New("cannot resolve benchmark revision")

// Identity binds the product commit to the actual build tree, including the harness.
type Identity struct {
	Commit      string `json:"commit"`
	Hash        string `json:"input_sha256"`
	Harness     string `json:"harness_sha256"`
	WorkingTree bool   `json:"working_tree"`
}

// Freeze writes to a new or empty absolute directory. Pass an empty ref for
// working tree inputs or a Git revision for committed product inputs. Both
// modes take the benchmark and native fixtures from the current checkout.
func Freeze(ctx context.Context, root, dest, ref string, fixtures ...string) (Identity, error) {
	if !filepath.IsAbs(dest) {
		return Identity{}, errors.New("snapshot destination must be absolute")
	}
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return Identity{}, err
	}
	info, err := os.Lstat(dest)
	if err != nil || !info.IsDir() {
		return Identity{}, errors.New("snapshot destination must be a directory")
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		return Identity{}, err
	}
	if len(entries) > 0 {
		return Identity{}, errors.New("snapshot destination must be empty")
	}

	dirs := []string{"tools/bench", "e2e", "app/desktop/prototype/helper"}
	harness := slices.Concat(dirs, fixtures)
	var tracked []string
	untracked := []string{"app", "bindings", "cmd", "engine", "internal", "plugin", "plugins", "sourceapp", ":(glob)*.go", "go.mod", "go.sum", "go.work", "go.work.sum"}
	var commit string
	if ref != "" {
		commit, err = exportRevision(ctx, root, dest, ref, harness)
		if err != nil {
			return Identity{}, err
		}
		tracked = harness
		untracked = nil
	}
	source, err := sourcecapture.Capture(ctx, root, dest, tracked, append(untracked, harness...))
	if err != nil {
		return Identity{}, err
	}
	if ref == "" {
		commit = source.Head
	}
	hash, err := treeHash(ctx, dest)
	if err != nil {
		return Identity{}, err
	}
	h := sha256.New()
	for _, name := range dirs {
		sum, err := treeHash(ctx, filepath.Join(dest, name))
		if err != nil {
			return Identity{}, err
		}
		_, _ = io.WriteString(h, sum)
	}
	for _, name := range fixtures {
		data, err := os.ReadFile(filepath.Join(dest, name))
		if err != nil {
			return Identity{}, err
		}
		_, _ = fmt.Fprintf(h, "%s\x00%x\n", name, sha256.Sum256(data))
	}
	return Identity{Commit: commit, Hash: hash, Harness: hex.EncodeToString(h.Sum(nil)), WorkingTree: ref == ""}, nil
}

// Verify catches a workload modifying inputs before a later build.
func (id Identity) Verify(ctx context.Context, root string) error {
	hash, err := treeHash(ctx, root)
	if err != nil {
		return err
	}
	if hash != id.Hash {
		return errors.New("benchmark inputs changed during execution")
	}
	return nil
}

func exportRevision(ctx context.Context, root, dest, ref string, harness []string) (string, error) {
	resolve := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	resolve.Dir = root
	output, err := resolve.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", ErrRevision
	}
	commit := strings.TrimSpace(string(output))
	args := []string{"archive", "--format=tar", commit, "--", "."}
	for _, path := range harness {
		args = append(args, ":(exclude)"+path)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	stream, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	err = extract(stream, dest)
	_ = stream.Close()
	waitErr := cmd.Wait()
	if err != nil {
		return "", err
	}
	if waitErr != nil {
		return "", fmt.Errorf("export benchmark revision: %w", waitErr)
	}
	return commit, nil
}

func extract(stream io.Reader, dest string) error {
	archive := tar.NewReader(stream)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			// Drain Git's trailing tar padding before waiting for the subprocess.
			_, err = io.Copy(io.Discard, stream)
			return err
		}
		if err != nil {
			return err
		}
		if header.Typeflag == tar.TypeDir || header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name, err := filepath.Localize(header.Name)
		if err != nil || header.Typeflag != tar.TypeReg {
			return errors.New("unsupported benchmark archive entry")
		}
		target := filepath.Join(dest, name)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, header.FileInfo().Mode().Perm()&0o700)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(file, archive)
		if err := errors.Join(copyErr, file.Close()); err != nil {
			return err
		}
	}
}

// Hash sorted relative names, executable bits and file digests. Exclude
// timestamps, the destination path and Git metadata from the identity.
func treeHash(ctx context.Context, dest string) (string, error) {
	tree := os.DirFS(dest)
	hash := sha256.New()
	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		data, err := fs.ReadFile(tree, name)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(hash, "%s\x00%t\x00%x\n", name, info.Mode()&0o100 != 0, sha256.Sum256(data))
		return nil
	})
	return hex.EncodeToString(hash.Sum(nil)), err
}
