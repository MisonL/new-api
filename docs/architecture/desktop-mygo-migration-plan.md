# 桌面端迁移计划：Tauri 2 到 MyGo

状态: 已实施 Task 1-14、16；Windows CI 启动冒烟通过，GUI 真机验收、签名更新端到端演练与 Tauri 删除待完成。日期: 2026-12-15。

目标: 把 `desktop/tauri-app` 的 Tauri 2 桌面壳层替换为 MyGo v1.0.0-beta.13 的纯 Go 壳层，保留 sidecar 架构与全部现有运行语义，同时用更少的代码、更低的构建成本、更强的失败可观测性和签名更新链路完成迁移。验收标准是行为等价、数据目录不变、三平台可构建、单实例与退出语义正确、安全边界不缩小。

## 实施状态（2026-12-15）

- 已完成：壳层模块、配置/密钥/探测/诊断、sidecar 管理、启动状态机、窗口与托盘、服务管理窗口、崩溃日志、更新器、构建与发布工作流、父进程看门狗。
- 已验证：Linux 真机主窗口、端口冲突、服务页改端口重试、关闭隐藏、退出停 sidecar、强杀壳层后 watchdog 928ms 退出、单实例二次启动聚焦；macOS 真机主窗口与隔离数据目录；Windows CI 启动冒烟（`/api/status`、密钥文件、强杀后 sidecar/端口释放）。
- 待完成：Windows GUI 真机验收（托盘、服务管理页、OAuth）、`desktop-v` 签名更新端到端安装与回滚演练、`desktop/tauri-app` 删除。
- 与本文原方案的差异：`macos.minimumSystemVersion` 实际为 `13.0`（MyGo beta.13 拒绝 `12.0`）；sidecar 打包后位于资源目录根下的 `new-api`，不是 `resources/<os>-<arch>/` 子目录；MyGo CLI 版本由 `.mygo-version` 固定；`smoke.mjs` 顺序为版本/脚本测试 -> go vet/test -> prepare-sidecar；`desktop-release.yml` 由各矩阵 job 用 `-upload` 上传同一 draft release，并以 `update-<target>.json` 与 `SHA256SUMS` 断言替代单独发布步骤。
- 证据见 `docs/reviews/CR-MYGO-DESKTOP-VALIDATION-2026-12-15.md`。

## 0. 已实测的结论（不是文档推断）

本机 macOS 上用 MyGo beta.13 搭了一个与目标架构同形的最小原型，逐项验证：

| 验证项 | 结果 | 证据 |
| --- | --- | --- |
| 纯 Go 构建 | `mygo build -platform darwin/amd64` 44 秒完成，产物 .app 10.3MB、DMG 3.4MB | 构建日志 |
| 主窗口加载外部页面 | 窗口 URL 指向 `http://127.0.0.1:35123/`，页面正常渲染 | 页面脚本执行 |
| 预载脚本时序 | `PreloadScript` 在页面自身脚本之前执行，`window.mygo.call` 可用 | 日志：`preload installed` 先于页面调用 |
| 受信来源 IPC | `PageOptions.TrustedOrigins` 精确匹配 `http://127.0.0.1:35123` 后，页面可调用 `Shell.*` 方法 | 日志：`probe: mygo.call=function` |
| 资源目录 sidecar | `resources/darwin-amd64/probe-sidecar.sh` 打包进 `Contents/Resources`，可 `os/exec` 执行 | 日志：`sidecar exec ok` |
| 单实例 | 第二次启动返回 false 并退出，首实例收到 `OnSecondInstance(args, wd)` | 日志：`second instance forwarded` |
| 未受信服务页 | `PageOptions{Untrusted: true}` 的自定义协议页面仍能 fetch 同源 `/api/state`，处理器收到请求 | 日志：`GET /index.html`、`GET /api/state` |
| 自定义协议 + CSP | `Protocol.HandleFunc("newapi-service", ...)` 正常服务页面与 JSON，可设置 CSP 头 | 同上 |
| 托盘 | `NewTray` 创建成功 | 日志：`tray created` |
| 关闭拦截 | `OnClose` + `PreventDefault` 可隐藏窗口 | 日志：`close prevented, window hidden` |
| 退出语义 | SIGTERM 触发可取消的 Quit；窗口 OnClose 拦截会取消退出，第二次 SIGTERM 强制退出 | 实测：8 秒未退出，第二次信号退出 |

由此确定两个必须写进实现的行为差异：

1. 退出必须显式区分“隐藏窗口”和“真正退出”。`OnBeforeQuit` 里设置 quitting 标志并停止 sidecar；`OnClose` 在该标志为真时不再拦截。否则退出会被窗口关闭拦截取消。
2. MyGo 托盘在有菜单时点击即展开菜单，不触发 `OnClick`。现有 Tauri 是“左键切换窗口、右键展开菜单”。迁移后统一为“点击展开菜单”，菜单里提供显示窗口、服务管理、打开目录、退出。这是有意的 UX 变更，需在桌面 README 记录。

## 1. 范围与不变量

迁移范围:

- 新增 `desktop/mygo-app`：Go 壳层、构建配置、资源、测试。
- 删除 `desktop/tauri-app`：Rust 源码、Cargo 工程、Tauri 配置、capabilities、脚本中的 Tauri 依赖。
- 替换 `.github/workflows/tauri-build.yml` 与 `tauri-release.yml`。
- 更新 README、`desktop/README`、`AGENTS.md` 第 8 节的桌面端措辞、文档索引。

不变量:

- 继续使用 sidecar：网关二进制作为独立进程随包分发，壳层负责启停、端口预检、就绪探测、错误诊断、退出回收。AGENTS.md 第 8 节的 sidecar 隔离环境要求原样保留。
- 网关 `main.go`、双前端嵌入、OAuth handoff、SQLite/Redis 逻辑不改。
- 数据目录、密钥文件、端口配置文件名与内容格式不变，老用户升级后数据原位可用。
- 版本号仍以仓库根 `VERSION` 为唯一源，sidecar 的 `--build-info` 与壳层版本一致。

明确的非目标:

- 不做进程内 Gin。进程内会取消 sidecar 的隔离、readiness、stderr 采集和进程回收，与 AGENTS.md 第 8 节冲突，且需要重写初始化与关闭链路。
- 网关业务代码只在父进程看门狗一处改动（Task 16），由壳层传入环境变量启用；不设置时网关行为与现在完全一致，改动单独提交、单独评审。

