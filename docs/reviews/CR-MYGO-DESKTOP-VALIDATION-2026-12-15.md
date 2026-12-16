# MyGo 桌面壳层验证记录（2026-12-15）

> 2026-12-16 后续：`desktop/tauri-app` 已移除，`desktop-v1.2.1` 已构建、验签并发布，Dependabot PR 已清零，仓库告警面板已启用。最新收口见 `CR-BACKLOG-CLOSURE-2026-12-16.md`；本文第 10.3、10.4 节保留当轮记录。

## 1. 范围与结论

本轮完成 MyGo 壳层 Task 10-14、Task 16 的实现与验证：

- 服务管理窗口、`newapi-service` 协议、端口进程列表、改端口与重试启动。
- 启动失败诊断与崩溃日志（`new-api-crash-<unix>.log`，View Log / Exit）。
- 签名更新器、`desktop-v` 发布链路、Ed25519 密钥生成与 GitHub secret 配置。
- `prepare-sidecar --target`、版本同步回归测试、smoke 脚本。
- 网关父进程看门狗：壳层被强杀后 sidecar 在 1 秒级退出并走正常关停路径。
- Linux 真机完成主窗口、端口冲突、服务页改端口、重试、关闭隐藏、退出与看门狗验证；macOS 真机完成主窗口与隔离数据目录验证。
- Windows 仅进入 CI 构建矩阵，尚未做运行验证；`desktop/tauri-app` 因此保留。

## 2. 代码与提交

| 提交 | 内容 |
| --- | --- |
| `4d7ff8901` | 服务管理窗口、崩溃日志、状态快照与端口进程查询 |
| `cd646055f` | 更新器、`mygo.json` updates、公钥、构建与版本测试脚本 |
| `cac768912` | 主程序装配：legacy 路径、协议、托盘、主窗口、退出 |
| `06daa3292` | 网关父进程看门狗、sidecar 环境注入、打包资源路径修正 |
| `ea95085cd` | `desktop-build` / `desktop-release` 工作流替换 Tauri 工作流 |
| `3f0af1d3c` | lsof 解析测试移入 `!windows` 构建 |
| `1b73e1970` | Windows 测试跳过 POSIX sidecar、权限断言按平台处理 |
| `9a4736f66` | Windows 端口预检识别 `WSAECONNREFUSED` |
| `4b4e8d5c4` | 忽略生成的 `resources/<os>-<arch>/` sidecar |
| `92ce414ca` | 用户关闭服务窗口后释放控制器引用 |
| `0d3c94027` | 单实例二次启动聚焦已有主窗口 |
| `a6c700c15` | `desktop/README.md`、docs 索引与独立模块 JSON 规则边界 |
| `9cde3ea90` | 预载层空外链直接拒绝，对齐 Tauri runtime |
| `2390c4bca` | 窗口全部隐藏时隐藏 macOS Dock 图标 |
| `abd0debee` | 看门狗启动时记录挂载日志 |
| `c3c03074a` | Windows CI 启动打包后的桌面应用冒烟 |
| `0a6fdda22` | macOS 两架构改由 Intel runner 交叉构建 |

更新私钥生成于本机 mygo keygen 默认目录（0600），并以 `gh secret set MYGO_UPDATER_PRIVATE_KEY` 写入 `MisonL/new-api` Actions secret。仓库只提交公钥 `desktop/mygo-app/mygo-update.pub`，`mygo-update.key` 在 `.gitignore` 内。

## 3. 构建

macOS x86_64 开发机执行：

```bash
cd desktop/mygo-app
node scripts/prepare-sidecar.mjs --target linux/amd64
mygo build -platform linux/amd64
node scripts/prepare-sidecar.mjs --target darwin/amd64
mygo build -platform darwin/amd64
node --test scripts/version-sync.test.mjs scripts/target.test.mjs scripts/metadata.test.mjs scripts/prepare-sidecar.test.mjs
node scripts/check-version-sync.mjs
go vet ./...
go test ./...
```

