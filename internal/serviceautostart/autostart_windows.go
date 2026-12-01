package serviceautostart

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// Use Task Scheduler's Automation API through Windows PowerShell. HRESULTs
// distinguish an absent task from a service or permissions error in any locale.
const taskScript = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$name = $env:UNIC_TASK_LABEL + '.' + $sid
$owner = 'UniClipboard unicd login'
$scheduler = New-Object -ComObject 'Schedule.Service'
$scheduler.Connect()
$folder = $scheduler.GetFolder('\')
$task = $null
try {
    $task = $folder.GetTask($name)
} catch {
    $failure = $_.Exception
    while ($null -ne $failure.InnerException) { $failure = $failure.InnerException }
    if ($failure.HResult -ne -2147024894) { throw }
}
if ($null -ne $task) {
    $definition = $task.Definition
    if ($definition.RegistrationInfo.Source -cne $owner -or
        $definition.Actions.Count -ne 1 -or
        $definition.Actions.Item(1).Arguments -cne $env:UNIC_TASK_ARGUMENTS) {
        throw 'Refusing to manage a task not created for this profile'
    }
}
switch ($env:UNIC_TASK_OPERATION) {
    'install' {
        $definition = $scheduler.NewTask(0)
        $definition.RegistrationInfo.Source = $owner
        $definition.RegistrationInfo.Description = 'UniClipboard background service'
        $definition.Principal.UserId = $sid
        $definition.Principal.LogonType = 3
        $definition.Principal.RunLevel = 0
        $definition.Settings.DisallowStartIfOnBatteries = $false
        $definition.Settings.StopIfGoingOnBatteries = $false
        $definition.Settings.ExecutionTimeLimit = 'PT0S'
        $definition.Settings.MultipleInstances = 2
        $trigger = $definition.Triggers.Create(9)
        $trigger.UserId = $sid
        $action = $definition.Actions.Create(0)
        $action.Path = $env:UNIC_TASK_TARGET
        $action.Arguments = $env:UNIC_TASK_ARGUMENTS
        $null = $folder.RegisterTaskDefinition($name, $definition, 6, $sid, $null, 3, $null)
    }
    'inspect' {
        if ($null -eq $task) {
            '{"registered":false,"enabled":false}'
        } else {
            $enabled = ($task.Enabled -and $definition.Triggers.Count -eq 1 -and
                $definition.Triggers.Item(1).Type -eq 9 -and $definition.Triggers.Item(1).Enabled)
            @{
                registered = $true
                enabled = [bool]$enabled
                target = $definition.Actions.Item(1).Path
            } | ConvertTo-Json -Compress
        }
    }
    'uninstall' {
        if ($null -ne $task) { $folder.DeleteTask($name, 0) }
    }
    'disable' {
        if ($null -ne $task) { $task.Enabled = $false }
    }
}
`

var taskVariable = regexp.MustCompile(`%[^%]+%`)

func taskCommand(ctx context.Context, operation, dir, target string) ([]byte, error) {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	powershell := filepath.Join(systemDir, "WindowsPowerShell", "v1.0", "powershell.exe")
	script := make([]byte, 0, len(taskScript)*2)
	for _, code := range utf16.Encode([]rune(taskScript)) {
		script = binary.LittleEndian.AppendUint16(script, code)
	}
	cmd := exec.CommandContext(ctx, powershell, "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(script))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.Env = append(os.Environ(),
		"UNIC_TASK_OPERATION="+operation,
		"UNIC_TASK_LABEL="+label(strings.ToLower(dir)),
		"UNIC_TASK_ARGUMENTS=--login "+syscall.EscapeArg(dir),
		"UNIC_TASK_TARGET="+target,
	)
	response, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("cannot %s the Windows login task; check Task Scheduler and the current user's permissions: %w", operation, err)
	}
	return response, nil
}

func inspect(ctx context.Context, dir string) (Registration, error) {
	raw, err := taskCommand(ctx, "inspect", dir, "")
	if err != nil {
		return Registration{}, err
	}
	var result Registration
	if err := json.Unmarshal(raw, &result); err != nil {
		return Registration{}, fmt.Errorf("read Windows login task: %w", err)
	}
	return result, nil
}

func install(ctx context.Context, dir, target string) error {
	if taskVariable.MatchString(dir) || taskVariable.MatchString(target) {
		return fmt.Errorf("Windows login startup requires a profile and installation path without %%VARIABLE%% segments")
	}
	_, err := taskCommand(ctx, "install", dir, target)
	return err
}

func uninstall(ctx context.Context, dir string) error {
	_, err := taskCommand(ctx, "uninstall", dir, "")
	return err
}

func disable(ctx context.Context, dir string) error {
	_, err := taskCommand(ctx, "disable", dir, "")
	return err
}
