param([string]$Program, [string]$Destination, [string]$Action)
$ErrorActionPreference = 'Stop'
if ($Action -eq 'wait-for-exit') {
  $folder = (Split-Path $Program) + '\'
  $deadline = [DateTime]::UtcNow.AddSeconds(20)
  do {
    $owners = Get-Process | Where-Object { $_.Path -and $_.Path.StartsWith($folder, [StringComparison]::OrdinalIgnoreCase) }
    if (-not $owners) { exit 0 }
    Start-Sleep -Milliseconds 200
  } while ([DateTime]::UtcNow -lt $deadline)
  throw ('Desktop still owns task files: ' + (($owners | ForEach-Object { $_.ProcessName + ':' + $_.Id }) -join ', '))
}
Add-Type -AssemblyName System.Drawing
Add-Type @"
using System;
using System.Runtime.InteropServices;
public static class WindowBounds {
  [StructLayout(LayoutKind.Sequential)]
  public struct Rect { public int Left, Top, Right, Bottom; }
  [DllImport("user32.dll")]
  public static extern bool GetWindowRect(IntPtr window, out Rect bounds);
  [DllImport("user32.dll")]
  public static extern bool IsWindowVisible(IntPtr window);
  [DllImport("user32.dll")]
  public static extern bool SetForegroundWindow(IntPtr window);
  [DllImport("user32.dll")]
  public static extern bool SetProcessDpiAwarenessContext(IntPtr value);
  [DllImport("user32.dll")]
  public static extern IntPtr GetForegroundWindow();
  [DllImport("user32.dll")]
  public static extern void keybd_event(byte key, byte scan, uint flags, UIntPtr extra);
}
"@
[void][WindowBounds]::SetProcessDpiAwarenessContext([IntPtr]::new(-4))
$window = Get-Process -Name ([IO.Path]::GetFileNameWithoutExtension($Program)) |
  Where-Object { $_.Path -eq $Program -and $_.MainWindowHandle -ne 0 -and
    [WindowBounds]::IsWindowVisible($_.MainWindowHandle) } | Select-Object -First 1
if (-not $window) { throw 'No native UniClipboard window is visible on the runner desktop.' }
$handle = $window.MainWindowHandle
[void][WindowBounds]::SetForegroundWindow($handle)
$bounds = [WindowBounds+Rect]::new()
if (-not [WindowBounds]::GetWindowRect($handle, [ref]$bounds)) { throw 'Cannot read native window bounds.' }
$width = $bounds.Right - $bounds.Left
$height = $bounds.Bottom - $bounds.Top
if ($width -lt 450 -or $height -lt 300) { throw 'Native window is too small.' }
if ($Action -eq 'settings') {
  if ([WindowBounds]::GetForegroundWindow() -ne $handle) { throw 'Cannot focus the native window for Ctrl+Comma.' }
  [WindowBounds]::keybd_event(0x11, 0, 0, [UIntPtr]::Zero)
  try {
    [WindowBounds]::keybd_event(0xBC, 0, 0, [UIntPtr]::Zero)
    [WindowBounds]::keybd_event(0xBC, 0, 2, [UIntPtr]::Zero)
  } finally {
    [WindowBounds]::keybd_event(0x11, 0, 2, [UIntPtr]::Zero)
  }
  Start-Sleep -Milliseconds 1200
}
$bitmap = [Drawing.Bitmap]::new($width, $height)
$graphics = [Drawing.Graphics]::FromImage($bitmap)
try {
  $graphics.CopyFromScreen($bounds.Left, $bounds.Top, 0, 0, $bitmap.Size)
  $bitmap.Save($Destination, [Drawing.Imaging.ImageFormat]::Png)
} finally {
  $graphics.Dispose()
  $bitmap.Dispose()
}
