# CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-12-16：内置搜索方案 v2 复核（多路独立评审与修订）

## 采样与基线

- 时间：2026-12-16 21:50 至 2026-12-17（Asia/Shanghai）。
- 仓库：分支 `dev`，评审起始 HEAD `580f81c1a`（工作区 clean）；评审期间并行会话把 HEAD 推进到 `98cc2d079`（只动 `desktop/mygo-app`），并出现他会话未提交的 `go.mod`/`go.sum`/`.github/workflows/pr-check.yml`，本轮未触碰。文档行号按 `98cc2d079` 实读。
- 对象：`docs/architecture/ai-tools-search-support-plan-v2.md`（原 422 行）与 `docs/architecture/ai-tools-search-support-handoff.md`（原 119 行）。
- 方式：多路独立评审（仓库规则 §13）——
  - 3 个 Orca Codex worker（`orca orchestration worker-start --environment local --worktree current --agent codex`）：计费集成（`ctx_e413b58d5210`）、协议契约（`ctx_8a9d9e8194f3`）、安全一致性（`ctx_7d153edb2a69`），报告在 `/tmp/search-plan-recheck/orca-*.md`。
  - 4 个 Claude 只读子代理：引用漂移与计数、计费链路、路由中间件安全、客户端二进制契约，报告在 `/tmp/search-plan-recheck/claude-*.md`。
  - 主代理对每条结论直接读源码/二进制/容器复核后才采信；两个 Claude 子代理首轮因单次输出超 64k token 被截断，改为先落盘再复评。

## 本轮命令与结果

| 命令 | 结果 |
|---|---|
| `git rev-parse --short HEAD` | `580f81c1a` 起始，收尾 `98cc2d079` |
| `claude --version` / nvm 版本 / `codex --version` / `~/.kimi-code/bin/kimi --version` | `2.1.335` / `2.1.346` / `codex-cli 0.177.4` / `2.10.0` |
| `find ~/.dsh/profiles/node_modules -type l ! -exec test -e {} \; -print \| wc -l` | `316`（原文档 326） |
| `docker exec new-api /new-api --build-info` | `v1.2.1`，commit `bce3ba8f5`，2026-12-14T15:04:38Z（原文档 `4527d7666...-litefix2`） |
| `grep -a -b -o 'search_mode[^,}]*' ~/.kimi-code/bin/kimi` | `108220834:search_mode: "links"`；`text_query` 在 `108220811` |
| `git merge-base --is-ancestor e8298df63 HEAD` / `98696526d` / `a4d1ed6da` | 退出码 1 / 0 / 0 |
| `curl -X POST :3001/coding/v1/search`（复测） | 200 `text/html`（SPA 兜底） |
| `curl -X POST :3001/v1/alpha/search`（复测） | 404 `application/json` |

## 分级问题与处置

级别口径：P0 致命（设计自相矛盾或必然错账/错安全）；P1 严重（主要功能或资金/安全风险）；P2 一般（事实错误、行号漂移、验收缺口）；P3 轻微（表述、索引、计数）。

### P0（3 条，已修入 v2.1）

1. **边车拦截点与 `addUsedChannel` 顺序矛盾**：控制器在 `ClaudeHelper`（`controller/relay.go:354`）之前已执行 `beginResponsesStreamRelayAttempt`（`:348`）与 `addUsedChannel`（`:349`），在 `ClaudeHelper` 内拦截无法满足"`use_channel` 不含该渠道"的验收断言。修法：钩子移到重试循环内 `relayInfo.IsStream` 还原（`:328`）之后、计价预扣块（`:330-344`）之前，命中后无模型预扣、无渠道用量。
2. **边车结算漏消费日志与用量统计**：`SettleBilling`/`PostConsumeQuota` 只动资金与令牌两腿；`RecordUsageStats` 与 `RecordConsumeLog` 由 `PostTextConsumeQuota` 另调（`service/text_quota.go:959,1054`）。修法：`service/search_billing.go` 四条腿（资金/令牌/用户统计/消费日志），`RecordUsageStats` 因连渠道一起加而不能直接用。
3. **通道 A 无预扣会话的结算缺余额守卫且丢失订阅资金源**：`PostConsumeQuota` 无 SQL 守卫（`service/quota.go:634-677`），订阅依赖 `BillingSession` 写入的 `BillingSource`（`service/billing_session.go:651-666`）。修法：通道 A 用 `GenRelayInfoOpenAI` 构造 `relayInfo` 走 `PreConsumeBilling`/`SettleBilling`/`Refund`。