## 2. 现网行为合同（逐条对照）

下表是 Tauri 实现的当前行为，迁移后逐条保留。行号来自迁移前代码。

| 能力 | 当前实现 | 迁移后 |
| --- | --- | --- |
| 单实例 | `tauri-plugin-single-instance`；焦点目标：主窗口存在则主窗口，否则服务窗口，否则无（`runtime_support.rs:316`） | `RequestSingleInstanceLock` + `OnSecondInstance`，同样按窗口存在性聚焦 |
| 主窗口 | 1080x720，居中，macOS 隐藏标题栏（`windowing.rs:43-59`） | `NewWindow{Width:1080,Height:720,StateKey:"main", TitleBarStyle:TitleBarHiddenInset, URL:localhost}` |
| 关闭窗口 | 拦截并隐藏；退出中放行（`windowing.rs:205-214`） | `OnClose` 检查 quitting；非退出则 Prevent + Hide + 切 Dock 为 Accessory |
| Dock 图标 | 无可见窗口时隐藏，显示窗口时恢复（`windowing.rs:364-381`） | `SetActivationPolicy(Accessory/Regular)` |
| 托盘菜单 | 显示、服务管理、打开数据目录、打开日志目录、退出（`windowing.rs:70-134`） | 同五项；点击展开菜单（MyGo 模型）；文案走中英双语 |
| 原生菜单 | macOS 自定义中英菜单（`windowing.rs:136-198`） | 使用 MyGo 默认 macOS 菜单（角色项，系统本地化），不手写菜单树 |
| sidecar 启动 | `CommandChild`，`env_clear` + 白名单透传，`HOST=127.0.0.1`，`NEW_API_SKIP_DOTENV`，`SQL_DSN=local`，清空 `LOG_SQL_DSN`/`REDIS_CONN_STRING`，`SESSION_SECRET`/`CRYPTO_SECRET`，`SQLITE_PATH`，独立进程组（`runtime.rs:93-123`） | `os/exec` 同环境，Unix `Setpgid`，Windows Job Object |
| 就绪探测 | 裸 socket GET `/api/status`，200 + JSON `success=true` + `data.version` 非空；150 次 x 200ms（`runtime.rs:272-357`，`runtime_support.rs:108-185`） | `net/http` 客户端 GET，2 秒超时，同样判定；轮询间隔与次数不变 |
| 端口预检 | `TcpStream::connect_timeout(300ms)`；拒绝连接视为空闲（`runtime.rs:303-315`） | `net.DialTimeout(300ms)`，错误分类一致 |
| 密钥文件 | `desktop-secrets.json`，version/session_secret/crypto_secret，32 字节随机 hex，0600 文件/0700 目录，临时文件 fsync 后 rename（`runtime_support.rs:404-470`） | 同格式同权限；`crypto/rand` + `os.OpenFile` + `Sync` + `Rename` |
| 端口配置 | `desktop-runtime.json`，`version`/`port`；首次可用 `NEW_API_DESKTOP_PORT`；0 非法（`runtime_support.rs:73-106, 548-557`） | 同格式同校验 |
| 错误诊断 | 端口占用、配置无效、密钥无效、数据库锁定、权限、异常响应、超时、文件缺失、兜底（`runtime_support.rs:187-308`） | 逐条移植，文案保持一致 |
| 可恢复错误 | 端口类、异常服务、配置无效打开服务管理窗口（`runtime_support.rs:310-314`） | 同 |
| 服务管理窗口 | 980x760，最小 860x620，`newapi-service://localhost/index.html`，CSP，POST 需 `x-newapi-service-request` 头（`service_management.rs`） | 同尺寸；自定义协议 + CSP + 同头校验；页面 `Untrusted: true` |
| 端口占用进程 | Unix `lsof -nP -iTCP:<port> -sTCP:LISTEN -Fpcn` + `ps -o command=`；Windows PowerShell `Get-NetTCPConnection` + `Get-CimInstance`（`service_management.rs:225-382`） | 同命令与解析；补 3 秒超时与 2 秒结果缓存 |
| 崩溃日志 | 最近 200 行 stderr/错误，写 `new-api-crash-<unix>.log` 到 app log 目录，对话框“View Log/Exit”打开（`runtime.rs:206-243, 368-409`） | 同格式同文件名；完整 UTF-8 文本；对话框按钮顺序一致 |
| 前端注入 | `initialization_script` 注入 `__NEW_API_DESKTOP_RUNTIME__`，含 `isDesktopApp/platform/dataDir/openExternalUrl/serviceManagementUrl/serviceManagementProtocol`（`windowing.rs:316-349`） | 同字段；`platform` 改为 `mygo`；外部链接调用绑定方法 |
| 外链打开 | 只允许 http/https，空值拒绝（`commands.rs`） | 同校验，`Shell.OpenExternal` |
| 打包 | externalBin sidecar；dmg/app.tar.gz/AppImage/deb/rpm/setup.exe/msi | .app + dmg；deb/rpm/tar.gz(install.sh)；setup.exe。不再产出 AppImage 与 msi，需在发布说明中声明 |

## 3. 目标架构

### 3.1 目录与模块

```
desktop/mygo-app/
  go.mod                     module github.com/MisonL/new-api/desktop/mygo-app, go 1.27.5
  go.sum
  mygo.json                  应用名/identifier/版本/资源/更新/打包配置
  main.go                    入口：路径覆盖、绑定、单实例、托盘、启动状态机、Run
  internal/desktop/          单一内部包，按职责分文件
    app.go                   装配与状态机
    config.go                desktop-runtime.json
    secrets.go               desktop-secrets.json
    probe.go                 /api/status 就绪探测
    preflight.go             端口预检
    sidecar.go               spawn/监控/停止/ring buffer
    process_unix.go          Setpgid + SIGTERM 进程组
    process_windows.go       Job Object
    diagnostics.go           错误分类
    service.go               服务管理协议与 HTTP API
    windows.go               主窗口/服务窗口/托盘/Dock
    i18n.go                  托盘与窗口文案
    preload.go               预载脚本生成
    update.go                更新检查与安装（可选）
    crashlog.go              崩溃日志
    paths.go                 旧数据目录解析
    bindings.go              暴露给页面的最小方法集
  resources/
    tray.png
    darwin-amd64/new-api
    darwin-arm64/new-api
    windows-amd64/new-api.exe
    windows-arm64/new-api.exe     可选
    linux-amd64/new-api
    linux-arm64/new-api            可选
  scripts/
    prepare-sidecar.mjs      按目标构建 sidecar 到 resources/<os>-<arch>/
    sync-version.mjs         VERSION -> mygo.json version
    check-version-sync.mjs
    smoke.mjs
  package.json               只需脚本；不依赖 mygo-cli npm 包
```