结果：

- Linux 产物：`new-api-desktop` 11.5 MB、tar.gz/deb/rpm 38.5 MB、内嵌 sidecar 103 MB。
- macOS 产物：`.app` 约 115-120 MB、DMG 27.9-30.9 MB 级。
- Linux sidecar `--build-info`：`version=1.2.1`、`commit=80c7182dea28bbbaaff8a85c961975ff20ad3b04`。该轮构建在版本前缀修正前，注入的是去 v 的 `1.2.1`；复核后已改为与 release/Docker 一致的原始 `VERSION`（`v1.2.1`）。构建时工作区含未提交的壳层改动，`-build-info` 不显示 dirty 状态，因此该 commit 不能作为“产物等于最终提交”的证明；后续 CI 才以提交号构建。
- 本地构建无 `MYGO_UPDATER_PRIVATE_KEY` 时输出 `Not signing an update`，仍产出应用；这是 PR/联调口径。
- 使用本机私钥构建 `linux/amd64` 时产出 `update-linux-amd64.json`：`version=1.2.1`、`signature/signature2` 各 88 字节、归档名 `new-api-desktop-1.2.1-linux-amd64.tar.gz`，说明 `mygo.json` 公钥与私钥匹配、签名链路可用；尚未上传到 release。

## 4. Linux 真机验证

环境：`172.16.81.190`，Ubuntu 6.8 内核，GTK 4.14.5，WebKitGTK 6.0 2.52.6，Xvfb 1280x800，`dbus-run-session`。真机无物理显示，使用：

```bash
dbus-run-session -- xvfb-run -a -s "-screen 0 1280x800x24" env \
  GDK_BACKEND=x11 WEBKIT_DISABLE_COMPOSITING_MODE=1 \
  WEBKIT_DISABLE_DMABUF_RENDERER=1 LIBGL_ALWAYS_SOFTWARE=1 \
  ./new-api-desktop
```

不使用 `WEBKIT_DISABLE_DMABUF_RENDERER=1` 时窗口为空白，日志有 `libEGL warning: failed to open /dev/dri/card0`；这是无 GPU 的 Xvfb 限制，不是应用逻辑失败。真实桌面带 GPU 时不要求该变量。

### 4.1 首次启动

- 窗口 `New API` 1080x720 创建，页面渲染系统初始化向导，数据目录显示 `/home/mison/.local/share/io.github.misonl.newapi.desktop`。
- `desktop-runtime.json`、`desktop-secrets.json` 为 0600，数据目录与 `data/new-api.db` 创建。
- 子进程 `/tmp/mygo-desktop-test/new-api` 运行，`GET http://127.0.0.1:3000/api/status` 返回 200。

### 4.2 端口占用与服务管理

占用 3000 后启动：

- 日志：`desktop startup failed: port 3000 is already in use before starting desktop sidecar`。
- 创建 `New API Service Management` 980x760 窗口，页面显示“启动失败”、诊断标题 `Port 3000 is already in use`、配置路径与有效端口 3000。
- 端口占用表列出 `python3`、PID `1218071`、`127.0.0.1:3000`、完整命令行。

在页面内把端口改为 3100 并保存：

- `desktop-runtime.json` 写入 `"port": 3100`；
- 有效端口变为 3100，进程表为空，提示“端口配置已保存。请点击‘重试启动’。”

点击“重试启动”：

- 服务窗口关闭，主窗口 `New API` 重新创建；
- `GET http://127.0.0.1:3100/api/status` 返回 200，sidecar 在新端口运行。

### 4.3 关闭隐藏与退出

- 点击主窗口关闭按钮后窗口 `Map State: IsUnMapped`，sidecar 仍在运行，`/api/status` 仍为 200，符合“关闭隐藏到托盘”。
- 向壳层发送 SIGTERM 后 sidecar 在 107 ms 内退出，3100 端口释放。

### 4.3.1 单实例二次启动

