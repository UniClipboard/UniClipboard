package cliinstall

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"
	"unsafe"

	"github.com/tailscale/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/commands"
)

const (
	executableSuffix = ".exe"
	junctionName     = ".unic-desktop"
	pathReceipt      = ".unic-cli-path"
)

func userBin() (string, error) {
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(local, "Programs", "UnicCLI", "bin"), nil
}

func bundleDir(executable string) string {
	dir := filepath.Dir(executable)
	if !hasFile(filepath.Join(dir, "install.json")) {
		return dir
	}
	// Scoop switches its current junction during upgrades. Link to that
	// stable directory only when it identifies this running installation.
	current := filepath.Join(filepath.Dir(dir), "current")
	if sameDirectory(dir, current) {
		return current
	}
	return dir
}

func commandEntries(cli string) []entry {
	// Use an ASCII launcher and a directory junction so paths containing
	// spaces or Unicode reach the original executable and its sibling unicd.
	body := "@echo off\r\nsetlocal DisableDelayedExpansion\r\n\"%~dp0" + junctionName + "\\unic.exe\" %*\r\nexit /b %errorlevel%\r\n"
	return []entry{
		{name: junctionName, target: filepath.Dir(cli), directory: true},
		{name: "unic.cmd", body: body},
		{name: "uniclip.cmd", body: body},
	}
}

func commandExtensions() []string {
	exts := []string{".com", ".exe", ".bat", ".cmd", ".ps1"}
	for _, ext := range filepath.SplitList(strings.ToLower(os.Getenv("PATHEXT"))) {
		if strings.HasPrefix(ext, ".") && filepath.Base(ext) == ext && !slices.Contains(exts, ext) {
			exts = append(exts, ext)
		}
	}
	return exts
}

func commandNames() []string {
	var names []string
	for _, ext := range append([]string{""}, commandExtensions()...) {
		names = append(names, "unic"+ext, "uniclip"+ext)
	}
	return names
}

func otherCommand(bin string) error {
	files, err := os.ReadDir(bin)
	if err != nil {
		return err
	}
	exts := commandExtensions()
	for _, file := range files {
		name := file.Name()
		if slices.Contains(exts, strings.ToLower(filepath.Ext(name))) {
			path := filepath.Join(bin, name)
			if isExecutable(path) {
				return &commands.Problem{Kind: commands.ErrConflict, Detail: path}
			}
		}
	}
	return nil
}

func extraSearchDirs() []string {
	var dirs []string
	for _, location := range []struct {
		root registry.Key
		name string
	}{
		{registry.CURRENT_USER, "Environment"},
		{registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
	} {
		key, err := registry.OpenKey(location.root, location.name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		value, typ, err := key.GetStringValue("Path")
		_ = key.Close()
		if err == nil {
			dirs = append(dirs, filepath.SplitList(expandPath(value, typ))...)
		}
	}
	return dirs
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(strings.TrimPrefix(a, `\\?\`)), filepath.Clean(strings.TrimPrefix(b, `\\?\`)))
}

func fileIdentity(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	const flags = windows.FILE_FLAG_OPEN_REPARSE_POINT | windows.FILE_FLAG_BACKUP_SEMANTICS
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, share, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d:%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, info.CreationTime.Nanoseconds()), nil
}

func createDirectoryLink(target, path string) error {
	if filepath.VolumeName(target) == "" || strings.HasPrefix(target, `\\`) {
		return fmt.Errorf("the bundled CLI must be on a local Windows volume")
	}
	if err := os.Mkdir(path, 0755); err != nil {
		return err
	}
	err := writeJunction(target, path)
	if err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func writeJunction(target, path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	buf := winio.EncodeReparsePoint(&winio.ReparsePoint{Target: target, IsMountPoint: true})
	var returned uint32
	return windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &buf[0], uint32(len(buf)), nil, 0, &returned, nil)
}

func pathReady(bin string) (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = key.Close() }()
	value, typ, err := key.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return containsBin(value, typ, bin), err
}

func configurePath(bin string, install bool) error {
	marker := filepath.Join(bin, pathReceipt)
	owned, err := (entry{body: bin}).owned(marker)
	if err != nil || (!install && !owned) {
		return err
	}
	if !install {
		// Other commands may now use this bin. Keep PATH and the receipt
		// while they are present so removal can be retried safely.
		if err = otherCommand(bin); err != nil {
			return err
		}
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) && install {
		key, _, err = registry.CreateKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	}
	if errors.Is(err, registry.ErrNotExist) && !install {
		return os.Remove(marker)
	}
	if err != nil {
		return err
	}
	defer func() { _ = key.Close() }()
	value, typ, err := key.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		value, typ, err = "", registry.SZ, nil
	}
	if err != nil {
		return err
	}
	if install {
		if containsBin(value, typ, bin) {
			return nil
		}
		if strings.Contains(bin, ";") || (typ == registry.EXPAND_SZ && strings.Contains(bin, "%")) {
			return fmt.Errorf("the user bin cannot be represented in PATH")
		}
		if value != "" {
			value += ";"
		}
		updated := value + bin
		if len(utf16.Encode([]rune(updated))) >= 32767 {
			return fmt.Errorf("the user PATH is too long to add the bin directory")
		}
		if !containsBin(updated, typ, bin) {
			return fmt.Errorf("the user PATH has an unterminated quoted entry")
		}
		if !owned {
			if err = writeExclusive(marker, bin); err != nil {
				return err
			}
		}
		if err = writePath(key, updated, typ); err != nil && !owned {
			return errors.Join(err, os.Remove(marker))
		}
		return err
	}
	if updated, found := removePathEntry(value, bin); found {
		// Remove at most the exact entry this installer added. Other edits
		// and entries keep their original spelling and relative order.
		if err = writePath(key, updated, typ); err != nil {
			return err
		}
	}
	return os.Remove(marker)
}

func removePathEntry(value, bin string) (string, bool) {
	start := 0
	quoted := false
	for end, r := range value {
		if r == '"' {
			quoted = !quoted
		}
		if r == ';' && !quoted {
			if value[start:end] == bin {
				return value[:start] + value[end+1:], true
			}
			start = end + 1
		}
	}
	if value[start:] != bin {
		return value, false
	}
	return value[:max(0, start-1)], true
}

func containsBin(value string, typ uint32, bin string) bool {
	return slices.ContainsFunc(filepath.SplitList(expandPath(value, typ)), func(dir string) bool {
		return samePath(dir, bin) || (filepath.IsAbs(dir) && sameDirectory(dir, bin))
	})
}

func expandPath(value string, typ uint32) string {
	if typ == registry.EXPAND_SZ {
		if expanded, err := registry.ExpandString(value); err == nil {
			return expanded
		}
	}
	return value
}

func writePath(key registry.Key, value string, typ uint32) error {
	set := key.SetStringValue
	if typ == registry.EXPAND_SZ {
		set = key.SetExpandStringValue
	}
	if err := set("Path", value); err != nil {
		return err
	}
	// Notify Explorer after persisting HKCU so newly launched terminals
	// receive the change. Some existing terminal hosts need a full restart.
	notify := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")
	var result uintptr
	name := windows.StringToUTF16Ptr("Environment")
	_, _, _ = notify.Call(0xffff, 0x001a, 0, uintptr(unsafe.Pointer(name)), 0x0002, 150, uintptr(unsafe.Pointer(&result)))
	return nil
}
