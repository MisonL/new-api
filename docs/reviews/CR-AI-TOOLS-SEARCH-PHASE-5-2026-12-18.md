# CR-AI-TOOLS-SEARCH 阶段 5：付费 15 与模型内置 4 搜索后端适配器（2026-12-18）

方案依据：`docs/architecture/ai-tools-search-support-plan-v2.md`（v2.4）阶段 5、§3.9.1-§3.9.6 与验收条目 33/34/39。分支 `feat/ai-tools-search`（worktree `/Volumes/GLOWAY/code/new-api/ai-tools-search`）。

## 提交

| 提交 | 内容 |
|---|---|
| `9506d9492` | 阶段 5 付费 15 与模型内置 4 搜索后端适配器（6 文件，+3064/-29） |
| `fd42eef45` | 复核修复：凭据诊断、错误文案脱敏、hour 过滤与契约测试补强（11 文件，+237/-102） |

## 交付

### 付费 15 后端（`service/search/paid_backends.go`，1644 行）

`perplexity`、`deepseek_official`、`serpbase`、`serply`、`you`、`baidu`、`kimi`、`tinyfish`、`aliyun`、`zhihu_global`、`zhihu_site`、`zhipu`、`bocha`、`metaso`、`doubao`。逐后端的 URL、请求体字段、鉴权头、解析路径与时间映射按方案 §3.9.1 表实现；文件头注明 dsh-union-search v0.11.0（MIT）移植依据。

- `perplexity` 走独立 Search API（`POST https://api.perplexity.ai/search`，`search_type:"web"`），不调 `/chat/completions`；HTTP 200 且 body 带 truthy `error` 判业务错误；`date` 缺失用 `last_updated`。验收 39。
- `tinyfish` 双档：无 key `POST https://agent.tinyfish.ai/mcp` JSON-RPC `tools/call search` + `X-TinyFish-Access-Mode: keyless`；有 key `GET https://api.search.tinyfish.ai/?query=...` + `X-API-Key`。上游不支持条数，本地截到 `max_results`；配置了 key 却失败按失败分类处理，不静默降级匿名（测试断言 key 失败时 MCP 调用数为 0）。
- `kimi` 支持 `providers.kimi.base_url` 覆盖（国际站 `https://api.moonshot.ai/v1`），`appendAPIPath` 防重复拼接。
- `doubao` 请求头带 `X-Traffic-Tag: dsh-union-search`；HTTP 200 内的 `ResponseMetadata.Error` 按错误码分类（700901/10403 auth、10406/10407 quota、700429 transient+RateLimited、10500 transient），`Summary|Content|Snippet` 剥标签折叠空白后截 2000。
- `aliyun`、`zhihu_global`、`zhihu_site` 经既有 `callMCPToolWithHeaders` 调 MCP；`callMCPTool` 改为薄委托，`mcpEnvelope.Result` 新增 `StructuredContent`（tinyfish 优先 structuredContent、再回退 text 块，非 JSON 文本块跳过）。
- `baidu` 带 `X-Appbuilder-From: openclaw`，`search_filter.range.page_time` 的 `lt` 取明天 UTC；`serpbase` status 1001 判 ClassAuth；`zhipu` 默认 `search_engine: search_pro`、`metaso` 默认 `scope: webpage`，均可经 `providers.<id>` 覆盖。

### 模型内置 4 后端（`service/search/model_builtin.go`，439 行）

`openai`（`/responses` + `web_search` 工具，默认 `gpt-6-luna`）、`gemini`（`/interactions` + `google_search`，默认 `gemini-3.8-flash`）、`claude`（`/messages` + `web_search_20250305`，默认 `claude-sonnet-5-5`）、`grok`（`/responses` + `x_search`，默认 `grok-4.2`）。全部 EXPLICIT_ONLY：永不进入 `auto`/`multi`/`provider_order`；只解析 citations/sources，不填 `Answer`（各测试显式断言 `Answer == ""`）；`stripOpenaiTracking` 去除 `utm_source=openai`；表内超时 45s 并钳制。验收 33。

### 修复既有缺陷

首批 6 个适配器（anysearch/exa/tavily/keenable/firecrawl/parallel）在 `Search` 中硬编码 `ProviderConfig{CredentialEnv: credentialEnvOr(id)}`，忽略构建期 `providers.<id>.credential_env` 覆盖。本批次统一改为工厂保存 `cfg ProviderConfig`、运行时用 `lookupCredential(id, p.cfg)`（`api_backends.go` 7 个调用点替换），`TestCustomCredentialEnvIsHonored` 钉住 tavily 与 kimi 两例。