取舍说明:

- 独立 Go module，不并入根 module。理由：不把 purego 等依赖带进网关构建与 `go test ./...`；壳层不引用网关包。代价是壳层不能用 `common.Marshal`；壳层只处理配置、密钥、状态与协议 JSON，使用 `encoding/json` 并配套单元测试。这是对“业务代码统一走 common”规则的范围界定，需在评审时确认。
- 单一内部包而不是多层包。壳层规模约 1500 到 2000 行，按文件分职责足够；避免为“模块化”拆出只转发的层。
- 不使用 npm 的 `mygo-cli`（beta.10，落后于运行时的 beta.13）。CI 与本地统一按 `.mygo-version` 执行 `go install github.com/egoist/mygo/cmd/mygo@<version>`，用 `mygo.json`（CLI 原生支持），通过脚本固定版本。

### 3.2 启动时序

```
main
  SetPath(PathUserData, 旧应用目录)
  SetPath(PathLogs, 旧日志目录)
  Bind(ShellService{})                 只含 OpenExternalURL
  Protocol.Handle("newapi-service", serviceHandler)
  RequestSingleInstanceLock             失败则退出，退出码 0
  OnSecondInstance                     showMainOrService()
  OnBeforeQuit                         quitting=true; stopSidecar(10s)
  OnQuitCanceled                       quitting=false; 记录
  Updater.ConfirmStart()               新增版本启动取证（若启用更新）
  WhenReady
    createTray()
    go bootstrap()
  Run
```

bootstrap 状态机:

```
load config -> load secrets -> preflight port -> spawn sidecar -> monitor
-> wait ready(30s) -> createMainWindow -> closeServiceWindow -> clear starting/error
失败: stopSidecar -> set error -> diagnose
  可恢复(端口/配置/异常服务): openServiceWindow
  其余: fatalDialog(View Log/Exit) -> Exit(1)
```

约束:

- 同一时刻只允许一个 bootstrap（`starting` CAS）。
- 重试入口只在无 sidecar 且非 starting 时可用，与当前一致。
- monitor 收到退出事件时必须按 pid 比对，只清理对应进程；旧进程的迟到事件不能杀掉重试后的新进程。当前状态机的这个保护（`state.rs:59-74`）必须移植并保留测试。

### 3.3 退出时序

```
Quit 来源: 托盘退出 / 菜单退出 / SIGTERM / 系统注销
  OnBeforeQuit: quitting=true; stopSidecar()
  窗口 OnClose: quitting 为真 -> 放行；否则 Prevent + Hide
  OnWillQuit: 兜底 stopSidecar()（幂等）
  OnQuit: 清理锁文件/监控 goroutine
```

stopSidecar:

1. 取走当前句柄（仅一次）。
2. Unix: `kill(-pgid, SIGTERM)`，轮询等待退出，最多 10 秒，超时 `kill(-pgid, SIGKILL)`。
3. Windows: `TerminateJobObject`（Job Object 设 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`），等待句柄退出。
4. 关闭管道，清 starting。

## 4. 关键设计决策

### 4.1 数据目录兼容

Tauri 的目录解析（已从 tauri 2.12.5 源码核实）:

- app_data_dir = `dirs::data_dir()/<identifier>`：macOS `~/Library/Application Support/io.github.misonl.newapi.desktop`；Windows `%APPDATA%\io.github.misonl.newapi.desktop`；Linux `${XDG_DATA_HOME:-~/.local/share}/io.github.misonl.newapi.desktop`。
- app_log_dir：macOS `~/Library/Logs/io.github.misonl.newapi.desktop`；Windows `%LOCALAPPDATA%\io.github.misonl.newapi.desktop\logs`；Linux `${XDG_DATA_HOME:-~/.local/share}/io.github.misonl.newapi.desktop/logs`。

MyGo 默认 `PathUserData = PathAppData/<应用名>`，会换目录，导致老用户的 SQLite 与密钥“丢失”。实现用 `App.SetPath` 覆盖为用户数据目录与日志目录的旧路径，保持原位。解析逻辑放 `paths.go`，用注入的环境变量做单测（darwin/windows/linux 三组断言）。

网关日志仍在 `cwd/logs`（cwd 设为应用数据目录）；崩溃日志写到旧 app log 目录，与托盘“打开日志目录”一致。这两者当前就不同，保持现状，不合并。

### 4.2 sidecar 生命周期与孤儿治理

- 启动: `exec.Command(path, ...)`, `Cmd.Dir = appDataDir`, `Env` 为白名单构造（不含宿主其余变量）, 成功后保存 pid 与句柄。
- 引号与路径: 路径来自 `PathResources`，不含用户输入；参数为空。
- Unix: `SysProcAttr{Setpgid: true}`；停止时对整个进程组发信号，覆盖 sidecar 派生的子进程。
- Windows: `CreateJobObject` + `AssignProcessToJobObject`，作业设 `KILL_ON_JOB_CLOSE`；停止时 `TerminateJobObject`。这比当前插件路径更强（当前只杀子进程本身），属于安全与一致性提升。
- 孤儿治理（可选任务）: 网关支持环境变量 `NEW_API_DESKTOP_PARENT_PID`，启动后起一个 watchdog goroutine，每 2 秒检查父进程是否仍存在（Unix `kill(ppid,0)`，Windows `OpenProcess`），父进程消失则走正常关闭流程（等价 SIGTERM 处理）。壳层默认传入自己的 pid。该改动只影响网关，默认不设置时行为不变，需要单独评审与测试。

### 4.3 就绪探测与端口预检

- 用 `net/http` 而不是手写 socket：`Transport{DisableKeepAlives:true, Proxy:nil}`, `Client{Timeout: 2s}`, GET `http://127.0.0.1:<port>/api/status`。Go 自动处理 chunked；读取 body 上限 64 KiB。
- 判定: 状态码 200 且 JSON `success == true` 且 `data.version` 非空字符串。失败时保存 `status=<line>; body_prefix=<前 120 字符空白归一>` 作为诊断观察值，与现有文案一致。
- 轮询: 150 次，间隔 200ms。总预算 30 秒。失败信息带最后一次观察值。
- 预检: `net.DialTimeout("tcp", addr, 300ms)`；成功即端口被占用；`ECONNREFUSED` 视为空闲；其他错误按“无法确认”上报，与现状一致。
- 测试: `httptest` 构造 chunked、非 200、HTML 200、缺 version、成功五种响应；端口测试用临时监听端口与关闭端口。

