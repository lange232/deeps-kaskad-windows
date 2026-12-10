param(
    [Parameter(Mandatory = $true)][string]$ProcessName,
    [Parameter(Mandatory = $true)][string]$Out,
    [int]$WaitSeconds = 15,
    [string]$Launch,
    [string]$Log
)

# Captures the visible window of a process on the interactive desktop.
# MainWindowHandle is unreliable for hosts such as WebView2, so the window is
# found by enumerating top-level windows and matching the process id.

# powershell -File passes trailing arguments through verbatim, so a quoted
# path from the caller keeps its quotes. Strip them before starting.
if ($Launch) { $Launch = $Launch.Trim().Trim("'").Trim('"') }

$ErrorActionPreference = 'Stop'
function Note([string]$message) {
    if ($Log) { Add-Content -LiteralPath $Log -Value ((Get-Date).ToString('HH:mm:ss') + ' ' + $message) }
}
Note "start $ProcessName -> $Out"
Add-Type -AssemblyName System.Drawing, System.Windows.Forms
Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;

public static class WinShot {
    [StructLayout(LayoutKind.Sequential)] public struct Rect { public int Left, Top, Right, Bottom; }

    public delegate bool EnumProc(IntPtr hwnd, IntPtr param);

    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc callback, IntPtr param);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint pid);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr hwnd, out Rect rect);
    [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern bool BringWindowToTop(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hwnd, int command);
    [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr context);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr hwnd, StringBuilder name, int count);

    public static IntPtr Largest(uint wanted) {
        IntPtr best = IntPtr.Zero;
        long bestArea = 0;
        EnumWindows(delegate(IntPtr hwnd, IntPtr unused) {
            uint pid;
            GetWindowThreadProcessId(hwnd, out pid);
            if (pid != wanted || !IsWindowVisible(hwnd)) return true;
            Rect rect;
            if (!GetWindowRect(hwnd, out rect)) return true;
            long area = (long)(rect.Right - rect.Left) * (rect.Bottom - rect.Top);
            if (area > bestArea) { bestArea = area; best = hwnd; }
            return true;
        }, IntPtr.Zero);
        return best;
    }
}
'@

[void][WinShot]::SetProcessDpiAwarenessContext([IntPtr](-4))

if ($Launch) { Start-Process -FilePath $Launch | Out-Null }

$deadline = [DateTime]::UtcNow.AddSeconds($WaitSeconds)
$hwnd = [IntPtr]::Zero
$processIds = @()
while ([DateTime]::UtcNow -lt $deadline) {
    # A service and its UI share the image name; only the desktop one has a window.
    $processIds = @(Get-Process -Name $ProcessName -ErrorAction SilentlyContinue | ForEach-Object { $_.Id })
    foreach ($processId in $processIds) {
        $candidate = [WinShot]::Largest([uint32]$processId)
        if ($candidate -ne [IntPtr]::Zero) { $hwnd = $candidate; break }
    }
    if ($hwnd -ne [IntPtr]::Zero) { break }
    Start-Sleep -Milliseconds 250
}
if (-not $processIds.Count) { Note "process missing"; throw "Process $ProcessName is not running" }
if ($hwnd -eq [IntPtr]::Zero) { Note "no window in pids $($processIds -join ',')"; throw "No visible window for $ProcessName" }

[void][WinShot]::ShowWindow($hwnd, 9) # SW_RESTORE
[void][WinShot]::BringWindowToTop($hwnd)
[void][WinShot]::SetForegroundWindow($hwnd)
Start-Sleep -Milliseconds 900

$rect = New-Object WinShot+Rect
if (-not [WinShot]::GetWindowRect($hwnd, [ref]$rect)) { throw 'GetWindowRect failed' }
$bounds = [Drawing.Rectangle]::FromLTRB($rect.Left, $rect.Top, $rect.Right, $rect.Bottom)
$visible = [Drawing.Rectangle]::Intersect($bounds, [Windows.Forms.SystemInformation]::VirtualScreen)
if ($visible.IsEmpty) { throw 'Window is outside the visible desktop' }

$bitmap = [Drawing.Bitmap]::new($visible.Width, $visible.Height)
try {
    $graphics = [Drawing.Graphics]::FromImage($bitmap)
    try { $graphics.CopyFromScreen($visible.Location, [Drawing.Point]::Empty, $visible.Size) }
    finally { $graphics.Dispose() }
    $bitmap.Save($Out, [Drawing.Imaging.ImageFormat]::Png)
} finally { $bitmap.Dispose() }

Note ("captured " + $visible.Width + "x" + $visible.Height + " at " + $visible.X + "," + $visible.Y)
