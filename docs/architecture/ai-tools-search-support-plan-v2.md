# AI 工具内置搜索支持：核实结论与实施方案（v2.4）

> **本文件与 `ai-tools-search-support-plan.md` 的关系**：后者是前序会话产出的初稿（1040 行，已入库），只作调研记录，**不得据其实现**（其旧协议、旧计费、旧安全结论已被本文件取代）。本文件是执行依据；交接单 `ai-tools-search-support-handoff.md` 是作业单。
>
> **实施状态回填（2026-12-23）**：本文件页首「第 3 轮复评（2026-12-17，v2.1 修订）」那句「生产与隔离容器仍为 `v1.2.1` / `bce3ba8f5`（2026-12-16 采样）」已过期——生产现为 `v1.3.0` / `26a29f38123af83f242355ee9733a1396ca04229`（`CR-PROD-UPGRADE-V1.3.0-2026-12-19.md` §build-info，2026-12-23 只读复核容器 env 一致）。阶段 0-5 已合入 dev 并随 v1.3.0 发布：`git ls-tree -r v1.3.0 service/search/` 实测 140 个文件，首个新增提交 `8a33f34dc` 是 `v1.3.0` 的祖先。生产 `options` 表按 `key ilike '%search%'` 查询为 0 行，即内置搜索在生产未配置、按默认关闭。本节以下各轮复评记录保留原采样日期，不改写。
>
> **同类插件吸收（2026-12-17，v2.4）**：按用户要求评估第二个聚合搜索实现 `guotree/magpie-websearch`（v0.7.3，MIT，21 个通道），只吸收与现有方案冲突或明显更优的部分（M17）：`perplexity` 改用独立 Search API、`kimi` 增加 `base_url` 覆盖国际站、新增免 Key 的 `tinyfish`（注册表 29 个后端）；并补上搜索请求拒绝重定向、结果 URL 严格校验、`base_url` 校验（拒绝 userinfo、查询串与 fragment，只追加固定接口路径）、429 按 `Retry-After` 冷却四项防护。其余通道（Jina/Kagi/Linkup/Ollama/Querit/SerpApi/Serper/StepFun/Moonshot 国际站/Z.ai 与两个 Coding Plan MCP）未纳入，理由见调研 CR §8。
>
> **全量移植扩展（2026-12-17，v2.3）**：按用户要求把 `dsh-union-search` 的全部能力纳入方案，不再保留"不移植"清单：28 个引擎全部（首批 10 个 + 付费 14 个 + 模型内置 4 个显式专用）、`auto`/`multi`、平台搜索 10 个、视频搜索、`advance_fetch` 全功能、跨请求缓存（按用户隔离、默认关闭）、SearXNG 三态多实例、snippet 清洗、管理端引擎测试与手册端点。为承载没有客户端协议契约的插件能力，新增网关原生搜索 API 族 `/v1/search*`（M10）。安全约束不变：密钥与 Cookie 表只从环境变量读、SSRF fail-closed、缓存默认关闭且按用户隔离。变更见 §0.3 M8-M16、§3.3 网关原生 API 与 §3.9。
>
> **多后端扩展（2026-12-17，v2.2）**：按用户要求调研 dsh 插件市场的聚合搜索插件 `dsh-union-search`（v0.11.0，MIT，28 个引擎），把单一 SearXNG 后端扩展为"后端注册表 + 显式回退链 + 失败分类/冷却"。调研证据、本机实测（Bing/DDG HTML 被反爬，Tavily/Firecrawl/AnySearch/Exa/Keenable/Parallel 免 key 端点可用）与移植决策见 `docs/reviews/CR-DSH-UNION-SEARCH-RESEARCH-2026-12-17.md`。本轮改动：新增 §0.3 多后端扩展决策表 M1-M7、§3.9 多后端路由；§3.1 Provider 接口拆出与后端无关的 Fetch 并增加注册表；§3.2 配置改为多后端；§3.5 计费口径改为按成功服务的客户端查询计费；§3.6 补默认 egress 与抓取增强；§4/§5/§6 同步（新增阶段 1b 与未验证项 13-19）。
>
> **核实方式（2026-10-10 初版）**：4 路并行只读调研，每条结论由本人用 `git show`/`git grep`/二进制偏移/容器实测独立复现后才采信。
>
> **复核轮（2026-10-10，三轮）**：6 路并行只读审计 + 主代理逐条复现，结论沉淀在 `docs/reviews/CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-10-10.md`。
>
> **复核轮（2026-12-16/17，v2.1）**：多路独立复核（3 个 Orca Codex worker：计费集成、协议契约、安全一致性；4 个 Claude 只读子代理：引用漂移、计费链路、路由中间件安全、客户端二进制），主代理逐条读源码复核后修订。评审基线 HEAD `580f81c1a`（评审期间并行会话推进到 `98cc2d079`，只动了 `desktop/mygo-app`；工作区另有他会话未提交的 `go.mod`/`go.sum`/`.github/workflows/pr-check.yml`，不属本方案）。本轮推翻的结论与证据见 `docs/reviews/CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-12-16.md`；核心修正是三条 P0：边车拦截点与 `addUsedChannel` 顺序矛盾、结算函数漏消费日志与用量统计、无会话结算缺余额守卫。**本轮全部行号按 `98cc2d079` 实读**。
>
> **第 3 轮复评（2026-12-17，v2.1 修订）**：独立复评（Orca Codex worker + Claude 只读子代理）发现 3 条 P1（边车错误帧重复写出、结算失败退款语义矛盾、Codex 多查询部分成功全额退款）、4 条 P2（其中 1 条落点在交接单）、1 条 P3，已修入 §0.2、交接单与正文。该轮采样 HEAD `a6c1a0dba`（当时与 `origin/dev` 同点）；`98cc2d079..a6c1a0dba` 的 Go 变更为 `controller/model_sync.go` 与其测试，不影响本方案引用文件；行号已按当前 HEAD 复核，实施时仍以当时 `git rev-parse HEAD` 为准。relaykit 阶段 1 仍未落地（仓库无 `relaykit/`）。生产与隔离容器仍为 `v1.2.1` / `bce3ba8f5`（2026-12-16 采样）。
>
> **标注口径**：**已验证**（本轮实跑/实读）、**引用**（历史实测，本轮未复现，已在 §6 列出）、**未能核实**。

**目标**：让 Claude Code、Codex、Kimi、Grok、omp、dsh 等 AI 工具的内置联网搜索经本网关（new-api）正常工作，并纳入既有工具按次计费体系。

**核心判断**：这些工具的"搜索"分两类，必须分开处理：

- **服务端搜索**（Anthropic `web_search_20250305`、OpenAI Responses `web_search`）：搜索由模型服务商执行，网关只需透传或转换协议。本仓库对 Anthropic 系渠道已透传，对 OpenAI Responses 透传；真正缺的是"协议转换"与"本地仿真"两件事，见通道 B。
- **客户端搜索**（Kimi `moonshot_search`、Codex standalone `/alpha/search`、Claude Code CCR 代理）：客户端自己发一条 HTTP 请求给某个端点，端点返回搜索结果。这类端点必须由网关（或某个后端）真实实现，否则搜索功能整体不可用。

**本机事实（2026-12-16 复核）**：本机未运行 SearXNG（`127.0.0.1:8888` 无监听），未发现 Tavily/Serper/Brave/SearXNG 专用环境变量；但 `~/.kimi/config.json` 与 `~/.kimi-code/config.toml` 已有 `services.moonshot_search`/`moonshot_fetch` 配置（base_url 指向 api.kimi.com，api_key 已换 new-api token，值不回显）。阶段 0 仍需从零起自建搜索后端。

---

## 0. 已核实结论（相对交接单与初稿的修正，C1-C10）

| # | 交接单/初稿的说法 | 核实结论 | 证据 |
|---|---|---|---|
| C1 | 「上游 `/v1/alpha/search` 已含搜索 provider 实现」 | **否。上游是纯渠道透传，不含本地搜索后端。** 该端点把请求原样发给上游渠道再 `io.Copy` 回写；吸收它只等于"转发给支持该端点的上游" | `789c97019:relay/alpha_search_handler.go:21-119`（`io.Copy` :99，计费 :103-118）；`789c97019:relay/channel/codex/adaptor.go:148-149` |
| C2 | 上游有"9 种转换器注册表" | 注册表实为 **12 条**（8 条 `Converter*` + 4 条 `requestConverter*`），覆盖 4 格式全部 12 个有序对；文件内 `ID:` 出现 14 次，另 2 次是 `spec.ID` 字段赋值 | `789c97019:relaykit/relayconvert/text_converter_registry.go:51,67,82,99,116,132,148,167,183,202,221,237`；`:294,:302` |
| C3 | 初稿：Claude Code 边车 system 提示词为 `"You are an assistant for performing a web search tool use"` | 旧串 0 命中；实际为 `"You run a web search for another Claude model, which is waiting on the result and can search again. Search once, then reply with a brief summary of the results."`（2026-12-16 在 2.1.335 仍命中 1 处，内容未变，次数从 2 变 1）。**识别逻辑一律不得依赖该串** | 本机 `claude.exe` 偏移 92161288（2.1.335） |
| C4 | 初稿：「非 Claude 形状渠道约 16 个显式 400」 | 错误文案实测 7 个文件（baidu/cloudflare/mokaai/tencent/jina/dify/mistral）；32 个实现中 7 个该文案、6 个 `not implemented`（计 replicate 为 7）、9 个委托 `openai`/`claude` Adaptor、2 个真转换（ali/openai）、其余透传/特殊 | 本仓 `relay/channel/*adaptor.go` 32 个 `ConvertClaudeRequest` |
| C5 | 初稿：`parseClaudeToolsForOpenAI` 在 `service/convert.go:1178,1206-1207` | 定义在 **`:1322`**，拒绝分支在 **`:1351`**；注释 `:82-84` | 本轮实读 |
| C6 | 交接单：「dsh 符号链接目标不存在」 | `dsh` CLI 自身链接正常；断链的是 `~/.dsh/profiles/node_modules` 下符号链接。**2026-12-16 实测 316 个**（2026-10-10 为 326，差异原因未核实）；目标多为旧 nvm 路径（264）与 `deepseek-harness`（46+6） | `find ~/.dsh/profiles/node_modules -type l ! -exec test -e {} \; -print \| wc -l` → 316 |
| C7 | 交接单：「Anthropic 官方：search backend is not configurable」 | **未找到官方出处，标注未证实**。可核实：搜索由 API 侧执行、工具参数无后端配置项、Bedrock 不支持该工具 | platform.claude.com web-search-tool 文档 |
| C8 | 初稿：边车识别三条件 | **字面级成立**（2.1.335 仍含 `Perform a web search for the query: `、`web_search_20250305`、`extraToolSchemas`、`toolChoice`、`max_uses`、`mechanical` 字面量）；但 2.1.335 应用 JS 已编译为 Bun 字节码，**对象形状与数值（`max_uses:8`、`tool_choice` 形状、thinking 值、`enablePromptCaching:false`）本轮无法静态读出**，属未复现。识别不得依赖 system 提示词 | 2.1.335 二进制偏移 92813467 等 |
| C9 | 初稿：CCR worker 响应为通用 JSON | 响应字段名一致（web-search `results[]`；web-fetch `url/destination_url?/title?/text?/content_type?/error?`；`error_type` 正则 `^\w{1,64}$` 仍在）；**40s/4 次/75s/1024 数值本轮不可静态读出，且新增 `CLAUDE_CODE_WEBFETCH_DEADLINE_MS` 等环境变量说明时限可配置**，文档固定值须按"默认值"口径 | 2.1.335 字符串池 |
| C10 | 初稿：`use_responses_lite` 模型"直接跳过全部 hosted 工具" | 本仓库源码查无实现（仅 docs 与 `tools/codex-bridge/src/catalog.js`）；属客户端行为，网关不做判定 | `git grep` 零命中 |

### 0.1 2026-12-16 复核修正（相对 v2 本身）

| # | v2 的说法 | 本轮核实结论 | 级别 |
|---|---|---|---|
| R1 | 边车在 `ClaudeHelper` 开头拦截，"在 `addUsedChannel` 之前返回即可" | **自相矛盾**：控制器在调用 `ClaudeHelper`（`controller/relay.go:354`）之前已执行 `addUsedChannel`（`:349`）与 `beginResponsesStreamRelayAttempt`（`:348`），在 `ClaudeHelper` 内返回无法早于 `:349`。改为在控制器重试循环内、模型预扣之前拦截；主计价 `ModelPriceHelper` 已在循环前执行，不能声称"没有模型计价"（P2 复核修正，见 §3.4） | P0 |
| R2 | 边车只调 `SettleBilling` 即完成结算 | **不完整**：`SettleBilling`/`PostConsumeQuota` 只动资金与令牌两腿，不写用户 `used_quota`/请求计数与消费日志（后者由 `PostTextConsumeQuota` 另调 `RecordUsageStats` 与 `RecordConsumeLog`）。必须补统计与日志腿（见 §3.5） | P0 |
| R3 | 通道 A 复用 `service.PostConsumeQuota` 即可 | **不可**：无预扣会话时 `PostConsumeQuota` 无 SQL 余额守卫（可扣成负数、钱包已扣令牌失败不回滚），订阅资金源依赖 `BillingSession` 写入的 `BillingSource`（无会话时订阅用户恒按钱包扣），且同样漏统计与日志。改为统一走可退款的 `BillingSession`（见 §3.5） | P0 |
| R4 | 「全仓无 `StatusPaymentRequired`」 | **失效**：`relay/channel/openai/relay-openai.go:384` 仍把上游 `insufficient_quota` 错误帧映射为 402（另有测试引用）。本地额度不足仍为 403 | P2 |
| R5 | `billing_tool_name` 只在保存 `search_setting` 时校验 | **不足**：工具价格可在之后独立移除；`GetToolPriceForModel` 查不到与显式免费都返回 0，且默认价恒合并。须加 `HasToolPrice` 存在性判断，并在运行时对"无价格键"显式失败（见 §3.2/§3.5） | P1 |
| R6 | 边车 Provider 失败返回 502 | 未标记 `SkipRetry` 的 502 会进入渠道重试（默认重试范围 100-199 + 300-599，`setting/operation_setting/status_code_ranges.go:38-42`），可能重复执行本地搜索并把搜索故障记成渠道错误。必须构造 `SkipRetry` 的本地错误、不得是 `ChannelError` | P1 |
| R7 | 大量 file:line 引用（约 42 处漂移、7 处失效） | 已按 `98cc2d079` 全部重写；`service/pre_consume_quota.go` 已删除，403 落点移至 `service/billing_session.go` | P2 |
| R8 | 生产跑 `4527d7666...-litefix2`，dev 跑 `52d63c24e...-dirty`，方案基线 `52d63c24e` | **过期**：2026-12-16 实测生产与隔离容器 `/new-api --build-info` 均为 `v1.2.1` / `bce3ba8f5`（2026-12-14）；`52d63c24e`/`4359f2b43`/`c12e4302e` 在浅克隆不可达 | P1 |
| R9 | `FRONTEND_BASE_URL` 非空时 NoRoute 307 | **301**（`http.StatusMovedPermanently`，`router/main.go:29-32`）；且**仅非 master 节点**（master 节点会先清空该变量，`router/main.go:20-23`） | P2 |
| R10 | 模型请求限流 key 只含 `userId` | 有分组独立限流配置时为 `userId:group`，否则 `userId`（`middleware/model-rate-limit.go:296-306`）；仍不含 model，边车占用用户模型额度的结论成立 | P2 |
| R11 | `GetHttpClient` 是唯一带 SSRF wrapper + IP pin 的客户端 | **不成立**：HTTP 代理客户端带 wrapper 但 pin=false（`service/http_client.go:506-508`），SOCKS 代理客户端带 wrapper 且 pin=true（`:577-579`）。处方（fetch 必须用 `GetHttpClient`，不得自建裸 client）不变 | P2 |
| R12 | 照抄 `download.go` 的 `context.Background()` 会让 fetch 永不超时 | **先例已变**：`service/download.go:96` 已改为 `context.WithTimeout(context.Background(), downloadTimeout())`，`RELAY_TIMEOUT<=0` 时回退 5 分钟（`:55-64`）。仍成立的是 `GetHttpClient` 在 `RelayTimeout==0` 时无客户端超时（`service/http_client.go:435-439`），fetch 必须用 `c.Request.Context()` | P2 |
| R13 | Kimi 搜索请求体"仅 `{text_query}`" | **漂移**：2.10.0 发 `{text_query, search_mode:"links"}`（二进制偏移 108220811/108220834）；fetch 失败（含非 200）后客户端会回落本地直连抓取（`LocalFetchURLProvider`） | P2 |
| R14 | 客户端版本基线 Claude 2.1.293/296、Codex 0.160.0、Kimi 0.60 | 2026-12-16 实测：Claude Code **2.1.335**（`~/.local/share/claude/versions/2.1.335`）与 **2.1.346**（nvm v24.22.1）并存，codex-cli 0.177.4，Kimi 2.10.0；dsh 0.2.2-rc.5 | P2 |
| R15 | dsh 断链 326 个 | 2026-12-16 实测 **316** 个（命令见 C6） | P3 |
| R16 | 初稿 1038 行、未提交 | 当前 1040 行且已入库 | P3 |

### 0.2 2026-12-17 第 3 轮复评修正（相对 v2.1 初稿）

| # | v2.1 的说法 | 本轮核实结论 | 级别 |
|---|---|---|---|
| R17 | 边车 Provider 失败时自己写 `event: error` 帧再返回 `apiErr` | **会双写**：控制器最外层 defer 在 `newAPIError != nil` 时调 `writeRelayErrorResponse`（`controller/relay.go:169-180,575-657`），Claude 流已写出时再写一个 `ClaudeErrorEvent`，非流式再 `c.JSON` 一次。改为**边车绝不自己写错误体/错误帧**，统一由 `writeRelayErrorResponse` 写出（未写任何帧时回 `{"type":"error","error":ToClaudeError()}` JSON 并重置 SSE 头，已写帧时回一个 `ClaudeErrorEvent`） | P1 |
| R18 | §3.4"结算失败不退款"与 §3.5"任一步失败 Refund"矛盾 | 改为明确状态机：仅 **Provider 执行阶段**（搜索失败、客户端中断、响应写出失败、未开始结算）允许 `Billing.Refund`；进入结算阶段后**禁止 Refund**，结算失败记 `settle_error` 保留已预扣、仍返回成功；统计失败记 `usage_stats_error` | P1 |
| R19 | Codex 多查询部分成功时"任一步失败退款" | 与"按实际调用计费"冲突：前 2 条成功、第 3 条失败时全额退款等于免费。改为**逐条执行、按成功次数结算**（`Reserve(ComputeSearchQuota(snapshot, n))` 后 `Settle(ComputeSearchQuota(snapshot, okCount))` 由差额结算自动退回未调用部分），`okCount==0` 才 `Refund`；失败时返回错误并记录失败序号。**M2 进一步把计费单位定为"成功服务的客户端查询"（回退链内部不重复计费），本行的 okCount 按 M2 口径计** | P1 |
| R20 | 四条腿的失败路径未定义（易实现成 `SettleBilling` 出错就 return） | 规定执行顺序与错误收集：先 `SettleBilling`（失败记 `settle_error`，**不提前返回**）→ 计算 `chargedQuota`（已结算取 `SettledQuota()`；未结算按实际预扣记暂定金额并标对账）→ `UpdateUserUsedQuotaAndRequestCount`（按 charged，失败记 `usage_stats_error`）→ `RecordConsumeLog`（总是写，`Quota=charged`，`Other` 带 precharged/ok_count/两个错误字段）。`RecordConsumeLog` 无返回值且受 `LogConsumeEnabled` 门控（`model/log.go:457-460`），验收口径改为"日志开关开启时一行" | P2 |
| R21 | `request_count` 与 Provider 调用次数未定案 | 定案：`request_count` 在**进入结算阶段时按 HTTP 请求** +1（`UpdateUserUsedQuotaAndRequestCount` 固定 +1，`model/user.go:1460-1474`；全失败退款路径不计数，与文本请求失败一致）；`used_quota` 与消费日志金额按**实际成功调用次数**计；消费日志按 HTTP 请求一行（`Content` 记"成功=N/请求=M"） | P2 |
| R22 | 跨配置校验放在 `validateOptionValue` | 不足：`UpdateOptions` 逐键校验后才写库（`model/option.go:271-286`），看不到同批候选值；搜索键与价格表同时更新时联动校验会读旧快照。改为新增"候选合并快照"校验，在 `optionWriteMutex` 内写库前执行（单键与批量都走）；启动 `LoadFromDB` 做一次存量诊断；运行时 `HasToolPrice` 兜底 | P2 |
| R23 | 通道 C"保持现状/本次不改"与阶段 4 流式计数改动矛盾 | 措辞改为"协议透传保持不变；计费观测（Claude 与 AWS 流式搜索计数）在阶段 4 补齐" | P3 |

### 0.3 2026-12-17 多后端与全量移植决策（相对 v2.1/v2.2 初稿，M1-M17）

依据 `docs/reviews/CR-DSH-UNION-SEARCH-RESEARCH-2026-12-17.md`（dsh-union-search v0.11.0 调研与本机实测）：

