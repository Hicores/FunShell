[CmdletBinding()]
param([string]$CompatibilityBackup)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$previousDatabase = $env:FUNSHELL_COMPAT_DATABASE
$previousSettings = $env:FUNSHELL_COMPAT_SETTINGS
$previousPreference = $ErrorActionPreference
Push-Location $root
try {
    if ($CompatibilityBackup) {
        $env:FUNSHELL_COMPAT_DATABASE = Join-Path $CompatibilityBackup "dest/config/funshell.db"
        $env:FUNSHELL_COMPAT_SETTINGS = Join-Path $CompatibilityBackup "dest/config/settings.json"
        if (-not (Test-Path -LiteralPath $env:FUNSHELL_COMPAT_DATABASE -PathType Leaf)) { throw "The backup has no offline SQLite snapshot" }
    }
    $ErrorActionPreference = "Continue"
    if (-not (Test-Path -LiteralPath "dist/index.html")) {
        npm run build
        if ($LASTEXITCODE -ne 0) { throw "Frontend asset build failed" }
    }
    $unformatted = @(gofmt -l main_windows.go desktop_host_windows.go smoke_windows.go internal tools src-tauri/assets/geoip/assets.go)
    if ($LASTEXITCODE -ne 0 -or $unformatted.Count -gt 0) { throw "Go formatting check failed: $unformatted" }
    go test ./...
    if ($LASTEXITCODE -ne 0) { throw "Go tests failed" }
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw "Go vet failed" }
}
finally {
    $ErrorActionPreference = $previousPreference
    $env:FUNSHELL_COMPAT_DATABASE = $previousDatabase
    $env:FUNSHELL_COMPAT_SETTINGS = $previousSettings
    Pop-Location
}
