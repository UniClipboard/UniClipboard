package cuehelper

import (
	"os/exec"
	"syscall"
)

func revealCommand(path string) *exec.Cmd {
	cmd := exec.Command("explorer.exe")
	// Explorer parses /select, itself. Quote only the validated path so Explorer
	// can still recognize the switch when the path contains spaces.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: `explorer.exe /select,"` + path + `"`,
	}
	return cmd
}