- 新构建在 3102 端口启动首个实例，主窗口 `IsViewable`，`/api/status` 返回 200。
- 第二个实例以 `--second-instance-probe` 启动：退出码 0，进程数仍为 1，首实例窗口保持 `IsViewable`。
- 先把首实例窗口关闭到 `IsUnMapped`，再次启动第二个实例：退出码 0、进程数仍为 1，首实例窗口恢复为 `IsViewable`。

### 4.3.2 就绪失败与崩溃日志

从 CI artifact 取 Linux 包，删除资源目录中的 `new-api` 后启动（隔离 HOME，端口 3103）：

- 创建标题为 `Required file is missing` 的 Gtk 对话框，正文显示 `A required runtime file could not be found.` 与重建提示，按钮为 `View Log` / `Exit`。
- 点击 `View Log` 后应用退出，生成 `logs/new-api-crash-1797334379.log`（0600），内容包含 `New API crash log`、`platform=linux`、`arch=amd64`、`app_version=1.2.1`、`log_path=...` 与 `captured_logs: no captured logs`。
- 该结果同时验证 fatal 对话框、View Log 落盘与退出路径。

### 4.4 父进程看门狗

为避免壳层 stderr 管道断开本身导致 sidecar 退出，单独验证网关看门狗：

```bash
sleep 300 & parent=$!
NEW_API_DESKTOP_PARENT_PID=$parent PORT=3999 ... ./new-api > sidecar.log 2>&1 &
kill -9 $parent
```

- sidecar 928 ms 后退出；
- 日志包含 `desktop shell exited; shutting down...` 与 `server exited`；
- 3999 端口释放。

结论：强杀壳层后 sidecar 在 1 秒级收敛，走正常关停路径。计划门槛为 4 秒内，满足。

## 5. macOS 真机验证

开发机为 x86_64，构建 `darwin/amd64` 后以隔离 `HOME=/tmp/mygo-mac-home` 启动，避免读写真实桌面数据。预置端口 3101。

- 进程：`New API Desktop` 壳层与 `Contents/Resources/new-api` sidecar 同时运行。
- 窗口：`New API` 1080x720，渲染系统初始化向导，数据位置显示隔离目录。
- `desktop-secrets.json` 0600；`logs` 目录按 legacy 布局创建。
- 更新检查失败只写日志（`update check failed: ... 403 Forbidden`），未弹窗、未阻塞启动。

macOS 观察到 traffic lights 与 classic 顶栏 logo 区域重叠。该行为是否为 Tauri 版既有表现尚未对照，列为待设计确认项，不在本轮擅自改窗口样式。

## 6. 自动化检查

| 检查 | 结果 |
| --- | --- |
| `cd desktop/mygo-app && go vet ./...` | 通过 |
| `go test ./...`（壳层） | 通过 |
| `node --test scripts/version-sync.test.mjs scripts/target.test.mjs scripts/metadata.test.mjs scripts/prepare-sidecar.test.mjs` | 11 项通过 |
| `cd desktop/mygo-app && go test -race ./... -count=1` | 通过 |
| `node scripts/check-version-sync.mjs` | `mygo.json`、`package.json` 与 `VERSION` 一致（1.2.1） |
| 交叉编译 windows/amd64、windows/arm64、linux/amd64 | 通过 |
| 网关 `go build ./...`、`go test ./...` | 通过，70 个包 ok、0 FAIL |
| 第四轮修复后 Linux artifact 冒烟 | 通过：SHA256SUMS 校验一致；隔离 HOME + Xvfb 启动后 `/api/status` 返回 v1.2.1；二次启动 exit 0 且只有一个 sidecar；SIGTERM 退出后壳层与 sidecar 均消失、3000 端口释放 |
| 桌面加固回归（Windows 环境/Job 句柄/GET 状态） | 通过：`go test -race ./...`；Windows `go vet` 与测试编译通过 |
| 经典前端协议白名单 | `node --test web/tests/desktopRuntime.test.mjs` 7 项通过；`bun run lint`、`bun test`、`bun run test:node`、`bun run build` 通过 |

