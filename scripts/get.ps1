# Install (or update) Brine on Windows with one command, in PowerShell:
#
#   irm https://raw.githubusercontent.com/saltbe-dev/brine/main/scripts/get.ps1 | iex
#
# Brine runs on Linux, so on Windows it runs inside WSL2 (as Podman and Docker
# do too) and you use it in the Windows browser. This script:
#   1. installs WSL with Ubuntu when it is missing (asks for administrator
#      rights; Windows may need a restart, and Ubuntu asks you to create a user
#      the first time; then run this again);
#   2. inside Ubuntu, installs what is missing with apt (git, curl and
#      rootless Podman; asks for your Linux password), then runs
#      get-release.sh: the published `brine`, checked against the release's
#      SHA256SUMS, and its session image. Nothing is compiled;
#   3. opens Ubuntu running `brine`, which opens Brine in your browser.
#
# BRINE_WSL_DISTRO picks another distribution (default: Ubuntu).
# BRINE_FROM_SOURCE=1 builds from source instead (get.sh --install-deps).

$ErrorActionPreference = 'Stop'

function Say([string]$Message) { Write-Host "`n==> $Message" -ForegroundColor Cyan }

function Get-Distros {
  # wsl.exe prints UTF-16; PowerShell shows it with NULs between letters.
  $out = & wsl.exe --list --quiet 2>$null
  if ($LASTEXITCODE -ne 0 -or -not $out) { return @() }
  return @($out | ForEach-Object { ($_ -replace "`0", '').Trim() } | Where-Object { $_ -ne '' })
}

function Install-Brine {
  $distro = if ($env:BRINE_WSL_DISTRO) { $env:BRINE_WSL_DISTRO } else { 'Ubuntu' }

  if (-not (Get-Command wsl.exe -ErrorAction SilentlyContinue)) {
    throw 'WSL is not available. Brine needs Windows 10 version 2004 or newer, or Windows 11.'
  }

  if ((Get-Distros) -notcontains $distro) {
    Say "Installing WSL with $distro (Windows asks for administrator rights)"
    $p = Start-Process -FilePath wsl.exe -ArgumentList @('--install', '-d', $distro) -Verb RunAs -Wait -PassThru
    if ($p.ExitCode -ne 0) { throw "wsl --install failed ($($p.ExitCode))." }
    Write-Host ''
    Write-Host "WSL and $distro are installed. If Windows asks, restart it."
    Write-Host "Then open $distro from the Start menu once, create your user, and run this command again."
    return
  }

  # The part that runs inside Linux. It travels base64-encoded, so no quote
  # or line break has to survive Windows' argument passing.
  if ($env:BRINE_FROM_SOURCE -eq '1') {
    $inner = @'
set -e
curl -fsSL https://raw.githubusercontent.com/saltbe-dev/brine/main/scripts/get.sh -o /tmp/brine-get.sh
sh /tmp/brine-get.sh --install-deps
'@
  } else {
    $inner = @'
set -e
# A Windows program on PATH (/mnt/c/...) does not count: it cannot run here.
have() {
  p=$(command -v "$1" 2>/dev/null) || return 1
  case "$p" in /mnt/[a-z]/*) return 1 ;; esac
}
# Podman that only forwards to Podman Desktop's machine on Windows cannot see
# this distribution's folders, so Brine's sign-ins and sessions would fail.
remote() { [ "$(podman info --format '{{.Host.ServiceIsRemote}}' 2>/dev/null)" = true ]; }
apt_install() {
  echo "==> Installing with apt (sudo asks for your Linux password):$*"
  # Waits for another apt (Ubuntu's automatic updates) instead of failing.
  sudo apt-get -o DPkg::Lock::Timeout=600 update -qq
  sudo apt-get -o DPkg::Lock::Timeout=600 install -y -qq "$@" >/dev/null
}
need=""
have git || need="$need git"
have curl || need="$need curl ca-certificates"
fix_remote=0
if have podman && remote; then
  echo "Podman here forwards to Podman Desktop's machine on Windows, which cannot see"
  echo "this distribution's folders. Brine needs Podman inside $(. /etc/os-release; echo "$NAME")."
  printf 'Install it and remove the connection to Windows? Podman Desktop keeps its own containers. [Y/n] '
  { read -r a < /dev/tty; } 2>/dev/null || a=n
  case "$a" in [nN]*) echo "Then Brine cannot run here; brine doctor explains." >&2; exit 1 ;; esac
  fix_remote=1
  need="$need podman uidmap slirp4netns"
elif ! have podman && ! have docker; then
  need="$need podman uidmap slirp4netns"
fi
[ -z "$need" ] || apt_install $need
if [ "$fix_remote" = 1 ]; then
  podman system connection rm --all
  if remote; then echo "Podman still forwards to Windows; see brine doctor." >&2; exit 1; fi
fi
curl -fsSL https://raw.githubusercontent.com/saltbe-dev/brine/main/scripts/get-release.sh -o /tmp/brine-get-release.sh
sh /tmp/brine-get-release.sh
'@
  }
  $inner = $inner -replace "`r", ''

  Say "Installing Brine inside $distro"
  $b64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($inner))
  # Written to a file first, so the script's prompts (sudo, questions) read
  # from the terminal, not from a pipe.
  & wsl.exe -d $distro -- bash -lc "echo $b64 | base64 -d > /tmp/brine-win.sh && bash /tmp/brine-win.sh"
  if ($LASTEXITCODE -ne 0) { throw "The install inside $distro failed (see above)." }

  Say 'Starting Brine'
  Start-Process -FilePath wsl.exe -ArgumentList @('-d', $distro, '--', 'bash', '-lc', 'brine; exec bash')
  Write-Host 'Brine opens in your browser. Keep that Ubuntu window open while you use it.'
  Write-Host 'Next time: open Ubuntu and run brine.'
}

Install-Brine