| # | 原方案 | 决策 | 级别 |
|---|---|---|---|
| M1 | `Provider` 接口同时含 `Search` 与 `Fetch` | **拆分**：`Provider` 只含 `Search`；`Fetch` 改为与后端无关的 `search.Fetch`（抓取任意 URL 不属于某个搜索后端的私有能力；SearXNG 没有抓取 API；通道 A 的 fetch 内核本来就要求复用同一函数）。`service/search/searxng.go` 不再实现 Fetch | P1 |
| M2 | 计费单位 = 每次实际执行的 `Provider.Search` 调用 | **改为按成功服务的客户端查询计费**：Codex 每个 `search_query` 1 次、Kimi/CCR/边车各 1 次；回退链内部换后端、transient 重试、冷却跳过不重复计费；全部后端失败退款。否则后端抖动会放大用户费用 | P1 |
| M3 | 单一 `provider` + `endpoint` + `credential_env` | **改为多后端配置**：`provider`（首选）+ `provider_order`（显式回退顺序）+ `disabled_providers` + `providers` 映射（per-provider `endpoint`/`endpoints`/`searxng_mode`/`searxng_language`/`credential_env`/`bing_market`/`region`/`safe_search`/`model`/`base_url`/`zhipu_engine`/`metaso_scope`）+ `fallback_on` + `total_timeout_ms` + 缓存/抓取/平台配置（§3.2）。**默认只启用 searxng**；未列入 `provider`/`provider_order`/`explicit_engine_allowlist` 的后端不会被调用（避免默认把用户查询发给第三方） | P1 |
| M4 | 仅 SearXNG 一个后端 | **增加后端注册表与全部 28 个后端**（v2.4 按 M17 增至 29）：首批 10 个（searxng、bing、ddg、ddg_lite、anysearch、exa、tavily、keenable、firecrawl、parallel）+ 付费 14 个（perplexity、deepseek_official、kimi、aliyun、doubao、baidu、bocha、zhipu、metaso、zhihu_global、zhihu_site、you、serpbase、serply）+ 模型内置 4 个（openai、gemini、claude、grok，显式专用，M12）。全部纳入方案与验收，按阶段 1/1b/5 分批实现 | P2 |
| M5 | 未定义失败回退语义 | 移植 dsh 的失败分类与冷却：`quota`/`auth` 会话级冷却、`bot-wall`/429 冷却按 `Retry-After` > `X-RateLimit-Reset` > 缺省 60s（M17）、`transient` 同后端重试一次（3xx 除外）、`invalid-response` 不冷却；`fallback_on` 控制允许回退的类别；缺 key/禁用按跳过；**首选不支持时间过滤时跳过并记 note，其余不支持者排链尾并忽略过滤参数**（与 dsh 一致）。冷却状态进程内，不引入 Redis | P2 |
| M6 | 未定义免费 HTML 抓取边界 | **Bing/DDG HTML 只作可选后端**：本机 2026-12-17 实测 Bing 返回 0 结果/无关结果、DDG 202 反爬；Bing RSS 结果无关且版权声明限制个人非商业 RSS 聚合器使用。默认不启用；启用时保留相关性校验与回退链 | P2 |
| M7 | 未定义移植来源与许可 | 按 MIT 许可移植全部实现需保留归属：适配器与移植逻辑文件头注明 `dsh-union-search v0.11.0, MIT` 与仓库地址；`docs/operations/search-backend.md` 列"来源与许可"。host 专属胶水按 M15 映射，不复制 dsh 宿主机制 | P3 |
| M8 | 付费后端放阶段 6 可选 | **全部纳入方案**：14 个付费后端与首批同级（同一注册表、回退链、失败分类、计费与验收）；实现顺序放阶段 5，但验收清单不可省略。各后端契约按 dsh 适配器移植，实施前抓包核对 | P2 |
| M9 | 缓存、multi、SearXNG 多实例、snippet 清洗不移植 | **全部移植**：`auto`（语言/时间选路）、`multi`（并发前 3 或显式 engines，`seen_in` 合并）、跨请求 LRU 50 缓存（TTL 0-5 分钟，回退条目 TTL/5）、snippet 噪音清洗（默认 300 字，doubao 2000）、SearXNG local/custom/public 三态与 custom 双发合并。多租户差异：缓存键含用户 ID（不跨用户共享），`cache_enabled` 默认 false，管理员显式开启；缓存命中按成功服务的查询计 1 次 | P2 |
| M10 | 只有客户端协议端点 | **新增网关原生搜索 API 族**承载插件能力：`POST /v1/search`（单引擎/auto/multi/显式 engine）、`POST /v1/search/platform`、`POST /v1/search/video`、`POST /v1/search/fetch`、`GET /v1/search/manual`（静态手册，不列引擎清单）；与通道 A 同鉴权/独立 `SW` 限流/64KB/计费（`enable_search_api` 总开关，`allow_fetch` 管 fetch，`enable_video_search` 管 video）。管理端新增 `POST /api/option/search/test`、`POST /api/option/search/probe`、`GET /api/option/search/manual`（均 RootAuth） | P1 |
| M11 | 抓取只做字符集/挑战页/截断，Cookie/UA/Referer 不移植 | **`advance_fetch` 全量移植**：GFM Markdown（表格/标题/隐藏节点/伪协议/断链修复/标题归一）、`selector` 与 `fields` 定向抽取、`mode=text`、`smartTruncate`、字符集探测（GB18030）、挑战页 200 判失败、相对链接绝对化与跟踪参数剥离、RSS/Atom 与 JSON 透传、frameset/JS 壳 note、5 跳逐跳 SSRF、UA/Referer、按域 Cookie、`allow_private`。**Cookie 表只从 `fetch_cookie_map_env` 指定的环境变量读，不存 DB**；`fetch_cookie_enabled`/`fetch_cookie_groups` 控制哪些用户组可用，仅 https 发送，跨域重定向丢弃；`fetch_timeout_ms` 默认 15000；`fetch_allow_private` 默认 false，显式开启才放宽私网地址门（协议、端口与跳数不放宽） | P1 |
| M12 | 模型内置搜索不移植 | **4 个模型内置引擎纳入注册表并标记显式专用**（`EXPLICIT_ONLY`）：openai/gemini/claude/grok，移植默认模型、Base URL 与解析（只取 citations/sources，**不填 `Answer`**）；key 规范名 `OPENAI_API_KEY`/`GEMINI_API_KEY`（回退 `GOOGLE_API_KEY`）/`ANTHROPIC_API_KEY`/`XAI_API_KEY`；表内 45s 是默认值，链内取 min(45s, `timeout_ms`, 剩余总预算)。**永不进入 auto、multi 默认集与 `provider_order`**，只允许 `provider`、请求 `engine` 或 `explicit_engine_allowlist` 显式指定。网关按 M2 每查询计 1 次；上游 token 成本由管理员承担，文档写明 | P2 |
| M13 | platform_search/video_search 不移植 | **平台搜索 10 个与视频搜索全部移植**：平台 `github`/`v2ex`/`bilibili`/`reddit`/`hn`/`stackoverflow`/`wikipedia`/`npm`/`youtube`/`vimeo`（`platforms` 默认 `[]`，即全部禁用，管理员显式列出后才发请求；vimeo 空结果回落 `site:vimeo.com` 网页搜索并记 note）；视频 `bing` videos 与 `ddg` videos（合并去重、全空报错、缺源 note），默认 `enable_video_search=false`。经 `/v1/search/platform` 与 `/v1/search/video` 暴露 | P2 |
| M14 | SearXNG 仅单实例 endpoint | **三态互斥**：`searxng_mode` = `local`（`endpoint`；缺省 `local`，dsh 默认 `public`，网关默认本地是安全差异）/`custom`（`endpoints` 列表，>=2 时前两个并发双发并按 URL 合并）/`public`（内置 6 个公网实例，属第三方 egress，必须显式选择）；语言按 query 检测（假名→ja、谚文→ko、西里尔→ru、汉字→zh-CN）或 `searxng_language` 锁定；`infoboxes` 归入结果、`answers` 进 `Response.Answer` | P2 |
| M15 | 插件宿主机制未定义归属 | **host 胶水映射到 new-api 等价物，不复制 dsh 机制**：`blockSystemSearch` → `provider` 默认与 `disabled_providers`；系统提示词/首触指导/`Note:` 文案 → 文档与前端提示（网关不改写客户端协议）；`/ws` TUI 命令与 `/union-search-engine` → 前端设置页（含引擎状态/禁用入口与测试后"建议禁用→应用禁用"，用户确认后写 `disabled_providers`）；settings bridge、引擎测试与 `searxng-probe` → 现有 option API + 前端 + `/api/option/search/{test,probe,manual}`；凭据中心/设置页存 key → 环境变量（`credential_env`、`fetch_cookie_map_env`）；旧 `settings.yaml` 迁移不适用（DB option 无历史 YAML）；`<untrusted-web-content>` 边界属 dsh 工具渲染约定，网关 JSON 不嵌入，由客户端负责提示边界 | P3 |
| M16 | 请求 `engine`/`engines` 可任意选择已登记的全部后端 | **新增 `explicit_engine_allowlist`**：请求显式引擎必须落在「`provider` + `provider_order` + 本列表」内，否则 400 且上游零请求；模型内置 4 个只能经 `provider` 或本列表显式使用，仍不得进入 `provider_order`。目的：防止 token 持有者用 `engine` 绕过默认 egress 白名单（安全评审判定 P1） | P1 |
| M17 | 第二个聚合插件 `guotree/magpie-websearch` 的 21 个通道与防护做法未评估 | **选择性吸收，不重复全量移植**：① `perplexity` 改走独立 Search API（`POST https://api.perplexity.ai/search`，`results[]` 直出，不再依赖模型回答与 `citations[]`）；② `kimi` 增加 `base_url`（仅 `kimi` 与模型内置 4 个可用，覆盖 `api.moonshot.ai` 国际站）；③ 新增免 Key 的 `tinyfish`（匿名 MCP `agent.tinyfish.ai/mcp`，带 Key 走 REST），注册表 29 个后端；④ 搜索后端请求统一 `redirect=error`，不跟随重定向；⑤ 结果 URL 严格校验（仅绝对 http(s)、拒 userinfo/C0-C1/双向控制符/行分隔符/超长）；⑥ 429 冷却优先 `Retry-After`，其次 `X-RateLimit-Reset`，缺省 60s；⑦ `base_url` 校验补查询串与 fragment 拒绝，按 API 基址使用、只追加该后端固定接口路径（不采用 Magpie“自定义地址即完整端点、不追加路径”的做法，差异见 §3.2）。**不纳入**：Jina/Kagi/Linkup/Ollama/Querit/SerpApi/Serper/StepFun/Moonshot 国际站/Z.ai 国际站与两个 Coding Plan MCP（SerpApi 只能把 key 放 URL，违反密钥约束；Coding Plan MCP 作者自标实验性且消耗套餐积分；其余为付费厂商通道，可在后续增量按 §3.9.1 同口径接入） | P2 |

---

## 1. 已核实的现状事实

### 1.1 网关侧（2026-12-17 最新采样 HEAD `968d1fee3`，与 `origin/dev` 同点；`a6c1a0dba..968d1fee3` 仅改 `model/channel_satisfy_test.go`，不影响本方案源码锚点）

| 事实 | 证据 |
|---|---|
| 无任何自建搜索路由：`/v1/alpha/search`、`/v1/code/sessions/**` 代码零命中；`/coding/**` 仅作为上游 Base URL 出现（`constant/channel.go:223,227,231,235`），无对应路由 | `git grep`；`curl -X POST :3001/coding/v1/search` → 200 SPA HTML（2026-12-16 复测仍成立） |
| 未注册路径的兜底行为按前缀分叉 | `/coding/*` 不在 `isRelayNotFoundPath`（`router/web-router.go:113-118`）的 `/v1`、`/api` 前缀内 → 落 `NoRoute`（`router/web-router.go:66-78`）返回 200 HTML；`/v1/*` → relay 404 JSON（`controller/relay.go:4160`，复测 404 JSON）。**该兜底只在 `FRONTEND_BASE_URL` 为空时安装**（`router/main.go:25-33`）；**非 master 节点**配置非空 `FRONTEND_BASE_URL` 时 `NoRoute` 是 301 重定向（`router/main.go:29-32`）；master 节点会忽略该变量（`:20-23`） |
| Claude `/v1/messages` 入口三分支：Responses 转换（全局策略默认关）/ 透传 body / adaptor 转换 | `relay/claude_handler.go:24-240`（转换 `:135-153`、透传 `:156`、adaptor `:167`）；`setting/model_setting/global.go:150-153`（Enabled 默认 false） |
| 带 `web_search_20250305` 的 Claude 请求：Claude 系渠道原样透传 | `relay/channel/claude/adaptor.go:27-30`；`relay/channel/vertex/adaptor.go:95-103`（只复制并改模型名）；`relay/channel/aws/adaptor.go:42-50`（只转换消息内媒体，不动 tools） |
| 非 Claude 形状渠道显式拒绝（文案与数量见 C4） | 32 个 `ConvertClaudeRequest` 实现，如 `relay/channel/baidu/adaptor.go:28-30` |
| 转 OpenAI 时 `parseClaudeToolsForOpenAI` 对 `type != "custom"` 显式报错 | `service/convert.go:1322`（定义）、`:1351`（拒绝） |
| 反向（OpenAI→Claude）会注入 `web_search_20250305` | `relay/channel/claude/relay-claude.go:438-445` |
| Responses hosted 工具在转 chat 时显式拒绝 | `service/openaicompat/responses_to_chat_request.go:547-548` |
| 既有厂商搜索透传（现状矩阵缺的一条）：xAI `-search` 模型 | `relay/channel/xai/adaptor.go:63-74` 剥 `-search` 后缀并注入 `search_parameters.mode="on"`；`relay/channel/xai/constants.go:13-22`；提交 `98696526d` 在 HEAD |
| 工具定价体系：默认 `web_search`/`web_search_preview` 各 10.0（美元/1000 次），支持 `tool:model*` 前缀覆盖 | `setting/operation_setting/tools.go:25-37`、`:78`、`:151-172`（`GetToolPriceForModel`） |
| 真实结算链：`PostTextConsumeQuota` → `calculateTextToolCallSurcharge`，另调 `RecordUsageStats` 与 `RecordConsumeLog` | `service/text_quota.go:907`（入口）、`:128-196`（工具附加费）、`:959`（统计）、`:1054`（日志）；`common/constants.go:44`（`QuotaPerUnit = 500*1000`）。1 次 = 5000 quota = $0.01 |
| 结算 API：`PreConsumeBilling` 建会话并预扣；`SettleBilling` 差额结算；`BillingSession.Settle` 只动资金与令牌两腿；`BillingSession.Refund` 退款 | `service/billing.go:21-28`、`:103-138`、`:141-146`（无会话回退）；`service/billing_session.go:62`、`:221` |
| 预扣在重试循环内且仅非免费模型：`if relayInfo.Billing == nil { ... if !priceData.FreeModel { PreConsumeBilling } }` | `controller/relay.go:330-344`（调用 `:338`） |
| 退款 defer 仅在 `newAPIError != nil` 时执行 `Billing.Refund`；循环结束无补结算 | `controller/relay.go:268-278` |
| `addUsedChannel` 在 `ClaudeHelper` 之前，是显式调用 | `controller/relay.go:349`（定义 `:1020`）；约定注释 `:1026-1030`、`:1313-1316`、`:1460-1462` |
| 半开探针：`state.Probe` 在选路时设置；`MarkChannelHealthProbeSuccess` 在 `state==nil \|\| state.Probe==nil` 时早退；`ReleaseChannelHealthProbe` 释放；控制器 defer `finalizeRelayChannelHealthProbe` 在成功且流正常时 MarkSuccess，否则 Release | `service/channel_health.go:1086`；`service/channel_health_probe_lifecycle.go:61-64`、`:122-127`；`controller/relay.go:104-111`、`:214` |
| Claude 搜索计数仅在非流式写入；流式不计数 | 唯一写入点 `relay/channel/claude/relay-claude.go:1628`（`HandleClaudeResponseData` `:1588`，由非流式 `ClaudeHandler` `:1635` 与 AWS Bedrock 非流式 `relay/channel/aws/relay-aws.go:365` 调用）；流式 `HandleStreamResponseData` `:1420` 无写入；AWS 流式 `awsStreamHandler`（`relay/channel/aws/relay-aws.go:372`）同样不计数；读取点 `service/text_quota.go:153` |
| 无"渠道是否支持 hosted web_search"的能力位 | `dto/channel_settings.go:87-93`、`:269`/`:291`、`:467-544`；`supports_standalone_web_search` 零命中 |
| SSRF 框架：私网拦截、黑白名单、DNS pin、端口白名单；**但 `EnableSSRFProtection=false` 时校验函数直接放行（fail-open）**；URL 校验不拒绝 userinfo | `common/ssrf_protection.go:205`、`:409-425`、`:522-568`（`:549-551` 早退返回 nil）、`:30-45`；配置 `setting/system_setting/fetch_setting.go:5-25`（默认 `EnableSSRFProtection=true`、`AllowPrivateIp=false`、`AllowedPorts={80,443,8080,8443}`） |
| HTTP 客户端：`GetHttpClient` 默认客户端带 SSRF wrapper + IP pin；`RelayTimeout==0` 时无客户端超时；重定向上限 10；未标记 `WithSSRFValidation` 时 `CheckRedirect` 只计数不校验目标 | `service/http_client.go:108-156`、`:381-405`（未标记早退 `:383-388`；上限 `:384-385`/`:401-402`）、`:432-450`、`:506-508`（HTTP 代理 pin=false）、`:577-579`（SOCKS 代理 pin=true） |
| 响应体限额工具 `ReadAllWithLimit`：超限报错、恰达上限成功、nil/非正限制报错 | `common/io.go:22-46` |
| 搜索限流中间件已存在，可被环境变量整体关闭 | `middleware/rate-limit.go:371`（`SearchRateLimit`；关闭时直接放行 `:372-374`）、`:67-101`（管理员豁免）、`:333-360`（`id==0` 401）；`common/init.go:150-152`（`SEARCH_RATE_LIMIT_ENABLE` 默认 true、`SEARCH_RATE_LIMIT` 10、`SEARCH_RATE_LIMIT_DURATION` 60）；管理员豁免默认 false（`common/init.go:158-160`） |
| 模型请求限流：默认关闭；启用后默认 1000/分钟；主体 `userId` 或 `userId:group` | `setting/rate_limit.go:11,14`；`middleware/model-rate-limit.go:296-306`；挂载点 `router/relay-router.go:69-73` |
| `x-api-key` 映射只在路径含 `/v1/messages` 或 `/v1/models` 时生效 | `middleware/auth.go:456-462` |
| 配置机制：分层注册式（struct + `config.GlobalConfig.Register`）；校验 switch `validateOptionValue`；`handleConfigUpdate` 反射 | 范例 `setting/system_setting/fetch_setting.go:5-34`；`model/option.go:817`、`:835`、`:931`；先落库 `:248-255` |
| **密钥类键被 `GetOptions` 过滤** | `controller/option.go:74-104`（`:80-85` 后缀判定）。新增密钥字段名不得以这些后缀结尾 |
| 请求体上限：`MAX_REQUEST_BODY_MB` 默认 128MB，解压中间件按此套 `MaxBytesReader`；通用入口限制在环境值 `<=0` 时回退 32MB | `common/init.go:194-199`；`middleware/gzip.go:163-200`；`common/gin.go:42-64` |
| 生产与隔离容器（2026-12-16 采样） | `docker exec new-api /new-api --build-info` → `v1.2.1`，commit `bce3ba8f5`，2026-12-14T15:04:38Z；隔离容器同 commit。healthy 不等于运行最新代码 |
| 本仓无搜索实现 | `search_setting`/`service/search`/`SearXNG` 在 HEAD 源码零命中 |

### 1.2 客户端协议事实（2026-12-16 复核）

**Claude Code**（本机两个版本并存：`~/.local/share/claude/versions/2.1.335` 与 nvm v24.22.1 下的 `2.1.346`，`claude --version` 走 PATH 命中 2.1.335）：

- **默认路径（边车）**：WebSearch 不在主对话 `tools` 里，而是客户端另发一条自包含请求：单条 user 消息（`Perform a web search for the query: <q>`）、`web_search_20250305` 经 `extraToolSchemas` 合并进 `tools` 数组、`tool_choice:{type:"tool",name:"web_search"}`、`max_uses:8`、`thinking:{type:"disabled",mechanical:true}`、`enablePromptCaching:false`。2.1.335 的 JS 已编为 Bun 字节码：**前缀串与字段名已验证，对象形状与数值（`max_uses:8` 等）未能静态复现**。请求走常规 messages 流、base = `ANTHROPIC_BASE_URL`，因此会打到网关。**识别不得依赖 system 提示词**（C3）。
- **CCR 代理路径**：环境变量 `CLAUDE_CODE_WEBSEARCH_USE_CCR_PROXY` / `CLAUDE_CODE_WEBFETCH_USE_CCR_PROXY`（字符串池各 1 条）；端点 `POST {base}/v1/code/sessions/{sessionId}/worker/{route}`，`route ∈ {web-search, web-fetch}`；路径校验正则 `^\/v1\/(?:code\/)?sessions(?:[/?]|$)`。请求体字段 `query`/`allowed_domains?`/`blocked_domains?`/`search_profile?` 与响应字段名一致。超时 40s、最多 4 次尝试、总预算 75s、`error_message` 截断 1024：**数值本轮未能核实**，且新增 `CLAUDE_CODE_WEBFETCH_DEADLINE_MS`/`CLAUDE_CODE_WEBFETCH_CACHE_TTL_MS`/`CLAUDE_CODE_WEBFETCH_SILENCE_MS` 等环境变量说明时限可配置，文档固定值按"默认值"口径。`error_type` 正则 `^\w{1,64}$` 仍一致。
- **客户端消费的流事件**：`content_block_start`（`server_tool_use` 记 id、`web_search_tool_result` 收结果）、`content_block_delta`（`input_json_delta` 抠 query）。正则 `"query"\s*:\s*"((?:[^"\\]|\\.)*)"` 字面量仍在，**`input_json_delta.partial_json` 必须含字面键 `"query"`** 的约束未漂移。不产出 `encrypted_content`。

**Codex CLI 0.177.4**：standalone 路径 `POST {base}/alpha/search`（需 provider `supports_standalone_web_search = true`；feature 名 `standalone_web_search` 等）。请求体以二进制 schema 为准，见 §3.3。

**Kimi CLI 2.10.0**：`services.moonshot_search`（`baseUrl = ${base}/search`）→ `POST {base}/coding/v1/search`，**请求体 `{text_query, search_mode:"links"}`**（"仅 `{text_query}`"已过期）；**客户端要求 HTTP 状态码恰好 200**；响应读 `json.search_results[]`，消费 `title`/`url`/`snippet`/`date`/`site_name`。`services.moonshot_fetch`（`baseUrl = ${base}/fetch`）→ `POST {base}/coding/v1/fetch`，请求体 `{url}`，请求头 `Accept: text/markdown`，读 `response.text()`，要求 200。**fetch 失败（含非 200）后客户端会回落本地直连抓取**（`LocalFetchURLProvider`，GET、最多 10 次重定向、默认 10MB、readability 抽取）——网关返回错误时客户端仍可自行出网，验收不能把"网关 fetch 失败"等同于"工具不可用"。自定义 `[services.moonshot_*]` 的 `base_url` 被原样当作请求 URL，不会自动追加 `/search`；本机配置已写全路径。

**Grok / omp / dsh**：Grok 走 `/v1/responses` hosted，另有 xAI Chat Completions `-search` 模型透传（§1.1）；omp 有 `TAVILY_API_KEY` 与 `ANTHROPIC_SEARCH_BASE_URL` 两条现成路径（本机未配置），**边车形态无证据，归未覆盖**；dsh 需先修 316 个断链（C6）。

### 1.3 上游与迁移背景

- 上游 PR #7690（`acb347a19`）是"按渠道编码厂商搜索参数 + 厂商上报计数计费"，仍依赖厂商能力，不含网关自建搜索。本 fork 无 `relaykit/`、无 `relay/common/tool_usage.go`，原样合并不可行（**已验证**）。
- 上游 `e8298df63`（高级自定义渠道增加 DeepSeek Search/Fetch 路径选项）**不在本分支**（`git merge-base --is-ancestor` 退出码 1），仅前端自定义渠道转发路径，不提供自建搜索。
- relaykit 迁移规格（`docs/superpowers/specs/2026-09-30-relaykit-migration-design.md:68`（2026-12-17 工作树；98cc2d079 时为 `:67`））已决定 hosted 工具转换采用上游 `toolconv`，阶段 1 仍未落地（2026-12-17 复核仓库无 `relaykit/`）。本方案代码不得放进将随迁移搬迁的转换热区（`service/convert.go` 主体、`relay/common/` 协议转换件）。

---

## 2. 架构

```
AI 工具客户端
  Claude Code   默认: /v1/messages 边车(web_search_20250305)   -> 通道 B 本地仿真
                CCR : /v1/code/sessions/{id}/worker/web-search|fetch -> 通道 A 显式端点
  Codex         /v1/alpha/search (standalone)                 -> 通道 A 显式端点
  Kimi          /coding/v1/search | /coding/v1/fetch          -> 通道 A 显式端点
  Grok/Codex    /v1/responses hosted web_search               -> 通道 C 透传(本次不改)
  xAI           /v1/chat/completions *-search 模型            -> 既有厂商透传(本次不改)
  omp           TAVILY 直连(不经网关)                          -> 不涉及(边车未覆盖)
  dsh           内置 web 搜索(同前缀、无 tool_choice)            -> 通道 B 本地仿真(endpoint 指向网关)

  +-----------------------------+-------------------------------+
  | 通道 A 显式 JSON 端点        | 通道 B 边车仿真                |
  | controller/search_*          | controller/relay.go 钩子       |
  | - TokenAuth + 限流           | + relay/claude_search_sidecar  |
  | - 按次计费(可退款会话)        | - 识别 Claude 边车请求         |
  | - SSRF 复用(仅 fetch)        | - 本地搜索，不调上游模型        |
  |                              | - 回吐 Anthropic SSE           |
  +--------------+--------------+---------------+---------------+
                 |                              |
  +--------------+------------------------------+---------------+
  | 通道 D 网关原生搜索 API（M10，无客户端契约的插件能力）        |
  | /v1/search  /v1/search/platform  /v1/search/video            |
  | /v1/search/fetch  /v1/search/manual                          |
  | 同 TokenAuth + SearchEndpointRateLimit + 64KB + 按次计费     |
  +--------------+------------------------------+---------------+
                 |                              |
          service/search（新增）                 |
          - Provider 接口(Search) + 注册表(29 个) |
          - 回退链：失败分类/冷却/总预算/auto/multi |
          - 缓存：进程内 LRU 50，按用户隔离，默认关  |
          - Fetch（与后端无关，advance_fetch 全量）  |
          - 平台搜索 10 平台 / 视频搜索 / 手册       |
                 |                              |
          后端（默认只启用 searxng；其余需管理员显式加入 provider/provider_order）:
          SearXNG（local/custom/public 三态，多实例合并）
          → 首批免费/免 key：bing / ddg / ddg_lite / anysearch / exa /
            tavily / keenable / firecrawl / parallel
          → 付费 key：perplexity / deepseek_official / kimi / aliyun / doubao /
            baidu / bocha / zhipu / metaso / zhihu_global / zhihu_site /
            you / serpbase / serply / tinyfish（有 keyless 档）
          → 模型内置（显式专用）：openai / gemini / claude / grok
          平台搜索：github / v2ex / bilibili / reddit / hn / stackoverflow /
            wikipedia / npm / youtube / vimeo
          视频搜索：bing videos / ddg videos
                 |                              |
          通道 A / B / D 共用回退链，按成功查询计费 ---+

  通道 C：真 Claude 渠道 / OpenAI Responses hosted —— 协议透传保持不变；计费观测（流式搜索计数）在阶段 4 补齐
```

**请求路径矩阵**：

| 客户端 | 触发路径 | 网关处理 | 阶段 |
|---|---|---|---|
| Claude Code（默认） | `/v1/messages` 边车 | 控制器钩子 + 本地仿真 SSE，不调上游 | 3 |
| Claude Code（CCR） | `/v1/code/sessions/{id}/worker/web-search\|fetch` | 显式端点 | 2 |
| Codex（standalone） | `/v1/alpha/search` | 显式端点 | 2 |
| Kimi | `/coding/v1/search\|fetch` | 显式端点 | 2 |
| 通用搜索客户端 | `/v1/search`、`/v1/search/platform`、`/v1/search/video`、`/v1/search/fetch`、`/v1/search/manual` | 网关原生搜索 API（通道 D） | 1b |
| omp | TAVILY 直连（不经网关） | 不涉及（边车形态未覆盖，见 §6 第 10 条） | 未覆盖 |
| Grok / Codex（hosted） | `/v1/responses` `tools:[web_search]` | 本次不改 | 后续评估 |
| xAI `-search` 模型 | `/v1/chat/completions` | 既有厂商透传，本次不改 | 不改 |
| 真 Claude 渠道 | `/v1/messages` 内置搜索工具 | 协议透传（现状）；流式搜索计数在阶段 4 补齐 | 4 |
| 非 Claude 渠道 + 内置工具 | `/v1/messages` | 现状拒绝（C4）；本方案不改，仅在错误文案上加指引 | 不改 |
| dsh | 内置 web 搜索（`dsh-web-search-deepseek`，同前缀、无 `tool_choice`）| 通道 B 本地仿真（把其 endpoint 指向网关 `/v1/messages`）| — |
| 管理员 | `POST /api/option/search/test` | 引擎测试（RootAuth，不计费） | 1b |

---

## 3. 详细设计

### 3.1 `service/search` 包

