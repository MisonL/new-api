# CR-AI-TOOLS-SEARCH 阶段 2/3 交付、阶段 4 流式计数与前端设置页（2026-12-18）

方案依据：`docs/architecture/ai-tools-search-support-plan-v2.md`（v2.4）阶段 2、3、4 与 §3.5 流式计数缺口。分支 `feat/ai-tools-search`（worktree `/Volumes/GLOWAY/code/new-api/ai-tools-search`）。

## 提交

| 提交 | 内容 |
|---|---|
| `af9363677` | 阶段 2 通道 A 三组显式端点（Kimi/Codex/CCR） |
| `42dd9a747` | 阶段 3 Claude web_search 边车仿真（通道 B） |
| `79d93c688` | 阶段 4 流式 `server_tool_use.web_search_requests` 计数补齐 |
| `319df54f1` | 阶段 4 web/default 搜索设置页（表单/引擎测试/探测/禁用入口） |

## 阶段 2 通道 A（af9363677）

- `/coding/v1/search|fetch`（`enable_coding_endpoints`）：`search_mode` 未知忽略并记 `LogInfo`；`text_query` 必填；fetch 输出 `text/markdown; charset=utf-8`，正文 Markdown 回退纯文本。
- `/v1/alpha/search`（`enable_codex_standalone`）：`commands` 为按命令名索引的对象；`search_query` 上限 4、q 空 400、未知命令 501；逐条 `SearchWithChain`，首次失败停止并返回含 `search_query #N`、`okCount==0` 全额退款 502；部分成功按 `okCount` 结算不退款（M2）。
- `/v1/code/sessions/:sessionId/worker/web-search|web-fetch`（`enable_worker_endpoints`）：业务失败 HTTP 200 + `error:{error_type,error_message}`，`error_type` 取 `ProviderError.Class`（`-`→`_`）并校验 `^\w{1,64}$`、非法回退 `search_error`；`search_profile` 忽略记日志；sessionId 不入日志。
- 公共前置 `prepareSearchEndpoint(c, gate, count)`：总开关 `enabled` 优先，404 JSON；`UsingGroup=="auto"` 400（通道 A/D 不挂 Distribute，方案 §3.5 定案）；价格快照 + `ComputeSearchQuota(count)` + `ReserveSearchQuota`。
- `TokenAuth` 的 `x-api-key` 映射扩展到 `/v1/code/sessions/*/worker/*`（仅 CCR 路径，`/coding/v1/*` 仍只认 Authorization，有测试钉住不扩大）；`/coding` 加入 `isRelayNotFoundPath`。

## 阶段 3 Claude 边车（42dd9a747）

- `relay/claude_search_sidecar.go`：三条件识别（单 `web_search*` 工具 + `tool_choice.type=tool` 且 name 一致 + 单条 user 消息前缀 `Perform a web search for the query:`），不依赖 system 提示词。
- 钩子位于 `controller/relay.go` 重试循环内、`IsStream` 恢复之后、模型预扣与 `addUsedChannel` 之前：成功返回 nil（无 use_channel、无渠道 used_quota、无上游请求），失败 `break` 返回带 `SkipRetry` 的 `NewAPIError`（非 ChannelError），由控制器 `writeRelayErrorResponse` 统一写 502 Claude 错误信封（未写帧）或补单个错误帧（已写帧）——边车绝不自己写错误体。
- 计费：自建可退款会话；`ReserveSearchQuota` → 搜索 → 写响应并 Flush 成功 → `SettleSearchQuota` 四腿（`RequestedCount=1, OkCount=1`）；仅 Provider 阶段失败（搜索失败、客户端中断、响应写出失败）退款。付费价断言：`web_search=10`、`QuotaPerUnit=500000` 时预扣=实收 5000，用户余额 100000→95000、request_count+1、日志一行、渠道零增量。
- 半开探针：命中后 `ReleaseChannelHealthProbe`；反向验证去掉该调用后，控制器 finalize 的 `MarkChannelHealthProbeSuccess` 会把状态清成 healthy，测试变红。
- `unmatched_tool_policy`：原生三渠道（Anthropic/AWS/Vertex）透传；其余默认 reject 400（文案注明边车形态）；strip 剥离 `tools`/`tool_choice` 后透传（`relay/claude_tool_rejection_test.go`）。
- SSE 事件序列 8 帧逐事件断言：`server_tool_use.id == web_search_tool_result.tool_use_id`、`input_json_delta.partial_json` 含字面键 `query`、无 `encrypted_content`。

