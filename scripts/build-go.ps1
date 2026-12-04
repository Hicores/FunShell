[CmdletBinding()]
param([switch]$SkipFrontend)

$ErrorActionPreference = "Stop"
# Compatibility entry point. Go is now the default, including its output paths.
& (Join-Path $PSScriptRoot "build.ps1") -SkipFrontend:$SkipFrontend