## 契约测试

`service/search/paid_backends_test.go`（22 个顶层测试）、`service/search/model_builtin_test.go`（7 个顶层测试）与复核回归 `service/search/phase5_regression_test.go`（4 个顶层测试），httptest 回环 + 包级 base URL 替换 + `t.Setenv` 注入密钥，逐后端断言请求方法/路径/鉴权头/请求体关键字段与解析结果，覆盖方案验收 33/34/39：

- 每后端独立用例，含时间过滤（perplexity `hour`、baidu 绝对区间、doubao 固定档与区间、zhipu/bocha 固定档）、错误分类（200 业务错误、429 Retry-After、code!=0、错误信封）与边界（`kimi` limit 20、`serply` num 10、`you` count 20、`zhipu`/`bocha` count 50、`doubao` Query 截 100、`aliyun`/`zhihu` query 截断）。
- `TestPaidAdaptersRequireCredential`：清空全部规范环境变量后 14 个带 key 的付费后端均返回 ClassAuth；`TestModelBuiltinMissingKeyReturnsAuthFailure` 对 4 个模型内置后端断言 ClassAuth。失败文案默认带缺失变量名（`CredentialEnvName(...) + " not configured"`），引擎测试路径同样返回该文案。
- `TestCustomCredentialEnvIsHonored`：7 个后端（anysearch/exa/tavily/keenable/firecrawl/parallel/kimi）表驱动，`BuildProvider` 带 `CredentialEnv` 覆盖时从自定义环境变量取值并真正发出请求。
- `provider_test.go` 更新：`TestKnownAndRegisteredProviderIDs` 对 29 个 id 全部断言 `IsProviderImplemented`。

## 独立复核与修复

只读子代理按方案 §3.9.1 表与 dsh-union-search v0.11.0 / Magpie v0.7.3 源码逐后端核对，主代理逐条复现后修复：

- P2 `MissingCredentialEnv` 只认规范环境变量名：`engine_tester.go` 改为读 `search_setting.providers.<id>` 并经 `providerConfigFrom` 构造 cfg，与链调用同源；`TestMissingCredentialEnvUsesProviderSetting` 钉住自定义 `credential_env` 已配置返回空、未配置返回自定义名。
- P2 上游响应体文案进入 `ProviderError.Message`（违反 §3.6/§3.9.3）：12 个 REST/MCP 路径与模型内置 4 后端的 200-body 错误改为 `backendPayloadFailure`（Message 只含 provider+类别+状态码），MCP JSON-RPC error 与 `isError` 文本块同样处理；新增 canary 回归 `TestBackendBodyErrorsDoNotExposeUpstreamText` / `TestMCPBodyErrorsDoNotExposeUpstreamText`（含引擎测试 JSON 序列化后仍不含 canary），并把 3 条钉住旧行为的断言改为 `NotContains`。
- P3 `time_range=hour` 链层判不可解析但 perplexity 仍应用：`parseTimeRange` 接受单值 `hour`（按相对 1 小时，固定档后端仍近似为 day），链层不再记 `ignored (unparseable)`；固定档同时补 `Duration`，使 exa/keenable/firecrawl/baidu/doubao 等精确后端在 `day/week/month/year` 下拿到正确的起点而不是“现在”；`TestSearchWithChainHourFilterIsApplied` 端到端断言首选跳过、note 与 perplexity `search_recency_filter=hour`。
- P3 契约测试假绿点：kimi `base_url` 与模型内置 `base_url`/`model` 改为经 `Search` 端到端断言（不再只测 `appendAPIPath`）；`credential_env` 扩为 7 后端表驱动。
- you 解析路径：方案表 `data.results.web[]` 中的 `data` 是 dsh 源码里的响应对象变量名（`lib/index.js:2652-2675`），实际 JSON 为顶层 `results.web[]`；已澄清方案表措辞，实现不改。
- 保留项：perplexity 可选 `search_type:"fast"`/`country`/`search_language_filter` 未暴露配置，本阶段只支持 `web` 与时间过滤；模型内置 200-body 错误归类为 `unknown`（仍按 `fallback_on` 回退）；两者按 P3 登记后续。

## 验证

Go 1.27.5 工具链，本机 worktree：