### P1（5 条，已修入 v2.1）

1. **边车 502 未标 `SkipRetry` 会触发渠道重试**（默认重试范围 300-599），可能重复搜索并把搜索故障记成渠道错误。修法：`SkipRetry` + 非 `ChannelError`。
2. **`billing_tool_name` 只校验保存时点**：价格键可后删，`GetToolPriceForModel` 对缺键与免费都返回 0。修法：新增 `HasToolPrice`、价格变更联动校验、运行时缺键显式失败。
3. **SSRF 开关 fail-open 无测试**：`common/ssrf_protection.go:549-551` 关闭时直接放行。修法：handler 入口显式拒绝 + 回归测试断言上游未收到请求。
4. **endpoint userinfo 与上游错误体回显无测试**：现有 URL 校验不查 `parsed.User`。修法：校验拒绝 userinfo；测试用秘密标记断言错误与日志不含原文。
5. **基线与生产事实过期**：见采样表（`52d63c24e` 等浅克隆不可达、生产 `bce3ba8f5`）。修法：三份文档统一更新并写明采样时间。

### P2（15 条，已修入 v2.1）

1. 「全仓无 `StatusPaymentRequired`」失效（`relay/channel/openai/relay-openai.go:384`）。
2. file:line 批量漂移 42 处、失效 7 处（含 `service/pre_consume_quota.go` 已删除，403 移至 `service/billing_session.go:509,516,691,697`）。
3. NoRoute 在非 master 且 `FRONTEND_BASE_URL` 非空时为 301（原写 307；master 会忽略该变量）。
4. 模型请求限流主体为 `userId` 或 `userId:group`（`middleware/model-rate-limit.go:294-305`）。
5. `GetHttpClient` 非"唯一带 SSRF wrapper + pin 的客户端"（代理客户端亦带，pin 不同）。
6. `download.go` 先例已改为带 5 分钟兜底的 `WithTimeout`。
7. Kimi 2.10.0 搜索请求体新增 `search_mode:"links"`；fetch 非 200 回落本地直连。
8. 客户端版本基线过期；2.1.335 的 Bun 字节码使值级参数（`max_uses:8` 等）不可静态复现。
9. 边车"目标渠道保留工具"缺判定谓词；定案为 `info.ApiType ∈ {APITypeAnthropic, APITypeAws, APITypeVertexAi}`。
10. `auto` 组在通道 A 无确定倍率；定案为显式 400。
11. 免费模型走无会话回退；钩子前置后消失。
12. §4 文件清单不闭合（补 `controller/relay.go`、`relay/claude_tool_rejection.go`、`web-router_test.go`、前端入口与 locale、compose/settings、运维文档、README）。
13. 阶段 2 验收缺 fetch 与安全边界；阶段 3 缺模型限流观测；64KB 边界测试未入矩阵。
14. 「本机无任何搜索服务或 API key」表述过期（Kimi 配置已有凭据，值不回显）。
15. 响应体上限只写原则，初稿测试 `TruncatesAt1MB` 与 `ReadAllWithLimit` 冲突；明确"超限拒绝"。

### P3（4 条，已修入）

1. dsh 断链 316（原 326）。
2. 初稿 1040 行且已入库；AGENTS 索引补本轮 CR。
3. omp 归类三份文档统一为"未覆盖"。
4. 初稿旧结论加"历史错误，不得采用"标记。

## 修订落盘

- `docs/architecture/ai-tools-search-support-plan-v2.md` 重写为 v2.1（2026-12-17 修订）：新增 §0.1 R1-R16 修正表、四条腿计费、控制器钩子、安全与验收清单。
- `docs/architecture/ai-tools-search-support-handoff.md` 重写（126 行），与 v2.1 对齐。
- `docs/architecture/ai-tools-search-support-plan.md`：横幅更新 + 7 处小节加"历史错误，不得采用"标记。
- `docs/architecture/README.md`：v2 条目更新为 v2.1（2026-12-17 修订）。
- `docs/reviews/README.md`、`AGENTS.md`：索引补本轮 CR。

