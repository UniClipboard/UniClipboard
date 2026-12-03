package desktopprocess

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	paths "github.com/uniclipboard/unic/internal/localpaths"
)

const roleManifestName = "desktop-roles.json"

type roleManifest struct {
	version       int
	desktopSHA256 string
	helperSHA256  string
}

type installedFile struct {
	path, hash string
	stamp      fileStamp
}

type roleInstallation struct {
	manifest installedFile
	desktop  installedFile
	helper   installedFile
}

var installation struct {
	once sync.Once
	pair *roleInstallation
	err  error
}

// VerifyInstallation checks the required identity of a split Desktop build.
func VerifyInstallation() error {
	program, hash, err := selfExecutable()
	if err != nil {
		return err
	}
	_, err = currentRoleInstallation(program, hash)
	return err
}

// RequireSplitInstallation checks that the caller is the installed private helper.
func RequireSplitInstallation() error {
	program, hash, err := selfExecutable()
	if err != nil {
		return err
	}
	if !samePath(filepath.Base(program), roleBinaryName("unic-helper")) {
		return errors.New("invalid private helper executable name")
	}
	_, err = currentRoleInstallation(program, hash)
	return err
}

func roleBinaryName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func roleManifestLocation(dir string) (path, bundle string) {
	contents := filepath.Dir(dir)
	app := filepath.Dir(contents)
	if runtime.GOOS == "darwin" && filepath.Base(dir) == "MacOS" &&
		filepath.Base(contents) == "Contents" && strings.HasSuffix(app, ".app") {
		return filepath.Join(contents, "Resources", roleManifestName), app
	}
	return filepath.Join(dir, roleManifestName), ""
}

func currentRoleInstallation(program, hash string) (*roleInstallation, error) {
	installation.once.Do(func() {
		dir := filepath.Dir(program)
		isHelper := samePath(filepath.Base(program), roleBinaryName("unic-helper"))
		path, bundle := roleManifestLocation(dir)
		if !SplitTrayBuild && !isHelper {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				installation.err = errors.New("desktop role manifest requires a split Desktop build")
			}
			return
		}
		installation.pair, installation.err = readRoleInstallation(dir, path, bundle)
		if installation.err != nil {
			return
		}
		member := installation.pair.member(program)
		if member == nil || member.hash != hash {
			installation.err = errors.New("running executable does not match its desktop role manifest")
		}
	})
	if installation.err != nil {
		return nil, installation.err
	}
	if err := installation.pair.verify(); err != nil {
		return nil, err
	}
	return installation.pair, nil
}

func readRoleInstallation(dir, path, bundle string) (*roleInstallation, error) {
	const maxManifestSize = 4096
	canonical, err := paths.EvalSymlinks(filepath.Dir(path))
	if err != nil || !samePath(canonical, filepath.Dir(path)) {
		return nil, errors.New("invalid desktop role manifest directory")
	}
	entry, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("split Desktop requires a desktop role manifest")
	}
	if err != nil {
		return nil, err
	}
	if !entry.Mode().IsRegular() || entry.Size() > maxManifestSize {
		return nil, errors.New("invalid desktop role manifest file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(entry, opened) {
		return nil, errors.New("desktop role manifest changed during open")
	}
	stamp, ok := fdFileStamp(file)
	if !ok {
		return nil, errors.New("desktop role manifest identity unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxManifestSize+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxManifestSize {
		return nil, errors.New("desktop role manifest too large")
	}
	manifest, err := decodeRoleManifest(raw)
	if err != nil {
		return nil, err
	}
	if bundle == "" && manifest.desktopSHA256 == "" {
		return nil, errors.New("desktop role manifest is missing the desktop digest")
	}
	desktop, err := readInstalledExecutable(filepath.Join(dir, roleBinaryName("unic-desktop")), manifest.desktopSHA256)
	if err != nil {
		return nil, err
	}
	helper, err := readInstalledExecutable(filepath.Join(dir, roleBinaryName("unic-helper")), manifest.helperSHA256)
	if err != nil {
		return nil, err
	}
	if desktop.hash == helper.hash {
		return nil, errors.New("desktop and helper roles require distinct executable builds")
	}
	sum := sha256.Sum256(raw)
	pair := &roleInstallation{
		manifest: installedFile{path: path, hash: hex.EncodeToString(sum[:]), stamp: stamp},
		desktop:  desktop, helper: helper,
	}
	if bundle != "" {
		// The signed resource seal covers this manifest. The main executable
		// is signed with the bundle after the manifest is written.
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", "--deep", bundle).Run(); err != nil {
			return nil, errors.New("desktop role manifest requires a valid bundle signature")
		}
	}
	return pair, pair.verify()
}

