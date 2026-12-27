package luascripts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"
	"golang.org/x/mod/semver"

	"github.com/uniclipboard/unic/internal/downloadproxy"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/luaplugin"
	"github.com/uniclipboard/unic/plugin"
)

type InstallOptions struct {
	Host          HostLookup
	Selection     *api.MarketplaceSelection
	Repository    string
	Ref           string
	Path          string
	MirrorURL     string
	DownloadProxy string
	Build         bool
	Replace       bool
}

// Only a matching v1 entry can authorize a mutable reference for a selection.
func (o InstallOptions) legacyReference(root string) bool {
	rec, err := readMarketplaceCache(marketplaceCachePath(root))
	if err != nil || rec.Catalog.Version != 1 {
		return false
	}
	for _, entry := range rec.Catalog.Plugins {
		if entry.ID == o.Selection.ID && entry.Version == o.Selection.Version && entry.Repository == o.Repository && entry.Ref == o.Ref && entry.Path == o.Path {
			return true
		}
	}
	return false
}

type installedPlugin struct {
	Repository string           `json:"repository"`
	Commit     string           `json:"commit"`
	Path       string           `json:"path,omitempty"`
	Version    string           `json:"version"`
	API        int              `json:"api_version"`
	Source     string           `json:"source"`
	Manifest   string           `json:"manifest_sha256"`
	Digest     string           `json:"sha256"`
	GOOS       string           `json:"goos,omitempty"`
	GOARCH     string           `json:"goarch,omitempty"`
	Release    string           `json:"release,omitempty"`
	Asset      string           `json:"asset,omitempty"`
	Toolchain  string           `json:"toolchain,omitempty"`
	ModuleSum  string           `json:"module_sum_sha256,omitempty"`
	Previous   *installedPlugin `json:"previous,omitempty"`
}

var commitPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)

func installedDir(root string) string { return filepath.Join(filepath.Dir(root), "installed") }

func readLock(dir string) (map[string]installedPlugin, error) {
	r, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]installedPlugin{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	raw, err := readFile(r, "installed.lock", 1<<20)
	if _, statErr := r.Lstat("installed.lock"); errors.Is(statErr, os.ErrNotExist) {
		return map[string]installedPlugin{}, nil
	}
	var lock map[string]installedPlugin
	if err != nil || json.Unmarshal(raw, &lock) != nil || lock == nil {
		return nil, errors.New("invalid plugin installation lock")
	}
	for id, pin := range lock {
		if !ValidID(id) || !validInstallation(pin) ||
			pin.Previous != nil && (!validInstallation(*pin.Previous) || pin.Previous.Previous != nil || pin.Previous.Repository != pin.Repository || pin.Previous.Path != pin.Path) {
			return nil, errors.New("invalid plugin installation lock")
		}
	}
	return lock, nil
}

func validInstallation(pin installedPlugin) bool {
	return commitPattern.MatchString(pin.Commit) && hashPattern.MatchString(pin.Manifest) && hashPattern.MatchString(pin.Digest)
}

func writeLock(dir string, lock map[string]installedPlugin) error {
	raw, err := json.MarshalIndent(lock, "", "  ")
	if err != nil {
		return err
	}
	if len(raw) > 1<<20 {
		return errors.New("plugin installation lock is full")
	}
	return atomicWrite(dir, "installed.lock", raw)
}

// LockInstallation serializes desktop ownership release with CLI and service installs.
func LockInstallation(root string) (func(), error) {
	dir := installedDir(root)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return lockedfile.MutexAt(filepath.Join(dir, ".lock")).Lock()
}

