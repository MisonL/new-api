# 内置搜索支持：实施交接报告

> **读者**：接手实施本方案的 agent。本文件是"从哪里开始、按什么顺序、踩哪些坑"的作业单；**完整设计与论证在执行依据文档里，本文件不重复，只指路并标出易错点**。
>
> **权威来源（按优先级）**：
> 1. `docs/architecture/ai-tools-search-support-plan-v2.md`（v2.4，2026-12-16/17 复核修订 + 多后端与全量移植 + Magpie 选择性吸收）——**执行依据**，含 §0 修正表 C1-C10、§0.1 R1-R16、§0.2 第 3 轮 R17-R23、§0.3 决策 M1-M17、§3.3 通道 D 网关原生 API、§3.9 多后端/平台/视频/抓取/缓存/手册与引擎测试、详细设计与验收。
> 2. `docs/reviews/CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-12-16.md`——2026-12-16/17 多路独立复核（3 Orca Codex + 4 只读子代理）的结论、分级与证据。
> 3. `docs/reviews/CR-DSH-UNION-SEARCH-RESEARCH-2026-12-17.md`——dsh-union-search v0.11.0 调研、本机免 key 端点实测与全量移植决定（§7）。
> 4. `docs/reviews/CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-10-10.md`——2026-10-10 三轮复核。
> 5. `docs/architecture/ai-tools-search-support-plan.md`（1040 行）——初稿，**已被取代，只作调研记录，不得据其实现**；其旧协议、旧计费、旧安全结论均已被 v2.1/v2.2/v2.3 推翻；"任务 N"编号沿用它的任务分解。
>
> **基线**：分支 `dev`。2026-12-17 最新采样 HEAD `968d1fee3`（与 `origin/dev` 同点；`a6c1a0dba..968d1fee3` 仅改 `model/channel_satisfy_test.go`，不影响本方案源码锚点；浅克隆，`52d63c24e`/`4359f2b43`/`c12e4302e` 不可达，不要再引用）。生产与隔离容器实跑 `v1.2.1` / `bce3ba8f5`（2026-12-14）。relaykit 阶段 1 未落地（无 `relaykit/`）。实施时以当时的 `git rev-parse HEAD` 为准并记录。上游固定引用 `789c97019`。

---

## 0. 一句话任务

让 Claude Code、Codex、Kimi、Grok、omp、dsh 的内置联网搜索经本网关正常工作并纳入按次计费。做法是**网关自建搜索后端（默认 SearXNG，v2.4 扩展为 29 个后端的注册表 + 显式回退链 + 网关原生 `/v1/search*` 端点）**，分四条通道落地：A=显式 JSON 端点、B=Claude 边车本地仿真、C=协议透传保持不变（流式搜索计数的计费观测在阶段 4 补齐）、D=网关原生搜索 API（承载 dsh 插件的平台/视频/抓取/显式 engine/timeRange 能力）。详细设计见 v2.4 §2/§3，多后端与全量移植见 §3.9。

**本方案不吸收**上游 `/v1/alpha/search` 的实现（纯渠道透传，见 v2.4 C1）。

---

## 1. 前置条件（阶段 0）

1. **起 SearXNG**：Docker，`settings.yml` 打开 `search.formats: [html, json]`，暴露 `127.0.0.1:8888`。验收：`curl 'http://127.0.0.1:8888/search?q=test&format=json'` 返回带 `results` 的 JSON。
2. 隔离开发环境（AGENTS §7）：`deploy/compose/dev-isolated.yml` + `deploy/env/dev-isolated.env`，独立容器/PG/Redis/端口/密钥。
3. **本机当前状态（2026-12-16/17）**：未运行 SearXNG（8888 无监听），未发现 Tavily/Serper/Brave/SearXNG 专用环境变量；`~/.kimi/config.json` 与 `~/.kimi-code/config.toml` 已有 `services.moonshot_search`/`moonshot_fetch` 配置（指向 api.kimi.com，api_key 是 new-api token，值不回显）。阶段 0 仍需从零起后端。
4. **多后端前置（v2.2/v2.3/v2.4，阶段 1b 起）**：默认只启用 `searxng`；免 key 后端（anysearch/exa/tavily/keenable/firecrawl/parallel/tinyfish）需要管理员把 id 写进 `provider_order` 或 `explicit_engine_allowlist`（请求显式选择时）才会被调用。密钥只从环境变量读，规范名见 v2.4 §3.9.4（首批 `ANYSEARCH_API_KEY`、`EXA_API_KEY`、`TAVILY_API_KEY`、`KEENABLE_API_KEY`、`FIRECRAWL_API_KEY`、`PARALLEL_API_KEY`；付费 15 个与模型内置 4 个见同节）；不写进 DB、日志或仓库。按域 Cookie 表同样只从 `fetch_cookie_map_env` 指定的环境变量读（v2.4 §3.9.9）。
5. **免费 Bing/DDG 实测（2026-12-17 本机出口）**：Bing HTML 返回 0 结果/无关结果（RSS 也无关且有非商业用途限制），DDG HTML 202 反爬；Tavily/Firecrawl/AnySearch/Exa/Keenable/Parallel 免 key 端点均 200。结论：Bing/DDG 只作可选后端且默认不启用，阶段 1 验收须从目标出口复测。
6. **全量移植范围（v2.3/v2.4）**：29 个引擎（首批 10 + 付费 15 + 模型内置 4 显式专用；v2.4 按 M17 增补 `tinyfish` 并改 `perplexity`/`kimi`）、auto/multi、缓存（按用户隔离、默认关闭）、snippet 清洗、SearXNG 三态、平台 10 个、视频搜索、advance_fetch 全量、手册与管理端引擎测试。实现顺序见 §2，但验收不可省略。

