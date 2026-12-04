# Archived Rust/Tauri host

The default application and build are now Go/Wails. Rust source, Tauri configuration, generated platform icons/schemas, and Rust-only tests have been retired from the active tree. Licensed GeoIP payloads and the Windows icon moved to `assets/geoip` and `assets/icon.ico` without changing their bytes.

The complete last migration-stage source is recoverable from Git commit `447d1e8` (`feat(go): migrate SSH tunnels and lifecycle cleanup`). The last pre-Go application is at commit `681a8ea`. To inspect old source, extract a Git archive to a separate directory rather than checking it out over current work.

Verified local cutover archive:

- `Z:\Project\MyProject\FunShell-backups\FunShell-before-go-cutover-20261204-222439\source-447d1e8.zip`
- The same directory contains `FunShell-tauri.exe` and `SHA256.json`.
- Tauri executable SHA-256: `43757373F247715556D01D1BEB8FFA695AD4D9E7CD7C471B448FB32625FCB727`.
- The original consistent portable-data backup remains at `Z:\Project\MyProject\FunShell-backups\FunShell-before-go-20261204-194929`.

These are local backup locations, not files required by the Go build or distribution. No live database was used for acceptance launches. The old ignored `src-tauri/target` compiler cache and executable may still exist on the development machine; the build does not read or update them. `dest-go` is also a historical migration output and is no longer published.

For rollback, close the application and restore an entire pre-upgrade portable directory, including its executable, database and settings. See [portable deployment](portable-release.md).
