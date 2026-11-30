// Package cliinstall exposes the bundled CLI through the current user's bin.
package cliinstall

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/rogpeppe/go-internal/lockedfile"
)

var (
	ErrConflict       = errors.New("existing CLI command")
	ErrMissingBundle  = errors.New("bundled CLI pair unavailable")
	ErrManagedPackage = errors.New("package cannot expose its private CLI")
)

type Problem struct {
	Kind   error
	Detail string
}

func (p *Problem) Error() string { return p.Kind.Error() }
func (p *Problem) Unwrap() error { return p.Kind }

type Installer struct {
	executable string
}

type Status struct {
	Bin string
	// Installed includes an incomplete installation that can be removed.
	Installed bool
	Complete  bool
}

func New(executable string) *Installer { return &Installer{executable: executable} }

type entry struct {
	name, target, body string
	directory          bool
}

const installReceipt = ".unic-cli-install"

type installation struct {
	CLI     string            `json:"cli"`
	Entries map[string]string `json:"entries"`
}

func (i *Installer) Status() (Status, error) { return i.run(false, false) }

func (i *Installer) Install() (Status, error) { return i.run(true, false) }

func (i *Installer) Remove() (Status, error) { return i.run(true, true) }

func (i *Installer) run(write, remove bool) (Status, error) {
	bin, err := userBin()
	status := Status{Bin: bin}
	if err != nil {
		return status, err
	}
	executable, err := filepath.EvalSymlinks(i.executable)
	if i.executable == "" || err != nil || !filepath.IsAbs(executable) {
		return status, ErrMissingBundle
	}
	if reason := restrictedPackage(executable); reason != "" {
		return status, &Problem{Kind: ErrManagedPackage, Detail: reason}
	}
	cli := filepath.Join(bundleDir(executable), "unic"+executableSuffix)
	links := commandEntries(cli)
	if !remove {
		for _, path := range []string{cli, filepath.Join(filepath.Dir(cli), "unicd"+executableSuffix)} {
			if !isExecutable(path) {
				if !write {
					status, _, _ = inspect(status, links, cli)
					status.Complete = false
				}
				return status, &Problem{Kind: ErrMissingBundle, Detail: path}
			}
		}
	}
	if !write {
		status, err = checkInstallation(status, links, cli)
		if err == nil && status.Complete {
			status.Complete, err = pathReady(bin)
		}
		return status, err
	}
	if !remove {
		if status, err = checkInstallation(status, links, cli); err != nil {
			return status, err
		}
		if err = os.MkdirAll(bin, 0755); err != nil {
			return status, err
		}
	} else if _, err = os.Stat(bin); errors.Is(err, os.ErrNotExist) {
		return status, nil
	}
	unlock, err := lockedfile.MutexAt(filepath.Join(bin, ".unic-cli.lock")).Lock()
	if err != nil {
		return status, err
	}
	defer unlock()
	status, record, err := inspect(Status{Bin: bin}, links, cli)
	if remove {
		return removeInstallation(status, links, record, err)
	}
	if err != nil {
		return status, err
	}
	if err = checkPATH(bin, links); err != nil {
		return status, err
	}
	newRecord := record == nil
	if newRecord {
		record = &installation{CLI: cli, Entries: make(map[string]string)}
	}
	var created []entry
	for _, link := range links {
		owned, err := link.registered(bin, record)
		if err != nil {
			return status, rollback(bin, created, err)
		}
		if owned {
			continue
		}
		if err = link.create(bin); err != nil {
			return status, rollback(bin, created, err)
		}
		created = append(created, link)
		identity, err := fileIdentity(filepath.Join(bin, link.name))
		if err != nil {
			return status, rollback(bin, created, err)
		}
		record.Entries[link.name] = identity
	}
	if len(created) != 0 {
		if err = saveInstallation(bin, record, !newRecord); err != nil {
			return status, rollback(bin, created, err)
		}
	}
	if err = configurePath(bin, true); err != nil {
		cleanup := rollback(bin, created, nil)
		if newRecord && cleanup == nil {
			cleanup = os.Remove(filepath.Join(bin, installReceipt))
		}
		return status, errors.Join(err, cleanup)
	}
	return Status{Bin: bin, Installed: true, Complete: true}, nil
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode()&0111 != 0)
}

func checkInstallation(status Status, links []entry, cli string) (Status, error) {
	status, _, err := inspect(status, links, cli)
	if err == nil {
		err = checkPATH(status.Bin, links)
	}
	return status, err
}

func inspect(status Status, links []entry, cli string) (Status, *installation, error) {
	record, err := loadInstallation(status.Bin, cli)
	if err != nil {
		return status, nil, err
	}
	status.Installed = record != nil
	incomplete := false
	var conflictErr error
	for _, link := range links {
		owned, err := link.registered(status.Bin, record)
		incomplete = incomplete || !owned
		if err != nil {
			if !errors.Is(err, ErrConflict) {
				return status, record, err
			}
			if conflictErr == nil {
				conflictErr = err
			}
		}
	}
	status.Complete = !incomplete
	return status, record, conflictErr
}

