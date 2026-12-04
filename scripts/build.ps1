[CmdletBinding()]
param([switch]$SkipFrontend, [switch]$NoDeploy)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$releaseDirectory = Join-Path $root "build/release"
$source = Join-Path $releaseDirectory "FunShell.exe"
$destinationDirectory = Join-Path $root "dest"
$destination = Join-Path $destinationDirectory "FunShell.exe"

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
    $timer = [Diagnostics.Stopwatch]::StartNew()
    if (-not $SkipFrontend) { Invoke-NativeChecked "npm" @("run", "build") }
    elseif (-not (Test-Path -LiteralPath "dist/index.html" -PathType Leaf)) { throw "-SkipFrontend requires an existing frontend build" }
    New-Item -ItemType Directory -Path $releaseDirectory -Force | Out-Null
    $previousCgo, $previousGoOs, $previousGoArch = $env:CGO_ENABLED, $env:GOOS, $env:GOARCH
    try {
        $env:CGO_ENABLED, $env:GOOS, $env:GOARCH = "0", "windows", "amd64"
        Invoke-NativeChecked "go" @("run", "./tools/windowsres")
        Invoke-NativeChecked "go" @("build", "-trimpath", "-tags", "production", "-ldflags", "-s -w -H windowsgui", "-o", $source, ".")
    }
    finally { $env:CGO_ENABLED, $env:GOOS, $env:GOARCH = $previousCgo, $previousGoOs, $previousGoArch }
    if (-not (Test-Path -LiteralPath $source -PathType Leaf)) { throw "Go release executable was not produced: $source" }
    foreach ($document in @("LICENSE", "THIRD_PARTY_NOTICES.md")) { Copy-Item -LiteralPath $document -Destination $releaseDirectory -Force }
    Copy-Item -LiteralPath "docs/portable-release.md" -Destination (Join-Path $releaseDirectory "README.md") -Force
    if ($NoDeploy) {
        Write-Host ("Built Go/Wails {0} ({1:N0} bytes)" -f $source, (Get-Item -LiteralPath $source).Length)
        return
    }
    New-Item -ItemType Directory -Path $destinationDirectory -Force | Out-Null
    $copied = $true
    try { Copy-Item -LiteralPath $source -Destination $destination -Force }
    catch {
        $running = @(Get-CimInstance Win32_Process -Filter "Name='FunShell.exe'" | Where-Object { $_.ExecutablePath -and [IO.Path]::GetFullPath($_.ExecutablePath) -eq $destination })
        if ($running.Count -eq 0) { throw }
        $copied = $false
        Write-Warning "Compilation succeeded; a running FunShell locks $destination. Close it and copy $source later."
    }
    foreach ($document in @("LICENSE", "THIRD_PARTY_NOTICES.md", "README.md")) {
        Copy-Item -LiteralPath (Join-Path $releaseDirectory $document) -Destination $destinationDirectory -Force
    }
    $artifact = Get-Item -LiteralPath $source
    Write-Host ("Built Go/Wails {0} ({1:N0} bytes) in {2:N1}s" -f $artifact.FullName, $artifact.Length, $timer.Elapsed.TotalSeconds)
    if ($copied) { Write-Host "Portable release: $destination" }
}
finally { Pop-Location }
