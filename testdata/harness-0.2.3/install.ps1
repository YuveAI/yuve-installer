# Yuve installer for Windows.
#   irm https://yuve.dev/install.ps1 | iex
#   $env:YUVE_API_KEY = '<key>'; irm https://yuve.dev/install.ps1 | iex
# Re-running upgrades the application and keeps the existing configuration in ~/.yuve.
& {
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$ReleaseUrl = if ($env:YUVE_RELEASE_URL) { $env:YUVE_RELEASE_URL.TrimEnd('/') } else { 'https://yuve.dev/releases/latest' }
$YuveHome = if ($env:YUVE_INSTALL_HOME) { $env:YUVE_INSTALL_HOME } elseif ($env:YUVE_HOME) { $env:YUVE_HOME } else { Join-Path $env:USERPROFILE '.yuve' }
$UvVersion = '0.13.5'
$PyVersion = '3.14'
$Attempts = 3

function Write-Step([string]$Message) { Write-Host "==> $Message" -ForegroundColor Cyan }

function Invoke-Retry([scriptblock]$Action, [string]$What) {
  $delay = 1
  for ($try = 1; ; $try++) {
    try { return (& $Action) }
    catch {
      if ($try -ge $Attempts) { throw "$What failed after $Attempts attempts: $($_.Exception.Message)" }
      Write-Host "yuve installer: $What failed (attempt $try/$Attempts), retrying in ${delay}s"
      Start-Sleep -Seconds $delay
      $delay *= 2
    }
  }
}

function Get-Download([string]$Url, [string]$Dest) {
  Invoke-Retry {
    $client = New-Object System.Net.WebClient
    try { $client.DownloadFile($Url, $Dest) } finally { $client.Dispose() }
  } "download of $Url"
}

function Test-Sha256([string]$Path, [string]$Want) {
  $got = (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash.ToLowerInvariant()
  if ($got -ne $Want.ToLowerInvariant()) { throw "checksum mismatch for $(Split-Path -Leaf $Path)" }
}

function Invoke-Native([string]$Exe, [string[]]$Arguments) {
  $prev = $ErrorActionPreference
  $ErrorActionPreference = 'Continue'
  try { $out = & $Exe @Arguments 2>&1 | ForEach-Object { "$_" } } finally { $ErrorActionPreference = $prev }
  if ($LASTEXITCODE -ne 0) { throw "$(Split-Path -Leaf $Exe) exited with $LASTEXITCODE`n$($out -join "`n")" }
  return $out
}

function Expand-Zip([string]$Zip, [string]$Dest) {
  Add-Type -AssemblyName System.IO.Compression.FileSystem
  [System.IO.Compression.ZipFile]::ExtractToDirectory($Zip, $Dest)
}

$Work = $null
$saved = @{}
$uvEnv = @{
  UV_NO_CONFIG = '1'; UV_PYTHON_PREFERENCE = 'only-managed'; UV_PYTHON_INSTALL_BIN = '0'
  UV_LINK_MODE = 'hardlink'; UV_NO_PROGRESS = '1'; UV_CACHE_DIR = $null; UV_PYTHON_INSTALL_DIR = $null
  VIRTUAL_ENV = $null; PYTHONPATH = $null; PYTHONHOME = $null
}
try {
  $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
  switch ($arch) {
    'AMD64' { $uvTarget = 'x86_64-pc-windows-msvc'; $uvSha = 'a38b8d1902b7cfbc76b423ba1bb456f623f42064cdc72628b6075b89afd1019a' }
    'ARM64' { $uvTarget = 'aarch64-pc-windows-msvc'; $uvSha = '09f47edf90726084a70f9426f6e3ca4f46e9bf7cbf23b1716ec64d60b055fae3' }
    default { throw "unsupported architecture $arch" }
  }

  New-Item -ItemType Directory -Force -Path $YuveHome | Out-Null
  $YuveHome = (Resolve-Path -LiteralPath $YuveHome).ProviderPath.TrimEnd('\')
  $Root = Join-Path $YuveHome 'install'
  New-Item -ItemType Directory -Force -Path $Root | Out-Null
  $Work = Join-Path $Root ('.work.' + [guid]::NewGuid().ToString('N').Substring(0, 8))
  New-Item -ItemType Directory -Path $Work | Out-Null
  Write-Step "Installing Yuve into $YuveHome"

  $sums = Join-Path $Work 'SHA256SUMS'
  Get-Download "$ReleaseUrl/SHA256SUMS" $sums
  $line = Get-Content -LiteralPath $sums | Where-Object { $_ -match '\syuve-[^\s]+-windows\.zip$' } | Select-Object -First 1
  if (-not $line) { $line = Get-Content -LiteralPath $sums | Where-Object { $_ -match '\.zip$' -and $_ -notmatch 'Desktop' } | Select-Object -First 1 }
  if (-not $line) { throw "no release archive listed in $ReleaseUrl/SHA256SUMS" }
  $want, $archive = $line -split '\s+'
  if ($archive -match '[\\/]' -or $archive.StartsWith('.')) { throw 'invalid archive name in SHA256SUMS' }

  $App = Join-Path $Root 'app'
  $Venv = Join-Path $Root 'venv'
  $Uv = Join-Path $Root 'uv\uv.exe'
  $Py = Join-Path $Venv 'Scripts\python.exe'
  $stamp = Join-Path $Root 'archive.sha256'
  $current = if (Test-Path -LiteralPath $stamp) { (Get-Content -LiteralPath $stamp -Raw).Trim() } else { '' }
  $fresh = -not ($current -eq $want -and (Test-Path -LiteralPath (Join-Path $App 'yuve-release.json')))

  # Start the release download in the background while uv and Python are set up.
  $zip = Join-Path $Work $archive
  $dl = $null
  if ($fresh) {
    Write-Step "Downloading $archive"
    $dl = New-Object System.Net.WebClient
    $task = $dl.DownloadFileTaskAsync([uri]"$ReleaseUrl/$archive", $zip)
  } else {
    Write-Step 'Yuve is already up to date'
  }

  $uvEnv.UV_CACHE_DIR = Join-Path $Work 'uv-cache'
  $uvEnv.UV_PYTHON_INSTALL_DIR = Join-Path $Root 'python'
  foreach ($k in $uvEnv.Keys) {
    $saved[$k] = [Environment]::GetEnvironmentVariable($k, 'Process')
    if ($uvEnv[$k]) { Set-Item -LiteralPath "Env:$k" -Value $uvEnv[$k] }
    else { Remove-Item -LiteralPath "Env:$k" -ErrorAction SilentlyContinue }
  }

  if (-not (Test-Path -LiteralPath $Uv)) {
    $uvZip = Join-Path $Work 'uv.zip'
    Get-Download "https://github.com/astral-sh/uv/releases/download/$UvVersion/uv-$uvTarget.zip" $uvZip
    Test-Sha256 $uvZip $uvSha
    $uvTmp = Join-Path $Work 'uv'
    Expand-Zip $uvZip $uvTmp
    $found = Get-ChildItem -LiteralPath $uvTmp -Recurse -Filter 'uv.exe' | Select-Object -First 1
    if (-not $found) { throw 'uv.exe missing from the uv archive' }
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $Uv) | Out-Null
    Move-Item -LiteralPath $found.FullName -Destination $Uv -Force
  }
  if (-not (Test-Path -LiteralPath $Py)) {
    Invoke-Retry { Invoke-Native $Uv @('venv', '--quiet', '--clear', '--python', $PyVersion, $Venv) } 'Python setup' | Out-Null
  }

  $newApp = Join-Path $Work 'app'
  if ($fresh) {
    try { $task.Wait() } catch { Remove-Item -LiteralPath $zip -Force -ErrorAction SilentlyContinue; Get-Download "$ReleaseUrl/$archive" $zip }
    finally { $dl.Dispose() }
    Test-Sha256 $zip $want
    Expand-Zip $zip $newApp
    if (-not (Test-Path -LiteralPath (Join-Path $newApp 'yuve-release.json'))) { throw 'release archive is incomplete' }
  }

  $reqs = if ($fresh) { Join-Path $newApp 'requirements.txt' } else { Join-Path $App 'requirements.txt' }
  $reqSha = (Get-FileHash -Algorithm SHA256 -LiteralPath $reqs).Hash
  $reqStamp = Join-Path $Venv '.yuve-requirements'
  $have = if (Test-Path -LiteralPath $reqStamp) { (Get-Content -LiteralPath $reqStamp -Raw).Trim() } else { '' }
  if ($reqSha -ne $have) {
    Write-Step 'Installing dependencies'
    Invoke-Retry { Invoke-Native $Uv @('pip', 'install', '--quiet', '--python', $Py, '--require-hashes', '--no-deps', '-r', $reqs) } 'dependency install' | Out-Null
    [IO.File]::WriteAllText($reqStamp, $reqSha)
  }

  if ($fresh) {
    if (Test-Path -LiteralPath $App) { Move-Item -LiteralPath $App -Destination (Join-Path $Work 'old-app') }
    Move-Item -LiteralPath $newApp -Destination $App
    [IO.File]::WriteAllText($stamp, $want)
  }

  $utf8 = New-Object System.Text.UTF8Encoding($false)
  [IO.File]::WriteAllText((Join-Path $Venv 'Lib\site-packages\yuve.pth'), "$App`n", $utf8)

  $Bin = Join-Path $YuveHome 'bin'
  New-Item -ItemType Directory -Force -Path $Bin | Out-Null
  $launchers = [ordered]@{ 'yuve' = 'omnis_cli.main'; 'yuve-acp' = 'acp_adapter.entry'; 'yuve-agent' = 'agent.legacy_cli' }
  foreach ($name in $launchers.Keys) {
    $entry = Join-Path $Root "$name.py"
    $module = $launchers[$name]
    # Desktop asks the published launcher for its interpreter (--print-runtime-command)
    # and runs helper modules through --run-module. A shim that forwards every flag to
    # the CLI exits 2, and the GUI then fails to mint the gateway WebSocket ticket.
    $code = @"
import os, sys, json, runpy
root = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(root, 'app'))
sys.argv[0] = os.path.join(os.path.dirname(root), 'bin', '$name.cmd')
if sys.argv[1:2] == ['--print-runtime-command']:
    print(json.dumps([sys.executable]))
    sys.exit(0)
if sys.argv[1:2] == ['--run-module']:
    if len(sys.argv) < 3:
        sys.stderr.write('yuve: --run-module needs a module\n')
        sys.exit(2)
    module = sys.argv.pop(2)
    del sys.argv[1]
    runpy.run_module(module, run_name='__main__', alter_sys=True)
    sys.exit(0)
from $module import main
sys.exit(main())
"@
    $code = $code.Replace([string][char]13 + [string][char]10, [string][char]10) + [string][char]10
    [IO.File]::WriteAllText($entry, $code, $utf8)
    $cmd = "@echo off`r`nsetlocal`r`nset PYTHONHOME=`r`n" + '"%~dp0..\install\venv\Scripts\python.exe" "%~dp0..\install\' + $name + '.py" %*' + "`r`nexit /b %ERRORLEVEL%`r`n"
    [IO.File]::WriteAllText((Join-Path $Bin "$name.cmd"), $cmd, [Text.Encoding]::ASCII)
  }

  $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
  try {
    $userPath = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
    $parts = @($userPath -split ';' | Where-Object { $_ })
    if (-not ($parts | Where-Object { $_.TrimEnd('\') -ieq $Bin })) {
      $key.SetValue('Path', (($parts + $Bin) -join ';'), [Microsoft.Win32.RegistryValueKind]::ExpandString)
      # Setting and clearing a variable through .NET broadcasts the change to Explorer.
      [Environment]::SetEnvironmentVariable('YUVE_INSTALLER_REFRESH', '1', 'User')
      [Environment]::SetEnvironmentVariable('YUVE_INSTALLER_REFRESH', [NullString]::Value, 'User')
    }
  } finally { $key.Close() }
  if (-not (($env:Path -split ';') | Where-Object { $_.TrimEnd('\') -ieq $Bin })) { $env:Path = "$Bin;$env:Path" }

  foreach ($d in 'cron', 'sessions', 'logs', 'pairing', 'hooks', 'image_cache', 'audio_cache', 'memories', 'skills') {
    New-Item -ItemType Directory -Force -Path (Join-Path $YuveHome $d) | Out-Null
  }
  $envFile = Join-Path $YuveHome '.env'
  if (-not (Test-Path -LiteralPath $envFile)) { Copy-Item -LiteralPath (Join-Path $App '.env.example') -Destination $envFile }
  $cfg = Join-Path $YuveHome 'config.yaml'
  if (-not (Test-Path -LiteralPath $cfg)) { Copy-Item -LiteralPath (Join-Path $App 'cli-config.yaml.example') -Destination $cfg }

  $configure = "import sys; from pathlib import Path; sys.path.insert(0, sys.argv[1]); from omnis_cli.yuve_release import configure_install; print(configure_install(Path(sys.argv[2])))"
  $keyState = "$(Invoke-Native $Py @('-c', $configure, $App, $YuveHome) | Select-Object -Last 1)".Trim()
  foreach ($k in 'HERMES_HOME', 'YUVE_HOME') {
    $saved[$k] = [Environment]::GetEnvironmentVariable($k, 'Process')
    Remove-Item -LiteralPath "Env:$k" -ErrorAction SilentlyContinue
  }
  # Native Electron GUI (Yuve Harness) next to the CLI runtime, in <home>\gui.
  $manifestFile = Join-Path $Work 'manifest.json'
  Get-Download "$ReleaseUrl/manifest.json" $manifestFile
  $manifest = Get-Content -LiteralPath $manifestFile -Raw | ConvertFrom-Json
  # PowerShell variable names are case-insensitive, so this must not be $gui: $Gui below is the install folder.
  $guiArtifact = $manifest.artifacts.windows_gui
  if ($guiArtifact -and $guiArtifact.file -and $guiArtifact.sha256) {
    $guiName = [string]$guiArtifact.file
    if ($guiName -match '[\\/]' -or $guiName.StartsWith('.')) { throw 'invalid GUI archive name in manifest.json' }
    $Gui = Join-Path $YuveHome 'gui'
    $guiStamp = Join-Path $Gui '.archive.sha256'
    $guiExe = Join-Path $Gui 'Yuve Harness.exe'
    $guiWant = ([string]$guiArtifact.sha256).ToLowerInvariant()
    $guiHave = if (Test-Path -LiteralPath $guiStamp) { (Get-Content -LiteralPath $guiStamp -Raw).Trim() } else { '' }
    if ($guiHave -ne $guiWant -or -not (Test-Path -LiteralPath $guiExe)) {
      Write-Step "Downloading $guiName"
      $guiZip = Join-Path $Work $guiName
      Get-Download "$ReleaseUrl/$guiName" $guiZip
      Test-Sha256 $guiZip $guiWant
      Write-Step 'Installing the Yuve Harness interface'
      $guiNew = Join-Path $Work 'gui'
      Expand-Zip $guiZip $guiNew
      if (-not (Test-Path -LiteralPath (Join-Path $guiNew 'Yuve Harness.exe'))) {
        $inner = Get-ChildItem -LiteralPath $guiNew -Directory | Where-Object { Test-Path -LiteralPath (Join-Path $_.FullName 'Yuve Harness.exe') } | Select-Object -First 1
        if ($inner) { $guiNew = $inner.FullName }
      }
      if (-not (Test-Path -LiteralPath (Join-Path $guiNew 'Yuve Harness.exe'))) { throw 'the Yuve Harness interface archive is incomplete' }
      [IO.File]::WriteAllText((Join-Path $guiNew '.archive.sha256'), $guiWant)
      # Close a running GUI from this folder so its files can be replaced on update.
      $guiPrefix = $Gui.TrimEnd('\') + '\'
      Get-Process -ErrorAction SilentlyContinue | Where-Object { try { $_.Path -and $_.Path.StartsWith($guiPrefix, [StringComparison]::OrdinalIgnoreCase) } catch { $false } } | Stop-Process -Force -ErrorAction SilentlyContinue
      $guiOld = Join-Path $Work 'old-gui'
      if (Test-Path -LiteralPath $Gui) { Move-Item -LiteralPath $Gui -Destination $guiOld }
      try { Move-Item -LiteralPath $guiNew -Destination $Gui }
      catch {
        if ((Test-Path -LiteralPath $guiOld) -and -not (Test-Path -LiteralPath $Gui)) { Move-Item -LiteralPath $guiOld -Destination $Gui }
        throw
      }
    } else {
      Write-Step 'The Yuve Harness interface is already up to date'
    }
    # Tell the GUI where the launcher installed the runtime and its data.
    $shared = Join-Path $env:USERPROFILE '.yuve'
    New-Item -ItemType Directory -Force -Path $shared | Out-Null
    [IO.File]::WriteAllText((Join-Path $shared 'harness-install-home.txt'), $YuveHome, (New-Object Text.UTF8Encoding($false)))
  }

  $version = Invoke-Native $Py @((Join-Path $Root 'yuve.py'), '--version')
  Write-Host ($version | Select-Object -First 1)
  Write-Host ''
  Write-Host 'Yuve is installed.' -ForegroundColor Green
  if ($keyState -eq 'ready') { Write-Host '  Run "yuve" to start.' }
  else { Write-Host '  Save your API key with "yuve auth set-key <key>", then run "yuve" to start.' }
}
catch {
  Write-Host "yuve installer: error: $($_.Exception.Message)" -ForegroundColor Red
  Write-Host 'yuve installer: installation failed' -ForegroundColor Red
  $global:LASTEXITCODE = 1
  throw
}
finally {
  foreach ($k in $saved.Keys) {
    if ($saved[$k]) { Set-Item -LiteralPath "Env:$k" -Value $saved[$k] }
    else { Remove-Item -LiteralPath "Env:$k" -ErrorAction SilentlyContinue }
  }
  if ($Work -and (Test-Path -LiteralPath $Work)) { Remove-Item -LiteralPath $Work -Recurse -Force -ErrorAction SilentlyContinue }
}
}