```go
package search

type Result struct {
    Title    string   `json:"title"`
    URL      string   `json:"url"`
    Snippet  string   `json:"snippet"`
    SiteName string   `json:"site_name,omitempty"`
    Date     string   `json:"date,omitempty"`
    SeenIn   []string `json:"seen_in,omitempty"` // 仅 multi 结果填充
}

type Response struct {
    Provider  string   // 实际后端 id；multi 命中时为 multi
    Results   []Result
    Answer    string   // 仅 SearXNG 的 answers 聚合；模型内置引擎与 Perplexity Search API 不填；可为空
    Note      string   // 回退/跳过/局限说明；网关原生端点输出，客户端端点不输出
    Truncated bool
}

type Options struct {
    MaxResults     int
    Language       string
    Recency        string    // "", "day", "week", "month", "year" → 各后端固定档
    PublishedAfter time.Time // 零值 = 无；绝对日期，支持的后端精确过滤
    TimeRange      string    // 原始 timeRange（固定/相对/绝对，解析见 §3.9.5）
    AllowedDomains []string
    BlockedDomains []string
}

type Provider interface {
    Name() string
    Search(ctx context.Context, query string, opt Options) (Response, error)
}

// 与后端无关的抓取（M1/M11）：所有 fetch 端点共用同一函数，SSRF/解码/Markdown/抽取都在这里
// service/search/fetch.go
type FetchOptions struct {
    MaxChars     int           // 默认 20000，上限 60000
    Timeout      time.Duration
    Selector     string        // CSS selector 限定范围
    Fields       string        // "label=cssSelector|attr;..." 定向抽取
    Mode         string        // "markdown"（默认）| "text"
    AllowPrivate bool          // 仅管理员显式开启时放宽私网地址门
    UserAgent    string
    Referer      string
    CookieMap    string        // 仅来自环境变量，不落库
}

type Field struct { Label, Value string }

type FetchResult struct {
    Text        string
    Markdown    string
    Extracted   []Field
    Scope       string
    FinalURL    string // 重定向后的最终 URL（CCR destination_url）
    Title       string // 可选，HTML <title>
    ContentType string // 规范化后的 text/html 或 text/plain 等
    Truncated   bool
    Note        string
}

func Fetch(ctx context.Context, rawURL string, opt FetchOptions) (FetchResult, error)

// 平台搜索与视频搜索（M13）
type PlatformResult struct { Results []Result; Note string }
// 内部统一 context.WithTimeout 15s；未知/禁用平台返回显式错误。
func SearchPlatform(ctx context.Context, platform, query string, maxResults int, opt Options) (PlatformResult, error)

type VideoResult struct { Provider string; Results []Result; Note string }
// 内部统一 context.WithTimeout 15s；source 为空时按 bing→ddg 合并。
func SearchVideo(ctx context.Context, query, source string, maxResults int, opt Options) (VideoResult, error)

type ProviderConfig struct { // service/search 的运行时结构；配置侧对应 operation_setting.SearchProviderSetting
    Name            string
    Endpoint        string   // searxng local 模式
    Endpoints       []string // searxng custom 模式
    SearxngMode     string   // local | custom | public
    SearxngLanguage string   // auto 或锁定 locale
    CredentialEnv   string   // 环境变量名，不存 key
    BingMarket      string
    Region          string
    SafeSearch      string
    Model           string // 模型内置引擎（openai/gemini/claude/grok）
    BaseURL         string // 模型内置引擎
    ZhipuEngine     string // 智谱 search_engine
    MetasoScope     string // 秘塔 scope
}

type ProviderFactory func(cfg ProviderConfig) (Provider, error)
```

**编排层入口**：`SearchWithChain(ctx, query string, opt Options, req ChainRequest) (Response, error)`，`ChainRequest{Preferred, Engine string; Engines []string; CacheScope string}`；`Preferred` 来自配置 `provider`，`Engine` 来自请求显式指定，`Engines` 为 `multi` 的显式并发列表，`CacheScope` 为调用方用户 ID（只用于缓存键，不传给 Provider；空值表示禁用缓存，见 §3.9.6）。`Provider` 只负责单后端请求与解析。

**包边界**：`setting/operation_setting/search.go` 定义 `SearchSetting` 与 `SearchProviderSetting`（字段同名、JSON tag 一致），`service/search` 负责转成 `ProviderConfig`；`setting` 不得反向 import `service`（现有依赖方向是 `service -> setting`）。

**注册表**（`service/search/registry.go`）：各后端适配器在 `init()` 里调用 `RegisterProvider(id, factory)`；`BuildProvider(cfg)` 遇到未知 id 返回显式错误。全部 29 个 id：首批 `searxng`、`bing`、`ddg`、`ddg_lite`、`anysearch`、`exa`、`tavily`、`keenable`、`firecrawl`、`parallel`；付费 `perplexity`、`deepseek_official`、`kimi`、`aliyun`、`doubao`、`baidu`、`bocha`、`zhipu`、`metaso`、`zhihu_global`、`zhihu_site`、`you`、`serpbase`、`serply`、`tinyfish`（有 keyless 档）；模型内置 `openai`、`gemini`、`claude`、`grok`（`EXPLICIT_ONLY`）。虚拟模式 `auto`（按语言/时间选路）与 `multi`（并发合并）不是 `Provider`，由 `service/search/fallback.go` 的编排层处理（§3.9）。平台搜索、视频搜索、抓取与引擎测试分别是独立入口，不注册为 `Provider`。

**M1 拆分说明**：`Fetch` 从 `Provider` 接口移出。理由：SearXNG 没有抓取 API，抓取任意 URL 是网关自己的 SSRF/解码/正文提取逻辑；把 `Fetch` 留在 `Provider` 上会迫使每个后端实现同一段逻辑，也与 §3.3"fetch 内核复用同一私有函数"矛盾。后续若某后端自带抓取（如 Kimi fetch），可作为可选接口 `type Fetcher interface{ Fetch(...) }`，不进基础 `Provider`。

**决策 ADR-1**：Provider 实例每次调用按当前配置构建，不做进程级缓存。理由：构造只是结构体赋值，HTTP 传输用包级共享 `http.Client`；不做缓存就不必在 `model/option.go` 建"配置变更 → 重建缓存"回调（`model` 包不能反向 import `service`）。超时统一走 `context.WithTimeout`。**读配置必须走 `config.SnapshotOf[SearchSetting]("search_setting")`（`setting/config/config.go:124`）或 `ReadLiveAs`（`:104`），不得直接读包级指针**——仓库已统一改为锁内快照（`setting/system_setting/fetch_setting.go:39-50` 是范式），直接读会复现已修的数据竞争。

**失败语义**：Provider 调用失败必须返回错误，**禁止返回空结果冒充成功**；调用方把错误显式回给客户端。**Search 与 Fetch 的响应体都先经 `common.ReadAllWithLimit`（1MB，超限报错）再解析**；测试名与断言按"超限拒绝"（不是静默截断）写。适配器把错误归一为 `ProviderError{Provider, Class, Status, Message, RetryAfter time.Duration, RateLimited bool}`（`Class` 见 §3.9.3）：429/`bot-wall` 响应里的 `Retry-After`/`X-RateLimit-Reset` 在适配器内解析成 `RetryAfter`（缺失或非法为 0），限流命中时置 `RateLimited`；由编排层按 §3.9.3 决定回退/冷却/中止，并据此计算冷却时长。`Message` 不得含上游响应体原文与完整 endpoint（§3.6）。

### 3.2 配置面

新增 `setting/operation_setting/search.go`，注册名 `search_setting`（DB 键前缀 `search_setting.`），照 `setting/operation_setting/tools.go` 的注册模式：

| 字段 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `enabled` | bool | false | 总开关；`enabled=false` 时全部 `enable_*` 分开关失效（总开关优先，非求与） |
| `provider` | string | `"searxng"` | 首选后端 id（29 个之一）；`auto` 为按语言/时间选路（要求 `provider_order` 非空）；`multi` 为并发合并（默认目标集来自 auto 路由，同样要求 `provider_order` 非空）；未知值 = 配置错误，请求时显式失败。模型内置 4 个允许作首选（显式专用），永不进入自动回退 |
| `provider_order` | []string | `[]` | 首选之后的回退顺序；空 = 只用 `provider`。只有 `provider`、`provider_order` 与 `explicit_engine_allowlist` 中列出的后端会被调用；未列出 = 不启用（默认不把用户查询发给第三方）。元素可为 25 个非模型内置后端，不允许 `auto`/`multi` 与模型内置 4 个 |
| `disabled_providers` | []string | `[]` | 全局禁用列表（29 个 id 均可）；优先于 `provider`/`provider_order` |
| `providers` | map[string]SearchProviderSetting | `{}` | per-provider 配置，键为 29 个后端 id（不含 `auto`/`multi`）：`credential_env`（全部，环境变量名）；`endpoint`/`endpoints`/`searxng_mode`/`searxng_language`（仅 `searxng`）；`bing_market`（仅 `bing`，默认 `zh-CN`）；`region`（仅 `ddg`）；`safe_search`（`bing`/`ddg`/`ddg_lite`，`off`/`moderate`/`strict`，默认 `off`）；`model`（仅模型内置 4 个）；`base_url`（模型内置 4 个与 `kimi`：国际站填 `https://api.moonshot.ai/v1`，空 = 国内站默认端点）；`zhipu_engine`（仅 `zhipu`，默认 `search_pro`）；`metaso_scope`（仅 `metaso`，默认 `webpage`） |
| `fallback_on` | []string | 六类全开 | 允许触发回退的失败类别：`quota`/`auth`/`bot-wall`/`transient`/`invalid-response`/`unknown`；`[]` = 任何失败立即中止（§3.9.3） |
| `timeout_ms` | int | 30000 | 单后端超时上限；实际取 `min(§3.9.1 表内默认值, timeout_ms, 剩余总预算)`，校验 500-60000。表内 12-20s/35s 的后端按表内值生效；45s 后端受默认总预算 30s 截断（与 dsh 一致）；SearXNG 固定 8s 仍取 min |
| `total_timeout_ms` | int | 30000 | 整条回退链总预算（硬上限），校验 1000-120000；不要求 >= `timeout_ms`，45s 后端在链内最多用剩余预算（与 dsh 的 30s 总预算一致） |
| `max_results` | int | 8 | 结果上限，校验 1-20；配置侧约束，非客户端契约 |
| `max_fetch_chars` | int | 20000 | fetch 默认输出上限（字符），校验 1-60000；请求可传 `max_chars` 覆盖但不超过 60000 |
| `fetch_allow_private` | bool | false | 仅显式开启时放宽 fetch 私网/回环/链路本地地址门；协议（http/https）、端口白名单与 5 跳门不放宽；false 时即使全局 `EnableSSRFProtection=false` 也 fail-closed（§3.6） |
| `fetch_timeout_ms` | int | 15000 | fetch 单次总超时，校验 1000-60000；请求不可覆盖 |
| `fetch_cookie_enabled` | bool | false | 是否允许 fetch 使用 Cookie 表；false 时完全不附加 Cookie |
| `fetch_cookie_groups` | []string | `[]` | 允许使用 Cookie 表的用户分组；`fetch_cookie_enabled=true` 时仅这些组可带 Cookie，空 = 所有组都不带；目标 host 命中 Cookie 条目但用户组不在列表时返回 403（不静默去掉 Cookie） |
| `fetch_user_agent` | string | `""` | fetch 的 UA 覆盖；空 = 内置默认浏览器 UA |
| `fetch_referer` | string | `""` | fetch 的 Referer；空 = 不发 |
| `fetch_cookie_map_env` | string | `""` | 保存按域 Cookie 表的环境变量名，匹配 `^[A-Z][A-Z0-9_]*$`；内容不存 DB（§3.6） |
| `cache_enabled` | bool | false | 进程内 LRU 50 跨请求缓存开关；多租户默认关闭（§3.9.6） |
| `explicit_engine_allowlist` | []string | `[]` | 请求 `engine`/`engines` 可显式选择的额外后端 id（29 个内、不重复）；请求显式引擎必须落在「`provider` + `provider_order` + 本列表」内，否则 400。模型内置 4 个只能经 `provider` 或本列表显式使用，仍不得进入 `provider_order` |
| `cache_ttl_minutes` | int | 5 | 缓存 TTL，校验 0-5；0 = 关闭；回退条目 TTL 为配置值 1/5（最小 1s） |
| `multi_max_engines` | int | 3 | `multi` 默认并发引擎数，校验 1-10（插件固定前 3，这里可配） |
| `platforms` | []string | `[]` | 平台搜索允许的 10 个平台 id：`github`/`v2ex`/`bilibili`/`reddit`/`hn`/`stackoverflow`/`wikipedia`/`npm`/`youtube`/`vimeo`；空 = 平台搜索全部禁用（默认不向这些平台发请求），管理员显式列出后才可用 |
| `language` | string | `"zh"` | 传给后端的语言偏好，映射见 §3.9.5 |
| `allow_fetch` | bool | false | 是否开放全部 fetch 端点（Kimi/CCR 与 `/v1/search/fetch`） |
| `enable_search_api` | bool | false | 网关原生 `/v1/search*`（search/platform/video/manual）总开关；关闭时全部 404 JSON |
| `enable_video_search` | bool | false | 视频搜索开关；false 时 `/v1/search/video` 返回 404，避免默认向 Bing/DDG 视频端点发请求 |
| `enable_coding_endpoints` | bool | false | `/coding/v1/*` 开关 |
| `enable_worker_endpoints` | bool | false | `/v1/code/sessions/*/worker/*` 开关 |
| `enable_codex_standalone` | bool | false | `/v1/alpha/search` 开关 |
| `enable_anthropic_sidecar` | bool | false | Claude 边车仿真开关 |
| `billing_tool_name` | string | `"web_search"` | 计费价格键；见下方校验要求 |
| `unmatched_tool_policy` | string | `"reject"` | 作用域仅限 §3.4 的"1、2 命中而 3 不中"情形：`reject`（400）或 `strip`（剥离并继续，仅对非 Claude 原生渠道） |

校验钩子加在 `model/option.go:817`（`validateOptionValue`）的 switch 相邻处（`case "tool_price_setting.prices"` 在 `:835`）：`provider` 必须是 29 个合法后端 id 或 `auto`/`multi`；`provider_order` 元素必须是 25 个非模型内置 id、不允许重复且不能含 `auto`/`multi`；`disabled_providers` 元素必须是 29 个 id 之一且不重复；`explicit_engine_allowlist` 元素必须是 29 个 id 之一且不重复；`provider=="auto"` 或 `provider=="multi"` 时 `provider_order` 必须非空；`providers` 的键必须是 29 个合法 id（不含 `auto`/`multi`），每个条目的字段按上表逐后端白名单校验（未知字段拒绝）：`credential_env` 全部可用；`endpoint`/`endpoints`/`searxng_mode`/`searxng_language` 仅 `searxng`；`bing_market` 仅 `bing`；`region` 仅 `ddg`；`safe_search` 仅 `bing`/`ddg`/`ddg_lite`；`model` 仅 `openai`/`gemini`/`claude`/`grok`；`base_url` 仅 `openai`/`gemini`/`claude`/`grok` 与 `kimi`；`zhipu_engine` 仅 `zhipu`；`metaso_scope` 仅 `metaso`。`searxng_mode` 枚举 `local`/`custom`/`public`（缺省 `local`）；`local` 使用 `endpoint`（合法 http/https URL 且**拒绝 userinfo**），`custom` 使用 `endpoints`（非空且每项是合法 http/https URL 且**拒绝 userinfo**——`parsed.User != nil` 即拒绝，现有 SSRF URL 校验不检查 userinfo，见 `common/ssrf_protection.go:409-425`），`public` 忽略 `endpoint`/`endpoints`；`searxng_language` 仅 `searxng` 可用，缺省 `auto`（或锁定 locale，实现时归一）；`searxng` 在链中（`provider=="searxng"` 或 `provider_order` 含 `searxng`）且 `enabled==true` 时，`local` 必须已有 `endpoint`（控制台示例 `http://127.0.0.1:8888`，阶段 0 把容器 8080 映射到宿主 8888；落库为空即校验失败）、`custom` 必须已有非空 `endpoints`（`enabled=false` 时允许先保存空端点）；`endpoint`/`endpoints` 仅 `searxng` 可用。`credential_env` 与 `fetch_cookie_map_env` 必须匹配 `^[A-Z][A-Z0-9_]*$`（只允许环境变量名，拒绝 `sk-...` 这类密钥形态）；`bing_market` 空或匹配 `^[a-z]{2}(-[A-Z]{2})?$`；`region` 空、匹配 `^[a-z]{2}-[a-z]{2}$` 或 `wt-wt`；`safe_search` 枚举 `off`/`moderate`/`strict`；`model`/`zhipu_engine`/`metaso_scope` 空或非空字符串（空 = 使用默认值）；`base_url` 是 **API 基址而非完整端点**：空或合法 http/https URL（拒绝 userinfo、查询串与 fragment）；网关只在其后追加该后端固定的接口路径（模型内置 4 个为 `/responses`、`/interactions`、`/messages`；`kimi` 为 `/tools/search`），**不得把基址当作完整端点、也不追加用户可控路径**；国际站填 `https://api.moonshot.ai/v1`，空 = 该后端默认基址；`platforms` 元素必须是 10 个平台 id 之一且不重复；`fetch_cookie_groups` 元素非空且不含通配符；`fallback_on` 元素必须在六类内；`total_timeout_ms` 与 `timeout_ms` 各自范围校验（总预算是硬上限，不要求 >= `timeout_ms`）；`fetch_timeout_ms` 校验 1000-60000；`max_fetch_chars` 校验 1-60000；`cache_ttl_minutes` 校验 0-5；`multi_max_engines` 校验 1-10；`unmatched_tool_policy` 枚举校验；数值范围校验；`billing_tool_name` 必须通过存在性校验。**校验失败返回错误、不落库**。

**跨配置联动校验的落点（R22）**：`validateOptionValue` 只做单键语法与当前状态检查；它看不到同一批 `UpdateOptions` 中尚未发布的另一个候选值（`model/option.go:271-286` 逐键校验后才写库）。**结构改动**：`UpdateOption`（`:236-243`）与 `UpdateOptions` 目前都是先校验、后加 `optionWriteMutex`（`:245`/`:289-290`）；须在锁内对候选合并快照做二次校验（或把校验移入锁内），否则方案语义无法实现。新增"候选合并快照"校验函数：以当前 `config.SnapshotOf` 为底、叠加本批归一化后的候选值，校验 `search_setting.billing_tool_name` 在合并后的工具价格键集合中（含默认价），且删除价格键时不得使当前引用的 `billing_tool_name` 悬空；在 `optionWriteMutex` 内、写库事务之前执行，单键 `UpdateOption`（`:236-243`）与批量 `UpdateOptions` 都走同一函数；失败即返回错误、不落库。启动 `LoadFromDB` 后对存量组合做一次诊断（不匹配记错误日志）；运行时仍以 `HasToolPrice` 兜底（§3.5）。

**`billing_tool_name` 的存在性校验（R5）**：`GetToolPriceForModel`（`setting/operation_setting/tools.go:151-172`）对"键不存在"与"显式免费"都返回 0，且默认价恒合并——无法据此判断键是否存在。需在 `tools.go` 新增 `HasToolPrice(toolName string) bool`（查合并后的工具级键：默认键或任意 `tool:model*` 前缀）与 `ResolveToolPriceForModel(toolName, modelName string) (float64, bool)`（按“最长前缀 → 默认键”解析并区分“未配置”与“显式 0”）；并做两道校验：保存 `search_setting` 时要求 `HasToolPrice(billing_tool_name)`；保存 `tool_price_setting.prices` 时若删除了 `search_setting.billing_tool_name` 当前引用的键且没有默认价兜底，同样校验失败。**运行时兜底**：计费前若 `!HasToolPrice(toolName)`，显式报配置错误（500/502 错误信封），不得按 0 免费放行。

**未知子键必须拒绝**：`setting/config/config.go:274-387` 的 `updateConfigFromMap` 对未知键静默忽略、解析失败 `continue`。校验钩子须在 `search_setting.` 前缀下显式拒绝不在上表内的子键，否则拼错的子键（如 `search_setting.endpiont`）会写库并被永久忽略。`providers` 是 map，按 JSON 存储（`configToMap`/`updateConfigFromMap` 的 Map 分支），`common.Unmarshal` 对条目内未知字段默认忽略——校验钩子必须先把原始 JSON 解成 `map[string]map[string]json.RawMessage`（`json.RawMessage` 可作类型引用，解码仍走 `common.UnmarshalJsonStr`），逐层拒绝未知后端 id 与未知字段。

**密钥约束**：`providers.<id>.credential_env` 存环境变量名不存密钥（顶层不再有 `credential_env`）；该字段不以敏感后缀结尾（`env`），`controller/option.go:80-85` 不过滤 `providers`，Root 可读回（值仅为变量名）。正则 `^[A-Z][A-Z0-9_]*$` 拒绝 `sk-...` 这类密钥形态被误填。各后端的规范环境变量名见 §3.9.4；`credential_env` 为空时使用规范名。将来若要存 key 本身，字段名会命中过滤，须走"只写不读"。

### 3.3 通道 A：显式端点契约

统一约定：`search_setting.enabled=false` 时本节所有端点与边车钩子一律不生效（总开关优先于分开关）；全部 `POST`；`Content-Type: application/json`（fetch 响应除外）；鉴权 `middleware.TokenAuth()`（Bearer；**`x-api-key` 映射只在 path 含 `/v1/messages` 或 `/v1/models` 时生效**，`middleware/auth.go:456-462`；CCR 端点若要接受 Anthropic 风格 key 必须扩展该判断并把 `middleware/auth.go` 计入改动面，否则 401）；限流 `middleware.SearchEndpointRateLimit()`（独立 mark `SW`，**必须紧随 `TokenAuth`**，`middleware/rate-limit.go:333-360` 对 `id==0` 返回 401；**注意 `SEARCH_RATE_LIMIT_ENABLE=false` 时该中间件直接放行**，`common/init.go:150-152`——验收必须覆盖默认开启与显式关闭两种配置）；**不挂 `Distribute`**（无 model 会 400）；请求体上限 64KB（超限 413）——**引擎级解压中间件只给到 `MAX_REQUEST_BODY_MB`（默认 128MB，`common/init.go:194-199`），64KB 必须由 handler 用 `http.MaxBytesReader` + `common.ReadAllWithLimit` 实现，作用于解压后大小**。

**Kimi**（`enable_coding_endpoints`）：

```
POST /coding/v1/search
请求: {"text_query":"...","search_mode":"links"}   // 2.10.0 发 text_query + search_mode；旧客户端只发 text_query
响应: {"search_results":[{"site_name","title","url","snippet","content","date","icon","mime"}]}   // 客户端只消费 title/url/snippet/date/site_name
成功: 必须恰好 HTTP 200
错误: HTTP 502 {"error":{"message":"...","type":"search_backend_error"}}

POST /coding/v1/fetch
请求: {"url":"https://..."}
响应: 纯文本 markdown，Content-Type: text/markdown; charset=utf-8
成功: 同样必须恰好 HTTP 200
```

`search_mode` 的处置：handler 接受该字段但只支持默认语义；出现未知取值时忽略并记日志（不因未知字段 400，也不改变搜索行为）——**不得用严格白名单解码把当前客户端挡在门外**。客户端在 fetch 非 200 后会回落本地直连抓取（§1.2），这不在网关控制范围内，记入 §6。

**Codex standalone**（`enable_codex_standalone`）：

```
POST /v1/alpha/search
请求: {"id","model","input","commands":{"search_query":[{"q":"...","recency":N,"domains":[...]}, ...]},"max_output_tokens":null}
响应: {"output":"<面向模型的文本摘要>","results":[{"title","url","snippet"}]}
```

处理规则：`commands` 是**按命令名索引的对象**（二进制错误串 `search commands schema must be an object`），不是 `[{type,query}]` 数组；对 `search_query` 数组逐项取 `q` 搜索（可选 `recency`/`domains`），**单次 `search_query` 上限 4**（0.177.4 文案：`Use at most 4 queries in \`search_query\` per call`）。其余命令（`open`/`click`/`find`/`screenshot` 等）返回 501 + 明确文案。上游 `789c97019:relaykit/dto/alpha_search_request.go` 只定义 `Model/Id/Stream/RawBody`，不定义 `commands`——请求形状取自 codex 二进制，属**未端到端验证**。响应 `SearchResponse` 确为 3 字段，`output`/`results` 已确证，第三字段名未解析；`results[]` 条目字段名（`snippet`）未确证（§6 第 2 条）。

**Claude Code CCR**（`enable_worker_endpoints`）：

```
POST /v1/code/sessions/{id}/worker/web-search
请求: {"query","allowed_domains?","blocked_domains?","search_profile?"}
响应: {"results":[{"title","url","snippet?"}], "error":null}   // 错误时 error 字段填 {error_type,error_message}
      默认超时 40s（可被客户端环境变量覆盖）；错误信封 error_type 须匹配 ^\w{1,64}$ 才透传，error_message 客户端截断 1024 字符

POST /v1/code/sessions/{id}/worker/web-fetch
请求: {"url"}
响应: {"url","destination_url?","title?","text","content_type?","error?}
      客户端取 text 为正文，content_type 缺省视为 text/plain
```

`search_profile` 接受但忽略（记入日志）；fetch 内核与 Kimi fetch 统一调 `search.Fetch`（§3.1），禁止复制两份 SSRF 逻辑。`sessionId` 不校验存在性（仅作路径参数，不入日志原文）。

**网关原生搜索 API（通道 D，M10）**：承载 dsh 插件里没有客户端协议契约的能力（显式 engine、timeRange、platform/video、advance_fetch、multi）。全部 `POST`（manual 为 `GET`）、`TokenAuth()` + `SearchEndpointRateLimit()`、64KB 请求体上限、不挂 `Distribute`、按 M2 计费；handler 按当前配置检查开关：`enable_search_api=true` 才可用（关闭时返回 404 JSON，不依赖重启；fetch 另需 `allow_fetch=true`）。错误信封与 Kimi 端点一致：`{"error":{"message":"...","type":"search_backend_error"}}`。`UsingGroup=="auto"` 显式 400。

```
POST /v1/search
请求: {"query","max_results?","time_range?","engine?","engines?","language?","allowed_domains?","blocked_domains?"}
  - engine: 必须在「`provider` + `provider_order` + `explicit_engine_allowlist`」内（`auto`/`multi` 也必须已启用），否则 400；缺省用配置 provider；显式 engine 只改变首选，仍按 §3.9.2 回退链执行
  - engines: 仅 engine=multi 时有效；显式并发引擎列表（去重、过滤禁用，元素同样受 `explicit_engine_allowlist` 约束），缺省用 auto 路由前 multi_max_engines 个
  - time_range: day|week|month|year、12h/3d/2w/2mo/1y、YYYY-MM-DD；非法值忽略并记 note
响应: {"provider","results":[{"title","url","snippet","site_name?","date?","seen_in?"}],"answer?","note?","truncated?","cache?":"hit"|"miss"|"disabled"}

POST /v1/search/platform
请求: {"platform","query","max_results?"}   // max_results 默认 5、上限 10；platform 必须在 platforms 内
响应: {"platform","results":[{"title","url","snippet"}],"note?"}

POST /v1/search/video
请求: {"query","source?","max_results?"}   // source: bing|ddg；缺省 bing→ddg 依次合并；默认 5、上限 10；需 enable_video_search=true
响应: {"provider","results":[{"title","url","snippet"}],"note?"}

POST /v1/search/fetch
请求: {"url","selector?","fields?","mode?","max_chars?"}
  - mode: markdown（默认）| text；max_chars 默认配置 max_fetch_chars、上限 60000
响应: {"url","final_url","title?","content_type","markdown?","text?","extracted?":[{"label","value"}],"scope?","truncated","note?"}

GET /v1/search/manual?topic=
响应: {"topic","text"}   // topic=list 枚举静态主题；不含 engines 清单；不计费
GET /api/option/search/manual?topic=   // RootAuth；engines 主题动态读当前配置
```

