# FunShell

FunShell 是使用 **Go、Wails v3、React 19 和 TypeScript** 构建的 Windows x64 便携式 SSH 服务器管理工具，界面参考 FinalShell。

主要功能包括连接与目录管理、密码/私钥认证、TOFU 主机指纹、ANSI 交互终端、命令历史与预设、SFTP 文件管理、Linux 资源监控、进程与网络分析、路由追踪、代理/跳板择优和本地/远端/SOCKS5 隧道。

## 界面预览

### 终端与文件管理

![FunShell 终端、服务器监控与文件管理界面](assets/screenshots/terminal-files.png)

### 快速连接

![FunShell 快速连接界面](assets/screenshots/quick-connect.png)

## 开发

构建需要 Go 1.26 或更新版本、Node.js 22.12+ 和 WebView2 Evergreen Runtime，无需 Rust、Wails CLI 或 C/C++ 编译器。

```powershell
npm ci
npm run dev
```

Vite 演示模式使用内置 IPC 模拟数据。运行完整桌面程序使用：

```powershell
npm run desktop
```

`npm run desktop` 构建 Go 桌面程序并使用隔离的 `.dev-data`，不打开 `dest` 的现有数据库。修改代码后重新运行即可验证；`npm run dev` 提供浏览器界面热更新。

## 验证

```powershell
npm test
powershell -ExecutionPolicy Bypass -File scripts/test-go.ps1
powershell -ExecutionPolicy Bypass -File scripts/test-go-ui.ps1 -Repeat 3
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

默认脚本构建 Go/Wails，生成 `build/release/FunShell.exe` 并发布到 `dest/FunShell.exe`，同时提供许可证和便携部署说明。也可执行 `npm run release`；旧的 `scripts/build-go.ps1` 是同一流程的兼容入口。

运行发布包只需要 Windows 10/11 x64 和 WebView2，不需要 Go 或 Node.js。首次运行会在程序旁创建 `config/funshell.db`、`config/settings.json`、`downloads`、`logs` 和 `temp`；重新构建不会清理这些数据。如果运行中的程序锁住 `dest/FunShell.exe`，编译结果仍保留在 `build/release`，关闭程序后再更换。

升级旧版前先完整备份并在目录副本验收，详见 [便携部署与回退](docs/portable-release.md)。Go 可读取现有数据库、设置和保险库格式；跨 Windows 用户迁移时 DPAPI 自动解锁受用户绑定限制。Go 目前不支持 SSH 压缩，保存的压缩偏好会保留并显示提示。

迁移验收、源码/数据备份见 [Go 迁移记录](docs/go-migration.md)，旧 Rust/Tauri 源码恢复位置见 [旧版归档](docs/legacy-tauri.md)。旧 `dest-go` 和 `src-tauri/target` 是历史迁移产物，不参与当前构建。

## 许可证

本项目采用 Apache License 2.0 开源协议，详见 [LICENSE](LICENSE)。
