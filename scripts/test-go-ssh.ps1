[CmdletBinding()]
param([switch]$KeepRunning)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$compose = Join-Path $root "tests/fixtures/docker-compose.yml"
$project = "funshell-go-ssh-$PID"
$previousDockerTest = $env:FUNSHELL_DOCKER_SSH
$previousProject = $env:FUNSHELL_DOCKER_PROJECT

function Invoke-NativeChecked {
    param([string]$Program, [string[]]$Arguments)
    $preference = $ErrorActionPreference
    try {
        $ErrorActionPreference = "Continue"
        & $Program @Arguments
        $nativeExitCode = $LASTEXITCODE
    }
    finally { $ErrorActionPreference = $preference }
    if ($nativeExitCode -ne 0) { throw "$Program failed with exit code $nativeExitCode" }
}

Push-Location $root
try {
    Invoke-NativeChecked "docker" @("compose", "-p", $project, "-f", $compose, "up", "--build", "--detach", "--wait")
    $env:FUNSHELL_DOCKER_SSH = "1"
    $env:FUNSHELL_DOCKER_PROJECT = $project
    Invoke-NativeChecked "go" @("test", "./internal/sshclient", "./internal/backend", "-run", "^TestDocker", "-count=1", "-v", "-timeout", "180s")
}
finally {
    $env:FUNSHELL_DOCKER_SSH = $previousDockerTest
    $env:FUNSHELL_DOCKER_PROJECT = $previousProject
    if (-not $KeepRunning) {
        Invoke-NativeChecked "docker" @("compose", "-p", $project, "-f", $compose, "down")
    }
    else { Write-Host "Retained fixture project: $project" }
    Pop-Location
}
