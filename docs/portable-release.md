# FunShell Windows x64

FunShell 使用 Go/Wails 和 React，运行需要 Windows 10/11 x64 及 Microsoft Edge WebView2 Evergreen Runtime。发布包运行时不需要 Go、Node.js、Rust 或编译工具。

## 运行与数据

将 `FunShell.exe` 放入具有写权限的文件夹直接运行。保留随包提供的 `LICENSE` 和 `THIRD_PARTY_NOTICES.md`。

所有持久数据默认位于程序旁边：`config/funshell.db`、`config/settings.json`、`config/geoip`，以及 `downloads`、`logs` 和 `temp`。同一数据目录的重复启动会激活已有窗口。不要将便携程序放在只读目录或 `Program Files`。

也可用 `FunShell.exe --data-dir "D:\FunShell-data"` 显式指定独立数据目录。

## 从旧版升级

1. 关闭旧版 FunShell，完整备份原有程序目录，包括 `config`、数据库及可能存在的 `-wal`、`-shm` 文件。
2. 先在完整目录副本中更换 `FunShell.exe` 并检查连接列表、设置、密钥和保险库。Go 可读取现有 SQLite、设置及加密格式。
3. 验证副本后，在原目录更换主程序及许可证文档。保留原有数据目录。不要同时用两个程序打开同一数据库。

主密码保险库的数据可通过原主密码解锁。Windows DPAPI 自动解锁与当前 Windows 用户绑定；更换用户或机器后若自动解锁不可用，需要主密码，或保留原用户环境。未设置可用主密码的 DPAPI 凭据不能通过复制目录跨用户解密。

Go 当前不支持 SSH 压缩：压缩偏好会保留，连接使用未压缩 SSH 并显示提示。终端、SFTP、监控、代理/跳板、sudo 和三类 SSH 隧道均由 Go 后端执行。

## 回退与故障

回退时关闭 Go 程序，恢复升级前的完整目录备份。只更换旧版 EXE 不等于恢复数据库和设置。

日志位于 `logs/funshell-go.log`。遇到白屏或启动异常，保留日志；开发者可使用隔离目录运行原生 UI 验收。不要在问题报告中附上数据库、私钥或明文凭据。