## 复评

见下节（第二轮独立复评结果在本文件追加）。

## 未覆盖边界

- 所有结论均为静态核对；未运行 Go/Bun 测试、未启动 Gin、未做真实客户端抓包。
- Claude Code 2.1.335/2.1.346 的边车值级参数、CCR 超时/截断数值、Codex `SearchResponse` 第三字段与 `results[]` 条目名仍未解析（已在 v2.1 §6 列为待实测）。
- 上游 `789c97019` 仅定点读取指定文件，未全仓 grep。

## 第 2 轮复评（2026-12-17，独立会话补充）

- 对象：v2.1（`ai-tools-search-support-plan-v2.md`，2026-12-17 修订后）。
- 基线：dev HEAD `01dbeed3c`（本轮复核时点；此后并行会话推进到 `7c18089ee`，改动 `.github/workflows/*`、`desktop/mygo-app/go.mod`、`go.mod`/`go.sum` 与若干 CR 文档，未触及本方案引用文件）。
- 方式：4 路只读复核（代码锚点、计费链路、安全/配置/前端、客户端协议）+ 主代理逐条复现。第 1 轮结论与 v2.1 的 R1/R2/R3 独立吻合（边车拦截点、结算缺统计与日志、无会话结算缺守卫）。
- 结论：v2.1 的 P0 全部成立且已修入；另发现 7 处未覆盖或偏差，已就地修入 v2.1。

### 第 2 轮发现（已修入 v2.1）

| 级别 | 问题 | 修入位置 |
|---|---|---|
| P1 | 未要求配置读取走快照：v2.1 §3.1 ADR-1 只说"每次调用按当前配置构建"，未指明访问器。仓库已统一用 `config.SnapshotOf`/`ReadLiveAs` 修数据竞争（`setting/config/config.go:104,124`；范式 `setting/system_setting/fetch_setting.go:39-50`） | §3.1 ADR-1 补"必须走 `SnapshotOf`/`ReadLiveAs`，不得直接读包级指针" |
| P2 | 未覆盖 `updateConfigFromMap` 对未知子键静默忽略（`setting/config/config.go:271-345`）：拼错的 `search_setting.*` 子键会写库并被永久忽略 | §3.2 补"校验钩子须拒绝 `search_setting.` 下未知子键" |
| P2 | `SearchRateLimit()` 已挂在 `router/api-router.go:152,347,390`（礼品码、令牌搜索、日志搜索），共用 `SR` 键族；复用到新搜索端点会与后台搜索共享 10 次/60 秒/用户预算 | §3.6 补"共享预算"说明与独立 mark 选项 |
| P2 | §4 前端路径写错：`web/default/src/lib/types.ts` 不存在，实际类型在 `web/default/src/features/system-settings/types.ts`；分区注册在 `models/section-registry.tsx`；locale 为 6 个文件 | §4 前端清单改为实际路径 |
| P2 | 流式计数缺口只写了 `HandleClaudeResponseData` 由非流式 `ClaudeHandler` 调用，未提 AWS Bedrock 非流式同样调用（`relay/channel/aws/relay-aws.go:365`）且 AWS 流式（`:372`）同样不计数 | §1.1 与 §3.5 补"须覆盖 Claude 与 AWS 两条流式路径" |
| P3 | `router/main.go` 行号 `:17`/`:25` 偏一位，实际 `SetRelayRouter` 在 `:18`、`SetWebRouter` 在 `:26`（`:19` 为 `SetVideoRouter`） | §3.7 改为 `:18`/`:26` |
| P3 | `QuotaPerUnit` 可被 DB option 覆盖（`model/option.go:703-704`，校验 `:827`），文档按固定 5000 表述 | §3.5 补"按运行时值计算" |

### 第 2 轮复核确认成立（未改）