```
gofmt -l service/search/                 # 无输出
go vet ./service/search/                 # 退出 0
go test ./service/search/ -count=1       # ok，154 个顶层测试
go test ./service/search/ ./controller/ ./setting/operation_setting/ ./service/ -count=1   # 全 ok
go test -p 4 ./service/search ./controller ./setting/operation_setting ./service ./relay ./router ./middleware ./relay/channel/claude -count=1   # 8 包全 ok，退出 0
```

修复复核问题后重跑同一命令，8 包全 ok（search 1.0s、controller 21.7s、service 20.3s、relay 3.5s）。

## 集成验收（隔离环境，2026-12-18）

镜像从 clean commit `9b0c785d6` 重建（`scripts/build-docker-local.sh new-api-local:dev`，构建退出 0），容器 `new-api-dev-isolated-new-api-1` healthy，`/new-api --build-info` 的 commit 与 HEAD 一致；旧镜像保留为 `new-api-local:dev-phase4-319df54f1` 可回滚。SearXNG 容器 `new-api-search-searxng-1` healthy。

- **29 后端引擎测试**（`POST /api/option/search/test`，显式列出全部 id）：8 个 ok（searxng、bing、ddg、ddg_lite、keenable、firecrawl、parallel、tinyfish）；18 个带 key 后端按预期 fail 并返回准确的缺失变量名（14 个付费 + openai/gemini/claude/grok）；免 key 真实端点失败按分类处理：anysearch `quota status=402`、exa `invalid-response`、tavily `transient status=429`。验证了注册表 29 个 id、凭据诊断、失败分类与真实免 key egress。
- **通道 D 端到端**：临时开启 `search_setting.enabled` 与 `enable_search_api` 后，`POST /v1/search`（Bearer，SearXNG）返回 200，`provider=searxng`，3 条结果；计费四腿中用户腿实测 quota `-5000`、`used_quota +5000`、`request_count +1`（`web_search` 单价 10）。`time_range=hour` 请求 200（SearXNG 按 day 近似）；公开 `GET /v1/search/manual?topic=engines` 返回 404。测完恢复开关后 `/v1/search` 重新 404。
- **providers 校验**：`search_setting.providers` 写入 `perplexity.credential_env` 返回 success；未知字段 `bogus_field` 被拒绝（"后端 perplexity 不支持配置字段 bogus_field"）；`kimi.base_url` 含 userinfo 被拒绝（"base_url 不能包含用户名密码"）。
- **通道 B 边车**：真实 Claude Code 2.1.335 以隔离配置（`CLAUDE_CONFIG_DIR` 指向临时目录、`ANTHROPIC_BASE_URL` 指向隔离网关、专用 default 分组令牌）发起 WebSearch 任务，请求确实到达 `/v1/messages`，但隔离副本的可用 Anthropic 渠道对 `anthropic/claude-sonnet-5.5` 无渠道、对 `anthropic/claude-sonnet-5` 返回上游余额不足（403/503），模型回合无法完成，真实客户端全链路未跑通。改用与 Claude Code 边车同形状的请求直接验证：非流式 200，content 为 `server_tool_use` + `web_search_tool_result`（8 条结果）；流式 200，8 个 SSE 事件（`message_start`、2×`content_block_start`、`content_block_delta`、2×`content_block_stop`、`message_delta`、`message_stop`）。两次各计 5000：用户 quota `-10000`、`used_quota +10000`、`request_count +2`，渠道 `used_quota` 零增量，消费日志 type=2、`channel_id=0`、`other` 含 `ok_count`/`precharged`/`reconcile_required=false`。
- 验收使用隔离环境临时令牌（default 分组），测试后恢复 `providers`/`enabled`/`enable_search_api`/`enable_anthropic_sidecar` 到基线，临时令牌已软删，临时配置与日志文件已删除。
- 收尾验证（HEAD `42ff231f2`）：`go vet ./controller/ ./router/ ./middleware/ ./relay/ ./service/search/` 退出 0；`go test -p 4 ./controller ./model ./relay/common ./relay/helper ./service -count=1` 五包全 ok（controller 28.1s、model 16.9s、relay/common 0.1s、relay/helper 23.9s、service 24.1s）。

## 文档

- 新增 `docs/operations/search-backend.md`：29 后端清单、SearXNG 三态编排、provider/auto/multi 语义、时间映射、缓存与多租户边界、抓取/平台/视频、管理端测试与探测、合规风险、来源许可。手册文本以 `service/search/manual.go` 常量为唯一真相。
- `README.md` 功能差异新增「内置搜索」一节并链接运维文档；`docs/README.md` 入口表同步。

## 未覆盖边界

