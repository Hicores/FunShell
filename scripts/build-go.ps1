[CmdletBinding()]
param([switch]$SkipFrontend)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$outputDirectory = Join-Path $root "dest-go"
$output = Join-Path $outputDirectory "FunShell.exe"

function Invoke-NativeChecked {
    param([string]$Program, [string[]]$Arguments)
    $previousPreference = $ErrorActionPreference
    try {
        $ErrorActionPreference = "Continue"
        & $Program @Arguments
        $nativeExitCode = $LASTEXITCODE
    }
    finally {
        $ErrorActionPreference = $previousPreference
    }
    if ($nativeExitCode -ne 0) {
        throw "$Program failed with exit code $nativeExitCode"
    }
}

Push-Location $root
try {
    $timer = [System.Diagnostics.Stopwatch]::StartNew()
    if (-not $SkipFrontend) {
        Invoke-NativeChecked -Program "npm" -Arguments @("run", "build")
    }
    elseif (-not (Test-Path -LiteralPath (Join-Path $root "dist/index.html"))) {
        throw "-SkipFrontend requires an existing frontend build"
    }
    Invoke-NativeChecked -Program "go" -Arguments @("run", "./tools/windowsres")
    New-Item -ItemType Directory -Path $outputDirectory -Force | Out-Null
    # Pure-Go SQLite and Wails' Windows host do not need a C/C++ toolchain.
    # Build caches remain in Go's normal external GOCACHE/GOMODCACHE directories.
    $previousCgo = $env:CGO_ENABLED
    $previousGoOs = $env:GOOS
    $previousGoArch = $env:GOARCH
    try {
        $env:CGO_ENABLED = "0"
        $env:GOOS = "windows"
        $env:GOARCH = "amd64"
        Invoke-NativeChecked -Program "go" -Arguments @("build", "-trimpath", "-tags", "production", "-ldflags", "-s -w -H windowsgui", "-o", $output, ".")
    }
    finally {
        $env:CGO_ENABLED = $previousCgo
        $env:GOOS = $previousGoOs
        $env:GOARCH = $previousGoArch
    }
    if (-not (Test-Path -LiteralPath $output -PathType Leaf)) {
        throw "Go release executable was not produced: $output"
    }
    $artifact = Get-Item -LiteralPath $output
    Write-Host ("Built {0} ({1:N0} bytes) in {2:N1}s" -f $artifact.FullName, $artifact.Length, $timer.Elapsed.TotalSeconds)
}
finally {
    Pop-Location
}