func removeInstallation(status Status, links []entry, record *installation, conflict error) (Status, error) {
	if record == nil || (conflict != nil && !errors.Is(conflict, ErrConflict)) {
		return status, conflict
	}
	bin := status.Bin
	for n := len(links) - 1; n >= 0; n-- {
		link := links[n]
		owned, err := link.registered(bin, record)
		if owned {
			err = link.remove(bin)
		}
		if err != nil {
			if !errors.Is(err, ErrConflict) {
				return status, err
			}
			if conflict == nil {
				conflict = err
			}
		}
	}
	status.Complete = false
	if runtime.GOOS == "windows" {
		if remaining := checkCommands(bin, nil, false); remaining != nil {
			// Keep PATH and the receipt while an unrelated command still uses
			// this directory, so a later removal can finish the cleanup.
			return status, remaining
		}
	}
	if err := configurePath(bin, false); err != nil {
		return status, err
	}
	return Status{Bin: bin}, errors.Join(conflict, os.Remove(filepath.Join(bin, installReceipt)))
}

func loadInstallation(bin, cli string) (*installation, error) {
	path := filepath.Join(bin, installReceipt)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 32*1024 {
		return nil, &Problem{Kind: ErrConflict, Detail: path}
	}
	data, err := readSmallFile(path, 32*1024)
	if err != nil {
		return nil, err
	}
	var record installation
	if err = json.Unmarshal(data, &record); err != nil || !samePath(record.CLI, cli) || record.Entries == nil {
		return nil, &Problem{Kind: ErrConflict, Detail: path}
	}
	return &record, nil
}

func saveInstallation(bin string, record *installation, existing bool) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(bin, installReceipt), string(data), existing)
}

func (e entry) registered(bin string, record *installation) (bool, error) {
	path := filepath.Join(bin, e.name)
	if owned, err := e.owned(path); !owned || err != nil {
		return false, err
	}
	if record != nil && record.Entries[e.name] != "" {
		identity, err := fileIdentity(path)
		if err != nil {
			return false, err
		}
		if identity == record.Entries[e.name] {
			return true, nil
		}
	}
	return false, &Problem{Kind: ErrConflict, Detail: path}
}

func (e entry) owned(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if e.body == "" {
		if target, err := os.Readlink(path); err == nil && samePath(target, e.target) {
			return true, nil
		}
	} else if info.Mode().IsRegular() && info.Size() == int64(len(e.body)) {
		if data, err := readSmallFile(path, int64(len(e.body))); err == nil && string(data) == e.body {
			return true, nil
		}
	}
	return false, &Problem{Kind: ErrConflict, Detail: path}
}

func (e entry) create(bin string) error {
	path := filepath.Join(bin, e.name)
	var err error
	switch {
	case e.directory:
		err = createDirectoryLink(e.target, path)
	case e.body != "":
		err = writeExclusive(path, e.body)
	default:
		err = os.Symlink(e.target, path)
	}
	if errors.Is(err, os.ErrExist) {
		return &Problem{Kind: ErrConflict, Detail: path}
	}
	return err
}

func (e entry) remove(bin string) error {
	path := filepath.Join(bin, e.name)
	if owned, err := e.owned(path); !owned || err != nil {
		return err
	}
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func rollback(bin string, created []entry, err error) error {
	for n := len(created) - 1; n >= 0; n-- {
		err = errors.Join(err, created[n].remove(bin))
	}
	return err
}

func writeExclusive(path, body string) error {
	return writeFile(path, body, false)
}

func writeFile(path, body string, replace bool) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".unic-cli-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, writeErr := f.WriteString(body)
	if err = errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	if replace {
		return os.Rename(f.Name(), path)
	}
	return os.Link(f.Name(), path)
}

func readSmallFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, limit+1))
}

func checkPATH(bin string, links []entry) error {
	dirs := append([]string{bin}, filepath.SplitList(os.Getenv("PATH"))...)
	dirs = append(dirs, extraSearchDirs()...)
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		if err := checkCommands(dir, links, samePath(dir, bin) || sameDirectory(dir, bin)); err != nil {
			return err
		}
	}
	return nil
}

func checkCommands(dir string, links []entry, inBin bool) error {
	for _, name := range commandNames() {
		if inBin && slices.ContainsFunc(links, func(link entry) bool { return samePath(name, link.name) }) {
			continue
		}
		path := filepath.Join(dir, name)
		if isExecutable(path) {
			return &Problem{Kind: ErrConflict, Detail: path}
		}
	}
	return nil
}

func sameDirectory(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

func restrictedPackage(executable string) string {
	if runtime.GOOS == "linux" {
		switch {
		case os.Getenv("FLATPAK_ID") != "" || hasFile("/.flatpak-info"):
			return "Flatpak"
		case os.Getenv("SNAP") != "" || strings.HasPrefix(executable, "/snap/"):
			return "Snap"
		case strings.HasPrefix(executable, "/nix/store/"):
			return "Nix"
		case os.Getenv("UNIC_INSTALL_FORMAT") == "appimage", os.Getenv("APPIMAGE") != "", os.Getenv("APPDIR") != "", strings.Contains(executable, "/.mount_"):
			return "AppImage"
		}
	}
	if runtime.GOOS == "darwin" && (strings.Contains(executable, "/AppTranslocation/") || strings.HasPrefix(executable, "/Volumes/")) {
		return "macOS"
	}
	return ""
}

func hasFile(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