- v2.1 钩子位置依赖 `info.ApiType` 的谓词可用：`getChannel`（`controller/relay.go:1227`）在 `:1431` 调用 `InitChannelMeta`，早于钩子（`:328` 之后）；`RelayInfo` 嵌入 `*ChannelMeta`（`relay/common/relay_info.go:333`），不会 nil 解引用。
- `relaycommon.GenRelayInfoOpenAI` 存在（`relay/common/relay_info.go:752`）；`RecordConsumeLogParams` 在 `model/log.go:442`；`relay/relay_adaptor.go` 的 Anthropic/Aws/Vertex 注册在 `:58/:80/:92`；SSRF fail-open 在 `common/ssrf_protection.go:549-551`；`middleware/rate-limit.go` 的 `id==0` 401 在 `:342-344/:355-357`。
- v2.1 的 `HasToolPrice` + 运行时缺键显式失败、`SkipRetry` 且非 `ChannelError`、通道 A 用 `GenRelayInfoOpenAI` + `PreConsumeBilling`/`SettleBilling`/`Refund`、`auto` 组显式 400，均与当前代码一致。

### 第 2 轮未覆盖（保持待实测）

- 与上一节「未覆盖边界」相同；本轮未运行 Go/Bun 测试、未启动 Gin、未做真实客户端抓包。
- 本轮未复跑 dsh 断链计数（沿用 v2.1 的 316）。


## 第 3 轮复评（2026-12-17，Orca Codex worker + Claude 只读子代理）

- 基线：HEAD `7c18089ee`（领先 origin/dev 3 个提交；`580f81c1a..7c18089ee` 改动仅 `.github/workflows/*`、`desktop/mygo-app`、`go.mod`/`go.sum`、docs，Go 业务源码零变更）。relaykit 阶段 1 仍未落地（仓库无 `relaykit/`）；生产与隔离容器仍为 `v1.2.1` / `bce3ba8f5`。
- 方式：1 个 Orca Codex worker（`ctx_427421f0ad93`，报告 `/tmp/search-plan-recheck/recheck-codex.md`）+ 1 个 Claude 只读子代理（报告 `/tmp/search-plan-recheck/recheck-claude.md`），主代理逐条复核后修入。

### 第 3 轮发现与处置（已修入 v2.1 §0.2 R17-R23）

| 级别 | 问题 | 修入位置 |
|---|---|---|
| P1 | 边车 Provider 失败自己写 `event: error` 帧再返回 `apiErr`，控制器 `writeRelayErrorResponse`（`controller/relay.go:169-180,575-605`）会再写一次，导致双写 | §3.4 失败语义：边车绝不自己写错误，统一由 `writeRelayErrorResponse` 写（未写帧回 JSON 信封，已写帧补一个 `ClaudeErrorEvent`） |
| P1 | 结算失败退款语义矛盾：§3.4"不退款"与 §3.5"任一步失败 Refund"冲突 | §3.4/§3.5：仅 Provider 阶段（搜索失败、客户端中断、响应写出失败）可 Refund；进入结算阶段后禁止 Refund |
| P1 | Codex 多查询部分成功时全额退款违反按实际调用计费 | §3.5 状态机：逐条执行、按成功次数折算额度后 `Settle(actualQuota)`（`ComputeSearchQuota(snapshot, okCount)`，不得把次数直接当额度传），0 成功才退款；失败返回错误并记失败序号 |
| P2 | 四条腿失败路径未定义（易实现成 `SettleBilling` 出错就 return） | §3.5 `SettleSearchQuota`：顺序结算 → 计算 charged → 统计 → 日志，错误收集不提前返回；`settle_error`/`usage_stats_error` 写入日志 `other`；`LogConsumeEnabled` 门控（`model/log.go:457-460`）。第 2 轮进一步修正：`SettleBilling` 第三参是额度（`service/billing.go:105`）不是次数，`reservedQuota`/`actualQuota` 都由 请求级冻结价格快照按 count 整体换算 |
| P2 | `request_count` 与 Provider 调用次数粒度未定案 | 定案：`request_count` 按 HTTP 请求 +1（`model/user.go:1460-1474`）；`used_quota` 与日志金额按成功调用次数；日志按 HTTP 请求一行 |
| P2 | 跨配置校验放 `validateOptionValue` 看不到同批候选值（`model/option.go:271-286`） | §3.2：新增"候选合并快照"校验，在 `optionWriteMutex` 内写库前执行（单键/批量都走）；`LoadFromDB` 存量诊断；运行时 `HasToolPrice` 兜底 |
| P2 | handoff 仍写 `router/main.go:17/:25`（Codex 读到修复前版本） | 已改为 `:18/:26`（复核 handoff 的 SetSearchRouter 条，当前 §3.2 约 `:74`，为 `:18`/`:26`） |
| P3 | 通道 C"保持现状"与阶段 4 流式计数改动表述不一致 | 架构图/矩阵/§3.5 改为"协议透传保持不变；计费观测（Claude 与 AWS 流式搜索计数）在阶段 4 补齐" |