`/v1/search` 的 `note` 承载回退/跳过/局限说明（对应插件 `content` 中的 Note），客户端协议端点（Kimi/Codex/CCR/边车）不输出该字段。`/v1/search/platform` 的 `platform` 必须在 `platforms` 白名单内，未知或禁用返回 400；`platforms=[]` 时该端点全部平台均返回 400。`/v1/search/video` 需 `enable_video_search=true`，关闭时返回 404；全部源为空返回 502（不返回空成功）。平台/视频上游错误统一 502，参数错误 400。

**管理端引擎测试**：`POST /api/option/search/test`（`middleware.RootAuth()`），请求 `{"engines?":[],"query?","time_range?","max_results?"}`；缺省测试所有非显式专用且已启用后端（**不含** `auto`/`multi` 虚拟模式；显式列出时才测），显式列出时按列出执行（模型内置与付费后端只有显式列出才测）；响应固定为 `{"results":[{"engine","status":"ok"|"fail"|"disabled","results?","engine_used?","sample_title?","sample_url?","note?","error?","failure_class?"}]}`。逐引擎 `context.WithTimeout(60s)`，整批总预算 120s、最大并发 3；复用 `service/search` 的单引擎执行与失败分类，0 结果重试一次；不计费、不写消费日志、不触发限流；未配置 key 返回 `fail` 且 `error` 说明缺哪个环境变量。应用日志记 admin 用户 ID、引擎列表与状态，不写 query 原文。前端设置页"测试引擎/测试全部引擎"按钮调用该接口。

**SearXNG 实例探测（`POST /api/option/search/probe`，RootAuth）**：对应 dsh settings bridge 的 `searxng-probe`。请求 `{"urls":[]}`（最多 20 个，必须是合法 http/https 且拒绝 userinfo）；逐 URL 以 `GET {base}/search?q=hello world&format=json` 探测，5s 超时、最大并发 5，返回 `{"results":[{"url","ok","latency_ms","status?","results?","hint?"}]}`。HTTP 200 且 JSON `results` 是数组才算可达，0 结果不判失败；200 但非 JSON 给 `settings.yml` 放行 json 的提示。探测不计费、不写消费日志、不触发 SearchEndpointRateLimit；日志不写候选 URL 的完整路径/查询串。前端设置卡"探测实例/设为首选"调用该接口；候选地址只在管理员点击保存后写入 `providers.searxng.endpoint/endpoints`。

### 3.4 通道 B：Claude 边车仿真（本次最高价值项）

**识别条件**（`relay/claude_search_sidecar.go`，保守判定，宁漏勿误）：

1. `len(req.GetTools()) == 1`，且该工具 `type` 以 `web_search` 开头（覆盖 `web_search_20250305`）；
2. `tool_choice` 反序列化后 `Type == "tool"` 且 `Name` 等于该工具 `name`；或者 **`tool_choice` 缺省且下面的消息条件也命中**（dsh 的内置 web 搜索 `dsh-web-search-deepseek` 不发该字段）。缺省 `tool_choice` 而消息不匹配时保持非边车放行，不改走 `unmatched_tool_policy`；显式给了其它选择（`auto`/`any`/其它工具）一律非边车；
3. `len(Messages) == 1`、`Role == "user"`、正文以 `Perform a web search for the query:` 开头（用于提取 query）。

三条全中 → 本地应答。**1、2 命中而 3 不中**（客户端换措辞）：按目标渠道分两类——**目标渠道的适配器原样保留 Anthropic 搜索工具时透传**（基线行为、非静默降级）；**其余渠道**按 `unmatched_tool_policy` 处理（默认 400，文案注明"内置搜索工具只支持边车形态"）。**不依赖 system 提示词**（C3）。

**"目标渠道保留工具"的判定谓词（本轮新增，单一私有函数）**：`info.ApiType ∈ {APITypeAnthropic, APITypeAws, APITypeVertexAi}`。依据：`relay/relay_adaptor.go:58/80/92` 为三者注册的适配器中，`relay/channel/claude/adaptor.go:27-31` 先 `ensureDeepSeekThinkingEcho` 再返回（tools 不改写）、`vertex/adaptor.go:95-103` 只复制并改模型名、`aws/adaptor.go:42-50` 只转换消息内媒体，均不改写 `tools`。`info.ApiType` 由 `InitChannelMeta` 从 `common.ChannelType2APIType` 推导（`relay/common/relay_info.go:462`），不得另写渠道清单。

**开关门控**：`TryHandleClaudeSearchSidecar` 在任何识别与扣费动作之前先读 `config.SnapshotOf[SearchSetting]("search_setting")`；仅当 `enabled==true && enable_anthropic_sidecar==true` 才进入识别流程，任一为假都返回 `handled=false` 走原 relay 路径（既有透传行为不变）。`search_setting.enabled=false` 的总开关同样优先。

**拦截位置（R1 修正，最重要）**：不在 `ClaudeHelper` 内。控制器在调用 `ClaudeHelper`（`controller/relay.go:354`）之前已执行 `beginResponsesStreamRelayAttempt`（`:348`）与 `addUsedChannel`（`:349`），在 `ClaudeHelper` 里返回无法满足"未发上游不进 `use_channel`"。改为在 `controller/relay.go` 的渠道重试循环内、**`relayInfo.IsStream` 还原（`:328`）之后、`if relayInfo.Billing == nil { firstDispatchPrice... }` 预扣块（`:330-344`）之前**插入钩子。**该位置晚于 `ModelPriceHelper`（`:253`）**：模型计价已经完成，钩子只绕过模型预扣，不能声称"没有模型计价"；未定价模型（且未接受未定价模型）在 `:253-256` 就已 400，边车不可用，须配置价格或接受未定价模型（文档写明）。

```
if relayFormat == types.RelayFormatClaude {
    if handled, apiErr := relay.TryHandleClaudeSearchSidecar(c, relayInfo); handled {
        newAPIError = apiErr
        if apiErr == nil { return }
        break   // apiErr 必须带 ErrOptionWithSkipRetry
    }
}
```

命中后的效果：**没有模型预扣**（主计价 `ModelPriceHelper` 已在 `:253` 执行；未定价模型在钩子前 400）、没有 `addUsedChannel`、没有 `beginResponsesStreamRelayAttempt`；边车按 §3.5 自建可退款计费会话收搜索费。搜索失败时 `apiErr` 带 `ErrOptionWithSkipRetry` 且**不是 `ChannelError`**（R6：否则默认重试范围 100-199 + 300-599（`setting/operation_setting/status_code_ranges.go:38-42`）会再跑一遍本地搜索并把搜索故障记成渠道错误）；`break` 后控制器 defer 走 `newAPIError != nil` 分支：`Billing.Refund`（会话已由边车自己退款，二次调用幂等）与 `ReleaseChannelHealthProbe`。成功时 `return` 前控制器 defer 会调 `finalizeRelayChannelHealthProbe(succeeded=true)` → `MarkChannelHealthProbeSuccess`，但边车已在返回前对半开探针调 `ReleaseChannelHealthProbe`（`state.Probe` 被清空后 `MarkChannelHealthProbeSuccess` 在 `:63` 早退），所以**半开探针不会被记成成功**。边车实现须在 `apiErr == nil` 前完成该释放；须有测试钉住"半开探针命中边车后状态为已释放、未标记成功"。

**三条连带事实（本轮复核更新）**：

1. 预扣与退款：钩子位于模型预扣之前（主计价已执行），**不存在模型预扣泄漏问题**；搜索费预扣由边车自己的 `PreConsumeBilling` 完成（§3.5）。
2. **边车仍走 `Distribute`（定案：接受此前提）**：`/v1/messages` 组挂 `Distribute`（`router/relay-router.go:94-98`），无匹配渠道由 `Distribute`/`getChannel` 失败（当前是 503/500，不是 404；`middleware/distributor_model_not_found.go` 的 404 辅助函数只有测试调用）——**该 model 必须可路由且已定价**，文档不宣称"零配置主线"。
3. **边车会额外消耗用户的模型请求限流**：`/v1/messages` 所在组在 `Distribute` 之前挂 `middleware.ModelRequestRateLimit()`（`router/relay-router.go:69-73`，`TokenAuth` 之后）。该中间件按**用户**计数（有分组独立限流配置时按 `userId:group`，均不含 model：`middleware/model-rate-limit.go:296-306`），默认关闭（`setting/rate_limit.go:11`），启用后默认 1000/分钟。**每次边车搜索都会占用一次模型请求额度**——这是接受 `Distribute` 前提的连带代价，须在阶段 3 验收观察真实用量，不可声称"边车不消耗模型额度"。

**处置决定（本轮定案）**：

- **计费**：边车在钩子内自建可退款计费会话：`PreConsumeBilling` → 执行搜索 → 写响应成功后 `SettleSearchQuota(reservedQuota=q, actualQuota=q, requestedCount=1, okCount=1)`（`q=ComputeSearchQuota(snapshot, 1)`，§3.5）。**仅 Provider 执行阶段失败**（搜索失败、客户端中断、响应写出失败）才 `Billing.Refund`；进入结算阶段后禁止退款（R18 状态机见 §3.5）。不依赖模型预扣，不调用 `PostTextConsumeQuota`。
- **渠道用量**：钩子在 `addUsedChannel` 之前，`use_channel` 不含所选渠道；**渠道 `used_quota` 也不累加**（本地未发上游）。
- **半开探针**：命中边车且 `state.Probe != nil` 时调 `service.ReleaseChannelHealthProbe(c, relayInfo)`，不标记成功。
- **阶段 3 验收断言**：边车请求结束后余额只减搜索费（预扣与实收一致）、`use_channel` 不含该渠道、渠道 `used_quota` 未增、半开探针未被记为成功、消费日志有对应行、用户 `used_quota` 与请求计数各加一次。

**流式响应**（`text/event-stream`，逐事件 `Flush()`）：

```
event: message_start
data: {"type":"message_start","message":{"id":"msg_<rand>","type":"message","role":"assistant","model":"<req.model>","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":0,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_<rand>","name":"web_search","input":{}}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"<escaped>\"}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result","tool_use_id":"srvtoolu_<同一 id>","content":[{"type":"web_search_result","title":"...","url":"https://..."}]}}

event: content_block_stop
data: {"type":"content_block_stop","index":1}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":0}}

event: message_stop
data: {"type":"message_stop"}
```

关键约束：`server_tool_use.id` 与 `web_search_tool_result.tool_use_id` 必须一致（客户端用 tool_use_id 反查 query）；index 从 0 递增；每事件形如 `event: <type>\ndata: <单行JSON>\n\n`；**`input_json_delta.partial_json` 必须含字面键 `"query"`**（客户端用正则 `"query"\s*:\s*"((?:[^"\\]|\\.)*)"` 抠查询，不可写成 `q`）；`web_search_result` 建议带可选 `snippet`；`message_delta` 的 usage 为累积值；**不产出 `encrypted_content`**。

**非流式**：`stream != true` 时返回等价单条 JSON message（同内容的 `content` 数组）。失败时**边车不自己写错误体**，由控制器统一写出（见下）；最终形态为 Anthropic 标准错误信封 `{"type":"error","error":{"type":"api_error","message":"..."}}`（HTTP 502），不得返回空 `content` 冒充成功。**边界**：客户端支持 `type=="assistant"` 非流式响应，但网关侧该分支未经真实客户端验证（§6 第 9 条）。

**失败语义（R17 修正：边车绝不自己写错误帧/错误体）**：Provider 失败时边车不写任何响应，退款并返回带 `ErrOptionWithSkipRetry` 的 `apiErr`（非空 message、非 `ChannelError`）。控制器最外层 defer 在 `newAPIError != nil` 时调 `writeRelayErrorResponse`（`controller/relay.go:169-180,575-657`）：Claude 分支在尚未写出任何帧时回 `{"type":"error","error":ToClaudeError()}` JSON（HTTP 502，SSE 头已重置），已写出帧时补一个 `ClaudeErrorEvent`——一次失败只产生一个错误输出。边车自己写错误再返回错误会双写，禁止。**失败路径必须退款**（仅 Provider 阶段）。**客户端中断**：Provider 调用用 `c.Request.Context()`；上下文取消视为 Provider 阶段失败（退款、不记成功）。**响应写出失败**（流式中途写失败）同样按 Provider 阶段失败处理（退款、返回错误，由统一写错误路径收尾）。**结算时机**：响应全部写出并 Flush 成功后才进入结算阶段；结算阶段失败按 §3.5 处理（不退款、不重试）。

### 3.5 计费

统一按次计费（公式与 `service/text_quota.go:128-196` 的工具附加费同口径）：

```
quota = round(price_per_1k / 1000 * call_count * common.QuotaPerUnit * groupRatio)
price_per_1k = operation_setting.GetToolPriceForModel(billing_tool_name, modelName)
groupRatio   = relay/helper/price.go:39-65 HandleGroupRatio 的结果
```

`common.QuotaPerUnit` 默认 `500*1000`（`common/constants.go:44`），但可被 DB option `QuotaPerUnit` 覆盖（`model/option.go:703-704`，校验 `:827`）；计费按运行时值计算，不写死 5000。

**四条腿缺一不可（R2/R3 修正）**：资金腿（钱包或订阅）、令牌腿（令牌额度）、用户用量统计（`model.UpdateUserUsedQuotaAndRequestCount`）、消费日志（`model.RecordConsumeLog`，参数见 `model/log.go:442-455`）。`SettleBilling` 与 `PostConsumeQuota` 只做前两腿，**不得只调它们**。全部收敛到 `service/search_billing.go`：

- **请求级价格快照**：准入时用 `ResolveToolPriceForModel(toolName, modelName)` 解析价格及存在性，并冻结 `price_per_1k`、运行时 `QuotaPerUnit` 与 `groupRatio`；预扣和结算都使用同一快照。工具级 `HasToolPrice` 不能代替当前 (tool, model) 的存在性判断；不存在即配置错误，不按 0 免费。计算 helper `ComputeSearchQuota(snapshot SearchPriceSnapshot, count int) (int, error)` 按 `round(price_per_1k/1000*count*QuotaPerUnit*groupRatio)` 整体舍入，不用 `count * round(单次额度)`。拒绝负 count、非有限值、负值与 int 溢出；count=0 返回 0。
- `ReserveSearchQuota(c, relayInfo, quota) *types.NewAPIError`：金额大于 0 时设置 `relayInfo.ForcePreConsume=true` 后调 `service.PreConsumeBilling`，禁用信任用户的零预扣旁路（`service/billing_session.go:614-644`），成功后取 `Billing.GetPreConsumedQuota()` 作为实际 `reservedQuota`。**显式免费或舍入金额为 0 是独立已定价分支**：不建资金会话、不走 `SettleBilling` 的旧回退，成功仍写额度 0 的用户统计与消费日志；没有价格键仍拒绝。正金额余额不足返回 403 + `ErrorCodeInsufficientUserQuota`。
- `SettleSearchQuota(c, relayInfo, reservedQuota, actualQuota, requestedCount, okCount int) error`：额度与次数明确分开；`actualQuota=ComputeSearchQuota(snapshot, okCount)`，**不得把 `okCount` 当金额传给 `SettleBilling`**（`service/billing.go:105`）。依次执行并收集错误，不提前返回：
  1. 正金额会话调用 `SettleBilling(c, relayInfo, actualQuota)`；免费分支跳过。金额大于 0 却没有会话是内部错误，不进入旧 `PostConsumeQuota` 回退。进入结算后禁止 `Refund` 与重试搜索。
  2. 确定 `chargedQuota`：免费分支为 0；会话 `IsSettled()==true` 时取 `SettledQuota()`，**包括资金已提交但令牌调整失败的情况**。`Settle` 报错且会话未结算时暂按 `reservedQuota` 记录，标 `quota_provisional=true` 与 `reconcile_required=true`，不声称它已证明资金实收。资金提交失败或提交回执丢失时，令牌腿可能已经调整，不能写成“完整预扣仍在”（`service/billing_session.go:72-158`）。任一结算错误都需对账。
  3. `model.UpdateUserUsedQuotaAndRequestCount(userId, chargedQuota)` 只加用户腿，不加渠道腿；失败记 `usage_stats_error`。不能用会同时加渠道的 `RecordUsageStats`（`service/billing.go:37-48`）。
  4. `model.RecordConsumeLog`：`ChannelId:0`，`ModelName` 为本次计价模型，`Quota=chargedQuota`，令牌字段同文本请求；`Content` 写“内置搜索本地执行：provider=..., 成功=N/请求=M”，不写 query 原文。`Other` 记录冻结价格、`precharged`、`actual_quota`、`ok_count`、错误字段、`quota_provisional`、`reconcile_required`；通过 `Billing.SettledTokenQuota()` 另记 `settled_token_quota` 与 `token_leg_settled`（false 不表示 token 金额是 0）。结算错误或统计错误另写含 requestId、用户/令牌 ID、金额与两腿状态的持久化错误日志，不受消费日志开关限制。`RecordConsumeLog` 无返回值且受 `LogConsumeEnabled` 门控（`model/log.go:457-460`），只在开关开启时要求一行消费日志；其数据库写入可靠性沿用现有框架，不宣称四腿原子提交。返回 error 仅供调用方记录，不能据此退款。
- `RefundSearchQuota(c, relayInfo)`：仅对已建会话调用 `Billing.Refund(c)`（`service/billing_session.go:221`）；免费分支无资金可退。退款异步且幂等，测试等退款排空后再断言金额。
- **结算状态机（R18/R19，M2 对齐）**：单查询在搜索、响应写出或取消阶段失败时退款；响应写完后进入结算，禁止再次退款。缓存命中跳过上游调用但仍按该查询收费；缓存异常记日志并按未命中处理。Codex 多查询逐条执行，成功查询数为 `okCount`；首次失败停止后续查询并返回含失败序号的错误。`okCount>0` 时按冻结快照换算金额并结算已成功部分，只有 `okCount==0` 才退款整笔。部分失败的错误信封不撤销先前已成功查询的费用；若整个响应写出失败或客户端取消，按响应失败规则退款整笔。单查询、multi、平台、视频与 fetch 的 requestedCount 都是 1。

**调用方**：

- 通道 B（边车）：`relayInfo` 来自请求上下文；groupRatio 由 relay 包内 `helper.HandleGroupRatio(c, relayInfo)` 解析（`relay/helper/price.go:39-65`，含 `auto_group` 与 `GetGroupGroupRatio` 专属倍率）。流程：识别 → `ReserveSearchQuota(ComputeSearchQuota(snapshot, 1))`（先检查计算错误） → 搜索 → 写响应 → `SettleSearchQuota(q, q, 1, 1)`；仅 Provider 阶段失败（含客户端中断、响应写出失败）才 `RefundSearchQuota`。
- 通道 A（无 model 端点）：用 `relaycommon.GenRelayInfoOpenAI(c, &dto.BaseRequest{})` 构造 `relayInfo`（已带 `UserId`/`TokenId`/`TokenKey`/`TokenUnlimited`/`UserGroup`/`UsingGroup`/`UserSetting`/`RequestId`，`relay/common/relay_info.go:752-812` 构造，`UserSetting` 在 `:834-837`），由 controller 调 `helper.HandleGroupRatio` 求 groupRatio，按**已知调用条数** n（Kimi 1、CCR 1、Codex `len(search_query)`）`ReserveSearchQuota(ComputeSearchQuota(snapshot, n))` → 执行 → `SettleSearchQuota(reservedQuota, actualQuota, n, okCount)`（`actualQuota` 按 `okCount` 同公式换算，见状态机）；0 成功才退款。**`ModelName` 口径**：Codex 取请求 `model`（空则 `codex-search`），Kimi/CCR 固定 `search:<endpoint>`（如 `search:kimi`、`search:ccr`），通道 D 固定 `search:native`；`tool:model*` 前缀价按该 ModelName 匹配（可用 `web_search:search*` 覆盖所有无客户端 model 的搜索端点），未配置前缀时按默认价；文档写明。
- 通道 D（网关原生端点）：同通道 A 构造 `relayInfo` 与 groupRatio；`/v1/search`、`/v1/search/platform`、`/v1/search/video`、`/v1/search/fetch` 各按 1 条预扣，成功结算、Provider 阶段失败退款；`/v1/search/manual` 不计费。**`ModelName` 固定 `search:native`**（无客户端 model；`tool:model*` 前缀价可覆盖 `search:*`，未命中且无默认键时按运行时失败，不按 0 免费）。
- **`auto` 组（定案；第一轮定级 P1，CR 按影响降为 P2）**：通道 A 与 D 不挂 `Distribute`，`TokenAuth` 写入的 `UsingGroup` 可能仍是字面 `auto`（`middleware/auth.go:541-561`），`HandleGroupRatio` 只有 `auto_group` 被选路写入时才会解析成具体组。**定案：通道 A/D 在 `UsingGroup == "auto"` 时显式 400**（提示绑定具体分组或改用非 auto 令牌），不按未解析值计费。通道 B 经 `Distribute` 选路后 `auto_group` 已确定，不受影响。
- **免费模型**：钩子位于模型预扣之前（主计价已执行），免费模型与付费模型的搜索费路径相同，搜索费照收；不进入"无会话回退 `PostConsumeQuota`"路径。
- **计费单位 = 每个客户端查询成功服务一次（M2）**：`/v1/alpha/search` 每个 `search_query` 计 1 次（上限 4），Kimi/CCR/边车各 1 次；通道 D 每个成功请求计 1 次（`/v1/search`、`/v1/search/platform`、`/v1/search/video`、`/v1/search/fetch`；`/v1/search/manual` 不计费）；`provider=multi` 与 `multi` 模式仍按查询计 1 次（文档注明会放大网关侧上游调用量）；缓存命中按成功服务该查询计 1 次；模型内置引擎按查询计 1 次（网关调用上游模型产生的 token 成本由管理员承担，文档写明）。**回退链内部换后端、transient 重试、冷却跳过都不重复计费**；全部后端失败（`okCount==0`）退款不收费；fetch 失败（HTTP 错误、挑战页、超限）退款。Kimi 的 `limit` 只影响结果条数，不影响计费次数。**`request_count` 在进入结算阶段时按 HTTP 请求 +1**（`UpdateUserUsedQuotaAndRequestCount` 固定 +1，`model/user.go:1460-1474`；全失败退款路径不计数，与文本请求失败一致），`used_quota` 与消费日志金额按成功服务的查询数（部分成功且结算失败时按 charged 口径，见状态机）；消费日志按 HTTP 请求一行（R21），`Content` 记实际后端与失败链摘要（不写 query 原文）。
- **额度不足返回 403 + `ErrorCodeInsufficientUserQuota`**（`service/billing_session.go:509,516,691,697`）。**注意**：402 仍存在于 `relay/channel/openai/relay-openai.go:384`（上游错误帧映射），不要写成"全仓无 402"；本地额度不足一律 403。
- **价格 0 的语义**：0 同时表示"未配置"与"显式免费"（`setting/operation_setting/tools.go:151-172`）。由 §3.2 的 `HasToolPrice` 工具级校验 + 运行时 `ResolveToolPriceForModel` 区分：当前 (tool, model) 解析不到键即显式失败；显式把命中的键配成 0 才是免费。
- **既有缺口修复**：Claude 流式路径的 `server_tool_use.web_search_requests` 目前不计数（全仓唯一写入点 `relay/channel/claude/relay-claude.go:1628` 仅非流式；流式 `HandleStreamResponseData` `:1420` 不读 `Usage.ServerToolUse`），补齐流式 `message_delta` 的 usage 解析与计数写入；**须覆盖 Claude 与 AWS Bedrock 两条流式路径**（`relay/channel/aws/relay-aws.go:372` 的 `awsStreamHandler` 走同一流式处理）。**该修复只服务通道 C 透传计费，不得在通道 B 边车路径再设 `claude_web_search_requests`**，否则双重计费。

### 3.6 安全