## 阶段 4 流式计数（79d93c688）

- `HandleStreamResponseData` 在两条格式分支之前读 `usage.server_tool_use.web_search_requests`（message_delta.usage 与 message_start.message.usage 取较大值不累加），写 `claude_web_search_requests`；Claude 透传、OpenAI 转换与 AWS Bedrock 流式共用该函数，计费消费点 `service/text_quota.go:153`。反向验证：去掉消费块后测试红（实际 0，期望 2）。

## 阶段 4 前端设置页（319df54f1）

- 模型设置区新增「Search Backend」分区（`models/section-registry.tsx`）：`SearchSettings` 表单覆盖 33 个 `search_setting.*` 键——11 个开关、12 个文本（列表字段以逗号/换行拆分后按 JSON 数组写回）、7 个数字（zod `coerce` + 范围）、`unmatched_tool_policy` 枚举、`providers` JSON 对象（带 refine 校验）；沿用 `useSettingsForm`/`useUpdateOption` 单键 PUT，脏标记与保存/重置与既有分区一致。
- 引擎诊断区 `SearchEngineTools`：引擎测试调 `POST /api/option/search/test`（130s 超时），失败引擎默认勾选，可一次性写入 `disabled_providers`；SearXNG 实例探测调 `POST /api/option/search/probe`，可把可达实例一键写入 `providers.searxng.endpoint`（无 mode 补 `local`）；引擎手册读 `GET /api/option/search/manual?topic=engines`。测试/探测不产生搜索计费记录、绕过搜索限流（后端既有语义，界面以 Alert 说明）。
- `types.ts` 补 33 个键与 `SearchEngineTestRequest/Result/Response`、`SearchProbeResult/Response`、`SearchManualResponse`；`models/index.tsx` 与 `models/components/drawers/model-mutate-drawer.tsx` 的 `ModelSettings` 字面量补默认值（`provider_order` 等数组键用 JSON 字符串形式）。
- i18n：en/zh 各补 90 条（含动态字段 label/description），fr/ja/ru/vi 各补 30 条字面量翻译；两条门禁（默认覆盖度 + 翻译完整性）通过。`bun run i18n:sync` 只生成 `_reports/*.untranslated.json` 本地报告，按既有惯例不提交、已清理。

## 验证

命令与结果（本机 worktree，Go 1.27.5 工具链）：

```
go vet ./controller/ ./router/ ./middleware/ ./relay/          # 退出 0
go test ./controller/ ./router/ ./middleware/ ./service/search/ ./relay/common/ ./common/ ./setting/operation_setting/ -count=1   # 全 ok
go test ./relay/ ./controller/ ./middleware/ ./router/ ./service/search/ -count=1   # 全 ok（含边车）
go test ./relay/channel/claude/ -count=1                       # ok
```

前端（web/default，bun）：

```
bun run lint                                   # 0 error / 0 warning
bun run typecheck                              # tsc -b 通过
bun run build                                  # rsbuild + Safari 兼容检查通过
node ../scripts/i18nDefaultCoverageGate.mjs    # 4320 字面量键 × 6 语言，通过
node scripts/i18nTranslationCompletenessGate.mjs   # 通过（web 目录）
```

覆盖的验收条目（方案 §5 清单）：1-9、10（unmatched 分流）、11（非流式边车）、12（客户端中断）、13（结算失败注入，service 层已有测试）、19（Codex 部分成功）、20（跨配置校验，已有）、28/35/36 已在阶段 1b。

## 阶段 4 浏览器端到端实测

环境：dev-isolated compose（容器 `new-api-dev-isolated-new-api-1`，镜像 `new-api-local:dev` 由 `319df54f1` 构建，`--build-info` 核对一致）；`web/default` 以 `VITE_REACT_APP_SERVER_URL=http://127.0.0.1:3001 bun run dev --port 5176` 启动；ego-browser 登录 `codex-ui-real-admin`（专用自动化账号，密码为隔离环境内临时重置值，未写入仓库）。

