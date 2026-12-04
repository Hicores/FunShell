# Go migration

## Goal

Replace the Rust/Tauri host and every backend feature with Go/Wails, retaining the React/TypeScript/xterm frontend, Windows x64 portable distribution, executable-adjacent data, and compatibility with existing SQLite databases and encrypted credentials.

## Backup

- Pre-migration commit: `681a8ea`.
- Backup: `Z:\Project\MyProject\FunShell-backups\FunShell-before-go-20261204-194929`.
- Source, Git history, ignored portable configuration, and the previous executable are included. Reproducible `node_modules` and `src-tauri/target` caches are excluded.
- `BACKUP-MANIFEST.json` contains SHA-256 hashes. The live database was captured using SQLite's online backup API and passed `PRAGMA integrity_check`.
- The pre-existing deletion of `tests/fixtures/keys/id_ed25519` is preserved and excluded from migration commits.

## Steps

- [x] Go/Wails desktop host, IPC adapter, portable paths/settings, SQLite compatibility, and Windows credential vault.
- [x] SSH terminal, host-key confirmation, password/key authentication, reconnect cancellation, proxies/jump hosts, sudo, and three-transport mode.
- [x] SFTP browsing/editing, directory operations, archives, pipelined transfers, cancellation, and history.
- [x] Server/process/socket monitoring, network rate history, traceroute, and bundled IPv4/IPv6 GeoIP.
- [ ] Local/remote/dynamic tunnels, lifecycle cleanup, and multi-distribution integration tests.
- [ ] Make Go the default release, verify existing portable data on a copy, document deployment, and retire the Rust build from the active source tree.

## Transition rules

- Keep the Rust release usable until Go has feature parity. The explicit Go build writes `dest-go/FunShell.exe`; it does not replace the running Rust executable or automatically open the user's live database.
- Preserve the existing IPC command names and camelCase DTOs, with a host adapter selecting Wails, Tauri, or browser preview. A Go command that has not been ported must reject explicitly; it must never fall through to browser demo data.
- Store all secrets exclusively in the backend. Preserve DPAPI blobs, AES-256-GCM ciphertext format, Argon2id parameters, legacy master-key upgrade, and host-key trust checks.
- Use pure-Go SQLite to keep the Windows Go build independent of C/C++ toolchains. Go caches remain outside the repository.
- Each milestone must produce a reviewable commit and a tested Windows executable. The existing Rust release workflow remains applicable while it is the default.

## Build

Run `powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build-go.ps1` for Go and `scripts/build.ps1` for the existing Rust release. Both build the shared frontend. When the Rust release has just built the same frontend, `build-go.ps1 -SkipFrontend` can reuse it. Go builds explicitly target Windows amd64 with CGO disabled, and generate the existing icon and a PerMonitorV2/Common Controls manifest without an external resource compiler.

Run `scripts/test-go.ps1` for Go formatting, tests, and vet, and `scripts/test-go-ui.ps1` for native WebView startup against fresh temporary data. Add `-CompatibilityBackup <backup-directory>` to `test-go.ps1` to test an offline Rust database/settings snapshot; the test operates on temporary copies and never logs credential plaintext.

Run `scripts/test-go-ssh.ps1` for isolated Debian, Alpine, and Rocky OpenSSH fixtures. Docker Compose builds/starts a uniquely named fixture project, runs opt-in SSH and backend file/transfer tests, and removes those containers/network afterward. The fixture ports are 2222/2223/2224; they must be available. Tests generate a temporary encrypted private key and authorize only its public key inside the disposable Debian container. The deleted repository fixture private key is not required. `-KeepRunning` retains the test project for investigation.

## Milestone verification

Milestone 1 completed on 2026-12-04:

- Go/Wails loads the existing React UI and executes the startup queries through the real Go IPC binding. Browser preview and the Tauri release retain their own adapters; unknown Go commands reject explicitly.
- Portable paths/settings, field-specific atomic settings saves, schema-v4 SQLite migrations, connection/folder/proxy/route configuration, command history/presets, saved tunnel profiles, and transfer history are implemented. Runtime tunnels and transfers are still pending.
- Ed25519/RSA key generation/import and the native private-key picker are implemented. Private keys and passwords remain encrypted in backend storage; frontend DTOs contain only metadata and secret IDs.
- DPAPI, random master vault keys, Argon2id/AES-256-GCM, automatic unlock, manual lock/unlock, rebinding, legacy direct-derived-key upgrade, and atomic mode changes are implemented. The fixed synthetic crypto vector is checked by both Rust and Go.
- A temporary copy of the pre-migration database loaded all 27 connections and 5 folders; Go successfully decrypted all 18 existing encrypted credentials. No changes were applied to the source snapshot or the running application's database.
- All 173 frontend tests passed; Go tests and vet passed, including the opt-in Rust-data compatibility test. `cargo fmt`, `cargo clippy --all-targets -- -D warnings`, and `cargo test --test vault_compatibility` passed.
- Both Windows release builds passed. The Rust executable remains at `src-tauri/target/release/funshell.exe` / `dest/FunShell.exe`. The Go executable is `dest-go/FunShell.exe` (16,038,400 bytes at this milestone).
- `test-go-ui.ps1` passed against the actual Go release: native WebView -> React startup -> Go/SQLite -> frontend readiness event -> clean exit.
- Observed Go build time: 6.9 seconds for the first production build with frontend assets already built and Go dependencies/test cache available; 2.8 seconds for a subsequent complete script invocation including TypeScript/Vite. This is a partial backend with warm caches, not a full-feature or cold-cache comparison against Rust.
- `npm audit` reports 9 existing findings in the unchanged frontend development-tool dependency chain. Adding the pinned Wails runtime changed no existing package versions.