### 4.4 窗口、托盘、菜单、Dock

- 主窗口: 1080x720；`StateKey:"main"` 记忆位置/尺寸并自动适配显示器变化（替代现有 `window_bounds.rs` 的手写逻辑）；macOS `TitleBarStyle: TitleBarHiddenInset`；`BackgroundColor` 与页面底色一致，避免白闪。
- 主窗口页面: `URL: http://127.0.0.1:<port>/`；`TrustedOrigins: [该完整 origin]`；`PreloadScript: preload`。
- 导航策略: `Page.OnWillNavigate` 只放行同 origin 的导航；其他 URL 阻止并交给 `Shell.OpenExternal`，避免控制台被导航到外部站点。
- 关闭: 非退出时拦截并隐藏；退出中放行。
- 托盘: `NewTray{ID:"main-tray", Icon: resources/tray.png, IconIsTemplate: true, ToolTip: "New API"}`。菜单五项；点击展开菜单（MyGo 语义）。菜单选择执行与当前一致的动作。
- macOS 原生菜单: 使用 MyGo 默认菜单（角色项，系统本地化），不再手写整套菜单；Help 菜单与“关于”入口可能与此前不同，需在 README 记录。
- Dock: 窗口显示前 `SetActivationPolicy(Regular)`；隐藏且无其他可见窗口后 `Accessory`。
- 单实例聚焦: 第二次启动把已存在的主窗口显示并聚焦；只有服务窗口时聚焦服务窗口；都没有时忽略（启动中）。

### 4.5 服务管理窗口与 HTTP

- 窗口: 980x760，最小 860x620，`URL: newapi-service://localhost/index.html`，`Page{Untrusted:true}`。未受信页面不能调用任何 Go 方法，但可以请求本协议处理器，已验证。
- 处理器: 用 `http.HandlerFunc` 实现 `/`、`/index.html`、`/api/state`、`/api/config`、`/api/retry`、`/api/open-data-dir`、`/api/open-log-dir`；响应头与 CSP 与当前相同。
- 授权: GET/HEAD 放行；其余必须带 `x-newapi-service-request`，否则 403。CSP `default-src 'none'`；无外链资源；脚本内联。
- 状态接口字段保持不变（`startup_status`、`app_data_dir`、`config_path`、`port`、`config_error`、`startup_diagnosis`、`port_processes`）；页面 HTML 原样迁移，仍是原生 JS。
- 端口进程: Unix `lsof`/`ps`；Windows PowerShell（`-NoProfile -NonInteractive -ExecutionPolicy Bypass`），`exec.CommandContext` 3 秒超时；结果按端口缓存 2 秒，避免状态轮询反复 spawn 进程。
- 成功后关闭服务窗口；端口改配置后需点“重试启动”，不静默生效（当前语义）。页面 HTML 里 `window.__TAURI_INTERNALS__` 存在才 `window.close()` 的判断在 MyGo 下不会触发，关闭动作统一由 Go 在 bootstrap 成功后执行，页面不需要改。

### 4.6 前端桥接与信任模型

预载脚本在页面脚本之前执行，定义只读运行时对象:

```js
Object.freeze({
  isDesktopApp: true,
  platform: "mygo",
  dataDir: "<注入>",
  serviceManagementUrl: "newapi-service://localhost/index.html",
  serviceManagementProtocol: "newapi-service",
  openExternalUrl: (u) => window.mygo.call("Shell.OpenExternalURL", String(u||"").trim()),
})
```

安全边界:

- 只绑定 `Shell.OpenExternalURL`。无文件系统、无命令执行、无任意 URL 请求方法。
- `OpenExternalURL` 只接受 `http://`/`https://`，trim 后非空；其余返回错误（与当前命令一致）。
- `TrustedOrigins` 精确到端口，不使用 `*`。端口变化时窗口重建并更新列表。
- 服务页 `Untrusted`，与主窗口信任边界隔离。
- 主窗口 origin 被 XSS 攻陷时，攻击面等于“打开任意 http(s) 链接”，与当前 Tauri 的单一命令一致。

### 4.7 更新器（启用，首版发布前完成密钥配置）

MyGo 更新链路已核实: `mygo keygen` 生成 Ed25519 密钥；`mygo build` 产出每平台签名归档、最近 3 个版本的增量与 `update-<target>.json`；`-upload` 用 `gh` 创建/复用 draft release 并先传安装包、最后传 manifest；运行时 `Updater.Check/Install/Relaunch`，`ConfirmStart` 取证启动失败则回滚。

落地设计:

- `mygo.json` 的 `updates` 使用 `github: "MisonL/new-api"`、`tagPrefix: "desktop-v"`、`changelog: "CHANGELOG.md"`、`deltas: 3`。桌面更新与网关版本 release 分离，避免“最新 release 不是桌面 release”导致更新失效。
- 公钥 `mygo-update.pub` 提交进仓库并写入 `mygo.json`；私钥只放 GitHub Actions secret `MYGO_UPDATER_PRIVATE_KEY`；`mygo-update.key` 加入 `.gitignore`。
- 启动后延迟 20 秒异步 `Check`；有更新则对话框（版本、摘要、按钮“更新/稍后”）；安装完成 `Relaunch`。托盘增加“检查更新”。
- `ConfirmStart` 在启动成功后调用（文档要求），`RolledBack()` 结果写入崩溃日志。
- 本地与 PR 构建没有私钥时，构建只警告“Not signing an update”，仍产出应用；只有 `-upload` 强制要求私钥。CI 设计据此分叉。
- 首版启用，前置动作由仓库所有者一次性完成（已定案）:

```bash
# 在 desktop/mygo-app 目录执行，产生 mygo-update.key / mygo-update.pub
go run github.com/egoist/mygo/cmd/mygo@$(cat ../../.mygo-version) keygen

# 公钥内容写入 mygo.json 的 updates.publicKey，私钥交给 GitHub Actions
gh secret set MYGO_UPDATER_PRIVATE_KEY < mygo-update.key

# 私钥文件不入库
echo 'mygo-update.key' >> desktop/mygo-app/.gitignore
```

