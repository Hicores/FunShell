[CmdletBinding()]
param([string]$Executable)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
if (-not $Executable) { $Executable = Join-Path $root "dest-go/FunShell.exe" }
if (-not (Test-Path -LiteralPath $Executable -PathType Leaf)) { throw "Build the Go executable first: $Executable" }

# Fresh test data is essential: never connect this launch to the user's live DB.
$testDirectory = Join-Path ([IO.Path]::GetTempPath()) ("opencode\funshell-go-ui-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $testDirectory -Force | Out-Null
$report = Join-Path $testDirectory "ready.json"
$process = Start-Process -FilePath $Executable -ArgumentList @("--data-dir", ('"' + $testDirectory + '"'), "--smoke-ui", ('"' + $report + '"')) -PassThru
if (-not $process.WaitForExit(55000)) {
    # This is exclusively the test process launched above, never the user's app.
    $process.Kill()
    throw "Go UI smoke test timed out; inspect $testDirectory\logs"
}
$process.Refresh()
if ($process.ExitCode -ne 0 -or -not (Test-Path -LiteralPath $report)) { throw "Go UI smoke test failed; inspect $testDirectory\logs" }
$result = Get-Content -LiteralPath $report -Raw | ConvertFrom-Json
if (-not $result.ready -or $result.backend -ne "go" -or $result.runtime -ne "wails" -or -not $result.editorWindow -or -not $result.editorReadErrorAndClose) { throw "Invalid Go UI readiness report" }
Write-Host "Go UI smoke test passed: native WebView -> Go/SQLite startup -> secondary editor WebView -> read-error UI -> scoped close IPC"
Write-Host "Report: $report"
