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
  public static extern IntPtr GetForegroundWindow();
  [DllImport("user32.dll")]
  public static extern bool GetClientRect(IntPtr window, out Rect bounds);
  [DllImport("user32.dll", SetLastError = true)]
  public static extern bool PostMessageW(IntPtr window, uint msg, IntPtr wParam, IntPtr lParam);
  [DllImport("user32.dll", SetLastError = true)]
  public static extern bool PrintWindow(IntPtr window, IntPtr dc, uint flags);
  [DllImport("user32.dll")]
  public static extern bool SetProcessDpiAwarenessContext(IntPtr value);
  [DllImport("user32.dll")]
  public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")]
  public static extern void mouse_event(uint flags, uint x, uint y, uint data, UIntPtr extra);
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
$foreground = [WindowBounds]::GetForegroundWindow() -eq $handle
if ($Action -eq 'settings') {
  if ($foreground) {
    [void][WindowBounds]::SetCursorPos($bounds.Left + [int]($width * 0.10), $bounds.Bottom - [int]($height * 0.045))
    [WindowBounds]::mouse_event(2, 0, 0, 0, [UIntPtr]::Zero)
    [WindowBounds]::mouse_event(4, 0, 0, 0, [UIntPtr]::Zero)
  } else {
    $client = [WindowBounds+Rect]::new()
    if (-not [WindowBounds]::GetClientRect($handle, [ref]$client)) { throw 'Cannot read app client bounds.' }
    $x = [int]($client.Right * 0.10)
    $y = [int]($client.Bottom * 0.955)
    $position = [IntPtr]::new(($y -shl 16) -bor $x)
    if (-not [WindowBounds]::PostMessageW($handle, 0x0201, [IntPtr]::new(1), $position)) { throw 'Cannot send mouse down to app window.' }
    if (-not [WindowBounds]::PostMessageW($handle, 0x0202, [IntPtr]::Zero, $position)) { throw 'Cannot send mouse up to app window.' }
  }
  Start-Sleep -Milliseconds 1200
}
$bitmap = [Drawing.Bitmap]::new($width, $height)
$graphics = [Drawing.Graphics]::FromImage($bitmap)
try {
  $deviceContext = $graphics.GetHdc()
  try {
    if (-not [WindowBounds]::PrintWindow($handle, $deviceContext, 2)) { throw 'Target window could not be rendered.' }
  } finally {
    $graphics.ReleaseHdc($deviceContext)
  }
  $bitmap.Save($Destination, [Drawing.Imaging.ImageFormat]::Png)
} finally {
  $graphics.Dispose()
  $bitmap.Dispose()
}