- **fetch 端点复用既有 SSRF 基础设施，但私网策略独立**：用户传入 URL 走 `common.ValidateURLForFetch(rawURL, allowPrivate)`（在 `common/ssrf_protection.go` 新增薄封装；复用 scheme/端口/DNS 解析与错误文案，但 `allowPrivate` 由 fetch 策略显式传入，**不读全局 `AllowPrivateIp`**；不能直接调用 `ValidateURLWithFetchSetting*`，后者继承全局 allowPrivate），transport 使用新增 `common.WithFetchSSRFValidation(allowPrivate)`（per-request 标记与专用逐跳校验，并把解析得到的 validated IPs 放入 `common.WithValidatedURLIPs` 供 transport 做 IP pin，避免 DNS TOCTOU）而不是全局 `WithSSRFValidation`；`allowPrivate=false` 时即使全局 `AllowPrivateIp=true` 也拒私网，`EnableSSRFProtection=false` 且 false 时在 `search.Fetch` 入口 fail-closed。**必须用 `service.GetHttpClient()`**（默认客户端带 SSRF wrapper + IP pin，`service/http_client.go:432-450`；HTTP 代理客户端 pin=false `:506-508`，SOCKS 代理 pin=true `:577-579`——**不得自建裸 client 或用代理客户端替代**），且**父 context 取 `c.Request.Context()` 再 `WithTimeout(fetch_timeout_ms)`**（配置默认 15000ms；`RELAY_TIMEOUT` 默认 0（`common/init.go:125`）时 `GetHttpClient()` 无客户端超时（`service/http_client.go:435-439`）；`download.go:96` 已有 5 分钟兜底，不得把"照抄 Background 会永不超时"当先例）。`fetch_allow_private=true` 时仍复用 `service.GetHttpClient()` 的代理与连接池配置（在 `service/http_client.go` 增加内部克隆函数，保留底层 Transport 引用），只关闭私网地址拦截，保留逐跳校验、协议、端口白名单与 5 跳限制；不得另建裸 client 绕过代理配置。**策略矩阵**：`fetch_allow_private=false` 时以全局 `EnableSSRFProtection` 为前置，且私网判定固定拒绝（**不继承全局 `AllowPrivateIp=true`**，避免全局放宽把 fetch 一起放开）；`EnableSSRFProtection=false` 且 `fetch_allow_private=false` 时 handler 在创建请求前 fail-closed。`fetch_allow_private=true` 时用独立 validator/transport（不依赖全局开关），自行解析并 pin DNS、逐跳重检，仍拒绝非 http/https、非白名单端口与超 5 跳。两条路径都不得把 fetch 的私网策略委托给全局 `AllowPrivateIp` 或 `ValidateURLWithFetchSetting` 的 fail-open 分支。
- **SSRF 开关是 fail-open，`search.Fetch` 必须自己拒绝（P1）**：`common/ssrf_protection.go:549-551` 在 `EnableSSRFProtection=false` 时直接 `return nil, nil`，全局 `WithSSRFValidation` 标记的 transport 也只在开关开启时生效；fetch 使用独立的 `WithFetchSSRFValidation(allowPrivate)`，不受该开关影响（标记由 transport wrapper 在 `RoundTrip` 入口按 context 读取，校验时显式传入 `allowPrivate`，不读全局 `AllowPrivateIp`）。`search.Fetch` 入口先读 `GetFetchSettingSnapshot()`（所有 fetch 端点共用这一处），**`EnableSSRFProtection == false` 且 `fetch_allow_private == false` 时直接返回明确错误且不创建请求**（fail-closed）。`fetch_allow_private == true` 是管理员显式 opt-in，走独立 validator 的显式放宽路径（不依赖全局开关，仍强制 http/https、端口白名单、逐跳校验、5 跳、1MB 与超时）。回归测试覆盖：开关关闭 + `127.0.0.1` + 重定向链，断言上游 httptest 未收到请求；`fetch_allow_private=true` 时内网可达但非 http(s) 仍拒。
- **重定向上限（M11 统一为 5 跳）**：从 `service.GetHttpClient()` 浅拷贝 client（**拷贝后把 `Timeout` 置 0**：`InitHttpClient` 在 `RELAY_TIMEOUT>0` 时给共享 client 设了整体 `Timeout`（`service/http_client.go:441-445`），不置 0 会与本次 `context.WithTimeout(fetch_timeout_ms)` 冲突、在 `RELAY_TIMEOUT` 更短时静默截断；超时统一由 context 控制），复用同一 Transport 与连接池；`CheckRedirect` 在 `len(via)>5` 时拒绝第 6 跳，每跳用专用 `ValidateURLForFetch` 校验，不调用读取全局私网策略的 `checkRedirectWithRemoteDNSMode`。**上下文语义**：Go 1.27.5 的 `Client.do` 每跳新建 `Request{ctx:ireq.ctx}`，所以 fetch 标记必须放在初始请求 context；`*req = *req.WithContext(...)` 会修改当前跳的原对象且当前发送可见，但不能保证后续跳继承新增 context。transport 每跳读取初始 fetch 策略并重新解析、校验与 pin，不复用上一跳 IP。**敏感头**：origin 按 scheme、小写 host 与有效端口比较；跨 origin 或 https 降为 http 时仅保留 UA/Accept/Accept-Language，剥离 Cookie/Authorization/Referer。设置请求级 sticky 标志，越界后所有后续跳都剥离，不重新附加 Cookie，不设 CookieJar；net/http 会每跳复制初始 headers，仅剥一跳可能重新带回凭据。`stripChannelCredentialsOnCrossOriginRedirect` 仅剥头、不校验 URL，而且白名单含 Referer（`service/http_client.go:347-379`），不能直接拿来满足本节要求。既有框架 10 跳上限不改；测试覆盖 5 次允许、第 6 次拒绝、逐跳 SSRF、同 host 换端口/降级、跨域后再次跳转与返回原域时敏感头不恢复。
- **搜索后端 base_url 属可信配置**（管理员填），不打 `WithSSRFValidation`（否则内网部署被端口白名单/私网拦截打死，`service/http_client.go:108-110` 同款理由）。接受该信任模型（与既有渠道 base_url 同级），补偿控制：scheme 限 http/https 且**拒绝 userinfo**（现有 URL 校验不查 userinfo，须显式判断）；**上游响应体绝不进入客户端可见错误信息**（`endpoint` 由 Root 配置、任意 token 触发，等同 Root 级 egress；P1：userinfo 拒绝与错误体不回显须有测试）；错误与日志经 `common.MaskSensitiveInfo`。**测试须用含秘密标记字符串的上游错误体，断言 HTTP 错误、应用日志与消费日志三处均不含原文**；Cookie 表同样用唯一 canary 标记串，断言错误、日志与消费日志均不含。
- 抓取响应长度上限 1MB、抓取超时取 `fetch_timeout_ms`（默认 15000ms；handler 填入 `FetchOptions.Timeout`，父 context 取 `c.Request.Context()`）；**长度上限用 `common.ReadAllWithLimit`（超限报错，`common/io.go:22-46`）而非 `io.LimitReader`（静默截断）**。内容类型按 §3.9.9 分派：HTML/XML 转 Markdown 或文本，JSON、RSS/Atom 及其他类型按文本透传并在 `note` 标明（不再一律 415；只有挑战页、超限、非 2xx、超 5 跳等才报错）。**搜索后端响应体同样加 1MB 上限**，测试名与断言用"超限拒绝"（初稿里的 `TruncatesAt1MB` 预期与现 helper 冲突，不得沿用）。
- **默认 egress 只到显式列出的后端（M3）**：只有 `provider`、`provider_order` 与 `explicit_engine_allowlist` 中列出的后端可被调用；`providers` 里出现但未列出的条目不会触发请求。默认配置只有 `searxng`，不会把用户查询发给任何第三方；平台/视频另有 `platforms=[]` 与 `enable_video_search=false` 默认关闭。验收须断言"未列出的后端零请求"，并覆盖请求 `engine` 不在启用集合/白名单时 400、上游零请求。
- **抓取增强（全量移植 dsh advance_fetch，§3.9.9）**：响应解码按 `Content-Type charset → BOM → 前 2KB <meta charset> → utf-8`，`gb2312/gbk/csgb2312/gb13000` 映射 `gb18030`（用已在 `go.mod` 的 `golang.org/x/text`）；200 状态且含挑战文案（captcha/just a moment/checking your browser/请完成安全验证/验证码等）且正文 <1500 字符判为失败而非正文；输出截断上限默认 20000、请求可调到 60000（`smartTruncate` 按行/空格切、代理对安全、未闭合围栏回退）；相对链接按最终 URL 绝对化并剥离 `utm_*`/`gclid`/`fbclid`/`mc_eid`/`igshid`；`selector`/`fields`/`mode=text`/RSS/JSON 透传/frameset 与 JS 壳 note 按 §3.9.9。**重定向按 dsh 语义最多 5 跳、逐跳复检**（全部 fetch 端点共用 `search.Fetch` 的 5 跳上限，实现见上条）。
- **Cookie 表与 UA/Referer（M11）**：`fetch_cookie_map_env` 只存环境变量名，变量内容为逐行 `域名 cookie串`（`#` 注释、空行跳过，行内首个空白分隔）；域名解析时小写化并剥前导点，匹配用相等或 `.域名` 后缀；每次 fetch 调用解析一次，按目标 host 匹配，**重定向换域即丢弃**；**只在 https 请求上附加 Cookie**（http 请求即使 host 命中也不发）。`fetch_cookie_enabled=false` 时完全不读 Cookie 表；为 true 时仅 `fetch_cookie_groups` 内的用户可带 Cookie（按 `relayInfo.UsingGroup` 匹配；`auto` 已在上游 400），目标 host 命中条目但用户组不在列表时返回 403（不静默降级为无 Cookie 抓取）。值不进 DB、日志、错误与消费日志（日志经 `common.MaskSensitiveInfo`）。`fetch_user_agent`/`fetch_referer` 存配置（非密钥）；空 UA 用内置默认浏览器 UA，空 Referer 不发。
- **`fetch_allow_private`（M11）**：默认 false；false 时沿用既有 SSRF 框架并在 `EnableSSRFProtection=false` 时 fail-closed（§上文）；true 是管理员显式 opt-in，只放宽私网/回环/链路本地/元数据地址门，仍强制 http/https、端口白名单、逐跳校验、5 跳上限、1MB 响应上限与超时。测试覆盖：默认 false 下 `127.0.0.1` 与重定向链被拒；true 下可访问 httptest 内网地址但非 http(s) 仍拒。
- **缓存隐私（M9）**：缓存键包含用户 ID（不跨用户共享结果）；`cache_enabled` 默认 false；`ChainRequest.CacheScope` 为空时禁用缓存（不把空串当共享租户）；缓存键的完整定义见 §3.9.6（用户 ID、query、max_results、`time_range` 原始值标签、language、排序后的 allowed/blocked domains、实际首选 engine、显式 engines 列表、排序后的 disabled 与链顺序），避免不同过滤条件/时间维度/语言命中同一结果。开启后缓存条目只含**已按域名过滤并截断的最终结果**（过滤先于写缓存），日志不记录 query 原文（或经脱敏），进程内 LRU 不落盘。
- **模型内置引擎 egress（M12）**：`base_url` 与 `endpoint` 同属管理员可信配置，限 http/https 且拒绝 userinfo、查询串与 fragment，按基址使用、只追加该后端固定的接口路径（M17 与 Magpie 的差异：Magpie 把自定义地址当完整端点，本方案按基址处理，配置与校验口径见 §3.2），不打 `WithSSRFValidation`；只在 `provider` 或请求 `engine` 显式指定时调用，不进入 auto/multi 默认集与 `provider_order`；上游响应体不回显，错误只记状态码与类别。
- 密钥：`providers.<id>.credential_env` 只存环境变量名，正则拒绝密钥形态；日志与错误不回显 key；`RecordConsumeLog` 的 `Other` 记 provider 名而非完整 endpoint；错误分类只记状态码与类别，不记上游响应体。
- 限流：新搜索端点使用**独立 mark `SW`** 的用户限流（默认 10 次/60 秒/用户），不与后台 `SearchRateLimit()` 的 `SR` 键族共享预算；改动落 `middleware/rate-limit.go`，`SEARCH_RATE_LIMIT_ENABLE=false` 时与既有搜索限流一起整体关闭；仅 DB option `GlobalRateLimitAdminExemptEnabled=true` 且请求有启用状态的管理员会话（role >= RoleAdminUser）时豁免（`middleware/rate-limit.go:67-101`）；`GLOBAL_RATE_LIMIT_ADMIN_EXEMPT` 只在首次启动播种默认值，默认 false（`common/init.go:158-160`），不覆盖已有 option。既有 `SearchRateLimit()` 继续挂在 `router/api-router.go` 的后台搜索路由上（路径见 `router/api-router.go` 实际注册，不复用其预算）。
- 请求体上限 64KB（handler 内实现，见 §3.3）；`/v1/alpha/search` 的 `search_query` 单次上限 4。

### 3.7 路由落点

- 新建 `router/search-router.go`，导出 `SetSearchRouter(router *gin.Engine)`；在 `router/main.go` 的 `SetRelayRouter`（`:18`）**之后**、`SetWebRouter`（`:26`，调用在 `:26`）**之前**调用（`SetVideoRouter` 在 `:19`，不注册引擎级中间件）。固定在 `SetVideoRouter`（`:19`）之后、读取 `FRONTEND_BASE_URL`（`:20`）之前调用，使两种 NoRoute 部署都注册搜索路由；gin 在注册时快照 group handlers，engine 级中间件（`router/relay-router.go:14-17`）只作用于其后注册的路由。
- **`/coding` 前缀必须加入 `router/web-router.go:113-118` 的 `isRelayNotFoundPath`**（并补 `router/web-router_test.go` 用例）——否则打错路径拿到 200 HTML，命中"客户端不校验 Content-Type"的伪成功（`/coding/v1/search` 当前实测返回 200 HTML）。**仅对 `FRONTEND_BASE_URL` 为空的 SPA 兜底部署生效**；非 master 节点配置非空 `FRONTEND_BASE_URL` 时 `NoRoute` 是 301（`router/main.go:29-32`）。
- 端点组只挂 `RouteTag("relay")`（`middleware/logger.go:46-50`，只是写访问日志标签）+ `TokenAuth()` + `SearchEndpointRateLimit()`（此序；独立 mark `SW`，不与后台 `SR` 共享预算），**不挂 `Distribute`**（无 model）。
- 通道 D 在 `router/search-router.go` 内注册 `/v1/search`、`/v1/search/platform`、`/v1/search/video`、`/v1/search/fetch`、`/v1/search/manual`（`enable_search_api` 门控，fetch 另需 `allow_fetch`，video 另需 `enable_video_search`；关闭时返回 404 JSON 且不落 SPA HTML——`/v1` 前缀已在 `isRelayNotFoundPath` 内）。管理端 `POST /api/option/search/test`、`POST /api/option/search/probe`、`GET /api/option/search/manual` 注册在现有 option 路由组（`middleware.RootAuth()`），不挂 `TokenAuth`/`SearchEndpointRateLimit`。
- `x-api-key` 映射扩展（`middleware/auth.go:456-462`）覆盖 `/v1/search` 前缀与 CCR 路径（按 §3.3 的约定，凡 Anthropic 风格客户端可能使用的端点）。

### 3.8 与上游 #7690、relaykit 迁移的关系

- 本方案是"网关自建搜索"，#7690 是"厂商搜索参数编码与计费"，互补不冲突。不吸收 #7690 的 relaykit 侧实现（本 fork 无 relaykit）。
- 计费调用集中在 `service/search_billing.go` 一个文件，迁移时只改该文件。它只是编排层：价格存在性、配额换算与结算调用既有共享函数（`PreConsumeBilling`/`SettleBilling`/`RecordConsumeLog`），不另建公式。`ComputeToolCallQuota`（`service/tool_billing.go:39-88`）全仓无调用点、属死代码，本方案不改动。
- **不改 `service/convert.go` 主体**（零改动）。任务 8 的错误文案包装落在 `relay/claude_tool_rejection.go`（由 `relay/claude_handler.go` 调用）。
- **控制器改动（本轮新增）**：`controller/relay.go` 仅插入 §3.4 的钩子（约 8 行，位于 `:328` 之后、`:330` 之前），不调整预扣/退款/记账顺序。
- **relaykit 迁移热区声明**：`service/convert.go` 主体、`relay/common/` 协议转换件、`relay/claude_handler.go`（`:59-108` 思考等级渲染）、`relay/channel/claude/relay-claude.go`（阶段 6 降为 facade 的转换器）在迁移改动面内。本方案只碰 `ClaudeHelper` 的错误文案点与 `HandleClaudeResponseData` 所在流式计数（新文件 `server_tool_usage.go`），与迁移目标函数不重叠；改动保持为可机械重放的调用点级补丁。

### 3.9 多后端注册表、回退链与失败分类

依据 `docs/reviews/CR-DSH-UNION-SEARCH-RESEARCH-2026-12-17.md` 对 `dsh-union-search` v0.11.0 的源码核实与本机实测；`perplexity`/`kimi` 与 `tinyfish` 的增补依据同文件 §8 对 `guotree/magpie-websearch` v0.7.3 的评估（第三方文档引用，未逐个调用核实）。这里只写 new-api 的落地口径。

#### 3.9.1 后端清单（全部 29 个）

id 用 snake_case（dsh 的 `ddg-lite`/`deepseek-official` 在实现时映射）。全部纳入方案与验收；阶段列只表示实现顺序（首批 1/1b，付费与模型内置 5）。

| id | 费用/鉴权 | 请求与解析要点 | 时间过滤 | 阶段 |
|---|---|---|---|---|
| `searxng` | 自建，无 key | `GET {endpoint}/search?format=json&q=&language=&time_range=`；响应 `results[{url,title,content}]`（`publishedDate` 不消费，与 dsh 一致），聚合 `infoboxes` 与 `answers`；三态见 §3.9.7 | `time_range` 固定档 | 1 |
| `bing` | 免费，无 key；HTML 抓取 | `GET https://www.bing.com/search?q=&mkt=<bing_market>&adlt=<safe_search>`（`adlt` 直接取 `off`/`moderate`/`strict`）；解析 `li.b_algo`（首个 `https?://` 链接、`h2` 标题、`p` 摘要）；**查询 token 相关性校验**（CJK 1-2 字与二元组、拉丁/数字长度 >=2 词；无重叠判 0 结果）；最多 3 次尝试（2 次重试）、间隔 1.5s、单次 12s | 不支持（忽略） | 1 |
| `ddg` | 免费，无 key；HTML 抓取 | `GET https://html.duckduckgo.com/html/?q=&kl=<region>&adlt=<-1\|0\|1>&df=`（`adlt` 映射：off→`-1`、moderate→`0`、strict→`1`）；解析 `result__a`/`result__snippet`；202 或 anomaly/captcha 判 bot-wall；最多 3 次尝试（2 次重试）、间隔 1.5s、单次 12s | `df` 固定档 | 1b |
| `ddg_lite` | 免费，无 key；HTML 抓取 | `GET https://lite.duckduckgo.com/lite/?q=&adlt=<-1\|0\|1>&df=`（映射同上）；解析 `result-link`/`result-snippet`；最多 3 次尝试（2 次重试）、间隔 1.5s、单次 12s | `df` 固定档 | 1b |
| `anysearch` | 免 key（匿名额度），可选 Bearer | `POST https://api.anysearch.com/v1/search`，`{query,max_results}`；响应 `{code:0,data:{results:[{title,url,snippet}]}}`；**带 key 收到 401/403 时同一引擎内改发匿名请求一次**，结果 `Note` 记"key 无效已忽略"（进程内 sticky 忽略该 key，与 dsh 一致；忽略表按 provider + key 的 SHA-256 前 12 位十六进制为键、不存明文，**当前 env key 的指纹变化即自动清除**，带 key 请求成功也清除） | 无 | 1b |
| `exa` | 免 key（MCP 匿名），或 Bearer key | 有 key：`POST https://api.exa.ai/search`，`{query,type:"auto",contents:{highlights:{highlightsPerUrl:1}},numResults,startPublishedDate?}`；无 key：`POST https://mcp.exa.ai/mcp` JSON-RPC `tools/call` `web_search_exa`，解析 SSE 文本 `Title:/URL:/Published:/Highlights:` | `startPublishedDate` 精确 | 1b |
| `tavily` | 免 key（`x-tavily-access-mode: keyless`），或 Bearer key | `POST https://api.tavily.com/search`，`{query,max_results,search_depth:"basic",time_range?}`；响应 `results[{url,title,content}]` | `time_range` 近似固定档 | 1b |
| `keenable` | 免 key（MCP 匿名），或 `x-api-key` | 有 key：`POST https://api.keenable.ai/v1/search`，`{query,mode:"realtime",published_after?}`；无 key：`POST https://api.keenable.ai/mcp` JSON-RPC `tools/call` `search_web_pages`，解析文本 `Title:/URL:/Snippets:` | `published_after` 精确 | 1b |
| `firecrawl` | 免 key（匿名额度），或 Bearer key | `POST https://api.firecrawl.dev/v2/search`，`{query,limit,tbs?}`；响应 `data.web[{url,title,description}]` | `tbs` 固定档；绝对日期 `cdr:1,cd_min:M/D/YYYY` | 1b |
| `parallel` | 免 key（MCP 匿名），或 `x-api-key` | 有 key：`POST https://api.parallel.ai/v1/search`，`{objective,search_queries:[query],mode:"fast",advanced_settings:{max_results,source_policy:{after_date?}}}`；无 key：`POST https://search.parallel.ai/mcp` JSON-RPC `tools/call` `web_search`，时间过滤退化为 objective 中的新鲜度提示 | 有 key 精确 `after_date`；无 key 软过滤 | 1b |
| `perplexity` | `PERPLEXITY_API_KEY` | `POST https://api.perplexity.ai/search`（独立 Search API，M17），Bearer；`{query,max_results,search_type:"web"\|"fast",search_recency_filter?,country?,search_language_filter?}`；解析 `results[]` 的 `url`/`title`/`snippet`（缺失时用 `last_updated`/`date` 作日期），**不填 `Answer`**；HTTP 200 但正文含 truthy `error` 视为业务错误；25s | `search_recency_filter`（`hour`/`day`/`week`/`month`/`year`） | 5 |
| `deepseek_official` | `DEEPSEEK_API_KEY` | `POST https://api.deepseek.com/anthropic/v1/messages`，`x-api-key` + Bearer，`anthropic-version:2023-06-01`，模型 `deepseek-v4-flash`，`max_tokens:4096`，user 内容 `Perform a web search for the query: <q>`，工具 `web_search_20250305` `max_uses:1`；解析 `web_search_tool_result` 块与文本引用；20s | 无 | 5 |
| `serpbase` | `SERPBASE_API_KEY` | `POST https://api.serpbase.dev/google/search`，`X-API-Key`，`{q,hl,gl,page:1}`；HTTP 200 且 JSON `status==0` 成功（1000 请求错、1001 key 错）；`organic[]` `{link,title,snippet,published_at/date}`；locale 映射（zh/en/ru/ja/de/fr/es/ko）；15s | 无 | 5 |
| `serply` | `SERPLY_API_KEY` | `GET https://api.serply.io/v1/search?q=&num=&hl=&gl=`，`X-Api-Key`，`num` 上限 10；`results[]` `{link,title,description}`；15s | 无 | 5 |
| `you` | `YOUCOM_API_KEY` | `GET https://ydc-index.io/v1/search?query=&count=`，`X-API-Key`，`count` 上限 20；解析变量 `data` 的 `results.web[]`（即响应体顶层 `results.web[]`，`data` 是响应对象变量名、不是 JSON 键），`{url,title,snippets[]\|description}`；15s | 无 | 5 |
| `baidu` | `BAIDU_API_KEY` | `POST https://qianfan.baidubce.com/v2/ai_search/web_search`，Bearer，`X-Appbuilder-From: openclaw`；`{messages:[{role:"user",content}],search_source:"baidu_search_v2",resource_type_filter:[{type:"web",top_k}],search_filter?:{range:{page_time:{gte,lt}}}}`；`references[]` `{url,title,content,date}`；`code` 错误；15s | `page_time` 精确 | 5 |
| `kimi` | `MOONSHOT_API_KEY` | `POST {base_url}/tools/search`（默认 `https://api.moonshot.cn/v1`；国际站填 `https://api.moonshot.ai/v1`，两站 Key 不通用），Bearer；`{text_query,limit,timeout_seconds:30}`；`search_results[]` `{url,title,chunks[{text}]\|snippet,publish_date}`；35s | 无 | 5 |
| `tinyfish` | 免 key（匿名 MCP）或 `TINYFISH_API_KEY`（M17） | 无 key：`POST https://agent.tinyfish.ai/mcp` JSON-RPC `tools/call` `search`，带 `X-TinyFish-Access-Mode: keyless`；有 key：`GET https://api.search.tinyfish.ai/?query=...`，`X-API-Key`（无请求体，参数走查询串）；解析 `results[]` 的 `url`/`title`/`text`/`date`；上游不支持结果条数，网关本地截到 `max_results`；20s | 日期/年份过滤按上游能力延后（网关不传） | 5 |
| `aliyun` | `DASHSCOPE_API_KEY` | `POST https://dashscope.aliyuncs.com/api/v1/mcps/EnhancedSearch/mcp`，Bearer，JSON-RPC `tools/call` `search_pro` `{query}`；解析 JSON 或 SSE；`result.content[].text` 内层 JSON `pages[]` `{url,title,snippet,published_at}`；35s | 无 | 5 |
| `zhihu_global` / `zhihu_site` | `ZHIHU_API_KEY` | MCP `https://developer.zhihu.com/api/mcp/v1`，Bearer；global 调 `global_search` `{query,count,search_db:"all",filter?:"publish_time>=<unix>"}`，site 调 `zhihu_search` `{query,count}`；解析 `data.items[]` `{url,title,summary,edit_time,author_name}`；20s | 仅 `zhihu_global` 支持 | 5 |
| `zhipu` | `ZHIPU_API_KEY` | `POST https://open.bigmodel.cn/api/paas/v4/web_search`，Bearer；`{search_query,search_engine:<zhipu_engine 默认 search_pro>,search_intent:false,count,content_size:"medium",search_recency_filter?:oneDay/oneWeek/oneMonth/oneYear}`；`search_result[]` `{link,title,content,media,publish_date}`；15s | `search_recency_filter` 固定档 | 5 |
| `bocha` | `BOCHA_API_KEY` | `POST https://api.bochaai.com/v1/web-search`，Bearer；`{query,count,summary:true,freshness:"noLimit"\|oneDay/oneWeek/oneMonth/oneYear}`；`data.webPages.value[]` `{url,name,summary\|snippet,siteName}`；15s | `freshness` 固定档 | 5 |
| `metaso` | `METASO_API_KEY` | `POST https://metaso.cn/api/v1/search`，Bearer；`{q,scope:<metaso_scope 默认 webpage>,size,includeSummary:false,includeRowContent:false}`；`data.items[]` 或 `items[]` `{link\|url,title,content\|snippet}`；20s | 无 | 5 |
| `doubao` | `DOUBAO_SEARCH_API_KEY`（回退 `WEB_SEARCH_API_KEY`） | `POST https://open.feedcoopapi.com/search_api/web_search`，Bearer，`X-Traffic-Tag: dsh-union-search`；`{Query,SearchType:"web",Count,NeedSummary:true,Filter:{NeedUrl:true},TimeRange?:OneDay/OneWeek/OneMonth/OneYear\|YYYY-MM-DD..YYYY-MM-DD}`；HTTP 200 错误信封 `ResponseMetadata.Error`；`Result.WebResults[]` `{Url,Title,Summary\|Content\|Snippet,PublishTime}`；摘要上限 2000；20s | `TimeRange` 固定档/区间 | 5 |
| `openai` | `OPENAI_API_KEY`；显式专用 | `POST {base_url}/responses`（默认 `https://api.openai.com/v1`），Bearer，模型默认 `gpt-6-luna`（可配），`tools:[{type:"web_search"}]`；解析 `output[].content[].annotations` 的 `url_citation`，剥 `utm_source=openai`；只取引用 URL，模型文本回答不填 `Answer`（与 dsh 一致）；45s | 无 | 5 |
| `gemini` | `GEMINI_API_KEY`（回退 `GOOGLE_API_KEY`）；显式专用 | `POST {base_url}/interactions`（默认 `https://generativelanguage.googleapis.com/v1beta`），`x-goog-api-key`，模型默认 `gemini-3.8-flash`（可配），`tools:[{type:"google_search"}]`；解析 `steps[].content[]` 文本与 `url_citation` 注解；45s | 无 | 5 |
| `claude` | `ANTHROPIC_API_KEY`；显式专用 | `POST {base_url}/messages`（默认 `https://api.anthropic.com/v1`），`x-api-key`，`anthropic-version:2023-06-01`，模型默认 `claude-sonnet-5-5`（可配），`max_tokens:1024`，工具 `web_search_20250305` `max_uses:5`；解析 `web_search_tool_result` 与文本引用；45s | 无 | 5 |
| `grok` | `XAI_API_KEY`；显式专用 | `POST {base_url}/responses`（默认 `https://api.x.ai/v1`），Bearer，模型默认 `grok-4.2`（可配），`tools:[{type:"x_search"}]`；解析注解 URL；45s | 无 | 5 |