### 第 3 轮 Claude 子代理发现（已修入）

- 2 处行号事实错误：`router/main.go:17`→`:18`（`:26` 为 `SetWebRouter`）；relaykit 规格 hosted 工具行 `98cc2d079` 时 `:67`、工作树 `:68`（已按当前工作树更新并注明）。
- 5 处边界行号：`relay_info.go:752-812` 不含 `UserSetting`（补 `:834-837`）、`claude_handler.go:24-240`、`billing.go:37-48`、`tools.go:151-172`、`quota.go:634-678`。
- 分级口径：402 在 v2.1 降为 P2（与 CR 一致）；`auto` 组注明第一轮 P1、CR 按影响降 P2；SSRF/userinfo 的 P1 标记对齐。
- 验收缺口：阶段 3 补 9 条断言（unmatched_tool_policy 分流、非流式边车、客户端中断退款、结算时机与 `settle_error`、免费模型照收、密钥不回显、流式错误帧、次要断言、设置页），阶段 2 补多查询部分成功与跨配置校验两条。
- 初稿标记：任务 5/6 补"历史错误，不得采用"，横幅与 9 处标记对齐；reviews 索引把 dsh 316 从 P2 例举移到 P3。

### 第 3 轮结论

- 静态复核后 P0 0 条、P1 0 条、P2 0 条；P3 已修入。所有结论仍为静态核对，未运行 Go/Bun 测试、未启动 Gin、未做真实客户端抓包；阶段 2/3 的运行时验收仍是发布前硬门槛。

## 第 4 轮复核（2026-12-17，全量移植后）

- 对象：v2.3 全量移植后的方案、交接单与 dsh 调研 CR；两路独立只读复核（安全/移植一致性、计费/文档自洽），主代理逐条读源码与文档复核。
- 修正（已修入 v2.3 文档）：
  - P0 计费：`SettleBilling` 第三参是额度（`service/billing.go:105`）而不是查询次数；第二路评审原判 P0，复核确认。`SettleSearchQuota` 接收 `reservedQuota/actualQuota/requestedCount/okCount`，金额由冻结的价格快照整体舍入，不按次数结算。新增正金额 `ForcePreConsume=true`、免费分支不建资金会话，避免信任用户零预扣与订阅最小预扣混淆。
  - P1 安全（评审原判 P2，主代理按漏标记可绕过校验的影响升 P1）：fetch 的 `WithFetchSSRFValidation(allowPrivate)` 标记必须由扩展后的 `ssrfGuardedTransport` 识别（`service/http_client.go:116-126` 当前只识别全局 `WithSSRFValidation`），否则新标记请求会绕过校验/IP pin；改动面、交接单已同步。
  - P2 重定向：更正主代理修订时引入的说明错误。`stripChannelCredentialsOnCrossOriginRedirect` 只剥头，不读 SSRF 配置；读全局配置的是 `checkRedirectWithRemoteDNSMode`。`*req=*req.WithContext(...)` 修改当前跳对象且发送可见，后续跳则继承初始 context。Go 1.27.5 离线探针确认这些行为；同时证明仅剥一跳 Cookie/Referer 会在后续跳恢复，方案改为 sticky 剥离。
  - P2 配置：`enable_anthropic_sidecar=false` 或 `search_setting.enabled=false` 时钩子必须返回 `handled=false` 走原 relay 路径，此前只有配置字段、无门控要求与验收。
  - P2 计费部分提交：`BillingSession.Settle` 的资金与令牌腿分别提交。资金成功但令牌调整失败时 `IsSettled()==true`，charged 必须取 `SettledQuota()`；未结算时暂按实际预扣记并标 `quota_provisional`，任一错误均记录 `SettledTokenQuota()` 与持久化对账日志。撤回“结算错误即完整预扣仍在”的断言。
  - P2/P3 文档一致性：交接单 egress 补 `explicit_engine_allowlist`；调研 CR 的模型内置 Answer 改为不填，静态手册与 Root 动态清单分开；新增依赖说明与全量抓取范围对齐；`ResolveToolPriceForModel` 补入改动面与阶段验收。管理员豁免读 DB option，env 仅首次播种。验收重新连续编号为 1-38，阶段引用同步，交接单不再宣称摘要与方案一一映射。
