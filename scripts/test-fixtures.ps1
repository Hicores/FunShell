[CmdletBinding()]
param([switch]$KeepRunning)

$ErrorActionPreference = "Stop"
& (Join-Path $PSScriptRoot "test-go-ssh.ps1") -KeepRunning:$KeepRunning
