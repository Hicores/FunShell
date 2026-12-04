# FunShell

FunShell 是使用 Rust、Tauri 2、React 19 和 TypeScript 构建的便携式 SSH 服务器管理工具,界面参考的 FinalShell。

项目正在逐步重写为 **Go + Wails v3**，复用现有 React 界面。当前完整功能仍使用 Rust 版；Go 版先迁移桌面通信、便携存储、连接配置、密钥、历史记录和保险库，SSH 与后续功能按阶段推进。进度、备份和兼容性验证见 [Go 迁移记录](docs/go-migration.md)。

主要功能包括连接与目录管理、密码/私钥认证、TOFU 主机指纹、ANSI 交互终端、命令历史与预设、SFTP 文件管理、Linux 资源监控、进程与网络分析、路由追踪、代理/跳板择优和本地/远端/SOCKS5 隧道。

## 界面预览

### 终端与文件管理

![FunShell 终端、服务器监控与文件管理界面](assets/screenshots/terminal-files.png)

### 快速连接

![FunShell 快速连接界面](assets/screenshots/quick-connect.png)

## 开发

```powershell
npm install
npm run dev
```

Vite 演示模式使用内置 IPC 模拟数据。运行完整桌面程序使用：

```powershell
npm run tauri dev
```

## 验证

```powershell
npm test
npm run build
cargo fmt --manifest-path src-tauri/Cargo.toml --all -- --check
cargo clippy --manifest-path src-tauri/Cargo.toml --all-targets -- -D warnings
cargo test --manifest-path src-tauri/Cargo.toml
npm audit
```

Docker 可用时执行三发行版 SSH 集成测试：

```powershell
powershell -ExecutionPolicy Bypass -File scripts/test-fixtures.ps1
```

## 发布

```powershell
powershell -ExecutionPolicy Bypass -File scripts/build.ps1
```

发布结果为 `dest/FunShell.exe`。首次运行会在可执行文件旁创建 `config/funshell.db`、`config/settings.json`、`downloads`、`logs` 和 `temp`；重新发布只覆盖主程序，不会清理这些数据。

### Go 迁移版（Windows x64）

需要 Go 1.26 或更新版本、Node.js 和 WebView2。无需安装 Wails CLI 或 C/C++ 编译器：

```powershell
npm ci
powershell -ExecutionPolicy Bypass -File scripts/build-go.ps1
powershell -ExecutionPolicy Bypass -File scripts/test-go.ps1
powershell -ExecutionPolicy Bypass -File scripts/test-go-ui.ps1
```

生成 `dest-go/FunShell.exe`，数据默认保存在该程序旁边，与现有 `dest` 目录分开。Go 版当前可管理配置和保险库，尚不能建立 SSH 会话。已移植的命令调用真实 Go 后端，未移植的命令明确报错；浏览器中的 Vite 演示模式继续使用模拟数据。

## 许可证

本项目采用 Apache License 2.0 开源协议，详见 [LICENSE](LICENSE)。