func decodeRoleManifest(raw []byte) (roleManifest, error) {
	var manifest roleManifest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	invalid := errors.New("invalid desktop role manifest")
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return manifest, invalid
	}
	seen := map[string]bool{}
	for decoder.More() {
		token, err := decoder.Token()
		field, ok := token.(string)
		if err != nil || !ok || seen[field] {
			return manifest, invalid
		}
		seen[field] = true
		switch field {
		case "version":
			err = decoder.Decode(&manifest.version)
		case "desktop_sha256":
			err = decoder.Decode(&manifest.desktopSHA256)
			if !validDigest(manifest.desktopSHA256) {
				return manifest, invalid
			}
		case "helper_sha256":
			err = decoder.Decode(&manifest.helperSHA256)
		default:
			return manifest, invalid
		}
		if err != nil {
			return manifest, invalid
		}
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return manifest, invalid
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) || manifest.version != 1 || !validDigest(manifest.helperSHA256) {
		return manifest, invalid
	}
	return manifest, nil
}

func validDigest(hash string) bool {
	if len(hash) != 2*sha256.Size || hash != strings.ToLower(hash) {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil
}

func readInstalledExecutable(path, wantHash string) (installedFile, error) {
	stamp, ok := regularFileStamp(path)
	if !ok {
		return installedFile{}, fmt.Errorf("desktop role %s must be a regular file", filepath.Base(path))
	}
	hash, hashed, stable, err := hashFileWithStamp(path)
	if err != nil {
		return installedFile{}, err
	}
	if current, ok := regularFileStamp(path); !stable || !ok || current != stamp || hashed != stamp || wantHash != "" && hash != wantHash {
		return installedFile{}, fmt.Errorf("desktop role %s does not match its manifest", filepath.Base(path))
	}
	return installedFile{path: path, hash: hash, stamp: stamp}, nil
}

func regularFileStamp(path string) (fileStamp, bool) {
	entry, err := os.Lstat(path)
	if err != nil || !entry.Mode().IsRegular() {
		return fileStamp{}, false
	}
	return statFileStamp(path)
}

func (pair *roleInstallation) member(path string) *installedFile {
	if samePath(path, pair.desktop.path) {
		return &pair.desktop
	}
	if samePath(path, pair.helper.path) {
		return &pair.helper
	}
	return nil
}

func (pair *roleInstallation) owner(role Role) *installedFile {
	if role == Helper {
		return &pair.helper
	}
	return &pair.desktop
}

func (pair *roleInstallation) generationID() string {
	if pair == nil {
		return ""
	}
	return pair.manifest.hash
}

func (pair *roleInstallation) verify() error {
	if pair == nil {
		return nil
	}
	dir := filepath.Dir(pair.manifest.path)
	if resolved, err := paths.EvalSymlinks(dir); err != nil || !samePath(resolved, dir) {
		return fmt.Errorf("%w: desktop role manifest directory changed", ErrStaleBuild)
	}
	for _, file := range []*installedFile{&pair.manifest, &pair.desktop, &pair.helper} {
		if err := file.verify(); err != nil {
			return err
		}
	}
	return nil
}

func (file *installedFile) assign(info Info) Info {
	info.BinaryPath, info.BinarySHA256 = file.path, file.hash
	return info
}

func (file *installedFile) verify() error {
	current, ok := regularFileStamp(file.path)
	if ok && current == file.stamp {
		return nil
	}
	if ok && current.dev == file.stamp.dev && current.ino == file.stamp.ino && current.size == file.stamp.size {
		if hash, stamp, stable, err := hashFileWithStamp(file.path); err == nil && stable && stamp == current && hash == file.hash {
			return nil
		}
	}
	return fmt.Errorf("%w: %s changed", ErrStaleBuild, filepath.Base(file.path))
}