Milestone 2 completed on 2026-12-04:

- Real SSH terminal sessions support password, bounded keyboard-interactive password fallback, encrypted private keys, host-key confirmation/change detection, startup commands, PTY resize, terminal input/output, command execution, keepalive, and latency measurements. Existing trusted key types take precedence during host-key negotiation to avoid false fingerprint changes when moving from Rust.
- Direct, HTTP CONNECT, authenticated SOCKS5, and jump-host routes work. Automatic selection uses three complete-banner probes and the median duration. Jump connections may themselves use direct/proxy routes; nested jump routes reject explicitly. Both jump and destination host keys are confirmed individually during connection/reconnection.
- Single mode shares one authenticated transport; multi mode creates three distinct transports for terminal/commands, monitoring, and files. Sudo preparation probes passwordless access, sends password bytes over stdin when required, and discovers the elevated SFTP server path. Interactive terminals retain the login identity. SFTP implementation follows in the next milestone.
- Pending session reservation and cancellation cover closing before/during connection and reconnection. Reconnection preallocates a new session ID while keeping the tab's stable ID and xterm instance. Initial terminal output is buffered until the frontend output subscription is ready. Input and command-bar writes are ordered per session.
- Network operations no longer hold the configuration lock. Shutdown cancels SSH resources, waits for active operations, and then closes the vault/database. Closing the last tool tab also releases its session. Command-history recency remains ordered when Windows returns identical clock ticks.
- The Go backend publishes capabilities; unsupported file/monitor/tunnel interfaces are disabled and monitor polling does not start. Command history/presets and SSH latency remain available. Go's SSH library has no compression support: saved preferences are preserved, connections use uncompressed SSH, and the UI explicitly reports that limitation.
- Go tests/vet, formatting, and offline backup compatibility checks passed. SSH/backend tests passed with the Go race detector. In-process tests cover host-key rejection/change, password/key/keyboard authentication, output replay, resizing, command exit codes, missing exit status, cancellation/shutdown, route fallback, proxy authentication, jump forwarding, sudo, and transport assignment.
- Real Docker OpenSSH tests passed on Debian, Alpine, and Rocky for terminal IO, PTY resizing, all three command roles, exit status, and latency. Debian additionally passed encrypted private-key authentication, password/NOPASSWD sudo, wrong-password rejection, and rejection of a user without sudo permission. Fixtures were removed after testing.
- All 180 frontend tests passed, covering output-subscription readiness, ordered input, pending reconnect cancellation, tool-tab cleanup, both host-key confirmations, capability gating, and existing Tauri behavior. TypeScript/Vite and both Windows release builds passed. The Go release also passed the actual native WebView startup/SQLite/IPC readiness smoke test with fresh temporary data.
- Artifacts: `dest-go/FunShell.exe` (16,487,424 bytes), `src-tauri/target/release/funshell.exe` and `dest/FunShell.exe` (20,596,736 bytes). Go linking reused the shared frontend assets and warm Go caches; the Go build script took 0.9 seconds on this run.

Milestone 3 completed on 2026-12-04:

- SFTP listing, file/directory creation, rename, deletion, symlink targets, numeric permissions, owner/group names and identity selection, bounded UTF-8 text reading/writing, chmod/chown, and tar.gz creation/extraction are implemented behind the existing IPC names. Local passwd/group files are read over SFTP; missing owner IDs fall back to remote getent, then numeric IDs. Text reads reject nonregular, binary, invalid UTF-8, and over-5-MiB input. Text writes retain the existing overwrite behavior.
- File operations open independent SFTP channels on the authenticated file transport. Normal sessions request the SFTP subsystem; sudo sessions start the discovered SFTP executable and send the password over stdin. Canceling version negotiation or a subsystem request returns promptly without disconnecting a single-mode terminal. Outstanding channel opens are bounded and are joined when the session closes.
- Uploads and downloads use 32 workers with 32-KiB offset requests and lazy range allocation. Progress reflects acknowledged blocks and is throttled to 100 ms. Downloads stage output in a temporary file beside the selected destination, then replace the destination only after a complete, flushed transfer; cancellation removes the partial file. Uploads retain the existing overwrite/partial-remote-file behavior.
- Folder uploads preserve nested and empty directories, reject local symlinks/special files and remote directory/symlink collisions, and require confirmation above 64 files. A folder is one cancelable transfer task with aggregate byte progress. Transfer start/final states persist in the compatible SQLite history; cancellation follows the RPC and SSH session lifecycle.
- The Go file panel is enabled. Windows file pickers and native drag/drop deliver filesystem paths; browser preview and Tauri keep their adapters. Independent Wails editor windows reuse a session/path window, use the calling window for theme/close operations, and confirm unsaved changes on native close. Custom close events match their target session/path because Wails broadcasts them to other windows too.
- Frontend tests cover Wails file/save dialog routing and cancellation, native drop target routing, editor open failures, and unsaved/native-close behavior with unrelated-editor events ignored. Real Docker tests cover all three distributions plus elevated Debian SFTP, quoted/Unicode names, metadata, permissions, identity fallback, text validation, symlinks, relative archive extraction, binary upload/download round trips, directory uploads, and cancellation with the shared terminal still usable.
- Go formatting, tests/vet, race checks, offline backup compatibility, and 184 frontend tests passed. Native WebView smoke verification now also opens a secondary editor, observes its backend read-error UI for a synthetic missing session, clicks its close action, and verifies the scoped Go close binding. Actual file picker interaction and an OS drag gesture are not automated by this smoke test.
- Debian additionally passed cancellation after download progress: the original local destination remained intact and the incomplete temporary file was removed. Both Windows release builds passed. Artifacts are `dest-go/FunShell.exe` (16,811,520 bytes), `src-tauri/target/release/funshell.exe`, and `dest/FunShell.exe` (20,596,736 bytes). The Go release passed the expanded native UI smoke test using fresh portable data.

Milestone 4 completed on 2026-12-04:

- Go now implements server snapshots/system information, process lists/details/environment and TERM/KILL actions, listener summaries, selected-port connection details, remote route tracing, Windows local tracert, and offline GeoIP behind the existing IPC names. The monitor capability is enabled, so the existing per-session sidebar sampling/history and process/network workspaces operate on real Go responses.
- Collection retains locale-independent `/proc` data and the second one-second top iteration for process CPU. Sidebar candidates remain the union of the highest CPU/resident-memory rows. Network-interface rates use the measured remote uptime interval, default-route selection respects usable IPv4/IPv6 routes, and df fallback units are converted to bytes.
- Socket collection remains aggregated remotely: two one-second TCP snapshots are diffed by connection tuple before endpoint aggregation; UDP has connection/IP counts and unknown byte rates. Details use validated remote source-port/family filters. Parsing retains wildcard query families, maps addresses to interfaces, normalizes IPv4-mapped IPv6 addresses for display, and associates per-connection counters with their tuples.
- Commands use bounded, session-owned workers. Canceling a sample or command closes its channel and returns promptly while preserving a shared terminal transport; late responses are reclaimed on session shutdown. Backend shutdown now also cancels local traceroute and other request contexts before waiting for operations. Latency measures a real unprivileged command/output round trip on the monitor transport.
- The Go executable embeds the existing compressed IPv4/IPv6 XDB data and country names through a shared Go asset package in `src-tauri/assets/geoip`; those source payloads were not duplicated or changed. Public lookups lazily install versioned files under portable `config/geoip`, retain only the two vector indexes (1 MiB total), validate file offsets, and read records on demand. No IP is sent to a network service. Private/documentation addresses, the settings switch, Chinese country/region/city names, and numeric/mapped IPv4/IPv6 handling retain the existing DTO contract.
- Go formatting/tests/vet and offline backup compatibility passed; the full internal suite passed with the race detector. All 184 frontend tests passed. Real Debian/Alpine/Rocky plus sudo tests passed for snapshots, system/process metadata, process environments/termination, listeners, three authenticated transports in filtered details, loopback route tracing, and sample cancellation with later monitor/terminal commands still usable. Existing SSH/SFTP/transfer integration tests also passed.
- Local Windows loopback tracert and cancellation passed. Offline tests queried both embedded database versions, checked settings/local-address behavior, concurrent lookups, corrupt pointer rejection, and restoration of a truncated installed file. Native Go UI/editor smoke verification and both Windows release builds passed.
- Artifacts: `dest-go/FunShell.exe` (28,449,792 bytes, including the offline databases), `src-tauri/target/release/funshell.exe`, and `dest/FunShell.exe` (20,596,736 bytes). The final Go build reused frontend assets and warm caches and took 1.1 seconds; this is still a partial migration, not a cold-cache/full-feature size or performance comparison.

Next milestone: local/remote/dynamic tunnel execution and lifecycle cleanup. After tunnel validation, switch the default release to Go, verify copied portable data and deployment, and retire active Rust sources while retaining shared asset licensing/data. Keep using the Rust executable for the complete application until these steps pass their acceptance tests.