---

## 2. 实现顺序与验收

严格按 v2.4 §5 的阶段表推进。每阶段独立提交、独立验收。`search_setting.enabled` 是总开关：为 false 时三类通道 A 端点、通道 D `/v1/search*` 与边车钩子全部不生效；仅 `enabled=true` 时才看各 `enable_*` 分开关。执行阶段 3 前必须用真实 Claude Code 抓包确认边车三条件仍成立（2.1.335/2.1.346 的值级参数不可静态读出）。

| 阶段 | 交付 | 关键验收 |
|---|---|---|
| 0 | SearXNG 编排 | 见上方 curl |
| 1 | `setting/operation_setting/search.go`、`service/search/`（Provider 注册表 + SearXNG 三态 + 首批中的 `searxng`/`bing` 两个适配器；其余 8 个首批后端在 1b + 回退链/失败分类/冷却 + auto/multi + 缓存 + snippet 清洗）、`service/search_billing.go`、`HasToolPrice` | 单测绿：Provider 故障/超时**上抛不吞**、Search/Fetch 超限**拒绝**（非截断）、计费公式精确、**四条腿（资金/令牌/统计/日志）各断言**、未知 `provider` 显式失败、无价格键显式失败；**Bing fixture 解析与无关结果判 0；回退分类/冷却/总预算；未列出后端零请求；默认仅 searxng；SearXNG 三态；auto/multi；缓存与 snippet 清洗** |
| 1b | 通道 D 网关原生 API（`/v1/search*`）+ `advance_fetch` 全量 + 平台 10 个 + 视频搜索 + 手册 + 管理端引擎测试（`/api/option/search/test`） | v2.4 §5 清单 25-28、35-36、38（29-32、40 属阶段 1，33-34、39 属阶段 5）：抓取 golden/字符集/挑战页/5 跳/Cookie 环境变量/allow_private；平台与视频 fixture；原生端点鉴权/限流/64KB/计费；管理端测试/探测不计费 |
| 2 | 三组显式端点（`/coding/v1/*`、`/v1/alpha/search`、`/v1/code/sessions/*/worker/*`） | 逐端点清单见 v2.4 §5（含 fetch、字符集/挑战页、64KB 边界、限流开关、SSRF 关闭拒绝、userinfo 拒绝、错误体不回显、auto 组 400、余额不足 403、消费日志） |
| 3 | 边车仿真（`relay/claude_search_sidecar.go` + `controller/relay.go` 钩子） | golden SSE 逐事件断言 + 真实 Claude Code 实测；**预扣=实收、`use_channel` 不含该渠道、渠道 used_quota 未增、半开探针释放、消费日志与用户统计各一行、Provider 失败 SkipRetry 不重试、ModelRequestRateLimit 计数观测** |
| 4 | 流式搜索计数补齐（Claude 与 AWS 两条流式路径）+ 前端设置页（全部配置 + 引擎测试/探测按钮 + 引擎状态/禁用入口） | 流式计数有账；设置页可存取（亮/暗主题），多后端/缓存/抓取/平台表与校验错误展示；测试/探测按钮调用管理端接口；`/union-search-engine` 式状态/禁用入口与测试后用户确认写 `disabled_providers` 可用 |
| 5 | 付费 15 个 + 模型内置 4 个后端 + 文档 + 集成验收 + 发布 | 全部适配器契约测试与验收清单全绿；CR 全绿后升级生产 |

文件清单见 v2.4 §4（新增/修改两栏，含 `controller/relay.go`、`controller/search_native.go`、`controller/search_admin.go`、`relay/claude_tool_rejection.go`、`router/web-router_test.go`、前端入口与 locale、compose/settings、运维文档、README；`service/search` 含 29 个后端适配器、平台/视频/抓取/缓存/清洗/手册与测试）。

