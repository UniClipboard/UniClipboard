param(
    [Parameter(Mandatory = $true)]
    [ValidateSet("preflight", "stage", "start", "pending", "approve", "recv-list", "export-and-ui", "stop")]
    [string]$Action,

    [string]$WorkDir = "",
    [string]$StageShare = "",
    [string]$ProfileDir = "",
    [string]$DerpMapUrl = "",
    [string]$DeviceName = "Windows-E2E-Desktop",
    [string]$PeerId = "",
    [string]$Fingerprint = "",
    [string]$HistoryId = "",
    [string]$ExpectedText = "",
    [string]$ScreenshotOut = "",
    [string]$ExportOutDir = "",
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
    $uiaTexts = New-Object System.Collections.Generic.List[string]
    $windowFound = $false
    $windowTitle = ""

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
            $windowTitle = [string]$win.Current.Name
            $all = $win.FindAll(
                [System.Windows.Automation.TreeScope]::Descendants,
                [System.Windows.Automation.Condition]::TrueCondition
            )
            for ($i = 0; $i -lt $all.Count -and $uiaTexts.Count -lt 200; $i++) {
                $el = $all.Item($i)
                $name = [string]$el.Current.Name
                if (-not [string]::IsNullOrWhiteSpace($name)) {
                    $uiaTexts.Add($name)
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
        window_title = $windowTitle
        uia_text_count = $uiaTexts.Count
        uia_matched_expected = $uiaMatched
        uia_sample = @($uiaTexts | Select-Object -First 25)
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

switch ($Action) {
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
        New-Item -ItemType Directory -Force -Path $ProfileDir | Out-Null

        # Initialize a fresh profile to bypass first-install setup wizard cleanly even if v1 data exists on the VM.
        $initRes = Invoke-Unic -BinDir $binDir -UnicHome $ProfileDir -DerpUrl $DerpMapUrl -CliArgs @("init", "--fresh")
        if ($initRes.code -ne 0) {
            throw "unic init --fresh failed ($($initRes.code)): $($initRes.stderr) $($initRes.stdout)"
        }

        # Write isolated production config: device sync enabled, explicit local DERP map URL,
        # auto sync / auto apply / relay / telemetry disabled.
        $cfgPath = Join-Path $ProfileDir "config.toml"
        $derpLine = if ($DerpMapUrl) { "derp_map_url = `"$DerpMapUrl`"" } else { "" }
        $cfgBody = @"
device_name = "$DeviceName"

[sync]
enabled = true
automatic = false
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
        if (-not $ticket) {
            throw "Desktop-owned service or pairing ticket did not become ready within ${TimeoutSec}s"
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
            throw "unic history export failed ($($expRes.code)): $($expRes.stderr) $($expRes.stdout)"
        }
        $files = @(Get-ChildItem -Path $ExportOutDir -File -Recurse | Sort-Object FullName)
        $exported = @()
        foreach ($f in $files) {
            $exported += @{
                name = $f.Name
                rel = $f.FullName.Substring($ExportOutDir.Length).TrimStart('\')
                size = $f.Length
                sha256 = Get-FileSha256 $f.FullName
            }
        }
        $desktopPids = @((Get-OwnedProcesses $binDir) | Where-Object { $_.ProcessName -eq "unic-desktop" } | ForEach-Object { $_.Id })
        $ui = Capture-DesktopWindowAndUIA -DesktopPids $desktopPids -ExpectedText $ExpectedText -OutPng $ScreenshotOut
        Emit-Json @{
            ok = ($exported.Count -gt 0)
            export_stdout = $expRes.stdout
            files = $exported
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
