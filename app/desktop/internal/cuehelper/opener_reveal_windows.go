package cuehelper

import (
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func reveal(path string) error {
	// Explorer's /select switch bypasses the default folder verb. Let Windows
	// resolve custom verbs itself, without interpreting a registry command line.
	if customFolderVerb() {
		dir, err := windows.UTF16PtrFromString(filepath.Dir(path))
		if err != nil {
			return err
		}
		return windows.ShellExecute(0, nil, dir, nil, nil, windows.SW_SHOWNORMAL)
	}

	cmd := exec.Command("explorer.exe")
	// Explorer parses /select, itself. Quote only the validated path so Explorer
	// can still recognize the switch when the path contains spaces.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: `explorer.exe /select,"` + path + `"`,
	}
	return startOpenCommand(cmd)
}

func customFolderVerb() bool {
	for _, class := range []string{`Directory\shell`, `Folder\shell`} {
		key, err := registry.OpenKey(registry.CLASSES_ROOT, class, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		verb, _, err := key.GetStringValue("")
		_ = key.Close()
		if err == nil && verb != "" && !strings.EqualFold(verb, "none") && !strings.EqualFold(verb, "open") {
			return true
		}
	}
	return false
}