---

## 3. 必读实现陷阱（每条都有代码出处；忽略即出错账或功能不工作）

### 3.1 计费（P0，最容易出错）

- **边车拦截点在控制器，不在 `ClaudeHelper`**：控制器在调用 `ClaudeHelper`（`controller/relay.go:354`）之前已执行 `addUsedChannel`（`:349`），在 `ClaudeHelper` 里返回无法满足"未发上游不进 `use_channel`"。钩子插在重试循环内、`relayInfo.IsStream` 还原（`:328`）之后、预扣块（`:330-344`）之前，见 v2.4 §3.4。主计价 `ModelPriceHelper` 已在 `:253` 执行，命中后只没有模型**预扣**；未定价模型在钩子前 400、边车不可用。边车按 §3.5 自建计费会话。
- **结算不是只调 `SettleBilling`**：统一走 `service/search_billing.go`；准入冻结价格、QuotaPerUnit、groupRatio，`ComputeSearchQuota(snapshot,count)` 返回额度而非次数。正金额设置 `ForcePreConsume=true` 再预扣，实际 reservedQuota 取会话 `GetPreConsumedQuota()`；显式免费不建资金会话，但成功仍统计并记额度 0 日志。结算按 `SettleSearchQuota(reservedQuota,actualQuota,requestedCount,okCount)`，先调用 `SettleBilling(actualQuota)`，再按会话状态确定 charged，再写用户统计与消费日志；不加渠道腿，不进入无会话 `PostConsumeQuota` 回退。只有执行/响应阶段失败才可退款，退款异步，断言先等排空。
- **部分提交与对账**：结算错误不能统一理解为全额预扣仍在。`Billing.IsSettled()==true` 时 charged 取 `SettledQuota()`，包括资金已提交、令牌调整失败；未结算时暂按实际预扣记并标 `quota_provisional=true`。任一结算错误均记 `reconcile_required`、`settled_token_quota`/`token_leg_settled` 与持久化错误日志，不声称四腿原子提交（`service/billing_session.go:72-158,374-394`）。
- **`RecordUsageStats` 不能直接用**：它会连渠道 `used_quota` 一起加（`service/billing.go:37-48`），本地搜索未发上游，只加用户腿。
- **`billing_tool_name` 存在性**：`GetToolPriceForModel` 对"键不存在"与"显式免费"都返回 0（`setting/operation_setting/tools.go:151-172`）。加 `HasToolPrice`；联动校验不能只放 `validateOptionValue`（看不到同批候选值）——在 `optionWriteMutex` 内写库前用"候选合并快照"校验（单键与批量都走，`model/option.go:236-243,271-286`），启动 `LoadFromDB` 做存量诊断；**运行时无价格键显式失败**，不按 0 免费。
- **`groupRatio` 完整口径在 `relay/helper/price.go:39-65`**（含 `auto_group` 与 `GetGroupGroupRatio`）。通道 A 不挂 `Distribute`，`UsingGroup` 可能是字面 `auto`（`middleware/auth.go:541-561`）——**`auto` 显式 400**，不按未解析值计费。
- **额度不足返回 403 + `ErrorCodeInsufficientUserQuota`**（`service/billing_session.go:509,516,691,697`）。402 仍存在于 `relay/channel/openai/relay-openai.go:384`（上游错误帧映射），不要写"全仓无 402"。
- **边车失败必须 `SkipRetry` 且不是 `ChannelError`**：默认重试范围 100-199 + 300-599（`setting/operation_setting/status_code_ranges.go:38-42`），普通 502 会触发渠道重试、重复执行搜索并把搜索故障记成渠道错误。
- **边车绝不自己写错误帧/错误体**：控制器最外层 defer 在 `newAPIError != nil` 时调 `writeRelayErrorResponse`（`controller/relay.go:169-180,575-657`），Claude 未写帧回 JSON 信封、已写帧补一个 `ClaudeErrorEvent`。边车自己写再返回错误会双写。
- **结算状态机**：单查询执行或响应写失败/取消时退款；响应写完进入结算后不再 Refund 或重试搜索，错误只进入对账记录。Codex 部分成功时先写失败信封，仍结算此前成功的查询；整个响应写出失败或客户端取消时退款整笔。结算与统计/日志的额度按冻结价格快照换算，不按查询次数直接传。
- **Codex 多查询部分成功**：逐条执行、按成功服务的查询数结算（`Reserve(ComputeSearchQuota(snapshot, n))` → `Settle(ComputeSearchQuota(snapshot, okCount))`，差额自动退回；不得把次数直接当额度传）；0 成功才退款；失败返回错误并记失败序号。`request_count` 进入结算阶段时按 HTTP 请求 +1（全失败退款不计数），`used_quota` 与日志金额按成功查询数（部分成功且结算失败按 charged），消费日志按 HTTP 请求一行。
- **计费单位 = 每个客户端查询成功服务一次（M2）**：`/v1/alpha/search` 每个 `search_query` 计 1 次（上限 4），Kimi/CCR/边车各 1 次；通道 D 每个成功请求 1 次（manual 不计费）；**回退链内部换后端、transient 重试、冷却跳过不重复计费**；全部后端失败退款不收费。`provider=multi` 与缓存命中仍按查询计 1 次。
- **免费模型**：钩子在模型预扣之前（`ModelPriceHelper` 已执行），免费模型照收搜索费，不走无会话回退路径；未定价模型在钩子前 400。