服务管理处理器的状态、配置写入、标记头校验、重试、窗口自动关闭、进程缓存与 lsof 解析均有单测；崩溃日志格式、View Log 落盘、退出码与只写一次有单测。

## 7. 工作流

- `desktop-build.yml`：六个目标（darwin/arm64、darwin/amd64、windows/amd64、windows/arm64、linux/amd64、linux/arm64），构建前跑脚本测试、版本检查、sidecar 准备、`go vet`/`go test`，构建后按目标目录断言 dmg 或 tar.gz/deb 或 setup.exe。
- `desktop-release.yml`：手动输入 `desktop-v<version>`，校验 tag 与 `VERSION`、`changelog.mjs check`，串行上传同一 draft release，并断言每个目标上传了 `update-<target>.json` 与 `SHA256SUMS`。签名私钥来自 `MYGO_UPDATER_PRIVATE_KEY`。
- 两个工作流 YAML 已用 `yaml.safe_load` 解析，矩阵目标符合预期；实际运行结果以 GitHub Actions 为准。
- `desktop-build.yml` 最终轮（`5c89c1628`，第四轮修复后）：六个 job 全部 success，含 sidecar 准备、壳层测试、Windows 启动冒烟与产物断言；macOS arm64 在 Intel runner 交叉构建成功。此前 `macos-15` arm64 runner 两次因容量取消，因此两个 macOS 目标统一使用 `macos-15-intel`（`0a6fdda22`）。

Windows 构建在 CI 上连续暴露并修复了三个平台差异：

1. `4d7ff8901` 的 lsof 解析测试放在通用测试文件，Windows 编译报 `undefined: parseLsofListeners`；移到 `!windows` 的 `service_process_unix_test.go`（`3f0af1d3c`）。
2. Windows 无法执行 `#!/bin/sh` 测试 sidecar，且不为 0600/0700 权限保留 POSIX 模式；相关启动测试在 Windows 跳过、权限断言只在 Unix 检查，并修正崩溃日志路径断言的分隔符（`1b73e1970`）。
3. Windows `net.Dial` 返回 `WSAECONNREFUSED(10061)`，而 `syscall.ECONNREFUSED` 是遗留应用错误码，`errors.Is` 不命中，空闲端口被误判；按平台拆分 `connectionRefused`，Windows 使用 `x/sys/windows` 常量（`9a4736f66`）。

Windows amd64 产物抽查：`New API Desktop.exe` 为 PE32+ GUI x86-64，`new-api.exe` 为 PE32+ console x86-64，`new-api-desktop-setup-1.2.1-amd64.exe` 为 NSIS 安装器；macOS amd64 artifact 也已生成。CI 的 `upload-artifact` 仍有 Node 20 弃用警告（被强制运行在 Node 24），不影响结果。

Windows runner 新增启动冒烟（`c3c03074a`）：用独立端口 3199 启动 dist 中的 Windows amd64 应用，断言 `/api/status` 就绪、`desktop-secrets.json` 生成；强杀壳层后断言 sidecar 与端口在 5 秒内退出释放。该 step 已在 CI 通过，证明 Windows 侧启动、sidecar 隔离与 Job Object 清理路径可用；网关父进程看门狗在 Windows 上的触发未在 CI 覆盖，托盘、服务管理页、OAuth 等 GUI 交互仍需真机验收。

## 8. 未完成与边界