- 若首版发布时密钥仍未配置，发布任务阻塞，不允许退回“无更新”发布；这是已确定的口径。

### 4.8 构建、打包、签名

- `mygo build -platform <os>/<arch>`：纯 Go，无 CGo。macOS 产出 .app + DMG；Windows 产出 setup.exe（NSIS）；Linux 产出 deb/rpm/tar.gz（含 install.sh）。
- 签名: 当前没有 Developer ID，macOS 用 ad-hoc（`macos.signingIdentity` 默认 `-`）；配置项预留 `entitlements` 与 `notarize`，拿到证书后只需改配置。Windows 预留 `windows.certificate`。
- sidecar 由 `scripts/prepare-sidecar.mjs --target <os>/<arch>` 构建到 `resources/<os>-<arch>/new-api(.exe)`：保留现有版本/commit/build date/source 注入与前端 dist 构建、产物版本门禁；Rust target triple 解析改成 MyGo 目标参数。
- 版本: `VERSION` -> `mygo.json` 的 `version`（去 `v`）；`check-version-sync` 校验；构建时 `-version` 以 VERSION 为准。
- 应用标识: name `New API Desktop`、slug `new-api-desktop`、identifier `io.github.misonl.newapi.desktop`、`macos.minimumSystemVersion` `13.0`（MyGo beta.13 下限）。
- 资源: `tray.png`；sidecar 必须可执行（构建脚本 chmod）。

### 4.9 CI

`desktop-build.yml`（PR 与 push，路径过滤同现有）:

- 三平台矩阵: macos-15（arm64）、windows-2022（amd64）、ubuntu-22.04（amd64）。
- 步骤: checkout -> bun -> node -> Go 1.27.5 -> 安装 MyGo CLI（版本读 `.mygo-version`，缓存 GOBIN）-> 桌面脚本测试/check:version -> prepare:sidecar(target) -> `go vet`/`go test ./...`（壳层模块）-> `mygo build -platform <target>` -> 断言产物（dmg/setup.exe/tar.gz/deb）；Windows amd64 额外启动冒烟。产物命名以 MyGo 实际输出为准：macOS `<slug>-<version>-<arch>.dmg`，Windows `<slug>-setup-<version>-<arch>.exe`，Linux `<slug>-<version>-linux-<arch>.tar.gz` / `.deb` / `.rpm`，校验文件 `SHA256SUMS`。
- 不再安装 Rust 与 WebKit 开发包；Linux 只需要打包工具链（纯 Go）。
- 发布 flow 中的 AC 门禁（`acl_resolution`）由壳层信任模型单测替代：断言预载脚本注入、TrustedOrigins 精确匹配、服务页 Untrusted。

`desktop-release.yml`（手动，输入 tag）:

- 校验 tag 与 `VERSION` 一致（保留现有规则）。
- 三平台构建并 `-upload`（`GH_TOKEN` + 私钥）。draft release 创建竞态由“预先创建 draft release”一步规避，矩阵只上传。
- 上传后校验附件集合与 SHA256；发布 draft；保留上一版本安装包用于回滚。
- 产物命名以 MyGo 实际输出为准（dmg、setup.exe、tar.gz/deb/rpm、`SHA256SUMS`），去掉 AppImage/msi。

## 5. 安全清单

- 信任: 主窗口只信任精确 origin；服务页 Untrusted；无 `*`。
- IPC: 只暴露一个方法；参数校验（空、协议白名单、长度上限 4096）。
- 导航: 非本 origin 导航一律阻止并外链打开。
- 服务页: CSP `default-src 'none'`；POST 标记头；无远程资源；输出统一 `escapeHtml`（沿用现有页面）。
- sidecar: 环境白名单，绑回环，`NEW_API_SKIP_DOTENV=true`，独立 SQLite，空 Redis/日志 DSN。
- 密钥: 0600/0700，原子写，拒绝占位值；错误时显式失败，说明删除后果，不静默重建。
- 进程: Unix 进程组；Windows Job Object；停止有 10 秒上限，超时强杀。
- 诊断: 探针 body 读取上限；PowerShell 3 秒超时；命令只含数字端口。
- 更新: 强制签名校验（MyGo 默认 fail closed）；私钥仅 CI secret；发布 draft 人工确认。
- 日志: 内存 ring 上限 200 行；崩溃日志只含 stderr/诊断，不新增密钥输出。
- 已知边界: ad-hoc 签名无法消除 Gatekeeper/SmartScreen 首次警告；未配置父进程看门狗时，壳层被 SIGKILL 仍可能留下 sidecar。前者是证书问题，后者由可选任务覆盖。

## 6. 性能预算

| 指标 | 目标 | 依据 |
| --- | --- | --- |
| 壳层编译（单平台） | < 30 秒 | 原型 16.8 秒 |
| 整包构建（含 DMG） | < 90 秒 | 原型 44 秒（无前端构建） |
| 应用体积 | .app < 15MB，DMG < 6MB | 原型 10.3MB / 3.4MB |
| 启动到主窗口可见（p50） | < 2.5 秒 | 壳层启动即时；主体是 sidecar 就绪 |
| 壳层常驻内存 | < 80MB（不含 WebKit 内容进程） | 原型 66MB |
| 就绪探测 | 间隔 200ms，单次 2 秒上限，总 30 秒 | 与现状一致 |
| 端口进程查询 | 单次 3 秒上限，2 秒缓存 | 避免轮询抖动 |
| 空闲 CPU | 无轮询循环；服务窗口 2 秒轮询仅在打开时 | 现状 |

## 6.1 Review Focus（测试之外的输入与失败模式）

以下场景不会被常规单元测试覆盖，必须在实现与验证时逐条主动检查：