### 3.2 中间件与路由

- **`SearchEndpointRateLimit()` 必须紧随 `TokenAuth()`**（新端点独立 mark `SW`；既有后台 `SearchRateLimit()` 是 `SR`，两者不共享预算）：`middleware/rate-limit.go:333-360` 对 `id==0` 直接 401；`SEARCH_RATE_LIMIT_ENABLE=false` 时该中间件直接放行（`common/init.go:150-152`），验收要覆盖关闭语义，并断言 `/api/token/search` 与 `/v1/search` 计数互不消耗。
- **`x-api-key` 映射只在 path 含 `/v1/messages` 或 `/v1/models` 时生效**（`middleware/auth.go:456-462`）：CCR 端点用 Anthropic 风格 key 会 401，**必须扩展该判断并把 `middleware/auth.go` 计入改动面**。
- **`SetSearchRouter` 必须在 `SetRelayRouter`（`router/main.go:18`）之后、`SetWebRouter`（`:26`）之前调用**：gin 注册时快照 handlers，engine 级中间件只作用于其后注册的路由。
- **`/coding` 前缀必须加入 `router/web-router.go:113-118` 的 `isRelayNotFoundPath`**（并补 `router/web-router_test.go`）。否则打错路径返回 200 HTML。**仅对 `FRONTEND_BASE_URL` 为空的 SPA 兜底部署生效**；非 master 节点配置非空 `FRONTEND_BASE_URL` 时 `NoRoute` 是 301（`router/main.go:29-32`），master 节点忽略该变量。
- **`RouteTag("relay")` 只是日志标签**（`middleware/logger.go:46-50`），不挂中间件。
- **64KB 请求体必须 handler 内实现**（`http.MaxBytesReader` + `ReadAllWithLimit`）：引擎级解压中间件默认 128MB（`common/init.go:194-199`）。

### 3.3 边车（通道 B）

- **识别三条件**（v2.4 §3.4）：`len(tools)==1` 且 type 以 `web_search` 开头 + `tool_choice` type=tool 且 name 匹配 + 单条 user 消息正文以 `Perform a web search for the query:` 开头。**不得依赖 system 提示词**（随版本漂移，见 C3）。当前客户端 2.1.335/2.1.346 的 `max_uses:8` 等值级参数未能静态复现（字节码），阶段 3 前先抓包确认三条件仍成立。
- **"目标渠道保留工具"的谓词**：`info.ApiType ∈ {APITypeAnthropic, APITypeAws, APITypeVertexAi}`（三者适配器的 `ConvertClaudeRequest` 均不改写 `tools`），写成单一私有函数，不另写渠道清单。
- **1、2 命中而 3 不中**：Claude 族（上述三类）透传保持现状，其余按 `unmatched_tool_policy`（默认 400）。
- **半开探针**：命中边车且 `state.Probe != nil` 时调 `service.ReleaseChannelHealthProbe(c, relayInfo)`（`service/channel_health_probe_lifecycle.go:122-127`）；释放后控制器 defer 的 `MarkChannelHealthProbeSuccess` 会因 `state.Probe==nil` 早退（`:61-64`）。
- **边车会额外消耗用户级模型请求限流**（`/v1/messages` 组挂 `ModelRequestRateLimit`，`router/relay-router.go:69-73`；主体 `userId` 或 `userId:group`，`middleware/model-rate-limit.go:296-306`）：这是接受 `Distribute` 前提的连带代价，不要在文档里声称"边车不消耗模型额度"。
- **SSE 硬约束**：`server_tool_use.id` 与 `web_search_tool_result.tool_use_id` 必须一致；`input_json_delta.partial_json` **必须含字面键 `"query"`**（客户端用正则抠，**不可写 `q`**）；`web_search_result` 建议带可选 `snippet`；不产出 `encrypted_content`；错误帧必须含非空 message（由 `writeRelayErrorResponse` 写，边车不自己写）。
- **客户端中断与结算时机**：Provider 调用用 `c.Request.Context()`；上下文取消视为 Provider 阶段失败（退款）；响应写完后才进入结算阶段；结算失败记 `settle_error` 不退款不重试；响应写出失败同样按 Provider 阶段失败处理。

