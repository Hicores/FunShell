[CmdletBinding()]
param()

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
& (Join-Path $PSScriptRoot "build.ps1") -NoDeploy
if (-not $?) { throw "Desktop build failed" }
# Development always uses isolated executable-adjacent-style data, never dest.
& (Join-Path $root "build/release/FunShell.exe") --data-dir (Join-Path $root ".dev-data")