- 真实 Claude Code 完整对话链路（模型回合 + 边车）未跑通：隔离库副本的可用 Anthropic 渠道无该模型渠道或上游余额不足；边车协议形状已用同形状 HTTP 请求完成非流式与流式验收。
- 19 个适配器只做了契约级测试（httptest 回放），未持有真实付费 key 逐个联调真实上游；响应结构依据 dsh v0.11.0 与 Magpie v0.7.3 源码与各厂商公开文档实现。免 key 后端（searxng/bing/ddg/ddg_lite/keenable/firecrawl/parallel/tinyfish）已在隔离环境引擎测试中真实调用。
- 模型内置后端按次计搜索费（`billing_tool_name`），上游 token 成本由管理员承担；本轮未做真实计费链路联调（复用阶段 2 已验证的计费链路）。
- tinyfish 匿名 MCP 无 SLA；付费 key 与匿名档行为差异只在契约测试覆盖。
- 多副本部署时冷却与缓存按副本独立（阶段 1 已记录的多租户边界，未变）。

## 后续

- 生产升级与发布需用户明确授权后按仓库发布流程执行；本 CR 记录后不直接升级生产。
- `CHANGELOG.md` Unreleased 已记录内置搜索四通道与 29 后端（提交 `4ccc9a90c`，`make verify-versioning` 通过）；已随 v1.3.0 发布归档（见下方发布记录）。
- 2026-12-18 已推送 `origin/feat/ai-tools-search` 并开 PR #30（base `dev`，31 提交，208 文件 +35315/-18）。首轮 CI 的 `frontend-checks` 在 `web/default format`（prettier `format:check`）失败：三份搜索设置页文件（`search-settings.tsx`、`search-engine-tools.tsx`、`section-registry.tsx`）未按 prettier 格式化；`514b76f26` 仅做换行与 import 顺序重排，本地 `bun run format:check`、`lint`、`typecheck`、`bun run test`（352 pass）、`bun run build` 均通过。二轮 CI 全绿：go-tests、race-tests、shuffle-tests、frontend-checks、i18n-gate、operational-contracts、relaykit-gates、version-changelog、GitGuardian 及六个平台构建（Linux/macOS/Windows × amd64/arm64）全部 pass；CodeRabbit 与 Sourcery review 为 skipping。
- 可复用经验：`web/default` 的 CI 门禁除 `lint`/`typecheck`/`build` 外还跑 `bun run format:check`（prettier），推送前应在两个前端各跑一次 `format:check`，本地只跑 lint 三件套会漏。
- 2026-12-18 v1.3.0 已发布：发布提交 `26a29f381`（`VERSION` v1.3.0、CHANGELOG 归档），annotated tag `v1.3.0` 已推；`release.yml` 产出六平台二进制与校验和，`docker-build.yml` 产出 GHCR 多架构镜像，桌面 `desktop-v1.3.0` 六平台安装包已发布。PR #31（dev→main，merge commit `cd36a16aa`）合并前后 CI 全绿：40 项 pass、2 项 skipping（CodeRabbit/Sourcery）。
- PR #31 首轮 CodeQL 汇总项 fail，报告 8 条新告警（逐条核实均为误报，按 2026-12-16 判据 dismiss 并写明理由）：6 条 `go/uncontrolled-allocation-size`（`video.go:66/209`、`platform.go:258/307/670/722`，`make([]Result, 0, opt.MaxResults)` 的容量提示——`SearchVideos`/`SearchPlatform` 入口已钳到 `platformMaxResults=10`，`SearchWithChain` 入口已钳到 `MaxMaxResults=20`）、1 条 `go/allocation-size-overflow`（`fallback.go:848` 的 `len(targets)*opt.MaxResults`——targets 经过白名单去重、上界为管理员配置的启用引擎并集，MaxResults ≤ 20，64 位不会溢出）、1 条 `go/weak-sensitive-data-hashing`（`api_backends.go:965` 的 SHA-256 是 anysearch sticky 忽略表的进程内指纹，与 #44 同判据）。dismiss 后 CodeQL 转绿，PR 上其余 39 项检查无失败；合并后 main 侧 Push on main、Repo Gates、Build MyGo Desktop 均 success。
- 可复用经验：CodeQL `go/uncontrolled-allocation-size` 看不到跨函数钳制，`make` 容量提示也会被报；按「哈希是否用于口令/凭据、分配大小是否经钳制」两条判据核实后 dismiss 并写明证据即可，dismiss 后检查自动转绿，不需要重跑分析。