// LockCompatible keeps ownership stable from the last host check through execution.
func LockCompatible(root string, host HostLookup, req plugin.HostRequirements) (func(), error) {
	unlock, err := LockInstallation(root)
	if err != nil {
		return nil, err
	}
	if err := host.Check(req); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

func editLock(root string) (string, map[string]installedPlugin, func(), error) {
	dir := installedDir(root)
	unlock, err := LockInstallation(root)
	if err != nil {
		return "", nil, nil, err
	}
	lock, err := readLock(dir)
	if err != nil {
		unlock()
		return "", nil, nil, err
	}
	return dir, lock, unlock, nil
}

func Install(ctx context.Context, root string, o InstallOptions) (string, error) {
	return InstallWithActivation(ctx, root, o, nil)
}

// PreparedInstall holds a downloaded and validated plugin bundle in a private
// staging directory ready to be committed under lock. Callers must call Close
// when finished to clean up any remaining staging files.
type PreparedInstall struct {
	root             string
	dir              string
	stage            string
	bundle           string
	id               string
	commit           string
	replace          bool
	pin              installedPlugin
	alreadyInstalled bool
	marketplace      bool
	host             HostLookup
	required         plugin.HostRequirements
}

// Close removes the private staging directory created during PrepareInstall.
func (p *PreparedInstall) Close() error {
	if p == nil || p.stage == "" {
		return nil
	}
	err := os.RemoveAll(p.stage)
	p.stage = ""
	return err
}

// PrepareInstall downloads, validates, and builds a plugin inside a private
// staging directory without holding the installation lock. Call Commit under
// the service lock to publish the prepared bundle.
func PrepareInstall(ctx context.Context, root string, o InstallOptions) (*PreparedInstall, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	repo, err := openGitHub(o.Repository)
	if err != nil {
		return nil, err
	}
	mirror, err := resolveMirrorURL(o.MirrorURL)
	if err != nil {
		return nil, err
	}
	transport, closeIdle, err := downloadproxy.Open(o.DownloadProxy)
	if err != nil {
		return nil, err
	}
	defer closeIdle()
	repo.transport = transport
	repo.mirror = mirror
	repo.mirrorDeadline = mirrorInstallDeadline(ctx, time.Now())
	if o.Path != "" && !localPath(o.Path) {
		return nil, errors.New("invalid plugin repository path")
	}
	commit, err := repo.commit(ctx, o.Ref)
	if err != nil {
		return nil, err
	}
	dir := installedDir(root)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(dir, ".stage-*")
	if err != nil {
		return nil, err
	}
	keepStage := false
	defer func() {
		if !keepStage {
			_ = os.RemoveAll(stage)
		}
	}()
	source := filepath.Join(stage, "source")
	if err := repo.source(ctx, commit, source); err != nil {
		return nil, err
	}
	work := filepath.Join(source, o.Path)
	script, err := ReadManifest(work, true)
	if err != nil {
		return nil, err
	}
	id := script.Manifest.ID
	req := requirements(script.Manifest.HostRequirements, repo.location, commit)
	if err := o.Host.Check(req); err != nil {
		return nil, err
	}
	if selected := o.Selection; selected != nil && (!validVersion(selected.Version) || selected.ID != id || selected.Version != script.Manifest.Version || selected.HostRequirements != req || (o.Ref != commit && !o.legacyReference(root))) {
		return nil, errors.New("marketplace selection does not match pinned manifest")
	}
	pin := installedPlugin{Repository: repo.location, Commit: commit, Path: o.Path, Version: script.Manifest.Version, API: script.Manifest.APIVersion}
	raw, err := os.ReadFile(filepath.Join(work, ManifestFile))
	if err != nil {
		return nil, err
	}
	pin.Manifest = digest(raw)

	// Fast-fail conflict checks before downloading release binaries or running
	// go build; Commit re-checks everything under the installation lock.
	local, _ := scanLocal(root)
	if _, exists := local[id]; exists {
		return nil, errors.New("plugin ID already exists in the local Lua directory")
	}
	if lock, lockErr := readLock(dir); lockErr == nil {
		if old, ok := lock[id]; ok {
			if o.Selection != nil && validVersion(old.Version) && semver.Compare("v"+pin.Version, "v"+old.Version) < 0 {
				return nil, errors.New("marketplace downgrade refused")
			}
			if old.Repository != pin.Repository || old.Path != pin.Path {
				return nil, errors.New("plugin ID belongs to another repository or path")
			}
			if old.Commit == commit {
				if _, err := readInstalled(dir, id, old); err != nil {
					return nil, err
				}
				keepStage = true
				return &PreparedInstall{
					host:             o.Host,
					required:         req,
					marketplace:      o.Selection != nil,
					root:             root,
					dir:              dir,
					stage:            stage,
					id:               id,
					commit:           commit,
					replace:          o.Replace,
					pin:              pin,
					alreadyInstalled: true,
				}, nil
			}
			if !o.Replace {
				return nil, errors.New("plugin is installed at a different commit; use --replace")
			}
		}
	}

	bundle := filepath.Join(stage, "bundle")
	if err := os.Mkdir(bundle, 0700); err != nil {
		return nil, err
	}
	_, iconPNG := script.DisplayIcon()
	names := []string{ManifestFile, script.Manifest.SettingsSchema}
	switch script.Manifest.Kind {
	case "lua":
		m := script.Manifest
		p, err := luaplugin.New(luaplugin.Spec{ID: id, Version: m.Version, APIVersion: m.APIVersion, Capabilities: m.Capabilities, Source: script.Source})
		if err != nil {
			return nil, errors.New("plugin failed Lua validation")
		}
		_ = p.Close(ctx)
		names = append(names, m.Entry)
		pin.Source, pin.Digest = "lua", digest([]byte(script.Source))
	case "go":
		if err := repo.prepareGo(ctx, stage, work, bundle, script.Manifest, o.Build, &pin, func() (func(), error) { return LockCompatible(root, o.Host, req) }); err != nil {
			return nil, err
		}
	}
	for _, name := range names {
		if name != "" {
			if err := copyPluginFile(filepath.Join(work, name), filepath.Join(bundle, name), 0600); err != nil {
				return nil, err
			}
		}
	}
	if len(iconPNG) != 0 {
		iconPath := filepath.Join(bundle, installedDisplayIcon)
		if _, err := os.Lstat(iconPath); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(iconPath, iconPNG, 0600); err != nil {
				return nil, errors.New("could not stage the plugin icon")
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	keepStage = true
	return &PreparedInstall{
		host:        o.Host,
		required:    req,
		marketplace: o.Selection != nil,
		root:        root,
		dir:         dir,
		stage:       stage,
		bundle:      bundle,
		id:          id,
		commit:      commit,
		replace:     o.Replace,
		pin:         pin,
	}, nil
}

// Commit atomically installs a prepared bundle into installed.lock and runs
// activate when replacing a previous installation.
func (p *PreparedInstall) Commit(ctx context.Context, activate func(Script, func() error) error) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dir, lock, unlock, err := editLock(p.root)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := p.host.Check(p.required); err != nil {
		return "", err
	}
	id := p.id
	pin := p.pin
	local, _ := scanLocal(p.root)
	if _, exists := local[id]; exists {
		return "", errors.New("plugin ID already exists in the local Lua directory")
	}
	if old, ok := lock[id]; ok {
		if p.marketplace && validVersion(old.Version) && semver.Compare("v"+pin.Version, "v"+old.Version) < 0 {
			return "", errors.New("marketplace downgrade refused")
		}
		if old.Repository != pin.Repository || old.Path != pin.Path {
			return "", errors.New("plugin ID belongs to another repository or path")
		}
		if old.Commit == p.commit {
			current, err := readInstalled(dir, id, old)
			if err != nil || activate == nil {
				return id, err
			}
			return id, activate(current, func() error { return p.host.Check(current.Manifest.HostRequirements) })
		}
		if !p.replace {
			return "", errors.New("plugin is installed at a different commit; use --replace")
		}
		old.Previous = nil
		pin.Previous = &old
	}
	if p.alreadyInstalled {
		return "", errors.New("plugin installation changed while preparing; retry")
	}
	target := filepath.Join(dir, id, p.commit)
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return "", err
	}
	if _, err := os.Stat(target); err == nil {
		if _, err := readInstalled(dir, id, pin); err != nil {
			return "", errors.New("existing plugin version has different contents")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	} else if err := os.Rename(p.bundle, target); err != nil {
		return "", err
	}
	previous, hadPrevious := lock[id]
	committed := false
	commitPin := func() error {
		if err := p.host.Check(p.required); err != nil {
			return err
		}
		lock[id] = pin
		if err := writeLock(dir, lock); err != nil {
			return err
		}
		committed = true
		return nil
	}
	if activate == nil {
		if err := commitPin(); err != nil {
			return "", err
		}
		return id, nil
	}
	candidate, err := readInstalled(dir, id, pin)
	if err != nil {
		return "", err
	}
	if err := p.host.Check(p.required); err != nil {
		return "", err
	}
	if err := activate(candidate, commitPin); err != nil {
		if committed {
			if hadPrevious {
				lock[id] = previous
			} else {
				delete(lock, id)
			}
			if restoreErr := writeLock(dir, lock); restoreErr != nil {
				return "", errors.New("could not restore the previous plugin installation")
			}
		}
		return "", err
	}
	if !committed {
		return "", errors.New("plugin activation did not select the installation")
	}
	return id, nil
}

// InstallWithActivation lets the service start a verified replacement before
// selecting it. The callback commits the pin at publication. On failure the
// installer restores the exact prior lock entry while still holding the lock.
func InstallWithActivation(ctx context.Context, root string, o InstallOptions, activate func(Script, func() error) error) (string, error) {
	prep, err := PrepareInstall(ctx, root, o)
	if err != nil {
		return "", err
	}
	defer func() { _ = prep.Close() }()
	return prep.Commit(ctx, activate)
}

func Uninstall(root, id string, disable func() error) error {
	dir, lock, unlock, err := editLock(root)
	if err != nil {
		return err
	}
	defer unlock()
	if _, ok := lock[id]; !ok {
		return errors.New("plugin is not installed from GitHub")
	}
	if err := disable(); err != nil {
		return err
	}
	delete(lock, id)
	// A running process may reopen its pinned executable during RPC recovery.
	// Keep the immutable version directory until it can no longer be referenced.
	return writeLock(dir, lock)
}

// Rollback switches the desired installation to its previous immutable bundle.
func Rollback(root, id string, host HostLookup) error {
	dir, lock, unlock, err := editLock(root)
	if err != nil {
		return err
	}
	defer unlock()
	pin := lock[id]
	if pin.Previous == nil {
		return errors.New("plugin has no previous installation")
	}
	previous := *pin.Previous
	s, err := readInstalled(dir, id, previous)
	if err != nil {
		return err
	}
	if err := host.Check(s.Manifest.HostRequirements); err != nil {
		return err
	}
	pin.Previous = nil
	previous.Previous = &pin
	lock[id] = previous
	return writeLock(dir, lock)
}

func readInstalled(dir, id string, pin installedPlugin) (Script, error) {
	version := filepath.Join(dir, id, pin.Commit)
	s, err := ReadManifest(version, true)
	if err != nil {
		return Script{}, err
	}
	raw, err := os.ReadFile(filepath.Join(version, ManifestFile))
	if err != nil || digest(raw) != pin.Manifest || s.Manifest.ID != id || s.Manifest.Version != pin.Version || s.Manifest.APIVersion != pin.API {
		return Script{}, errors.New("installed plugin manifest mismatch")
	}
	if s.Manifest.Kind == "lua" {
		if digest([]byte(s.Source)) != pin.Digest {
			return Script{}, errors.New("installed Lua source digest mismatch")
		}
	} else {
		if !compatiblePlatform(pin.GOOS, pin.GOARCH) {
			return Script{}, platformMismatchError{id: id}
		}
		if fi, err := os.Lstat(s.Executable()); err != nil || !fi.Mode().IsRegular() || fi.Size() > archiveLimit {
			return Script{}, errors.New("installed Go plugin executable unavailable")
		}
		s.BinarySHA256 = pin.Digest
	}
	s.Manifest.HostRequirements = requirements(s.Manifest.HostRequirements, pin.Repository, pin.Commit)
	s.Commit, s.SourceKind, s.Repository = pin.Commit, pin.Source, pin.Repository
	if pin.Previous != nil {
		s.HasPrevious = true
		s.PreviousVersion = pin.Previous.Version
	}
	return s, nil
}

func (s Script) Executable() string {
	name := "plugin"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(s.Dir, "bin", name)
}

// Prune removes version directories which neither the installation lock nor
// the active service can reference. Call only after Engine owns this profile.
func Prune(root string, running map[string]Script) error {
	if _, err := os.Stat(installedDir(root)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	dir, lock, unlock, err := editLock(root)
	if err != nil {
		return err
	}
	defer unlock()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !ValidID(id) {
			continue
		}
		versions, err := os.ReadDir(filepath.Join(dir, id))
		if err != nil {
			return err
		}
		pin := lock[id]
		for _, version := range versions {
			commit := version.Name()
			keep := commit == pin.Commit || pin.Previous != nil && commit == pin.Previous.Commit
			for _, s := range running {
				if s.Manifest.ID == id && s.Commit == commit {
					keep = true
				}
			}
			if keep || !version.IsDir() || !commitPattern.MatchString(commit) {
				continue
			}
			if err := os.RemoveAll(filepath.Join(dir, id, commit)); err != nil {
				return err
			}
		}
	}
	return nil
}
