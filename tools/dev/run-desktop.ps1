$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\..'))
Set-Location -LiteralPath $root
$desktop = Join-Path $root 'dist\unic-desktop.exe'
$devProfile = Join-Path $root '.cache\desktop-dev'
$env:UNIC_HOME = $devProfile
$sha256 = [Security.Cryptography.SHA256]::Create()
try {
    $hash = $sha256.ComputeHash([Text.Encoding]::UTF8.GetBytes($devProfile.ToLowerInvariant()))
} finally {
    $sha256.Dispose()
}
$key = [BitConverter]::ToString($hash, 0, 8).Replace('-', '').ToLowerInvariant()
$socketDir = Join-Path ([IO.Path]::GetTempPath()) "unic-dev-$key"
$socket = Join-Path $socketDir 'unic.sock'
if ([Text.Encoding]::UTF8.GetByteCount($socket) -gt 107) {
    throw "The development socket path is too long. Set TEMP to a shorter path and retry."
}
$null = [IO.Directory]::CreateDirectory($socketDir)
$env:UNIC_SOCK = $socket
$env:UNIC_PROFILE = $null
$env:UC_PROFILE = $null
$env:UNIC_DESKTOP_PROFILE_KIND = 'custom'
$env:UNIC_DEV_CUE = '1'

$null = [IO.Directory]::CreateDirectory($devProfile)
try {
    $session = [IO.File]::Open((Join-Path $devProfile 'dev-session.lock'), 'OpenOrCreate', 'ReadWrite', 'None')
} catch [IO.IOException] {
    throw "Cannot lock the development profile. Close any active development session for $devProfile first."
}

function Get-DesktopHelper {
    if (!(Test-Path -LiteralPath $desktop)) { return }
    $ErrorActionPreference = 'Continue'
    $probe = & $desktop --role helper --command probe 2>$null
    if ($LASTEXITCODE -eq 0) {
        $info = $probe | ConvertFrom-Json
        Get-Process -Id $info.pid -ErrorAction SilentlyContinue
    }
}

function Stop-DesktopHelper($helperProcess) {
    if ($helperProcess.HasExited) { return }
    # Quit through the profile's authenticated pipe so the helper closes its own roles and daemon.
    $quit = Start-Process -FilePath $desktop -ArgumentList '--role', 'helper', '--command', 'quit' -WindowStyle Hidden -PassThru
    try {
        if (!$quit.WaitForExit(50000)) {
            $quit.Kill()
            throw "Timed out asking the development desktop to quit. See $devProfile\desktop-runtime."
        }
        if (!$helperProcess.HasExited -and ($quit.ExitCode -ne 0 -or !$helperProcess.WaitForExit(40000))) {
            throw "The development desktop did not exit. See $devProfile\desktop-runtime."
        }
    } finally {
        $quit.Dispose()
    }
}

$logPaths = @('desktop-daemon.log', 'desktop-runtime\helper.log', 'desktop-runtime\cue.log',
    'desktop-runtime\gui.log', 'desktop-runtime\quick-panel.log')
$offsets = @{}

function Show-DesktopLogs([switch]$SkipHistory) {
    $paths = @($logPaths | ForEach-Object { Join-Path $devProfile $_ })
    $paths += @(Get-ChildItem -LiteralPath (Join-Path $devProfile 'logs') -Filter 'segment-*.jsonl' -File -ErrorAction SilentlyContinue |
        ForEach-Object { $_.FullName })

    foreach ($path in $paths) {
        try {
            $stream = [IO.File]::Open($path, 'Open', 'Read', [IO.FileShare]'ReadWrite, Delete')
        } catch [IO.IOException] {
            continue
        }
        try {
            if ($SkipHistory) {
                $offsets[$path] = $stream.Length
                continue
            }
            if ($offsets.ContainsKey($path) -and $offsets[$path] -le $stream.Length) {
                $stream.Position = $offsets[$path]
            }
            $reader = [IO.StreamReader]::new($stream, [Text.Encoding]::UTF8, $true, 4096, $true)
            try {
                while ($null -ne ($line = $reader.ReadLine())) {
                    Write-Host ('[{0}] {1}' -f [IO.Path]::GetFileName($path), $line)
                }
                $offsets[$path] = $stream.Position
            } finally {
                $reader.Dispose()
            }
        } finally {
            $stream.Dispose()
        }
    }
}

# Treat console interrupts as a request to quit through role IPC before PowerShell exits.
Add-Type -TypeDefinition @'
using System.Runtime.InteropServices;

internal delegate bool DevConsoleHandler(uint eventType);

public static class DevConsoleInterrupt
{
    [DllImport("kernel32.dll")]
    private static extern bool SetConsoleCtrlHandler(DevConsoleHandler handler, bool add);
    private static readonly DevConsoleHandler Handler = RequestStop;
    public static volatile bool Requested;

    private static bool RequestStop(uint eventType)
    {
        if (eventType != 0 && eventType != 1) return false;
        Requested = true;
        return true;
    }

    public static bool Install()
    {
        SetConsoleCtrlHandler(null, false);
        return SetConsoleCtrlHandler(Handler, true);
    }

    public static void Remove()
    {
        SetConsoleCtrlHandler(Handler, false);
    }
}
'@

$starting = $false
$helperProcess = $null
$consoleHandler = [DevConsoleInterrupt]::Install()
try {
    $previous = Get-DesktopHelper
    if ($previous) {
        Write-Host '==> stopping the previous development desktop'
        Stop-DesktopHelper $previous
    }

    $packages = @('./app/service/cmd/unic', './app/service/cmd/unicd')
    Write-Host "go build -o dist/ $($packages -join ' ')"
    & go build -o dist/ @packages
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    & go run ./app/desktop/build -out dist
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    if ([DevConsoleInterrupt]::Requested) { return }
    Show-DesktopLogs -SkipHistory
    Write-Host "==> profile $devProfile"
    Write-Host "==> socket  $socket"
    Write-Host '    In another PowerShell, use this development profile with:'
    $quotedProfile = $devProfile.Replace("'", "''")
    Write-Host ('      $env:UNIC_HOME = ''{0}''' -f $quotedProfile)
    $quotedSocket = $socket.Replace("'", "''")
    Write-Host ('      $env:UNIC_SOCK = ''{0}''' -f $quotedSocket)
    Write-Host '      Remove-Item Env:UNIC_PROFILE, Env:UC_PROFILE -ErrorAction SilentlyContinue'

    $starting = $true
    & $desktop --mode normal
    if ($LASTEXITCODE -ne 0) { throw "The development desktop could not start. See $devProfile\desktop-runtime." }
    $helperProcess = Get-DesktopHelper
    if (!$helperProcess) { throw "The development desktop helper did not start. See $devProfile\desktop-runtime." }
    Write-Host '==> streaming logs; press Ctrl-C to stop the session'
    while (!$helperProcess.HasExited -and ![DevConsoleInterrupt]::Requested) {
        Show-DesktopLogs
        Start-Sleep -Milliseconds 300
    }
    if ($helperProcess.HasExited -and $helperProcess.ExitCode -ne 0) { throw "The development desktop helper exited with an error. See $devProfile\desktop-runtime." }
    Write-Host '==> the desktop session ended'
} finally {
    try {
        if ($starting) {
            if (!$helperProcess) { $helperProcess = Get-DesktopHelper }
            if ($helperProcess) { Stop-DesktopHelper $helperProcess }
            Show-DesktopLogs
        }
    } finally {
        if ($consoleHandler) { [DevConsoleInterrupt]::Remove() }
        $session.Dispose()
    }
}