### 3.4 安全

- **`service/http_client.go` 的 `ssrfGuardedTransport` 目前只识别全局 `WithSSRFValidation`（`:116-126`），必须扩展它识别 `WithFetchSSRFValidation`，确保新标记请求走专用 validator 与 IP pin，不能因为改动面漏写导致新标记请求被放行。fetch 必须用 `service.GetHttpClient()` + 专用 `common.WithFetchSSRFValidation(allowPrivate)`**（不复用全局 `WithSSRFValidation`，因为后者继承全局 `AllowPrivateIp`；默认客户端带 wrapper + IP pin，`service/http_client.go:432-450`；HTTP 代理客户端 pin=false `:506-508`，SOCKS 代理 pin=true `:577-579`，不得用代理客户端替代），且**父 context 取 `c.Request.Context()` 再 `WithTimeout(fetch_timeout_ms，默认 15000)`**——`RELAY_TIMEOUT` 默认 0（`common/init.go:125`）时 `GetHttpClient()` 无客户端超时（`service/http_client.go:435-439`）。
- **SSRF 开关 fail-open，`search.Fetch` 自己拒绝**：`common/ssrf_protection.go:549-551` 在 `EnableSSRFProtection=false` 时直接放行。`search.Fetch` 入口读 `GetFetchSettingSnapshot()`（所有 fetch 端点共用）：`EnableSSRFProtection=false` 且 `fetch_allow_private=false` 时直接拒绝且不创建请求；`fetch_allow_private=true` 走独立 validator/transport，不依赖全局开关，但仍限协议、端口白名单与 5 跳。回归测试断言上游 httptest 未收到请求。
- **fetch 的 `search.Fetch` 统一 5 跳逐跳校验**（第 6 跳拒绝）。初始请求设置 `WithFetchSSRFValidation`，扩展 transport 每跳用专用 validator 重新解析、校验并 pin。Go 每跳继承初始 context：`*req=*req.WithContext(...)` 修改当前跳对象，当前发送可见，但不保证下一跳继承新值。跨 origin（scheme/host/有效端口）或 https 降级剥 Cookie/Authorization/Referer，sticky 标志使后续跳与返回原域也不恢复；禁用 CookieJar。框架 `stripChannelCredentialsOnCrossOriginRedirect` 只剥头、保留 Referer，不做 URL 校验；读全局策略的是 `checkRedirectWithRemoteDNSMode`，不能复用它替代独立 fetch 策略。详见方案 §3.6。
- **响应长度上限用 `common.ReadAllWithLimit`**（`common/io.go:22-46`，超限报错）；**Search 与 Fetch 都要**；测试断言"超限拒绝"，不要沿用初稿的 `TruncatesAt1MB`。
- **搜索后端 `endpoint` 不打 SSRF 校验**（可信配置），但须限 scheme 为 http/https、**拒绝 userinfo**（现有 URL 校验不查 userinfo）、**错误不回显上游响应体**（Root 级 egress）；测试用秘密标记串断言日志与 HTTP 错误均不含原文。**M17 增补**：`base_url` 是 API 基址，额外拒绝查询串与 fragment，只追加该后端固定接口路径（`/responses`、`/interactions`、`/messages`、`/tools/search`）、不追加用户可控路径；搜索请求克隆 client 时 `Timeout=0`，`CheckRedirect` 返回 `http.ErrUseLastResponse`（3xx 归 transient 但**不重试**、直接回退），不允许一次搜索把查询带到未配置的目标。
- **显式引擎白名单**：请求 `engine`/`engines` 必须落在 `provider` + `provider_order` + `explicit_engine_allowlist` 内，否则 400 且上游零请求；模型内置 4 个只能经 `provider` 或 allowlist 显式使用，仍不得进入 `provider_order`。
- **Cookie 与抓取授权**：`fetch_cookie_enabled=false` 完全不读 Cookie 表；true 时仅 `fetch_cookie_groups` 内用户可带 Cookie，目标 host 命中条目但用户组不在列表返回 403（不静默降级）；仅 https 发送，域名小写化并剥前导点，跨域重定向丢弃；`fetch_timeout_ms` 默认 15000。
- **平台/视频默认关闭**：`platforms=[]` 时平台端点全 400，`enable_video_search=false` 时视频端点 404；两者都需管理员显式开启，避免默认向第三方发请求。`fetch_allow_private=false` 时私网固定拒绝（不继承全局 `AllowPrivateIp`），全局 `EnableSSRFProtection=false` 时 fail-closed；true 走独立 validator/transport，仍限协议、端口白名单与 5 跳。

