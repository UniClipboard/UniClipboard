param([string]$install)
$ErrorActionPreference = 'Stop'
  # The silent uninstaller requires these files to be closed for exclusive writing.
  $busyFiles = [Collections.Generic.HashSet[string]]::new()
  $deadline = [DateTime]::UtcNow.AddSeconds(15)
  do {
    $blocked = @()
    foreach ($name in @('unic-desktop.exe', 'unicd.exe', 'unic.exe')) {
      try {
        [IO.File]::Open((Join-Path $install $name), 'Open', 'Write', 'None').Dispose()
      } catch {
        $cause = $_.Exception.GetBaseException()
        if ($cause -isnot [IO.IOException] -or ($cause.HResult -band 65535) -notin @(32, 33)) { throw }
        $blocked += $name
        [void]$busyFiles.Add($name)
      }
    }
    if ($blocked.Count -eq 0) { break }
    Start-Sleep -Milliseconds 50
  } while ([DateTime]::UtcNow -lt $deadline)
  if ($blocked.Count -gt 0) { throw "Files are still in use before silent uninstall. $($blocked -join ', ')" }
  $uninstaller = Join-Path $install 'uninstall.exe'
  $p = Start-Process $uninstaller -ArgumentList '/S' -Wait -PassThru
  if ($p.ExitCode -ne 0) { throw "Uninstall exited with code $($p.ExitCode)." }
  Write-Host "Busy before uninstall: $($busyFiles -join ', '); exit code: $($p.ExitCode)"
  foreach ($name in @('unic-desktop.exe','unicd.exe','unic.exe','uninstall.exe')) {
    if (Test-Path (Join-Path $install $name)) { throw "Uninstall left $name" }
  }
