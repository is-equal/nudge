# Installs the nudge binaries on Windows: the nudge CLI that the kit's skills run, and the MCP
# servers git-mcp and filesystem-mcp.
#
#   irm https://raw.githubusercontent.com/is-equal/nudge/main/install.ps1 | iex
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/is-equal/nudge/main/install.ps1))) -Version 0.1.0 nudge git-mcp
#
# It downloads the archive for this system from a GitHub release, checks it against the
# release's SHA256SUMS, and puts its binaries in %LOCALAPPDATA%\Programs\nudge\bin, or the folder of -Dir.
# It changes no PATH: when the folder is not on PATH, it says how to add it. To read it first:
# irm <the URL above> -OutFile install.ps1, read it, then .\install.ps1.
#
# Options: -Version VERSION (default: the latest release), -Dir DIR, and the binaries to install:
# nudge, git-mcp, filesystem-mcp (default: all three). To update, run it again. With irm | iex,
# NUDGE_VERSION, NUDGE_DIR and NUDGE_SERVERS (comma-separated) set the same options.
# NUDGE_RELEASES replaces the release address, for tests: an https:// URL, or a file:// folder
# laid out as <folder>/download/v<version>/<asset>.
param(
  [string]$Version = $env:NUDGE_VERSION,
  [string]$Dir = $env:NUDGE_DIR,
  [Parameter(ValueFromRemainingArguments = $true)][string[]]$Servers
)
$ErrorActionPreference = 'Stop'
# The progress bar of Windows PowerShell 5.1 slows Invoke-WebRequest down many times over.
$ProgressPreference = 'SilentlyContinue'
Set-StrictMode -Version 2

# A throw, not exit: under irm | iex, exit would close the person's PowerShell window.
function Fail([string]$Message) {
  throw "nudge install: $Message"
}

$known = @('nudge', 'git-mcp', 'filesystem-mcp')
if (-not $Servers -and $env:NUDGE_SERVERS) { $Servers = $env:NUDGE_SERVERS -split ',' | ForEach-Object { $_.Trim() } }
if (-not $Servers) { $Servers = $known }
foreach ($s in $Servers) {
  if ($known -notcontains $s) { Fail "unknown argument: $s (binaries: nudge, git-mcp, filesystem-mcp)" }
}
if (-not $Dir) {
  if (-not $env:LOCALAPPDATA) { Fail 'LOCALAPPDATA is not set; pass -Dir' }
  $Dir = Join-Path $env:LOCALAPPDATA 'Programs\nudge\bin'
}

# Windows PowerShell 5.1 can default to TLS 1.0, which GitHub refuses.
if ($PSVersionTable.PSVersion.Major -lt 6) {
  [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
}

$arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } elseif ($env:PROCESSOR_ARCHITECTURE) { $env:PROCESSOR_ARCHITECTURE } else { "$([Runtime.InteropServices.RuntimeInformation]::OSArchitecture)" }
switch ($arch) {
  'X64' { $arch = 'amd64' }
  'AMD64' { $arch = 'amd64' }
  'ARM64' { $arch = 'arm64' }
  default { Fail "no binary for the CPU $arch" }
}

$releases = if ($env:NUDGE_RELEASES) { $env:NUDGE_RELEASES } else { 'https://github.com/is-equal/nudge/releases' }
# A test release is a file:// folder, as for install.sh.
$local = $releases -match '^file://'
if ($local) { $releases = ([Uri]$releases).LocalPath }
elseif ($releases -notmatch '^https://') { Fail "NUDGE_RELEASES must be an https:// or a file:// URL: $releases" }
if ($local -and -not (Test-Path -LiteralPath $releases -PathType Container)) {
  Fail "no release folder at $releases"
}

function Fetch([string]$Path, [string]$OutFile) {
  try {
    if ($local) {
      Copy-Item -LiteralPath (Join-Path $releases $Path) -Destination $OutFile
    } else {
      Invoke-WebRequest -UseBasicParsing -Uri "$releases/$Path" -OutFile $OutFile
    }
  } catch {
    Fail "could not download $releases/$Path"
  }
}

if ($Version) { $Version = $Version -replace '^v', '' }
if (-not $Version) {
  if ($local) { Fail 'pass -Version with a local release folder' }
  try {
    $latest = Invoke-RestMethod -UseBasicParsing -Uri 'https://api.github.com/repos/is-equal/nudge/releases/latest'
  } catch {
    Fail 'could not find the latest release; pass -Version'
  }
  $Version = $latest.tag_name -replace '^v', ''
}
if ($Version -notmatch '^[0-9]+(\.[0-9]+)*$') { Fail "not a version: $Version" }

$work = Join-Path ([IO.Path]::GetTempPath()) ("nudge-install-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $work | Out-Null
try {
  Fetch "download/v$Version/SHA256SUMS" (Join-Path $work 'SHA256SUMS')
  $sums = @{}
  foreach ($line in Get-Content -LiteralPath (Join-Path $work 'SHA256SUMS')) {
    $parts = $line -split '\s+', 2
    if ($parts.Count -eq 2) { $sums[$parts[1].Trim()] = $parts[0].ToLowerInvariant() }
  }

  $asset = "nudge_${Version}_windows_${arch}.zip"
  if (-not $sums.ContainsKey($asset)) { Fail "release v$Version has no $asset; install 0.4.0 or older with the install.ps1 of its own tag" }
  $file = Join-Path $work $asset
  Fetch "download/v$Version/$asset" $file
  $got = (Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash.ToLowerInvariant()
  $want = $sums[$asset]
  if ($got -ne $want) { Fail "$asset does not match the release SHA256SUMS (want $want, got $got); nothing was installed" }

  # Every binary is unpacked before any is installed, so a failure installs nothing.
  $bin = Join-Path $work 'bin'
  try {
    Expand-Archive -LiteralPath $file -DestinationPath $bin
  } catch {
    Fail "could not unpack $asset; nothing was installed"
  }
  foreach ($s in $Servers) {
    if (-not (Test-Path -LiteralPath (Join-Path $bin "$s.exe") -PathType Leaf)) { Fail "$asset has no $s.exe; nothing was installed" }
  }

  New-Item -ItemType Directory -Force -Path $Dir | Out-Null
  foreach ($s in $Servers) {
    $target = Join-Path $Dir "$s.exe"
    $partial = Join-Path $Dir ".$s.partial"
    Copy-Item -LiteralPath (Join-Path $bin "$s.exe") -Destination $partial -Force
    # Windows cannot replace a running binary, but it can rename one: the old one moves aside and
    # is removed when it is no longer running.
    if (Test-Path -LiteralPath $target) {
      $old = Join-Path $Dir ".$s.old"
      Remove-Item -LiteralPath $old -Force -ErrorAction SilentlyContinue
      try {
        Move-Item -LiteralPath $target -Destination $old -Force
      } catch {
        Remove-Item -LiteralPath $partial -Force -ErrorAction SilentlyContinue
        Fail "could not replace $target; close the agent tools that run it and try again"
      }
    }
    Move-Item -LiteralPath $partial -Destination $target -Force
    Write-Output "installed $s $Version in $Dir"
  }
} finally {
  Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}

$sep = [IO.Path]::PathSeparator
$onPath = ($env:PATH -split [regex]::Escape($sep)) | Where-Object { $_.TrimEnd('\', '/') -eq $Dir.TrimEnd('\', '/') }
if (-not $onPath) {
  Write-Output "add $Dir to PATH, for example: [Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path', 'User') + ';$Dir', 'User'), then open a new terminal"
}