### 3.5 客户端契约（协议细节，错了端点直接不工作）

- **Codex `/v1/alpha/search`**：`commands` 是**按命令名索引的对象**（不是 `[{type,query}]` 数组），`search_query` 字段为 `q`，**单次上限 4**。上游 dto 只定义 `Model/Id/Stream/RawBody`。
- **Kimi**：`/coding/v1/search` 请求体 `{text_query, search_mode:"links"}`（2.10.0 新增 `search_mode`，不得用严格白名单解码挡住）；`/coding/v1/fetch` 请求体 `{url}`；**成功必须恰好 HTTP 200**。fetch 非 200 后客户端会回落本地直连抓取（网关不可控，验收不要把网关 fetch 失败当工具不可用）。
- **CCR**：`error_message` 客户端截断 1024 字符；`error_type` 须匹配 `^\w{1,64}$`；超时/重试数值可能已被客户端环境变量覆盖（`CLAUDE_CODE_WEBFETCH_DEADLINE_MS` 等），按默认值口径。

### 3.6 多后端与全量移植（v2.3 增补，见 §3.9）

- **默认只启用 `searxng`**：只有 `provider`、`provider_order` 与 `explicit_engine_allowlist` 列出的后端会被请求显式选择或调用；`providers` 里出现但未列出的条目不触发请求（默认 egress 不把用户查询发给第三方）。`provider_order` 为空 = 只用首选；`provider=="auto"`/`"multi"` 必须显式 `provider_order`（校验）。
- **配置形状**：`search_setting.providers` 是 map（JSON 存储），条目字段按后端白名单：`credential_env`（全部）、`endpoint`/`endpoints`/`searxng_mode`/`searxng_language`（searxng）、`bing_market`/`safe_search`（bing）、`region`/`safe_search`（ddg）、`safe_search`（ddg_lite）、`model`（openai/gemini/claude/grok）/`base_url`（openai/gemini/claude/grok 与 `kimi` 国际站）、`zhipu_engine`（zhipu）、`metaso_scope`（metaso）；未知后端 id/未知字段拒绝；`searxng` 在链中且 `local`/`custom` 模式时必须有对应端点；`endpoint`/`endpoints`/`base_url` 拒绝 userinfo。`config.updateConfigFromMap` 对未知键静默忽略，校验必须自己逐层拒绝。
- **密钥**：只从环境变量读，不存 DB/设置；规范名见 §3.9.4；`credential_env` 为空用规范名；日志/错误/消费日志不出现 key 值。有 keyless 档的后端（anysearch/exa/tavily/keenable/firecrawl/parallel/tinyfish）key 为空走匿名档；**配了 key 失败不降级匿名**，唯一例外是 `anysearch` 带 key 收 401/403 时同一引擎匿名重试一次（sticky 忽略表以 provider + key 的 SHA-256 前 12 位为键、不存明文，换 key 或带 key 成功即清除）。按域 Cookie 表只从 `fetch_cookie_map_env` 指定的环境变量读，按 host 匹配、跨域重定向丢弃、不进 DB/日志。
- **失败分类与冷却**：`quota`/`auth` 会话级冷却；`bot-wall`/429 冷却取 `Retry-After`（其次 `X-RateLimit-Reset`，限 1-86400s），缺省 60s；`transient` 同后端重试一次（超时/5xx；3xx 与 429 不重试）；`invalid-response`（含 0 结果、Bing 无关结果）不冷却；`ProviderError` 需带 `RetryAfter time.Duration` 与 `RateLimited bool`，适配器解析响应头、编排层只算冷却时长；`fallback_on` 默认六类全开，`[]` 时不换后端直接报错；缺 key、被禁用按跳过处理；首选不支持时间过滤时跳过并记 note，其余不支持者排链尾并忽略过滤参数（不算失败）；冷却表进程内，多副本各自独立。
- **Bing 免费 HTML**：`GET https://www.bing.com/search?q=&mkt=&adlt=`，解析 `li.b_algo`，**必须保留查询 token 相关性校验**（无重叠判 0 结果触发回退）；3 次重试 1.5s、单次 12s。2026-12-17 本机实测被反爬/无关结果，默认不启用；Bing RSS 有非商业用途限制，不采用。
- **结果卫生（M17）**：URL 只收绝对 http(s)，丢弃带内嵌凭据、C0/C1、双向控制符、行分隔符或超长 URL 的条目；`Title`/`Snippet`/`SiteName` 清除 C0/C1 与双向控制符；先过滤再截断到 `max_results`。
- **SearXNG 失败信息**：实例失败原因聚合（300 字）与 403/拒连提示只进应用日志并剥离 endpoint，不得进入客户端错误或 `Response.Note`。
- **回退成功的输出**：客户端协议端点响应结构不变（不插 `Note:` 字段）；通道 D 输出 `Response.Note`；日志记 `provider=<actual> preferred=<preferred> class=<失败类别>`；消费日志 `Content` 记实际后端与失败链摘要，不写 query 原文；错误只含 provider id + 类别 + 状态码，不含上游响应体。
- **全量移植范围（M8-M17）**：29 个引擎全部（模型内置 4 个 `EXPLICIT_ONLY`，不进 auto/multi 默认集与 `provider_order`）；`perplexity` 走独立 Search API 不填 `Answer`、`tinyfish` 匿名/带 Key 两档、`kimi` 可配国际站 `base_url`（M17）；`auto`/`multi`；缓存按用户隔离、`cache_enabled` 默认 false、命中计 1 次；snippet 清洗（300/2000）；SearXNG local/custom/public 三态；平台 10 个与视频搜索；`advance_fetch` 全量（5 跳、`fetch_allow_private` 默认 false、Cookie 环境变量与分组授权、`fetch_timeout_ms`）；`explicit_engine_allowlist`；手册、`/api/option/search/test` 与 `/api/option/search/probe`。
- **通道 D 原生端点**：`/v1/search`、`/v1/search/platform`、`/v1/search/video`、`/v1/search/fetch`、`/v1/search/manual`，由 `enable_search_api` 门控（fetch 另需 `allow_fetch`，video 另需 `enable_video_search`），与通道 A 同 TokenAuth/SearchEndpointRateLimit/64KB/计费；`UsingGroup=="auto"` 显式 400。
- **抓取与 SSRF**：`search.Fetch` 是唯一 fetch 内核；从 `service.GetHttpClient()` 克隆（浅拷贝后 `Timeout=0`，时长只由 `context.WithTimeout` 控制）并替换 `CheckRedirect` 实现 5 跳与逐跳 SSRF 校验，不得自建裸 client；`EnableSSRFProtection=false` 且 `fetch_allow_private=false` 时 fail-closed；`fetch_allow_private=true` 只放宽私网地址门，协议/端口白名单/跳数/1MB/超时不变；内容类型按 dsh 分派（HTML/XML 抽取，JSON/RSS/其他透传并 note），不再一律 415。
- **HTML→Markdown 依赖**：新增 `cascadia`（CSS selector，BSD-2）与 `html-to-markdown/v2`（MIT），实施前审计许可证/漏洞并用 dsh 58 个 Markdown 用例行为做 golden；不得用"近似"放行。
- **host 胶水不复制**：网关不注入系统提示词、不嵌 `<untrusted-web-content>`；`blockSystemSearch`/`/ws`/settings bridge/旧 YAML 迁移映射到配置、前端、option API 与文档（§3.9.11）。移植文件头保留 `dsh-union-search v0.11.0, MIT` 归属。