- 最新采样：2026-12-17 13:48 CST，HEAD 与 origin/dev 均 `968d1fee3`；较 `a6c1a0dba` 只增加 `model/channel_satisfy_test.go`，未影响本方案源码锚点。
- 本轮验证（均退出码 0）：
  - `GOTOOLCHAIN=go1.27.5 GOMAXPROCS=2 go run -p 2 <独立临时目录>/nethttp_probe.go`：5 项断言通过，验证当前跳指针修改可见、下一跳继承初始 context、Cookie/Referer 单跳剥离不足与 sticky 剥离有效。探针用自定义 RoundTripper，不发网络请求，仅验证标准库行为，不替代网关 fetch 实现验收。
  - 内联 Python 文档检查：4 个文档的表格列数、围栏配对、无 Emoji 通过；方案验收 1-38 连续，注册表 28 个唯一后端、10 个唯一平台（按各表 id 单元格计数）。未新增仓库守卫脚本。
  - Decimal 算术探针：默认价 4 条预扣 20000、2 条成功应收 10000；低价例整体舍入 2 与逐条舍入合计 4 不同；显式免费为 0。这是设计数值核对，不是生产计费测试。
- 复核状态：两路报告与最终有界独立复评均已返回。最终复评未发现 P0-P2，仅 2 条 P3：multi 回退空链的真实触发条件、`Answer` 唯一产生场景。两条均已修入。按所审范围文档层 P0-P3 清零；未审范围见复评报告的“未覆盖边界”，不得据此宣称全文复核完成。未运行应用 Go/Bun 测试、未启动 Gin、未做真实客户端抓包；方案 §6 的运行时未验证项仍是实施验收门槛。

## 第 5 轮复核（2026-12-17，方案 v2.4 / Magpie 吸收）

