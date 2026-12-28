param(
    [Parameter(Mandatory = $true)]
    [ValidateSet("preflight", "stage", "start", "pending", "approve", "recv-list", "export-and-ui", "paint-baseline", "paint-paste", "copy-image", "stop")]
    [string]$Action,

    [string]$WorkDir = "",
    [string]$StageShare = "",
    [string]$ProfileDir = "",
    [string]$DerpMapUrl = "",
    [string]$DeviceName = "Windows-E2E-Desktop",
    [ValidateSet("ticket", "nearby")][string]$Pairing = "ticket",
    [string]$PeerId = "",
    [string]$Fingerprint = "",
    [string]$HistoryId = "",
    [string]$ExpectedText = "",
    [string]$ScreenshotOut = "",
    [string]$ExportOutDir = "",
    [uint32]$BeforeSequence = 0,
    [int]$CanvasWidth = 0,
    [int]$CanvasHeight = 0,
    [string]$ImageSource = "",
    [ValidateSet("true", "false")][string]$AutoSend = "false",
    [ValidateSet("true", "false")][string]$PhotoLibrary = "false",
    [string]$PaintOut = "",
    [int]$TimeoutSec = 60
)

$ErrorActionPreference = "Stop"
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

function Emit-Json($obj) {
    $json = $obj | ConvertTo-Json -Depth 12 -Compress
    Write-Output $json
}

function Get-FileSha256([string]$Path) {
    return (Get-FileHash -Algorithm SHA256 -Path $Path).Hash.ToLowerInvariant()
}

function Invoke-Unic {
    param(
        [string]$BinDir,
        [string]$UnicHome,
        [string]$DerpUrl,
        [string[]]$CliArgs
    )
    $unicExe = Join-Path $BinDir "unic.exe"
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $unicExe
    $escaped = @()
    foreach ($a in $CliArgs) {
        if ($a -match '[\s"]') {
            $escaped += '"' + ($a -replace '"', '\"') + '"'
        } else {
            $escaped += $a
        }
    }
    $psi.Arguments = ($escaped -join " ")
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.CreateNoWindow = $true
    $psi.StandardOutputEncoding = [System.Text.Encoding]::UTF8
    $psi.StandardErrorEncoding = [System.Text.Encoding]::UTF8
    $psi.EnvironmentVariables["UNIC_HOME"] = $UnicHome
    $proc = New-Object System.Diagnostics.Process
    $proc.StartInfo = $psi
    [void]$proc.Start()
    $stdout = $proc.StandardOutput.ReadToEnd()
    $stderr = $proc.StandardError.ReadToEnd()
    $proc.WaitForExit()
    return @{
        code = $proc.ExitCode
        stdout = $stdout.Trim()
        stderr = $stderr.Trim()
    }
}

function Capture-DesktopWindowAndUIA {
    param(
        [int[]]$DesktopPids,
        [string]$ExpectedText,
        [string]$OutPng
    )
    Add-Type -AssemblyName System.Windows.Forms
    Add-Type -AssemblyName System.Drawing
    Add-Type -AssemblyName UIAutomationClient
    Add-Type -AssemblyName UIAutomationTypes

    $uiaMatched = $false
    $textCount = 0
    $windowFound = $false

    try {
        $root = [System.Windows.Automation.AutomationElement]::RootElement
        $win = $null
        foreach ($dpid in $DesktopPids) {
            if ($dpid -le 0) { continue }
            $cond = New-Object System.Windows.Automation.PropertyCondition(
                [System.Windows.Automation.AutomationElement]::ProcessIdProperty,
                $dpid
            )
            $cand = $root.FindFirst([System.Windows.Automation.TreeScope]::Children, $cond)
            if ($null -ne $cand) {
                $win = $cand
                break
            }
        }
        if ($null -ne $win) {
            $windowFound = $true
            $all = $win.FindAll(
                [System.Windows.Automation.TreeScope]::Descendants,
                [System.Windows.Automation.Condition]::TrueCondition
            )
            for ($i = 0; $i -lt $all.Count -and $textCount -lt 200; $i++) {
                $el = $all.Item($i)
                $name = [string]$el.Current.Name
                if (-not [string]::IsNullOrWhiteSpace($name)) {
                    $textCount++
                    if ($ExpectedText -and $name.Contains($ExpectedText)) {
                        $uiaMatched = $true
                    }
                }
            }
        }
    } catch {
        # Record UIA error below without masking export result
    }

    $screenshotSaved = $false
    if ($OutPng) {
        try {
            $parent = Split-Path -Parent $OutPng
            if ($parent -and -not (Test-Path $parent)) {
                New-Item -ItemType Directory -Force -Path $parent | Out-Null
            }
            $bounds = [System.Windows.Forms.SystemInformation]::VirtualScreen
            $bmp = New-Object System.Drawing.Bitmap $bounds.Width, $bounds.Height
            $g = [System.Drawing.Graphics]::FromImage($bmp)
            $g.CopyFromScreen($bounds.Location, [System.Drawing.Point]::Empty, $bounds.Size)
            $bmp.Save($OutPng, [System.Drawing.Imaging.ImageFormat]::Png)
            $g.Dispose()
            $bmp.Dispose()
            $screenshotSaved = Test-Path $OutPng
        } catch {
            $screenshotSaved = $false
        }
    }

    return @{
        window_found = $windowFound
        uia_text_count = $textCount
        uia_matched_expected = $uiaMatched
        screenshot_saved = $screenshotSaved
    }
}