1. Windows GUI 真机验收未完成：CI 已通过构建与启动冒烟（`/api/status`、密钥文件、强杀后 sidecar/端口释放）；托盘、服务管理页、OAuth、关闭隐藏需真机验证。`desktop/tauri-app` 暂不删除。（2026-12-16 更新：Tauri 已按用户指示删除，见 §10.5）
2. 签名更新的端到端安装未验证：需要创建 `desktop-v` tag 并跑一次 `desktop-release.yml` 产生 draft release，再由已安装旧版执行下载、验签、替换和回滚演练；涉及发布 tag/资产，待版本与发布授权。
3. `Updater.Check` 在测试环境返回 403（GitHub API 未认证限流）或找不到 `desktop-v` tag；按设计只记日志，未验证真实 feed 的版本比较与 Notes 展示。
4. macOS traffic lights 与顶栏重叠：Tauri 与 MyGo 都使用 overlay/hidden title bar，属于既有窗口样式；是否调整需设计确认，不是迁移逻辑失败。
5. 隔离开发库口令曾在本地终端回显；轮换 `DEV_POSTGRES_PASSWORD` 与同步 `DEV_SQL_DSN` 待环境所有者决定（避免打断并行使用的开发环境）。
6. Linux 测试机为完成 GUI 自动化安装了 `xdotool`；测试产生的 `/tmp` 目录、应用数据目录与进程已清理。完整验证矩阵中的老数据升级、OAuth、服务页安全与导航安全尚未做真机逐项复验。
7. Linux deb 依赖已核对：`Depends: libgtk-4-1 (>= 4.14), libwebkitgtk-6.0-4`；RPM 依赖映射由 MyGo 内置生成（`libgtk-4.so.1` >= 4.14、`libwebkitgtk-6.0.so.4`）。
## 9. 待办与已知问题总表（2026-12-15 收口）

| 项目 | 状态 | 说明 |
| --- | --- | --- |
| MyGo Task 1-14、16 | 已完成 | 壳层、服务管理、崩溃日志、更新器、构建脚本、CI、看门狗 |
| 单实例二次启动聚焦 | 已完成并真机验证 | Linux：窗口可见/隐藏两态均保持单进程并恢复窗口 |
| macOS Dock 可见性 | 已实现，单测通过 | 主窗口与服务窗口全隐藏时切 accessory，恢复时切 regular |
| 预载 runtime 契约 | 已对齐 | 空外链在 JS 层拒绝；`serviceManagementUrl` 等字段与 Tauri 一致 |
| 看门狗启动日志 | 已补 | 网关输出 `desktop parent watchdog enabled: parent pid=N` |
| 服务窗口生命周期 | 已修 | 用户关闭后清空引用，下次重开创建新窗口 |
| Windows 构建与启动冒烟 | CI 已通过 | 六目标构建成功；Windows amd64 冒烟验证 `/api/status`、密钥文件、强杀后 Job Object 清理 sidecar/释放端口；网关看门狗未在 Windows 触发验证 |
| Linux 真机 | 已验证 | 主窗口、端口冲突、服务页改端口重试、关闭隐藏、退出、强杀看门狗、单实例、fatal/View Log 崩溃日志；第四轮修复后用 CI artifact 复验启动、单实例与 SIGTERM 退出清理 |
| macOS 真机 | 部分已验证 | 主窗口、隔离 HOME、数据目录、更新检查静默失败；Dock 可见性本次仅有单测 |
| Linux 包依赖 | 已核对 | deb `Depends: libgtk-4-1 (>= 4.14), libwebkitgtk-6.0-4`；RPM 使用 MyGo 内置映射 |
| macOS arm64 CI 容量取消 | 已规避 | 两 macOS 目标改在 `macos-15-intel` 交叉构建，最终轮成功 |
| Windows GUI 真机验收 | 待环境 | 托盘、服务管理页、OAuth、关闭隐藏需 Windows 真机；Tauri 已于 2026-12-16 删除（§10.5），验收与删除解耦 |
| 签名更新端到端 | 待发布授权 | 尚未创建 `desktop-v` tag/跑 `desktop-release.yml`；未验证公开 feed 下载、验签、安装、回滚与篡改拒绝 |
| 老数据升级、OAuth、导航/服务页安全 | 待真机复验 | 代码与单测已覆盖路径，验证矩阵尚未逐项做实机复验 |
| macOS 顶栏与 traffic lights 重叠 | 待设计决定 | Tauri 与 MyGo 均使用 overlay/hidden title bar，属既有样式 |
| 隔离开发库口令轮换 | 待环境所有者 | 轮换 `DEV_POSTGRES_PASSWORD` 会重启隔离 PG/new-api，避免打断并行会话 |
| 删除 `desktop/tauri-app` | 已完成（2026-12-16） | 按用户指示直接删除（`980e08a07`）；Windows GUI 与更新端到端验收仍未做，与删除解耦（§10.5） |

