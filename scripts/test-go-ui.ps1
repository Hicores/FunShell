[CmdletBinding()]
param([string]$Executable, [string]$CompatibilityBackup, [ValidateRange(1, 20)][int]$Repeat = 1)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
if (-not $Executable) { $Executable = Join-Path $root "build/release/FunShell.exe" }
if (-not (Test-Path -LiteralPath $Executable -PathType Leaf)) { throw "Build the executable first: $Executable" }
$Executable = (Resolve-Path -LiteralPath $Executable).Path
$sources = @()
if ($CompatibilityBackup) {
    foreach ($name in @("funshell.db", "settings.json")) {
        $source = Join-Path $CompatibilityBackup "dest/config/$name"
        if (-not (Test-Path -LiteralPath $source -PathType Leaf)) { throw "The backup has no offline $name snapshot" }
        $sources += @{ Path = $source; Name = $name; Hash = (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash }
    }
}
for ($iteration = 1; $iteration -le $Repeat; $iteration++) {
    # Every run has its own WebView cache, SQLite copy and instance ID.
    $testDirectory = Join-Path ([IO.Path]::GetTempPath()) ("opencode\funshell-go-ui-" + [guid]::NewGuid().ToString("N"))
    New-Item -ItemType Directory -Path (Join-Path $testDirectory "config") -Force | Out-Null
    foreach ($source in $sources) { Copy-Item -LiteralPath $source.Path -Destination (Join-Path $testDirectory "config/$($source.Name)") }
    $report = Join-Path $testDirectory "ready.json"
    $process = Start-Process -FilePath $Executable -ArgumentList @("--data-dir", ('"' + $testDirectory + '"'), "--smoke-ui", ('"' + $report + '"')) -PassThru
    if (-not $process.WaitForExit(55000)) {
        # Only the test process created above may be terminated.
        $process.Kill()
        throw "UI smoke test timed out; inspect $testDirectory\logs"
    }
    $process.Refresh()
    if ($process.ExitCode -ne 0 -or -not (Test-Path -LiteralPath $report)) { throw "UI smoke test failed; inspect $testDirectory\logs" }
    $result = Get-Content -LiteralPath $report -Raw | ConvertFrom-Json
    if (-not $result.ready -or $result.backend -ne "go" -or $result.runtime -ne "wails" -or -not $result.editorWindow -or -not $result.editorReadErrorAndClose) { throw "Invalid UI readiness report" }
    foreach ($source in $sources) {
        if ((Get-FileHash -LiteralPath $source.Path -Algorithm SHA256).Hash -ne $source.Hash) { throw "Offline source snapshot changed: $($source.Name)" }
    }
    Write-Host "UI smoke $iteration/$Repeat passed: native WebView -> Go/SQLite startup -> editor read-error -> scoped close"
    Write-Host "Report: $report"
}