**模型内置 4 个为显式专用**（`EXPLICIT_ONLY`）：永不进入 `auto`、`multi` 默认集与 `provider_order`，只允许配置 `provider`、请求 `engine` 或 `explicit_engine_allowlist` 显式指定；引用 URL 转 `Result`，**模型文本回答不填 `Response.Answer`**（dsh 四个适配器都只返回 sources，gemini 的 answer 变量也被丢弃）。

**请求归一化（逐后端，实施时按表内值 clamp）**：`doubao` 的 `Query` 截 100 字符；`zhihu_global`/`zhihu_site` 的 `query` 截 100；`aliyun` 的 query 最短 2（不足补空格）、最长 500；结果数上限 `baidu`/`doubao`/`bocha`/`metaso` 50，`kimi`/`zhihu`/`parallel` 20，`serply` 10，`you` 20；`perplexity` 按上游 `max_results` 透传；`tinyfish` 不发条数；最终不超过配置 `max_results`。Bing/DDG HTML 抓取返回体 `<=500` 字节视为空响应并重试（最多 3 次尝试、间隔 1.5s）。

**单后端超时**：表内 8-45s 是默认值；链内实际取 `min(表内值, timeout_ms, 剩余 total_timeout_ms)`。`timeout_ms` 默认 30000、`total_timeout_ms` 默认 30000，因此 35/45s 后端在默认配置下最多使用剩余预算（与 dsh 的 30s 总预算一致）；单引擎管理端测试不受链总预算限制，按表内值再套 60s 上限。

#### 3.9.2 回退链、auto 与 multi 语义

- 链构造（移植 dsh `provider.search` 链逻辑）：
  - `provider=="auto"`：按下方 auto 路由生成链。
  - `provider=="multi"`：执行 multi 并发合并；multi 整体失败时记录失败原因、回退到普通单引擎链（`provider_order` 校验时已非空；过滤 `disabled_providers` 后为空则报配置错误），并在 `Response.Note` 说明。
  - 其余：`chain = [provider] + provider_order`，去重，移除 `disabled_providers`；`provider` 为显式专用引擎时同样只用该后端加 `provider_order` 中显式列出的普通后端，**不会自动追加未列出的普通后端**（dsh 会追加全部非显式已启用引擎；new-api 为默认 egress 安全只按显式 `provider_order` 回退，这是故意差异，验收须覆盖）。校验仍禁止 `provider_order` 含显式专用。
  - 带时间过滤（`TimeRange` 可解析）：支持时间过滤的后端排前——首选若支持则第一，其余 `TIME_ENGINES` 按链序，不支持的排后（`TIME_ENGINES`：`tavily`、`exa`、`keenable`、`firecrawl`、`parallel`、`perplexity`、`searxng`、`ddg`、`ddg_lite`、`baidu`、`doubao`、`zhihu_global`、`zhipu`、`bocha`）；**首选不支持时间过滤时直接跳过、不以无过滤结果兜底**，`Note` 记 `preferred skipped (time-filter)`；其余不支持的后端排链尾并忽略过滤参数，且 `Note` 记 `time-filter ignored by <engine>`（两者都不算失败，与 dsh 一致）。
  - 每个后端执行前：无 key 且无 keyless 档 → 跳过（不算失败）；冷却中的后端跳过（记日志）；失败按 §3.9.3 分类，类别在 `fallback_on` 内则回退、不在则中止；全部失败/跳过返回最后一个错误或明确可用性错误（错误含 provider id + 类别 + 状态码，不含上游响应体）。
- 单次实际超时取 `min(§3.9.1 表内默认值, timeout_ms, 剩余总预算)`，整条链总预算 `total_timeout_ms`（默认 30s）；父 context 取消立即中止并视为 Provider 阶段失败（退款）。所有后端请求用 `service.GetHttpClient()`（继承代理与连接池），**不**打 `WithSSRFValidation`（管理员可信配置，见 §3.6），但必须用 `context.WithTimeout` 控制单次与总预算；响应体一律 `common.ReadAllWithLimit`（1MB，超限报错）。**搜索后端请求一律拒绝跟随重定向**（M17）：克隆 client 时同样**把 `Timeout` 置 0**（由 `context.WithTimeout` 控制单次与总预算，避免继承共享 client 的 `RELAY_TIMEOUT`），再把 `CheckRedirect` 替换为返回 `http.ErrUseLastResponse`；3xx 响应体需关闭（计入 1MB 上限前不读也可，直接丢弃）并按 §3.9.3 归 `transient`、不重试直接回退；端点由管理员配置、请求 query 来自用户，不允许一次搜索把查询或凭据带到未被配置的目标。
- 成功判据：`len(results) > 0`；返回结果前清除该后端冷却。0 结果按 `invalid-response` 处理（回退或中止），**不得把空结果当成功返回**。SearXNG 只有 `answers` 时适配器可返回空 `Results` + `Answer`，但链层仍按 `invalid-response` 处理并继续回退（与 dsh 链层按 `sources.length` 判成功一致）；全部后端都失败时报错，**不把 Answer-only 当成功返回**。各适配器按上游限制 clamp `max_results`（如 Firecrawl 10、Tavily 20、Serply 10、You 20），最终不超过配置 `max_results`。
- 回退成功时：客户端协议端点响应结构不变（不插入 `Note:` 字段）；通道 D 在 `Response.Note` 输出说明（禁用/不支持时间过滤/失败类别/使用哪个后端）；日志记 `provider=<actual> preferred=<preferred> class=<失败类别>`；消费日志 `Content` 记实际后端与失败链摘要（不写 query 原文）。
- `auto` 路由（移植 dsh `routeEngines`）：启用集合为 `provider_order`（去重、去禁用；校验要求非空）。CJK 查询（含汉字/假名/谚文）头部 `["bing","baidu","aliyun","anysearch"]`，非 CJK 头部 `["bing","exa","tavily"]`；头部只保留启用集合内的后端；带时间过滤时顺序为「头部内支持时间者 → 其余支持时间者 → 头部内不支持者 → 其余启用后端（排除显式专用）」；不带时间过滤时为「头部 → 其余启用后端（排除显式专用）」。`EXPLICIT_ONLY` 永不进入 auto。
- `multi` 并发合并（移植 dsh `runMultiSearch`）：目标后端 = 请求显式 `engines`（去重、过滤禁用；必须在 `provider`/`provider_order`/`explicit_engine_allowlist` 内，否则由 handler 400）或 auto 路由结果的前 `multi_max_engines`（默认 3）个；并发执行（各自单次超时与失败分类）；按规范化 URL 合并（scheme + 小写 host + 去尾斜杠 pathname + search + hash），保留首个 title/snippet/Date，后到仅补空字段；按 `seen_in` 数量降序、首次出现顺序升序排序，截断到请求 `max_results`（缺省用配置 `max_results`，上限 20）；输出每项 `seen_in`；`Note` 记 `enginesUsed`/`failed`/`skipped (no key)`；全部失败或全部无 key 时报错（不返回空成功）。multi 计费按 M2 计 1 次。
- **结果卫生（M17，先于域名过滤）**：URL 只接受绝对 `http`/`https`；拒绝内嵌凭据、C0/C1 控制符、双向控制符（U+202A-U+202E、U+2066-U+2069）、行分隔符（U+2028/U+2029）与超过 8192 字节的 URL；不合格条目丢弃并计数记日志（不把上游原文写日志），**先过滤再截断到 `max_results`**，避免坏条目挤掉可用结果。`Title`/`Snippet`/`SiteName` 同样清除 C0/C1 控制符与双向控制符（不改写正常文字，空白折叠仍由 snippet 清洗处理）。
- 域名过滤：`Options.AllowedDomains`/`BlockedDomains` 在后端结果返回后由网关按 URL host 匹配过滤（host 等于域名或以 `.域名` 结尾，不区分大小写；`BlockedDomains` 优先于 `AllowedDomains`，命中 blocked 即丢弃；URL 解析失败或非 http/https 的结果丢弃），再截断到 `max_results`；dsh 后端均不支持域名参数，不向它们传 `site:`。过滤后结果可能少于 `max_results`，属预期。
- 结果去重：按规范化 URL 保留首个；`SiteName` 后端未给时可由 URL host 填充；`Date` 只保留 ISO/`YYYY-MM-DD` 形态，过滤 `N/A` 等占位符。

#### 3.9.3 失败分类与冷却（移植 dsh）

| 类别 | 判定 | 处置 |
|---|---|---|
| `quota` | HTTP 402、`NO_MORE_CREDITS`、quota/billing/credits/balance 等文案 | 进程内会话级冷却（直到重启），立即换下一个 |
| `auth` | HTTP 401/403、key invalid/unauthorized；**未配置 key 按跳过处理，不算失败** | 会话级冷却，立即换下一个 |
| `bot-wall` | anti-bot/captcha/unusual traffic/robot check/rate-limited；DDG 202 或 anomaly 页；Bing Videos 反爬 | 冷却 `Retry-After`，缺省 60s |
| `transient` | 超时、5xx、网络错误；3xx 单列（搜索请求拒绝跟随重定向，端点固定，重试必然再 3xx）；429/限流单列 | 超时/5xx 同后端重试一次再回退；3xx 与 429 都不重试、直接回退；429 冷却时长见下 |
| `invalid-response` | JSON 解析失败、结构变化、0 结果、Bing 无关结果 | 不冷却，照常回退 |
| `unknown` | 其余 | 照常回退 |

- 分类顺序按 `quota` → `auth` → `bot-wall` → `transient` → `invalid-response` → `unknown`（与 dsh `classifyFailure` 一致）；限流文案（429/rate limit/too many requests/overloaded/slow down）先排除 `quota` 分支，其余仍按上述顺序匹配，命中 `transient` 的限流文案时由适配器置 `ProviderError.RateLimited=true`（不重试）。**限流冷却时长（M17）**：429 优先取响应头 `Retry-After`（秒数或 HTTP 日期），其次 `X-RateLimit-Reset`（Unix 秒，超过 1e11 按毫秒解释），只接受 1-86400 秒，缺失或非法时 60s；`bot-wall` 同理，缺省 60s。解析发生在适配器内并写入 `ProviderError.RetryAfter`/`RateLimited`，冷却时长只在编排层一处计算，测试用 fake clock 与注入的 `ProviderError` 覆盖。
- `fallback_on` 默认六类全开；**字段缺失/nil = 默认六类，显式 `[]` = 任何失败立即中止并返回该后端错误（不换后端）**（实现须区分 nil 与空切片）。缺 key、被禁用不算失败，按跳过处理；首选不支持时间过滤时跳过并记 note，其余不支持者排链尾并忽略过滤参数（不算失败）。
- 冷却表在 `service/search/fallback.go` 内（`map[string]cooldown{until time.Time, reason string}` + `sync.Mutex`），**进程内**，不引入 Redis；多副本部署时各副本独立冷却（与 dsh 相同，记入 §6 第 16 条）。成功即清除冷却；配置重载不清除，仅重启清空。冷却时间源可注入（测试用 fake clock，避免 sleep）。**冷却与 LRU 都是进程级全局状态**：一个租户触发的后端冷却会改变其他租户的选路，缓存淘汰也不按租户配额；这是接受的多租户边界（与 dsh 相同），文档写明，不按用户隔离冷却。
- 冷却与重试只影响网关内部后端选择，不影响客户端计费（M2：按成功服务的客户端查询计费）。

#### 3.9.4 密钥解析

- 只从环境变量读取，不读文件/DB；`providers.<id>.credential_env` 为空时用规范名：
  - 首批（含免 key 档）：`ANYSEARCH_API_KEY`、`EXA_API_KEY`、`TAVILY_API_KEY`、`KEENABLE_API_KEY`、`FIRECRAWL_API_KEY`、`PARALLEL_API_KEY`；`searxng`/`bing`/`ddg`/`ddg_lite` 无 key。
  - 付费：`PERPLEXITY_API_KEY`、`TINYFISH_API_KEY`、`DEEPSEEK_API_KEY`、`SERPBASE_API_KEY`、`SERPLY_API_KEY`、`YOUCOM_API_KEY`、`BAIDU_API_KEY`、`MOONSHOT_API_KEY`、`DASHSCOPE_API_KEY`、`DOUBAO_SEARCH_API_KEY`（回退 `WEB_SEARCH_API_KEY`）、`ZHIHU_API_KEY`、`ZHIPU_API_KEY`、`BOCHA_API_KEY`、`METASO_API_KEY`。
  - 模型内置：`OPENAI_API_KEY`、`GEMINI_API_KEY`（回退 `GOOGLE_API_KEY`）、`ANTHROPIC_API_KEY`、`XAI_API_KEY`。
- 有 keyless 档的后端（`anysearch`、`exa`、`tavily`、`keenable`、`firecrawl`、`parallel`、`tinyfish`）：key 为空走 keyless/MCP 匿名档；key 存在走正式档。无 keyless 档的后端（付费 15 个中除 `tinyfish` 外的 14 个，与模型内置 4 个）key 为空时跳过该后端，不视为失败。**配置了 key 却失败时不静默降级为匿名请求**（与 Magpie 行为一致），按失败分类处理；**唯一例外是 `anysearch`**：其带 key 收到 401/403 时按 §3.9.1 在同一引擎内改发匿名请求一次并 sticky 忽略该 key；忽略表以 key 指纹为键，换 key 或带 key 请求成功即解除。
- 运行时每次调用 `os.Getenv` 读取（便于测试与配置热更新）；日志、错误、消费日志不出现 key 值；`RecordConsumeLog.Other` 只记 provider id。
- dsh 的"凭据中心 > 设置 > 环境变量"三级优先级不移植（new-api 不存 key 到 DB/设置）；Cookie 表同样只从 `fetch_cookie_map_env` 指定的环境变量读取（§3.9.9）。

#### 3.9.5 时间过滤与选项映射

- `parseTimeRange`（移植 dsh）：固定档 `day/week/month/year`、单值 `hour`（最近 1 小时；perplexity 专属档，固定档后端按 day 近似，精确后端按 1 小时起点）、相对值 `12h/3d/2w/2mo/1y`（长单位 `hour(s)/day(s)/week(s)/month(s)/year(s)` 同样接受）、绝对日期 `YYYY-MM-DD`；无法解析的值忽略（不报错、不加过滤）并在 `Response.Note` 说明。相对值映射到只支持固定档的后端时用近似档：`<=2 天 → day`、`<=14 天 → week`、`<=90 天 → month`、否则 `year`（移植 dsh `approximateTimeRange`）。**绝对日期在只支持固定档的后端按 7 天窗口近似**（dsh 对 `days ?? 7` 的行为），精确支持绝对日期的后端（exa/keenable/firecrawl/baidu/doubao）使用原日期；note 说明被近似的后端。
- 映射表：`searxng` → `time_range`；`ddg`/`ddg_lite` → `df`；`tavily` → `time_range`（近似）；`firecrawl` → `tbs`（固定档 `qdr:d/w/m/y`，绝对日期 `cdr:1,cd_min:M/D/YYYY`）；`exa` → `startPublishedDate`（ISO 日期，绝对日期原样、相对值换算为 N 天前）；`keenable` → `published_after`（相对 `12h/3d/1mo/1y` 或绝对 `YYYY-MM-DD`）；`parallel` 有 key → `source_policy.after_date`（`YYYY-MM-DD`），无 key → objective 追加新鲜度提示；`baidu` → `search_filter.range.page_time`（`gte`/`lt`）；`doubao` → `TimeRange`（固定档 `OneDay`/`OneWeek`/`OneMonth`/`OneYear` 或 `YYYY-MM-DD..YYYY-MM-DD`）；`zhihu_global` → `filter: "publish_time>=<unix 秒>"`；`zhipu` → `search_recency_filter`（`oneDay`/`oneWeek`/`oneMonth`/`oneYear`）；`bocha` → `freshness`（`oneDay`/`oneWeek`/`oneMonth`/`oneYear`）；`perplexity` → `search_recency_filter`（`hour`/`day`/`week`/`month`/`year`）；`bing`/`anysearch`/`deepseek_official`/`serpbase`/`serply`/`you`/`kimi`/`aliyun`/`zhihu_site`/`metaso`/`tinyfish`/模型内置 4 个忽略。
- 客户端来源：Codex `search_query[].recency`（语义待抓包确认，§6 第 15 条）；Kimi/CCR/边车当前无时间参数；通道 D `/v1/search` 接受 `time_range`。域名过滤见 3.9.2；`search_profile` 忽略并记日志。
- 语言：顶层 `language` 默认 `zh`；SearXNG 按 §3.9.7；Bing 用 `bing_market`（默认 `zh-CN`）与对应 `Accept-Language`（显式 `bing_market` 时按 market 反推语言，否则按语言档案 `zh/en/ru/ja/de/fr/es/ko`）；DDG 用 `region`（`kl`），DDG Lite 不用 `region`；Wikipedia 用 `language=="en"` 选 `en.wikipedia.org`，否则 `zh.wikipedia.org`；SerpBase 用 locale 映射；其余后端忽略。

#### 3.9.6 缓存、snippet 清洗与结果结构

- **跨请求缓存（移植 dsh，M9 多租户适配）**：进程内 LRU 上限 50 条；`cache_enabled` 默认 false，开启后 TTL 取 `cache_ttl_minutes`（0-5，默认 5；0 等于关闭）；缓存键 = 用户 ID + query + max_results + time_range 原始值标签 + language + 排序后的 allowed/blocked domains + 实际首选 engine + 显式 engines 列表 + 排序后的 disabled + 链顺序；`CacheScope` 为空时直接禁用缓存（不把空串当共享租户）；域名过滤先于写缓存，缓存只存最终结果；只缓存成功结果（失败不缓存）；实际后端 ≠ preferred 的条目 TTL 取配置值 1/5（最小 1s）；命中返回副本；`multi` 结果同样缓存（provider 记为 `multi`）。缓存不跨用户共享，不落盘；命中按成功服务该查询计 1 次（M2）；日志不写 query 原文；通道 D 输出 `cache=hit|miss|disabled`（客户端协议端点不输出）。
- **snippet 清洗（移植 dsh `cleanSnippet`）**：在回退链出口与引擎测试统一应用，各适配器内部不清洗。去除噪音短语（`sign up`/`sign in`/`log in`/`subscribe`/`member-only`/`read more`/`continue reading`/`story continues`/`get started`/`install app`/`view on`/`medium membership`/`unlock this`/`become a patron` 等，完整正则按 dsh `SNIPPET_NOISE` 逐项移植），剥行首 markdown 标记（`#` 标题、`[x]`/`- [x]` 任务、`>` 引用），折叠空白，截断到上限 300 字（`doubao` 为 2000 字）。只处理非空 snippet；这是有文档说明的结果归一化，不改变其他字段。
- **结果结构**：`Result{Title,URL,Snippet,SiteName,Date,SeenIn}` 与 `Response{Provider,Results,Answer,Note,Truncated}` 见 §3.1；客户端协议端点只取 `Results`（字段映射到各自协议），通道 D 输出完整结构。`Answer` 只可能来自 SearXNG 有结果的查询（`answers` 聚合，`results` 非空才成功）；answers-only 按 §3.9.2 判失败，模型内置引擎不填 `Answer`。

#### 3.9.7 SearXNG 三态多实例与语言（移植 dsh）

- `providers.searxng.searxng_mode` 三态严格互斥，任一态都不向其他态回落：`local` 只用 `endpoint`（本仓阶段 0 示例 `http://127.0.0.1:8888`；插件默认 `http://localhost:8080` 在 new-api 不构成隐式默认，compose 内可写 `http://searxng:8080`）；`custom` 只用 `endpoints` 列表（为空 = 配置错误，不偷用公网池）；`public` 只用内置公网池（6 个实例：`https://opnxng.com`、`https://priv.au`、`https://searx.be`、`https://searx.tiekoetter.com`、`https://search.inetol.net`、`https://paulgo.io`；属第三方 egress，必须显式选择）。缺省模式 `local`（dsh 默认 `public`；网关默认本地是安全差异，文档须标明，不自动跟随 dsh 默认）。
- `custom` 且实例数 >=2：前两个实例并发双发，两个都成功后按 URL（去尾斜杠）去重合并，两实例都命中的条目优先置前，其余保持首次出现顺序；只剩一个成功则用该实例结果；两个都失败后按顺序尝试剩余实例。`local`/`public` 按顺序故障转移，聚合所有实例的失败原因（截断 300 字）；**聚合文本与 403/拒连提示只写入应用日志，且先剥离实例 endpoint（只保留序号与类别，或仅 host）**，不进入客户端错误、`Response.Note` 或消费日志。
- 单实例查询：`GET {base}/search?format=json&q=&language=&time_range=`，8s 超时；`results[]` 取 `url/title/content`；`infoboxes[]` 归一为结果条目（`url` 或 `urls[].url`、`title/infobox/id`、`content`）；`answers[]` 拼接进 `Response.Answer`；结果与 answers 全空抛 `invalid-response`。**只有 answers 时返回空 Results + Answer，但链层仍按 0 结果/`invalid-response` 继续回退**（与 dsh `provider.search` 只认 `sources.length` 一致），不把 Answer-only 当成功；全部后端失败则报错，不返回空成功。403 的"需在 settings.yml 的 search.formats 加 json"提示与本地拒连的容器/端口提示只写应用日志（对管理员运维，不向 token 用户输出）；客户端只得到 provider id + 类别 + 状态码。
- 语言：`searxng_language` 缺省 `auto` = 按 query 文字检测（假名→`ja`、谚文→`ko`、西里尔→`ru`、汉字→`zh-CN`），检测不到按 `language` 映射（`zh→zh-CN`、`en→en`、`ru→ru`、`ja→ja`、`de→de`、`fr→fr`、`es→es`、`ko→ko`）；显式值锁定，`zh-Hans` 等变体归一为 `zh-CN`，`all`/`none` 保留，其余取主子标签，非法/空回退 `zh-CN`。

#### 3.9.8 平台搜索与视频搜索（移植 dsh，M13）

**平台搜索**（10 个平台，`platforms` 白名单默认 `[]`、全部禁用；默认结果 5、上限 10；平台 API 的 UA 用内置浏览器 UA，Bilibili 额外带 `Referer: https://www.bilibili.com`，Reddit UA 保留来源说明）：

| 平台 | 请求与解析 | 备注 |
|---|---|---|
| `github` | `GET https://api.github.com/search/repositories?q=&per_page=`（`Accept: application/vnd.github+json`）；`items[]` 的 `html_url`/`full_name`/`description`，摘要附星数 | 未认证限流 |
| `v2ex` | `GET https://www.v2ex.com/api/topics/hot.json`；本地按 `title`/`content` 包含 query 过滤；URL `https://www.v2ex.com/t/{id}`，摘要取 content 前 200 | 只过滤热帖流，不是站内搜索，note 说明 |
| `bilibili` | `GET https://api.bilibili.com/x/web-interface/search/all/v2?keyword=`；`code==0`；遍历 `data.result[].data[]` 取 `arcurl`、标题去标签、`desc` 前 200 | 风控可能失败 |
| `reddit` | `GET https://old.reddit.com/search.json?q=&limit=&sort=relevance`；`data.children[].data` 取 `url`/`title`/`selftext` 前 200 | UA 含来源说明；**上游不可用时回落** `site:reddit.com` 网页搜索（只保留 reddit.com host），note 说明 |
| `hn` | `GET https://hn.algolia.com/api/v1/search?query=&hitsPerPage=`；`hits[]` 取 `title\|story_title`、`url` 或 HN 讨论页、摘要 `HN discussion · N points · M comments` | — |
| `stackoverflow` | `GET https://api.stackexchange.com/2.3/search/advanced?order=desc&sort=relevance&q=&site=stackoverflow&pagesize=&filter=!nNPvSNVZJS`；`items[]` `link`/`title`/`score`/`answer_count`/`is_answered`；`error_message` 判错 | — |
| `wikipedia` | `GET https://{en\|zh}.wikipedia.org/w/api.php?action=query&list=search&srsearch=&format=json&srlimit=`；`query.search[]` 的 `title`/`snippet`（剥高亮标签，前 200），URL 为 `/wiki/<title>` | 语言见 §3.9.5 |
| `npm` | `GET https://registry.npmjs.com/-/v1/search?text=&size=`；`objects[].package` 取 `name`/`description`/`version`/`links.npm` | — |
| `youtube` | `GET https://www.youtube.com/results?search_query=`（`Accept-Language: en-US,en;q=0.9`）；截取 `ytInitialData` 平衡花括号 JSON，递归收集 `videoRenderer`；`videoId`/标题/频道/时长/观看数/发布时间，URL `watch?v=` | 页面结构可能变化 |
| `vimeo` | `GET https://vimeo.com/search?q=`（英文 Accept-Language）；正则 `"uri":"/videos/{id}"`，附近取 `name`；URL `https://vimeo.com/{id}` | **搜索页为空或上游不可用时回落** `provider.search("site:vimeo.com <q>")` 并只保留 vimeo.com host，note 说明 |

