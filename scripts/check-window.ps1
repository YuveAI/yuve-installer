param(
  [Parameter(Mandatory)][string]$Exe,
  [Parameter(Mandatory)][string]$OutDir
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class Win {
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int L, T, R, B; }
  [StructLayout(LayoutKind.Sequential)] public struct MONITORINFO { public int cbSize; public RECT rcMonitor; public RECT rcWork; public int dwFlags; }
  [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr v);
  [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] public static extern IntPtr MonitorFromWindow(IntPtr h, int f);
  [DllImport("user32.dll")] public static extern bool GetMonitorInfo(IntPtr m, ref MONITORINFO i);
  [DllImport("user32.dll")] public static extern uint GetDpiForWindow(IntPtr h);
  [DllImport("user32.dll")] public static extern int GetWindowLong(IntPtr h, int i);
  [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h, IntPtr dc, uint f);
}
'@
[void][Win]::SetProcessDpiAwarenessContext([IntPtr](-4))
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
$work = Join-Path $env:RUNNER_TEMP 'window-check'
New-Item -ItemType Directory -Force -Path $work | Out-Null
$env:YUVE_LAUNCHER_DATA = Join-Path $work 'data'
$log = Join-Path $work 'window.log'
$env:YUVE_WINDOW_LOG = $log

$p = Start-Process -FilePath $Exe -PassThru
try {
  $hwnd = [IntPtr]::Zero
  for ($i = 0; $i -lt 120; $i++) {
    Start-Sleep -Milliseconds 500
    $p.Refresh()
    if ($p.HasExited) { throw "YuveLauncher.exe exited with $($p.ExitCode)" }
    if ($p.MainWindowHandle -ne [IntPtr]::Zero -and [Win]::IsWindowVisible($p.MainWindowHandle)) { $hwnd = $p.MainWindowHandle; break }
  }
  if ($hwnd -eq [IntPtr]::Zero) { throw 'The launcher window did not appear' }
  Start-Sleep -Seconds 3

  $r = New-Object Win+RECT
  [void][Win]::GetWindowRect($hwnd, [ref]$r)
  $mi = New-Object Win+MONITORINFO
  $mi.cbSize = [Runtime.InteropServices.Marshal]::SizeOf($mi)
  [void][Win]::GetMonitorInfo([Win]::MonitorFromWindow($hwnd, 2), [ref]$mi)
  $dpi = [int][Win]::GetDpiForWindow($hwnd)
  $pw = $mi.rcMonitor.R - $mi.rcMonitor.L; $ph = $mi.rcMonitor.B - $mi.rcMonitor.T
  $sw = [int][Math]::Floor($pw * 96 / $dpi); $sh = [int][Math]::Floor($ph * 96 / $dpi)
  $ew = [Math]::Max(640, [int][Math]::Floor($sw * 0.75)); $eh = [Math]::Max(420, [int][Math]::Floor($sh * 0.75))
  $xw = [int][Math]::Floor($ew * $dpi / 96); $xh = [int][Math]::Floor($eh * $dpi / 96)
  $ww = $r.R - $r.L; $wh = $r.B - $r.T
  $summary = "screen $($pw)x$($ph) physical, $($sw)x$($sh) logical at $dpi DPI; window $($ww)x$($wh) physical; expected $($ew)x$($eh) logical ($($xw)x$($xh) physical)"
  Write-Host $summary
  if (-not (Test-Path -LiteralPath $log)) { throw 'The launcher did not report its window size' }
  $v = (Get-Content -LiteralPath $log -Raw).Trim() -split ' ' | ForEach-Object { [int]$_ }
  Write-Host "Wails reports screen $($v[0])x$($v[1]) logical, $($v[2])x$($v[3]) physical, window $($v[4])x$($v[5]) logical"
  if ($v[0] -ne $sw -or $v[1] -ne $sh -or $v[2] -ne $pw -or $v[3] -ne $ph) { throw 'Wails screen size differs from the monitor' }
  if ([Math]::Abs($ww - $xw) -gt 1 -or [Math]::Abs($wh - $xh) -gt 1) { throw 'The window is not three quarters of the screen' }
  if (([Win]::GetWindowLong($hwnd, -16) -band 0x40000) -eq 0) { throw 'The window is not resizable' }
  Set-Content -LiteralPath (Join-Path $OutDir 'window-size.txt') -Value $summary

  $bmp = New-Object Drawing.Bitmap $ww, $wh
  $g = [Drawing.Graphics]::FromImage($bmp)
  $dc = $g.GetHdc()
  [void][Win]::PrintWindow($hwnd, $dc, 2)
  $g.ReleaseHdc($dc); $g.Dispose()
  $bmp.Save((Join-Path $OutDir 'launcher-window.png'), [Drawing.Imaging.ImageFormat]::Png)
  $bmp.Dispose()
} finally {
  if (-not $p.HasExited) { Stop-Process -Id $p.Id -Force }
}

$browser = @("$env:ProgramFiles\Google\Chrome\Application\chrome.exe", "${env:ProgramFiles(x86)}\Google\Chrome\Application\chrome.exe", "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe") | Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
if (-not $browser) { throw 'No Chromium browser found' }
$shot = Join-Path $OutDir 'launcher-ui.png'
$url = ([Uri](Resolve-Path 'frontend/dist/index.html').Path).AbsoluteUri
$profile = Join-Path $work 'browser'
$browserArgs = @('--headless=new', '--disable-gpu', '--hide-scrollbars', '--no-first-run', "--user-data-dir=$profile", '--force-device-scale-factor=2', "--window-size=$ew,$eh", '--virtual-time-budget=3000', "--screenshot=$shot", $url)
Start-Process -FilePath $browser -ArgumentList $browserArgs -Wait
$img = [Drawing.Image]::FromFile($shot)
$iw = $img.Width; $ih = $img.Height; $img.Dispose()
Write-Host "launcher-ui.png $($iw)x$($ih)"
if ($iw -ne 2 * $ew -or $ih -ne 2 * $eh) { throw "Unexpected screenshot size $($iw)x$($ih)" }