## 10. 全面复核审查记录

### 10.1 审查方式

- CodeRabbit CLI 三轮已完成审查（首轮 15 条、第二轮 12 条、第四轮 13 条；其中一次调用因 `rate_limit` 失败后重试完成，失败调用不作为证据）。
- 三路独立只读审查：桌面壳层正确性/安全、构建/CI/脚本/文档一致性、网关看门狗与前端契约。
- 主代理逐条对账代码与 MyGo beta.13 源码，修复后用单测、`go test -race` 与 CI 验证；未采信未经复核的结论。

### 10.2 已修复问题

| 来源 | 问题 | 修复 |
| --- | --- | --- |
| 独立审查 P1 | Manager 先清空 pid 再回调，`HandleSidecarExit` 永远忽略真实崩溃 | 保留 `LastPID` 用于退出归属判断；启动中忽略退出事件；补真实退出集成测试 |
| 独立审查 P2 | 看门狗在 `InitResources` 之后才布防，初始化期被强杀会留孤儿 | `main()` 最前布防；初始化未完成时父进程消失立即 `os.Exit(1)` |
| 独立审查 P2 | 就绪等待期间退出，Stop 空转且启动继续 spawn | 增加 `stopRequested/startDone`，Start 取消时杀死子进程；Bootstrap 退出中不建窗、清理 sidecar |
| 独立审查 P2 | 就绪超时被误报为“其他服务占用端口” | 区分 transport/request/read_error 与真实 HTTP status；测试改用生产真实 observation |
| 独立审查 P2/P3 | 重试重复创建主窗口、服务窗口 panic 卡死、退出中二次启动 | 主窗口 Replace 关闭旧窗口；panic 复位状态；退出时忽略二次启动；成功后退回关闭服务窗口 |
| 独立审查 P2 | `StderrPipe` 与 `Wait` 竞争可能丢最后日志 | 改用 `cmd.Stderr` 行写入器，Wait 前 Flush；补快速退出日志测试 |
| CodeRabbit/独立审查 | 服务页轮询覆盖未保存端口、重试按钮状态被 finally 覆盖、保存竞态 | 脏标记 + 输入版本；重试按钮统一状态计算 |
| CodeRabbit | 崩溃对话框失败不落盘 | 对话框失败仍写 crash log 并记录路径，补测试 |
| CodeRabbit | 服务窗口创建持锁调用 NewWindow 可能死锁；取消创建丢失重开请求 | 创建移出锁 + generation/pendingOpen；可见性通知异步串行；补并发/panic 测试 |
| CodeRabbit/独立审查 | lsof 多监听地址被覆盖、openPath 僵尸进程、PowerShell 编码、Windows 控制台黑框 | 逐 endpoint 输出；后台 Wait；UTF-8 临时文件；`CREATE_NO_WINDOW` |
| CodeRabbit | 主窗口 TrustedOrigins 接受任意 URL | 限定 `http://127.0.0.1:<port>` 并补测试 |
| 独立审查 | 看门狗 Windows 判定对权限/瞬时错误过激 | 仅 `ERROR_INVALID_PARAMETER` 视为死亡，补 Windows 测试 |
| 独立审查/一致性 | sidecar 版本注入去掉 v 前缀，与 release/Docker/metadata 不一致 | sidecar ldflags/VITE/metadata 改用原始 VERSION（含 v）；`parseVersion` 复用版本校验 |
| 一致性 | 发布 workflow 无资产断言；README 产物名错误；CI 自动 sync 掩盖漂移 | 发布断言 draft + 目标 manifest + SHA256SUMS；修正 README/方案命名；CI 只 check；`.mygo-version` 固定 CLI |
| CodeRabbit | 前端缓存忽略未提交源码；`--target` 缺值回落宿主 | 脏工作区强制重建；缺值报错；补脚本测试 |
| 独立审查 | `RolledBack` one-shot 被提前消费；服务协议无 no-store/nosniff | 只读一次供日志与崩溃日志；补安全响应头；进程缓存 TTL 10s |
| 一致性 | 文档引用过期测试数/工作流/产物口径 | 更新 CR、HANDOFF、迁移方案、metadata 规则、release-process |
| CodeRabbit 第四轮 | 启动期退出事件被丢弃；重试成功未 ConfirmStart；旧 /api/state 响应覆盖保存端口；Close 未清 pendingOpen | 暂存并重放启动期退出；ConfirmStart 移入主窗口 hook；stateEpoch 丢弃旧响应；Close 清 pendingOpen + 测试 |
| CodeRabbit 第四轮 | Wait 可能被继承 stderr 的后代阻塞；PowerShell 诊断弹控制台 | `Cmd.WaitDelay=1s` 并测后代持管道；`CREATE_NO_WINDOW` |
| CodeRabbit 第四轮 | 脏源码构建的 dist 在源码恢复后仍被复用 | `.mygo/frontend-dirty-*` 标记强制下一次干净重建 |
| 后续加固 2026-12-16 | Windows sidecar 未透传 `SystemRoot`、`USERPROFILE` 等系统环境 | 环境白名单补 Windows 系统键；补环境透传单测 |
| 后续加固 2026-12-16 | Job Object 句柄在 sidecar 自然退出后未关闭 | `wait` 退出后 `closeProcessJob`，启动取消路径同样关闭；补 Windows 句柄测试 |
| 后续加固 2026-12-16 | `GET /api/state` 会创建默认 runtime 配置 | 新增只读 `readRuntimeConfig`；GET 不再落盘；补无副作用测试 |
| 后续加固 2026-12-16 | 经典前端 web 兜底 `window.open` 无协议白名单 | 仅允许 http/https/mailto；补 JS 测试 |