- 对象：v2.4 的 M17 增量（`perplexity` 独立 Search API、`kimi` `base_url` 国际站、`tinyfish`、搜索请求拒绝重定向、结果 URL 卫生、`Retry-After` 冷却、`base_url` 校验规则），方案、交接单、调研 CR §8 与三处索引。
- 证据来源：`guotree/magpie-websearch` v0.7.3 的 README、`PROVIDERS.md`、`technical-reference.md`、`package.json` 文本；未读 `src/`、未调用上游，按方案 §6 第 26 条登记为未验证。
- 主代理自查修正：`base_url` 校验条件初写为“拒绝尾斜杠后仍含路径”，会连默认端点一起拒掉；**中间口径“非空按原值精确使用、不追加路径”已被下文“最终口径”取代，不得据其实现**。最终口径见 §3.2：`base_url` 是 API 基址，只追加该后端固定接口路径（`/responses`、`/interactions`、`/messages`、`/tools/search`），拒绝 userinfo、查询串与 fragment。M16 行的固定计数改为“已登记的全部后端”；跨文档的 `§6.x` 引用改为“§6 第 x 条”，避免被读成子节。
- 检查（均退出码 0）：`git diff --check`；7 个文档的表格列数、围栏配对、无 Emoji；方案验收 1-40 连续、后端清单 29 个唯一 id、平台 10 个；交接单已为 v2.4 且含 29 个后端。
- 独立复评（1 个只读子代理，审 v2.4 增量）：确认拒绝重定向方案可行（`GetHttpClient()` 返回 `*http.Client`，浅拷贝换 `CheckRedirect` 返回 `http.ErrUseLastResponse`，3xx 归入 `transient`）、URL 卫生到域名过滤再到截断的顺序一致、冷却表结构与 fake clock 约定一致、`base_url` 基址语义已区分、Perplexity 无 `/chat/completions` 残留、索引与交接单版本一致。发现 3 条 P2 与 4 条 P3，均核实成立并已修入：
  - P2 `tinyfish` 密钥档矛盾：§3.9.4 把它列入有 keyless 档，同句却按“付费 15 个”算进无 keyless 档 → 改为“付费 15 个中除 tinyfish 外的 14 个”。
  - P2 匿名降级冲突：§3.9.4 的“配了 key 失败不降级”与 §3.9.1 anysearch“带 key 401/403 匿名重试一次”互斥 → 限定唯一例外为 anysearch，交接单同步。
  - P2 计数残留：方案 1b 行“付费 14”、交接单“28 个后端适配器”“v2.3 扩展为 29 个”“付费 14 个与模型内置 4 个” → 全部改为 15/29/v2.4。
  - P3 横幅与 M17 ⑦ 仍写“自定义端点精确匹配（不追加路径）”，与已改的基址语义相反 → 改为“基址 + 只追加固定接口路径，不采用 Magpie 不追加做法”。
  - P3 验收 22 仍写“429 → 60s” → 改为按 §3.9.3 的 `Retry-After` > `X-RateLimit-Reset` > 缺省 60s。
  - P3 §6 第 17 条漏 TinyFish 且仍称全部按 dsh 移植 → 补 TinyFish 并注明三项改按 Magpie 文档（§6 第 26 条）。
  - P3 §4 修改栏 `service/http_client.go` 只登记 fetch 克隆 → 补搜索后端用的克隆函数（浅拷贝 client 换 `CheckRedirect`）。
- 收口复评（同一评审者，对 7 条修正）：原 7 条全部消除，P0/P1/P2 无残留；新发现 1 条 P3——本条上方的“中间口径”未被注明已取代，已在本段标注。复核者提出的“anysearch 例外是否落到交接单”已核实：交接单 §3.6“密钥”条含“唯一例外是 `anysearch`”。
- 复核状态：v2.4 增量在已审范围内 P0-P3 清零；未审范围同上一轮（§3.3/§3.4 通道端点、§5 阶段 3/4 旧条目全文），未运行构建或测试，Magpie 文档引用项按 §6 第 26 条仍为未验证。

## 第 6 轮复核（2026-12-17，v2.4 全文三路独立复核）