---

## 4. 未验证项（实现时必须抓包校正，不得当作已解决）

1. **CCR 端点契约**：字段名一致，但超时/重试/截断数值未能核实——阶段 2 用真实 Claude Code + CCR 开关抓包校正。
2. **Codex `SearchResponse`/鉴权头**：确为 3 字段（`output`、`results` 已确证，第三字段名未解析）；`results[]` 条目字段名（`snippet`）未确证；实际鉴权头 Bearer vs `x-api-key` 未核实。阶段 2 用真实 codex 抓包校正。
3. **Kimi 响应与鉴权头**：客户端只消费 `title/url/snippet/date/site_name`；多余字段无本地证据，实现时至少产出被消费的 5 个；实际鉴权头 Bearer vs `x-api-key` 未核实（二进制同时含两者），阶段 2 抓包确认。
4. **omp 边车形态**：无证据表明其边车满足三条件，归未覆盖。
5. **gin 路由启动期是否 panic**：新增 `/v1/alpha/search`、`/v1/code/sessions/:id/worker/*` 与现有 `/v1` 通配符静态无冲突，但**必须阶段 2 真实启动确认**。
6. **边车模型限流真实用量**：`ModelRequestRateLimit` 默认关闭，启用后每次边车搜索占用一次用户额度——阶段 3 观察确认。
7. **Claude Code 2.1.335/2.1.346 边车值级参数**：`max_uses:8`、`tool_choice` 形状、thinking 值不可静态读取——阶段 3 前先抓包确认三条件仍成立。
8. **Bing/DDG 免费 HTML 的生产出口可达性**：2026-12-17 本机实测 Bing 0 结果/无关结果、DDG 202 反爬；阶段 1 从隔离/生产出口复测并记录，不可用则保持默认不启用。
9. **免 key 匿名端点无 SLA**：Tavily/Firecrawl/AnySearch/Exa/Keenable/Parallel 本机 2026-12-17 均 200；阶段 1b 从目标出口复测，失败按回退链处理，不得当唯一后端。
10. **Codex `search_query[].recency` 语义**：未抓包确认（秒/天/枚举），阶段 2 映射前确认。
11. **付费与模型内置后端契约**：Perplexity/DeepSeek 官方/SerpBase/Serply/You/Baidu/Kimi/Aliyun/Zhihu global+site/Zhipu/Bocha/Metaso/Doubao/TinyFish 与 OpenAI/Gemini/Claude/Grok 未逐个核对，阶段 5 实施前抓包确认；默认模型名与 Base URL 可配置。Perplexity Search API、TinyFish 两档与 Kimi 国际站按 Magpie v0.7.3 文档移植，未调用验证（方案 §6 第 26 条）。
12. **dsh-union-search 版本与抓取增强**：移植基线 v0.11.0（web）/v0.10.25（tui），后续版本不自动跟随；GBK 解码、挑战页识别、`max_fetch_chars` 需真实站点样本验证。
13. **平台/视频搜索可达性**：10 个平台与 Bing/DDG Videos、YouTube、Vimeo 的当前可达性、反爬与字段结构未实测；阶段 1b 从目标出口复测。
14. **Go 转换库一致性**：`cascadia` 与 `html-to-markdown/v2` 未引入/验证；与 dsh turndown 规则的差异用 58 个 Markdown 用例行为做 golden，实施前审计许可证与漏洞。
15. **缓存与 Cookie/allow_private 部署**：缓存多副本与隐私行为、`fetch_cookie_map_env` 格式/域名归一/https-only/`fetch_cookie_groups` 403/跨域丢弃、`fetch_allow_private` 在代理/内网下的行为未实测；阶段 1b 用 httptest 与隔离环境验证。
16. **管理端引擎测试/探测与模型内置成本**：`/api/option/search/test` 与 `/api/option/search/probe` 会真实调用上游/候选实例并可能消耗额度；模型内置引擎的 token 成本由管理员承担，需在文档写明并确认 60s/120s 预算、并发与触发策略。