### 10.3 剩余平台/设计边界

1. **Windows GUI 真机交互**：CI 只覆盖启动与 Job Object 清理；托盘、服务管理页、OAuth、关闭隐藏仍需 Windows 真机。Windows 退出走 TerminateJobObject，不具备 Unix SIGTERM 的优雅关停（与 Tauri 版相同限制），已在 desktop README 记录。
2. **签名更新端到端**：仍需 `desktop-v` tag、draft release 上传、公开 feed 下载验签、安装与回滚演练；需发布版本/授权决定。
3. **残留加固项**：Unix 看门狗未校验进程启动时间（PID 复用/zombie 理论窗口）；就绪探针无实例 token（端口被抢占的 TOCTOU）；服务协议标记头不是调用页隔离边界（与 Tauri 相同）。（2026-12-16 更新：父进程关系校验与实例 token 已落地，PID 复用窗口关闭、TOCTOU 关闭，见 §10.5）
4. **环境阻断**：`desktop/tauri-app` 删除、Windows 真机验收、隔离开发库口令轮换需要 Windows 环境/环境所有者确认。（2026-12-16 更新：Tauri 已删除，不再受阻）

### 10.4 仓库级待办（2026-12-16）

1. **main 与 dev 分叉**：`origin/main` 在 `01d390321`，`origin/dev` 在 `2c9fc5074`（2026-12-16 复核）；main 独有 118 个历史合并提交，dev 独有 62 个提交。`git merge-tree origin/main origin/dev` 无冲突。发布流程只从 dev 出 tag，是否以及何时把 dev 合回 main 仍由发布分支策略决定。
2. **Dependabot**：9 个 PR（#10-#18）仍基于 main 未处理。`oven/bun` 1.4.3→1.4.5 不能只 rebase：`.bun-version`、两个前端 `packageManager` 与 Dockerfile 镜像 digest 必须同步，否则 `operational-contracts` 的版本一致性断言会失败；其余为 GitHub Actions、Docker 与 Tauri crate 更新，其中 `actions/download-artifact` 4→8、`docker/metadata-action` 5→6 属于大版本跳变，需要逐个评审。（2026-12-16 更新：9 个 PR 与 cookie PR #19 已全部关闭，依赖按上述约束直接合入 dev，见 §10.5）
3. **仓库告警设置**：GitHub Dependabot alerts 关闭，code scanning 未配置分析；CI 侧 `govulncheck` 与两个前端 `bun audit --production` 已通过，属于告警面板缺口而非已知漏洞。（2026-12-16 更新：已启用 vulnerability alerts、Dependabot security updates 与 CodeQL default setup，见 §10.5）