- 对象：v2.4 方案全文（1006 行）、交接单、两份调研 CR、索引与初稿横幅；HEAD 968d1fee3 与 origin/dev 同点，工作区只有文档改动。
- 方式：三路只读子代理独立复核（文档一致性与计数、源码锚点与可实现性、安全与协议边界），主代理逐条读原文/源码核实后才采信。
- 结果：0 条 P0/P1；2 条 P2、14 条 P3，逐条核实均成立，已修入：
  - P2 冷却与限流信息不可传递：`ProviderError{Provider, Class, Status, Message}` 没有承载 `Retry-After`/`X-RateLimit-Reset` 与“限流不重试”的字段，`Provider.Search` 只返回 `(Response, error)`，编排层拿不到响应头。修法：`ProviderError` 增加 `RetryAfter time.Duration`、`RateLimited bool`，由适配器解析响应头、编排层只算冷却时长（§3.1/§3.9.3/交接单）。
  - P2 `TIME_ENGINES` 漏 `perplexity`：它已支持 `search_recency_filter`，不带进时间优先列表会被排链尾并忽略时间过滤。已加入 `TIME_ENGINES` 与验收 23。
  - P2 SearXNG 失败原因/提示去向未限定：`local`/`public` 聚合失败原因（300 字）与 403/拒连提示可能把管理员内网 endpoint 带进客户端错误或 `Note`。已钉死“只写应用日志、先剥离 endpoint”，并写入验收 40。
  - P3 3xx 归 `transient` 会触发“同后端重试一次”，对固定端点必然再 3xx：改为 3xx 不重试、直接回退（§3.9.3/验收 40/交接单）。
  - P3 克隆 client 未处理 `Timeout`：共享 client 在 `RELAY_TIMEOUT>0` 时带整体 `Timeout`，浅拷贝会在其更短时静默截断 fetch/search 的 context 超时。已写明克隆后 `Timeout=0`，只由 context 控制（§3.6/§3.9.2/交接单）。
  - P3 缓存键表述不一：§3.6 与验收 29 缺 `time_range`、`max_results`、`disabled`、链顺序；已统一指向 §3.9.6 完整定义并扩充验收 29。
  - P3 “首选不支持时间过滤跳过、不以无过滤结果兜底”与“其余不支持者排链尾并忽略过滤参数”未分清：已写明前者跳过、后者回退时 `Note` 记 `time-filter ignored by <engine>`（§3.9.2/验收 23）。
  - P3 anysearch sticky 忽略 key 无失效机制与验收：以 provider + key 的 SHA-256 前 12 位为键（不存明文），换 key 或带 key 成功即清除，交接单同步。
  - P3 结果卫生只覆盖 URL：`Title`/`Snippet`/`SiteName` 同样清除 C0/C1 与双向控制符（§3.9.2/验收 40/交接单）。
  - P3 计数与版本表述：§0.3 标题 `M1-M16`→`M1-M17`、`M8-M16`→`M8-M17`；M5 行补 M17 冷却口径；`FREE_ENGINES` 括注补 `tinyfish`；方案内 `§6.10` 风格引用统一为 `§6 第 10 条`；初稿复核轮“两轮”→“三轮”；初稿横幅不再把“重定向 5 次”列为历史错误、`以 v2.1 §3.x 为准`改为 `v2.4`；AGENTS 与 reviews 索引的“第 2/3 轮 R17-R23”改为“第 2 轮 7 项与第 3 轮 R17-R23”，reviews 索引补第 5/6 轮与 v2.4/M17/29 个后端；评审 CR 第 4/5 轮顺序纠正为第 4 轮在前。
- 检查（均退出码 0）：`git diff --check`；7 个文档的表格列数、围栏配对、无 Emoji；验收 1-40 连续、后端清单 29 个唯一 id、平台 10 个。
- 收口复评（三路复核者，各自对第 6 轮修入做有界复评）：上一轮报告的问题全部消除，无 P0/P1/P2；共 3 条 P3，逐条读原文核实成立并已修入：
  - P3 交接单 3 处版本引用残留：`详细设计见 v2.3 §2/§3`、`见 v2.3 §3.4`、Cookie 表引用 `v2.3 §3.9.9` 均改为 v2.4（其余 `v2.3` 匹配为历史版本列举，保留）。
  - P3 §4 `service/http_client.go` 搜索克隆行仍写"只把 `CheckRedirect` 换成…"，缺 `Timeout` 置 0 → 已补"浅拷贝后 `Timeout` 置 0"，与 §3.6/§3.9.2 一致。
  - P3 验收 34 无 anysearch sticky 行为断言 → 补三条：带 key 401/403 同引擎匿名重试一次并记 note；env key 指纹变化或带 key 成功即清除 sticky；忽略表只存指纹前缀不存明文。
- 最终结构检查（均退出码 0）：`git diff --check`；8 个文档（含初稿）的表格列数、围栏配对、无 Emoji；方案验收 1-40 连续、后端清单 29 个唯一 id、§6 共 26 条连续；交接单无 `§6.x` 风格引用残留。初稿 `ai-tools-search-support-plan.md` 表格两处代码段内未转义 `|`（第 149/152 行，既有问题）已转义后纳入检查。
- 复核状态：第 6 轮 16 条修入经三路收口复评确认，3 条 P3 已修入，P0-P3 清零；未运行构建或测试（纯文档改动）；外部契约按 §6 仍为未验证。