1. 环境变量缺失或为空：`HOME`、`APPDATA`、`XDG_DATA_HOME` 任一缺失时的路径解析必须显式失败并写日志，不能落到当前工作目录。
2. sidecar 输出非 UTF-8 或超长行：ring buffer 必须按行截断到合理长度（例如 8 KiB），不能因单行过大撑爆内存；崩溃日志写入前做无效 UTF-8 替换。
3. 端口 TOCTOU：预检通过到 sidecar 绑定之间仍可能被抢占。失败时必须进入可恢复诊断（端口占用）而不是崩溃；服务管理窗口可改端口重试。
4. 退出被取消：OnClose 意外拦截、系统注销打断、第二次 SIGTERM。quitting 标志必须可复位，sidecar 不能因一次取消的退出而永久处于 stopped 且无人重启。
5. Windows 没有 PowerShell 或策略禁用到 PowerShell：进程列表返回空而不是阻塞；界面显示“未检测到监听进程”，不误报端口空闲。
6. 离线与更新 feed 不可达：`Updater.Check` 失败不得弹错误对话框、不得阻塞启动；只记日志。
7. 只读临时目录或受限文件系统：单实例锁创建失败时 MyGo 会退化为“每进程一实例”，壳层必须仍能启动；端口预检会阻止两个 sidecar 同时绑同一端口。
8. Linux 缺少 GTK 4.14/WebKitGTK 6.0：应用启动即失败且无 GUI 可提示；安装包依赖声明与 README 必须写明，`mygo doctor` 作为诊断入口。

## 6.2 实施顺序与阶段门槛（已定案）

批次按依赖排序，每批结束必须过门槛才进入下一批。批次内任务可以并行，但每个任务单独提交。

| 阶段 | 任务 | 门槛（全部满足才进入下一阶段） |
| --- | --- | --- |
| A 壳层地基 | Task 1-5 | `go vet ./...` 与 `go test ./...` 全绿；配置、密钥、探测、诊断的文案与行为逐条对齐现有实现；单平台构建产出 .app/DMG |
| B 运行链路 | Task 6-11 | 本机接真实网关跑通首次启动、端口占用、服务管理重试、关闭隐藏、托盘退出；强杀壳层记录 sidecar 残留（看门狗启用前的基线） |
| C 构建与 CI | Task 13-14 | 三平台 build workflow 全绿；产物断言通过；draft release 演练完成（不发布）；构建耗时与体积在预算内 |
| D 安全增强与更新 | Task 12、Task 16 | 密钥已生成且 secret 已配置；签名更新端到端通过、篡改被拒；强杀壳层后 sidecar 在 4 秒内退出；网关既有测试全绿 |
| E 文档与收口 | Task 15 + 验证矩阵 | 第 8 节验证矩阵全部通过；文档更新完成；`desktop/tauri-app` 删除；保留回滚说明 |

依赖关系:

- Task 1 是一切的前提。Task 2-5 相互独立，可并行。
- Task 6 依赖 Task 3 的配置/密钥类型与 Task 4 的探测；Task 7 依赖 Task 6；Task 8-11 依赖 Task 7 的窗口与退出装配。
- Task 12 依赖 Task 13/14（需要构建与上传链路）；Task 16 只依赖网关本身，可与 Task 12 并行。
- Task 15 的最后一步（删除旧工程）必须在验证矩阵通过后执行。

实施前的前置动作（不写代码，先备齐）:

1. 仓库所有者执行 4.7 节的 `mygo keygen` 与 `gh secret set`。
2. 确认 GitHub 仓库允许 Actions 使用 `gh` 与 `contents: write`（现有 release workflow 已具备）。
3. 准备一台 Windows 与一台 Ubuntu 24.04 真机用于第 8 节验证矩阵（CI 只能覆盖构建，不覆盖 GUI 运行）。

## 7. 任务分解（每项独立可验证、单独提交）

### Task 1: 壳层模块骨架与构建闭环

Files: `desktop/mygo-app/go.mod`, `go.sum`, `mygo.json`, `main.go`, `package.json`, `scripts/*.mjs`, `resources/tray.png`, `.gitignore`.

Interfaces: `main()` 只做 `App.Run()`；`mygo.json` name/slug/identifier/version/resources。

Steps:
1. 建模块，`go.mod` 依赖 `github.com/egoist/mygo v1.0.0-beta.13`；`main.go` 打开一个空白窗口（临时验证用）。
2. 运行 `go vet ./...` 与 `go build ./...`，期望通过。
3. 安装 pinned CLI 后运行 `mygo build -platform darwin/amd64`，期望产出 .app 与 DMG；记录体积。
4. 删除临时窗口代码，保留可编译骨架；提交。

### Task 2: 路径兼容

Files: `internal/desktop/paths.go`, `paths_test.go`.

Interfaces: `legacyAppDataDir(env func(string) string) (string, error)`、`legacyLogDir(env func(string) string) (string, error)`、`applyLegacyPaths()`。

Steps:
1. 写失败测试：三组环境（darwin 用 HOME、windows 用 APPDATA/LOCALAPPDATA、linux 用 XDG_DATA_HOME 与默认）断言完整路径；缺关键变量返回错误。
2. 运行测试确认失败。
3. 实现；`main` 在 `Run` 前调用 `applyLegacyPaths`，失败时写崩溃日志并 `Exit(1)`。
4. 测试通过；提交。

### Task 3: 配置与密钥

Files: `internal/desktop/config.go`, `secrets.go`, `*_test.go`.

Interfaces:
```go
func loadOrCreateRuntimeConfig(path string, env func(string) string) (RuntimeConfig, error)
func saveRuntimeConfig(path string, cfg RuntimeConfig) error
func loadOrCreateSecrets(path string) (Secrets, error)
func generateSecret() (string, error) // 32 bytes hex
```

Steps:
1. 测试：缺失文件创建默认 3000；`NEW_API_DESKTOP_PORT=4100` 生效；`0`/非数字报错；损坏 JSON 报错；保存拒绝 0；密钥文件缺失创建、存在读取、占位值 `random_string` 拒绝、空值拒绝；文件权限 0600、目录 0700；临时文件 rename 后内容完整。
2. 运行确认失败；实现；运行通过。
3. 提交。

### Task 4: 就绪探测与端口预检

Files: `internal/desktop/probe.go`, `preflight.go`, `probe_test.go`, `preflight_test.go`.

Interfaces:
```go
type ProbeResult struct { Ready bool; Observation string }
func probeReadiness(ctx context.Context, client *http.Client, port uint16) ProbeResult
func waitForReady(ctx context.Context, port uint16, attempts int, interval time.Duration) error
func ensurePortAvailable(port uint16) error
```

Steps:
1. 测试：`httptest` 返回成功 JSON（含 version）→ Ready；缺 version、success=false、500、HTML 200、chunked 成功、body 超长截断 → 对应结果；`ConnectionRefused` 端口视为可用；监听中的端口报占用；超时错误按“无法确认”报错。
2. 确认失败；实现（http.Client 2 秒超时，读 64KiB）；通过。
3. 提交。

