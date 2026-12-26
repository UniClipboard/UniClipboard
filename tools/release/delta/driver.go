// Package driver authenticates release archives and proves that the patch reproduces the target.
package driver

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

// Codec binds the release-only compiler to the exact signatures of the pinned mygo package.
type Codec struct {
	ParsePublicKey func(string) (ed25519.PublicKey, error)
	Verify         func(ed25519.PublicKey, []byte, string) error
	Compare        func(string, string) int
	ExtractArchive func(io.Reader, string) error
	WriteDelta     func(io.Writer, string, string, string, string, []string) error
	ApplyDelta     func(io.ReaderAt, int64, string, string, string, string) error
}

type archive struct {
	File, Version, SHA256, Signature string
	Build                            int
	Size                             int64
}

func (a archive) number() string { return fmt.Sprintf("%s-build.%d", a.Version, a.Build) }

type request struct {
	Base, Target          archive
	Platform, Key, Output string
}

type entry struct {
	Mode       fs.FileMode
	Hash, Link string
	Size       int64
}

func digest(f *os.File) ([]byte, error) {
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

func tree(dir string) (map[string]entry, error) {
	files := map[string]entry{}
	err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == dir {
			return err
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		item := entry{Mode: info.Mode()}
		switch {
		case d.IsDir():
		case info.Mode().IsRegular():
			f, err := os.Open(name)
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			sum, err := digest(f)
			if err != nil {
				return err
			}
			item.Hash = hex.EncodeToString(sum)
			item.Size = info.Size()
		case info.Mode()&os.ModeSymlink != 0:
			item.Link, err = os.Readlink(name)
			if err != nil {
				return err
			}
		default:
			return errors.New("invalid tree entry")
		}
		files[filepath.ToSlash(rel)] = item
		return nil
	})
	return files, err
}

func (update Codec) extract(a archive, pub ed25519.PublicKey, platform, dir string) (string, error) {
	f, err := os.Open(a.File)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || a.Size <= 0 || a.Size > 512<<20 || info.Size() != a.Size {
		return "", errors.New("invalid archive size")
	}
	sum, err := digest(f)
	if err != nil || hex.EncodeToString(sum) != a.SHA256 || update.Verify(pub, sum, a.Signature) != nil {
		return "", errors.New("archive verification failed")
	}
	if _, err := f.Seek(0, 0); err != nil {
		return "", err
	}
	if err := update.ExtractArchive(f, dir); err != nil {
		return "", err
	}
	identity := "release-identity.json"
	if strings.HasPrefix(platform, "darwin-") {
		all, err := os.ReadDir(dir)
		if err != nil || len(all) != 1 || !all[0].IsDir() || !strings.HasSuffix(all[0].Name(), ".app") {
			return "", errors.New("expected one app bundle")
		}
		dir = filepath.Join(dir, all[0].Name())
		identity = "Contents/Resources/release-identity.json"
	}
	if err := validateIdentity(dir, identity, platform, a); err != nil {
		return "", err
	}
	return dir, nil
}

func validateIdentity(dir, identity, platform string, a archive) error {
	found := false
	err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(platform, "windows-") && filepath.Dir(name) == dir && (strings.EqualFold(d.Name(), "portable.dat") || strings.EqualFold(d.Name(), "data")) {
			return errors.New("portable state in update")
		}
		if !strings.EqualFold(d.Name(), "release-identity.json") {
			return nil
		}
		if found || name != filepath.Join(dir, identity) || !d.Type().IsRegular() {
			return errors.New("unexpected identity")
		}
		found = true
		return nil
	})
	if err != nil {
		return err
	}
	var id struct {
		Product string `json:"product"`
		Version string `json:"version"`
		Build   int    `json:"build_number"`
		Target  string `json:"target"`
	}
	file := filepath.Join(dir, identity)
	stat, err := os.Lstat(file)
	if err != nil || !found || stat.Size() > 16384 {
		return errors.New("invalid release identity")
	}
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &id) != nil || id.Product != "desktop" || id.Target != platform || id.Version != a.Version || id.Build != a.Build {
		return errors.New("release identity mismatch")
	}
	return nil
}

func (update Codec) generate(r request, dir string) error {
	pub, err := update.ParsePublicKey(r.Key)
	if err != nil {
		return err
	}
	from, to := r.Base.number(), r.Target.number()
	if update.Compare(from, to) >= 0 {
		return errors.New("expected an older base")
	}

	base, err := update.extract(r.Base, pub, r.Platform, filepath.Join(dir, "base"))
	if err != nil {
		return err
	}
	target, err := update.extract(r.Target, pub, r.Platform, filepath.Join(dir, "target"))
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(r.Output), ".delta-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	defer func() { _ = f.Close() }()
	if err := update.WriteDelta(f, from, to, base, target, nil); err != nil {
		return err
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if size >= r.Target.Size {
		return errors.New("patch does not save bytes")
	}
	stage := filepath.Join(dir, "reconstructed")
	if err := update.ApplyDelta(f, size, from, to, base, stage); err != nil {
		return err
	}
	expected, err := tree(target)
	if err != nil {
		return err
	}
	actual, err := tree(stage)
	if err != nil {
		return err
	}
	if !maps.Equal(expected, actual) {
		return errors.New("reconstructed tree mismatch")
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	sum, err := digest(f)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Link(f.Name(), r.Output); err != nil {
		return err
	}
	for name, e := range expected {
		if filepath.Base(name) == "release-identity.json" {
			return json.MarshalWrite(os.Stdout, map[string]any{
				"from": from, "version": to, "platform": r.Platform, "format": "mygo.delta",
				"size": size, "sha256": hex.EncodeToString(sum),
				"identity": map[string]any{"path": name, "size": e.Size, "sha256": e.Hash},
			})
		}
	}
	return errors.New("missing release identity")
}

// Run reads a single generation request and emits its verified metadata.
func (update Codec) Run() error {
	var r request
	if err := json.UnmarshalRead(os.Stdin, &r, json.MatchCaseInsensitiveNames(true)); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "desktop-delta-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	return update.generate(r, dir)
}
