# New API Desktop（MyGo）

桌面壳层位于 `desktop/mygo-app`，是独立于网关根 module 的 Go module。它只负责本地 sidecar 生命周期、窗口、托盘与服务管理；网关业务代码仍在仓库根目录。

## 前置条件

- Go 1.27.5
- Node 24（用于构建脚本）
- bun（版本见根目录 `.bun-version`，构建内嵌前端）
- MyGo CLI（版本由仓库根 `.mygo-version` 固定）
- macOS 13+；Linux 需要 GTK 4.14+ 与 WebKitGTK 6.0（Ubuntu 24.04+）
- Windows 10/11；构建 NSIS 安装器时 runner 需要 NSIS

安装 CLI：

```bash
go install github.com/egoist/mygo/cmd/mygo@$(cat ../../.mygo-version)
```

## 开发与构建

```bash
cd desktop/mygo-app

# 校验版本与脚本
node scripts/sync-version.mjs
node scripts/check-version-sync.mjs
node --test scripts/version-sync.test.mjs scripts/target.test.mjs scripts/metadata.test.mjs scripts/prepare-sidecar.test.mjs

# 壳层检查
go vet ./...
go test ./...

# 准备 sidecar 后构建桌面包
node scripts/prepare-sidecar.mjs --target linux/amd64
mygo build -platform linux/amd64
```

`--target` 与 `-platform` 支持 `darwin/amd64`、`darwin/arm64`、`windows/amd64`、`windows/arm64`、`linux/amd64`、`linux/arm64`。构建产物在 `dist/<os>-<arch>/`，包括安装包、归档、`install.sh`（Linux）及更新描述文件。

`prepare-sidecar` 会把网关二进制写到 `resources/<os>-<arch>/new-api(.exe)`。MyGo 打包后资源平铺，壳层从资源目录根读取 `new-api(.exe)`。这些生成目录不入库。

## 数据目录

壳层沿用旧桌面版的数据布局，便于覆盖安装：

- macOS：`~/Library/Application Support/io.github.misonl.newapi.desktop/`
- Windows：`%APPDATA%\io.github.misonl.newapi.desktop\`
- Linux：`$XDG_DATA_HOME/io.github.misonl.newapi.desktop/` 或 `~/.local/share/io.github.misonl.newapi.desktop/`

日志目录：

- macOS：`~/Library/Logs/io.github.misonl.newapi.desktop/`
- Windows：`%LOCALAPPDATA%\io.github.misonl.newapi.desktop\logs\`
- Linux：数据目录下 `logs/`

运行时配置与密钥为 `desktop-runtime.json`、`desktop-secrets.json`；SQLite 位于 `data/new-api.db`。密钥文件与配置文件使用 0600，目录使用 0700（Windows 不保留 POSIX 模式）。

## 端口与启动

默认本地端口为 3000，可用 `NEW_API_DESKTOP_PORT` 覆盖，也可在服务管理窗口修改后重试。端口占用时打开 `newapi-service://localhost/index.html` 服务管理页，列出监听进程，允许改端口并重试。

sidecar 环境隔离：`NEW_API_SKIP_DOTENV=true`、`SQL_DSN=local`、`HOST=127.0.0.1`、`LOG_SQL_DSN=` 和 `REDIS_CONN_STRING=` 均为空，并注入 `NEW_API_DESKTOP_PARENT_PID`。壳层退出后网关看门狗走正常关停路径，避免留下孤儿进程。

## 托盘与窗口

- 点击托盘图标展开菜单，不再“左键切换窗口、右键菜单”。菜单提供显示窗口、服务管理、打开数据目录、打开日志目录、检查更新、退出。
- 关闭主窗口只隐藏，sidecar 继续运行；从托盘“退出”才真正停止 sidecar 并退出。
- 第二个实例启动后把参数转发给首实例，首实例恢复并聚焦已有主窗口，新实例退出。
- 服务管理页面为 Untrusted，不能调用 Go 方法；只能 fetch 同源 `newapi-service` 接口。

## 更新

发布使用独立 `desktop-v<version>` tag。`mygo.json` 的 `updates` 指向 `MisonL/new-api`，`tagPrefix` 为 `desktop-v`，签名密钥：

- 仓库只提交 `mygo-update.pub`。
- 私钥 `mygo-update.key` 不得入库；CI 从 `MYGO_UPDATER_PRIVATE_KEY` 读取。
- 本地无私钥时构建只打印 `Not signing an update`，用于 PR 与联调；发布缺失私钥会失败。

应用启动 20 秒后后台检查更新，失败只记日志；托盘可手动检查。发现新版本后弹窗，用户可选更新或稍后；安装完成调用 Relaunch。首次启动成功后调用 `ConfirmStart`，回滚信息写入崩溃日志。

## 平台差异与已知项

- MyGo 最低 macOS 版本为 13.0。
- 不再产出 AppImage 与 msi；替代为 tar.gz + `install.sh` 与 `setup.exe`。
- macOS 开发包使用 ad-hoc 签名；拿到 Developer ID 后再设置 `macos.signingIdentity` 与 notarize。
- Linux 无 GPU 的 Xvfb 环境可能需要 `WEBKIT_DISABLE_DMABUF_RENDERER=1` 才能渲染页面；真实桌面通常不需要。
- Windows 退出使用 Job Object 终止 sidecar，不具备 Unix SIGTERM 的优雅关停路径（与旧桌面版相同的平台限制）。
- Linux 启动失败时先运行 `mygo doctor` 检查 GTK 4.14+/WebKitGTK 6.0 运行库与显示环境；deb 依赖为 `libgtk-4-1 (>= 4.14)` 与 `libwebkitgtk-6.0-4`。
- 验证状态与残留问题见 `../docs/reviews/CR-MYGO-DESKTOP-VALIDATION-2026-12-15.md` 与 `../docs/reviews/CR-BACKLOG-CLOSURE-2026-12-16.md`。旧 `desktop/tauri-app` 已移除，Windows GUI 真机验收仍待完成。