### Task 5: 诊断与可恢复分类

Files: `internal/desktop/diagnostics.go`, `diagnostics_test.go`.

Interfaces: `diagnose(detail string, logs []string) Diagnosis{Title, Summary, Detail}`；`isServiceRecoverable(Diagnosis) bool`。

Steps:
1. 用现有 9 类文案构造测试，断言标题与可恢复性；断言端口提取与观察值截断。
2. 失败；实现；通过；提交。

### Task 6: sidecar 生命周期

Files: `internal/desktop/sidecar.go`, `process_unix.go`, `process_windows.go`, `sidecar_test.go`.

Interfaces:
```go
type Manager struct{ ... }
func (m *Manager) Start(cfg RuntimeConfig, secrets Secrets, appDataDir string) error
func (m *Manager) Stop(ctx context.Context)
func (m *Manager) Running() bool
func (m *Manager) SnapshotLogs() []string
func buildSidecarEnv(base []string, cfg RuntimeConfig, secrets Secrets, sqlitePath string) []string
func sidecarPassthroughKeys() []string
```

Steps:
1. 测试环境构造：白名单键被保留、宿主 `HTTP_PROXY`/`NODE_TYPE` 不出现、`HOST=127.0.0.1`、`SQL_DSN=local`、空 DSN、密钥与 SQLITE_PATH 正确。
2. 用测试替身脚本（Unix shell，Windows `cmd /c` 循环）验证：启动后 Running 为真；stderr 写 ring；Stop 后退出且端口释放；ring 上限 200。
3. 进程组/Job 测试（build tag）：Unix 子进程 sleep 时 Stop 能杀掉；Windows 作业关闭杀子树。
4. 失败；实现；通过；提交。

### Task 7: 应用装配与启动状态机

Files: `internal/desktop/app.go`, `app_test.go`, `main.go`.

Interfaces:
```go
type App struct{ ... }
func (a *App) Bootstrap() error
func (a *App) RetryStartup() error
type BootstrapHooks struct { OpenServiceWindow func(); Fatal func(string); CreateMainWindow func(url string) }
func (a *App) HandleSidecarExit(pid int, code int, signal string)
```

Steps:
1. 纯逻辑测试（注入 hooks）：成功路径依次 config→secrets→preflight→start→ready→create；失败路径停止 sidecar、分类、可恢复则服务窗口、否则 fatal；并发 bootstrap 只有一次；重试只在空闲时允许；旧 pid 的退出事件不清理新进程。
2. 失败；实现；通过。
3. main 装配：单实例、退出标志、SIGTERM 与托盘退出共用 `quit()`。
4. 提交。

### Task 8: 预载脚本与主窗口

Files: `internal/desktop/preload.go`, `windows.go`, `bindings.go`, `preload_test.go`, `windows_test.go`.

Interfaces: `buildPreload(dataDir string) string`；`ShellService.OpenExternalURL(url string) error`；`createMainWindow(port uint16, dataDir string) *mygo.Window`。

Steps:
1. 测试：预载 JSON 字符串转义（路径含引号/反斜杠/中文）；运行时字段齐全；`openExternalUrl` 映射到正确方法名；origin 字符串正确。
2. 失败；实现；通过。
3. 测试 `OpenExternalURL`：空、`javascript:`、`file:` 拒绝；`https://` 通过（用替身调用注入的 opener）。
4. 提交。

### Task 9: 托盘、菜单、Dock 与退出交互

Files: `internal/desktop/windows.go`, `i18n.go`, `quit.go`, `quit_test.go`.

Interfaces: `createTray(...)`；`quit()` 状态机；`setDockVisible(bool)`。

Steps:
1. 测试 i18n（zh/en 文案）；quit 状态机：请求退出→quitting 置位→stop 调用一次→窗口关闭放行；OnClose 在非退出时拦截；OnQuitCanceled 复位。
2. 失败；实现；通过。
3. 手动验证：点击托盘菜单项、Quit 退出、主窗口关闭隐藏、Dock 图标切换（macOS）。
4. 提交。

### Task 10: 服务管理窗口与协议

Files: `internal/desktop/service.go`, `service_test.go`.

Interfaces: `serviceHandler(...) http.HandlerFunc`；`serviceState(...) State`；`listListeningProcesses(port uint16) []PortProcess`。

Steps:
1. 测试：GET 页面 200 且 CSP 头存在；POST 无标记头 403，有则 200；`/api/state` 字段齐全；`/api/config` 0 拒绝；lsof 文本解析（含多进程、空）；PowerShell JSON 解析（单对象/数组/null）；2 秒缓存命中不重复执行。
2. 失败；实现；通过。
3. 用原型已验证的 `Untrusted` + 自定义协议组合手工复验页面加载与 fetch。
4. 提交。

### Task 11: 崩溃日志与错误对话框

Files: `internal/desktop/crashlog.go`, `crashlog_test.go`.

Interfaces: `persistCrashLog(dir string, detail string, logs []string) (string, error)`；`showFatal(diag Diagnosis, logPath string)`。

Steps:
1. 测试：文件名含 unix 时间戳；头部字段平台/架构/版本/时间齐全；空日志写 “no captured logs”；写入失败返回错误；对话框按钮索引映射（View Log=0，Exit=1）。
2. 失败；实现；通过。
3. 提交。

### Task 12: 更新器（在册，首版发布前完成）

Files: `internal/desktop/update.go`, `update_test.go`, `mygo.json`, `.gitignore`。

Steps:
1. 测试：`updatesEnabled` 在无公钥/开发模式为 false；检查调度只触发一次；确认启动在 bootstrap 成功后调用。
2. 失败；实现；通过。
3. 完成 4.7 节的 keygen 与 secret 配置；`mygo.json` 写入公钥与 `desktop-v` 前缀。
4. 手工端到端：本地测试 feed（`updates.url` 指向本地 HTTPS server 或临时 GitHub 仓库），验证签名通过、篡改签名拒绝、安装后重启版本更新、未确认启动回滚。
5. 提交。

### Task 13: 构建脚本与版本同步

Files: `desktop/mygo-app/scripts/*`, `package.json`, `mygo.json`.

Steps:
1. `sync-version.mjs` 从 VERSION 写 mygo.json；`check` 反向校验；测试脚本对不匹配返回非零。
2. `prepare-sidecar.mjs --target` 构建 sidecar 到 resources/<target>/；复用根仓库前端构建与版本门禁；测试脚本对未知 target 报错。
3. `smoke.mjs` 顺序：version→sidecar→shell build→go test；在 macOS 本地跑通，记录耗时。
4. 提交。