---

## 5. 仓库规则（AGENTS.md 摘要，违反会被打回）

- 全程中文；代码/注释/日志/Markdown **不用 Emoji 或装饰性 Unicode**（`→` 可用，箱线字符不可）。
- 业务代码**禁止直接 `encoding/json`**，统一 `common.Marshal/Unmarshal/...`。
- 客户端 JSON 解析后再转发的可选标量字段，用带 `omitempty` 的**指针类型**保留显式零值。
- 数据库兼容 SQLite/MySQL/PostgreSQL，不写方言 SQL/`AUTO_INCREMENT`。（本方案**无 schema 变更**。）
- **禁止**隐藏回退、静默容错、默认降级、伪成功。Provider 失败必须上抛。
- **每个原子任务单独提交**，提交前 `git diff --name-only` 确认只含任务边界文件。工作区可能有其他会话的在途改动（2026-12-16 复核期间出现过 `go.mod`/`go.sum`/`.github/workflows/pr-check.yml`），**绝不 sweep 进提交**。
- 声称"完成/通过/可用"前，必须本轮实跑对应命令并读输出；`go test ./controller ./model ./relay/common ./relay/helper ./service` 与（前端）`cd web/default && bun run lint && bun run typecheck && bun run build`。

---

## 6. 完成判据

- 阶段 0–5（含 1b）全部验收通过，`docs/reviews/` 有对应 CR 记录（命令、退出码、结论、跳过原因）。
- 四通道端到端实测：Claude Code 边车搜索可用且计费正确、Codex/Kimi/CCR 三端点按协议返回、通道 D `/v1/search*` 与 `/api/option/search/test` 可用、既有透传路径零回归。
- 全量移植：29 个后端（含付费 15 与模型内置 4 显式专用）、auto/multi、缓存、snippet 清洗、SearXNG 三态、平台 10 个、视频搜索、advance_fetch 全量、手册与引擎测试全部按 v2.4 §5 清单（1-40）验收；默认仅 `searxng`（未列出后端零请求）；Bing 无关结果判 0 触发回退；移植归属（MIT）已记录。
- 方案 §6 是待实测项的完整清单；handoff §4 是便于交接的合并摘要。验收以方案逐条编号为准，不将摘要当作一一映射或完整替代。
- 无残留预扣额度、无多余渠道探针/用量记录、无静默降级路径；每次搜索 HTTP 请求在消费日志有一行（日志开关开启时）、用户 `used_quota` 按成功服务的查询数累加（回退链内部与缓存命中口径按 M2）、`request_count` 加一。