function Get-OwnedProcesses([string]$BinDir) {
    $result = New-Object System.Collections.Generic.List[System.Diagnostics.Process]
    foreach ($p in @(Get-Process -ErrorAction SilentlyContinue)) {
        if ($p.ProcessName -ne "unic-desktop" -and $p.ProcessName -ne "unicd") {
            continue
        }
        try {
            if ($p.Path -and $p.Path.StartsWith($BinDir, [System.StringComparison]::OrdinalIgnoreCase)) {
                $result.Add($p)
            }
        } catch {
        }
    }
    return $result.ToArray()
}

function Initialize-PaintProbe {
    Add-Type -AssemblyName System.Windows.Forms
    Add-Type -AssemblyName System.Drawing
    Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
public static class PaintProbe {
    [DllImport("user32.dll")] public static extern uint GetClipboardSequenceNumber();
    [DllImport("user32.dll")] public static extern bool IsClipboardFormatAvailable(uint format);
    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr window);
}
"@
    if ((Get-Process -Id $PID).SessionId -le 0 -or
        [int](Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion').CurrentBuildNumber -lt 22000 -or
        (Get-Process -Name mspaint -ErrorAction SilentlyContinue)) {
        throw "Expected an isolated Windows 11 session with Paint closed"
    }
}

function Invoke-PaintPaste {
    $result = @{ ok = $false; stage = "preflight" }
    $paint = $null
    $file = $null
    try {
        Initialize-PaintProbe
        $result.stage = "clipboard"
        $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSec)
        do {
            $seq = [PaintProbe]::GetClipboardSequenceNumber()
            # CF_DIBV5 is the native bitmap published by the Windows adapter.
            if ($seq -ne $BeforeSequence -and [PaintProbe]::IsClipboardFormatAvailable(17)) { break }
            Start-Sleep -Milliseconds 150
        } while ([DateTime]::UtcNow -lt $deadline)
        if ($seq -eq $BeforeSequence -or -not [PaintProbe]::IsClipboardFormatAvailable(17)) {
            throw "No new bitmap"
        }
        $result.sequence = $seq
        $result.format = "CF_DIBV5"

        # Open a uniquely named, opaque white canvas. Save in place so that
        # the only way source pixels reach the file is through Ctrl+V.
        $result.stage = "canvas"
        $name = "unic-" + [guid]::NewGuid().ToString("N")
        $file = Join-Path $WorkDir "$name.png"
        $canvas = [Drawing.Bitmap]::new($CanvasWidth, $CanvasHeight)
        $graphics = [Drawing.Graphics]::FromImage($canvas)
        try {
            $graphics.Clear([Drawing.Color]::White)
            $canvas.Save($file, [Drawing.Imaging.ImageFormat]::Png)
        } finally {
            $graphics.Dispose()
            $canvas.Dispose()
        }
        $blank = Get-FileSha256 $file
        $created = [IO.File]::GetLastWriteTimeUtc($file)
        $result.stage = "launch"
        Start-Process -FilePath "mspaint.exe" -ArgumentList "`"$file`""
        $deadline = [DateTime]::UtcNow.AddSeconds(20)
        do {
            # Windows 11 may hand off to a different process on activation.
            $windows = @(Get-Process -Name mspaint -ErrorAction SilentlyContinue |
                Where-Object { $_.MainWindowHandle -ne 0 -and $_.MainWindowTitle.Contains($name) })
            if ($windows.Count -eq 1) {
                $paint = $windows[0]
                break
            }
            Start-Sleep -Milliseconds 200
        } while ([DateTime]::UtcNow -lt $deadline)
        if (-not $paint) { throw "No matching Paint window" }
        $window = $paint.MainWindowHandle
        [void][PaintProbe]::SetForegroundWindow($window)
        foreach ($key in @("^v", "^d", "^s")) {
            # Deselect the pasted layer before saving.
            Start-Sleep -Milliseconds 500
            $result.stage = "focus"
            $paint.Refresh()
            if ($paint.HasExited -or $paint.MainWindowHandle -ne $window -or
                -not $paint.MainWindowTitle.Contains($name) -or
                [PaintProbe]::GetForegroundWindow() -ne $window -or
                [PaintProbe]::GetClipboardSequenceNumber() -ne $seq) {
                throw "Paint lost focus or clipboard changed"
            }
            $result.stage = "keys"
            [Windows.Forms.SendKeys]::SendWait($key)
        }
        # Paint can replace the canvas while saving. Wait for two matching
        # nonblank reads before exporting, without holding a GDI+ file lock.
        $result.stage = "save"
        $deadline = [DateTime]::UtcNow.AddSeconds(30)
        $previous = $null
        $stable = $false
        do {
            Start-Sleep -Milliseconds 300
            # OpenRead denies writes and replacement. A reader racing Ctrl+S
            # can make Paint display a sharing violation instead of saving.
            try {
                if ([IO.File]::GetLastWriteTimeUtc($file) -eq $created) { continue }
                $stream = [IO.File]::Open($file, [IO.FileMode]::Open, [IO.FileAccess]::Read,
                    [IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete)
            } catch {
                if ($_.Exception.GetBaseException() -isnot [System.IO.IOException]) { throw }
                $previous = $null
                continue
            }
            try {
                $hash = (Get-FileHash -Algorithm SHA256 -InputStream $stream).Hash.ToLowerInvariant()
            } finally {
                $stream.Dispose()
            }
            if ($hash -and $hash -ne $blank -and $hash -eq $previous) {
                $stable = $true
                break
            }
            $previous = $hash
        } while ([DateTime]::UtcNow -lt $deadline)
        if (-not $stable) { throw "Paint did not save" }
        $result.stage = "export"
        Copy-Item -LiteralPath $file -Destination $PaintOut
        if ((Get-FileSha256 $PaintOut) -ne $hash) { throw "Paint export changed" }
        $result.saved_sha256 = $hash
        $result.stage = "complete"
        $result.ok = $true
    } catch {
        $result.ok = $false
        $result.failure_type = $_.Exception.GetBaseException().GetType().Name
        $result.failure_line = $_.InvocationInfo.ScriptLineNumber
    } finally {
        if ($paint -and -not $paint.HasExited -and $paint.MainWindowTitle.Contains($name)) {
            [void]$paint.CloseMainWindow()
            # The packaged app may remain resident after its window closes.
            $deadline = [DateTime]::UtcNow.AddSeconds(15)
            do {
                Start-Sleep -Milliseconds 250
                $paint.Refresh()
                $result.closed = $paint.HasExited -or $paint.MainWindowHandle -eq 0
            } while (-not $result.closed -and [DateTime]::UtcNow -lt $deadline)
            if (-not $result.closed) {
                if ($result.ok) { $result.stage = "cleanup" }
                $result.closed = $false
                $result.ok = $false
            }
        }
        if ($file -and $result.ok -and $result.closed -and (Test-Path -LiteralPath $file)) {
            Remove-Item -LiteralPath $file
        }
    }
    Emit-Json $result
}

switch ($Action) {
    "paint-baseline" {
        try {
            Initialize-PaintProbe
            Emit-Json @{ ok = $true; sequence = [PaintProbe]::GetClipboardSequenceNumber() }
        } catch {
            Emit-Json @{ ok = $false }
        }
    }

    "copy-image" {
        $exe = Join-Path $WorkDir "windowsimage.exe"
        Copy-Item -LiteralPath (Join-Path $StageShare "windowsimage.exe") -Destination $exe -Force
        $hash = & $exe -copy-image $ImageSource
        if ($LASTEXITCODE -ne 0 -or $hash -notmatch '^[a-f0-9]{64}$') { throw "Windows clipboard verification failed" }
        Emit-Json @{ ok = $true; source_sha256 = $hash; binary_sha256 = Get-FileSha256 $exe }
    }

    "paint-paste" {
        Invoke-PaintPaste
    }

    "stage" {
        if (-not $StageShare -or -not $WorkDir) {
            throw "StageShare and WorkDir are required"
        }
        if (-not (Test-Path $StageShare)) {
            throw "StageShare not reachable: $StageShare"
        }
        New-Item -ItemType Directory -Force -Path $WorkDir | Out-Null
        $binDir = Join-Path $WorkDir "bin"
        New-Item -ItemType Directory -Force -Path $binDir | Out-Null
        foreach ($name in @("unic-desktop.exe", "unicd.exe", "unic.exe")) {
            $src = Join-Path $StageShare $name
            if (-not (Test-Path $src)) {
                throw "Missing staged binary: $src"
            }
            Copy-Item -Force $src (Join-Path $binDir $name)
        }
        $hashes = @{
            "unic-desktop.exe" = Get-FileSha256 (Join-Path $binDir "unic-desktop.exe")
            "unicd.exe" = Get-FileSha256 (Join-Path $binDir "unicd.exe")
            "unic.exe" = Get-FileSha256 (Join-Path $binDir "unic.exe")
        }
        Emit-Json @{
            ok = $true
            work_dir = $WorkDir
            bin_dir = $binDir
            hashes = $hashes
        }
    }

    "preflight" {
        $arch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
        $osVer = [System.Environment]::OSVersion.VersionString
        $sessionId = (Get-Process -Id $PID).SessionId
        $derpOk = $false
        $derpErr = ""
        if ($DerpMapUrl) {
            try {
                $resp = Invoke-WebRequest -UseBasicParsing -Uri $DerpMapUrl -TimeoutSec 8
                $derpOk = ($resp.StatusCode -eq 200)
            } catch {
                $derpErr = $_.Exception.Message
            }
        }
        $binDir = Join-Path $WorkDir "bin"
        $hashes = @{}
        if (Test-Path $binDir) {
            foreach ($name in @("unic-desktop.exe", "unicd.exe", "unic.exe")) {
                $p = Join-Path $binDir $name
                if (Test-Path $p) {
                    $hashes[$name] = Get-FileSha256 $p
                }
            }
        }
        Emit-Json @{
            ok = ($arch -eq "Arm64" -and $sessionId -gt 0 -and ($derpOk -or -not $DerpMapUrl))
            arch = $arch
            os_version = $osVer
            session_id = $sessionId
            derp_reachable = $derpOk
            derp_error = $derpErr
            hashes = $hashes
        }
    }

    "start" {
        $binDir = Join-Path $WorkDir "bin"
        if (-not $ProfileDir) {
            throw "ProfileDir is required"
        }
        if ($PhotoLibrary -eq "true") {
            Add-Type -TypeDefinition @"
using System.Runtime.InteropServices;
public static class AlbumBoard {
    [DllImport("user32.dll")] public static extern int CountClipboardFormats();
}
"@
            if ([AlbumBoard]::CountClipboardFormats() -ne 0) {
                throw "Use a disposable Windows session with an empty clipboard"
            }
        }
        New-Item -ItemType Directory -Force -Path $ProfileDir | Out-Null

        # Initialize a fresh profile to bypass first-install setup wizard cleanly even if v1 data exists on the VM.
        $initRes = Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("init", "--fresh")
        if ($initRes.code -ne 0) {
            throw "unic init --fresh failed ($($initRes.code)): $($initRes.stderr) $($initRes.stdout)"
        }

        # Write isolated production config: device sync enabled, explicit local DERP map URL,
        # automatic outbound sync / relay / telemetry disabled. Keep incoming writes enabled.
        $cfgPath = Join-Path $ProfileDir "config.toml"
        $derpLine = if ($DerpMapUrl) { "derp_map_url = `"$DerpMapUrl`"" } else { "" }
        $cfgBody = @"
device_name = "$DeviceName"

[sync]
enabled = true
automatic = $AutoSend
on_restore = false
files = true
$derpLine

[sync.relay]
enabled = false

[telemetry]
enabled = false

[desktop]
launch_at_login = false
start_in_background = false
"@
        if ($PhotoLibrary -eq "true") {
            # Keep received files off any shared Downloads folder.
            $inbox = Join-Path $WorkDir "album-inbox"
            New-Item -ItemType Directory -Path $inbox | Out-Null
            $cfgBody += "`n[storage]`ninbox = '$inbox'`n"
        }
        Set-Content -Path $cfgPath -Value $cfgBody -Encoding UTF8

        $desktopExe = Join-Path $binDir "unic-desktop.exe"
        $psi = New-Object System.Diagnostics.ProcessStartInfo
        $psi.FileName = $desktopExe
        $psi.WorkingDirectory = $binDir
        $psi.UseShellExecute = $false
        $psi.EnvironmentVariables["UNIC_HOME"] = $ProfileDir
        $proc = [System.Diagnostics.Process]::Start($psi)

        # Wait for the Desktop-owned unicd private socket to accept probe CLI requests.
        $deadline = (Get-Date).AddSeconds($TimeoutSec)
        $statusObj = $null
        $ticket = ""
        while ((Get-Date) -lt $deadline) {
            Start-Sleep -Milliseconds 700
            $st = Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("status", "--json")
            if ($st.code -eq 0 -and $st.stdout) {
                try {
                    $candidate = $st.stdout | ConvertFrom-Json
                    if ($candidate.daemon -and $candidate.daemon.running -eq $true -and $candidate.id) {
                        $statusObj = $candidate
                        if ($Pairing -eq "nearby") { break }
                        $addrRes = Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("device", "addr")
                        if ($addrRes.code -eq 0 -and $addrRes.stdout -match "unic-pair:") {
                            $ticket = ($addrRes.stdout -split "`r?`n" | Where-Object { $_ -match "unic-pair:" } | Select-Object -First 1).Trim()
                            break
                        }
                    }
                } catch {
                }
            }
        }
        if (-not $statusObj -or ($Pairing -eq "ticket" -and -not $ticket)) {
            throw "Desktop-owned service did not reach the requested pairing state within ${TimeoutSec}s"
        }

        $unicdProcs = @(Get-Process -Name "unicd" -ErrorAction SilentlyContinue | Where-Object {
            try { $_.Path -and $_.Path.StartsWith($binDir, [System.StringComparison]::OrdinalIgnoreCase) } catch { $false }
        })
        $desktopProcs = @(Get-Process -Name "unic-desktop" -ErrorAction SilentlyContinue | Where-Object {
            try { $_.Path -and $_.Path.StartsWith($binDir, [System.StringComparison]::OrdinalIgnoreCase) } catch { $false }
        })

        $pidFile = Join-Path $ProfileDir "owned-pids.json"
        @{
            launcher_pid = $proc.Id
            desktop_pids = @($desktopProcs | ForEach-Object { $_.Id })
            unicd_pids = @($unicdProcs | ForEach-Object { $_.Id })
        } | ConvertTo-Json | Set-Content -Path $pidFile -Encoding UTF8

        Emit-Json @{
            ok = $true
            profile_dir = $ProfileDir
            launcher_pid = $proc.Id
            desktop_pids = @($desktopProcs | ForEach-Object { $_.Id })
            unicd_pids = @($unicdProcs | ForEach-Object { $_.Id })
            status = $statusObj
            ticket = $ticket
        }
    }

    "pending" {
        $binDir = Join-Path $WorkDir "bin"
        $res = Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("device", "list", "--json")
        if ($res.code -ne 0) {
            throw "unic device list failed ($($res.code)): $($res.stderr)"
        }
        $obj = $res.stdout | ConvertFrom-Json
        Emit-Json @{
            ok = $true
            devices = $obj
        }
    }

    "approve" {
        $binDir = Join-Path $WorkDir "bin"
        if (-not $PeerId -or -not $Fingerprint) {
            throw "PeerId and Fingerprint are required"
        }
        $appRes = Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("device", "approve", $PeerId, $Fingerprint)
        if ($appRes.code -ne 0) {
            throw "unic device approve failed ($($appRes.code)): $($appRes.stderr) $($appRes.stdout)"
        }

        $deadline = (Get-Date).AddSeconds($TimeoutSec)
        $connectedPeer = $null
        while ((Get-Date) -lt $deadline) {
            Start-Sleep -Milliseconds 600
            $listRes = Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("device", "list", "--json")
            if ($listRes.code -eq 0 -and $listRes.stdout) {
                $obj = $listRes.stdout | ConvertFrom-Json
                $peers = @()
                if ($obj.peers) { $peers = @($obj.peers) }
                elseif ($obj -is [System.Array]) { $peers = @($obj) }
                foreach ($p in $peers) {
                    if ($p.id -eq $PeerId -and ($p.online -eq $true -or $p.connected -eq $true -or $p.connection -eq "connected")) {
                        $connectedPeer = $p
                        break
                    }
                }
                if ($null -ne $connectedPeer) { break }
            }
        }
        Emit-Json @{
            ok = ($null -ne $connectedPeer)
            approve_output = $appRes.stdout
            peer = $connectedPeer
        }
    }

    "recv-list" {
        $binDir = Join-Path $WorkDir "bin"
        $recvRes = Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("recv", "list", "--json")
        if ($recvRes.code -ne 0) {
            throw "unic recv list failed ($($recvRes.code)): $($recvRes.stderr)"
        }
        $histRes = Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("history", "list", "--json")
        $recvObj = $recvRes.stdout | ConvertFrom-Json
        $histObj = $null
        if ($histRes.code -eq 0 -and $histRes.stdout) {
            $histObj = $histRes.stdout | ConvertFrom-Json
        }
        Emit-Json @{
            ok = $true
            recv = $recvObj
            history = $histObj
        }
    }

    "export-and-ui" {
        $binDir = Join-Path $WorkDir "bin"
        if (-not $HistoryId -or -not $ExportOutDir) {
            throw "HistoryId and ExportOutDir are required"
        }
        if (Test-Path $ExportOutDir) {
            Remove-Item -Recurse -Force $ExportOutDir
        }
        New-Item -ItemType Directory -Force -Path $ExportOutDir | Out-Null
        $expRes = Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("history", "export", $HistoryId, "--output", $ExportOutDir)
        if ($expRes.code -ne 0) {
            throw "unic history export failed ($($expRes.code))"
        }
        $files = @(Get-ChildItem -Path $ExportOutDir -File -Recurse | Sort-Object FullName)
        # The host verifies the exported bytes directly. Return only the
        # receipt fields it consumes, without paths or UI text over prlctl.
        $desktopPids = @((Get-OwnedProcesses $binDir) | Where-Object { $_.ProcessName -eq "unic-desktop" } | ForEach-Object { $_.Id })
        $ui = Capture-DesktopWindowAndUIA -DesktopPids $desktopPids -ExpectedText $ExpectedText -OutPng $ScreenshotOut
        Emit-Json @{
            ok = ($files.Count -gt 0)
            ui = $ui
        }
    }

    "stop" {
        $binDir = Join-Path $WorkDir "bin"
        $forced = @()
        if ($ProfileDir -and (Test-Path $binDir)) {
            [void](Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("service", "stop"))
            [void](Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("daemon", "stop"))
        }
        $owned = @(Get-OwnedProcesses $binDir)
        foreach ($p in $owned) {
            try { [void]$p.CloseMainWindow() } catch {}
        }
        Start-Sleep -Seconds 2
        $remaining = @(Get-OwnedProcesses $binDir)
        foreach ($p in $remaining) {
            try {
                Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
                $forced += $p.Id
            } catch {}
        }
        Start-Sleep -Milliseconds 500
        $stillRunning = @(Get-OwnedProcesses $binDir)
        $removed = $true
        if ($PhotoLibrary -eq "true" -and $stillRunning.Count -eq 0) {
            $inbox = Join-Path $WorkDir "album-inbox"
            if (Test-Path -LiteralPath $inbox) {
                Remove-Item -LiteralPath $inbox -Recurse -Force
            }
        }
        if ($ProfileDir -and (Test-Path $ProfileDir)) {
            try {
                Remove-Item -Recurse -Force $ProfileDir
            } catch {
                $removed = $false
            }
        }
        Emit-Json @{
            ok = ($stillRunning.Count -eq 0 -and $removed)
            forced_pids = $forced
            still_running = @($stillRunning | ForEach-Object { $_.Id })
            profile_removed = $removed
        }
    }
}