### Task 14: CI 与发布

Files: `.github/workflows/desktop-build.yml`, `desktop-release.yml`, 删除 `tauri-*.yml`.

Steps:
1. 新 build workflow：三平台只装 Go/bun/node + MyGo CLI；运行矩阵构建；产物断言。
2. PR 分支试跑，确认三平台绿；记录每个 job 耗时。
3. 新 release workflow：预建 draft -> 矩阵 `-upload` -> 校验附件与 SHA256 -> 发布；用测试 tag 走一遍 draft 流程（不发布）。
4. 提交。

### Task 15: 文档与旧工程清理

Files: `desktop/README.md`, 根 `README.md`, `docs/README.md`, `AGENTS.md`, `.gitignore`.

Steps:
1. 重写桌面 README：MyGo、构建命令、数据目录、更新策略、已知差异（托盘点击、产物列表、ad-hoc 签名）。
2. 根 README 的功能差异段落把“Tauri 桌面端”改为 MyGo；docs 索引加迁移计划链接。
3. AGENTS.md 第 8 节把 Tauri 措辞改为桌面壳层，保留 sidecar 约束；同时写明“桌面壳层是独立 Go module，不属于网关业务代码，JSON 使用 encoding/json；网关业务代码仍必须走 common.*”，避免后续误判。
4. 删除 `desktop/tauri-app`（先确认无引用）；清理 `.gitignore` 中的 Rust 条目，加入 mygo 产物与密钥。
5. 提交（删除与文档同一提交或分开，按仓库习惯）。

### Task 16: 父进程看门狗（在册，网关改动）

Files: `main.go` 或 `common/`、`service/desktop_watchdog.go`、测试、壳层 `internal/desktop/sidecar.go`。

Steps:
1. 壳层在 sidecar 环境里加入 `NEW_API_DESKTOP_PARENT_PID=<壳层 pid>`。
2. 测试：环境变量缺省不启动；父进程消失时触发正常关闭流程；父进程存活时不误触发；非法/过期 PID 不阻塞启动。
3. 实现 Unix `kill(ppid,0)`、Windows `OpenProcess`，每 2 秒检查一次；日志明确进入看门狗模式。
4. 端到端：强杀壳层后 sidecar 在 2 到 4 秒内退出且端口释放；正常退出路径不受影响。
5. 网关既有测试全绿后独立提交，单独评审。

## 8. 验证矩阵

| 场景 | 平台 | 方法 | 通过标准 |
| --- | --- | --- | --- |
| 首次启动 | macOS/Windows/Linux | 删除数据目录后启动 | 生成密钥/配置，窗口可见，服务管理不出现 |
| 老数据升级 | macOS | 用 Tauri 版本生成数据后换新壳 | 同一 SQLite 打开，登录态与渠道密钥可用 |
| 端口占用 | 三平台 | 先占 3000 再启动 | 打开服务管理，列出占用进程，改端口后重试成功 |
| 就绪失败 | 三平台 | 让 sidecar 启动即退出 | 错误对话框、View Log 可打开崩溃日志 |
| 单实例 | 三平台 | 启动两次 | 仅一个进程；第二次聚焦主窗口 |
| 关闭与退出 | 三平台 | 关闭窗口/托盘退出/注销 | 关闭仅隐藏；退出在 10 秒内完成且 sidecar 退出 |
| 强杀壳层 | 三平台 | kill -9 / 结束进程 | 无看门狗时记录残留；启用后 sidecar 自动退出 |
| OAuth | 三平台 | 登录/绑定 | 系统浏览器打开，handoff 完成，回调成功 |
| 服务页安全 | 三平台 | 页面尝试调用 Go 方法 | 被拒绝；fetch 同源接口正常 |
| 导航安全 | 三平台 | 页面内点击外链 | 不离开控制台，系统浏览器打开 |
| 更新 | macOS | 测试 feed 升一版 | 签名通过、增量下载、重启后新版本、ConfirmStart 生效 |
| 篡改更新 | macOS | 修改归档字节 | 安装拒绝，旧版本继续运行 |
| 构建 | CI 三平台 | desktop-build | 三平台产物齐全，体积在预算内 |

## 9. 风险与回滚

- 行为差异风险: 托盘点击模型、窗口位置记忆、Help 菜单。已在第 2 节列明；发布说明注明。
- 产物差异风险: 不再提供 AppImage 与 msi。若用户依赖，发布说明提供 tar.gz/install.sh 与 setup.exe 替代；必要时可后续补 AppImage 打包脚本（非 MyGo 内置）。
- Linux 运行要求: GTK 4.14+ 与 WebKitGTK 6.0（Ubuntu 24.04+），与 Wails 3 默认一致；22.04 用户需升级系统。发布说明必须写明。
- MyGo beta 风险: 源码与原型已验证；仍固定精确版本，升级走单独 PR 并重跑矩阵。
- 回滚: 保留 `desktop/tauri-app` 直到新壳完成一轮外部验证；发布 workflow 保留上一版安装包；数据目录不变，回退安装旧版本即可继续使用同一数据。

## 10. 已定案的决策

以下五项已确认，不再作为开放问题；实施时按此执行，若执行中发现新事实需要变更，另开记录并单独提交。

1. 签名更新在首版启用。按 4.7 节完成密钥生成与 secret 配置；密钥未就绪时首版发布阻塞，不提供“无更新”降级发布。
2. 接受托盘“点击展开菜单”，替代现有“左键切换窗口、右键菜单”。桌面 README 与发布说明记录该差异。
3. 接受产物集合变化：保留 dmg、setup.exe、deb、rpm、tar.gz（含 install.sh），去掉 AppImage 与 msi。发布说明写明替代安装方式。
4. 壳层作为独立 Go module（`desktop/mygo-app`），使用 `encoding/json`，不并入根 module，也不复用 `common.*`。仓库“统一走 common”的规则界定为网关业务代码；壳层只处理配置、密钥、状态与协议 JSON，配套单元测试。此解释写入 AGENTS.md 第 8 节的桌面端段落，避免后续误判。
5. 启用父进程看门狗（Task 16）。壳层默认传入父进程 PID；网关在该变量存在时启动 watchdog，父进程消失后走正常关闭流程。未设置变量时行为不变，改动单独提交。