### 10.5 状态更新（2026-12-16）

本节只记状态变化，不改上面的当日结论。采样时间：2026-12-16，仓库 `MisonL/new-api`，`dev` = `c1832dc8a`、`origin/main` = `01d390321`。

| 原结论（2026-12-15） | 现状 | 依据 |
| --- | --- | --- |
| Tauri 保留，待 Windows GUI 与更新验证后再删 | 已删除，桌面端只留 MyGo | `980e08a07`；`desktop/tauri-app` 51 个受控文件与 CI/Dependabot/版本清单引用同步清理 |
| 就绪探针无实例 token（端口抢占 TOCTOU） | 已关闭：每次启动生成实例 token，网关在 `/api/status` 回显，壳层只接受匹配响应 | `e5932d50c`；`controller/user_auth_status_test.go`、`desktop/mygo-app` 测试 |
| Unix 看门狗未校验父进程关系（PID 复用） | 已关闭：先比 `Getppid()`，再 `Kill(pid,0)` 并接受 EPERM | `22643829e`；`common/desktop_watchdog_unix.go` |
| 9 个 Dependabot PR 待逐个评审 | 已全部关闭（#10-#19），依赖直接合入 `dev` | `gh pr list --state all`：全部 CLOSED，无 open PR |
| 仓库告警面板未配置 | 已启用 vulnerability alerts、Dependabot security updates、CodeQL default setup | 首轮扫描覆盖 actions/go/javascript/python/rust |
| CodeQL 未处理 | 首轮修 critical（邮件头注入、重置链接转义）与 4 条 SSRF 复核 dismiss；二轮清 34 条误报并修 3 类真实项 | 详见 `docs/reviews/CR-BACKLOG-CLOSURE-2026-12-16.md` |

仍然成立、没有变化的：

- Windows GUI 真机交互验收（托盘、服务管理页、OAuth、关闭隐藏）未做；CI 只覆盖构建与启动冒烟。
- 签名更新端到端安装、回滚与篡改拒绝未演练：需要第二个 `desktop-v` 版本才能从旧版更新。
- 服务协议标记头仍不是调用页隔离边界（与 Tauri 相同）。
- Windows 退出走 `TerminateJobObject`，不具备 Unix `SIGTERM` 的优雅关停。
- 隔离开发库口令轮换仍待环境所有者决定。
- `main` 与 `dev` 仍分叉：main 独有 118 个历史提交（其中多数是与 dev 同内容的重复提交对象），dev 独有 81 个提交（`git rev-list --count origin/main..dev`，量于 `dev = c1832dc8a`）；`git diff --stat origin/main dev` 为 199 个文件（新增 89、删除 50、修改 57、重命名 3），差异主要由 Tauri→MyGo 迁移构成。是否合回 main 由发布分支策略决定；CodeQL 与 Dependabot 按默认分支评估，因此 dev 上的修复要等 main 同步才会在面板关闭（Dependabot 现存 2 条 medium 告警都指向已删除的 `desktop/tauri-app/src-tauri/Cargo.lock`）。
