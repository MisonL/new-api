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

## CodeQL 第二轮（2026-12-16）

首轮只收口 critical 与可判定的 SSRF。本轮把剩下的告警逐条过了一遍：能修的修在 `dev`，判据清楚的 dismiss，其余留着等 `main` 同步。

计数口径（2026-12-16，`gh api .../code-scanning/alerts`）：累计 44 条，首轮已 dismiss 4 条 SSRF，本轮开始时 `state=open` 为 40 条；本轮 dismiss 34 条，剩 6 条 open。

真实修复（在 `dev`）：

- `js/insecure-randomness`：部署创建弹窗的 Ollama 密钥原先在 `crypto.randomUUID` 不可用时降级到 `Math.random()`。改为新增 `helpers/deploymentKey.js` 只走 `crypto.getRandomValues`，取不到安全随机源就抛错；弹窗包装层报错并返回空串，提交环节再次拦截，不再静默下发弱密钥。回归测试 5 条，其中一条把 `Math.random` 换成抛错实现，用来证明降级路径真的被移除。
- `js/identity-replacement` ×2：`TieredPricingEditor` 里的 `f.var.replace('_', '_')` 是空操作，删掉；`scripts/changelog.test.mjs` 的 "Unreleased not first" 用例扰动也是 `replace(a, a)` 空操作，实际测的是"缺少 Unreleased 段"。改成真的把已发布段排到 Unreleased 之前，断言换成 `Unreleased section must be the first section`，并用探针确认两种文本各自报不同的错。
- `web/default` Web 预览 iframe：`src` 限制为 http(s)，sandbox 去掉 `allow-same-origin`（被预览站点拿到不透明源）。该组件在本仓库暂无调用方，属于顺手的纵深加固。

dismiss 34 条，判据写进告警评论：

| 类别 | 条数 | 判据 |
| --- | --- | --- |
| `go/weak-sensitive-data-hashing` | 4 | SHA-256 用于 Redis 验证码键、渠道路由身份指纹与 AWS SigV4 摘要，都不是口令/凭据哈希 |
| `go/allocation-size-overflow` / `go/uncontrolled-allocation-size` | 16 | 命中的是 `make` 的长度提示（`len(a)+len(b)`）或经 `clampSuggestionLimit` 钳制、配置常量约束的容量，不随请求无界增长 |
| `go/incorrect-integer-conversion` | 2 | `int64(int(id)) != id` 本身就是溢出守卫，命中即返回错误 |
| `js/clear-text-storage-of-sensitive-data` | 3（won't fix） | classic 会话架构把用户对象（含 bearer token）放 localStorage，与上游一致；改 httpOnly Cookie 要前后端一起动 |
| 同上 | 2 | 写入的是计费展示模式偏好与用户 id，不是凭据 |
| `js/incomplete-multi-character-sanitization` / `js/bad-tag-filter` / `js/xss-through-dom` | 7 | 汇聚点是 `<style>` 的 raw-text 上下文或 React 文本子节点，不是 HTML 解析；自定义清洗器与 DOMPurify 在数据流里，查询看不到 |

剩余 6 条 open 全部是"`dev` 已修、`main` 未同步"：`go/email-injection` ×2、`go/unsafe-quoting` ×1、`js/insecure-randomness` ×1、`js/identity-replacement` ×2。CodeQL 默认扫描按默认分支评估，`dev` 合回 `main` 后会自动关闭；本轮没有把它们标成已修复，避免把"已修但未落地"说成清零。

可复用经验：

- 这批 Go 告警几乎全是查询校准问题，判据只有两条：哈希有没有用在口令/凭据上，分配大小有没有经过钳制。按这两条走，能一次分清误报与真问题。
- `go/incorrect-integer-conversion` 会把显式溢出守卫读成不安全窄化，看到 `int64(int(x)) != x` 这种写法先别改。
- 测试里的 `replace(a, a)` 这类空操作扰动会让用例名与断言不符；发现后要用探针证明新旧文本报的错不同，才算修好。

## 残留

1. Windows GUI 真机交互验收仍延后；`desktop/tauri-app` 已在 2026-12-16 移除。
2. 桌面安装/更新/回滚演练：本次是首个桌面 release，没有旧版本可更新；下一次 `desktop-v` 发布时可验证。
3. `main` 仍在 `01d390321`，`dev` 已到 `e5932d50c`（main 独有 118、dev 独有 80）。发布从 `dev` 出 tag；是否合回 `main` 由发布分支策略决定。Dependabot 告警与 CodeQL 默认扫描按默认分支评估，因此 dev 上的修复要等 main 同步后才会在面板关闭。
4. CodeQL 剩 6 条 open 告警，全部是 dev 已修、main 未同步（见上一节）；另有 34 条已按判据 dismiss。