平台结果统一 `{title,url,snippet}`；未知平台或未在 `platforms` 内返回 400（`platforms=[]` 时全部平台均 400），上游错误统一 502；每个平台请求统一 `context.WithTimeout(15s)`，不依赖 `GetHttpClient` 的客户端超时。`v2ex`/`vimeo`/无结果在 `Response.Note` 说明局限。**平台响应体上限按形态分档**：JSON API（github/v2ex/bilibili/reddit/hn/stackoverflow/wikipedia/npm）沿用 1MB；HTML 整页（youtube/vimeo）用 4MB——YouTube 桌面结果页实测 1.2-1.9MB，1MB 会让 youtube 平台恒定返回 `invalid-response`；超限仍由 `common.ReadAllWithLimit` 报错，不静默截断。**平台级 site: 回落**：`reddit`/`vimeo` 的匿名上游端点已对网关出口直接拒绝（reddit `search.json` → 403 Blocked，vimeo 搜索页 → 403 CAPTCHA Challenge），这两个平台在**上游错误**或**上游返回空结果**时同样回落 `site:<host> <q>` 网页搜索（走网关自己的回退链，只保留该 host 的结果，note 说明）；回落本身失败时返回上游错误，不伪造空结果。回落 note 按成因分开（上游直接拒绝 vs 上游返回空结果），两者排障方向相反，不混用同一句文案：vimeo 空页为 `search page was empty`、vimeo 上游拒绝为 `upstream search was unavailable`、reddit 上游无匹配为 `returned no results`、reddit 上游拒绝为 `search api was unavailable`。回落查询的语言固定为 `en`（与平台自身上游请求的 `en-US Accept-Language` 一致）：英文站点按部署语言（默认 `zh-CN`）检索会 0 结果（searxng 实测 `site:vimeo.com` + `zh-CN` 0 条、`+ en` 20 条）。

**视频搜索**（`enable_video_search=true` 才启用；`source` 缺省依次 `bing`→`ddg`，合并到上限即停；URL 去重；缺源记 note；全空报 502）：

- `bing`：`GET https://www.bing.com/videos/search?q=&count=&mkt=`，15s；前 5000 字节含 `captcha|unusual traffic|robot check` 判 `bot-wall`；解析 `vrhm="..."` 属性（HTML 实体解码后 JSON）的 `murl`（播放地址）、`vt`（标题）、`du`/`vd`（来源/时长摘要）。
- `ddg`：先 `GET https://duckduckgo.com/?q=&iax=videos&ia=videos` 取 `vqd` token，再 `GET https://duckduckgo.com/v.js?l=us-en&o=json&q=&vqd=&f=,,,&p=1`；解析 `results[]` 的 `title`/`url`/`duration`/`uploader`/`published`（`content` 不消费，与 dsh 一致，snippet 由 uploader/duration/published 拼接）；15s。

#### 3.9.9 advance_fetch 全量（移植 dsh，M11）

`search.Fetch` 是全部 fetch 端点（Kimi、CCR、`/v1/search/fetch`）的唯一内核：

- **请求与安全**：只接受 http/https；入口按 §3.6 fail-closed 与专用 `ValidateURLForFetch`/`WithFetchSSRFValidation(allowPrivate)`；5 跳重定向、逐跳 SSRF 复检（§3.6）；超时取 `fetch_timeout_ms`（默认 15000ms，请求不可覆盖）；请求头带默认浏览器 UA（可被 `fetch_user_agent` 覆盖）、`Accept-Language` 与 `Accept`，可选 `Referer`；Cookie 表按 host 匹配（域名小写化、剥前导点、相等或子域；handler 已按 `fetch_cookie_enabled`/`fetch_cookie_groups` 过滤）、**仅 https 请求发送**、跨域重定向丢弃；UA/Referer 来自配置；`fetch_allow_private` 默认 false，显式开启才放宽私网地址门。
- **解码**：`Content-Type charset → BOM（UTF-8/UTF-16LE/BE）→ 前 2KB <meta charset> → utf-8`；`gb2312`/`gbk`/`gb18030`/`csgb2312`/`gb13000` 统一按 `gb18030` 解码；未知 label 回退 utf-8。请求不主动声明 `br`/`zstd`（避免额外解码面）；若上游仍返回 `Content-Encoding: br`/`zstd`，用已在 `go.mod` 的 brotli/klauspost zstd 解码，解码失败显式报错不静默送回压缩字节；`<meta charset>` 探测优先复用 `golang.org/x/net/html/charset`（已在 `go.mod`）。
- **内容分派**：RSS/Atom（`Content-Type` 含 xml 或正文以 `<?xml` 开头，且前 2KB 有 `<rss`/`<feed` 根）→ 原文 `smartTruncate` 后 `Text` 透传并 note；JSON → 原文透传并 note；HTML/XML（或无 Content-Type 但像 HTML）→ 下列抽取；其他 → 原文 `Text` 透传并 note 标 content-type。
- **`selector`**：CSS selector（`github.com/andybalholm/cascadia` + `golang.org/x/net/html`）；先移除 `script/style/noscript/template`；命中多个节点按 `<hr>` 连接；命中 0 个回退整页并记 note；`scope` 输出 `page` 或 `selector(...)`。**`fields` 在全文档范围查找，不受 `selector` 限制**（dsh 的 `$(sel)` 作用于整页），`selector` 只决定 Markdown/Text 的根节点。
- **`fields`**：分号分隔 `label=cssSelector` 或 `label=cssSelector|attribute`（无 `=` 视为裸 selector，label 与 selector 相同）；每个 spec 在全文档取首个命中节点，有 `|attr` 取属性否则取折叠后文本；空白折叠、截断 500 字加省略号；未命中返回空字符串（不报错）；存在 fields 时输出 `Extracted []Field` 而非 Markdown。
- **Markdown（`mode=markdown`，默认）**：GFM 转换（ATX 标题、围栏代码、`-` 列表、`*` 强调、表格/删除线；表格单元格转义 `|`、`<br>` 转 ` / `、`colspan` 补空列上限 20、混合 `th/td` 首行也出分隔行）；移除 `script/style/noscript/template/iframe/object/embed`、`hidden`/`aria-hidden=true`/无障碍隐藏类（`sr-only`/`visually-hidden`/`screen-reader-only`/`d-none`）、`input[type=hidden]`、`display:none`/`visibility:hidden|collapse`；伪协议链接（`javascript:`/`data:`/`blob:`/`vbscript:`）只留文本；后处理移植 dsh：嵌套表抢救、空管道行丢弃、严格递减的轮播页码行丢弃、`](<url>)` 归一、空标签链接转裸 URL、链接标签内冗余 `**` 剥除、协议相对 URL 补 `https:`、相邻重复图片折叠、断链合并、标题归一（第 2+ 个 h1 降 h2、跳级拉平到 prev+1，围栏内不动）、零宽字符与 nbsp 归一、3+ 空行折叠；转换失败回退纯文本抽取。
- **`mode=text`**：块级闭标签前注入换行、`<br>` 转换行后取纯文本，折叠空白。
- **链接绝对化与跟踪参数**：相对链接（含裸相对名）按最终 URL 绝对化，剥离 `utm_*`/`gclid`/`fbclid`/`mc_eid`/`igshid`；锚点 `#` 与 `mailto:` 等非分层 scheme 保留。
- **`smartTruncate`**：默认 20000 字、上限 60000；优先切在最后一个换行或空格（需在 limit 80% 之后），代理对不拆，窗口内围栏行为奇数时回退到最后一个围栏行之前，末尾加 `\n…`；`Truncated` 标出是否截断。
- **失败与 note**：200 + 挑战文案 + 抽取后正文 <1500 字 → 明确失败（错误文案说明可能是 JS 渲染）；`frameset` 记 note；HTML >5000 字节但正文去空白 <200 字记 JS 壳 note；非 2xx 报状态与最终 host；超 5 跳报错；1MB 响应上限超限报错。
- **Go 依赖**：`golang.org/x/net/html`（已在 `go.mod`）、`github.com/andybalholm/cascadia`（CSS selector，BSD-2）、`github.com/JohannesKaufmann/html-to-markdown/v2`（GFM 转换内核，MIT）。新增依赖必须钉死具体版本或 commit（不用 `@latest`），实施前跑 `go mod verify` 与 `govulncheck`，且 `govulncheck` 用 Dockerfile/CI 固定的 Go 工具链（标准库漏洞随构建工具链变化，不能用本机 Go 代跑）；许可证核对结果写入 `docs/operations/search-backend.md`。以 dsh 的 fixture/golden（含 58 个 Markdown 用例的行为）为验收基准，库行为不一致处补自定义规则或后处理；若库无法覆盖关键规则则改为内部实现，不以"近似"放行。

#### 3.9.10 手册与管理端引擎测试（移植 dsh）

- `GET /v1/search/manual?topic=` 返回静态手册主题：`fetch-types`、`fields-syntax`、`identity`、`troubleshooting`、`time-filters`；`topic=list` 枚举主题；`topic=advanced_search`/`advance_fetch` 返回对应主题组合。**不返回引擎清单**（避免向任意 token 暴露后端部署）；`topic=engines` 在公开端点返回 404。动态 `engines` 主题改由 `GET /api/option/search/manual?topic=engines`（RootAuth）提供：已启用后端、显式专用后端、auto/multi 模式、免 key 后端（`FREE_ENGINES` = `ddg`/`ddg_lite`/`bing`/`searxng`/`anysearch` 五个，不含另有 keyless 档的 exa/tavily/keenable/firecrawl/parallel/tinyfish）、全部已知 id。内容同步写入 `docs/operations/search-backend.md`，不另立第二份真相（实现时从同一 Go 常量生成或校对）。
- `POST /api/option/search/test`（RootAuth）逐引擎执行单次查询（默认 `max_results=2`，0 结果重试一次，间隔可注入）；**缺省集合为已启用且非显式专用的真实引擎，不含 `auto`/`multi`；`auto`/`multi` 只有显式列出才测**；响应固定 `{"results":[{"engine","status":"ok"|"fail"|"disabled","results?","engine_used?","sample_title?","sample_url?","note?","error?","failure_class?"}]}`；`auto`/`multi` 走真实路由并报告实际命中；被 `disabled_providers` 禁用返回 `disabled`；缺 key 返回 `fail` 且 error 指出环境变量名；逐引擎 `context.WithTimeout(60s)`，整批总预算 120s、最大并发 3；不计费、不写消费日志、不受 `SearchEndpointRateLimit` 限制；应用日志记 admin 用户 ID、引擎列表与状态，不写 query 原文。
- `POST /api/option/search/probe`（RootAuth）对应 dsh `searxng-probe`：请求 `{"urls":[]}`（最多 20 个合法 http/https URL，拒绝 userinfo），逐 URL 探测 `GET {base}/search?q=hello world&format=json`，5s 超时、并发 5；返回 `{"results":[{"url","ok","latency_ms","status?","results?","hint?"}]}`。HTTP 200 且 JSON `results` 为数组即 ok（0 结果不判失败），200 非 JSON 给 `settings.yml` 放行 json 的提示。探测不计费、不写消费日志、不受 `SearchEndpointRateLimit` 限制；不自动保存候选地址。

#### 3.9.11 host 专属胶水的映射（M15）

| dsh 插件机制 | new-api 等价物 |
|---|---|
| `blockSystemSearch`（屏蔽宿主自带搜索、钳制 fetch provider） | 网关没有宿主 provider；由 `provider` 默认值、`disabled_providers` 与 `allow_fetch` 控制 |
| 系统提示词注入、首触指导、结果 `Note:` 文案 | 网关不注入提示词；说明写入文档与前端；`Note` 只进通道 D 的 `Response.Note` |
| `/ws` TUI 命令（engines/priority 只读与 on/off） | 前端设置页展示启用/禁用与顺序，保存走 option API |
| `/union-search-engine` 交互式命令、测试后"建议禁用→应用禁用" | 前端设置页提供引擎状态/禁用入口；测试结果中的建议禁用由用户点击后写 `disabled_providers`（不自动应用） |
| settings bridge（`/api/dsh-union-search-settings/*`）、`runEngineTest(s)`、`searxng-probe` | 现有 option 读写 API + 新前端设置页 + `POST /api/option/search/test` + `POST /api/option/search/probe` + `GET /api/option/search/manual` |
| 凭据中心 / 设置页存 key / `keyStorage` | 只从环境变量读（`credential_env`），不存 DB/设置 |
| 旧 `settings.yaml` `free-search:` 段迁移 | 不适用（new-api 配置在 DB option，无历史 YAML） |
| `<untrusted-web-content>` 边界与 `stripBoundaryTags` | 属 dsh 工具渲染约定；网关返回 JSON，不嵌入边界标签，由客户端负责提示边界 |
| npm 版本检查与更新提示 | 不适用（随 new-api 版本发布） |

#### 3.9.12 合规、风险与许可

- **Bing/DDG 免费 HTML 抓取**：可能违反其服务条款；Bing 在查询无结果时返回无关缓存 SERP，必须保留相关性校验；Bing RSS 版权声明限制为个人非商业 RSS 聚合器使用，**不采用**。默认不启用，管理员显式加入 `provider_order` 才生效；文档写明风险。
- **免 key 匿名端点**（Tavily keyless、Firecrawl keyless、AnySearch、Exa/Keenable/Parallel MCP）：无官方 SLA，可能限流/改协议/下线；本机 2026-12-17 实测可用（CR 第 3 节），不代表生产长期可用；必须有回退链。
- **付费与模型内置后端**：使用各自 API key，产生上游费用；模型内置引擎只返回 citations/sources（**不返回模型回答**），仍按查询计 1 次搜索费，上游 token 成本由管理员承担；文档写明各后端 ToS 与计费。
- **平台与视频搜索**：各平台公开 API/页面的可用性与条款由管理员评估；Bilibili/Reddit/YouTube/Vimeo/Bing Videos/DDG Videos 可能反爬或改结构，失败按分类与 note 处理。
- **缓存**：默认关闭、按用户隔离；开启后同一用户的重复查询可能命中缓存（计 1 次），文档写明。
- **本机实测边界**：Bing HTML 返回 0 结果/无关结果、DDG 202 反爬（2026-12-17，本机出口）；生产容器出口未复测（§6 第 13 条）。
- **许可**：`dsh-union-search` 为 MIT；移植的适配器与逻辑文件头保留 `dsh-union-search v0.11.0, MIT, https://github.com/drscrewdriver/dsh-union-search`；`docs/operations/search-backend.md` 列"来源与许可"。

---

## 4. 文件结构与改动面

> **任务编号对照**：下文与 §3.8 的"任务 N"沿用初稿编号。任务 8 = 流式搜索计数补齐 + 拒绝文案；任务 9 = 前端设置页与 i18n；任务 10 = SearXNG 编排与运维文档。

新增（Go 与测试）：

```
service/search/provider.go              接口、Result/Response/Options、ProviderError/FailureClass
service/search/registry.go              29 个 Provider 工厂注册与 BuildProvider（未知 id 显式报错）
service/search/fallback.go              回退链、auto/multi 路由、失败分类、冷却、总预算、域名过滤、URL 去重、时间解析
service/search/cache.go                 进程内 LRU 50 缓存（按用户隔离、TTL、回退 TTL/5）
service/search/snippet.go               snippet 噪音清洗（默认 300、doubao 2000）
service/search/fetch.go                 抓取内核：SSRF/5 跳/字符集/挑战页/Markdown/selector/fields/链接绝对化/截断/Cookie
service/search/markdown.go              GFM 转换规则与后处理（基于选定转换库的规则补丁）
service/search/manual.go                手册主题常量（/v1/search/manual 与文档同源）
service/search/searxng.go               SearXNG 三态、多实例合并、语言检测、infobox/answers
service/search/bing.go                  Bing 免费 HTML 适配器 + 查询 token 相关性校验（文件头 MIT 归属）
service/search/ddg.go                   DDG / DDG Lite 适配器
service/search/anysearch.go             AnySearch 适配器
service/search/exa.go                   Exa 适配器（有 key REST / 无 key MCP）
service/search/tavily.go                Tavily 适配器（有 key Bearer / 无 key keyless）
service/search/keenable.go              Keenable 适配器（有 key REST / 无 key MCP）
service/search/firecrawl.go             Firecrawl 适配器（有 key / 无 key）
service/search/parallel.go              Parallel 适配器（有 key REST / 无 key MCP）
service/search/perplexity.go            Perplexity Search API 适配器
service/search/tinyfish.go              TinyFish 适配器（匿名 MCP / 带 Key REST）
service/search/deepseek_official.go     DeepSeek 官方适配器
service/search/serpbase.go              SerpBase 适配器
service/search/serply.go                Serply 适配器
service/search/you.go                   You.com 适配器
service/search/baidu.go                 Baidu 适配器
service/search/kimi.go                  Kimi 适配器
service/search/aliyun.go                Aliyun 适配器
service/search/zhihu.go                 Zhihu global / site 适配器
service/search/zhipu.go                 Zhipu 适配器
service/search/bocha.go                 Bocha 适配器
service/search/metaso.go                Metaso 适配器
service/search/doubao.go                Doubao 适配器
service/search/model_engines.go         OpenAI / Gemini / Claude / Grok 模型内置引擎（显式专用，可拆 4 文件）
service/search/platform.go              10 个平台搜索
service/search/video.go                 Bing Videos / DDG Videos
service/search/engine_tester.go         单引擎/全引擎测试执行器（管理端与 multi 共用）
service/search/probe.go                 SearXNG 实例探测（RootAuth 管理端）
service/search/provider_test.go         各适配器契约测试（httptest fixture；含 Bing 无关结果判 0、付费/模型内置）
service/search/fallback_test.go         回退链/失败分类/冷却/总预算/auto/multi/未列出后端零请求
service/search/cache_test.go            LRU/TTL/回退 TTL/租户隔离/命中计费
service/search/snippet_test.go          噪音清洗与 300/2000 上限
service/search/fetch_test.go            字符集/挑战页/截断/5 跳/跨域 Cookie/allow_private/SSRF fail-closed
service/search/markdown_test.go         GFM 转换 golden（dsh 58 用例行为）
service/search/platform_test.go         10 平台 fixture 与 vimeo 回落
service/search/video_test.go            视频合并/去重/全空报错
service/search/model_engines_test.go    4 个模型内置引擎 citations/sources 解析（不填 Answer）
service/search_billing.go               四条腿的共享计费入口（Compute/Reserve/Settle/Refund）
service/search_billing_test.go
setting/operation_setting/search.go     SearchSetting 注册与访问器（全部配置校验）
setting/operation_setting/search_test.go
controller/search_endpoints.go          通道 A 三组显式端点处理器（64KB 限额、SSRF fail-closed、计费）
controller/search_endpoints_test.go
controller/search_native.go             通道 D 网关原生端点处理器
controller/search_native_test.go
controller/search_admin.go              管理端引擎测试/探测/手册（/api/option/search/{test,probe,manual}）
controller/search_admin_test.go
relay/claude_search_sidecar.go          边车识别 + SSE/JSON 应答 + 计费/探针处置
relay/claude_search_sidecar_test.go
relay/claude_tool_rejection.go          非边车内置工具的错误文案（指向 enable_anthropic_sidecar）
relay/claude_tool_rejection_test.go
relay/channel/claude/server_tool_usage.go       流式搜索计数（任务 8）
relay/channel/claude/server_tool_usage_test.go
router/search-router.go                 通道 A 与 D 端点注册
```

新增依赖（`go.mod`/`go.sum`，实施前核对许可证与漏洞）：`github.com/andybalholm/cascadia`（CSS selector，BSD-2）、`github.com/JohannesKaufmann/html-to-markdown/v2`（GFM 转换，MIT）；`golang.org/x/net/html`、`golang.org/x/text`、`github.com/andybalholm/brotli` 与 `github.com/klauspost/compress` 已在 `go.mod`（br/zstd 解码复用，不新增）。

新增（前端、编排、文档）：

```
web/default/src/features/system-settings/models/search-settings.tsx
web/default/src/features/system-settings/models/section-registry.tsx    （修改，注册分区）
web/default/src/features/system-settings/models/index.tsx                （修改，分区入口）
web/default/src/features/system-settings/types.ts                        （修改，ModelSettings 类型）
web/default/src/i18n/locales/{en,zh,ja,ru,fr,vi}.json                    （按 i18n:sync 对齐）
deploy/compose/ 下的 search 编排 + SearXNG settings.yml（任务 10）
docs/operations/search-backend.md        多后端部署与配置说明：SearXNG 三态编排、provider/provider_order 示例、全部环境变量、缓存与隐私、Cookie 表环境变量、平台/视频/抓取说明、ToS/风险、来源与许可（任务 10）
README 更新（按文档规则补入口说明）
```

（注：`web/default/src/lib/types.ts` 不存在；实际类型在 `features/system-settings/types.ts`。）

修改：

```
controller/relay.go                     插入边车钩子（:328 之后、:330 之前）
router/main.go                          在 SetRelayRouter 之后、SetWebRouter 之前调用 SetSearchRouter
router/api-router.go                    在现有 option 路由组注册 /api/option/search/{test,probe,manual}
router/web-router.go                    isRelayNotFoundPath 加 /coding 前缀
router/web-router_test.go               /coding 前缀 404 回归（修改既有测试文件）
middleware/auth.go                      x-api-key 路径判断扩展到 CCR 与 /v1/search 端点（否则 401）
middleware/rate-limit.go                新增独立 mark `SW` 的 SearchEndpointRateLimit（不与后台 `SR` 共享预算）
common/ssrf_protection.go               新增 ValidateURLForFetch 与 WithFetchSSRFValidation（allowPrivate 显式传入，不继承全局 AllowPrivateIp）；返回解析得到的 IP 列表（供 pin）与 WithValidatedURLIPs 复用
relay/claude_handler.go                 调用拒绝文案 helper（非边车内置工具场景）
relay/channel/claude/relay-claude.go    流式计数字段补齐（任务 8 接线）
model/option.go                         validateOptionValue 单键校验 + 候选合并快照跨配置校验（UpdateOption/UpdateOptions 写库前）
setting/operation_setting/tools.go      新增 HasToolPrice 与 ResolveToolPriceForModel
service/http_client.go                  扩展 ssrfGuardedTransport：识别 WithFetchSSRFValidation 标记（用显式 allowPrivate 调 ValidateURLForFetch、复用 WithValidatedURLIPs 做 IP pin，不读全局 AllowPrivateIp/开关），并提供从 GetHttpClient() 克隆的 5 跳 CheckRedirect（逐跳专用校验 + 跨域剥离 Referer）；另加搜索后端用克隆函数（浅拷贝 client，浅拷贝后 `Timeout` 置 0，只把 CheckRedirect 换成返回 `http.ErrUseLastResponse`，复用 Transport 与连接池）
go.mod / go.sum                         新增 cascadia 与 html-to-markdown v2（实施前审计）
```

不改：`service/convert.go` 主体、`relay/common/` 协议转换件、既有透传路径、`relay/channel/claude/adaptor.go`。

---

## 5. 阶段划分与验收

| 阶段 | 内容 | 验收 |
|---|---|---|
| 0 | 起 SearXNG（Docker，`settings.yml` 开 `search.formats: [html, json]`，`127.0.0.1:8888`） | `curl 'http://127.0.0.1:8888/search?q=test&format=json'` 有 results |
| 1 | 配置 + Provider 注册表 + SearXNG 三态 + 首批中的 `searxng`/`bing` 两个适配器（其余 8 个首批后端在 1b）+ 回退链/失败分类/冷却 + auto/multi + 缓存 + snippet 清洗 + 计费（`search_setting`、`service/search`、`search_billing`、`HasToolPrice`） | 单测绿：Provider 故障/超时上抛、超限拒绝、计费公式精确、四条腿（资金/令牌/统计/日志）各断言、未知 provider 显式失败、无价格键显式失败、`HasToolPrice`/`ResolveToolPriceForModel` 按 (tool, model) 解析与价格删除联动校验；**Bing fixture 解析与无关结果判 0；失败分类/冷却/总预算；未列出后端零请求；默认仅 searxng；SearXNG 三态/双发合并；auto/multi；缓存与 snippet 清洗** |
| 1b | 通道 D 网关原生 API（`/v1/search*`）+ `advance_fetch` 全量 + 其余 8 个首批后端 + 平台 10 个 + 视频搜索 + 手册 + 管理端引擎测试/探测 | 逐端点与逐能力验收见下方清单 25-28、35-36、38（29-32 属阶段 1，33-34 属阶段 5）；本阶段适配器 httptest 契约测试（付费 15 与模型 4 在阶段 5） |
| 2 | 通道 A 三组显式端点（`/coding/v1/*`、`/v1/alpha/search`、`/v1/code/sessions/*/worker/*`） | 逐端点验收见下方清单 |
| 3 | 边车仿真（`relay/claude_search_sidecar.go` + 控制器钩子） | golden SSE 逐事件断言 + 真实 Claude Code 实测；**预扣=实收、无 `use_channel`、无渠道 used_quota 增量、半开探针释放、消费日志与用户统计各一行、Provider 失败不重试渠道、`ModelRequestRateLimit` 计数观测** |
| 4 | 流式计数补齐 + 前端设置页（全部配置 + 引擎测试/探测按钮 + 引擎状态/禁用入口） | 流式计数有账；设置页可存取（亮/暗主题），多后端/缓存/抓取/平台表与校验错误展示；测试/探测按钮调用管理端接口；`/union-search-engine` 式状态/禁用入口与测试后"建议禁用→应用禁用"（用户确认后写 `disabled_providers`）可用 |
| 5 | 付费 15 个（含 tinyfish）+ 模型内置 4 个后端 + 文档 + 集成验收 + 发布 | 全部适配器契约测试与阶段验收清单全绿；CR 记录后升级生产 |

**阶段 2 的验收清单（本轮补齐 fetch 与安全项）**：

