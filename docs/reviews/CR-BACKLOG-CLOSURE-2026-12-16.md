# CR: 依赖、安全告警与桌面发布收口（2026-12-16）

## 范围

处理 Windows GUI 真机验收之外的全部剩余 backlog：Dependabot 更新、仓库安全告警、桌面发布链路、低优先级加固。验证记录中的命令均在本轮执行。

## 依赖更新

- Go 模块：合入 Dependabot `go-minor-patch` 分组（27 个模块），`go mod tidy` 无额外差异。
- Bun 1.4.5 与 Alpine 3.25：`.bun-version`、两个前端 `packageManager`、Dockerfile 两个构建阶段与运行阶段同步。
- GitHub Actions：`docker/metadata-action` v6.2.0、`peakoss/anti-slop` 最新提交。
- Dependabot 版本更新改为 `target-branch: dev`；已合入的 9 个 PR 与后续 cookie 安全 PR 已关闭。

验证：

| 命令 | 结果 |
| --- | --- |
| `go test ./...` | 全部通过 |
| `go vet ./...` | exit 0 |
| `scripts/build-docker-local.sh new-api-local:deps-verify` | 构建成功；镜像内 `/new-api --build-info` 正常，运行层 Alpine 3.25.1、非 root |
| `node --test scripts/dockerfile-contract.test.mjs` | 19/19 通过 |
| `node --test scripts/version.test.mjs scripts/changelog.test.mjs` | 31/31 通过 |
| Repo Gates / MyGo 六目标构建 | 成功 |

## 安全告警

- 启用仓库 vulnerability alerts、Dependabot security updates、CodeQL default setup；首次扫描覆盖 actions/go/javascript/python/rust。
- 修复 `go/email-injection`：邮件收件人、发件人与系统名拒绝 CR/LF。
- 修复 `go/unsafe-quoting`：密码重置链接对邮箱与令牌做 `url.QueryEscape`，HTML 中做 `html.EscapeString`。
- 4 个 `go/request-forgery` 告警经复核后 dismiss：下载路径已有 `ValidateURLWithFetchSetting` + `WithSSRFValidation`，其余目标来自管理员配置的渠道/同步/发现端点。
- 桌面启动就绪探针增加每次启动的实例 token 校验（`NEW_API_DESKTOP_INSTANCE_TOKEN`），关闭端口被本机其他进程抢占的 TOCTOU 窗口。
- `glib` 告警随 `desktop/tauri-app` 移除而失效，不再需要单独升级 gtk-rs。

## 桌面发布

- `desktop-release.yml` 增加 `desktop-v*` tag 推送触发，标签输入回退到 `ref_name`；不再依赖默认分支注册 `workflow_dispatch`。
- `desktop-v1.2.1` 指向 `2f85085e3`，draft 构建全部六平台后发布为正式 release，共 23 个资产；网关 `latest` 仍为 `v1.2.1`。
- 六个平台的 `update-<target>.json` 均用仓库公钥验证 Ed25519 `signature` 与 `signature2`，归档 SHA-256 与 `SHA256SUMS` 全部匹配。
- 从包内提取的 darwin/amd64 sidecar 实际启动，`/api/status` 返回 200，SIGTERM 正常退出；构建信息指向 `2f85085e3`。
- macOS 应用 `codesign --verify --deep --strict` 通过（adhoc）。

## Tauri 移除（2026-12-16）

- 删除 `desktop/tauri-app` 全部 51 个受控文件及未跟踪构建产物，桌面端只保留 `desktop/mygo-app`。
- 版本清单改为必选 MyGo 的 `mygo.json` 与 `package.json`；版本测试、Dockerfile 契约测试、Dependabot、`.dockerignore` 与 CI 注释同步清理。
- 附带修复 `relay/helper` 心跳测试的既有竞态：心跳参数在连接建立时快照，关闭测试清理与 pong handler 的并发读写。

## 残留

1. Windows GUI 真机交互验收仍延后；`desktop/tauri-app` 已在 2026-12-16 移除。
2. 桌面安装/更新/回滚演练：本次是首个桌面 release，没有旧版本可更新；下一次 `desktop-v` 发布时可验证。
3. `main` 仍在 `01d390321`，`dev` 在 `097a41a3a`（main 独有 118、dev 独有 78）。发布从 `dev` 出 tag；是否合回 `main` 由发布分支策略决定。Dependabot 告警与 CodeQL 默认扫描按默认分支评估，因此 dev 上的修复要等 main 同步后才会在面板关闭。
4. CodeQL 其余 high 告警未逐条处理，本轮只收口 critical 与可判定的 SSRF。