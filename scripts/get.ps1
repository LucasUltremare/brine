# Install (or update) Brine on Windows with one command, in PowerShell:
#
#   irm https://raw.githubusercontent.com/LucasUltremare/brine/main/scripts/get.ps1 | iex
#
# While the repository is private, download this file from GitHub and run it:
#
#   powershell -ExecutionPolicy Bypass -File get.ps1
#
# Brine runs on Linux, so on Windows it runs inside WSL2 (as Docker and Podman
# do too) and you use it in the Windows browser. This script:
#   1. installs WSL with Ubuntu when it is missing (asks for administrator
#      rights; Windows may need a restart, and Ubuntu asks you to create a user
#      the first time; then run this again);
#   2. inside Ubuntu, runs get.sh --install-deps: git, Go, Node 24, pnpm and
#      Docker Engine, then builds and installs Brine and its session image;
#   3. opens Ubuntu running `brine`, which opens Brine in your browser.
#
# BRINE_WSL_DISTRO picks another distribution (default: Ubuntu).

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
  $inner = @'
set -e
url=https://raw.githubusercontent.com/LucasUltremare/brine/main/scripts/get.sh
if ! curl -fsSL $url -o /tmp/brine-get.sh 2>/dev/null; then
  echo 'The Brine repository is private: signing in to GitHub first.'
  command -v gh >/dev/null || { sudo apt-get update -qq && sudo apt-get install -y -qq gh; }
  gh auth status >/dev/null 2>&1 || gh auth login --hostname github.com --git-protocol https --web
  gh api -H 'Accept: application/vnd.github.raw' repos/LucasUltremare/brine/contents/scripts/get.sh > /tmp/brine-get.sh
fi
sh /tmp/brine-get.sh --install-deps
'@ -replace "`r", ''

  Say "Installing Brine inside $distro (it asks for your Linux password for sudo)"
  $b64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($inner))
  # Written to a file first, so the script's prompts (sudo, GitHub sign-in)
  # read from the terminal, not from a pipe.
  & wsl.exe -d $distro -- bash -lc "echo $b64 | base64 -d > /tmp/brine-win.sh && bash /tmp/brine-win.sh"
  if ($LASTEXITCODE -ne 0) { throw "The install inside $distro failed (see above)." }

  # A fresh Docker install only applies its group to new sessions.
  & wsl.exe --terminate $distro | Out-Null

  Say 'Starting Brine'
  Start-Process -FilePath wsl.exe -ArgumentList @('-d', $distro, '--', 'bash', '-lc', 'brine; exec bash')
  Write-Host 'Brine opens in your browser. Keep that Ubuntu window open while you use it.'
  Write-Host 'Next time: open Ubuntu and run brine.'
}

Install-Brine