1. **总开关与分开关**：`search_setting.enabled=false` 时三类通道 A 端点、通道 D `/v1/search*` 与边车钩子全部不生效（`handled=false`，走原透传/404 路径）；`enabled=true` 但单个 `enable_*=false` 时只有对应端点关闭。`enable_anthropic_sidecar=false` 时同形状边车请求必须原样走目标渠道，不建搜索计费会话。
2. Kimi search：`{text_query}` 与 `{text_query, search_mode:"links"}` 两种请求体都返回 200 + `search_results`；非 200 语义只用于错误分支。
3. Kimi fetch：200 + `text/markdown` + 正文；HTML/XML 走抽取，JSON/RSS/其他类型按文本透传并带 note；超 1MB 报错不截断。
4. Codex：`commands.search_query` 逐项计费（1 条与 4 条各测；按成功服务的查询数计，回退链内换后端不重复计）；`search_query` 超 4 条 400；未知命令 501。
5. CCR web-search：`{results:[{title,url,snippet?}]}`；`error_type` 匹配 `^\w{1,64}$`；web-fetch：`{url,text,content_type}`。
6. 鉴权与开关：未登录 401 JSON；关闭开关 404 且 Content-Type 非 text/html（`FRONTEND_BASE_URL` 为空的 SPA 兜底部署下）；`/coding` 前缀在 `isRelayNotFoundPath` 生效；CCR 用 Anthropic 风格 key 不 401。
7. 请求体边界：恰好 64KB 通过、64KB+1 返回 413、gzip 解压后超 64KB 返回 413（断言未调用 Provider、未发上游；handler 必然执行才能读到超限错误）。
8. 限流：默认开启时超限 429；后台 `/api/token/search` 与 `/v1/search` 各自计数互不消耗（独立 mark `SW`，不是共享 `SR`）；`SEARCH_RATE_LIMIT_ENABLE=false` 时放行（显式覆盖关闭语义）。
9. 安全：SSRF 开关关闭时 fetch 直接拒绝且上游未收到请求；私网 IP 与重定向链被拦；endpoint 带 userinfo 校验失败；上游错误体与 Cookie 的唯一 canary 标记不出现在 HTTP 错误、应用日志与消费日志；`UsingGroup=="auto"` 返回 400；余额不足 403 + `ErrorCodeInsufficientUserQuota`；成功请求产生消费日志且 `used_quota` 增加。

**以下逐项断言按条目标注的阶段执行**：11-17 属阶段 3；18 属阶段 4；10、19-20 属阶段 2；21 起按各自标注。阶段 3 本身必须包含：边车请求的搜索费预扣与实收一致（余额无残留模型预扣）、`use_channel` 不含该渠道、渠道 `used_quota` 未增、半开探针未被记为成功、消费日志一行、用户 `used_quota` 与请求计数各加一次、Provider 失败时返回 `SkipRetry` 且不触发第二次搜索、启用 `ModelRequestRateLimit` 时观察到的计数行为与文档一致（预期副作用，非豁免）。

10. **unmatched_tool_policy 分流**：1、2 命中而 3 不中时，`APITypeAnthropic/Aws/VertexAi` 渠道原样透传；其余渠道按默认 `reject` 返回 400 并带指向 `enable_anthropic_sidecar` 的文案；`strip` 时剥离工具并继续（仅非原生渠道）。`relay/claude_tool_rejection_test.go` 覆盖。
11. **非流式边车**：`stream=false` 返回等价 JSON message（content 数组含 server_tool_use + web_search_tool_result）；Provider 失败由控制器统一写出：未写帧时回 Anthropic 错误信封 JSON + HTTP 502（SSE 头重置），只写一个错误输出（不双写），不得返回空 content。
12. **客户端中断**：Provider 调用用 `c.Request.Context()`；取消后走失败路径（退款、不结算、不记成功），且不触发渠道重试。
13. **结算时机与结算失败**：响应写完并 Flush 后才结算；顺序为结算、判断会话状态、统计、日志。注入资金提交失败与令牌调整失败两种故障：未结算时金额按实际预扣暂记且 `quota_provisional=true`；资金已提交但令牌失败时 `IsSettled()==true`，金额必须取 `SettledQuota()`，不能记全额预扣。两者均记 `settle_error`/`reconcile_required` 与 `SettledTokenQuota()` 的金额和标志，不退款、不重试、不伪称四腿原子提交。另覆盖正金额信任用户仍全额预扣、显式免费不建资金会话、执行期间改价不影响本请求快照；统计失败记 `usage_stats_error`。
14. **免费模型照收**：付费与免费模型走同一搜索费路径（钩子在模型预扣之前，`ModelPriceHelper` 已执行），免费模型不进入无会话回退；未定价模型在钩子前 400，边车不可用（配置价格或接受未定价模型后才可用）。
15. **配置与密钥不回显**：`providers.<id>.credential_env` 只存变量名（`GetOptions` 可读回为变量名、非密钥）；日志与错误不回显 key；`RecordConsumeLog.Other` 只记 provider 名不记完整 endpoint；消费日志不写 query 原文。
16. **流式错误帧**：Provider 失败时仅由 `writeRelayErrorResponse` 写一个错误（未写帧 → JSON 信封；已写帧 → 单个 `ClaudeErrorEvent`），含非空 message，不得双写。
17. **次要断言**：管理员豁免仅在 DB option `GlobalRateLimitAdminExemptEnabled=true` 且会话 role >= RoleAdminUser、status=启用时生效；覆盖 env=true 但已有 option=false 时不豁免；单次实际超时 = `min(§3.9.1 表内默认值, timeout_ms, 剩余 total_timeout_ms)`；fetch 内容类型按 §3.9.9 分派且 1MB 上限在读 body 时强制；价格按 (tool, model) 解析——只有前缀键、当前模型未命中且无默认键时显式失败，显式把命中键配成 0 才视为免费。
18. **阶段 4 设置页**（设计见 §3.2 配置字段）：`search_setting` 各字段可存取、校验失败返回错误不落库；多后端表（provider_order/disabled/providers）、缓存、抓取、平台、模型内置引擎的 model/base_url 可编辑；测试引擎/测试全部引擎按钮调用管理端接口并展示结果；SearXNG 探测/设为首选、引擎状态/禁用入口与"建议禁用→应用禁用"（用户确认后写 `disabled_providers`）；亮/暗主题与移动端布局检查。
19. **Codex 多查询部分成功**：4 条中前 2 条成功、第 3 条失败，返回含失败序号的错误，按 2 条换算额度并退回余量；0 条成功才全额退款，异步退款排空后断言；`request_count` 只 +1。默认 $10/1000 次、QuotaPerUnit=500000、groupRatio=1 时预扣 20000、正常实收 10000，不得把次数 2 当额度。资金结算失败且会话未结算时暂记实际预扣并标 `quota_provisional`；资金已提交但令牌失败时取 `SettledQuota()`；两种故障均有 `reconcile_required` 与令牌腿状态的持久化对账日志。覆盖整体舍入、快照改价、客户端取消与响应写失败。
20. **跨配置校验**：`UpdateOptions` 同时改 `search_setting.billing_tool_name` 与 `tool_price_setting.prices` 时按候选合并快照校验（合法成对更新通过、删除被引用键拒绝）；单键 `UpdateOption` 同样；启动 `LoadFromDB` 诊断有记录。
21. **回退链（阶段 1/1b）**：首选失败按 `provider_order` 切换；`fallback_on=[]` 时不换后端直接报错；冷却中的后端跳过；缺 key 的后端跳过不算失败；总预算超时中止；未列入 `provider`/`provider_order`/`explicit_engine_allowlist` 的后端零请求；请求 `engine` 不在「启用集合 ∪ `explicit_engine_allowlist`」时 400 且上游零请求；显式专用作首选时不自动追加未列出的普通后端；回退成功只按 1 次计费；全部失败退款。
22. **失败分类与冷却（阶段 1）**：401/403 → `auth` 会话冷却；402/quota 文案 → `quota` 会话冷却；429 冷却不重试（时长按 §3.9.3：`Retry-After` > `X-RateLimit-Reset` > 缺省 60s）；5xx/超时 → 同后端重试一次；0 结果/解析失败 → `invalid-response` 不冷却；成功后清除冷却；分类只记状态码与类别，不记上游响应体。
23. **时间过滤与选项（阶段 1b）**：`parseTimeRange` 固定档/相对/长单位别名/绝对解析单测；各后端参数映射（SearXNG `time_range`、DDG `df`、Tavily `time_range`、Firecrawl `tbs` 含绝对日期、Exa `startPublishedDate`、Keenable `published_after`、Parallel `after_date`/软过滤）；Bing `adlt` 用字面 off/moderate/strict、DDG `adlt` 映射 -1/0/1；绝对日期在固定档后端按 7 天近似并在 note 说明；首选不支持时间过滤时跳过并记 `preferred skipped (time-filter)`；其余不支持者排链尾、忽略过滤参数，由它回答时 Note 记 `time-filter ignored by <engine>`；域名过滤在结果侧生效；`auto` 按 CJK/非 CJK 头部路由且要求显式 `provider_order`。
24. **多后端设置校验（阶段 1）**：`providers` 未知 id/未知字段拒绝；`endpoint`/`endpoints` 仅 `searxng` 且拒 userinfo；`searxng_mode` 三态与端点必填校验；`credential_env`/`fetch_cookie_map_env` 密钥形态拒绝；`provider_order` 重复/非法 id/含显式专用拒绝；`platforms` 非法 id 拒绝；`explicit_engine_allowlist`/`fetch_cookie_groups` 非法或重复拒绝；`timeout_ms`/`total_timeout_ms`/`fetch_timeout_ms`/`max_fetch_chars`/`cache_ttl_minutes`/`multi_max_engines` 越界拒绝；`base_url` 拒 userinfo。
25. **抓取增强（阶段 1b）**：GBK/GB2312 解码为 GB18030；200 挑战页判失败；`max_fetch_chars` 默认 20000/请求可到 60000 截断；1MB 超限报错；SSRF fail-closed（含全局 `AllowPrivateIp=true` 且 `fetch_allow_private=false` 时私网仍拒、全局 `EnableSSRFProtection=false` 且 false 时入口拒绝）不变；允许 5 跳且第 6 跳拒绝；跨 origin、降级与后续跳 Cookie/Authorization/Referer 不恢复；`allow_private` 默认拒绝、显式开启才放宽；RSS/JSON 透传；frameset/JS 壳 note。
26. **平台搜索（阶段 1b）**：10 个平台各有 fixture 契约测试（含标题去标签、摘要截断、错误结构）；`platforms=[]` 时全部平台 400（默认不向平台发请求）；禁用与未知平台 400、上游错误 502；每平台 15s 超时；结果上限 5/10；vimeo 空结果回落 `site:vimeo.com` 且只保留 vimeo host；v2ex note。
27. **视频搜索（阶段 1b）**：`enable_video_search=false` 时 404；bing `vrhm` 解析与反爬判 `bot-wall`；ddg vqd + `v.js` 解析（`content` 不消费，snippet 由 uploader/duration/published 拼接）；`source` 缺省合并去重到上限；缺源 note；每源 15s 超时；全空 502 不返回空成功。
28. **advance_fetch 全量（阶段 1b）**：`selector` 命中/多命中/0 命中回退；`fields` 语法（`label=sel`、`label=sel|attr`、未命中空值、500 字截断）；`mode=text` 块边界；Markdown golden 覆盖表格/隐藏节点/伪协议/断链/标题归一/零宽与 nbsp；相对链接绝对化与跟踪参数剥离；`smartTruncate` 行/空格/围栏/代理对安全；Cookie 表仅来自环境变量、按 host 匹配（域名小写化、剥前导点）、仅 https 发送、跨域重定向丢弃、`fetch_cookie_enabled`/`fetch_cookie_groups` 门控（未授权组命中条目返回 403）、不进日志；UA/Referer 覆盖；超时取 `fetch_timeout_ms`（默认 15000）。
29. **缓存（阶段 1）**：默认关闭；`CacheScope` 为空时禁用；键含用户 ID、query、max_results、`time_range` 原始值、language、排序后的 allowed/blocked domains、显式 engines、实际首选、排序后的 disabled 与链顺序（不同过滤条件/时间/语言不互相命中，具体用例至少覆盖 time_range 与 max_results 差异）；开启后 LRU 50 淘汰、TTL 生效、回退条目 TTL 为 1/5、按用户隔离（不同用户同查询不共享）、命中返回副本、命中按 1 次计费、失败不缓存；通道 D 输出 `cache=hit|miss|disabled`。
30. **snippet 清洗（阶段 1）**：噪音短语剥离、行首 markdown 标记剥离、空白折叠、默认 300 字与 doubao 2000 字上限；只在链出口/引擎测试应用一次。
31. **multi（阶段 1）**：默认取 auto 路由前 `multi_max_engines` 个；显式 engines 去重、禁用过滤并受 `explicit_engine_allowlist` 约束；URL 规范化合并与 `seen_in` 排序（命中数降序、首现顺序升序）；`enginesUsed/failed/skipped` note；全部失败报错；multi 整体失败回退单引擎链并记 note；按 1 次计费。
32. **SearXNG 三态（阶段 1）**：local/custom/public 互斥不回落；缺省 `local`（dsh 默认 `public`，属安全差异）；custom 空列表报配置错误；custom >=2 双发合并（两实例都命中优先、单实例成功、双双失败后顺序兜底）；语言检测（假名/谚文/西里尔/汉字）与 `searxng_language` 锁定/归一；infobox 归入结果、answers 进 `Answer`；全空判 0 结果；**answers-only 在链层按 `invalid-response` 回退，不单独当成功**（全链失败时报错不返回空成功）。
33. **模型内置引擎（阶段 5）**：4 个适配器 fixture 只解析 citations/sources（**不填 `Answer`**，与 dsh 一致；含 `utm_source=openai` 剥离）；`EXPLICIT_ONLY` 不进入 auto/multi 默认集与 `provider_order`；`provider`/`engine`/`explicit_engine_allowlist` 显式指定才调用；缺 key 跳过不算失败；`model`/`base_url` 生效；单次超时取 min(45s, `timeout_ms`, 剩余总预算)；按查询计 1 次。
34. **付费后端（阶段 5）**：15 个适配器逐一契约测试（请求体/鉴权头/解析/错误码/超时）；无 key 跳过；时间映射（baidu `page_time`、doubao `TimeRange`、zhihu_global `publish_time`、zhipu `search_recency_filter`、bocha `freshness`、perplexity `search_recency_filter`）；`tinyfish` 覆盖匿名/带 Key 两档、本地截条数与配置了 key 失败不降级匿名；`anysearch` 带 key 401/403 时同引擎匿名重试一次并记 note、env key 指纹变化或带 key 成功即清除 sticky、忽略表只存指纹前缀不存明文；失败分类与回退。
35. **通道 D 原生端点（阶段 1b）**：`enable_search_api` 关闭时 404 JSON（不落 SPA HTML）；`allow_fetch` 控制 fetch、`enable_video_search` 控制 video；鉴权/独立 mark `SW` 限流/64KB/`UsingGroup=="auto"` 400/余额不足 403/消费日志与 `used_quota`；`/v1/search` 的 `engine`/`engines` 白名单约束与 400、`time_range`/域过滤/`note`/`cache` 标记；`/v1/search/manual` 只含静态主题（`engines` 主题 404，动态清单在 RootAuth 的 `/api/option/search/manual`）且不计费。
36. **管理端引擎测试/探测（阶段 1b）**：`POST /api/option/search/test` 仅 Root 可调、响应 `{"results":[...]}` 固定形状；缺省不含 `auto`/`multi`（显式列出才测）、模型内置仅显式列出才测；逐引擎 `ok`/`fail`/`disabled`、`failure_class`、缺 key 文案；单引擎 60s、整批 120s、并发 3；不计费、不写消费日志、不受 `SearchEndpointRateLimit` 限制；日志记 admin 与引擎列表、不写 query 原文。`POST /api/option/search/probe`：最多 20 个 URL、5s/URL、并发 5，200+JSON 数组判 ok、200 非 JSON 给 settings.yml 提示，不自动保存。
37. **host 胶水边界（阶段 4/5）**：网关不注入系统提示词、不嵌 `<untrusted-web-content>`；文档手册与 manual 端点同源；前端设置页补 `/union-search-engine` 式的引擎状态/禁用入口与"测试后一键应用禁用"流程（写 `disabled_providers`，仅用户确认后生效）；Cookie 表与 key 均不出现在 DB option、日志与错误中。
38. **SearXNG 探测（阶段 1b）**：见第 36 条 probe 断言；探测候选 URL 拒 userinfo、结果含 latency/status/hint；"设为首选"只在前端把探测成功的地址写入 `providers.searxng.endpoint/endpoints` 并走保存校验后生效，不自动落库。

39. **Perplexity Search API（阶段 5）**：请求体只含 `query`/`max_results`/`search_type`/可选过滤字段，不调 `/chat/completions`；解析 `results[]`，`Answer` 为空；HTTP 200 正文 `error` 为真时判业务错误；`time_range=hour` 映射 `search_recency_filter=hour`；fixture 覆盖空结果与 429。
40. **搜索请求边界（阶段 1）**：搜索后端遇 3xx 不跟随、不重试、直接回退且不请求 `Location` 目标（`ProviderError` 含 `RetryAfter`/`RateLimited` 供编排层使用）；`Retry-After` 按该值冷却、`X-RateLimit-Reset` 秒/毫秒换算、非法值回退 60s；结果条目含内嵌凭据、双向控制符、行分隔符或超长 URL 时被丢弃且不挤占 `max_results`，`Title`/`Snippet`/`SiteName` 的 C0/C1 与双向控制符被清除；克隆 client 后 `Timeout=0`、只由 context 控制时长；`base_url` 带查询串或 fragment 校验失败，`base_url` 只追加该后端固定接口路径、不追加用户可控路径（`kimi` 国际站 `https://api.moonshot.ai/v1` → `/tools/search` 用例）；SearXNG 实例失败原因与 403/拒连提示只进应用日志且剥离 endpoint，不出现在客户端错误或 `Note`。

**Grok hosted、Responses `web_search` 仿真**：不在本次范围，后续另行评估；除宿主 UI/命令胶水按 §3.9.11 映射外，插件搜索族能力已全部纳入本方案（M8-M17）；SearXNG 实例探测、`/union-search-engine` 入口与测试后"建议禁用→应用禁用"流程也已列入。

---

## 6. 未覆盖与待实测（不得当作已解决）

1. **CCR 端点契约未端到端验证**：字段名来自 2.1.335 字符串池；超时/重试/截断数值未能核实且已出现可配置环境变量（`CLAUDE_CODE_WEBFETCH_DEADLINE_MS` 等）。阶段 2 验收须抓包校正。
2. **Codex `/v1/alpha/search` 响应**：`SearchResponse` 确为 3 字段，`output`/`results` 已确证，第三字段名与 `results[]` 条目字段名（`snippet`）未解析；**实际鉴权头是 Bearer 还是 `x-api-key` 未核实**（当前按 Bearer 设计，若为 x-api-key 需扩展 `middleware/auth.go` 路径判断）。阶段 2 用真实 codex 抓包校正。
3. **Kimi 协议**：请求体已更新为 `{text_query, search_mode:"links"}`；未端到端实测（api_key 已换，会 401）。**实际鉴权头是 Bearer 还是 `x-api-key` 未核实**（Kimi 二进制同时含两者，当前按 Bearer 设计；若为 x-api-key 需扩展 `middleware/auth.go` 路径判断）。**fetch 非 200 后客户端回落本地直连抓取**，网关无法阻止，属已知边界。
4. **`use_responses_lite` 跳过 hosted 工具**：属客户端行为，本仓源码查无实现（C10），网关侧不做判定。
5. **Kimi fetch 对 200 不校验 Content-Type**：已由二进制证实（客户端直接 `response.text()`）。
6. **Anthropic "search backend 不可配置"**：无官方出处（C7），不作为方案约束。
7. **dsh**：dsh 的断链修复（2026-12-16 实测 316 个）不在本计划范围；**内置 web 搜索已按边车形态覆盖**（缺省 `tool_choice` 的第二形态，见 §3.4），把 `dsh-web-search-deepseek` 的 endpoint 指向网关即可。
8. **上游 `/v1/alpha/search` 的吸收**：本方案不吸收上游的渠道透传实现（C1），而是自建本地搜索端点。
9. **非流式边车**：客户端支持 `type=="assistant"` 非流式响应，但网关侧的非流式错误信封与真实客户端未验证（§3.4 已定义成功形态）。
10. **omp 边车形态**：无证据表明其边车满足 §3.4 三条识别条件——归未覆盖；架构图与矩阵均已标注。
11. **Claude Code 2.1.335/2.1.346 的边车值级参数**：`max_uses:8`、`tool_choice` 形状、thinking 值、`enablePromptCaching:false` 在字节码下不可静态读取，三条件仅字面级一致；阶段 3 前先用真实客户端抓包确认请求仍满足三条件，不满足则暂停实施并重评。
12. **上游 DeepSeek 高级自定义渠道搜索/抓取路径（`e8298df63`）**：不在本分支；若合入上游，可由同一 `service/search` 承接，另行评估。
13. **Bing/DDG 免费 HTML 抓取的生产出口可达性未验证**：2026-12-17 本机实测 Bing HTML 返回 0 结果/无关结果（RSS 也无关）、DDG HTML 202 反爬（CR-DSH-UNION-SEARCH-RESEARCH 第 3 节）；生产容器出口未复测。阶段 1 验收须从隔离/生产出口复测并记录，不可用则保持默认不启用。
14. **免 key 匿名端点无 SLA**：Tavily keyless、Firecrawl keyless、AnySearch、Exa/Keenable/Parallel MCP 于 2026-12-17 本机均 200；它们是匿名额度/非正式契约，可能限流、改协议或下线。阶段 1b 验收须从目标出口复测；失败按回退链处理，不得当作稳定唯一后端。
15. **Codex `search_query[].recency` 语义未抓包确认**：是秒、天还是枚举未定；阶段 2 映射到 `Options.Recency`/`PublishedAfter` 前先抓包确认（同 §6 第 2 条）。
16. **多副本冷却状态**：冷却表在进程内（与 dsh 相同），多副本部署时各副本独立冷却/重试；冷却与 LRU 都是进程级全局状态，单租户可影响其他租户的选路/淘汰；如需全局冷却或租户隔离配额需 Redis/配额层，另行评估（v1 不做）。
17. **付费与模型内置后端契约未逐个核对**：阶段 5 的 Perplexity/DeepSeek 官方/SerpBase/Serply/You/Baidu/Kimi/Aliyun/Zhihu global+site/Zhipu/Bocha/Metaso/Doubao/TinyFish 与模型内置 OpenAI/Gemini/Claude/Grok 按 dsh 适配器与上游当前文档移植（Perplexity 独立 Search API、Kimi 国际站、TinyFish 三项改按 Magpie 文档，见 §6 第 26 条），实施前逐个抓包确认；本方案未逐个验证。模型名与 Base URL 默认值（`gpt-6-luna`、`gemini-3.8-flash`、`claude-sonnet-5-5`、`grok-4.2`）可能变化，均可在 `providers.<id>.model`/`base_url` 覆盖。
18. **dsh-union-search 版本与解析稳定性**：移植基线为 v0.11.0（web profile；dsh-tui 为 v0.10.25）；后续版本可能改变端点与解析，不自动跟随。Bing HTML 解析须用 fixture 覆盖属性引号变体、结构变化与超大 HTML（1MB 上限内）。
19. **抓取增强的真实站点验证**：GBK/GB2312 解码、200 挑战页识别与 `max_fetch_chars` 截断目前只按 dsh 源码与 fixture 设计，尚未在真实中文站点与挑战页上验证；阶段 1b 验收补真实站点样本。
20. **平台与视频搜索的可用性未实测**：10 个平台 API/页面与 Bing Videos、DDG Videos、YouTube、Vimeo 的当前可达性、反爬与字段结构未在本机逐项验证（2026-12-17 只核实了 dsh 源码）；阶段 1b 从目标出口复测，失败按分类与 note 处理。
21. **Go HTML→Markdown 与 CSS selector 库的规则一致性未验证**：`github.com/JohannesKaufmann/html-to-markdown/v2` 与 `cascadia` 尚未引入；与 dsh turndown/gfm 的差异须用 golden 用例（含 58 个 Markdown 用例行为）验证，不一致处补规则；依赖的许可证与漏洞审计在实施前完成。
22. **缓存的多副本与隐私行为**：缓存为进程内按用户隔离，多副本部署时各副本独立缓存；开启缓存后的隐私说明与计费口径（命中计 1 次）需在文档与验收中确认。
23. **Cookie 表环境变量与 allow_private 的部署验证**：`fetch_cookie_map_env` 的内容格式、域名归一、仅 https 发送、`fetch_cookie_enabled`/`fetch_cookie_groups` 的 403 分支、跨域重定向丢弃与 `fetch_allow_private` 在真实部署（含代理、内网地址）下的行为未实测；阶段 1b 用 httptest 与隔离环境验证。
24. **模型内置引擎的成本与计费口径**：网关按查询计 1 次搜索费，但上游按 token 计费的实际成本与模型回答质量未评估；文档须写明成本由管理员承担，是否对用户加价另行决定。
25. **管理端引擎测试/探测对真实上游的调用**：`POST /api/option/search/test` 与 `POST /api/option/search/probe` 会真实调用后端/候选实例并可能消耗额度；默认查询词、60s/120s 预算、并发 3/5 与限流策略（管理员手动触发）需在阶段 1b 确认，避免误触大量付费调用或把探测打到不可信地址。

26. **Magpie 增补项未逐个调用核实**：`perplexity` 独立 Search API、`tinyfish` 匿名 MCP 与 REST、`kimi` 国际站端点、`Retry-After`/`X-RateLimit-Reset` 头、结果 URL 卫生规则均来自 `guotree/magpie-websearch` v0.7.3 的 README/`PROVIDERS.md`/`technical-reference.md` 文本，未在本机调用验证；阶段 5 与阶段 1 验收分别抓包确认，失败按 §3.9.3 回退。

---

## 7. 与交接单工作项 A 的边界

交接单 A 项（Grok `/v1/responses` 打到 Anthropic 渠道 → 500）根因是协议转换缺失，属 relaykit 迁移范畴，与本搜索方案无关，不在此处理。两者仅共享"真 Claude 渠道透传"这一条现状事实。