- 页面渲染：`/system-settings/models/search` 在「模型」侧边栏下出现「搜索后端」入口；33 个字段、providers JSON 文本域、引擎诊断区完整渲染；注入 `window.__uiErrs` 收集器（window error / unhandledrejection / console.error 包装）全程为空；中文文案完整。
- 引擎测试：「测试全部已启用引擎」在 endpoint 未配置时结果表 `searxng fail unknown`（提示 local 模式缺少 endpoint，符合预期）；写入 `providers.searxng.endpoint=http://host.docker.internal:8888` 后复测 `searxng ok Hello World - 維基百科... 测试`；引擎手册接口返回 `Currently enabled: searxng. Modes: multi (parallel merge), auto (...) ...`。
- SearXNG 探测：首次探测 `http://host.docker.internal:8888` 报「不可达 0ms」且无 hint；容器内 `getent`/`wget` 证明网络可达——根因是 `fetch_setting.allowed_ports` 默认 `["80","443","8080","8443"]` 不含 8888，探测走 `ssrfGuardedTransport` 被端口白名单拦下。隔离环境 PUT `/api/option/` 加 `"8888"` 后探测 `ok=true, latency 435ms, status 200, results 20`；「设为首选」写入 `providers.searxng.endpoint` 并补 `searxng_mode: local`，reload 后表单正确回显。
- 保存链路：`max_results` 8→10 出现「您有未保存的更改」→ `form.requestSubmit()` 真实提交 → 观测 `PUT /api/option/`（`{"key":"search_setting.max_results","value":10}`）200 → 选项重取 200 → toast「设置更新成功」→ reload 持久化为 10（随后改回 8）。
- 暗色主题：`html.dark` 下设置页截图正常（背景 `oklch(0.255 0.017 265)`）。
- 移动端 375×812：`scrollWidth=375` 与视口等宽（无横向溢出），字段宽 327、左边距 16，渲染字段值正常，无 JS 错误。mobile 仿真下 ego 默认截图管线 `Page.captureScreenshot` 15s 超时，`raw: true` 绕过成功取得 375×812 截图。

## 未覆盖 / 留待后续

- 真实 Claude Code / Codex / Kimi 客户端抓包实测（方案 §6 第 1-3、15 条）：需真实客户端与真实 key，未在本轮离线环境执行；字段名依据仍为二进制字符串池证据。
- `ModelRequestRateLimit` 下边车占用模型请求额度的真实计数观测（方案阶段 3 清单）：需启用限流的运行环境实测，文档口径已按「接受该副作用」写入。
- 引擎诊断对真实外部付费引擎（阶段 5 适配器）的联调验收留待阶段 5 完成后执行。
- 通道 B 边车命中时的 `unmatched_tool_policy=strip` 对原生渠道不生效（原生渠道先走透传分支）——按方案语义（strip 仅非原生渠道）为预期行为。

## 可复用经验

- 同一 `httptest.ResponseRecorder` 只能写一次状态码：多请求断言要拆子测试或各自 setup，否则第二次写入的 413 会被吞成 200 假象。
- `splitTokenKey` 以 `-` 分段：测试 token key 不能含连字符（否则 `WHERE key = "ccr"` 查无此行）。
- middleware 限流测试的 limiter 在路由构造时固化：验证关闭语义必须重建 router，不能中途改开关。
- 递归/组装型 `gzip` 请求在 handler 前经过 `DecompressRequestMiddleware`（引擎级 `router.Use`），64KB 上限因此作用于解压后大小；测试可用 `gin.New()+engine.Use` 复现。
- 半开探针可由 `service.ObserveChannelHealthFailure` + `miniredis.FastForward` + `EvaluateChannelHealthSelection` 在测试内完整驱动，无需内部状态构造。
- 浏览器自动化提交表单：经 React fiber 找到的 RHF 实例上 `handleSubmit()` 是工厂函数（只返回提交函数，不触发提交），真实提交用 `form.requestSubmit()` 或点按钮；`page.fill` 默认追加不覆盖，number input 必须 `clearFirst: true`。
- ego-browser 看 console 错误：`page.events()` 不含 consoleAPICalled，用 `Page.addScriptToEvaluateOnNewDocument` 注入 `window.__uiErrs` 收集器（sticky 跨 reload）。mobile 仿真下默认截图管线 15s 超时，加 `raw: true` 可成功。
- 探测接口对任意 URL 都「不可达 0ms」且无 hint 时，先查 SSRF 端口白名单（`fetch_setting.allowed_ports`），再查网络。
