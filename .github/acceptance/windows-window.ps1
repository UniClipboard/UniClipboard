param([string]$Program, [string]$Destination)
$ErrorActionPreference = 'Stop'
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
}
"@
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
$bitmap = [Drawing.Bitmap]::new($width, $height)
$graphics = [Drawing.Graphics]::FromImage($bitmap)
try {
  $graphics.CopyFromScreen($bounds.Left, $bounds.Top, 0, 0, $bitmap.Size)
  $bitmap.Save($Destination, [Drawing.Imaging.ImageFormat]::Png)
} finally {
  $graphics.Dispose()
  $bitmap.Dispose()
}
