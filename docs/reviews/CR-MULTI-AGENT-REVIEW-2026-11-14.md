# CR-MULTI-AGENT-REVIEW-2026-11-14

多代理全维度审查（源码 + 隔离开发环境）与修复记录。

## 1. 基线与执行方式

- 审查基线：`f333aa597`（隔离环境当时运行的镜像），复核与修复在 `dev` 上进行；期间其他会话提交了 `d04941820`（仅 docs）。
- 执行方式：
  - 2 个本地只读子代理：中继协议与流式、两个前端。
  - 7 个 Orca Codex worker：中继协议、计费、数据库迁移、安全、前端、运维与部署、综合。
  - 主代理对每条结论独立读码或跑探针复核后再决定修复；代理给出的人名、行号只作为线索。
- 只读约束：子代理与 worker 不修改仓库、不接触正式容器；修复均由主代理在本轮完成。

## 2. 已确认并修复（8 个提交）

### 2.1 中继协议（`644a4f105`）

| 问题 | 结论 |
| --- | --- |
| 非流请求只按 `Content-Type` 判定 | 上游把 SSE 流标成 `application/json` 时整条流进入 JSON 解析并失败。改为先看正文前缀（`{`/`[` 为 JSON，`data:`/`event:`/`:` 为 SSE），前缀无法判定时回退到头部声明。`relay/helper/common_test.go` 新增 3 个用例，其中 2 个在修复前失败。 |
| Opus 4.7 的 `reasoning_effort` 覆盖 adaptive | `thinking.type="enabled"` 会被 4.7 以 400 拒绝；`-thinking` 模型名分支已按 adaptive 处理，但 `reasoning_effort` 与 `reasoning.max_tokens` 会把它覆盖回 enabled。改为 4.7 一律 adaptive + `output_config.effort`（预算按 1536/3072 折算档位），非 4.7 保持 budget_tokens。新增 4 个测试，修复前 2 个 `expected adaptive, actual enabled` 失败。 |
| `cache_control` 扩展丢失 | `dto.MediaContent.CacheControl` 在 OpenAI→Claude 重建 text/system 块时未复制（反向 `service/convert.go` 是保留的）。已透传，新增 2 个测试。 |
| Gemini `n>1` 工具身份 | 启动帧只复制 choice 0 的身份，却清空了所有 choice 的 id/type/name。新增 `ClearToolCallsAt(choiceIdx)` 并只清理 0。 |

### 2.2 计费（`df4b7e0b2`）

- `QuotaRound` 对 NaN/±Inf 与超出 int64 的浮点饱和到边界；修复前 `int(math.Round(f))` 在 amd64 上溢出为 MinInt64。
- `BillingSession.Refund` 消费 `pendingFundingRollback`：订阅补充预扣已落账、令牌预扣失败且资金回滚也失败时，这笔 delta 不在预扣记录里，原实现永远不会退。新增用例在修复前 `amount_used=100, want 70` 失败。

### 2.3 认证（`23666ecf4`）

- 邮箱验证码在 `Register` 落库成功后、`EmailBind` 绑定成功后删除；失败路径不消费。修复前同一串码可在 10 分钟内重放（用「重复绑定自己的邮箱」构造判别性用例，修复前第二次仍 `success`）。
- `EmailBind` 的占用复查与落库放进 `Register` 使用的同一把 `register:email:` 锁，消除并发绑定同一地址时两边都通过复查的窗口。

### 2.4 安全（`4a9ae1877`）

- 跨源重定向只保留安全头白名单。`net/http` 只按域剥离 `Authorization`/`Cookie`/`Proxy-Authorization`，`x-goog-api-key` 与请求头模板里的自定义凭据会被带到重定向目标；上游开放重定向即可换走渠道密钥。同源（含 http→https 与默认端口归一）保留。

### 2.5 数据模型与迁移（`644b7fa15`）

- 用户缓存缺 `SessionEpoch` 字段按未命中回源。异步回填的两条命令之间读到缺失世代会解码成 0，密码变更后旧会话仍通过吊销判定。用例直接断言 `cacheGetUserBase`（`GetUserCache` 会异步回填，测试收尾还原全局配置会与协程竞争，`-race` 下已复现一次）。
- `price_amount` 由 float 改 decimal 失败不再只记 Warning：返回错误阻断启动，避免继续以浮点列承载金额。
- logs 老库缺列时先补列，再统一走 `CONCURRENTLY` 建索引；原实现把缺列索引留给 AutoMigrate，补列后用整表持写锁的普通 `CREATE INDEX`。SQLite 与真实 PostgreSQL 15 用例均验证：补列后索引由统一路径建出，事务内调用仍报 `CONCURRENTLY`（证明不是普通建法）。
- `users.username` 与 `subscription_orders.trade_no` 去掉与 `unique` 重复的普通 index 声明。开发 PostgreSQL 上实测两条索引并存（`users_username_key` + `idx_users_username`）；模型侧去掉冗余声明只影响新库，存量库的重复索引需人工评估删除。

### 2.6 部署与前端（`f5beaae02`、`8bb40733c`）

- 隔离环境三服务加 CPU/内存上限（此前 `docker inspect` 为 `memory=0 nano_cpus=0`），Redis 与 PostgreSQL 钉 digest，构建脚本转发 `GOPROXY` build arg。
- 两个前端的用户搜索改由 axios `params` 编码；手拼查询串会让含 `&`、`#`、`+` 的关键词被截断或改写。

### 2.7 后续修复（同日，按用户确认的顺序）

- **Responses-via-Chat 前导帧缓冲**（`relay/channel/openai/responses_via_chat.go`）：`response.created` /
  `response.in_progress` 不再立即写出，只有首个内容项下发前（`commitChannelCompatPrelude`）或走到终态时才 flush；
  内容项之前中断则整体丢弃，下一次尝试不会重复生命周期帧。错误状态映射把「前导帧仍缓冲」视为尚未下发，
  角色帧后收到上游错误现在返回真实的 429 而不是 200。新增 3 个用例：缓冲不下发、正常顺序、两次尝试只有一组帧；
  另有原 `KeepsCommittedRateLimitTerminal` 用例按新语义改名并断言 429 + 空响应体。
- **Redis 全局限流原子化**（`middleware/rate-limit.go`）：原实现 `LLen` 后 `LPush` 且有写错误被忽略。改为
  Lua 脚本一次 EVAL 完成「读长度 + 判定 + 写入 + LTRIM + EXPIRE」，`EVAL` 失败明确 500；成员改为 Unix 毫秒并给
  键加 `:v2` 后缀，避免与历史格式化时间串混用。用例用慢 `LPUSH` 钩子放大读写窗口：修复前 16 个并发请求全部
  放行（期望 3），修复后严格 3 个；另有窗口滑出、TTL/长度封顶与 Retry-After 区间用例。
- **Codex 复审后的修正**（Orca worker `task_2fe7e1976490`）：可重试标记改为在 flush 前清除，避免写到一半
  失败后重试重复前导帧；新增 `helper.ResponseChunkDataChecked` 把 flush 错误传回调用方（gin 的 Render 无返回值，
  flush 是唯一可观察信号）；限流脚本返回剩余秒数用于 Retry-After，并把键 TTL 下限设为 `duration+1`。

### 2.8 迟到的计费与结算审查（Codex worker `task_9231088d38ff`）

该 worker 基于 `f333aa597` 读码，报告到达时本轮多数修复已入库；逐条复核如下。

- **Waffo Pancake 外部单号映射（已修）**：创建 checkout 会话后未保存网关生成的 `orderId`，回调却拿
  `Data.OrderID` 当本地 `trade_no` 查单，查不到时回 200，网关不再重试，已付款的充值永久不入账。
  修复：`TopUp` 增加 `ExternalOrderID`（含索引，AutoMigrate 迁移），创建会话成功后写入映射；解析顺序为
  「`orderId` 恰等于本地 `trade_no`」→「provider + 外部单号」，映射失败回 500 让网关重试并留下日志。
  边界：`router/api-router.go` 里 Waffo Pancake 的 amount/pay/webhook 路由目前被注释（半下线状态），
  缺陷是潜在的；若网关创建会话不返回 `orderId`，映射仍无来源，现改为显式 warning + 回调 500，而非静默成功。
  存量库仍保留旧的 `idx_top_ups_trade_no` 普通索引（AutoMigrate 不删既有索引），新库只建 unique 索引；
  隔离环境实测已补 `external_order_id` 列与 `idx_top_ups_external_order_id`。
- **表达式结果转 int 溢出（已闭合）**：worker 基线早于 `df4b7e0b2`；当前所有「表达式结果 → quota」的
  转换点都走 `QuotaRound`（`relay/helper/price.go`、`pkg/billingexpr/settle.go`、修复脚本），
  `RunExpr` 本身只返回有限非负 float。worker 的「目标架构可能得到负 MinInt」不再成立。

未修（已记录，均需故障注入或真实并发才能验收）：

1. 任务轮询先 CAS 落库终态、后结算：进程在两步之间退出时任务已是终态、被未完成查询排除，成功交付只剩预扣；
   钱包差额调整是非幂等 UPDATE，提交成功但响应丢失时会回退重试，可能重复扣/退。需要可恢复的结算账本与幂等键。
2. 用户额度缓存 miss 回源时异步回填：充值提交并删缓存发生在回填之前时，`HSETNX` 会用旧快照重建额度，
   最长 TTL（60s）内余额读错。需要给回填加世代栅栏。
3. `MaxPurchasePerUser` 的计数与插入没有按 user+plan 串行化；同一用户同套餐两笔并发支付可都通过上限检查。
4. `upgrade_group` 到期降级按「最近一条订阅」推算：先高后低到期时，较低订阅过期时 `currentGroup` 已不等于其
   `upgrade_group`，会跳过降级，用户保留已过期的高组。
5. `quota_data` 的 upsert 是 SQL 加法；数据库提交成功但客户端收到错误时，失败条目留在缓存下次重试，
   同一增量会重复累计。需要每批聚合的持久幂等标识。

## 2.9 第二轮前沿审查（2026-11-14，6 个只读代理）

用户追问「还有其他问题吗」后按维度重审，主代理逐条读码复核。

已坐实、尚未修复（按影响排序）：

1. **桌面端 bun.lock 与 package.json 不同步**：`755d6b14d` 把 `@tauri-apps/cli` 升到 2.12.4，
   `desktop/tauri-app/src-tauri` 之外的 `bun.lock` 仍锁 2.10.1（最后改动 `904a5a976`）。
   `tauri-build.yml:98`、`tauri-release.yml:113` 都执行 `bun install --frozen-lockfile`，三个矩阵项都会在此失败，
   正式桌面发布会卡在准备阶段；本地因 node_modules 停留在旧版本没有暴露。
2. **Stripe 促销码可让实收少于入账**：`StripePromotionCodesEnabled` 可热更新（`setting/payment_stripe.go:8`），
   但 `Recharge` 按订单 `Money` 入账（`model/topup.go:192`），回调里的 `amount_total` 只写日志不比对
   （`controller/topup_stripe.go:298`）。开启促销码后 100% 折扣可零支付入账。需 Stripe 测试环境验证。
3. **Waffo 币种配置与金额口径不一致**：`getWaffoPayMoney` 产出 USD（函数注释自述），
   `getWaffoCurrency` 原样返回配置币种，`OrderAmount` 用同一数值按该币种提交（`controller/topup_waffo.go:190,245-250`），
   零小数币种还会被 `formatWaffoAmount` 取整。配置非 USD 时实收与入账不对应。需 Waffo 沙箱确认网关语义。
4. **default 前端 401 后不跳转登录**：`lib/api.ts` 的 401 分支只 `auth.reset()`，
   不导航也不复位路由模块变量 `sessionVerified`（`routes/_authenticated/route.tsx:7,48` 只置 true 永不复位）。
   停在页面上的轮询接口持续 401 时，用户留在空壳布局里并每轮弹一次过期提示，只有下一次导航才会被踢出。
   长期会话（如打开数天）在服务端会话过期后同样如此。
5. **删除账号不清 uid 与 OAuth intent**：`delete-account-dialog.tsx:52-70` 只 `reset()` + `removeItem('user')`，
   没有像 `sign-out-dialog.tsx` 那样清 `uid` 与 `clearOAuthIntent()`；残留 uid 与新会话 ID 不一致时，
   `middleware/auth.go:235` 会对每个请求返回 401。id 复用窗口需视数据库序列，未实测。
6. **`scripts/go-test-all.sh` 非 rg 分支路径过滤过宽**：`filter_non_source` 的
   `grep -vE '(^|/)(testdata|_[^/]*)/'` 会排除任意以 `_` 开头的目录（实测 `service/_internal/y.go` 被丢弃）。
   当前仓库没有这类目录，且 CI 走 git 分支，所以未暴露；一旦把模块拷出 git 仓库运行就会静默少测。

中继与认证两维新增（同样已读码坐实，未修）：

7. **Bedrock 流式读取绕开取消与超时**：`relay/channel/aws/converse.go:990` 与
   `relay/channel/aws/relay-aws.go:404` 都是 `for event := range stream.Events()`，ctx 只用于建连，
   读取阶段不感知客户端断开，也不走 `StreamScannerHandler` 的 `StreamingTimeout`。下游断开后 goroutine 与上游连接
   要等上游自行结束才释放。Bedrock 渠道需要真实 AWS 才能验证恢复。
8. **Bedrock Converse 未知 StopReason 让已下发的流变 502**：`converseStopReasonToOpenAI` 的 `default`
   直接报错（`converse.go:1286-1313`），而 AWS 会持续新增枚举值；内容已完整下发后客户端仍收到 502。
   Gemini 的同位置对 `OTHER` 是映射而非拒绝，两边口径不一致。修复需要产品决定兜底映射。
9. **受保护 `/api` 路由接受压缩请求体但不解压计数**：`/api` 组挂了 `RequestBodyIngressLimit`（压缩后字节），
   没有挂 `DecompressRequestMiddleware`（`router/relay-router.go:15` 只作用于中继路由），
   而 `gzip.Gzip` 只处理响应方向。非 JSON、带 `Content-Encoding: gzip` 的请求体在 `GetRequestBody` 里按压缩流读入，
   上限 `MAX_REQUEST_BODY_MB`（默认 128MB）按压缩后计。影响取决于部署是否把该上限调小（隔离环境未设，按默认）。
10. **Claude 流式 `message_delta` 的 input/cache usage 用 `> 0` 守卫**：`relay/channel/claude/relay-claude.go:1311-1332`，
   上游在 `message_delta` 回传显式 0 时不会覆盖 `message_start` 的值，`Done` 仍被置真，
   `HandleStreamFinalResponse` 因此不触发补算。原生 Anthropic 的 `message_delta.usage` 只含 `output_tokens`，
   input/cache 的显式 0 形态主要出现在兼容上游与自建代理；`CompletionTokens` 为 0 时由
   `HandleStreamFinalResponse` 的 `missingOutputUsage` 在有内容时补算，影响有限。多轮 `[DONE]` 形态的
   Gemini→Claude usage 丢失需要真实 Gemini 渠道才可验证，未列入。
   **决定不改**：`> 0` 守卫是 `TestFormatClaudeResponseInfo_MessageDelta_OnlyOutputTokens` 钉住的
   「Bedrock 省略字段」语义（message_delta 只带 output_tokens 时必须保留 message_start 的 input），
   改成取最新值会让原生 Bedrock 的 input 变 0；显式 0 的应答（拒绝生成）最坏是把已报的输入
   按缺失补算一次，代价远小于前者。
11. **`TokenAuthReadOnly` 不做 IP 白名单校验**：`middleware/auth.go:347-407` 只校验 key 存在与用户状态，
   没有 `getIpLimits` 检查（对照 `TokenAuth` 的 `auth.go:484-498`）。`/api/usage/token/` 与 `/api/log/token`
   在设置了 IP 白名单的 key 上，仍可从任意 IP 读取用量与日志。

复核后不成立或降级：

- 用户表 `queryKey` 与筛选条件不一致：`status/role/group` 本身就是纯前端列筛选，不参与请求；
  仅带 `?filter=` 书签进入时会多一次未 trim 的请求，属可接受行为。
- 充值入账幂等、`BillingSession` 双向操作、钱包预扣准入：复核后均无新缺口。
- `pricingrepair.CalculateQuota` 未饱和：只对管理员配置的倍率生效，量级不可达，不构成风险。
- 修复脚本（`bin/repair_channel_quota_logs.go`、`pkg/pricingrepair`）与在线计费的口径差异（OpenRouter Claude 的
  cache_creation、阶梯表达式只引用 `cc`、GroupRatio 缺省），只在管理员执行历史修正时生效，本轮未修。

12. **日志统计接口无时间窗时全表聚合**：`/api/log/stat` 的 `sumLogTokenStats`（`model/log.go:1010-1025`）
    在不传 `start_timestamp`/`end_timestamp` 时，`applyLogFilters`（`model/log.go:634-639`）不加 `created_at` 条件，
    `SUM` 聚合对整张 `logs` 扫描；缓存 token 的第二遍还每批重新执行带 `LIKE` 的过滤。
    属性能问题而非正确性问题，大日志表上会与写路径争抢 IO；需要产品决定是否要求必传时间窗或默认最近 N 天。

迁移与模型维度复核后未发现新的启动失败或三库不兼容问题：`group`/`key` 列均经 `KeyColumn()`/`commonGroupCol` 引用；
`channel_info` 在 SQLite 上建成 json 列但走 `driver.Valuer`，实测无读写失败；`price_amount` 有专用迁移覆盖。

### 2.10 第二轮问题的修复（2026-11-15）

用户确认「优化好」后，修复不需要产品决策的部分；Stripe 促销码与 Waffo 币种仍待口径确定。

- **桌面端锁文件**：`desktop/tauri-app/bun.lock` 重新生成到 `@tauri-apps/cli` 2.12.4。判别证据：用 temp 副本
  `bun install --frozen-lockfile`，修复前报 `@tauri-apps/cli changed from 2.10.1 to 2.12.4`，修复后
  `Checked 2 installs ... (no changes)`。
- **default 前端 401 离开受保护页面**：`lib/api.ts` 新增 `setSessionExpiredHandler`，401 分支在重置 store 后
  无条件调用（含 `skipErrorHandler` 的静默请求）；`main.tsx` 注册处理器，导航到 `/sign-in` 并复位
  `routes/_authenticated/route.tsx` 的模块级 `sessionVerified`，QueryCache 的 401 分支同样复位。
  新增 `tests/api-session-expired-redirect.test.ts`：修复前 `setSessionExpiredHandler is not a function`，
  修复后两个用例通过（含静默请求）。
- **删除账号清理**：`delete-account-dialog.tsx` 与登出一样调用 `removeUserId()` 与 `clearOAuthIntent()`。
- **`TokenAuthReadOnly` 校验 IP 白名单**：抽出 `abortIfTokenIPRestricted`，只读与完整鉴权共用判定；
  `middleware/token_auth_ip_allowlist_test.go` 三个用例（白名单外 403、名单内放行、无白名单放行）。
- **`/api` 压缩请求体**：`RequestBodyIngressLimit` 现在与 `DecompressRequestMiddleware` 一样按 Content-Encoding
  解压后再套上限（gzip/br/zstd），构造失败时读取报错而非返回空体。判别用例
  `TestRequestBodyIngressLimitCountsDecompressedBytes`：4MB 内容压缩后小于 1MB 上限，修复前返回 204，修复后 413。
- **Bedrock 流式读取的取消与空闲超时**：新增 `awsStreamWatchdog`，客户端断开时关闭上游流、事件空闲超过
  `StreamingTimeout` 时关闭并报 `awsStreamIdleTimeoutError`；两条自管读取循环（converse 与
  InvokeModelWithResponseStream）都接入，所有提前返回路径都停止看门狗。`-race -count=3` 通过。
- **Bedrock 未知 StopReason**：映射为 `stop` / `end_turn` 并留 warning，畸形输出仍报错；
  判别用例在修复前返回 `is not supported`，修复后通过。
- **Claude usage 守卫**：不改，理由见 2.9 第 10 条。

验证补充（2026-11-15）：隔离开发环境用 `362c2689b` 重建，`--build-info` 与 HEAD 一致，重建后 `healthy`、
restart 0、`/api/status` 200，迁移日志 `main in 1.257s`、`main-log-cleanup in 2ms`，无报错；
`go test -count=1 ./relay/... ./middleware ./router ./controller ./service ./model` 退出码 0；
`web/default` 的 `bun run build` 通过（Safari 兼容性检查通过）。未提交线上验收的项：
Stripe 促销码入账口径、Waffo 币种语义（待产品确定）、日志统计缺省时间窗、2FA 失败锁定、
管理员建号身份锁、模型限流令牌桶 TTL、`go-test-all.sh` 过滤正则。

### 2.11 第三轮优化（2026-11-15）

用户要求「能优化的都优化好」后，修复剩余不需要产品决策的项：

- **测试脚本过滤**（`17a7c4604`）：`go-test-all.sh` 非 rg 分支不再排除 `_` 开头的 Go 目录，
  rg 分支同步去掉 `!**/_*/**`；新增 `scripts/go-test-all-filter.test.sh`，修复前
  `service/_internal`、`pkg/billingexpr/_gen` 被丢。
- **令牌桶 TTL**（`ac2904c47`）：`common/limiter/lua/rate_limit.lua` 恢复 `EXPIRE`，
  TTL 为「空桶填满时间 + 60 秒」。用例修复前 `miniredis.TTL` 为 0。
- **日志统计缺省时间窗**（`a2fa1946a`）：`/api/log/stat` 与 `/api/log/self/stat` 缺省补最近 30 天，
  显式参数原样使用，结束早于开始回 400。两套前端看板原本都显式传窗，不受影响；
  归属测试改为显式 0（日志 `created_at` 由 GORM 自动填充当前时间，测试不再依赖历史时间戳）。
- **管理员建号身份锁**（`1e47464d4`）：`POST /api/user` 与注册共用 username/email 锁与存在性检查；
  并发用例修复前建出 2 个同邮箱账号。
- **2FA 失败锁定**（`8059bab79`）：按 pending 用户 5 次 / 15 分钟计数，成功清零。
  进程内实现：多实例部署时各实例独立计数，抬高的是换 IP 后的尝试成本，不是全局硬上限。

仍待产品口径（未改）：Stripe 促销码按订单金额还是实收入账；Waffo 币种与金额口径。

验证（2026-11-15）：`go test -race -count=1 ./controller ./common/limiter ./model` 全部通过（70.7s / 1.1s / 73.2s）；
`./scripts/go-test-all.sh -count=1`（使用修复后的过滤逻辑）退出码 0，含嵌套模块；
`scripts/go-test-all-filter.test.sh` 通过；隔离开发环境用 `830e57d6e` 重建，`--build-info` 与 HEAD 一致，
healthy、restart 0、`/api/status` 200、迁移 `main in 765ms` 无报错。

### 2.12 支付口径决定（2026-11-15）

用户授权由我决定两项待决口径，按「用户得到的额度不超过其实际支付」的原则落地：

- **Stripe 按实收入账**：订单记录 `Money` 改为与网关同口径的报价（`getStripePayMoney`：
  `StripeUnitPrice`、分组倍率、展示折扣、TOKENS 换算），此前漏掉单元价与折扣。
  Webhook 把 `amount_total`（最小货币单位）换算成美元后入账：实收低于订单按实收，
  高于订单按订单并留警告日志；金额缺失或币种不是 USD 时回退按订单金额入账并留日志。
  - 边界：Stripe 促销码现在的效果是「付得少，到账也少」；如果希望促销码直接增发额度，
    需要把折扣额度写进订单并在入账时区分「网关折扣」与「实收」，这属于产品策略。
  - 金额换算逻辑：`stripePaidAmountUSD` 只接受 USD，其他币种回退订单金额，不做隐式汇率。
- **Waffo 币种固定 USD**：`getWaffoCurrency` 恒返回 USD，订单金额是美元也能被正确理解。
  前端两套界面的币种输入框原本就是 disabled，配置值不再影响下单币种。

判别用例：`TestRechargeWithPaidAmountCreditsActualPayment`（修复前按订单金额入账）、
`…CapsOverPaymentAtOrderTotal`、`…CreditsNothingForZeroPayment`、`TestStripePaidAmountUSD`、
`TestWaffoOrderCurrencyIsAlwaysUSD`（修复前配置 CNY 时返回 CNY）、`TestFormatWaffoAmountForUSD`。

验证（2026-11-15）：`go test -race -count=1 ./controller ./model` 全部通过（85.0s / 91.4s）；
`./scripts/go-test-all.sh -count=1` 退出码 0；隔离开发环境用 `37bcd1d51` 重建，`--build-info` 与 HEAD 一致，
healthy、restart 0、`/api/status` 200、迁移 `main in 1.282s` 无报错。Stripe 与 Waffo 未接真实网关，
实收换算的端到端行为仍需要沙箱验证。

## 3. 复核后推翻或无需修改

| 结论 | 复核 |
| --- | --- |
| SSRF 未拦截 NAT64 Local-Use `64:ff9b:1::/48` | 当前代码已包含该前缀与回归用例（`c33283479`）。推翻。 |
| 只读守卫漏掉 `GET /api/status/test` | 该处理器只做 `PingDB` 与内存统计，不写库、不外呼；守卫拦的是「GET 但有副作用」。不属于缺口。 |
| classic `useChannelsData` 请求失败后 loading 不复位、搜索无请求序号 | 当前代码已有 `finally` 与 `requestCounter`，代理基于旧基线。推翻。 |
| classic 套餐总额度两位小数往返丢精度 | 已由 `0c9d72c4b` 修复（未修改时提交原始额度）。 |
| 阶梯计费负数 prompt 选择便宜阶梯 | `BuildTieredTokenParams` 已统一夹到非负（`722785a1d`）。 |
| Epay/Stripe 回调在入账事务前确认成功 | 已在 `0d2333a31` 修复：入账失败回 `fail`/非 200，由支付平台重试。 |
| 补充预扣回滚失败钱包少退 | `pendingFundingRollback` 已覆盖（`NeedsRefund`）；本轮补上的只是订阅侧的退款消费。 |
| `POLLING_INTERVAL` 解析失败静默为 0 | 已由 `c33283479` 修复（解析失败保留日志与默认值）。 |
| `grep` 命中 `ShouldTreatAsEventStream` 的「正文 JSON + SSE 头」方向 | 该方向原本就正确；真正缺的是反方向，已修。 |

## 4. 未修项与边界（本轮只记录）

1. Claude thinking 签名跨协议往返：OpenAI 形状没有签名字段，Claude→OpenAI 丢弃 `signature_delta`（有意），但历史里的 `reasoning_content` 再转 Claude 会生成无签名 thinking 块。真实 Anthropic 是否 400 需要真实上游验证；`service/convert.go` 对原生 Claude 输入是 fail-closed，OpenAI 输入方向未做同样处理。
2. Gemini 未知 `finishReason`（如 `MALFORMED_FUNCTION_CALL`）被当作转换错误，最终以 `BadResponseBody` 500 收尾，真实原因被替换为 `gemini callback stopped`；需要产品层面决定映射成什么 `finish_reason`。
3. `common.DataExportEnabled` 等包级开关在后台读取、更新时写入，`-race` 下属于数据竞争；同类开关遍布代码，统一改原子类型超出本轮范围。
4. 迁移锁等待超时（默认 120s）后 `acquired=false` 仍按成功跳过迁移，可能让第二实例在对方 DDL 未完成时开始服务；这是有注释的可用性取舍。锁身份按 DSN 主机名派生，`localhost` 与 `127.0.0.1` 指向同一库会得到不同锁键——部署需保持 DSN 一致。
5. `TRUSTED_PROXIES=auto` 在容器内信任整个网段；生产保持为空（既有决策）。
6. 未认证的邮箱验证码端点对已占用/未占用邮箱响应不同，可枚举注册邮箱（有限流与 Turnstile 前置）。
7. default 前端套餐 `total_amount` 按原生额度编辑，classic 按展示金额编辑；两个后台对同一字段的单位约定不一致，属于产品口径问题，已记录未改。
8. default 的 i18n 门禁只扫 `t('literal')`，动态拼接的 `t(变量)` 与 `xxxKey` 常量仍有未登记键（中文界面会显示英文）。
9. `middleware/model-rate-limit.go` 的成功计数仍是「先检查、请求成功后再写入」的分离实现（且带失败重试语义），
   并发下可少量超限；原子化需要改成检查时预留、失败回滚，属于语义变更，本轮未做。
10. 限流键的 `:v2` 后缀在部署后会新建空列表，当前窗口一次性重置（最多放行一个窗口的量），属于已知的发布期行为。

## 5. 验证记录（2026-11-14）

| 命令 | 结果 |
| --- | --- |
| `./scripts/go-test-all.sh -count=1` | 退出码 0，全部包通过（两次运行） |
| `go test -race -count=1 -timeout 20m ./model ./service ./relay ./relay/common ./relay/helper ./relay/channel/claude ./relay/channel/gemini` | 全部通过；`./model` 第一次运行暴露本测试的协程竞争，修正用例后重跑 `93.120s` 通过；`./relay` `88.590s` 通过 |
| 真实 PostgreSQL 15（隔离实例）：`TestEnsureLogIndexes*OnPostgres`、`TestLookupIndexStateDetectsInvalidIndex` | 5 个用例全部通过（关键字 DSN；URL 形式会被 pgx 误解析 `+search_path`，与本轮改动无关） |
| `go vet`（controller/model/service/relay/helper/relay 两渠道/dto/pkg） | 无输出 |
| `web/default`：`bun run lint` / `bun run test` / `bun run build` | 0 errors、22 warnings（既有）；313 pass；构建通过 |
| `web/classic`：`bun run eslint` / `bun run test:node` | 0 errors、5 warnings（既有）；167 pass |
| `node scripts/readonly-proxy-contract.test.mjs` | 6/6 通过 |
| 后续两项（2.7）：`go test ./relay/channel/openai ./controller ./middleware` | 全部通过 |
| 后续两项（2.7）：`go test -race -count=1 -timeout 20m ./relay ./relay/common ./relay/helper ./relay/channel/openai ./middleware` | 全部通过（53.2s / 1.2s / 24.5s / 4.5s / 22.0s） |
| 后续两项（2.7）：`./scripts/go-test-all.sh -count=1` | 退出码 0 |
| 2.8 Waffo Pancake 映射：`go test ./service -run 'TestResolveWaffoPancake' -count=1` | 通过（映射/回退/未知订单三个用例） |
| 2.8 变更后：`go test ./model ./service ./controller -count=1` | 全部通过 |
| 2.10：`go test -race -count=1 ./relay/channel/aws ./relay/helper ./middleware` | 全部通过（3.7s / 24.5s / 23.6s） |
| 2.10：`go test -count=1 ./relay/... ./middleware ./router ./controller ./service ./model` | 退出码 0 |
| 2.10：`desktop/tauri-app` 副本 `bun install --frozen-lockfile` | 修复前 lockfile changed；修复后 no changes |
| 2.10：`web/default`：`bun test tests/` / `bunx tsc -b` / eslint（改动文件） | 223 测试通过；类型检查退出码 0；lint 无输出 |

隔离开发环境已用本轮源码重建（镜像构建输出 `commit=8bb40733c`），`--build-info` 与 GitHub HEAD 一致；重建后 `/api/status` 200，健康检查 `healthy`，迁移日志 `main in 1.369s`、`main-log-cleanup in 2ms`，未出现错误。Redis 与 PostgreSQL 随后按新 compose 重建以应用资源上限，重建后三者 `docker stats` 上限分别为 2 GiB / 512 MiB / 2 GiB，均为 healthy，`/api/status` 仍为 200。

## 6. 覆盖边界

- 未连接真实支付渠道、真实上游供应商与生产数据库；Claude 签名、Gemini `finishReason` 等结论停留在读码层面。
- 限流的并发正确性用注入延迟的 miniredis 验证，未在真实 Redis 集群/代理上做压测。
- 前端结论没有在浏览器中复现；classic 未跑 `build`。
- 隔离环境的验证只覆盖 PostgreSQL + Redis 组合，MySQL 用例按 `NEW_API_TEST_MYSQL_DSN` 门控，本轮未运行。
- 限流脚本要求 Redis 允许 `EVAL`（托管 Redis 的 ACL、代理模式需放行 EVALSHA/EVAL）；不允许时 `EVAL` 报错，
  限流按既有读错误语义返回 500。已部署实例未做真实 Redis 故障切换验证。

## 7. 第四轮：全维度审查与修复（2026-11-15）

### 7.1 执行方式

用户要求「本项目还有其他问题吗」并要求 Codex 也参与全维度全场景审查。本轮的输入来自两路：

- 本地只读审查代理（前端/后端各维度），结论逐条在本地复核后才动手。
- Orca orchestration 起来的 Codex worker（`run_329afc6df5bb`，五个 dispatch：中继协议、
  计费与结算、认证安全、数据一致性、运维/桌面端/前端），报告经 `orca orchestration check`
  收齐后在本地逐条复核。

基线：`dev` 分支 HEAD `dfee50248`（含此前 dirty 改动）。

### 7.2 已确认并修复（18 个修复提交）

| 提交 | 结论 |
| --- | --- |
| `da0d12245` | 压缩请求体按解压体积计限并重置 `ContentLength`；gzip `Close` 错误不再丢弃（尾部校验和）。 |
| `5a593cdb2` | AWS Converse/InvokeModelWithResponseStream 看门狗取消归为 `client_gone`，不再记成上游 502。 |
| `4a438ba09` | 内存限流器夹紧 `maxRequestNum`/`duration` 非法值并惰性初始化 `store`。 |
| `89ccfdd7b` | 三库 DSN 门控的 33 个跳过用例计入 `scripts/go-test-all.sh`，门禁打印 `skipped N`。 |
| `24fd775da` | TOKENS 模式按精确额度入账（新增 `TopUp.RequestedQuota`）；Stripe 订单金额改用网关口径 `getStripeGatewayPrice`，并让上限随 TOKENS 换算。`Amount` 列保持货币语义（账单页按美元再换算展示），精确额度以 `requested_quota` 下发。 |
| `d30ee902d` | 桌面 handoff 轮询只认消费成功的那次领取，一次浏览器确认不能换出多个会话。 |
| `1ab32b17d` | 拒绝负额度兑换码（前端 `min(0)` 不保护 API）。 |
| `7d18b6202` | 看板小时桶改用结构化键，消除 `a-b` / `a`+`b-` 的拼接碰撞。 |
| `fb987b599` | 全量渠道测试查库失败也释放运行标记；调度器记录错误。 |
| `acbe47022` | Codex 凭证刷新写回比对原值，不覆盖期间保存的新凭证。 |
| `3dc1d70fc` | 后台拒绝负签到额度与倒置区间。 |
| `5d8a1241d` | 邀请赠额失败不再记成赠送成功。 |
| `1b1f84867` | Stripe 回调重放按幂等成功处理，终止 500 无限重试。 |
| `c1002637a` | `thinking_to_content` 按 choice 分别开闭 think 块，消除多 choice 推理串写。 |
| `c8b555827` | default 前端 setup 状态请求失败不再写入已检查缓存（否则未初始化实例永久停在登录页）。 |
| `4e8228b2d` | 升级文档的健康等待与 curl 探针加上限时，失败直接走回滚分支。 |
| `4f061b44f` | Waffo/易支付回调验签前不再把原文写进日志（改为字节数 + 内容哈希摘要与参数名）。 |
| `48238a963` | 订单 `Amount` 恢复货币语义，精确额度通过 `requested_quota` 下发，default 与 classic 账单页优先展示它。 |
| `fda9f8bd4` | 关闭流程最终刷盘仍有残留增量时显式报错（含条数），不再静默退出。 |

每个修复都带回归用例，并做过反向验证（把修复改回原形态，用例必须失败）：

| 用例 | 反向验证结果 |
| --- | --- |
| `TestTopUpQuotaForDisplayAmountTokensModeKeepsFullAmount`、`TestRechargeEpayCreditsRequestedQuotaInTokensMode` | 修复前 750000 tokens 订单入账 500000 |
| `TestDesktopHandoffPollClaimsSessionOnlyOnceUnderConcurrentPolls` | 修复前两个并发 poll 都签发会话（`got 2`） |
| `TestDesktopHandoffPollStopsWhenAnotherPollConsumedTheRequest` | 修复前抢输的 poll 仍返回会话 |
| `TestAddRedemptionRejectsNegativeQuota`、`TestUpdateRedemptionRejectsNegativeQuota` | 修复前 `-1000` 兑换码创建成功、更新成功 |
| `TestLogQuotaDataCacheKeepsHyphenatedDimensionsApart` | 修复前两笔用量并进同一个桶 |
| `TestTestAllChannelsReleasesRunningFlagWhenChannelQueryFails` | 修复前运行标记残留（首次尝试因 root 用户未播种而「为错误理由通过」，已补播种） |
| `TestWriteBackCodexCredentialSkipsWhenKeyChanged` | 修复前管理员新凭证被旧刷新结果覆盖 |
| `TestValidateOptionValueRejectsNegativeCheckinQuota`、`...InvertedCheckinRange` | 修复前负额度与倒置区间均放行 |
| `TestCreditInviteeQuotaSkipsLogWhenCreditFails` | 修复前失败仍写「使用邀请码赠送」日志 |
| `TestRechargeWithPaidAmountIsIdempotentOnReplay` | 修复前重放返回错误（网关 500 重试） |
| `TestSendStreamDataKeepsPerChoiceReasoningSeparate` | 修复前每条 choice 拿到两份推理 |
| `TestFlushBatchUpdatesReportsPendingDeltasWhenWriteFails` | 修复前刷盘失败返回 0，调用方无从得知 |
| `TestWaffoAndEpayWebhookLogsDoNotPersistRawPayload` | 修复前 Waffo/易支付在验签前落整份载荷 |

### 7.3 复核后记录未改（需要产品决策或超出单点修复）

1. 优雅关闭不等待异步退款与看板聚合生产者（`service/billing_session.go`、`model/utils.go` 批量刷盘）。最后一批刷盘失败只把增量放回内存即退出，账目丢失窗口真实存在；本轮只让这条路径显式报错（`fda9f8bd4`），持久化恢复与关闭顺序重构仍未做。
2. 订阅补充预扣退款不带 request ID（`service/billing_session.go`），跨周期重置后可能少计费；资金结算后 token quota 调整失败仅记日志仍置 settled。
3. 桌面端退出最多等 10 秒即强杀，而 Go 侧排空默认 120 秒；sidecar 在父进程被 SIGKILL 后可能遗留，下次启动只做端口预检。
4. Tauri 发布流程无代码签名与 updater；`docker-compose.yml` 默认 `3000:3000` 绑定全部宿主地址（生产部署需反代/防火墙）。
5. `docs/operations/upgrade-4527d7666-to-0440239e5.md` 的健康等待无超时、`curl` 无连接超时。
6. 认证侧四项会话世代绑定缺口（桌面 OAuth 绑定跨改密、Passkey 并发写回、零计数 assertion 可重放、2FA pending 不绑定挑战时间）；注销不做服务端吊销（改密已通过 `SessionEpoch` 吊销，注销只清客户端 Cookie）。
7. ~~支付 webhook 在验签前把原文落日志~~ 已修（`4f061b44f`，Waffo 与易支付；Creem/Stripe/Pancake 原本已脱敏截断）。
8. default 前端把 `getSelf` 的完整 setting（含 webhook/gotify/Bark 凭据）写入 `localStorage`。
9. `RELAY_TIMEOUT=0`（默认）时非流式响应体读取只有字节上限、没有时间上限：上游返回响应头后不结束正文会一直等。是否加默认上限属于产品取舍（长完成请求会被误杀）。
10. Stripe 报价、订单金额与 `StripePriceId × 数量` 的关系：分组倍率与 TOKENS 换算无法表达为整数 quantity，报价与实际收费仍可能不一致；实收以 webhook 的 `amount_total` 为准，差额进日志。已记录的取舍，未改。
11. compact 状态过期清理只按已选 ID 删除（PG 需 `READ COMMITTED` 交错）、上游模型同步与能力表重建分两个事务、订阅/兑换等其余 Codex 报告项中属于「需真实三库/真实网关验证」的条目。

### 7.4 验证记录（2026-11-15）

| 命令 | 结果 |
| --- | --- |
| `go test ./controller ./model ./common ./middleware ./relay/channel/aws -count=1` | 全部通过 |
| `go test ./relay/... ./service -count=1` | 全部通过 |
| `go test -race -count=1 ./controller -run TestDesktopHandoffPoll` | 通过（并发用例） |
| `./scripts/go-test-all.sh -count=1` | 退出码 0，全部包与嵌套模块通过；结尾打印 `skipped 38 test cases: NEW_API_TEST_MYSQL_DSN / NEW_API_TEST_POSTGRES_DSN 未设置` |
| 反向验证（逐项改回原形态） | 全部按预期失败，见 7.2 表 |

### 7.4.1 隔离开发环境部署（2026-11-15 22:17）

| 检查 | 结果 |
| --- | --- |
| `git rev-parse HEAD` | `6e287bf414662b5fd3d7406dc7a21ee3146dbf6d` |
| 镜像构建 | `scripts/build-docker-local.sh new-api-local:dev`，输出 `commit=6e287bf414662b5fd3d7406dc7a21ee3146dbf6d-dirty`（`-dirty` 来自其他会话的未跟踪 `setting/sensitive_test.go`，不含改动内容） |
| `docker exec ... /new-api --build-info` | `commit=6e287bf414662b5fd3d7406dc7a21ee3146dbf6d-dirty`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 4.129s`、`main-log-cleanup in 3ms`；NewAPI 自动补列 `ALTER TABLE "top_ups" ADD "requested_quota" bigint NOT NULL DEFAULT 0` 成功（前一次重建的输出），随后重建无报错 |
| 日志中的 panic/fatal | 0 条 |

补记本节的提交只改文档，不改变镜像内容；因此部署镜像对应的代码提交是 `6e287bf41`，
其后若出现 docs 提交，`--build-info` 与 HEAD 的差异仅为文档。

### 7.5 覆盖边界

- 未连接真实 MySQL/PostgreSQL/Redis：三库语义仍按 `NEW_API_TEST_MYSQL_DSN` / `NEW_API_TEST_POSTGRES_DSN` 门控，本轮新增的跳过计数只是让「未覆盖」可见，不构成覆盖。
- 未连接真实 Stripe/Waffo/Epay 网关：`RequestedQuota` 的端到端行为需要沙箱复核；`RequestedQuota` 列由 `AutoMigrate` 添加（`not null default 0`），历史订单走 `Amount × QuotaPerUnit` 的还原路径，语义与本轮之前一致。
- Codex 报告中标注「源码推断」的攻击与故障场景未做真实环境复现，本轮只修了能在本地用用例坐实的那部分。

## 8. 第五轮：继续审查与修复（2026-11-16）

用户再次要求「本项目还有其他问题吗」。基线 `dev` HEAD `214ea0d37` 之前即为第四轮收尾提交，
本轮在空工作区（除其他会话的未跟踪 `setting/sensitive_test.go`）上继续，逐条在本地复核后修复。

### 8.1 已确认并修复

| 提交 | 结论 |
| --- | --- |
| `cd511e0be` | 订阅补充预扣退款走 `PostConsumeUserSubscriptionDeltaForRequest`（带 requestId），跨周期重置后不再冲掉新周期用量；此前按「当前周期」退款，`LastResetTime > record.CreatedAt` 时直接丢弃，差额永远不还。`preConsumeRecordCreatedAt` 同时接受 `refunded` 状态，避免退款记录提前退场把守卫短路。 |
| `2e6c687df` | compact 状态过期清理的 DELETE 带 `expires_at > 0 AND expires_at <= ?` 复核条件，删前被并发刷新的记录不会被误删；连续 3 轮「选中了却没有可删行」视为冲突结束本轮，而不是滑向下一个 ID。 |
| `01ca064af` | Creem 回调重放（订单已 success）返回幂等成功，与 Stripe 一致，不再让网关 500 重试。 |
| `20b9e30c8` | Passkey 登录回写只更新 `credential_id + user_id` 命中的凭证（`UpdatePasskeyCredentialUsage`），不再「删除该用户全部凭证再写回」——验证期间被删除的凭证不会被复活，多设备凭证也不会被单条登录记录覆盖。 |
| `11d2df69e` | 同一 WebAuthn 挑战只能成功完成一次：`FinishPasskeyLogin` 在解析后、校验前检查服务端记录的挑战是否已消费，成功后写入 `passkey_consumed:` 标记。旧会话 Cookie 携带同一 assertion 重放时直接拒绝。 |
| `733f0f56e` | default 前端持久化用户对象前剔除通知凭据（`webhook_secret`、`gotify_token`、`bark_url`、`webhook_url`、`gotify_url`），`localStorage.user` 不再带明文通知密钥。 |
| `f0d4f3abb` | 桌面端 OAuth 绑定记录发起时的 `SessionEpoch`，回调与浏览器确认都校验当前世代：改密后 10 分钟 TTL 内遗留的绑定请求一律作废（未开 2FA 时否则等于持久接管）。 |
| `6cb1eae04` | 2FA 挑战记录发出时的 `SessionEpoch`，改密后旧 pending 会话完成登录时被拒绝（「会话已过期，请重新登录」）。 |
| `336f0a8d7` | 解绑 Passkey 时递增会话世代，其他设备上的会话立即失效（与改密同一吊销路径）。 |
| `214ea0d37` | 上游模型同步把 `channels.models/settings` 写入与能力表重建放进同一事务：能力表重建失败时 models 回滚，避免下一轮巡检用已更新的 models 算出空差集、新模型永远拿不到能力。 |
| `0d48b3b29` | 列表请求失败被渲染成「没有数据」空态：users / api-keys / channels / usage-logs 四个列表的 `queryFn` 在 `success=false` 时返回空数组，用户看到「没有用户/没有渠道，尝试调整筛选」。改为抛错，表格新增 `TableError` 失败态（`ErrorState` 图标 + 文案 + 重试；401 时改为「重新登录」），`MobileCardList` 新增 `errorState` 分支。`errorStatus` 为 AxiosError 读状态码（不能用 `instanceof Error` 区分，AxiosError 是 Error 子类）。 |

反向验证（把修复改回原形态，用例必须失败）：

| 用例 | 反向验证结果 |
| --- | --- |
| `TestBillingSessionExtraReservedRefundSkipsAcrossReset` | 修复前跨周期退款丢失（`amount_used` 少计） |
| `TestPruneExpiredSyntheticCompactStateRecordsRechecksExpiryInDelete` | 修复前 DELETE 不带 `expires_at` 复核 |
| `TestRechargeCreemIsIdempotentOnReplay` | 修复前重放返回错误 |
| `TestUpdatePasskeyCredentialUsageDoesNotResurrectRemovedCredential` | 修复前删除的凭证被写回 |
| `TestPasskeyLoginFinishRejectsReplayedChallenge` | 修复前同一 challenge 第二次仍成功 |
| `web/default/tests/auth-store-persistence.test.ts` | 修复前 `localStorage.user` 含 `webhook_secret` |
| `TestEnsureDesktopBindSessionStillCurrent` | 修复前改密后绑定仍可完成 |
| `TestTwoFAPendingSessionRejectsStaleEpochAfterPasswordChange` | 修复前旧 pending 仍能登录 |
| `TestPasskeyDeleteRevokesSessions` | 修复前解绑后世代不变 |
| `TestUpdateChannelUpstreamModelSettingsRollsBackModelsWhenAbilitiesFail` | 修复前 models 不回滚 |
| `web/default/tests/error-status.test.ts` | 新增 `errorStatus` 的 401/500/网络失败/非 axios 错误分支 |

### 8.2 验证记录（2026-11-16）

| 命令 | 结果 |
| --- | --- |
| `./scripts/go-test-all.sh -count=1` | 退出码 0，全部包与嵌套模块通过；结尾 `skipped 38 test cases: NEW_API_TEST_MYSQL_DSN / NEW_API_TEST_POSTGRES_DSN 未设置，真实数据库语义本轮未覆盖` |
| `go test ./controller -race -count=1 -run 'Passkey'` | `ok ... 2.604s`（含 `TestPasskeyLoginFinishRejectsReplayedChallenge`、`TestPasskeyDeleteRevokesSessions`） |
| `go test ./controller -race -count=1 -run 'TwoFA\|Desktop'` | `ok ... 19.212s`（含 `TestTwoFAPendingSessionRejectsStaleEpochAfterPasswordChange`、`TestEnsureDesktopBindSessionStillCurrent`、并发轮询用例） |
| `go test ./model -count=1 -run 'TestPruneExpiredSyntheticCompactStateRecordsRechecksExpiryInDelete\|TestRechargeCreemIsIdempotentOnReplay\|TestUpdatePasskeyCredentialUsageDoesNotResurrectRemovedCredential'` | `ok github.com/QuantumNous/new-api/model` |
| `go test ./service -count=1 -run 'TestBillingSessionExtraReservedRefundSkipsAcrossReset'` | `ok github.com/QuantumNous/new-api/service` |
| `go test ./controller -count=1 -run 'TestUpdateChannelUpstreamModelSettingsRollsBackModelsWhenAbilitiesFail'` | `ok ... 0.103s` |
| `cd web/default && bunx eslint <改动文件>` | 0 error（3 条为既有 `react-hooks/set-state-in-effect` 警告） |
| `cd web/default && bunx prettier --check <改动文件>` | 首次检查发现 5 个文件格式漂移，`prettier --write` 后通过；格式修正并入 `0d48b3b29` |
| `cd web/default && bunx tsc -b` | 退出码 0（格式化前、格式化后各跑一次） |
| `cd web/default && bun test tests/` | 229 pass / 0 fail（29 个文件，含新增 `error-status.test.ts`） |
| `node web/scripts/i18nDefaultCoverageGate.mjs` | 通过（3798 个字面量键 × 6 个语言文件） |
| `node web/scripts/i18nTranslationCompletenessGate.mjs` | 通过（新增 4 条文案在 fr/ja/ru/vi 暂留英文，已登记允许清单） |
| `cd web/default && bun run lint` | 1 个 error，位于 `src/features/wallet/components/gift-code-card.tsx:105`（本任务未触碰的既有 `react-hooks/set-state-in-effect` 报错），已记录未修 |

### 8.3 复核后记录未改

1. `RELAY_TIMEOUT=0` 时非流式响应体无时间上限（§7.3 第 9 条，产品取舍）。
2. Stripe 报价与实收差额（§7.3 第 10 条，产品取舍）。
3. 优雅关闭不等待异步退款与看板聚合生产者（§7.3 第 1 条，需重构关闭顺序）。
4. models / deployments / subscriptions / redemptions 四个列表的 `queryFn` 不检查 `success`，`success=false` 时会把 `{items: []}` 当空数据（同上语义）。本轮逐个核实了 `queryFn` 返回空数组的四个列表（users / api-keys / channels / usage-logs）并已修复；其余四个是同一模式的后续任务，未在本轮扩散，也未逐个确认其实际返回形态。
5. classic 前端不在本轮范围。
6. `src/features/wallet/components/dialogs/billing-history-dialog.tsx:238` 的「支付金额」无条件用 `text-red-600` 显示，正数金额也一直在报错色里；这是既有样式，未在 `0d48b3b29` 一并改。
7. `cd web/default && bun run lint` 在 HEAD 上已有 1 个 error（`gift-code-card.tsx:105`，`react-hooks/set-state-in-effect`）与 22 个 warning，均非本轮引入；lint 因此整体为红，按门禁口径需要单独清理。

### 8.4 隔离开发环境部署（2026-11-16 18:48）

| 检查 | 结果 |
| --- | --- |
| 构建时 HEAD | `232db315e669e6efd9a16ea0cd73dbc2a607bf9d`（后仅追加本小节文档提交） |
| 镜像构建 | `scripts/build-docker-local.sh new-api-local:dev`，输出 `commit=232db315e...-dirty`（`-dirty` 来自其他会话的未跟踪 `setting/sensitive_test.go`） |
| `docker exec ... /new-api --build-info` | `commit=232db315e669e6efd9a16ea0cd73dbc2a607bf9d-dirty`，与构建时 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 15.316s`、`main-log-cleanup in 99ms` |
| 日志中的 panic/fatal | 0 条 |

本小节的构建包含本轮全部修复。用户可见变化是前端四个列表的失败态；该分支只在接口返回
`success=false` 时出现，本次部署探针（`/api/status`、迁移、健康）不触发它，因此本小节只证明
服务在新代码上正常启动，不证明失败态的真实渲染，后者只由 `error-status.test.ts` 与类型检查覆盖。

## 9. 第六轮：多维审查与修复（2026-11-16）

用户再次要求「本项目还有其他问题吗」。本轮同时起了 4 个只读审查代理（计费/额度、认证与会话、
中继协议、default 前端），结论逐条回到代码复核后才动手；复核阶段推翻了 3 条代理结论（见 9.3）。

### 9.1 已确认并修复

| 提交 | 结论 |
| --- | --- |
| `dc804e7da` | Midjourney 提交此前只看 HTTP 200 就扣固定价格：上游以 200 返回 code=24（敏感词）/23（队列已满）时照样扣钱包与令牌，而该路径不经过 `BillingSession`，没有任何退款入口。改为只对被受理的提交（code 1，含 code 21 归一化成的 1）计费，并把计费与消费日志移到返回值确定之后同步执行；code 21 -> 1 的归一化抽成 `applyMidjourneyExistingTaskResult`，缺 imageUrl/status 的 21 不再被当成成功。 |
| `ad1bd7827` | 新建 API 密钥的额度输入框按显示单位取值，但默认值写死为 `10`：CNY（汇率 7）下创建的是 ¥10，tokens 模式下是 10 个 token。改为始终代表 10 美元，按 `quotaPerUnit` 与当前汇率换算成显示单位。 |
| `60bdd8b29` | 「删除无效兑换码」此前挂在批量工具栏里（只有选中行时才出现），但它调用的是不带任何过滤条件的全局删除。已移到页面级按钮，语义与行为一致。 |
| `60bdd8b29` | 后端 `DeleteUser` 一律是硬删除（物理删除 + 释放邮箱/OAuth 绑定），但正常行的确认框只写「此操作无法撤销」，释放身份的说明只对软删行显示。现在两种行都明确说明。 |
| `60bdd8b29` | 批量创建在首个失败时 `break`，其余密钥被静默放弃，同时又弹出成功提示。改为逐个尝试并分别汇报成功数与失败数。 |
| `60bdd8b29` | 忘记密码页的 `Email` / `Send reset email` / `Resend (Ns)`、渠道标签批量改权重的确认文案、标签行 `Used:`、Playground 消息动作按钮与 toast 都绕过了 `t()`，中文界面显示英文。已接入 `t()` 并补齐 6 个语言文件的键与静态键登记。 |

### 9.2 验证记录（2026-11-16）

| 命令 | 结果 |
| --- | --- |
| `./scripts/go-test-all.sh -count=1` | 退出码 0；结尾 `skipped 38 test cases: NEW_API_TEST_MYSQL_DSN / NEW_API_TEST_POSTGRES_DSN 未设置` |
| `go test ./relay ./relay/helper -count=1` | `ok` 两个包 |
| `go build ./...` | 通过 |
| `go test ./relay -run Midjourney -count=1` | 通过（含新增 `TestMidjourneySubmitChargeConditionRequiresAcceptedCode`、`TestApplyMidjourneyExistingTaskResultOnlyBillsCompleteCode21`） |
| 反向验证（MJ） | 把判定改回 `consumeQuota`（忽略 code）后用例失败；把计费条件改回 `StatusCode == 200` 时实现即回到原缺陷形态 |
| `cd web/default && bun test tests/` | 231 pass / 0 fail（30 个文件，含新增 `api-key-form-defaults.test.ts`） |
| 反向验证（密钥默认额度） | 去掉按 `quotaPerUnit` 换算后两条用例失败 |
| `bunx tsc -b` | 退出码 0 |
| `bunx eslint <改动文件>` | 0 error |
| `bunx prettier --check <改动文件>` | 通过 |
| `node web/scripts/i18nDefaultCoverageGate.mjs` | 通过 |
| `node web/scripts/i18nTranslationCompletenessGate.mjs` | 通过（新增文案在 fr/ja/ru/vi 暂留英文，已登记允许清单，与仓库现状一致） |

### 9.2.1 隔离开发环境部署（2026-11-16 22:32）

| 检查 | 结果 |
| --- | --- |
| 构建时 HEAD | `a003745cf1df48ecd1f6e1c09cae08b2effb762e`（docs 提交；其后代码提交为 `60bdd8b29`） |
| 镜像构建 | `scripts/build-docker-local.sh new-api-local:dev`，输出 `commit=a003745cf1df...-dirty`（`-dirty` 来自其他会话的未跟踪 `setting/sensitive_test.go`） |
| `docker exec ... /new-api --build-info` | `commit=a003745cf1df48ecd1f6e1c09cae08b2effb762e-dirty`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 1.489s`、`main-log-cleanup in 2ms` |
| 日志中的 panic/fatal | 0 条 |

### 9.3 复核后推翻或记录未改

1. 计费代理称「bootstrap 恢复后 `FinalPreConsumedQuota` 被清零会导致重复扣费」——推翻：每次 attempt 之前 `relay.go` 都会在 `Billing == nil` 时重新 `PreConsumeBilling`，清零只是把预扣并入新会话，`Settle` 按新会话的 `preConsumedQuota` 计算差额，没有二次扣费。
2. 计费代理的订阅结算失败回滚与任务退款并发假设无法在本地构造确定性失败（需要事务中途断连或多进程竞争），未修，记录在案。
3. 认证代理的「管理员可以重新绑定被解绑的第三方登录」——复核：绑定回调要求当前登录会话属于同一用户并有会话世代校验（`resolveEnabledBindUser`），管理员解绑不会让第三方回调落到他人账户。未修。
4. 中继代理的 Gemini 空 part / `fileData` 校验、SSE 帧非法 UTF-8 丢失、OpenAI->Claude `disable_parallel_tool_use`、Claude cache-creation 字段名、请求头覆盖 `Host`：均为代码推断，未在真实上游或本地用例中复现，本轮未改。
5. `RELAY_TIMEOUT=0` 非流式无时间上限、Stripe 报价与实收差额、优雅关闭不等待异步生产者、models/deployments/subscriptions/redemptions 四个列表的失败态（§8.3 第 4 条）、classic 前端：延续此前记录。
6. `bun run lint` 全量仍有既有的 `gift-code-card.tsx` 报错（§8.3 第 7 条）。

## 10. 第七轮：异步任务、缓存并发、选渠与前端表单（2026-11-17）

用户再次要求「本项目还有其他问题吗」。本轮同时起了 4 个只读审查代理（异步/后台任务、数据库与缓存并发、
渠道选择与分发、default 前端表单与弹窗），结论逐条回到代码复核后才动手；复核阶段推翻了若干条代理结论
（见 10.3）。

### 10.1 已确认并修复

| 提交 | 结论 |
| --- | --- |
| `1fec004d3` | Midjourney 轮询固定取「id 最小的 N 条未完成」。一批长期无法结束的行（渠道持续出错等）会永久占满窗口，id 更大的新任务一直轮不到、停在排队状态。改为 id 游标翻页（`GetUnfinishTasksAfterIDWithError`），取满才推进游标，取不满说明到队尾、下一轮从头开始；新增 `TestGetUnfinishMidjourneyTasksAfterIDWalksPastStuckWindow`。 |
| `ea971809f` | 旧查询 `GetAllUnFinishTasksWithError` 保留但标注 Deprecated，避免新长轮询再踩固定窗口。 |
| `f777728ab` | 按标签批量编辑的分组选择器初始值为空，而后端按标签编辑整列覆盖 `group`：操作员只勾新增分组时，其余现有分组被从该标签下所有渠道静默删除。新增 `GET /api/channel/tag/groups` 返回标签下所有渠道的共同分组（交集），弹窗打开时回填；附带控制器测试。 |
| `e834a72fd` | 密钥额度输入框写死 `step=0.01`，而初始值是精确换算结果（如 1.23456）。HTML 数字输入在值不满足 step 时 `e.target.value` 为空串，`parseFloat('') \|\| 0` 把额度改成 0，保存即清零；改为货币模式 `step=any`。同一提交还修了「无限额度密钥手动填额度被忽略」：是否提交 `remain_quota` 额外要求非无限额度，改为只看额度字段是否 dirty。 |
| `a4369d022` | 额度调整弹窗收到的 `currentQuota` 已换算成显示单位，输入金额又换算成额度单位，预览里两者相加重复换算（CNY 汇率 7 下差 7 倍）。改为传原始额度单位；扣减超过当前余额时禁用确认并提示。 |
| `af28796f4` | 套餐 `total_amount` 以额度单位存储，管理列表与购买弹窗打印原始数字（500000），钱包套餐卡却用 `formatQuota` 显示为 $1。列表、购买弹窗、用户订阅记录统一 `formatQuota`；套餐表单进/出按显示单位换算；新增 `plan-total-amount-units.test.ts` 覆盖 USD/CNY 双向换算。 |
| `7a9b00c27` | 日志留存、通知限流计数清理、订阅额度重置、npm CLI 版本刷新四个常驻协程没有 recover：轮次内 panic 会终止整个协程，该维护任务从此不再执行。按轮次兜底并记录错误，单轮异常不影响下一轮。 |
| `e4d02477f` | `useTableUrlState.ensurePageInRange` 每次渲染都是新函数，调用方 `useEffect(..., [pageCount, ensurePageInRange])` 因此在每次渲染执行一次分页校正，与分页/筛选写入抢占 URL 状态。改为 `useCallback`（`navigate` 为路由级稳定引用，最新 `search` 经 `useLayoutEffect` 写入 ref 后读取），引用在未翻页时保持不变。边界：bun test 的 `react-dom/server` 每次渲染都会重建 hook 状态，无法在现有测试框架内稳定观察 `useCallback` 的跨渲染复用，本轮未加自动化用例，改动依据是对所有调用点 `useEffect` 依赖写法的代码复核。 |

### 10.2 验证记录（2026-11-17）

| 命令 | 结果 |
| --- | --- |
| `go test ./model -run TestGetUnfinishMidjourneyTasksAfterIDWalksPastStuckWindow` | 通过；反向验证（忽略 afterID）后失败于「游标必须越过卡住窗口」断言 |
| `go test ./controller -run TestGetTagGroupsReturnsSharedGroupsAcrossTag` | 通过；反向验证（改为并集）后失败，返回中出现 `svip`/`default` |
| `bun test tests/plan-total-amount-units.test.ts` | 2 pass；反向验证（去掉表单换算）后 2 条均失败 |
| `./scripts/go-test-all.sh -count=1` | 退出码 0，88 个包与嵌套模块无 FAIL；结尾 `skipped 38 test cases: NEW_API_TEST_MYSQL_DSN / NEW_API_TEST_POSTGRES_DSN 未设置` |
| `cd web/default && bun test tests/` | 233 pass / 0 fail（31 个文件，含新增 `plan-total-amount-units.test.ts`） |
| `bunx tsc -b` | 退出码 0 |
| `bunx eslint <改动文件>` | 0 error（`user-subscriptions-dialog.tsx` 有既有 `react-hooks/set-state-in-effect` 警告，非本次改动） |
| `node web/scripts/i18nDefaultCoverageGate.mjs` | 通过：3798 个字面量键 × 6 个语言文件 |
| `node web/scripts/i18nTranslationCompletenessGate.mjs` | 通过（新增文案已补 fr/ja/ru/vi 译文） |

### 10.3 复核后推翻或记录未改

1. 缓存代理称「批量更新失败重排负数增量令 `RedisHIncrBy` 重建 key 并重置 TTL」——推翻：`RedisHIncrBy` 只在 `token:` 缓存上使用，重建出的是残缺哈希 `Id=0, Status=0`，`cacheGetTokenByKey` 已把这种哈希判为缺失并回源数据库（`token_cache_integrity_test.go` 覆盖），不会造成令牌永久失效。负增量与 `DecreaseTokenQuota`/`IncreaseTokenQuota` 的符号约定一致（SQL 相对更新与缓存同向）。
2. 缓存代理称「预扣与结算重复扣减缓存约 2 倍」——推翻：`PreConsume` 扣预扣值、`Settle` 只扣 `实际 - 预扣` 的差额，两次调用方向与大小都正确。
3. 渠道代理的 P2「凭证复查进入冷却时半开探针未释放」「钉住渠道落入非严格并发重选」：仅代码推断，未复现，本轮未改。
4. 异步代理的「realtime 任务结算丢失」「`private_data` 行无法解码」：`relay/relay_task.go` 已有 CAS 赢家守卫与 `RevertTaskTerminalTransition` 回退，`loadMidjourneyWithPrivateDataIsolation` 会把解码错误作为错误返回而不是当作空队列；未找到可复现路径，未改。
5. 渠道代理的 `acCache`（`AcSearch` 对任意字典无界缓存）在 `AutomaticDisableKeywords` 为空也不会返回 nil，因此每个上游报错字符串都会新建并永久缓存一棵 AC 自动机。实测 2,000 词字典单次构建约 29 ms、20,000 词约 449 ms，内存随报错文本条数线性增长。修复需要改动 `AcSearch` 的调用契约（空字典返回 nil 会改变服务端默认行为），属于设计决策，本轮只记录。
6. `common/payload_audit.go` 会把请求/响应内容（16KB 预览）写入日志 `other` 字段，涉及用户隐私，需要产品先确认留存策略，本轮只记录。
7. 清理/刷新类常驻协程（日志留存、通知限流计数清理、订阅额度重置、npm CLI 版本刷新）没有 recover：轮次内任意 panic 会终止整个协程，之后该维护任务再也不执行（例如过期通知计数永久滞留导致限流）。已为这四处按轮次兜底并记录日志；任务轮询等其他 `gopool.Go` 调用点本轮未逐一核查。

### 10.4 隔离开发环境部署（2026-11-17 01:34）

| 检查 | 结果 |
| --- | --- |
| 构建时 HEAD | `e4d02477f`（工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go`） |
| 镜像构建 | `scripts/build-docker-local.sh new-api-local:dev`，`commit=e4d02477f9ce...-dirty` |
| `docker exec ... /new-api --build-info` | `commit=e4d02477f9ce4faa9f306536610cdf8e002427f6-dirty`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 3.279s`、`main-log-cleanup in 12ms` |
| 日志中的 panic/fatal | 0 条 |

## 11. 第八轮：中继转换、日志聚合、认证会话（2026-11-17）

用户再次要求「本项目还有其他问题吗」。本轮起了 3 个只读审查代理（中继请求转换、日志与额度聚合、认证与会话），
每条结论都回到代码复核，并在修复后用反向验证确认测试确实能捕获缺陷。

### 11.1 已确认并修复

| 提交 | 结论 |
| --- | --- |
| `98642b200` | Chat→Responses 桥接同时收到 `max_tokens=100` 与 `max_completion_tokens=10` 时取两者最大值，发给上游的输出上限变成 100；网关自身 `GetMaxTokens()` 与原生 OpenAI 适配都以 `max_completion_tokens` 为准，输出长度与计费被放大 10 倍。改为直接使用 `GetMaxTokens()`。 |
| `e7eb11e0f` | 同一桥接静默丢弃 `stop`、`frequency_penalty`、`presence_penalty`、`seed`（Responses API 不支持），客户端以为停止条件生效而输出完全不同。改为显式拒绝，只放行未携带内容的 `stop`，与仓库里其他渠道「不支持的采样参数显式拒绝」的约定一致。 |
| `5c74f665c` | Responses 流式转换在 `status=incomplete` 且已发出 function_call 时先返回 `tool_calls`，截断原因丢失，客户端把被截断结果当作正常工具轮次。改为 incomplete 优先，与非流式转换 `responses_to_chat.go` 一致。 |
| `32e49ccbf` | `web_search_options` 存在时网关自行注入 web_search 工具，上游返回的 `server_tool_use` / `web_search_tool_result` 块让 OpenAI Chat 转换器直接报错，客户端连同已生成正文一起收到 502。流式与非流式都跳过这些网关自有块及其 delta。 |
| `4b52b2042` | Claude 相邻消息合并用 `strings.Trim(..., "\"")` 修剪结果，正文首尾的引号（引用语、代码片段）被吞掉，发给上游的指令与客户端原文不一致。改为纯拼接。 |
| `99d8216e9` | `GetUserCache` 的异步回填在管理员禁用用户之后执行时，整对象 HSET 把 `Status` 改回启用，鉴权在缓存 TTL 内继续放行该用户的会话与令牌。读库回填改走 `backfillUserCacheSnapshot`：`Status` 不参与整对象回写，改用 Lua「只增不减」比较写（启用=1 < 禁用=2）；管理端权威写入仍整值覆盖，重新启用立即可见。 |
| `1030f4fca` | 管理员重置 Passkey 既不写审计日志也不吊销会话：目标用户只剩 Passkey 一种登录方式时，旧会话 Cookie 与 AccessToken 仍然有效。现在记录操作人；目标用户无密码、无第三方绑定时递增会话世代立即吊销，仍保留密码的用户不受影响。同提交把 `FillUserById` 改为不读取 `password` 列（携旧哈希的快照被整对象回写会覆盖新密码）。 |

### 11.2 验证记录（2026-11-17）

| 命令 | 结果 |
| --- | --- |
| `go test ./service/openaicompat` | 通过（新增 max tokens 与不支持参数两组用例）；反向验证恢复取最大值、去掉拒绝后各自失败 |
| `go test ./relay/channel/openai` | 通过（新增 finish_reason 用例，修复前实测 `tool_calls`） |
| `go test ./relay/channel/claude` | 通过（新增 web_search 块容忍与引号保留用例）；反向验证恢复报错 / 恢复 Trim 后失败 |
| `go test ./model -run 'TestUserCache'` | 通过（新增「禁用后旧快照不得复活」「重新启用立即生效」两条）；两种反向改动（不排除 Status / 不写 Status）分别失败 |
| `go test ./controller -run 'TestAdminResetPasskey'` | 通过（新增「无其他登录方式时吊销并留审计」「有密码时不动会话」）；反向禁用吊销后失败 |
| `go test ./model ./controller ./service ./middleware -count=1` | 四个包全部 ok |
| `./scripts/go-test-all.sh -count=1` | 退出码 0，无 FAIL；`skipped 38`（MySQL/PG 未设置） |

### 11.3 复核后记录未改（需要产品决策或跨端改动）

1. **AccessToken 不参与会话吊销**：`/api/user/token` 签发的系统访问令牌长期有效，改密、解绑 Passkey、递增会话世代都不会使它失效；`passkey.go` 的解绑提示「其他设备上的登录已失效」对持有该令牌的调用方并不成立。改成会失效属于产品语义变更（很多脚本依赖长期令牌）。
2. **`GET /api/user/token` 是带副作用的 GET**：每次调用都会轮换令牌；会话 Cookie 为 `SameSite=Strict`，跨站请求不会带上会话，但同站子域投递的请求仍可触发轮换。改成 POST + step-up 需要两份前端与文档同步修改，本轮只记录。
3. **排行页「上一周期供应商」口径**：`buildRankedVendors` 用当前周期出现的供应商做集合，上一周期有流量、本周期无流量的供应商会被计入总量但不展示，share 可能超 100%。需要产品确认是否展示「已退出」供应商。
4. **任务终态结算失败时的差额日志**：`RecalculateTaskQuota` 在资金来源调整失败时直接返回，不会写差额消费日志与 `RecordUsageStats`；重试成功后才有记录。需要持久化失败才能观测，本轮只记录。
5. **关闭「记录消费日志」后的回算**：`LogConsumeEnabled=false` 期间不计消费日志，但 `used_quota` 照常增长；之后按 type=2 日志重算会把这段用量抹掉。属于运维约定，只记录。
6. **Codex 渠道强制 `parallel_tool_calls=false`**：注释说明是 Responses-Lite 上游限制，属已知取舍，本轮只记录。
7. **TrustedHeader 的 OAuth state 未按 provider 绑定**、**缓存失效与回填的窗口（除已修复的 Status 外）**：影响有限或需要跨模块改造，只记录。

### 11.4 隔离开发环境部署（2026-11-17 19:12）

| 检查 | 结果 |
| --- | --- |
| 构建时 HEAD | `72026481d`（工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go`） |
| 镜像构建 | `scripts/build-docker-local.sh new-api-local:dev`，`commit=72026481d426...-dirty` |
| `docker exec ... /new-api --build-info` | 与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `main in 1.293s`、`main-log-cleanup in 3ms`，无 panic/fatal |

## 12. 第九轮：Codex 复审与四条只读审查线（2026-11-17）

用户再次要求「本项目还有其他问题吗」，并追加「也让codexs们评审」。本轮同时进行：
四个 Claude 只读审查代理（图片/媒体端点、管理端与模型同步、前端数据与路由、部署脚本与编排），
以及一个 Orca Codex 工人（`task_4817f64dff39`）只读复审第八轮的 7 个提交。两边给出的结论逐条回到代码复核，
只有已复现或被代码证据确认的才修。Codex 的 7 条全部成立（其中 1 条是 P1），四个 Claude 代理的结论多数成立，
但有两条被推翻或改写了表述，见 12.4。

### 12.1 已确认并修复

| 提交 | 结论 |
| --- | --- |
| `7dfa0f666` | Codex P1：读库回填先 HSET 其余字段、最后才补写 `Status`，读者（或该步失败）会看到「哈希完整但缺 Status」，反序列化成 0，而鉴权只拒绝 `Status=2`，被禁用用户可用旧 Cookie 通过。同时「禁用=2 > 启用=1」的只增规则反方向失效：管理员重新启用后，更早读到的禁用快照仍会把缓存改回禁用。改为 `users.schema_version` 版本号：权威变更在事务内递增，缓存写入只在该版本不比缓存旧时整体重建，否则只补缺失字段；`cacheGetUserBase` 把缺 `Status` 视为未命中。整对象写入跳过 `Quota`/`SessionEpoch`，增量语义仍由 HSETNX 与只增不减的 Lua 负责。 |
| `d19c8dbbb` | Codex P2 + 管理端代理 P1：`hasAlternativeLoginMethod` 只查 `user` 行的内置绑定，漏掉自定义 OAuth 所在的 `user_oauth_bindings` 表，只有自定义 OAuth 登录方式的用户被误判为「无登录方式」并连带吊销会话。另：`QuotaPerUnit`/`ChannelDisableThreshold` 直接 `ParseFloat`，`NaN`/`Inf`/`0` 落进全局变量，计价失真或通道延迟阈值恒真导致自动禁用。两处都在落库前拒绝。 |
| `c4917e58b` | 预扣费 `meta.MaxTokens`（`GetTokenCountMeta` 与 `fastTokenCountMetaForPricing`）取两个输出上限字段最大值，`max_tokens=1000` + `max_completion_tokens=100` 预扣按 1000 计，余额不足的正确请求被 403；改为与 `GetMaxTokens` 一致。Chat→Responses 桥接按指针非 nil 拒绝惩罚参数，默认带 0 的 Playground 全部 400：0 等价于不惩罚，放行。`stop="\n"` 等空白停止序列被 `TrimSpace` 判空放行后丢弃，改为与非空 stop 一样显式拒绝。 |
| `acf295fc4` | Claude 流式转换的 `serverToolBlockIndexes` 每帧新建，`server_tool_use` 块开始被忽略后同 index 的 `input_json_delta` 仍走客户端工具分支，产出没有 id/name 的伪 `tool_calls`；改为随 `ClaudeResponseInfo` 跨帧保留。Cloudflare 音频转换依赖 `c.Request.FormFile` 隐式解析，它创建的多媒体临时文件从不清理（FormFile 阈值 32MB、请求体上限 128MB，中间这段都在 TMPDIR 留下完整音频）；改为从请求体缓存自行解析并 `RemoveAll`。`stream_format=sse` 的 TTS 响应是 SSE 音频事件，按 chat chunk 重包会改坏事件结构，改为按字节透传。 |
| `47faa7862` | `Model.Insert`/`Vendor.Insert` 的 Create 与状态回写两步不在同一事务里，第二步失败留下默认 `status`/`sync_official` 的半成品行，同步把它记成「跳过」，之后的缺失模型检查看到已存在便永不修复；同步创建改为事务内插入，失败单列 `failed_creates` 并记错误日志。`Setup` 先置内存标记再写初始化记录，写失败时本实例认为已完成、其他实例与重启后仍卡在半完成状态；改为先落库再置位。 |
| `25094cdb9` | 前端代理 P1（改写后成立）：渠道列表搜索模式（`/api/channel/search`，读 `keyword`/`model`）与列表模式（`/api/channel`，忽略两者）在旧键下可能落成同一份参数，切换模式时 `placeholderData` 会把之前缓存的另一种结果挂到界面，而筛选框仍显示旧条件。查询键带上请求模式并在列表模式剔除被忽略参数。 |

### 12.2 验证记录（2026-11-17）

| 命令 | 结果 |
| --- | --- |
| `go test ./common` | 通过（Lua 写入助手；miniredis 下 `unpack`/nil 比较的差异已在脚本中规避） |
| `go test ./model -run 'TestUserCache\|TestUpdateUserCache\|TestGetUserCache\|TestUpdateOption'` | 通过；反向验证：去掉缺 Status 判定、把版本判定改回「总是重建」，两条用例分别失败 |
| `go test ./model -run TestUserUpdateBumpsSchemaVersionAndRefreshesCache` | 通过：`Update` 在同一事务里把 `schema_version` 从 0 提到 1，缓存随之更新 |
| `go test ./controller -run 'TestAdminResetPasskey\|TestFastTokenCountMeta\|TestModelInsertWithTx\|TestVendorInsertWithTx'` | 通过；反向验证：去掉 OAuth 绑定检查后自定义 OAuth 用例失败 |
| `go test ./relay/channel/claude` | 通过（新增跨帧服务端工具块用例）；反向关闭跳过分支后失败 |
| `go test ./relay/channel/cloudflare` | 通过（新增临时文件清理用例，33MB 文件 + 1MB 阈值强制落盘）；旧实现保留 TMPDIR 文件导致失败 |
| `go test ./relay/channel/openai -run TestOpenaiTTSHandler` | 通过；旧实现把 SSE 帧重包导致失败 |
| `go test ./service/openaicompat` | 通过（新增零惩罚放行、空白 stop 拒绝）；恢复 HEAD 版本后两条都失败 |
| `go test ./controller ./model ./relay/common ./relay/helper ./relay/channel/claude ./relay/channel/cloudflare ./relay/channel/openai ./service/openaicompat ./middleware ./service -count=1` | 全部 ok |
| `go test ./... -count=1` | 退出码 0，68 个测试包 ok，无 FAIL；MySQL/PG 依赖真实 DSN 的用例照旧跳过 |
| `cd web/default && bun test src/features/channels/lib/channels-list-query-key.test.ts` | 3 通过 |
| `cd web/default && bun run lint` | 0 error（22 条既有 warning，均不在本次改动行） |
| `cd web/default && bun run build` | 退出码 0 |

### 12.3 复核后记录未改

1. **部署脚本（部署代理）**：日志保留脚本默认守 `${ROOT_DIR}/logs` 而正式 compose 的日志目录是 `${NEW_API_LOG_DIR}`（默认同为 `./logs`，仅在用户改过时才分叉）；watchdog 只在 Docker `unhealthy` 时重启应用，无 healthcheck 的容器永远 `none`；Redis 密码经 `command` 参数以明文出现在宿主机 `ps`；`compose-healthcheck-contract.py` 的 dev 端口写死为示例值。均为运维约定或需要同时改设计，本轮只记录。
2. **音频/媒体（媒体代理）**：Gemini embedding 对 token 数组输入拼成文本、Imagen 丢弃 `person_generation`；图片编辑 multipart 未 `RemoveAll`；`ParseMultipartFormReusable` 多次整份读入内存。经复核，`openai/adaptor.go` 的图片编辑路径与音频路径已经 `ParseMultipartFormReusable` + `RemoveAll`，代理对其余路径的描述未逐一复现，只记录。
3. **前端（前端代理）**：登出不清 TanStack Query 缓存（依赖 `window.location.reload` 与模块级 `sessionVerified`）；`/api/user/self` 返回 200 + `success=false` 时登录页与受保护区互相重定向；`deployment-details-for-update` 等前缀不匹配 `deployment-details` 的失效；多数分页表在翻页窗口内显示上一页行且行操作作用于旧行。其中「多数分页表」一条经核对 `api-keys-table` 的 `queryFn` 闭包读取的是当前页码，代理的「所有表都受影响」不成立；其余只记录。
4. **系统设置表单**：各分节只提交脏字段（`useSettingsForm` 的 `changedFields`），代理所称「任意修改都会整表回写 `QuotaPerUnit`」不成立；后端已补数值校验（见 12.1）。
5. **`bumpUserSessionEpoch` 的缓存提升是非原子的读后写**：并发出现的中间态只会让旧世代/旧状态在 TTL 内被接受，与 11.3 已有条目同类，只记录。

### 12.4 被推翻或被改写的代理结论

1. **Cloudflare 转写/翻译「恒定失败」不成立**：`c.Request.FormFile` 在 `MultipartForm` 为空时会自行解析 `c.Request.Body`，而入口 `UnmarshalBodyReusable` 结束时把 body 重置回 0 位置，旧实现实际能拿到文件；我最初按代理结论写的用例在旧实现上直接 PASS，因此改测真实缺陷（FormFile 隐式解析出的临时文件从不清理），旧实现保留文件、新实现清理，测试才具备区分力。
2. **前端「多数分页表在翻页窗口内显示上一页行」不成立**：`api-keys-table` 等表的 `queryFn` 走当前 `pagination.pageIndex`，`placeholderData` 只是把旧行当占位；是否真正错行依赖各表渲染细节，未逐一复现，只保留渠道表搜索/列表共用缓存键这一条（已修）。
3. **系统设置「任意修改整表回写」不成立**：分节只提交脏字段，见 12.3 第 4 条。

### 12.5 隔离开发环境部署（2026-11-18 00:21）

| 检查 | 结果 |
| --- | --- |
| 构建时 HEAD | `076508e70`（工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go`） |
| 镜像构建 | `scripts/build-docker-local.sh new-api-local:dev`，`commit=076508e70448...-dirty` |
| `docker exec ... /new-api --build-info` | 与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `main in 2.568s`、`main-log-cleanup in 7ms`，无 panic/fatal |
| 真实 PostgreSQL 建表 | `users.schema_version bigint not null default 0` 已由 AutoMigrate 创建；10 个存量用户全部为 0 |
| Redis | 重启后仅剩 1 个键（启动期写入），旧缓存未残留 |

## 13. 第十轮：四路只读代理与 Codex 复审（2026-11-18）

用户再次要求「本项目还有其他问题吗」，并追加「也让codex审查一下」。本轮同时进行：四个 Claude 只读审查代理
（数据库与缓存、计费与结算、认证与令牌生命周期、中继协议与流式），以及一个 Orca Codex 工人（`run_329afc6df5bb`，
5 个 P1 / 5 个 P2）。所有结论逐条回到代码复核：只修复已复现或被代码证据确认的条目，算术与读码推断成立但无法
在本机复现的进入 13.3 记录。

### 13.1 已确认并修复（12 个提交）

| 提交 | 结论 |
| --- | --- |
| `ada1de0e5` `47b1fe1a9` | 数据库代理 P1：`SyncOptions`、`UpdateQuotaData`、`AutomaticallyUpdateChannels`、`AutomaticallyTestChannels`、渠道上游更新 ticker、`SyncChannelCache` 六处维护循环没有按轮次 recover。任一轮 panic 会带着整个 goroutine 退出，配置热更新、看板聚合、渠道缓存同步永久停摆且无进程退出。统一包装 `common.RunMaintenanceTickSafely`（recover + 堆栈日志），并补单轮 panic 用例；去掉 recover（或恢复后重新 panic）用例均失败。 |
| `7ff85c722` | 认证代理 P1：2FA 挑战态只写 `pending_user_id` 不签发会话，`getSessionUser` 又不检查 pending。知道密码的攻击者可以走 Passkey `verify/begin` + `verify/finish` 在会话里写入 `secure_passkey_ready_at`，再调 `/api/verify` 完成 step-up，真正的第二因素从未验证。`getSessionUser` 对 pending 会话返回「请先完成二次验证」；用例 `TestSessionUserRejectsTwoFAPendingSession`。 |
| `9831603ba` | Codex P1：偏好保存是「读整行 → 改 setting → Update」，Omit 名单没有 Status/Role。管理员在两次读取之间禁用或降权用户时，旧 Status/Role 被写回数据库并刷新缓存。新增 `UpdateSettingOnly`：同一事务内只更新 setting 并递增 `schema_version`，提交后重读整行写缓存；用例 `TestUpdateSettingOnlyDoesNotRevertConcurrentStatusOrRole`。 |
| `ea7bdba89` | 流式代理 P2：Responses→Chat 的工具参数判重把「增量以上次完整值为前缀」当成重发并截掉前缀。`{"a":1}` 后跟 `{"a":{"a":1}` 这类自然重叠被截成 `{"a":1}`，拼出的 JSON 缺一段。收紧为只对完整相等判重；用例断言拼装结果 `{"a"{"a":1}`，旧实现产出 `{"a":1}`。 |
| `4bd8c7213` | Codex P2：非流式 Responses→Chat 先判 tool_calls 后判 incomplete，上游因 `max_output_tokens` 截断且带工具调用时客户端收到 `tool_calls` 而不是 `length`。改为与流式一致的 `hasRefusal → isIncomplete → tool_calls → stop`。 |
| `e58f8e7d7` | Codex P2（探针复现）：tiered 的 `PriceData` 只有分组倍率与预扣额度，`ModelRatio` 为 0，逐 turn 的 `calculateAudioQuota` 恒得 0：`Reserve` 不增长、余额守卫失效，低余额用户可整段连接继续产生用量，终态才按表达式扣成负数。`PreWssConsumeQuota` 改为携带累计用量（`totalUsage`），按同一张冻结快照对累计用量求应计额度作为预留目标；终态仍按合计重算并用 delta 补差。生产形状探针修复前单 turn 扣 0，修复后按表达式扣 9200。 |
| `a66832b69` | Codex P1：`CountTokenRealtime` 不认 `response.text.delta` / `response.output_text.delta`。纯文本 realtime 连接在上游 `response.done` 缺 usage 时逐事件累计为 0，终态按 0 结算并退还全部预扣。补事件名（`dto` 常量）与回归用例，修复前探针返回 0。 |
| `1f65b6c6e` | Codex P1：realtime 逐 turn 与终态都按 `TextTokens` 全价计费，`QuotaInfo` 没有 CacheRatio；默认配置中 `gpt-4o-realtime-preview` 缓存倍率 0.5、`gpt-realtime-2.1` 为 0.1，命中缓存部分被全价扣费。`QuotaInfo` 增加冻结的 `CacheRatio` 与 `CachedTokens`，命中部分从全价输入扣除后按倍率加回，上限夹到文本输入。用例断言 200 全价 + 800 缓存 × 0.1 + 100 输出 = 380；反向验证旧实现扣 1100。 |
| `fde09374d` | Codex P1（探针复现）：原生 Responses 流的回退估算只收集 `output_text` 与推理摘要增量。只有工具调用的 turn 在 `response.completed` 不带 usage 时估算语料为空，usage 全 0，结算按 0 额度退还预扣。把 `function_call_arguments` / `custom_tool_call_input` 增量并入估算语料；测试包补 `TestMain` 初始化 tiktoken 编码器（生产由 main 初始化），用例在旧实现上 `CompletionTokens=0` 失败。 |
| `3e0f22b01` | 流式代理 P1（复核后成立）：`buildResponsesUsageFromChat` 只做 prompt→input 方向。chat 兼容层按 `input_tokens/output_tokens` 与 `input_tokens_details` 回报 usage 时，结算读取的 `PromptTokens/CompletionTokens` 与 `PromptTokensDetails` 一直是 0，整笔请求按 0 计费且缓存命中字段丢失。两个方向都补齐；用例反向验证旧实现 `PromptTokens=0`。 |
| `80dcf67ba` | 数据库代理 P0 被推翻后的回归守卫：`RedisHSetObjV2` 重写必须推进版本号，旧快照不得覆盖新版本。 |

### 13.2 验证记录（2026-11-18）

| 命令 | 结果 |
| --- | --- |
| `go test ./common -run TestRunMaintenanceTickSafelyRecoversPanic -count=1 -v` | 通过；把 recover 改成打印后重新 panic，用例失败（Panic value: injected tick failure） |
| `go test ./controller -run TestSessionUserRejectsTwoFAPendingSession -count=1` | 通过；去掉 pending 拒绝后失败（本轮压缩前已验证） |
| `go test ./model -run TestUpdateSettingOnlyDoesNotRevertConcurrentStatusOrRole -count=1` | 通过；改回整行 `Update` 后失败 |
| `go test ./relay/channel/openai -run TestOaiResponsesToChatStreamHandlerKeepsOverlappingArgDelta -count=1` | 通过；旧实现拼出 `{"a":1}` 导致失败 |
| `go test ./service/openaicompat -run 'TestResponsesResponseToChatCompletionsResponseMapsIncompleteReason' -count=1` | 通过；恢复「tool_calls 优先」后失败 |
| `go test ./service -run TestRealtimeBilling_TieredMultiTurnChargesExactlyOnce -count=1` | 通过；去掉冻结表达式预留后第 1 个 turn 的余额断言失败（探针观测修复前 turnDebit=0、preConsumed=0） |
| `go test ./service -run TestCountTokenRealtimeCountsTextDeltaEvents -count=1` | 通过；修复前直接失败（text=0） |
| `go test ./service -run TestPostWssConsumeQuota_AppliesFrozenCacheRatio -count=1` | 通过；把 `CacheRatio` 折算改成 1 后失败（扣 1100 而非 380） |
| `go test ./relay/channel/openai -run TestOaiResponsesStreamHandlerEstimatesToolOnlyOutputWithoutUsage -count=1` | 通过；去掉参数增量估算后失败（CompletionTokens=0） |
| `go test ./service/openaicompat -run TestBuildResponsesUsageFromChatMapsInputSpellingBackToPrompt -count=1` | 通过；去掉 input→prompt 回填后失败（PromptTokens=0） |
| `go test ./relay/channel/openai ./service -count=1` | 全部 ok |
| `go test ./service/openaicompat -count=1` | ok |
| `go test ./... -count=1`（HEAD `3e0f22b01`） | 退出码 0，68 个测试包 ok，无 FAIL；MySQL/PG 依赖真实 DSN 的用例照旧跳过 |

### 13.3 复核后记录未修

1. **tiered 缓存与音频交叉重复排除**（Codex P1，算术核验、未运行时复现）：`BuildTieredTokenParams` 对 `p` 分别减 `cr` 与 `ai`，而 realtime 的 `cached_tokens` 可能与 `audio_tokens` 有交集；交集部分既被当作缓存又按音频计价，基础输入被多扣。修正需要上游提供缓存按文本/音频的拆分（当前 `dto.InputTokenDetails` 没有该字段），属契约缺口，记录。
2. **thinking_to_content 辅助帧复制工具参数**（Codex P2）：`thinkFrame`/`closeFrame` 由整帧 `Copy` 得到，`clearChoiceReasoning` 只清推理与终止词字段；同一帧携带的工具调用会随辅助帧再下发一次。修复需同时清理辅助帧的工具字段，牵动多 choice 工具身份下发，记录。
3. **SSE 多行 data 事件**（Codex P2，语义探针核验）：`scanStreamLines` 按 LF 行逐条回调，不按空行组帧；合法的 `data:` 多行事件被拆成多个无效 JSON 片段。改动共享扫描器影响全部流式路径，记录。
4. **realtime GA 事件名**：本轮只补了文本增量的两种拼写；`response.output_audio.delta` / `response.output_audio_transcript.delta` 等 GA 命名未计入音频 token，需按协议核对后单独处理，记录。
5. **未知长度请求体落盘**（Codex P2）：`CreateBodyStorageFromReader` 只在 `ContentLength > 0` 且超阈值时直接落盘，chunked 请求先整份读入内存再决定。属既有设计取舍，记录。
6. **自定义 OAuth `mapping_first` 角色提升**（认证代理 P1，配置相关）：`RoleHeader` 透传未映射的字面量 `admin`/`10`、或 JWT provider 的 `role` claim 可把用户提升为管理员，安全边界依赖 IdP 与映射配置本身。需产品侧决定是否只允许映射命中，记录。
7. **数据库代理 P2 组**：刷盘间隔为 0/负数时忙循环；`RedisHIncrBy`/`RedisHSetField` 在键不存在时建出残缺哈希（读取侧已有缺失检查挡掉）；`UpdateOption`/`FirstOrCreate + Save` 并发覆盖；`UpdateGitHubId` 不经版本号。记录。
8. **计费代理 P2 组**：钱包准入不覆盖令牌预扣（可用性问题，非资金泄漏）；Sora 不传 `size` 时按 720p 预扣而上游可能按更高分辨率出片；零倍率下工具附加费为 0。记录。
9. **认证代理 P2 组**：`GenerateAccessToken` 轮换不递增 `session_epoch`；`User.Update` 在对象带 AccessToken 时可能回写（JSON 不可注入）；`sessionUserEpochStale` 只接受 int64；Passkey 登录末尾 `setupLogin` 静默失败；Claude 思考变体共用定价白名单键；CAS 票据重放依赖上游一次性。记录。
10. **流式代理 P2 组**：孤立工具片段缺 name 时整流通 502；只报 `thinking_tokens` 的 usage 分项为 0；`output_tokens=0` 且流里出现过正文时的结算口径。记录。
11. **音频接口缓存折扣**：`PostAudioConsumeQuota` 与文字接口的缓存计价仍不同源（本轮只把 realtime 路径接入 `CacheRatio`），记录。

### 13.4 被推翻或改写的结论

1. **数据库代理 P0「`RedisHSetObjV2` 总是走 updateOnly、不写 SchemaVersion」不成立**：`writeSchemaVersion && requireGreaterSchemaVersion` 组合走 `hSetObjIfNotOlderSchemaVersionScriptSource` 分支，脚本在 `version > current` 时推进版本（`common/redis.go` 第 161 行与脚本第 218 行起）。代理所称「第 108 行写入的版本被静默回滚」没有复现；本轮把该行为固化为回归用例（`80dcf67ba`），用例在改动前后均通过。
2. **计费代理 P1「逐 turn Settle 后退回差额、下一 turn 的 Reserve 被吞掉」不成立**：真实链路逐 turn 只调用 `Reserve`（单调累加，`service/quota.go`），`Settle` 只在终态调用一次（`relay/websocket.go:68`）。按代理给出的数字复跑（预扣 2000、两个 1500 的 turn）总扣款恰为 3000；代理的「已复现」用的是自建 fake funding 直驱 `Reserve`/`Settle`，绕过了真实调用时序。
3. **流式代理 P1 的表述被改写**：代理称「非流式 Responses→Chat 的 usage input/output 读成 0 不会回填」并归因于 `chat_via_responses.go`。复核后成立的是相反方向：`buildResponsesUsageFromChat`（`service/openaicompat/chat_to_responses_response.go`）缺少 input→prompt 方向的回填，已修复（`3e0f22b01`）；此前「由 `normalizeResponsesCompactUsage` 兜住」的判断错误，该函数只作用于 Compact 模式。

### 13.5 隔离开发环境部署（2026-11-18 18:40）

| 检查 | 结果 |
| --- | --- |
| 构建时 HEAD | `3e0f22b01`（工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go`，构建标记 `-dirty`） |
| 镜像构建 | `docker build` 按 `scripts/build-docker-local.sh` 同参数执行但使用临时 Dockerfile 副本：运行阶段补两行小写 `http_proxy`/`https_proxy` ARG，并把 apk 源临时切到 `mirrors.aliyun.com`、装完恢复官方源文件内容。原因：宿主机 7890 代理到 `dl-cdn.alpinelinux.org` 返回 000，BuildKit 容器内直连同样不通，脚本本身不传代理参数，直接调用在 apk 阶段 exit 99。代理参数不写入镜像，源码与最终 repositories 文件与仓库一致。 |
| 容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `docker exec ... /new-api --build-info` | `commit=3e0f22b0158eca...-dirty`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 2.181s`、`main-log-cleanup in 2ms`，无 panic/fatal |

## 14. 第十一轮：计费口径、中继帧、前端缓存与单位（2026-11-19）

用户再次要求「本项目还有其他问题吗」。本轮按模块逐个读码并做运行时探针，只提交复现或代码证据成立的条目；
前端缺陷用 `bun -e` 直跑真实模块复现数值，传输与计费缺陷用 Go 回归用例做反向验证。

### 14.1 已确认并修复（8 个提交）

| 提交 | 结论 |
| --- | --- |
| `8695970dc` | 中继 P1：`thinking_to_content` 的辅助帧由整帧 `Copy` 得到，`thinkFrame`/`closeFrame` 只清推理与终止词字段，同一帧携带的工具调用会随辅助帧再下发一次，客户端按 `id` 去重失败会重复执行工具。两个辅助帧循环都加 `clearChoiceToolCalls`，并把「仅推理内容」的抑制条件收紧为不含工具调用。用例断言 `id`/`args` 各只出现一次；去掉两处清理后三个子用例全部失败。 |
| `e763a0c99` | 计费 P1：`PostAudioConsumeQuota` 直接读 `PromptTokensDetails.TextTokens` / `CompletionTokenDetails.TextTokens`，而 OpenAI 在两个 detail 对象里都把 `text_tokens` 标为可选（openai-python `completion_usage.py`、openapi yaml 均确认），litellm 以「总量 - 推理 - 图像 - 音频」推导。上游不返回该字段时文本部分按 0 计费。缺字段且总量有剩余时按总量回推；显式拆分仍优先。用例混合 700 文本输入 + 300 音频输入 / 100 文本输出 + 400 音频输出，期望 24875。 |
| `a5b92b8e7` | 计费 P1：音频路径的 `QuotaInfo` 没有 `CacheRatio`，命中缓存部分按全价扣。接入冻结倍率 `RatiosFrozen` 与 `CachedTokens`（`calculateAudioQuota` 已夹到文本输入上限）。用例：文本 800 中 500 缓存 ×0.1、输出 100×4、音频 200×5、分组 ×2，期望 3500，修复前 4400。 |
| `785f1f8c9` | 前端 P1：`/chat2link` 用 `useActiveChatKey` 时把列表接口返回的掩码键（`sk-1****abcd`）当成真实 API key 拼进对话链接，用户复制出去的链接必然 401。改为按 URL 是否含 `{key}`/`{cherryConfig}` 决定是否取真实键，取键失败提示后端消息并跳转 `/keys`。经典前端 `helpers/token.js` 本就取真实键，可作对照。 |
| `05b254082` | 前端构建：`channels-list-query-key.test.ts` 从 `bun:test` 改为 `node:test`。`tsconfig.app.json` 的 `types` 只有 `node`，`tsc -b` 报 TS2307 找不到 `bun:test`，`bun run typecheck` 在基线即失败（引入于 `25094cdb9`）。改后 typecheck 退出 0，3 个用例通过。 |
| `21be86f9f` | 后端 P1：模型表格是 `manualFiltering`，`status` 与 `sync_official` 只发服务端；`/api/models/` 与 `/api/models/search` 都只读 `keyword`/`vendor`，两个筛选被静默忽略，筛「禁用」仍返回启用模型且 `total` 不随筛选变化。新增 `ModelListFilter` + `ListModels`，`Count` 与取数同一查询。反向验证：删掉两个条件后用例按预期失败（期望 total=2，实际 4）。 |
| `c55737a17` | 前端 P1（推翻上一提交 `a4369d022`）：表单字段 `quota_dollars` 由 `transformUserToFormDefaults` 经 `quotaUnitsToDollars` 写入，是显示单位；`a4369d022` 把它直接当额度单位传给弹窗。运行时代码实测（USD 展示、`quotaPerUnit=500000`、余额 5,000,000 额度单位 = $10）：预览 `formatQuota(10)` 显示 `$0.0001`，扣减 $5 时 `2,500,000 > 10` 恒为真，任何扣减都被禁用。恢复 `parseQuotaFromDollars` 换算后 `$10`、扣减放行。 |
| `f85eeb854` | 前端 P2：`useUpdateOption` 保存 `console_setting.announcements*`、`api_info*`、`faq*`、`uptime_kuma_enabled`、`Chats` 时只失效 `['system-options']`，而这些字段经 `/api/status` 下发（`controller/misc.go` `GetStatus`）并被 `useStatus()`（`staleTime` 5 分钟）消费。启用公告或改内容后最长 5 分钟不生效且无提示。补进 `STATUS_RELATED_KEYS`。 |

### 14.2 验证记录（2026-11-19）

| 命令 | 结果 |
| --- | --- |
| `go test ./relay/channel/openai -run TestThinkingToContentAuxiliaryFramesDoNotDuplicateToolCalls -count=1` | 通过；去掉两处 `clearChoiceToolCalls` 后 3 个子用例全部失败（`工具调用身份只允许下发一次`） |
| `go test ./service -run TestPostAudioConsumeQuota_DerivesTextTokensFromTotals -count=1` | 通过；期望 24875 |
| `go test ./service -run 'TestPostAudioConsumeQuota_(AppliesFrozenCacheRatio|NoCacheHitKeepsFullPrice)' -count=1` | 通过；修复前扣 4400，修复后 3500 |
| `go test ./model -run TestModelListFiltersAreApplied -count=1` | 通过；临时删掉 `status`/`sync_official` 条件后按预期失败（期望 2，实际 4） |
| `go test ./model ./controller -count=1` | 全部 ok（model 10.4s，controller 21.6s） |
| `bun -e` 直跑 `src/lib/format.ts` + `system-config-store` | `formValue=10`、`originalPass=5000000`、`formatQuota(10)=$0.0001`、`formatQuota(5000000)=$10`；扣减 $5 旧值 `2,500,000 > 10 = true`，修正后 `false` |
| `bun run typecheck`（`tsc -b`） | 退出 0（基线曾因 `bun:test` 失败，`05b254082` 修复） |
| `bun run lint` | 退出 0，0 error / 22 warning（与基线一致） |
| `go build ./...`（HEAD `f85eeb854`） | 退出 0 |
| `go test ./... -count=1`（HEAD `f85eeb854`） | 退出码 0，68 个测试包 ok，0 FAIL；MySQL/PG 真库用例照旧跳过 |

### 14.3 复核后记录未修

1. **表格 `rowSelection` 按行索引跨页漂移**（前端 P2，库行为已实测）：`web/default` 的 models/keys/channels/redemptions 表都用 `@tanstack/react-table/legacy`，未设 `getRowId`，根行 id 回落为页内索引（实测两页 id 都是 `["0","1","2"]`）。服务端分页翻页后上一页的选中态会套到新一页同名索引的行上，批量操作按当前页行取选中集。修法需为各表补 `getRowId` 并按行稳定键重设选中态；涉及多个表格与批量动作，单独处理。
2. **SSE 多行 `data:` 事件**：`scanStreamLines` 按 LF 逐行回调，不按空行组帧；合法多行事件被拆成多个无效 JSON 片段。改动共享扫描器影响全部流式路径，沿用第 13 轮记录。
3. **UTF-8 BOM 不剥离**：`strings.TrimSpace` 不去 BOM（探针 `hasDataPrefix=false`），上游若带 BOM，首个 `data:` 前缀判定失败。影响面取决于上游是否发 BOM，记录。
4. **音频路径 `OtherRatios`/`ImageTokens` 未参与**：本轮只补了 `text_tokens` 推导与 `CacheRatio`，`OtherRatios` 与图像 token 在音频结算的折算口径仍需与文字接口对齐，记录。
5. **`['pricing']` 与 `['user-self-groups']`/`['user-groups']` 无保存后失效**：比率/分组设置在系统设置页保存后不失效这些查询键（pricing 页 `staleTime` 5 分钟）。属体验问题，需先确认失效点是否集中在设置入口，记录。
6. **公告 id 复用**：`announcements-section.tsx` 用 `Math.max(...ids, 0) + 1` 生成新 id，删除末尾条目后再新增会复用已删除的 id；已读状态按 `id:<n>` 记录，新公告可能被判为已读。需改为内容指纹或服务端下发 id，记录。
7. **redemptions/subscriptions 列表 `queryFn` 不检查 `result.success`**：接口返回 `success:false` 时表格显示空列表而不报错。记录，未见静默数据覆盖。
8. **`a4369d022` 的修正方式本身是错的**：该提交声称「弹窗收到的 currentQuota 已是显示单位」，但原代码 `parseQuotaFromDollars(currentQuotaRaw)` 正是在做显示→额度换算，属误读；本轮 `c55737a17` 恢复并加注释。记录以备回溯。

### 14.4 覆盖边界

- 前端两处修复（额度弹窗、status 失效）只做了 `tsc -b`、lint 与 `bun -e` 数值探针，未在真实浏览器走完整交互链路；表格 `rowSelection` 漂移只验证到 `table_getRowId` 层，组件级分页行为未在真实页面复现。
- 音频 `text_tokens` 推导覆盖了「缺字段且总量有剩余」与「显式拆分」两条路径，未覆盖上游返回 `text_tokens` 但值与总量矛盾的情形。
- `go test ./...` 中依赖真实 MySQL/PG 的用例按既有 DSN 开关跳过，本次未补跑三库真库。

### 14.5 隔离开发环境部署（2026-11-19 14:44）

| 检查 | 结果 |
| --- | --- |
| 构建时 HEAD | `8ae615f1ef037e5db2b23f12a71d4c6eb155617d`，工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go` |
| 镜像构建 | 用仓库内临时 `Dockerfile.round11.tmp`（构建后删除）按 `scripts/build-docker-local.sh` 同参数执行：各阶段补 `ARG http_proxy/https_proxy` 并透传为环境变量（`http://host.docker.internal:7890`），运行阶段把 apk 源临时切到 `mirrors.aliyun.com` 装完还原，`GOPROXY` 用 `https://goproxy.cn,https://proxy.golang.org,direct`。原因同第 13 轮：宿主机与 BuildKit 容器内直连 `dl-cdn.alpinelinux.org` / `proxy.golang.org` 均不通。首次尝试把临时 Dockerfile 放在 `/tmp` 时 BuildKit 因 xattr 权限失败，改为放在仓库内构建（构建后删除）。代理参数不写入镜像，源码与最终 repositories 文件与仓库一致。 |
| 容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `docker exec ... /new-api --build-info` | `version=v1.1.0`、`commit=8ae615f1ef037e5db2b23f12a71d4c6eb155617d`、`date=2026-11-19T06:27:09Z`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 4.407s`、`main-log-cleanup in 4ms`，无 panic/fatal |

## 15. 第十二轮：把第 14 节记录的可优化项落地（2026-11-19）

用户要求「能优化的全都优化好」。本轮把第 14.3「复核后记录未修」中可独立完成的条目逐条实现，并沿修复路径继续追查同源缺口（音频与
realtime 两条结算路径的图像 token、7 个自建扫描器渠道与 SSE 识别/错误探测的 BOM 处理）。每个修复单独
提交；同批做了两次全文复核（第一版公告 id 修复依赖组件状态，刷新后失效，已追加持久化提交）。

### 15.1 已确认并修复（12 个提交）

| 提交 | 结论 |
| --- | --- |
| `1d9e179f2` | 流式 P2：`strings.TrimSpace` 不去 UTF-8 BOM，上游首帧带 BOM 时 `data:` 前缀判定失败，整帧被静默丢弃；只有一帧时响应为空。扫描器按行剥离 BOM。用例两帧 + `[DONE]`，反向验证删除剥离语句后只送达 1 帧。 |
| `5c63eca03` | 前端 P2：models/keys/channels/redemptions/users 五个表未设 `getRowId`，行 id 回落为页内索引；服务端分页翻页后同索引行继承上一页选中态，批量操作作用到错误行。按实体主键设置 `getRowId`；渠道标签聚合行用 `tag:<tag>` 前缀区分。 |
| `44f4d358a` | 前端 P2：models/redemptions/subscriptions/deployments 列表的 `queryFn` 不检查 `success`，业务失败渲染成「没有数据」空态。改为抛出并渲染 `TableError`（桌面）与 `ErrorState`（移动端，带重试）；补四条文案的六语言翻译，i18n 覆盖门禁通过。 |
| `7fde546ed` | 前端 P2：`/api/pricing` 的 `['pricing']` 查询（staleTime 5 分钟）没有任何失效点。保存比率/价格/分组/计费配置时统一失效 `['pricing']`；分组键额外失效密钥表单的 `['user-groups']`/`['user-self-groups']`；重置倍率与上游价格同步也补上。 |
| `ee4406377` | 前端 P2：公告新增用「现有最大 id + 1」，删除末尾条目后新增会复用已删除 id；已读状态按 `id:<n>` 记录，新公告被判为已读。抽出 `allocateAnnouncementId(watermark, ids)`，单测 4 条。 |
| `dcd3c5ec9` | 上一提交的自我复核修正：水位只在组件状态里，刷新页面后回落到列表最大值，已删除 id 仍会被复用。水位改存 localStorage，存储不可用时静默退回内存水位；单测扩到 8 条（含重载续用、损坏值、不可用存储）。 |
| `a6ffd807d` | 计费 P2：Realtime GA 把 `response.audio.delta` / `response.audio_transcript.delta` 改名为 `response.output_audio.delta` / `response.output_audio_transcript.delta`，`CountTokenRealtime` 只认 beta 命名，GA 事件计数得 0；`response.done` 缺 usage 时按 0 结算并退还全部预扣。两种命名都认，并在日志脱敏事件名单补两个 GA 名称。 |
| `e5675f57e` | 计费 P2：音频结算 `PostAudioConsumeQuota` 的 `QuotaInfo` 没有 `ImageRatio`/`ImageTokens`，`PromptTokensDetails.ImageTokens` 从文本里被显式减掉后也不单独计价，音频路径的图像输入等于免费；文本路径 `calculateTextQuotaSummary` 则按冻结 `ImageRatio` 计入。按冻结快照补两字段，日志按文本路径同口径写 `image`/`image_ratio`/`image_output`。7 个用例，反向验证旧实现金额 3840/4200/3840 对期望 4440/4800/4440。 |
| `f2fe1b903` | 计费 P2（与上一条同源、路径相邻）：realtime 的逐 turn 直扣 `PreWssConsumeQuota` 与终态结算 `PostWssConsumeQuota` 构造 `QuotaInfo` 时同样丢弃 `dto.RealtimeUsage.InputTokenDetails.ImageTokens`；上游在 `response.done` 的 usage 里报告该字段，但两处都不计价，SSE/WSS realtime 路径图像输入免费，且逐 turn 与结算同错。两处补 `ImageRatio`（冻结优先，`0` 视为合法倍率，存在性只看 `RatiosFrozen`）与 `ImageTokens`；日志分项只在倍率定价真正生效时写入。3 个用例（逐 turn、终态各 4800，旧实现 4200；冻结 0 不得回退实时配置）。 |
| `c76fda4e7` | 流式 P2（补齐 `1d9e179f2` 的覆盖边界）：cloudflare、tencent、coze、zhipu、cohere、codex（两处 scanner）、ollama 各自持有 `bufio.Scanner`，首行带 BOM 时前缀判定或 JSON 解析失败：SSE 渠道首帧被静默丢弃、逐行 JSON 渠道直接 502、codex 非 2xx 的 `response.failed` 终态被当 HTTP 错误体丢弃。剥离逻辑抽成 `helper.StripLeadingBOM`，共享扫描器与各渠道统一调用；每个渠道新增真实流处理函数的回归用例，反向验证改成恒等后 8 例全部失败。 |
| `c5ca2a742` | SSE 识别 P2：`ShouldTreatAsEventStream` 的 `TrimLeft` 去空白不含 U+FEFF，低于 512 字节、头部又标成 `application/json` 的纯 SSE 体被判成非流（整条流进入 JSON 解析）；`openai.responsesSSETerminalError` 因 BOM 前缀判定失败直接返回 nil，上游真实错误被换成 500；渠道测试的 `detectErrorFromTestResponseBody` 也识别不到流内错误消息。三处都在前缀判定前剥离 BOM，反向验证改回原样后三例全部失败。 |

### 15.2 验证记录（2026-11-19）

| 命令 | 结果 |
| --- | --- |
| `go test ./relay/helper -run TestStreamScannerHandler_StripsLeadingBOM -count=1` | 通过；删除剥离语句后失败（actual 1，expected 2） |
| `go test ./service -run TestCountTokenRealtimeCountsGAAudioDeltaEvents -count=1` | 通过；只保留 beta 命名后失败（audioTokens=0） |
| `go test ./service ./dto ./common -count=1` | 全部 ok（service 28.9s） |
| `go test ./... -count=1`（HEAD `dcd3c5ec9`） | 退出码 0，68 个测试包 ok，0 FAIL；MySQL/PG 真库用例照旧跳过 |
| `bun test src/features/system-settings/content/announcement-id.test.ts` | 8 pass；「删除末尾后新增」在旧实现下得到 3，新实现得到 4 |
| `bun run typecheck` | 退出 0 |
| `bun run lint` | 退出 0，0 error / 22 warning（与基线一致） |
| `node ../scripts/i18nDefaultCoverageGate.mjs` | 通过：3802 个字面量键 × 6 个语言文件 |
| `go test ./service -run 'ChargesFrozenImageRatio|HonorsFrozenZeroImageRatio' -count=1` | 通过；`ImageTokens` 置 0 时两例失败（995800 对 995200），把冻结 0 当缺失时零倍率用例失败（995200 对 995800） |
| `go test ./relay/channel/{cloudflare,tencent,coze,zhipu,cohere,ollama,codex} ./relay/helper -run BOM -count=1` | 8 例通过；`StripLeadingBOM` 改成恒等后全部失败 |
| `go test ./relay/helper ./relay/channel/openai ./controller -run 'BOM' -count=1` | 3 例通过；剥离改回原样后全部失败 |
| `go test ./relay/... ./service -count=1` | 全部 ok |
| `go test ./... -count=1`（HEAD `c5ca2a742`） | 退出码 0，68 个测试包 ok，0 FAIL |

### 15.3 复核后仍未修（需要产品决策或跨链路改造）

1. **SSE 多行 `data:` 事件**：`scanStreamLines` 按 LF 逐行回调、不按空行组帧。要在共享扫描器里组帧，必须同时改全部流式路径对「一帧 = 一行」的假设（`receivedResponseCount` 计数、`[DONE]` 判定、各渠道 dataHandler 的 JSON 解析），影响面大于单点修复，单独任务处理。
2. **表格 `getRowId` 的渠道子行**：标签聚合行的子行 id 由父行 id 派生，跨页稳定；但聚合模式下子行本身的 `getSubRows` 依赖当前页数据，跨页选中恢复仍受服务端分页限制，需与分页策略一起设计。
3. **`OtherRatios` 的适用范围**：`OtherRatios` 目前只乘进文本路径（`calculateTextQuotaSummary`），音频与 realtime 的 `calculateAudioQuota` 不乘。是否有意为之缺少文档，改动会改变现有用户的实付金额，需要产品决策。图像 token 本身已在音频、realtime 两条路径按冻结 `ImageRatio` 计价（`e5675f57e`、`f2fe1b903`）。
4. **`a4369d022` 的教训**：上一轮「修复」实为误读代码引发的回归（第 14 节 `c55737a17` 已纠正）。同类「换算层级」判断必须以运行时代码路径为准，不能只看字段名。

### 15.3.1 隔离开发环境部署（2026-11-19 21:17）

| 项目 | 结果 |
| --- | --- |
| 构建时 HEAD | `a17be0166f32cd0df74f333d7b3217c1f1f94982`，工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go` |
| 镜像构建 | 仓库内临时 `Dockerfile.round12b.tmp`（构建后删除），参数与第 14.5 节相同：各阶段透传 `http_proxy/https_proxy=http://host.docker.internal:7890`、运行阶段 apk 源临时切 `mirrors.aliyun.com` 装完还原，`GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct` |
| 容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `docker exec ... /new-api --build-info` | `version=v1.1.0`、`commit=a17be0166f32cd0df74f333d7b3217c1f1f94982`、`date=2026-11-19T13:14:32Z`，与 HEAD 一致 |
| 容器健康 | `Up (healthy)`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 1.775s`、`main-log-cleanup in 2ms`，无 panic/fatal |

### 15.4 覆盖边界

- 前端改动只做 `tsc -b`、eslint 与纯函数单测；表格行选择、错误态、缓存失效未在真实浏览器走完整交互。
- BOM 修复覆盖共享扫描器、7 个自建 `bufio.Scanner` 的渠道、SSE 识别与三处错误探测；未逐一在真实上游复现 BOM 流，用例均为构造的响应体。
- 输出图像 token（`CompletionTokenDetails.ImageTokens`）包含在 `CompletionTokens` 里，按普通补全倍率计价（或分档表达式的 `img_o`），没有独立的输出图像倍率配置；新增倍率会改变现有实付金额，未改。

## 16. 第十三轮：用户列表筛选、缓存失效、图像 usage 拼写与辅助帧去重（2026-11-20）

用户再次要求「本项目还有其他问题吗」。本轮按计费结算、前端默认主题、中继协议转换三个方向并行审查，
逐条独立复核后只保留能用代码路径或运行探针证明的问题，每个修复单独提交。

### 16.1 已确认并修复（8 个提交）

| 提交 | 结论 |
| --- | --- |
| `c8c62c34f` | 计费 P2：chat→responses 兼容层 `buildResponsesUsageFromChat` 以「cached_tokens 是否为 0」作为整个详情对象的缺失判据。上游在 chat 拼写里只报 cached_tokens、把 image/audio 放在 `input_tokens_details` 时，整段跳过，结算侧读的 `PromptTokensDetails` 漏掉图像与音频 token，按文本全价计费。改为逐字段补齐。探针：cached=800、image=100、audio=50 时旧实现得 `ImageTokens:0 AudioTokens:0`。反向验证改回整段短路后用例失败。 |
| `127c9c20e` | 计费 P2：`OpenaiHandlerWithUsage`（/images/generations、/images/edits，xai 同用）无条件 `PromptTokens += InputTokens`、`CompletionTokens += OutputTokens`。`input_tokens` 与 `prompt_tokens` 是同一用量的两种拼写，上游两种都报时输入输出各被计成两倍。改为「规范字段缺省时才取另一种拼写」。探针实测双拼写下 `prompt=200`（期望 100）。 |
| `7be590ec5` | 流式 P2：`thinking_to_content` 的推理辅助帧与闭合帧由整帧 Copy 得到，旧实现只清无推理候选的推理字段、只覆盖需闭合候选的正文，其他候选的 `content` 随辅助帧与主帧各下发一次。客户端用 `n>1` 时未参与推理的候选正文出现两份。用例反向验证：去掉两处清理后正文出现 2 次。 |
| `c29cde729` | 前端 P2：系统设置保存后的缓存失效白名单漏掉 13 个被 `/api/status` 消费的键（`Price`、`checkin_setting.enabled`、`SelfUseModeEnabled`、`DemoSiteEnabled`、`RegisterEnabled`、`PasswordRegisterEnabled`、`EmailVerificationEnabled`、`TurnstileCheckEnabled`、`passkey.enabled`、`perf_metrics_setting.enabled`、`legal.user_agreement`、`legal.privacy_policy`、`DefaultUseAutoGroup`）；公告横幅走独立的 `/api/notice`，而白名单里的 `Notice` 只失效 `['status']`，铃铛永不刷新。失效规则抽成纯函数 `option-invalidation.ts`，新增 5 个 node:test 用例。 |
| `2f388b016` | 前端 P2：重置 Passkey / 重置 2FA 的确认按钮与说明、删除用户按钮是硬编码英文，中文界面显示英文。改走 `t()`，确认说明用 `{{username}}` 插值，补六语言文案，i18n 覆盖门禁 3804 键通过。 |
| `836e6a7e5` | 前端 P1 + 后端：用户表格是服务端分页，但状态/角色/分组筛选只在已拉取的那一页内做，`pageCount` 按全量用户统计——筛选后页码仍按全量显示，翻页可能落到空页。新增 `model.UserListFilter` + `ListUsers`（Count 与取数同一组条件），`GET /api/user/` 与 `/api/user/search` 按 query 筛选；「已删除」与启用/禁用可 OR 合并；未筛选状态时保持旧行为（软删除用户仍出现在列表里）。前端请求带上筛选参数，移除客户端二次过滤。新增 `TestListUsersAppliesStatusRoleGroupFilters`，model/controller 测试通过。 |
| `74c71f014` | 上一提交的自我复核修正：axios 默认把数组序列化成 `status[]=1&status[]=2`，Go 的 `c.QueryArray` 只认重复键 `status=1&status=2`，筛选参数永远收不到。改用 `paramsSerializer.indexes = null`。 |
| `cbaaf0e37` | 同属 2f388b016 的清理：模型与渠道删除确认弹窗的按钮（Delete）与说明（Are you sure you want to delete "{{name}}"? ...）、预填组管理弹窗的 Deleting.../Delete 仍硬编码英文。改走 `t()`，补六语言文案，i18n 覆盖门禁 3805 键通过。 |

### 16.2 验证记录（2026-11-20）

| 命令 | 结果 |
| --- | --- |
| `go test ./service/openaicompat -run TestBuildResponsesUsageFromChat -count=1` | 通过；改回整段短路后 `ImageTokens` 期望 100、实际 0 |
| `go test ./relay/channel/openai -run TestOpenaiHandlerWithUsage -count=1` | 通过；双拼写期望 100，改回 `+=` 后实际 200 |
| `go test ./relay/channel/openai -run TestThinkingToContent -count=1` | 通过；去掉两处清理后多候选正文出现 2 次（期望 1 次） |
| `go test ./model -run TestListUsersAppliesStatusRoleGroupFilters -count=1` | 通过；各筛选组合与分页断言 |
| `go test ./model ./controller -count=1` | 全部 ok（model 10.5s，controller 19.1s） |
| `go test ./... -count=1` | 退出码 0，68 个测试包 ok，0 FAIL（无并发负载时） |
| `bun test src/features/system-settings/hooks/option-invalidation.test.ts` | 5 pass |
| `bun run typecheck` | 退出 0（三次改动后均复跑） |
| `bun run lint` | 0 error / 22 warning（与基线一致） |
| `node ../scripts/i18nDefaultCoverageGate.mjs` | 通过：3804 个字面量键 × 6 个语言文件 |

### 16.3 复核后仍未修

1. **测试并发环境下的偶发失败**：在有其它会话同时跑 `go test` 时，`relay.TestTryRealtimeFetchSkipsBusyTaskClaimBeforeUpstreamRequest` 因 Redis 抢占协调器超时（`context deadline exceeded`）失败；单独运行与无并发负载下全仓测试均通过。属于共享机器上的资源竞争，不是代码缺陷，记录以免误判。
2. **日志表格列筛选与统计/删除范围**：`usage-logs` 表格把 columnFilters 叠加进请求，而顶部统计与按条件删除只带 URL 搜索参数。是否构成缺陷取决于列漏斗是否对普通列开放，需要真实浏览器确认，未在本轮结论内。
3. **Gemini 工具调用 ID 指纹**：无 ID 时按「函数名 + 参数」生成，同一响应内两次完全相同的调用会得到同一 ID 并在下游归并。Gemini 的 functionCall 必须带完整参数、不拆帧，重复出现的同一调用本就应视为一次；两个真正独立的同参调用极少见，未改。
4. **`OtherRatios` 适用范围**：只乘进文本路径，音频与 realtime 的 `calculateAudioQuota` 不乘；改动会改变现有用户实付金额，需要产品决策（第 15 节已记录）。
5. **SSE 多行 `data:` 组帧**：共享扫描器按行回调、不按空行组帧；改动影响全部流式路径，单独任务处理（第 15 节已记录）。

### 16.4 覆盖边界

- 前端改动只做 `tsc -b`、eslint 与纯函数单测；用户表格的服务端筛选、缓存失效未在真实浏览器走完整交互。
- 中继与计费改动用构造的上游响应体做回归，未对真实上游（OpenAI 图像接口、Gemini、兼容层代理）做联调。
- 用户列表筛选的跨库行为只在 SQLite 上验证；`status IN ?` / `role IN ?` / `deleted_at IS NULL` 均为方言无关的 gorm 条件，MySQL/PostgreSQL 未实跑。

## 17. 第十四轮：结算后重放、日志分项一致性、并发回退与 2FA fail-open（2026-11-20）

用户再次要求继续找本项目的真实问题。本轮从计费会话生命期、日志与实际计费口径一致性、后台设置写入并发三个方向
审查，逐条独立复核；每项探针都在修复前先确认可复现，修复后转绿，并对关键项做反向验证（把修复改回去，用例必须失败）。

### 17.1 已确认并修复（9 个提交，7 项修复；其中两项的探针单独成提交）

| 提交 | 结论 |
| --- | --- |
| `95b45a4a8` | 计费 P1：上游在响应体或流里回报 usage 之后才失败时，`settleUsageAfterResponseError` 已按该 usage 结算；控制器随后换渠道重试，重放那次既不再预扣（会话已存在）也无法再结算（`Settle` 已 settled 直接早退），成功那次一分不扣而消费日志照记额度。`BillingSettler` 增加 `IsSettled()`，结算落定后在上下文打标，`shouldRetry` 见到即停。探针：Dify 双上游（首渠道只发 error 事件、次渠道完整成功流），修复前第二渠道被调用、日志记 5250 而钱包只扣 338；修复后 `firstCalls==1`、`secondCalls==0`。 |
| `2cee61deb` | 日志 P2：文本结算路径无条件写 `image/image_ratio/image_output`，而按次计费（`UsePrice`）与分档表达式分别按 `ModelPrice` 或表达式变量计价，`ImageRatio` 不参与金额，日志与实际扣费对不上。WSS 与音频路径早有同一门控（`imageTokensCharged`），文本路径补上。三个探针：按次 10000 配额、分档 1050 配额均不写分项；倍率计费 1210 配额保留分项。 |
| `487844cd4` | 日志 P2：音频与 realtime 结算已按冻结 `CacheRatio` 折算命中缓存的文本输入，`GenerateWssOtherInfo`/`GenerateAudioOtherInfo` 却固定传 `cache_tokens=0/cache_ratio=0`，前台看不到缓存折扣依据、账单差额无法解释。结算时把 `CacheRatio` 解析一次，计价与日志共用；两个生成函数接收 `cacheRatio`，写出与计价同口径（上限为文本输入）的命中 token。探针：音频 3500、realtime 6080，日志 `cache_tokens` 与手算金额一致。 |
| `716ffda46` + `499622d3c` | 并发 P1：`UpdateUserSetting` 与 `UpdateSubscriptionPreference` 是「读整行 → 改 setting → 整对象 `Update(false)` 写回」。两次读取之间管理员禁用或降权用户时，旧快照的 `Status/Role` 被一并写回并重新进缓存，管理操作被静默撤销。改走 `UpdateSettingOnly`（只写 setting 列，同一事务内递增 `schema_version` 重进缓存，与 `UpdateSelf` 的 sidebar/language 分支同源）。探针用 GORM Query after 回调在处理器的首次查询之后翻转 `status=禁用 / role=admin`，断言保存后仍为禁用与降级、偏好本身写入成功。 |
| `8857955f2` + `26ddc4db8` | 安全 P1：`ValidateTOTPAndUpdateUsage` 与 `ValidateBackupCodeAndUpdateUsage` 在二次验证通过后要把「已用步进 / 已用时间」写回 `two_fas`；写库失败时旧代码只打日志、仍返回 `(true, nil)`。调用方据此放行登录而重放保护未落库：数据库写故障期间截获的 TOTP 码在有效期内可反复使用，备用码路径同理，且没有错误信号。改为把错误交给调用方、验证结果置 false。探针注入 `two_fas` Update 错误，两条路径修复前均 `Error expected but got nil`。 |
| `78c8d1591` | 计费 P2：上游回报 cache creation 的 TTL 拆分（`ClaudeCacheCreation5mTokens/1hTokens`）时，只有 `UsageSemantic=anthropic` 分支按各自倍率计价；Bedrock Converse 与 Claude 转 OpenAI 响应都写 `UsageSemantic=openai`，1h 写入按 5m 倍率收，比 1h 倍率（2.0）少收 1.6 倍差价。改为拆分存在时一律按 TTL 倍率计价，无拆分维持原逻辑；历史日志修正工具 `pkg/pricingrepair` 同口径。探针：900 非缓存 + 60×1.25 + 40×2 = 1055，旧实现 1025。 |
| `273d4f7be` | 上一提交的同类遗漏：分档表达式路径 `BuildTieredTokenParams` 与渠道测试预估 `calculateChannelTestStandardQuota` 也只在 `UsageSemantic=anthropic` 时读拆分，openai 语义下 1h 写入整体进 `cc` 变量、`cc1h` 恒 0。改为拆分存在且表达式引用 `cc1h` 时按拆分映射；表达式无 `cc1h` 时保持整笔进 `cc`（否则 1h token 无定价入口而漏计）。渠道测试预估改为拆分存在即按 TTL 倍率。探针：openai 语义 1055（旧 1025）；无 `cc1h` 变量时 `cc=100`、`P=900`。 |

### 17.2 验证记录（2026-11-20）

| 命令 | 结果 |
| --- | --- |
| `go test ./controller -run TestRelayDoesNotRetryChannelAfterUsageWasSettled -count=1` | 通过；去掉 `shouldRetry` 的结算标记短路后第二渠道被调用、钱包与日志金额不一致 |
| `go test ./service -run 'TestPostTextConsumeQuotaOmitsImageLog\|TestPostTextConsumeQuotaKeepsImageLog' -count=1` | 三个探针通过（按次 / 分档不写分项，倍率计费保留分项） |
| `go test ./service -run 'TestPostAudioConsumeQuotaLogsChargedCacheTokens\|TestPostWssConsumeQuotaLogsChargedCacheTokens' -count=1` | 通过；日志 `cache_tokens` 与手算金额同源 |
| `go test ./controller -run 'TestUpdateUserSettingDoesNotRevertConcurrentStatusOrRole\|TestUpdateSubscriptionPreferenceDoesNotRevertConcurrentStatusOrRole' -count=1` | 通过；改回整对象 `Update(false)` 后 status 期望 2 实际 1 |
| `go test ./model -run 'TestValidateTOTPAndUpdateUsage\|TestValidateBackupCodeAndUpdateUsage' -count=1` | 通过；把两条 `return true, nil` 改回去后两例都 `Error expected but got nil`（已做反向验证） |
| `go test ./service -run TestPostTextConsumeQuotaPricesSplitCacheCreationUnderOpenAISemantic -count=1` | 通过；修复前钱包期望 998945 实际 998975（差 30 配额，即 1h 差价） |
| `go test ./pkg/pricingrepair ./bin -count=1` | 通过；`pricingrepair` 新用例改回旧分支后实得 1025（期望 1055） |
| `go test ./service -run TestBuildTieredTokenParams -count=1` | 全部通过（含既有 17 例）；拆分用例改回旧语义判断后 `cc` 期望 60 实际 100 |
| `go test ./controller -run 'TestSettleTestQuota' -count=1` | 4 例通过；拆分用例改回旧实现后实得 1025（期望 1055） |
| `go test ./controller ./model ./service ./relay/common ./relay/helper -count=1` | 全部 ok（controller 32.5s、model 17.7s、service 44.0s） |
| `go test ./service -count=1` | ok 33.6s（拆分倍率修复后复跑） |
| `node web/scripts/i18nDefaultCoverageGate.mjs` | 通过：3805 个字面量键 × 6 个语言文件 |

### 17.3 复核后仍未修

1. **用户额度缓存回填与充值删缓存的竞态**（第 2.8 节第 2 项仍成立）：miss 回源后的异步回填若发生在充值提交并删缓存之后，`HSETNX` 会用旧快照重建额度，最长 TTL 内余额读错。需要给回填加世代栅栏（与已修复的 `schema_version` 同思路，但要覆盖 `Quota` 这一增量字段），改动跨 `model/cache.go` 与充值链路，未在本轮做。
2. **Bedrock 1h 缓存的端到端行为**：`converseClaudeUsage` 已解析 `CacheDetails` 的 5m/1h 拆分，本轮修复使其在 OpenAI 语义下也按 TTL 计价；但没有真实 Bedrock 账号，1h 缓存请求未联调，`CacheDetails` 缺失时回退为整笔按 `CacheCreationRatio` 只在单测覆盖。
3. **`pendingFundingRollback` 在 `Settle` 成功后不冲销**：`Reserve` 中资金预扣成功但令牌预扣失败且回滚失败时，这笔 delta 记入 `pendingFundingRollback` 供 `Refund` 使用；若请求最终成功结算，`needsRefundLocked` 因 `settled` 优先不会再退它。当前不会造成重复退款，但将来若引入「结算后部分退款」路径，需要先明确这笔金额的归属。只记录，未改。
4. **工具 / 图片 / Gemini 音频价无冻结快照**：`calculateTextToolCallSurcharge` 与 `GetGeminiInputAudioPricePerMillionTokens` 在结算时读实时配置，请求期间改价会让同一请求的前后台口径不一致。影响限于价格调整窗口内的在途请求，改动面覆盖工具定价与 Gemini 音频两条链路，单独任务处理。
5. **`PostWssConsumeQuota` / `PostAudioConsumeQuota` 以 `TotalTokens==0` 整单清零**：realtime 与音频路径在 `usage.TotalTokens==0` 时把 quota 置 0 并退预扣。上游若只报分项 token 而不报 total，会整单免单。当前 OpenAI realtime 与 Gemini 音频都必报 total，属防御性分支；接入不报 total 的上游时需要同步改这里。

### 17.4 覆盖边界

- 结算后重放修复只覆盖 `settleUsageAfterResponseError` 这条按 usage 结算的路径；异步任务（`ForcePreConsume`）与任务轮询结算不走该分支，其重试语义未变。
- 2FA fail-open 修复注入的是 GORM Update 回调错误，模拟数据库写故障；真实连接中断、超时、约束冲突的行为未逐一验证。
- 缓存写入拆分倍率修复在 SQLite 上用构造 usage 验证；Bedrock 与 Claude 原生渠道的真实 1h 缓存响应未联调。
- 并发回退修复用 GORM Query after 回调模拟「读到旧行之后管理员改库」，真实并发下的读写交错与时序未做压力测试。
- 本轮没有前端改动，除 i18n 覆盖门禁外未跑 `bun run lint` / `bun run typecheck`。

### 17.5 隔离开发环境部署（2026-11-20 08:35）

| 项目 | 结果 |
| --- | --- |
| 构建时 HEAD | `273d4f7be52c066ec1576ca9d9b4a09ab3ca58f6`，工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go` |
| 镜像构建 | 仓库内临时 `Dockerfile.round13.tmp`（构建后删除），参数与第 14.5 节相同：各阶段透传 `http_proxy/https_proxy=http://host.docker.internal:7890`、运行阶段 apk 源临时切 `mirrors.aliyun.com` 装完还原，`GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct` |
| 容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `docker exec ... /new-api --build-info` | `version=v1.1.0`、`commit=273d4f7be52c066ec1576ca9d9b4a09ab3ca58f6-dirty`、`date=2026-11-20T00:31:58Z`；`-dirty` 来自其他会话的未跟踪 `setting/sensitive_test.go`，不含改动内容 |
| 容器健康 | `Up (healthy)`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 2.32s`、`main-log-cleanup in 9ms`，无 panic/fatal |

## 18. 第十五轮：Codex 复审、流结束语义与模型创建/缓存（2026-11-20）

用户要求继续找真实问题，并额外让 Codex 参与审查（`codex exec review --base cbaaf0e37`）。本轮并行跑了四条只读审查线
（relay 流式转换、前端、认证中间件、model/pkg），加上 Codex 的结论，逐条独立复核：每个候选先读代码确认路径可达，
再用探针复现（未修复时用例必须失败），修复后转绿，关键项把修复改回去做反向验证。

### 18.1 已确认并修复（9 个提交，全部为独立修复）

| 提交 | 结论 |
| --- | --- |
| `d3dcd3c70` | 计费 P1（Codex 提出）：上游只发 `error` 事件、没有回报任何 usage（`CountToken` 关闭时本地也不估算 token）就失败时，错误路径按 0 结算——预扣费整笔退还，失败渠道没有产生费用。但 `settleUsageAfterResponseError` 对「会话已 settled」一律打 `ContextKeyUsageSettledBeforeRelayError`，`shouldRetry` 据此禁止重试，客户端直接拿到 502，而下一个渠道完全可用。`BillingSession` 记录 `Settle` 落定的实际额度（`SettledQuota`），金额非 0 才禁止重放；金额为 0 说明预扣已退还，丢弃已 settled 的会话引用，让重试按正常路径重新预扣。探针：Dify 双上游，首个只发 error 事件且 usage 为零，修复前 `secondCalls==0`、客户端 502，修复后第二个渠道被调用、成功那次真正计费且钱包扣减与消费日志一致。 |
| `ca85998db` | 崩溃 P1：智谱流式以 `meta:` 事件收尾；上游干净截断、没有 meta 时 `zhipuStreamHandler` 返回 nil usage 且无错误。`TextHelper` 的音频计费判定直接 `usage.(*dto.Usage).PromptTokensDetails` 解引用，typed nil 触发 panic，整条请求 500。改为先类型断言并判空；`PostTextConsumeQuota` 本就支持 nil（按估算 token 计费，不会把请求算成免费）。探针：智谱渠道只发数据帧即结束，修复前 panic 栈指向 `compatible_handler.go:210`，修复后 200、有内容、按估算 token 计费且钱包与日志一致。 |
| `32581bbb9` | 中继 P2：腾讯流式 `scanner.Err()` 只记一行日志，随后照常 `RecordStreamEnd`、发送 `[DONE]` 并返回 nil 错误：客户端以为流正常完成，请求按成功计费，渠道健康探针也会记成恢复。与 cloudflare/coze/ollama 的处理不一致。改为 `RecordStreamEnd` 只在「看到终止标记且无读取错误」时记正常；读取错误时首帧前断流返回可重试错误、已下发内容返回不可重试错误，都不再以 `[DONE]` 收尾。探针：尾包后读取失败，修复前返回 nil 错误。 |
| `af34d3610` | 中继 P2：智谱流式读取协程不检查 `scanner.Err`，连接在数据帧后被截断时把 `stopChan` 当作正常结束发出，handler 返回 nil usage、nil 错误，客户端收到 `[DONE]`。读取失败改走 `errChan`，`c.Stream` 收到错误后不再发 `[DONE]`，`RecordStreamEnd` 同步收紧；带 usage 时仍按已回报的 usage 结算。探针同上。 |
| `aa26fa4a0` | 转换 P2：`thinking_to_content` 的 `reasoningByChoice`/`contentOrFinishChoice`/`Opened` 状态用切片位置 `i` 作键。一帧只带 `index=1` 的 choice 时位置 0 与索引 1 不一致：推理被记到 index 0，随后给从未推理的 index 0 凭空补 `\n response\n`，真正推理的 index 1 永不闭合。改用 `choice.Index` 记账。探针：先只发 index=1 的推理帧，再发 index 0 正文 + index 1 终止词，修复前闭合标签落在 index 0。 |
| `0c3a12261` | 计费/安全 P1：礼品码生成/领取在事务里直接写 `quota` 列，提交后调用 `GetUserQuota(id, true)` 想刷新缓存，但它走 `updateUserQuotaCache` 的 `HSETNX`：字段已存在时不覆盖，缓存停留在转账前的旧额度。生成方在 TTL 内仍可按旧额度消费而礼品码又能被另一账号领取（双花）；领取方则被误判额度不足。两条路径改为 `InvalidateUserQuotaAfterRecharge`。探针（miniredis）：预置旧额度缓存，生成/领取后经 `GetUserQuota(false)` 必须读到数据库新值；修复前读到 1000。 |
| `44258ae39` | 一致性 P2：`Model.Insert` 先 `Create`（GORM 对零值 `status/sync_official` 套用 `default:1`），再用第二条 UPDATE 写回 0，两步不在同一事务：UPDATE 失败会留下一条默认启用、参与官方同步的半成品行，接口却报错。改为复用同步路径已有的 `InsertWithTx` 并包在 `DB.Transaction` 里。探针：注入 `models` 表更新失败，修复前残留 1 行。 |
| `9db080c77` | 缓存 P1：`IncreaseUserQuota`/`DecreaseUserQuota` 先异步改缓存、再写数据库。写库失败时缓存已经动过且不回滚：增加路径多出一笔永不落库的额度，用户据此继续消费，DB 余额可被扣成负数；扣减路径反向误判额度不足。同文件的 `DecreaseUserQuotaGuarded` 已是「DB 成功后再动缓存」。改为先写库、成功后再异步调整缓存；批量更新模式（落库延迟）仍在提交批量记录时立即调整。探针：注入 `users` 表更新失败，修复前缓存 1000→1100（增加）/→900（扣减）。 |
| `093cf72ff` | 前端 P3：`searchRedemptions` 把 keyword 直接拼进查询串，含 `& = # %` 的搜索词会被拆成额外参数或截断；与其他列表接口（`searchApiKeys`、usage logs）一致改用 `URLSearchParams`。单测替换 axios 实例的 `get` 断言实际 URL；还原旧实现后断言失败。 |

### 18.2 独立复核后被推翻的代理结论

| 候选 | 复核结果 |
| --- | --- |
| Claude→OpenAI 转换丢失 5m/1h cache creation 拆分，1h 按 5m 计价 | 不成立。`buildOpenAIStyleUsageFromClaudeUsage` 调用 `service.NormalizeCacheCreationSplit` 并写入 `ClaudeCacheCreation5mTokens/1hTokens`；倍率路径（`78c8d1591`）与分档路径（`273d4f7be`）都已按拆分计价。 |
| OpenAI→Responses 兼容模式丢 `parallel_tool_calls:false` | 不成立。`service/openaicompat/responses_to_chat_request.go:852-856` 有 `rawMessageToBoolPointer` 映射，`compat_test.go` 已 pin。 |
| Responses 上游流内裸 `error` 事件被忽略、仍按成功计费 | 不成立。`chat_via_responses.go:1105` 的 `case "response.error", "error", "response.failed"` 已处理并 `sr.Stop`。 |
| Gemini 并行函数调用被合并进同一个 `tool_calls[0]` | 不成立。非流式与流式转换都逐 `part.FunctionCall` 追加独立 tool call（序号 + 内容指纹 ID）。 |
| 桌面 OAuth poll 限流以调用方 token 为键、可旋转绕过 | 事实成立但属有意设计：`middleware/rate-limit_test.go:67` 专门断言不同 token 使用独立计数桶（同一桌面多实例各自轮询），旋转 token 的残余风险由按 IP 的 `GlobalAPIRateLimit` 兜底。按「不推翻已有决策」处理，未改路由与键函数。 |

### 18.3 验证记录（2026-11-20）

| 命令 | 结果 |
| --- | --- |
| `go test ./controller -run TestRelayRetriesChannelWhenErroredUsageSettlesZero -count=1` | 通过；把打标条件改回「IsSettled 即打标」后第二渠道不被调用（实际 0 期望 1） |
| `go test ./controller -run TestRelayDoesNotRetryChannelAfterUsageWasSettled -count=1` | 通过（与上一修复共存：非零结算仍禁止重放） |
| `go test ./controller -run TestTextHelperHandlesNilUsageFromTruncatedZhipuStream -count=1` | 通过；还原旧代码后 panic（nil pointer dereference @ compatible_handler.go:210） |
| `go test ./relay/channel/tencent -run TestTencentStreamReadErrorIsNotReportedAsSuccess -count=1` | 通过；还原后返回 nil 错误 |
| `go test ./relay/channel/zhipu -count=1` | 通过（含读取中断探针）；还原后探针失败 |
| `go test ./relay/channel/openai -run TestSendStreamDataTracksReasoningByChoiceIndexNotPosition -count=1` | 通过；还原后闭合标签缺失（expected "\n</think>\n", actual ""） |
| `go test ./model -run TestGiftCodeQuotaChangeInvalidatesUserCache -count=1` | 通过；还原后读到 1000（期望 700） |
| `go test ./model -run TestModelInsertRollsBackWhenStatusWriteBackFails -count=1` | 通过；还原后残留 1 行（期望 0） |
| `go test ./model -run 'TestIncreaseUserQuota\|TestDecreaseUserQuota' -count=1` | 通过；还原后缓存 1100 / 900（期望 1000） |
| `go test ./controller ./model ./service ./relay ./relay/common ./relay/helper ./relay/channel/... ./pkg/pricingrepair -count=1` | 全部 ok（controller 57s、service 80s、model 34s、relay 51s，全部 channel 子包 ok） |
| `bun test src/features/redemption-codes/api.test.ts` | 1 pass；还原旧实现后 1 fail（URL 断言 `keyword=a%26b%3Dc%23d%25` 不成立） |
| `bun run lint` / `bun run build`（`web/default`） | lint 0 error（22 条既有 warning，与本次改动无关）；build 退出码 0 |
| `go build ./...` | 通过 |

### 18.4 复核确认但本轮未修

1. **令牌缓存整对象回填覆盖并发结算增量**（model 代理第 2 条）：`GetTokenById`/`GetTokenByKey` 读库后 `cacheSetToken` 写全部字段（含 `RemainQuota`/`UsedQuota`），与结算侧 `HINCRBY` 交错时会把已扣额度写回。`Token.Update` 已用「回写前重读计费列」缓解，但根治需要行版本方案（与用户缓存 `schema_version` 同思路），改动跨 token 缓存与结算链路。
2. **`EditChannelByTag` 分步提交**：渠道字段一次性更新已提交，循环里逐渠道 `UpdateAbilities` 各自开事务；中途失败会让 group/models 与 ability 行不一致（新分组找不到渠道、旧分组仍能选中）。同文件的 tag 批量状态更新已在单一事务里做，可参照，但需要重构 `UpdateAbilities` 的事务归属。
3. **多副本下 `UpdateChannelStatus` 整份 `channel_info` 覆盖写**：进程内锁 + 无 `FOR UPDATE` 的读改写，两个副本同时处理同一多密钥渠道的不同 key 时会互相抹掉禁用状态。需要行锁或乐观版本。
4. **`GetUserGroup`/`GetUsernameById`/`GetUserSetting` 异步回填无版本保护**：读库后异步 `HSET` 旧值，可能覆盖刚提交的分组/设置变更，最长 TTL 内按旧分组路由计费。
5. **列表接口吞掉 Count/Scan 错误**：`TaskCountAllUserTask`、midjourney 列表、签到统计用 `_ = Count(...).Error`，失败时返回 0，接口仍 200。修签名会波及多个控制器与前端分页语义，单独任务处理。
6. **任务/视频/MJ/Suno 提交路由缺 `ModelRequestRateLimit()`**：文本 `/v1`、`/v1beta`、`/responses` 都挂了，任务类只挂 `TokenAuth()+Distribute()`。限流默认关闭（`ModelRequestRateLimitEnabled=false`），补挂属策略变更且无法在无有效令牌的 router 测试里验证链路，只记录。
7. **内存限流器共用单一过期时间**：`common/rate-limit.go` 的 `Init` 只在首次生效，后构造的限流器沿用 20 分钟过期，配置窗口更长时计数被提前清理、限额被放宽（fail-open）。
8. **前端多选筛选与服务端单值协议不一致**：渠道表的 status/type/group 列过滤器是多选 UI（`faceted-filter.tsx` 按数组管理），但 `channels-table.tsx:165-176` 只取 `[0]` 发给后端，而后端 `parseStatusFilter(c.Query("status"))` 只接受单值。选择两个状态时实际只按第一个过滤。修法要么扩后端为多值，要么把该列改为单选，属产品决策，本轮未改。
9. **其余前端候选未逐条复核**：api-keys 状态筛选与服务端分页不一致、`useTableUrlState` globalFilter 不同步、`/dashboard/users` 缺管理员守卫、`usePayment` 竞态覆盖金额、TOKENS 模式价格展示。前端代理输出未给出可复核的最小路径，本轮不采信、不计入已修复。

### 18.5 覆盖边界

- 腾讯/智谱读取中断修复用构造 `io.Reader` 模拟传输错误；真实 RST、代理超时、`ErrTooLong` 的上游行为未联调。
- 智谱 nil usage 探针走 controller 全链路（含预扣费与消费日志），但只覆盖 `meta` 缺失这一形态；其他返回 nil usage 的渠道未逐一枚举。
- 礼品码与额度缓存探针使用 miniredis；真实 Redis 集群故障切换、主从延迟下的行为未覆盖。
- `Model.Insert` 事务探针注入的是 GORM 回调错误；真实连接中断下的回滚未单独验证（SQLite 上事务语义已覆盖）。
- 前端只改了 `searchRedemptions` 的查询串编码，并跑了对应单测、`bun run lint`（0 error）与 `bun run build`（退出码 0）；未做浏览器端手工回归。

### 18.6 隔离开发环境部署（2026-11-20 14:44）

| 项目 | 结果 |
| --- | --- |
| 构建时 HEAD | `128cf26eabc87ea3c0accddb06a9ae8a4d950ea5`（含第 18 节全部修复与文档提交），工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go`（`_test.go` 不参与二进制编译） |
| 镜像构建 | 仓库内临时 `Dockerfile.round15.tmp`（构建后删除），参数与第 14.5 节相同：各阶段透传 `http_proxy/https_proxy=http://host.docker.internal:7890`、运行阶段 apk 源临时切 `mirrors.aliyun.com` 装完还原，`GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct`。本次直接调用 `docker build`（VCS_REF 取 `git rev-parse HEAD`），未走脚本的 `-dirty` 标注；镜像内源码即该提交 |
| 容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `docker exec ... /new-api --build-info` | `version=v1.1.0`、`commit=128cf26eabc87ea3c0accddb06a9ae8a4d950ea5`、`date=2026-11-20T06:23:50Z`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 6.979s`、`main-log-cleanup in 31ms`，无 panic/fatal |


## 19. 第十六轮：异步任务退款口径、remix 倍率、legacy NULL 状态与关闭补刷（2026-11-20）

延续「继续找真实问题」的审计，本轮先用两条只读审查线（定时任务链路、异步任务链路）列候选，再逐条独立复核：
每个候选先读代码确认路径可达，能修的先写探针（未修复时必须失败），修复后转绿，关键项把修复改回去做反向验证。
19.1 的前四行提交于第 18.6 节部署（`128cf26ea`）之后，不包含在那次镜像里；本节全部 9 个修复通过本轮最终 HEAD 的隔离环境重建核对（见 19.5）。

### 19.1 已确认并修复（9 个提交，全部为独立修复）

| 提交 | 结论 |
| --- | --- |
| `dfebd38b7` | 限流器 P2：`InMemoryRateLimiter.Init` 只在首次生效，后构造的限流器全部沿用首个构造者的过期时间。配置窗口比 20 分钟更长时计数被提前清理，限额被放宽（fail-open）。改为 Init 时取最长过期时间、已启动清理协程时按新窗口重读，`expiration <= 0` 退出。探针：先 20m 再 60m，计数在 20m 后仍保留。 |
| `152e79949` | 统计 P2：`TaskCountAllTasks`/`TaskCountAllUserTask`/`CountAllTasks`/`CountAllUserTask` 用 `_ = query.Count(&total).Error` 吞掉错误，DB 故障时返回 0、接口仍 200；签到统计同样吞掉 HasCheckedInToday/Count/SUM 错误。四个计数函数改 `(int64, error)`，控制器上报失败；签到统计上报查询错误。探针：GORM 回调只让 `*int64` 目的地的聚合查询失败，修复前四个函数返回 0/nil，修复后全部返回错误。 |
| `0f8a09091` | 定时任务 P2：`DataExportInterval` 为 0/负数（或非数字被 Atoi 吞成 0）会让看板刷盘循环变成无休眠紧循环，持续持缓存锁打数据库；`SYNC_FREQUENCY`/`CHANNEL_UPDATE_FREQUENCY` 同理。写库前拒绝非正间隔、读回路径保留当前值、环境变量经 `NormalizePositiveSeconds` 兜底，`CHANNEL_UPDATE_FREQUENCY <= 0` 直接 Fatal。探针：`UpdateOption("DataExportInterval","0")` 报错且不改当前值。 |
| `402d95be8` | 定时任务 P2：日志保留与通知限额清理把 `recover` 放在 goroutine 入口，单轮 panic 会终止整个循环（此后永不清理）。改为每轮 `common.RunMaintenanceTickSafely` 包裹，与既有维护循环同范式。 |
| `2b56037e7` | 计费 P1（任务链路代理第 1 条）：MJ 任务行 `Quota` 被异步失败/超时退款当作退款额（`isRefundableMidjourneyTaskCode` 含 1/21/22，只看 `task.Quota > 0`），而它按 `consumeQuota` 计算、扣费却按归一化后的 code 判定。code 22（排队中）与缺 imageUrl/status 未归一化为 1 的 code 21 没有扣费，却留下整笔可退款金额，失败退款会凭空给钱包和令牌加额度。任务行 Quota 改为与扣费共用 `midjourneySubmitBillingDecision`。探针：controller 全链路真实上游四种响应，反向验证时 22 与未归一化 21 留下 50000。 |
| `6f9f0007b` | 计费 P1（任务链路代理第 2 条）：`ResolveOriginTask` 为 remix 从原任务提取的 OtherRatios（seconds/size）写在 `info.PriceData` 上，但 `RelayTaskSubmit` 第 4 步 `ModelPriceHelperPerCall` 返回全新 PriceData 并整体覆盖，倍率在应用前丢失；sora 等 remix 适配器 `EstimateBilling` 对 remix 返回 nil，没有第二个来源，预扣费退化为基础价。抽出 `priceTaskSubmission`：覆盖前保存携带倍率、覆盖后灌回，适配器估算在后且同名键覆盖。探针：10 秒 1024p 的 sora-2-pro remix 反向验证时只预扣 150000（应为 2500000）。 |
| `45b92db19` | 任务链路 P2（代理第 5 条）：legacy 任务行 `status` 可能为 NULL（扫描后表现为空串），而 `UpdateWithStatus` 只写 `status = ''`，SQL 里 NULL 不匹配空串，CAS 永远输掉：轮询终态、超时清理、本地失败标记都把任务当成「已被其他进程处理」跳过，任务永远无法结算或退款。空串前置状态改为 `status IS NULL OR status = ''`，Task 与 Midjourney 两处同口径。探针：NULL 行以空串为前置状态的 CAS 修复前 `won=false`。 |
| `b0c660a50` | 计费 P1（代理第 4 条）：MJ 提交与 swap_face 的扣费失败此前只留一行 stderr。任务行仍按响应码留下整笔可退款金额，任务随后失败/超时退款给从未扣过费的钱包和令牌凭空加额度；消费日志也照记全额费用，钱包却没有扣减，无法对账。`chargeMidjourneySubmit` 返回扣费是否成功，失败时任务行 Quota 清零；swap_face 的扣费从 defer 提前到任务行落库前，Quota 以实际扣费结果为准；两条路径的扣费失败都按既有约定写进消费日志 `other.settle_error`。探针：注入 `users` 表更新失败，反向验证时提交留 50000、swap_face 留 25000 可退款额度。 |
| `68f8e9ab1` | 定时任务 P3（代理第 2 条的一部分）：perf_metrics 定时循环只落已完成的桶，当前桶要等下一小时；进程关闭（容器滚动重启、发版）时当前桶没有下一次机会，每次重启静默丢掉至多一个刷盘周期的样本。新增 `perfmetrics.FlushAll` 在关闭流程最后一次落盘时刷全部桶。探针：定时路径不落当前桶、关闭路径必须落当前桶。 |

### 19.2 复核后确认但本轮未修

1. **终态 CAS 与结算/退款之间的进程崩溃窗口**（任务代理第 3 条）：轮询先 CAS 提交终态再结算/退款，结算或退款失败会通过 `RevertTaskTerminalTransition` 回滚重试；但进程在两次写之间崩溃时没有恢复路径——重启后行已是终态、不在未完成任务查询里，`UpstreamSucceeded` 标记也来不及落库。彻底修复需要「结算意图」先行落库（如结算状态列/意图日志）和启动对账扫描，属跨链路改造。
2. **quota_data upsert 重试的非幂等性**（定时代理第 4 条）：`SaveQuotaDataCache` 失败保留条目重试，而 upsert 是 SQL 层加法；若语句已在数据库提交、只是返回错误（连接中断、超时丢应答），下一次重试会重复累加。根治需要每次刷盘带幂等键（批次表或去重列），改动跨表结构。
3. **关闭时 `SaveQuotaDataCache` 无超时**（定时代理第 1 条）：优雅关闭路径同步执行最后一次刷盘，DB 不可用时会把关闭挂住，直到外部（docker stop/SIGKILL）强杀——而强杀同样丢掉缓存。加超时只能让进程更早退出并留下显式错误日志，不能保证数据落库，属运维取舍，本轮只记录。
4. **gopool 异步性能样本未排空**（定时代理第 2 条的剩余部分）：relay 错误路径的 `perfmetrics.CaptureRelaySample` 经 `gopool.Go` 异步记录，`gopool` 无等待接口；关闭时已调度但未执行的样本仍可能丢失。修复后 `FlushAll` 只覆盖已进入热桶的样本，未覆盖该窗口。

### 19.3 验证记录（2026-11-20）

| 命令 | 结果 |
| --- | --- |
| `go test ./controller -run 'TestMidjourneySubmitTaskRowQuotaMatchesChargeDecision\|TestMidjourneySubmitClearsRefundableQuotaWhenDebitFails\|TestSwapFaceTaskRowQuotaMatchesChargeDecision' -count=1` | 通过；把任务行 Quota 改回按 consumeQuota/响应码计算后，code 22 与未归一化 21 留下 50000、扣费失败提交留 50000、swap_face 留 25000 |
| `go test ./relay -run TestPriceTaskSubmissionKeepsRemixCarriedRatios -count=1` | 通过；去掉携带倍率灌回后得到 150000（期望 2500000） |
| `go test ./model -run 'TestUpdateWithStatusWinsOnLegacyNullStatusRow\|TestMidjourneyUpdateWithStatusWinsOnLegacyNullStatusRow' -count=1` | 通过；修复前两个用例 `won=false`、状态未更新 |
| `go test ./pkg/perf_metrics -count=1` | 通过；把 `FlushAll` 换成只刷已完成桶后用例失败（当前桶未落盘） |
| `go test ./model ./service -count=1` | 通过（首次因共享 go-build cache 与其他会话并发构建而报缺包，重跑通过） |
| `go build ./...` | 通过 |

### 19.4 覆盖边界

- 本轮探针都跑 SQLite（controller 用例还经过真实 HTTP 上游与 GORM 回调注入）；MySQL/PostgreSQL 上的 `ON CONFLICT`、NULL 比较与 CAS 行数语义未在真实实例上复测（NULL 与空串的 SQL 语义三库一致，属推断）。
- MJ 探针使用 `mj_imagine`/`swap_face` 默认价格；真实渠道的异步退款链路（`RefundMidjourneyTaskQuota`）由既有单测覆盖语义，未在隔离环境跑一遍完整失败退款。
- remix 探针只覆盖 sora 的 `EstimateBilling=nil` 形态；其他适配器的 remix/continuation 倍率来源未逐一枚举。
- perf/metrics 与关闭路径只验证到最后一次刷盘调用，未在真实容器里做 SIGTERM 重启对比。

### 19.5 隔离开发环境部署（2026-11-20 19:35）

| 项目 | 结果 |
| --- | --- |
| 构建时 HEAD | `7dd6d1ade4cbe8096ea0edac714433394cf426a9`（含第 19.1 节全部 9 个修复与两笔文档提交），工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go`（`_test.go` 不参与二进制编译） |
| 镜像构建 | 直接 `docker build`（VCS_REF 取 `git rev-parse HEAD`，避免 `build-docker-local.sh` 因其他会话的未跟踪文件标注 `-dirty`），参数与第 18.6 节相同：透传 `http_proxy/https_proxy=http://host.docker.internal:7890`、`GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct`；镜像内源码即该提交 |
| 容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `docker exec ... /new-api --build-info` | `version=v1.1.0`、`commit=7dd6d1ade4cbe8096ea0edac714433394cf426a9`、`date=2026-11-20T11:26:38Z`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 10.501s`、`main-log-cleanup in 2ms`，无 panic/fatal |
| 后续提交 | 记录本节部署的文档提交（`357a3291a`）在镜像之后，仅改 `docs/`；容器内二进制对应的代码与最终 HEAD 一致 |

## 20. 第十七轮：令牌列表计数、MJ 行落库失败退款、令牌缓存顺序与删除自身保护（2026-11-20）

用户再次提出「本项目还有其他问题吗」后继续审计。本轮先做一遍吞错与缓存顺序的横向排查（`_ = ...Error`、
`，_ := model.*`、`gopool.Go` 与写库的先后），再对每条候选读代码确认可达，写探针验证（未修复时失败）、
修复后转绿，关键项做反向验证。

### 20.1 已确认并修复（4 个提交）

| 提交 | 结论 |
| --- | --- |
| `34d75af02` | 一致性 P2：`GetAllTokens` 用 `total, _ := model.CountUserTokens(userId)` 吞掉计数错误，DB 故障时接口仍 `success=true`、`total=0`，前端把用户令牌列表显示成空，而取数查询可能已正常返回若干行。改为把错误交给 `ApiError`。探针：只让 tokens 表的聚合查询失败，修复前 `success=true`。 |
| `df670b296` | 计费 P1：提交与 swap_face 路径先扣费、后写任务行。任务行写入失败时接口返回 `insert_midjourney_task_failed`，但异步失败/超时退款只按任务行执行，这笔已扣费用没有任何回退入口——用户为一条不存在的任务付了全款。写入失败时用 `RefundMidjourneyTaskQuota` 按内存中的任务信息同步退还（钱包与令牌两层），留退款日志。探针：注入 `midjourneys` 表写入失败，反向验证时钱包净扣 50000。 |
| `8db392f53` | 缓存 P1：`IncreaseTokenQuota`/`DecreaseTokenQuota` 与已修复的用户额度函数同构——先异步改 Redis 缓存、再写数据库，写库失败时缓存不回滚。增加路径多出一笔永不落库的额度，令牌据此可继续超额消费；扣减路径反向让令牌被误判额度不足。改为先写库、成功后异步调整缓存；批量更新模式（落库延迟）仍在提交批量记录时立即调整。探针（miniredis）：注入 tokens 表更新失败，修复前缓存 1000→1100/900。 |
| `20ac785c7` | 认证 P1：`DeleteSelf` 用 `user, _ := model.GetUserById` 吞掉读取错误。`GetUserById` 出错时返回零值用户（`Role` 为空），root 角色检查被当成普通用户直接放行，随后执行不可逆删除——一次数据库读抖动就能删掉 root 账号。读不到角色必须中止。探针：注入 users 表读取失败，反向验证时删除照常执行。 |

### 20.2 复核后确认但本轮未修

1. **Creem 支付创建订单的用户读取**（`controller/topup_creem.go:100`）：`user, _ := model.GetUserById` 失败时用零值用户生成订单引用；订单本身仍挂在正确 `userId` 上，引用串含时间戳与随机后缀不会碰撞，后果限于可读性，未改。
2. **邀请码解析失败注册继续**（`controller/user.go:248`、`oauth.go`、`github.go`、`linuxdo.go`）：`GetUserIdByAffCode` 出错时 `inviterId=0`，注册成功但不绑定邀请人。属记录偏差，不影响资金链，未改。
3. **`GetUserSetting`/`GetUserGroup` 吞错点**（`controller/model.go:229`、`controller/subscription.go:43`、`controller/group.go:30` 等）：读失败时按零值继续，当前用途均 fail-closed（缺配置时隐藏未定价模型/默认分组），未改。
4. **MJ 退款失败不回退终态**：通用任务路径在退款失败时用 `RevertTaskTerminalTransition` 把任务退回轮询池重试，MJ 的 `markMidjourneyTaskPollingFailure`、通知与轮询路径只调用 `RefundMidjourneyTaskQuota`（内部仅记日志）。退款写库失败时任务已是终态，下一轮不再选中，退款永久丢失。需要 MJ 侧的快照回退机制（与 Task 同构），改动跨 model 与两条 MJ 路径，本轮只记录。

### 20.3 验证记录（2026-11-20）

| 命令 | 结果 |
| --- | --- |
| `go test ./controller -run TestGetAllTokensPropagatesCountError -count=1` | 通过；反向验证时接口 `success=true` |
| `go test ./controller -run TestMidjourneySubmitRefundsWhenTaskInsertFails -count=1` | 通过；反向验证时钱包净扣 50000（期望 0） |
| `go test ./model -run 'TestIncreaseTokenQuota\|TestDecreaseTokenQuota' -count=1` | 通过；修复前缓存 1100 / 900（期望 1000） |
| `go test ./controller -run TestDeleteSelfAbortsWhenRoleReadFails -count=1` | 通过；反向验证时删除照常执行 |
| `go test ./controller ./model ./service ./relay ./relay/common ./relay/helper ./relay/channel/... ./pkg/perf_metrics -count=1` | 全部 ok（见 20.5 部署前最后一次全量结果） |
| `go build ./...`、`go vet ./relay ./model ./controller ./pkg/perf_metrics` | 退出码 0 |

### 20.4 覆盖边界

- 令牌缓存顺序探针跑 miniredis，真实 Redis 集群故障切换、主从延迟下的行为未覆盖。
- `DeleteSelf` 与令牌列表用例注入的是 GORM 回调错误；真实连接中断下的行为未单独验证。
- MJ 落库失败退款探针只覆盖主提交路径，swap_face 的同类分支由同一 helper 处理，未单独跑探针。

### 20.5 隔离开发环境部署（2026-11-20 21:58）

| 项目 | 结果 |
| --- | --- |
| 构建时 HEAD | `f86ed301824c10e4745b3edf76da4f492e1c523c`（含第 20.1 节全部 4 个修复与第 20 节文档提交），工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go`（`_test.go` 不参与二进制编译） |
| 镜像构建 | 直接 `docker build`（VCS_REF 取 `git rev-parse HEAD`），参数与第 19.5 节相同；镜像标签 `org.opencontainers.image.revision` 与 HEAD 一致 |
| 容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `docker exec ... /new-api --build-info` | `version=v1.1.0`、`commit=f86ed301824c10e4745b3edf76da4f492e1c523c`、`date=2026-11-20T13:45:59Z`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200（迁移进行中时端口尚未监听，首次探测得到空响应；迁移完成后复测 200） |
| 迁移日志 | `database migration finished: main in 1m19.048s`、`main-log-cleanup in 636ms`，无 panic/fatal |
| 全量目标测试（部署前最后一次） | `go test ./controller ./model ./service ./relay ./relay/common ./relay/helper ./relay/channel/... ./pkg/perf_metrics -count=1` 退出码 0，全部 ok（controller 40s、model 27s、service 39s、relay 22s） |
| 后续提交 | 记录本节部署的文档提交（`539141f43`）在镜像之后，仅改 `docs/`；容器内二进制对应的代码与最终 HEAD 一致 |

## 21. 第十八轮复扫：未发现新增确认缺陷（2026-11-20）

用户再次询问「本项目还有其他问题吗」后，按第 20 节修复的缺陷类别做了一轮横向排查。逐项阅读代码路径后，
本轮没有发现新的可复现缺陷，也不为凑数改动代码。排查记录如下：

| 排查类别 | 结论 |
| --- | --- |
| 分页计数吞错 | controller 中其余 `SetTotal` 的来源（用户、充值、兑换码、任务、日志、模型元数据）都来自 `(items, total, err)` 三元返回并在 err 时 `ApiError`；`GetAllTokens` 已在 `34d75af02` 修复。 |
| 鉴权顺序 | `TokenAuth` 先 `ValidateUserToken`（状态/过期/余额）再取用户缓存、分组与模型白名单；`TokenAuthReadOnly` 有意忽略状态与余额但保留 IP 白名单，符合只读接口语义。 |
| 订阅预扣 | `PreConsumeUserSubscription` 在事务内 `forUpdate` 锁行后才判断额度；差额结算有 requestId 级记录处理重复请求与跨周期。 |
| 转换包装器 | `StreamResponseOpenAI2Claude`、`ResponseOpenAI2Gemini` 等 `_` 包装是文档化的 legacy 入口，relay handler 均走 `WithError` 版本并向上报错。 |
| MJ 图片代理 | `RelayMidjourneyImage` 按认证用户作用域查询任务，再走路由快照代理，未发现越权读取。 |
| 缓存写序 | model 包内剩余 `gopool` 缓存写均为读后回填（§18.4 第 1、4 条已记录）或 DB 成功后的增量调整（第 20 节修复），未再发现「缓存先于 DB」的钱路径。 |
| RowsAffected 判定 | 逐个检查 `RowsAffected == 0` 的判定点：仅在值必然变化的 CAS/守卫或查询场景使用；礼品码、订阅预扣处已有显式注释说明冲突与客户端计数语义。 |
| 动态 ORDER BY | 渠道排序经 `channelSortColumns` 白名单映射；其余 `Order(...)` 均为常量子句。 |

未修项沿用第 20.2 节（Creem 支付创建订单的用户读取、邀请码解析失败、MJ 退款失败不回退终态等），本轮无改动。

### 21.1 验证记录

| 命令 | 结果 |
| --- | --- |
| `git status --short --branch` | 仅其他会话的未跟踪 `setting/sensitive_test.go`；本轮无代码改动 |
| 隔离开发环境 | 容器仍为第 20.5 节构建（HEAD 代码部分未变化，仅新增文档提交） |

## 22. 第十九轮：把已确认未修项落地（2026-11-21）

用户提出「能优化的都优化好」后，本轮从第 2.8、18.4、19.2、20.2 节挂账的条目里挑出可以用代码路径与运行探针
证实、且改动范围可控的项逐条修复：每条先写探针（未修复时必须失败），修复后转绿，关键项把修复改回去做反向验证，
独立提交。不能安全落地的设计级问题保留并写明原因（22.2）。

### 22.1 已确认并修复（10 个提交）

| 提交 | 结论 |
| --- | --- |
| `526525584` | 认证 P2：`UniversalVerify` 查询用户的 2FA 状态失败时按「未启用」继续，只凭密码即可通过二次验证；passkey 查询中除 `ErrPasskeyNotFound` 之外的错误同样被当成「没绑定」。改为先检查两次查询的错误，非 NotFound 一律让验证失败。探针：注入 two_fa / passkey 查询失败，修复前验证通过。 |
| `cf733941a` | 支付 P2（20.2 #1）：Creem 创建支付订单时 `user, _ := model.GetUserById` 吞掉读取错误，用零值用户生成订单引用并继续请求支付接口。读取失败改为早退并返回明确错误。探针：注入 users 表读取失败，修复前仍生成订单。 |
| `5940742e6` | 一致性 P2（20.2 #2）：四条注册路径（密码注册、OAuth、GitHub、LinuxDO）在邀请码查询失败时按 `inviterId=0` 继续，注册成功但不绑定邀请人，双方奖励永久丢失且无补发入口；github/linuxdo 的 `affCode.(string)` 未用 comma-ok，类型不符会 panic。新增 `model.ResolveInviterIdByAffCode`：空码与未知码按「不带邀请人」处理，真实查询故障返回错误，四条路径据此让注册明确失败。探针：GORM `After("gorm:query")` 回调按 aff_code 参数值注入失败（`Before` 阶段 `Statement.Vars` 为空），断言注册失败且不留账号。 |
| `25e53230c` | 运维 P2（19.2 #3）：优雅关闭的最后一次看板落盘同步执行且无超时，数据库不可用时关闭被挂住，直到外部 `docker stop` 强杀；强杀同样丢缓存。落盘改走 `SaveQuotaDataCacheWithContext`，关闭时取 30s 且不超过 `SHUTDOWN_TIMEOUT` 的上限，超时后留下「剩余条目待下次启动重试」的记录。 |
| `31f4d6d90` | 运维 P2（19.2 #4）：relay 错误路径的性能样本经 `gopool.Go` 异步记录，`gopool` 没有等待接口，关闭时已调度未执行的样本丢失。新增 `perfmetrics.BeginPendingSample/WaitPending`：三个采样入口包住异步任务，关闭时最多等 10s 排空后再 `FlushAll`。 |
| `948a1ea4b` | 计费 P1（20.2 #4）：MJ 超时清扫、轮询与通知先把任务 CAS 成终态、再退款；退款写库失败时任务已不在未完成查询范围，退款永久丢失。`RefundMidjourneyTaskQuota` 改为返回资金侧是否成功，失败时按终态 CAS 回退到操作前快照（`MidjourneySnapshot`/`RestoreSnapshot`，与 Task 的 `RevertTaskTerminalTransition` 同构），`BillingRetryCount` 记入 private_data 且上限 5，超限保留终态并告警。探针：注入 users 表更新失败，断言状态回退 IN_PROGRESS、重试计数 1（反向验证时状态停在 FAILURE）。 |
| `f65e6df38` | 一致性 P2（19.2 #2）：`quota_data` 刷盘是 SQL 层加法，写请求已在数据库提交、客户端只收到错误时，条目留在缓存被再次提交，同一笔用量重复累加。每次刷盘把缓存整体摘成带唯一批次号的批次，批次号行与全部桶增量同一事务提交；重试时批次号已存在即跳过累加，新用量进入新批次。批号行保留 7 天并按小时清理，`QuotaDataFlushBatch` 加入启动迁移。探针：同一批提交两次只累加一次（反向验证时 Count=2）；事务中途失败整体回滚、重试只应用一次；失败窗口内的新用量与旧批次分别累加。 |
| `510453cc6` | 计费 P1（18.4 #1）：`GetTokenById`/`GetTokenByKey` 读库后异步整对象回写令牌缓存，与结算链路 `HINCRBY` 交错时把已扣额度写回复活，缓存在 TTL 内放行超额消费；`SelectUpdate` 等携带陈旧余额的路径同样污染缓存。回填改为整对象写入跳过 `RemainQuota`/`UsedQuota`、缺失时用快照 HSETNX 建基数；残缺哈希（增量命令在键过期后重建）先整体删除再重建；整段在一个 MULTI/EXEC 内完成。管理端显式修改剩余额度走独立的整值覆盖（`cacheOverwriteToken`）。探针（miniredis）：结算扣减后回填旧快照缓存保留 700（反向验证 1000）；残缺哈希回填重建为 800（反向验证保留 -500）；显式额度变更覆盖缓存。 |
| `3ac7cd640` | 一致性 P2（18.4 #2）：`EditChannelByTag` 先提交 channels 的 models/group，再逐个渠道在各自事务里重建 ability 行；第二步失败时新分组已落库而路由表还是旧值，新分组找不到渠道、旧分组仍能选中。渠道字段更新、ability 重建与受影响渠道的读取放进同一事务，缓存刷新移到提交之后。探针：注入 abilities 插入失败，断言渠道与 ability 行一起回滚（反向验证时 models 已变成新值）。 |
| `1b914c884` | 并发 P2（18.4 #3）：`UpdateChannelStatus` 的读-改-写只在进程内 per-channel 锁里；多副本各自读出同一份 `channel_info` 再整对象覆盖写，后写者抹掉另一副本刚写入的其他 key 禁用状态。读取移进写事务并加 `FOR UPDATE`（SQLite 由事务写锁兜底，沿用 `forUpdate` 约定）。探针（真实 PostgreSQL）：另一事务先禁用 key 0 并持有行锁，本进程再禁用 key 1，断言 key 0 状态保留且渠道整体禁用（反向验证时 key 0 状态丢失）。该提交同时把并发计费探针的注入改到同一事务连接——状态更新进入事务后，另开连接会与持锁事务互等（曾把整包拖到 10 分钟超时）。 |

### 22.2 复核后确认但本轮未修

1. **终态 CAS 与结算/退款之间的进程崩溃窗口**（19.2 #1）：轮询先 CAS 提交终态再结算/退款，失败会回退重试；进程在两次写之间崩溃时没有恢复路径——重启后行已是终态、不在未完成查询里。彻底修复需要「结算意图」先行落库并做启动对账，而重试语义必须对结算本身幂等（重复结算会二次调整余额）。这是跨任务/资金两条链路的改造，本轮不具备可验证的幂等结算设计，未动。
2. **用户额度缓存回填与充值删缓存的竞态**（2.8 第 2 项）：`GetUserCache` miss 后的异步回填用 HSETNX 播种 `Quota`；充值提交后 `InvalidateUserQuotaAfterRecharge` 删缓存若发生在回填之前，旧快照会把充值前的余额重建出来，最长 TTL（60 秒）内余额显示偏旧。需要给这个字段加与 `schema_version` 同思路的世代栅栏（失效时写墓碑版本、回填写入按版本判定），改动跨 `model/cache.go`、充值/兑换/礼品码全部调用点与用户缓存写入。现状影响是 fail-closed（预扣的余额守卫在 SQL 层按数据库判定，不会造成资金损失），只是短时误拒与显示偏差。
3. **`GetUserGroup`/`GetUsernameById`/`GetUserSetting` 异步回填无版本保护**（18.4 #4）：读库后异步 `HSET` 旧值，可能覆盖刚提交的分组/设置变更，最长 TTL 内按旧分组路由计费。与第 2 项同源，需要对三个字段各自做版本化条件写入，且读取侧要多带 `schema_version` 列，本轮未做。
4. **任务类路由缺 `ModelRequestRateLimit()`**（18.4 #6）：补挂属策略变更，默认关闭时无行为差异，开启后会影响现有调用方，无法在无有效令牌的 router 测试里验证链路，保持现状。
5. **前端渠道表多选筛选与服务端单值协议不一致**（18.4 #8）：把该列改为单选还是扩后端为多值属产品决策，未改。
6. **其余前端候选**（18.4 #9）：api-keys 筛选与服务端分页、`useTableUrlState` globalFilter、`/dashboard/users` 管理员守卫、`usePayment` 竞态、TOKENS 模式价格展示，仍未逐条复核，不采信、不计入已修复。

### 22.3 验证记录（2026-11-21）

| 命令 | 结果 |
| --- | --- |
| `go test ./controller -run TestUniversalVerifyReportsVerificationLookupErrors -count=1` | 通过；反向验证时密码即可通过二次验证 |
| `go test ./controller -run TestCreemRequestPayAbortsWhenUserReadFails -count=1` | 通过；反向验证时仍生成订单并调用支付接口 |
| `go test ./controller -run TestRegisterAbortsWhenAffiliateLookupFails -count=1` | 通过；反向验证时注册成功且未绑定邀请人 |
| `go test ./controller -run TestMidjourneyPollingFailureRevertsWhenRefundFails -count=1` | 通过；反向验证时状态停在 FAILURE（期望 IN_PROGRESS） |
| `go test ./model -run 'TestMidjourneyRestoreSnapshotCAS\|TestUpdateWithStatusWinsOnLegacyNullStatusRow' -count=1` | 通过 |
| `go test ./model -run 'TestQuotaDataFlushBatchAppliesExactlyOnce\|TestSaveQuotaDataCacheRetriesFailedBatchOnce\|TestSaveQuotaDataCacheSeparatesRetryFromNewIncrements' -count=1` | 通过；去掉批次号判定后 Count 期望 1 实际 2 |
| `NEW_API_POSTGRES_TEST_DSN=... go test ./model -run TestQuotaDataFlushBatchOnPostgres -count=1` | 通过（真实 PostgreSQL 15，独立 schema） |
| `go test ./model -run TestTokenCache -count=1` | 5 个用例通过；回填保护与残缺重建按上文反向验证 |
| `go test ./model -run TestEditChannelByTagRollsBackChannelWhenAbilitiesFail -count=1` | 通过；把渠道更新移回事务外后 models 不回滚 |
| `NEW_API_POSTGRES_TEST_DSN=... go test ./model -run TestUpdateChannelStatusWaitsForRowLockOnPostgres -count=1` | 通过；去掉 `forUpdate` 后 key 0 禁用状态丢失 |
| `go test ./model ./controller ./service -count=1` | 全部 ok（model 14s、controller 38s、service 37s） |
| `go build ./...` | 退出码 0 |

### 22.4 覆盖边界

- 本轮没有可用的 MySQL 实例（此前使用的 `na-audit-mysql2` 已不在本机运行），`quota_data_flush_batches` 的 `ON DUPLICATE KEY`/`INSERT IGNORE` 零行影响语义未在真实 MySQL 上复测；SQLite 与 PostgreSQL 15 已实测。
- 行锁探针只在 PostgreSQL 上验证等待行为；SQLite 依赖事务写锁，未做多连接并发压测；MySQL 的 `FOR UPDATE` 属同一语法，未实测。
- 令牌缓存探针跑 miniredis，真实 Redis 集群故障切换、主从延迟下的行为未覆盖；`MULTI/EXEC` 里包含 `EVAL` 的原子性由 miniredis 与单实例语义覆盖，未做真实集群验证。
- MJ 退款回退探针覆盖超时清扫路径与轮询路径的同一 helper；通知路径（`RelayMidjourneyNotify`）由同一函数处理，未单独跑端到端上游回调。
- 隔离环境的服务健康与实际失败退款链路未在容器内重放。

### 22.5 隔离开发环境部署（2026-11-21 02:30）

| 项目 | 结果 |
| --- | --- |
| 构建时 HEAD | `1b914c88465b72542a0d81060e2ee6d7ff5bab3f`（含第 22.1 节全部 10 个修复），工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go`（`_test.go` 不参与二进制编译） |
| 镜像构建 | 仓库内临时 `Dockerfile.round19.tmp`（构建后删除），参数与第 14.5 节相同：各阶段透传 `http_proxy/https_proxy=http://host.docker.internal:7890`、运行阶段 apk 源临时切 `mirrors.aliyun.com` 装完还原，`GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct`。直接 `docker build`（VCS_REF 取 `git rev-parse HEAD`，避免脚本因其他会话的未跟踪文件标注 `-dirty`）；镜像 `org.opencontainers.image.revision` 与 HEAD 一致 |
| 容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `docker exec ... /new-api --build-info` | `version=v1.1.0`、`commit=1b914c88465b72542a0d81060e2ee6d7ff5bab3f`、`date=2026-11-20T18:25:49Z`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 2.238s`、`main-log-cleanup in 3ms`，无 panic/fatal |
| 新表 | 隔离 PostgreSQL 上 `quota_data_flush_batches` 已建出：`id varchar(64)` 主键、`idx_qdfb_created_at` 普通索引，与模型声明一致 |
| 部署前全量验证 | `go test ./controller ./model ./service ./relay ./relay/common ./relay/helper ./relay/channel/... ./pkg/perf_metrics ./common -count=1` 退出码 0，全部 ok（controller 31s、model 20s、service 33s、relay 17s、helper 23s）；`go build ./...` 退出码 0；`go vet ./model ./controller ./service ./common ./constant` 退出码 0 |
| 后续提交 | 记录本节部署的文档提交在镜像之后，仅改 `docs/`；容器内二进制对应的代码与最终 HEAD 一致 |

### 22.6 复扫追加修复（自审本轮新代码）

用户再次询问「本项目还有其他问题吗」后，先对本轮新增代码做了一遍自审。发现并修复一处越界更新：

| 提交 | 结论 |
| --- | --- |
| `d77fcffbe` | 数据 P0（本轮引入）：`Midjourney.RestoreSnapshot` 的 UPDATE 只带 `status` 条件、没有按主键限定（`DB.Model(&Midjourney{})` 上 Id 为零值，GORM 不会补 id 条件）。退款失败回退终态时会把所有处于同一终态的 MJ 任务一并改写为快照值，覆盖其他任务的 progress / start_time / fail_reason / private_data（含重试计数），一次资金抖动即可破坏整批任务；CAS 还会因为命中多行而把「已被其他进程改写」误判为成功。Task 的 `RestoreSnapshot` 早已是 `id = ? AND status = ?`。修复：按 `id` 限定。探针新增同状态第二条任务，断言回退后其 progress 仍为 70%；反向验证（去掉 id 条件）时该行被改成 40%，且以错误 fromStatus 的回退被误判为成功。 |

同时复核了本轮其余新增写入：`UpdateChannelStatus`、`EditChannelByTag`、令牌缓存写入、看板批次写入均按主键或唯一键限定；`model` 中其余 `Updates(map)` 调用点逐一检查，均带 id、唯一键或业务范围条件。

验证：`go test ./model -run TestMidjourneyRestoreSnapshotCAS -count=1` 通过（反向验证失败如上）；`go test ./model` 与 `go test ./controller ./service -count=1` 全部 ok。该提交晚于第 22.5 节的镜像，容器内二进制不含此修复，下一次重建镜像时生效。

### 22.7 隔离开发环境重建（2026-11-21 09:51，含 22.6 修复）

| 项目 | 结果 |
| --- | --- |
| 构建时 HEAD | `35a9070f50be9cc2ae58eb2cfaaa79911ebbbbf3`（含 `d77fcffbe` 与两笔文档提交），工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go` |
| 镜像构建 | 临时 `Dockerfile.round19b.tmp`（构建后删除），参数与 22.5 节相同；镜像 `org.opencontainers.image.revision` 与 HEAD 一致 |
| 容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `docker exec ... /new-api --build-info` | `commit=35a9070f50be9cc2ae58eb2cfaaa79911ebbbbf3`、`date=2026-11-21T01:43:09Z`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 9.213s`、`main-log-cleanup in 5ms`，无 panic/fatal |

## 23.第二十轮：全部优化收口与最终镜像（2026-11-21）

用户要求「全部优化好」。本轮继续处理第22节之后新收到的审查结论（Claude安全子代理、Codex资金/中继 worker），并复核自己上一轮的额度泛化改动。所有修复均带可回归探针与反向验证；每条独立提交。

### 23.1本轮修复（按提交顺序）

|提交 |结论与探针 |
| --- | --- |
| `8c6a3c997` | MJ退款按「钱包 /令牌」组成幂等：`QuotaRefundRecord(scope, ref_id, component)`与额度更新同事务，判定用随机 `AttemptToken`回读而不是影响行数（MySQL `CLIENT_FOUND_ROWS`下重复行会报1行影响）。lost-ack重试只补做未完成层。 |
| `505ea37ed` |看板刷盘批次去重同样改为写入令牌回读；`pendingQuotaDataFlushes`快照与新用量分离。 |
| `7aa2b73cf` |兑换码在目标用户行缺失时 `RowsAffected==0`显式失败并回滚，不再把「没入账」记成成功。 |
| `b455e6419` | `RefundUserQuotaOnce`/`RefundTokenQuotaOnce`泛化为有符号的 `ApplyUserQuotaDeltaOnce`/`ApplyTokenQuotaDeltaOnce`，component由调用方指定；钱包 SQL按符号取绝对值，避免负 delta拼进 `quota + ?`变成扣款。 |
| `d07f328db` |订阅限购「计数 ->插入」前用 `forUpdate`锁用户行，并行订单回调不再各自读到未满额。真实 PostgreSQL探针：第二事务必须阻塞，提交后返回限额错误，最终一行订阅；去掉锁后探针按预期失败。 |
| `653e2a8e4` | Task异步结算/退款接入幂等增量（组成 `refund`、`settle:<预扣>:<实际>`），新增 `ApplySubscriptionDeltaOnce`。令牌层失败改为返回 error：重试只补失败层；令牌失败时不回写任务额度，避免重试算出 delta=0；结算/退款日志只在资金层本次真正动账时记录。 |
| `531e9fa27` |充值入账抽出 `creditUserQuotaForTopUp`统一检查 `RowsAffected`，易支付/管理端/Stripe/Waffo/Waffo Pancake五条路径接入；目标行缺失回滚订单，回调返回失败并保留待处理。（勘误：本节原记载「六条路径含 Creem」与提交实际 diff不符，Creem在该提交中未接入，由 `5e42c4b28`补齐。） |
| `d90212012` |新增 `PostConsumeQuotaGuarded`：钱包/订阅在 SQL层判定余额，令牌层失败回滚资金层；MJ提交与换脸两处固定价扣费改用它。探针覆盖两笔80/余额100的第二笔被拒、令牌写失败与令牌不足时钱包完整回滚。 |
| `503944eeb` |预扣资金失败且令牌回滚失败、以及结算令牌调整失败，除 stderr外都落一条带 requestId的持久化 error日志；移除落库后探针按预期失败。 |
| `85b92c905` |待回滚订阅读扣改用 `PostConsumeUserSubscriptionDeltaForRequest`，跨周期退款不再冲减新周期用量；同周期仍正常退回。 |
| `a5d6875d6` | `GetModelRegion`改为逗号-ok取值，`{"default":123}`类坏配置不再 panic；`validateChannel`在配置层拒绝非字符串地区值。去掉逗号-ok后用例按预期 panic。 |
| `5d0b2ea16` |邮箱绑定路由挂 `middleware.UserAuth()`；密码账户必须再次提交当前密码（bcrypt校验），OAuth无密码账户保持仅会话放行。web/default与 classic绑定弹窗增加密码输入。探针覆盖缺密码、错密码、正确密码与 OAuth账户四种路径；关闭校验后新探针按预期失败。 |
| `11957d56a` | OpenAI流格式转换失败不再静默成功：数据帧错误另存并优先返回，末帧 `sendStreamData`失败返回502。末帧非 JSON探针在恢复 `_ =`后按预期失败。 |
| `edf7acee0` | models/vendors建唯一索引前合并同名未删除行（保留 id最大的一行，其余软删除），避免升级时 UNIQUE失败导致启动失败。去掉合并步骤后按预期报 `UNIQUE constraint failed`。 |
| `6e63e551f` | `/oauth/wechat/bind`补挂 `UserAuth`；Telegram绑定是浏览器跳转，继续依赖会话内 state校验。 |
| `46b494f59` |补齐 MJ任务插入失败用例的 `QuotaRefundRecord`迁移，退款去重表缺失时该用例不再假红。 |
| `b5d54149a` | `IsOidcIdAlreadyTaken`改用 `Unscoped`，与其他身份检查一致；软删除账户的 OIDC ID不再被重新认领。恢复 scoped查询后探针按预期失败。 |

### 23.2反向验证汇总

|探针 |反向扰动 |结果 |
| --- | --- | --- |
|订阅限购 PG并发 |去掉用户行锁 |第二事务立即成功，探针失败 |
| Task退款/结算幂等 |去重判定恒为「赢」 |退款余额1600而非800 |
|充值目标行缺失 |去掉 RowsAffected守卫 |订单被写成成功，探针失败 |
| MJ守卫扣费 |改回无守卫扣减并去掉回滚 |余额 -60；两条回滚探针同时失败 |
|结算/回滚持久化日志 |移除 `RecordLog` / `recordRefundFailure` | `record not found`，探针失败 |
|待回滚订阅读扣 |改回不带 requestId |跨周期用量被冲减 |
|顶点地区类型安全 |恢复 `.(string)` |用例 panic |
|邮箱绑定再认证 |关闭密码校验 |缺密码也能绑定，探针失败 |
|流末帧转换 |恢复 `_ = sendStreamData` |请求按成功返回，探针失败 |
|迁移去重 |去掉合并步骤 | `UNIQUE constraint failed` |
| OIDC身份占用 |改回 scoped查询 |软删除账户身份不被占用，探针失败 |

### 23.3验证记录（2026-11-21）

|命令 |结果 |
| --- | --- |
| `go test ./model ./service ./controller ./relay/common ./relay/helper ./relay/channel/openai ./relay/channel/vertex ./router -count=1` |全部 ok（controller18.7s、service23.6s、model11.1s） |
| `go test ./relay/channel/openai -count=1`、`go test ./controller -run 'TestEmailBind' -count=1` | ok |
| `go build ./...` |退出码0 |
| `go vet ./controller ./model ./service ./relay ./relay/common ./relay/helper ./relay/channel/openai ./relay/channel/vertex ./router ./common` |退出码0 |
| `cd web/default && bun run typecheck` |退出码0 |
| `cd web/default && bun run lint` |0 errors，22条既有 warning（均不在本轮改动文件） |
| `cd web/default && bun run build` |构建成功，Safari兼容性检查通过 |
| PostgreSQL三库语义 | `NEW_API_POSTGRES_TEST_DSN`指向隔离实例 `newapi_test_pg1/2`的订阅限购探针通过；MySQL未在本轮重跑（本轮无 MySQL专属改动） |

### 23.4本轮未修（已确认，留待后续）

-用户/令牌缓存 `DEL`后异步回填可能复活旧快照：需要独立版本键 + Lua原子栅栏（捕获、校验、写入），改动面大，本轮未做。
- `BillingSession.Settle`令牌失败仍标记 settled（资金已提交无法回滚）：已改为持久化错误日志，自动补偿需要跨表事务或重试队列。
-订阅增量本身非幂等（只有 requestId跨周期守卫）：lost-ack重试仍可能重复应用；统一去重需要把订阅更新纳入增量账本。
-标准 OAuth回调与 Telegram绑定是浏览器跳转，无法附加 `New-Api-User`；再认证依赖 IdP与 state，未改。
-2FA初始化/启用、Passkey首绑仍只校验会话；需要前端增加密码/step-up输入，未做。
-登录 CSRF与 GET登出/state写会话：未加来源校验；启用 Turnstile可拦住登录，但默认关闭。
- SSE前缀判定只窥视512字节，异常长空白 prelude属未覆盖边界。
-关闭流程轮询协程停止信号、`LogQuotaData` gopool排空未做。

### 23.5隔离开发环境部署（2026-11-21 18:16）

|项目 |结果 |
| --- | --- |
|构建时 HEAD | `b5d54149ad75d168739bf7a36e54a9c18342e83d`，工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go` |
|镜像 |直接 `docker build`，`VCS_REF`显式取 `git rev-parse HEAD`（不走脚本，避免未跟踪文件标注 `-dirty`）；`org.opencontainers.image.revision`与 HEAD一致；`GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct`，构建阶段经 `host.docker.internal:7890`代理 |
|容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `--build-info` | `commit=b5d54149ad75d168739bf7a36e54a9c18342e83d`、`date=2026-11-21T10:11:37Z`，与 HEAD一致 |
|容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
|迁移日志 | `database migration finished: main in 2.959s`、`main-log-cleanup in 3ms`，无 panic/fatal |

## 24. 第二十二轮（2026-11-21深夜）

本轮起点为 `b5d54149a`之后的九次修复，其中前六次覆盖缓存世代、路由断言、
充值目标行、订阅幂等重试、MJ扣费失败与渠道敏感字段，后三次由 codex第21
轮审查与认证清单复核引出。

### 24.1 本轮修复（9个提交，按提交顺序）

| 提交 | 内容 |
| --- | --- |
| `196c07bc9` |用户/令牌缓存失效改为 Redis世代栅栏：失效原子 `INCR + PEXPIRE + DEL`，回填与权威写入在 Lua内校验世代，避免失效后的异步回填复活旧快照；新增4条 model探针并在去掉世代递增后全部按预期失败。 |
| `79c173971` | `/api/oauth/email/bind`、`/api/oauth/wechat/bind`改为会话路由后，从匿名请求体上限清单移除，并在会话路由负向用例中断言缺 `New-Api-User`返回401。 |
| `5e42c4b28` | Creem充值改为 `creditUserQuotaForTopUp`入账并检查目标用户行；重放时不再写额度为0的“充值成功”日志。 |
| `22c131d23` |零用量错误的渠道重试轮换订阅预扣幂等键：失败尝试整笔退回后，成功那次不再被旧 `consumed`记录跳过结算；controller端到端 Dify双渠道探针断言订阅用量等于消费日志。 |
| `0ca196b37` | MJ固定价扣费失败不再按上游成功返回：任务行插入成功后返回 `billing_failed`，失败退款不会凭空加额度。 |
| `9eb112a2a` |渠道 `base_url`、`key`、`proxy`仅 Root可改，普通管理员不能再借保留密钥访问攻击者地址；管理员拒绝与 Root放行两条探针。 |
| `571612089` |兑换码创建者不得兑换自己的码：在 `Redeem`事务内拒绝 `redemption.UserId == userId`，码保持可用、额度不变；探针覆盖自兑拒绝与他人兑换成功。 |
| `be9f9ef81` |任务结算额度回写失败时返回错误，调用方回退终态重试；资金与令牌层组成键幂等，重试只补做额度回写。 |
| `d8278ca62` |资金回滚失败时把回滚原因并进扣费返回值，调用方 `MarkSettleFailure`将其写进消费日志 `settle_error`，留下可检索的对账记录。 |

### 24.2 反向验证汇总（本轮新增探针）

| 探针 | 反向扰动 | 结果 |
| --- | --- | --- |
| `TestRedeemRejectsCreatorSelfRedeem` |删除 `redemption.UserId == userId`守卫 |自兑成功，探针在“期望错误”处失败 |
| `TestRecalculateTaskQuotaReportsPersistFailure`、`TestRecalculateTaskQuotaRecordsTaskRowPersistFailureInLog` |两处 `return taskQuotaPersistErr`改回 `return nil` |两条探针同时失败 |
| `TestPostConsumeQuotaGuardedSurfacesRollbackFailure` | `return fmt.Errorf(...)`改回 `return tokenErr` |返回值只剩 `token quota is insufficient`，探针失败 |

### 24.3 验证记录（2026-11-21深夜）

|命令 |结果 |
| --- | --- |
| `go test ./model -count=1` | ok（24.785s） |
| `go test ./service -count=1` | ok（23.993s），含新增回滚与回写探针 |
| `go test ./controller ./middleware ./router -count=1` |全部 ok（controller24.149s、middleware5.443s、router0.483s） |
| `go build ./...` |退出码0 |
| `go vet ./model ./service ./controller ./middleware ./router ./relay/common ./relay/helper` |退出码0 |
|定向反向验证 |见24.2，全部按预期失败后恢复 |

### 24.4 codex 第21轮复核结论

| codex条目 |复核结论 |处置 |
| --- | --- | --- |
|1. `PostConsumeQuota`不查影响行、令牌失败不回滚钱包 |属实，但该函数只在无 `BillingSession`的兼容路径使用（违规费用扣费、无会话实时流）；主路径 `BillingSession`预扣带 SQL守卫，令牌失败已写持久化错误日志。`DecreaseUserQuota`影响行检查受 MySQL未开 `clientFoundRows`影响，无法用0行安全区分“行缺失”和“值未变”。 |未改，记录为兼容路径边界 |
|2. MJ资金回滚失败吞掉钱包额度 |属实；已把回滚原因并进返回值，消费日志可按 requestId对账 |已修 `d8278ca62` |
|3.待支付订阅订单未冻结套餐权益 |属实：订单只存 `PlanId`，回调按当前套餐落权益 |未修：需要给订单加套餐快照列并决定历史订单语义，跨三库迁移与四家支付回调都要同步 |
|4.内置 OAuth身份查重与写入之间无唯一约束 |属实，检查后再写入存在并发窗口 |未修：身份列为普通索引且大量为空字符串，直接加唯一索引会与空值、软删除墓碑冲突；需要可空列或部分索引迁移 |
|5.批量刷盘对已删除目标行静默丢账 |属实，`RowsAffected =0`被当作成功 |未修：目标行已删除时无入账落点，重新入队会永久循环；需要单独的失败账本而非简单重试 |
|6.异步任务额度回写失败仍返回成功 |属实 |已修 `be9f9ef81` |
|7.订阅跨周期退款秒级时间戳边界 |高度疑似；同一秒内“预扣后立即重置”与“重置后立即预扣”无法用现有列区分 |未修：需要亚秒时间列或周期序号，单靠比较加大符号会引入反向误判 |

### 24.5 隔离开发环境重建（2026-11-22 09:21）

|项目 |结果 |
| --- | --- |
|构建时 HEAD | `d8278ca629496795cae0941572f74e02ea6babb9`，工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go` |
|镜像 |直接 `docker build`，`VCS_REF`显式取 `git rev-parse HEAD`；`GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct`，构建阶段经 `host.docker.internal:7890`代理 |
|容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `--build-info` | `commit=d8278ca629496795cae0941572f74e02ea6babb9`、`date=2026-11-22T01:17:48Z`，与 HEAD一致 |
|容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
|迁移日志 | `database migration finished: main in 7.777s`、`main-log-cleanup in 3ms`，无 panic/fatal |

## 25. 第二十三轮（2026-11-22）

本轮起点 `e354a76b3`，把第 24.4 节「codex 复核确认未修」与 agents 清单剩余项全部收口：10 个修复提交，每条独立探针与反向验证。

### 25.1 本轮修复（按提交顺序）

| 提交 | 内容 |
| --- | --- |
| `9ef6b5277` | 待支付订阅订单冻结套餐快照（codex#3）：`SubscriptionOrder` 新增可空 `plan_snapshot` 列，`Insert()` 下单瞬间序列化套餐；`CompleteSubscriptionOrder` 改读快照。无快照的历史在途订单回退现行套餐，不拒付。探针覆盖「下单后改套餐权益仍按快照」与「legacy 回退」；履约改回 `GetSubscriptionPlanById` 后探针按预期失败。 |
| `c74371efc` | 额度增量目标行缺失报错（codex#1/#5）：`increase/decreaseUserQuota`、`increase/decreaseTokenQuota`、`updateChannelUsedQuota`、`updateUserBatchDelta` 在 `RowsAffected==0` 且软删除敏感回探确认行不存在时返回 `ErrQuotaTargetMissing`（MySQL 未开 clientFoundRows，同值更新也报 0，必须回探区分）。批量刷盘对缺失目标丢弃增量并落 `LogTypeError` 对账（重入队会永久循环），真实 SQL 错误仍重入队。四条探针，分别去掉守卫/丢弃/日志各自按预期失败。 |
| `d91e48e7e` | 内置 OAuth 身份认领加键锁（codex#4）：`github_id` 等列只有普通索引，并发首登/绑定都先读「未占用」再各自写入，一个身份落进两个账户。`findOrCreateOAuthUserWithOptions`、`bindOAuthIdentityToCurrentUser`、`bindOAuthIdentityToUser`、微信/Telegram 绑定把「查重→写入」放进 `oauth:identity:<provider>:<id>` 键锁（与密码注册 `registerIdentityLock*` 同机制，Redis 跨实例、无 Redis 进程内互斥）。custom 提供商由 `user_oauth_bindings` 唯一索引兜底不加锁。GitHub 双会话探针与 Telegram/微信各 20 轮 x8 并发探针；绕过任一键锁后探针连续多轮按预期失败。 |
| `7d3675d3a` | xAI 流跳过 `data:null` 帧：scanner 把 "null" 原样送进回调，`UnmarshalJsonStr` 解指针得 nil 且无错误，`xAIResp.Usage` 解引用 panic，数据协程 recover 后丢帧尾内容、流记 panic 结束。`xAIResp==nil` 跳过该帧。探针在 null 帧后放内容帧断言其仍下发；守卫改 `if false` 后探针抓到 panic。 |
| `e4eeafca9` | 文心流内 error 帧上抛（agents 中继清单）：协议把 mid-stream 失败放进 200 SSE（`error_code`/`error_msg`），原先只看 Result/is_end，错误被吞成空回复、流以 [DONE] 记成功。与非流式 `baiduHandler` 同一判定，`sr.Stop` 并返回 502。双探针（错误帧上抛 / 健康流照常）。 |
| `6fff2b7c1` | 任务退款日志只在资金层本次到账时记录（agents 资金清单#4）：原条件 `!walletApplied && err==nil && !tokenApplied` 使重试补做令牌成功时再落一笔同额退款日志，统计翻倍。改为仅 `walletApplied` 记账；注入令牌失败→重试补做探针断言退款日志恰一行。 |
| `5508c9f66` | 内存通知限流 CAS 化（agents 缓存清单）：`checkMemoryLimit` 的 Load→+1→Store并发互相覆盖，实测 24 路并发放行 6–8 条（上限 5）。改 `CompareAndSwap` 重试循环 + `LoadOrStore` 建条目。探针断言恰好放行 5 条、计数恰 24；恢复裸 Store 后连续 5 轮按预期失败。 |
| `3244bb8c9` | 前端媒体地址白名单：Suno `audio_url` 直入 `window.open`，`javascript:` 前缀在当前页同源执行脚本。新增 `src/lib/safe-url.ts` 的 `toMediaUrl`（只放行 http(s)，拒绝 javascript:/data:/blob:/file:/userinfo），弹窗三个出口全部过滤。bun test 两条用例。 |
| `49a3a6059` | Playground 流式请求卸载清理：`useStreamRequest` 无 unmount cleanup，路由切走后 SSE 挂断不断、回调继续写已卸载组件。加卸载 effect close 并置空。运行时卸载行为本工具链无法探针化，以 typecheck/lint/build 收口。 |
| `faa97bde4` | 401 清空 React Query 缓存：会话过期走 SPA 跳转不重载页面，缓存里留着上一个用户的额度/令牌/日志查询结果，下一个登录用户在 staleTime 内直接读到。`QueryCache.onError` 与 `sessionExpiredHandler` 两条 401 出口都先 `queryClient.clear()`。 |

### 25.2 反向验证汇总

| 探针 | 反向扰动 | 结果 |
| --- | --- | --- |
| 订阅快照 | 履约改回读现行套餐 | 权益额度断言失败 |
| 目标行缺失（4 条） | 逐个去掉守卫 / 丢弃 / 对账日志 | 对应探针失败，其余不受影响 |
| OAuth 键锁（GitHub+Telegram+微信） | 三入口分别绕过锁 | Telegram/微信 20 轮 x8 并发5/5 轮失败（双认领）；GitHub 双会话失败 |
| xAI null 帧 | 守卫改 `if false` | panic: invalid memory address被探针捕获 |
| 文心错误帧 | 守卫改 `if false` | apiErr 为 nil，探针失败 |
| 退款日志 | 记账条件改恒真 | 两笔退款日志，探针失败 |
| 通知限流 | CAS 恢复裸 Store | 放行 6–8 条，连续 5轮失败 |

### 25.3 复核后确认无需改动（agents/codex 清单中不成立或已有兜底的条目）

- 「2FA 备用码无限次尝试」不成立：`ValidateBackupCodeAndUpdateUsage` 失败递增 `FailedAttempts` 并触发 `LockedUntil` 锁定（`model/twofa.go:335`），登录侧另有 `twoFAAttemptLimiter` 每用户 5 次/15 分钟（`controller/twofa_attempt_limit.go`）。
- 「按次计费价格溢出未饱和」不成立：主链路 `service/text_quota.go:454` 已经 `SafeQuotaIntFromDecimal` 饱和到 MaxInt64。
- 「通知凭据写入 localStorage」已由 `sanitizeUserForStorage` 剔除 `webhook_secret/gotify_token/bark_url/webhook_url/gotify_token` 五字段（`src/stores/auth-store.ts:51`）。
- 「管理员负额度覆盖」不是缺陷：后端 `add/subtract/override` 三态中 override 是显式设置任意值的管理操作（配 LogTypeManage 审计），add/subtract 已有 `<=0` 拒绝。
- 「PaLM 客户端断开数据竞争」：正常退出路径都有 channel 收发同步边（happens-before成立）；构造断开探针在 `-race` 下未复现，判为不成立，未改。
- 「登出不吊销」：登出走 `window.location.reload`，React 状态与在途请求随页面重载销毁；跨标签页吊销属 SessionEpoch 语义（改密已覆盖），维持原设计。
- 「/api/setup 多副本竞态」：并发双建行被 `users.username` 唯一索引拒绝，第二实例返回创建失败；不存在两个 root。残余只是失败方需重试，属可用性而非安全问题。

### 25.4 仍确认未修（需要更大设计决策，维持第 24.4 节结论）

- 订阅跨周期退款秒级时间戳边界（codex#7）：同一秒内预扣/重置无法排序，需要亚秒列或周期序号。
- Reserve 补充预扣资金走叠加型增量而非幂等键：语义与 Refund 注释一致（「重试的是同一个叠加型增量」），改造需要把订阅扣减纳入统一去重账本。
- 登录 CSRF / 登录仅按 IP 限流 / 时序枚举：需要来源校验与按用户限频的产品级方案，第 23.4 节已记录。

### 25.5 验证记录（2026-11-22）

| 命令 | 结果 |
| --- | --- |
| `go build ./...` | 退出码 0 |
| `go vet ./model ./common ./controller ./middleware ./router ./relay ./relay/common ./relay/helper ./relay/channel/baidu ./relay/channel/xai ./service ./oauth` | 退出码 0 |
| `go test ./model ./service ./controller ./middleware ./router ./relay ./relay/common ./relay/helper ./relay/channel/baidu ./relay/channel/xai ./oauth ./common -count=1` | 全部 ok（model 19.4s、service 29.3s、controller 23.1s、relay/helper 23.5s、oauth 5.7s） |
| `go test ./service -race -run TestCheckNotificationLimitMemory...` | ok（3 轮） |
| `bun test src/lib/safe-url.test.ts` | 2 pass 0 fail |
| `bun run typecheck` / `bun run lint` / `bun run build` | 退出码 0；lint 0 errors、22 条既有 warning（均不在本轮改动文件） |

### 25.6 隔离开发环境重建（2026-11-2215:06）

| 项目 | 结果 |
| --- | --- |
| 构建时 HEAD | `faa97bde443fb01b7acbf39864621b1c4ce78c39`，工作区仅剩其他会话的未跟踪 `setting/sensitive_test.go` |
| 镜像 | 直接 `docker build`，`VCS_REF` 显式取 `git rev-parse HEAD`；`GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct`，构建阶段经 `host.docker.internal:7890` 代理 |
| 容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api` |
| `--build-info` | `commit=faa97bde443fb01b7acbf39864621b1c4ce78c39`、`date=2026-11-22T07:03:03Z`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 2.729s`、`main-log-cleanup in 3ms`，无 panic/fatal |
| 新列核对 | PG `information_schema` 确认 `subscription_orders.plan_snapshot` 已建立（`9ef6b5277` 的 gorm AutoMigrate 纯加列路径） |

## 26. 第二十四轮：第 25.4 节三项未修收口 + 真实方言探针（2026-11-22/23）

本轮起点 `faa97bde4`（第 25 轮最终提交），把 25.4 节「仍确认未修」的三项全部落地，并补上此前只覆盖 SQLite + miniredis 语义边界的真实 MySQL/PostgreSQL/Redis 方言探针。4 个提交，每条独立探针与反向验证。

### 26.1 本轮修复（按提交顺序）

| 提交 | 内容 |
| --- | --- |
| `6a78064c6` | 订阅周期序号（25.4 第 1 项）：`UserSubscription` 新增 `reset_seq`，每次周期重置在行锁事务内自增；`SubscriptionPreConsumeRecord` 新增可空 `reset_seq`，预扣瞬间冻结当时序号。跨周期判定从 `sub.last_reset_time > record.created_at` 改为「记录有序号则比序号、无序号（迁移前历史行）回退秒级时间戳」（`subscriptionResetAfterPreConsume`），同一秒内先预扣还是先重置可判。三处判定（退款、结算、幂等账本）统一走该函数；`lockSubscriptionLastResetTime` 扩为 `lockSubscriptionResetState`（同锁读 `last_reset_time`+`reset_seq`）。`model/main.go` AutoMigrate 后幂等回填 `reset_seq=1 WHERE reset_seq=0`，保证 NULL 只表示迁移前记录。新建订阅序号从 1 起。 |
| `d70cf52b1` | 登录加固（25.4 第 3 项）：(a) 按用户名失败限速，进程内 tracker 5 次/15 分钟冷却，键做小写+trim 归一，冷却期返回与密码错误同文案，成功清零；(b) 用户不存在分支补付一次 bcrypt 伪哈希比较（`dummyPasswordHash` 进程内生成一次），使「用户名不存在」与「密码错误」耗时差小于半次哈希，时序枚举探针用本机标定哈希代价做相对断言；(c) Origin 同站校验：空 Origin 放行，同源或双方 loopback（开发跨端口）放行，`tauri.localhost` 放行，其余 Origin 或 `Sec-Fetch-Site: cross-site` 拒绝跨站登录。 |
| `024095e84` | Reserve 幂等账本（25.4 第 2 项）：订阅补充预扣与回滚、退款腿全部纳入 `QuotaRefundRecord` 去重账本（component 命名 `reserve:<target>` / `reserve-rollback:<target>` / `reserve-fill:<expected>` / `extra-refund:<n>` / `pending-rollback:<n>`，键用 `BillingAttemptKey` 而非 RequestId）。新增 `ApplyTokenQuotaDeltaGuardedOnce`（去重记录与带 `remain_quota >= delta` 守卫的扣减同事务，不足则 `ErrTokenQuotaInsufficient` 回滚去重行）与 `SubscriptionReserveAppliedTotal`/`TokenReserveAppliedTotal`（账本净额 SUM）。`Reserve` 前先 `alignReserveLedgerLocked` 追平：以两侧账本净额最大值重算基线，缺额用 `reserve-fill:<expected>` 幂等补齐，只拉平不推高；lost-ack 重试同目标不双扣。同时修复 `Refund` 用 RequestId 查预扣记录导致跨周期守卫失效的真实缺陷（应使用 attempt key）。 |
| `0e76cc38c` | 真实方言/跨实例探针：`model/subscription_reset_seq_dialect_test.go`（MySQL/PG 门控，各含 freeze/same_second/legacy_null/ledger 四个子验证 + `nextDialectSeq` 原子序号夹具）；`common/key_lock_real_redis_test.go`（真实 Redis DB15，双连接 `WithKeyLock` 互斥、超时 `ErrKeyLockTimeout` 不执行 fn、TTL 崩溃释放）。无对应 DSN/地址环境变量时 `t.Skip`，CI 与常规回归不受影响。 |

### 26.2 反向验证汇总

| 探针 | 反向扰动 | 结果 |
| --- | --- | --- |
| 同秒预扣先于重置判跨周期 / 同秒重置先于预扣照常退款 / NULL 回退时间戳（`model/subscription_reset_seq_test.go` 3 条） | 判定改回纯时间戳比较 | 3 条同秒探针按预期失败 |
| 预扣内联重置冻结新序号 | 去掉重置事务内 `sub.ResetSeq++` | 冻结探针按预期失败 |
| 同周期退款不误判跨周期 | 序号比较从 `>` 放宽为 `>=` | 同周期探针按预期失败 |
| 回填幂等且不覆盖更高序号 | （初版 GORM `First` 带非零主键并入条件即已暴露，改独立变量后 GREEN） | — |
| Reserve lost-ack 同目标不双扣（订阅+令牌两腿） | 撤掉账本去重（P1） | 双扣探针按预期失败 |
| Reserve 扩大目标只补差额 / 仅订阅账本已提交时补齐令牌腿 | 撤掉追平层（P2）；P1+P2、P1+P2+P3 组合扰动 | 对应探针各自按预期失败，两层防护均有独立探针捕获 |
| Refund 跨周期守卫用 attempt key | 撤掉 attempt key 改用 RequestId（P3，即修复前行为） | `TestBillingSessionRefundUsesAttemptKeyForCrossPeriodGuard` actual 50 vs expected 100 按预期失败 |
| 登录按用户名冷却与自动解锁 | 去掉 `Allow` 拦截 | 冷却期第 6 次尝试探针按预期失败 |
|登录跨站拒绝 | 去掉 Origin/Sec-Fetch-Site 校验 | 跨站探针按预期失败；同站与 loopback 跨端口仍放行 |
| 不存在用户付哈希代价 | 去掉 `dummyPasswordHash` 比较 | 时序探针 RED（493µs vs 241ms，差大于半次哈希） |

### 26.3 真实环境覆盖与门控

| 依赖 | 实例 | 门控变量 | 结果 |
| --- | --- | --- | --- |
| MySQL 8.4 | 一次性容器 `new-api-mysql-test-20261122`（127.0.0.1:13401，root，库 `newapi_test`） | `NEW_API_TEST_MYSQL_DSN` | `TestSubscriptionResetSeqDialectOnMySQL` 4 子验证 PASS；用毕容器与卷已删除 |
| PostgreSQL | 隔离开发实例（127.0.0.1:5433，库 `newapi_test_pg1`） | `NEW_API_POSTGRES_TEST_DSN` | `TestSubscriptionResetSeqDialectOnPostgres` PASS。注意 DSN 必须 key=value 形式；URL 形式会被既有夹具把 `search_path` options 拼坏，报 `unrecognized configuration parameter "+search_path"` |
| Redis | 隔离开发实例（127.0.0.1:6380，DB 15） | `NEW_API_REDIS_TEST_ADDR` | 跨连接互斥与 TTL 崩溃释放 2 条 PASS |

一次整包 PG 运行曾在机器高负载下挂起 600s，逐条与重跑整套均 PASS，判为负载偶发，非探针缺陷。

### 26.4 前端运行时探针未取得有效证据（如实记录）

第 25 轮两项前端修复（`49a3a6059` Playground 卸载关 SSE、`faa97bde4` 401 清 React Query 缓存）本轮尝试用一次性后端（web/default 生产构建直服）+ SSE 桩上游做运行时取证，结论是**两条探针都无效，维持 §25 的「构建面收口」口径不变**：

- Probe A（401 清缓存）：报告 `A_sees_own_key=false`（`/keys` 表在挂载后 600ms 读取，早于行渲染，前提断言即未成立）；且 B 登录进 `/keys` 的时刻 `elapsedAtBLogin=25457ms`，已远超 10s staleTime——「B 看不到 A 的行」在此刻天然成立，既不能证明缓存被 401 清空，也不能证明失效。同文档标记与 401 跳转两项为 true。
- Probe B（卸载关 SSE）：桩上游 `totalRequests` 全程停在 3（早先 curl 遗留）、`activeStreams` 始终 0——Playground 根本没有发出流式请求（模型选择未指向桩渠道），无任何有效证据。

诊断（供后续补取证）：A 需把表可见等待延到渲染后并先断言 A 自己的行存在，且 B 的读取必须落在 A 挂载后 10s 内；B 需在挂载 `/playground` 前把 `playground_config`（model/group/stream）钉进 localStorage。宿主机长期高负载（load 峰值 >500）导致导航与渲染时序不稳定，是本轮取证失败的直接环境因素。

### 26.5 验证记录（2026-11-23）

| 命令 | 结果 |
| --- | --- |
| `go build ./...` | 退出码 0（HEAD `0e76cc38c`） |
| `go vet ./model ./common ./controller ./middleware ./router ./relay ./relay/common ./relay/helper ./relay/channel/baidu ./relay/channel/xai ./service ./oauth` | 退出码 0 |
| `go test ./model ./service ./controller ./middleware ./router ./relay ./relay/common ./relay/helper ./relay/channel/baidu ./relay/channel/xai ./oauth ./common -count=1` | 12 包全部 ok（model 21.8s、service 40.0s、controller 33.2s、relay/helper 23.7s、oauth 6.1s）；首轮 `model` 失败为时序探针自身不稳，修正过程见下 |
| `NEW_API_POSTGRES_TEST_DSN='host=127.0.0.1 port=5433 ...' go test ./model -run TestSubscriptionResetSeqDialectOnPostgres -v` | PASS，4 子验证（freeze/same_second/legacy_null/ledger），57.1s |
| `NEW_API_REDIS_TEST_ADDR=127.0.0.1:6380 go test ./common -run TestWithKeyLock -v` | PASS，含跨连接互斥与 TTL 崩溃释放两条真实 Redis 探针 |
| 时序探针反向验证 | 撤掉伪哈希比较后 `minMissing 241.8µs vs minWrong 76.3ms`（约 315 倍差），探针 RED；恢复后 15 轮连跑全绿 |

时序探针（`TestValidateAndFillMissingUserPaysHashCost`）在首轮全量回归中失败，根因是探针自身在高负载下不稳：最初用均值 + 本机标定绝对基准，标定值在 76ms 到 260ms 间波动，均值被调度毛刺系统性抬高。修正为「两分支各 9 轮样本取最小值直接对比、双向十倍阈值」，并预热 `dummyPasswordHash` 的一次性生成。真实缺陷（缺失分支不付哈希）的差距是 2-3 个数量级，十倍阈值给出 10-40 倍余量；修正后 15 轮连跑无失败。这是探针质量修正，不涉及生产逻辑。

### 26.6 隔离开发环境重建（2026-11-23 16:31）

| 项目 | 结果 |
| --- | --- |
| 构建时 HEAD | `0e76cc38cb8b4d45c424f1c93f15c7f2a62bc526`，工作区仅有本轮文档与探针修正待提交 |
| 镜像 | `docker build`，`VCS_REF` 显式取 HEAD，`GOPROXY=https://goproxy.cn,...`，构建阶段经 `host.docker.internal:7890`；退出码 0，镜像 `new-api-local:dev`（manifest `sha256:50b6543a…`） |
| 容器重建 | `docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api`；PG/Redis 复用未动 |
| `--build-info` | `version=v1.1.0`、`commit=0e76cc38cb8b4d45c424f1c93f15c7f2a62bc526`、`date=2026-11-23T08:02:05Z`，与 HEAD 一致 |
| 容器健康 | `healthy`，`RestartCount=0` |
| `/api/status` | HTTP 200 |
| 迁移日志 | `database migration finished: main in 15.101s`、`main-log-cleanup in 5ms`，无 panic/fatal |
| 新列核对 | PG `information_schema`：`user_subscriptions.reset_seq` NOT NULL、`subscription_pre_consume_records.reset_seq` 可空，与「新订阅有序号、历史预扣记录 NULL」的设计一致 |


## 27. 第二十五轮：多代理全维度复审与 25 项修复（2026-11-24）

本轮起点 `27887dd64`（第二十四轮收口）。执行方式：本地只读子代理覆盖中继协议、计费与账本、认证与安全、数据层、运维部署、前端 `web/default` 六个维度；主代理对每条结论独立读码、跑探针复核后才决定修复，代理给出的人名与行号只作线索。子代理全程只读，所有修改由主代理完成。

### 27.1 计费与账本

| 提交 | 内容 |
| --- | --- |
| `ba2e0ed9d` | 预扣账本改为绝对额度状态行。原实现靠 `SUM(quota)` 推断已扣金额：lost-ack 或回滚失败后账本与余额不一致，`Settle` 按 `reserveBase` 记账会重复扣费；同一目标的重试预扣又被去重规则吞掉导致少扣。每腿（wallet/sub/token）用 `reserve-state:` 状态行保存绝对净预扣额度，先插种子行再 `SELECT FOR UPDATE`（PG 对缺失行不产生锁，这是本轮对自有代码新引入缺陷的修复），`ApplyReserve*ToTarget` 统一按目标额度差分。`Settle` 以 `max(reserveBase + 账本净额, preConsumedQuota)` 为基数对账。探针覆盖 lost-ack 后结算（期望 140）与回滚后重试（期望 120）两个此前会出错的场景。 |

### 27.2 中继协议与流式

| 提交 | 内容 |
| --- | --- |
| `39e29905a` | zhipu/coze/cohere/cloudflare/tencent/xai 六个自管扫描器渠道，干净 EOF 但缺终止标记时仍补 `[DONE]` 并按成功结算。新增 `UpstreamStreamInterruptedError`：首帧前中断保持可重试，内容已下发后返回不可重试 502；zhipu/cohere 的 `[DONE]` 移到判定之后再写。客户端断开仍记 `ClientGone`。 |
| `d0a2607c2` | Gemini/Vertex 的 `geminiStreamHandler` 把流中 `{"error":{...}}` 当空分片吞掉（静默截断 + 丢失上游原因）；内容已下发但无 `finishReason` 的 EOF 按成功返回。现在错误帧结束流并保留上游信息（内容后不可重试），截断流返回不可重试 502。 |
| `626739397` | 通配头透传排除网关身份与转发头：`New-Api-User`、`X-Forwarded-For/Host/Proto`、`X-Real-Ip` 不再发给上游（此前会泄漏本站用户 ID 与客户端真实地址）。普通追踪头保持透传。 |

### 27.3 认证与安全

| 提交 | 内容 |
| --- | --- |
| `2a33fae71` | 登录失败计数表加上限（10000 + 25% 溢出余量）。原本只在同名再次失败时清理，持续更换用户名的撞库请求让 map 无界增长。冷却中条目在还有未冷却候选时不优先丢弃；全部处于冷却的洪水同样受界（第二条探针覆盖）。 |
| `1c3f00cec` | `User.Update` 的 Omit 列表加入 `Status`/`Role`：调用方手里的快照可能早于管理员的禁用或角色调整，整对象回写会静默回滚。新增 `UpdateUserStatus`/`UpdateUserRole` 目标写入（事务内单列写 + schema 版本推进 + 整行回读刷缓存），`ManageUser` 与 OAuth `SyncRoleOnLogin` 改走该入口。 |
| `abffe8405` | step-up Passkey 验证（`PasskeyVerifyFinish`）补上与第一因素登录相同的「挑战已消费」检查。此前旧 Cookie 里的挑战可反复刷新安全验证窗口。 |
| `5306d1009` | 自定义 OAuth 自助解绑要求安全验证。已启用 2FA/Passkey 的账户只凭会话 Cookie 不能解绑登录身份；无第二因素的账户维持原行为。 |
| `9f442d3d7` | `GET /api/verification` 不再回显邮箱是否已注册：占用时同样回成功但不发信，邮件发送失败也只记日志（否则占用与邮服故障在响应上仍可区分）。与 `SendPasswordResetEmail` 同一策略。 |
| `7bf154305` | `AutoMergeByEmail` 增加邮箱验证门：`OAuthUser` 新增三态 `EmailVerified`，generic/CAS/JWT/OIDC 解析 `email_verified`（只认布尔与 `"true"/"false"`），IdP 明确断言未验证时跳过合并。此前任何能在 IdP 侧填进受害者邮箱的人都能接管本地账户。 |

### 27.4 前端（web/default）

| 提交 | 内容 |
| --- | --- |
| `e577ed2e0` | 本地缓存 `user.setting` 的字符串形态也剔除通知凭据。生产 `/api/user/self` 下发的是 JSON 字符串，原清洗对字符串直接透传，`webhook_secret`/`gotify_token`/`bark_url` 仍整份写入 localStorage。原测试把「字符串原样透传」写成期望，已改为断言清洗生效。 |
| `79557f0a2` | 中继请求的上游 401 不再触发全局登出：拦截器支持 `skipAuthReset` 配置，Playground 非流式请求标记它；网关自身的 401 仍按会话过期处理。 |
| `51f682e44` | Playground 新发送关闭在途流：首个 chunk 前 `isGenerating` 仍为 false，重复提交会挂两条上游流同时写一条消息并各自计费。`isStreaming` 改为 state 让禁用态立即生效，建议按钮生成中忽略点击。 |

### 27.5 环境、构建与测试基础设施

| 提交 | 内容 |
| --- | --- |
| `a3c115aa9` | `DoWssRequest` 走渠道代理：原实现用 `websocket.DefaultDialer`，绕过 `ChannelSetting.Proxy`，需要代理出网的渠道 realtime 路径直连失败。新增 `buildUpstreamWebsocketDialer` 支持 http/https 与 socks5/socks5h，未知协议显式报错。 |
| `63340c5c4` | 本地镜像构建转发宿主 `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY`（BuildKit 不继承宿主环境），AGENTS.md 同步说明。 |
| `85dc68aac` | `TestSubscriptionResetSeqDialectOnMySQL` 还原 `UsingMySQL` 等进程级全局；`model` 包真实 Redis 探针从 DB 15 改 DB 14（与 `common` 包同库且整库清空，`go test` 并行跑包时互相清数据）。 |
| `da0405ddb` | `ResetDueSubscriptions` 补周期序号推进探针：后台任务路径此前没有断言 `ResetSeq` 递增，而同秒内预扣记录正是靠它区分前后周期。 |
| `dc6533c43` | middleware 会话失效探针改用 `UpdateUserStatus`/`UpdateUserRole`（`Update` 不再回写这两列后，原探针的改动不会落库）。 |

### 27.6 反向验证汇总

| 探针 | 反向扰动 | 结果 |
| --- | --- | --- |
| lost-ack 后结算 / 回滚后重试（`service/billing_reserve_idempotency_test.go`） | 撤掉账本净额参与结算 | 期望 140 实得 120、期望 120 实得 100，按预期失败 |
| 六渠道截断流 | 撤掉中断判定 | 各渠道 `NotNil(apiErr)` 断言按预期失败 |
| Gemini 错误帧与截断 | 撤掉错误帧识别与上游中断检查 | 6 条探针全部按预期失败 |
| 登录失败表容量（含全冷却洪水） | 关掉 `sweepLocked` 触发条件 | 25000 > 12500、17500 > 12500，按预期失败 |
| 资料保存不回滚状态/角色 | Omit 列表去掉 Status/Role | `expected 2 actual 1`、`expected 10 actual 1`，按预期失败 |
| 缓存字符串形态剔除凭据 | 恢复「字符串直接透传」 | 缓存原文包含 `whsec_string_secret`，按预期失败 |
| 中继 401 不登出 | 去掉 `skipAuthReset` 判定 | `resetCalls` 期望 0 实得 1，按预期失败 |
| Playground 并发流 | 去掉「新建前关闭旧流」 | 旧流 `closed` 期望 true 实得 false，按预期失败 |
| 按邮箱合并的验证门 | 关掉 `EmailVerified=false` 分支 | `EmailMergeTriggered` 期望 false 实得 true（登录进受害者账户），按预期失败 |
| step-up Passkey 挑战重放 | 关掉已消费检查 | 重放请求仍返回成功消息，按预期失败 |
| 自定义 OAuth 解绑门禁 | 关掉验证分支 | 未验证解绑成功删绑定，按预期失败 |
| 邮箱验证码枚举 | 恢复 `git show HEAD:controller/misc.go`（修复前版本） | 响应回显「邮箱地址已被占用」，按预期失败 |
| 后台周期重置序号 | 去掉 `sub.ResetSeq++` | `expected 4 actual 3`，按预期失败 |
| 通配头透传网关头 | （探针先于修复存在，HTTP 实测 5 个网关头全部 LEAK） | 修复后 5 个全被阻断，普通追踪头仍透传 |
| WSS 拨号器代理 | （探针为新增能力测试） | http 代理进入 `dialer.Proxy`、socks 接管 `NetDialContext`、未知协议报错 |

### 27.7 真实依赖覆盖

| 依赖 | 实例 | 门控变量 | 结果 |
| --- | --- | --- | --- |
| PostgreSQL | 隔离开发实例 `new-api-dev-isolated-postgres-1`（127.0.0.1:5433） | `NEW_API_POSTGRES_TEST_DSN`（key=value 形式） | `TestSubscriptionResetSeqDialectOnPostgres` 4 子验证 PASS（2.7s） |
| Redis | 隔离开发实例 `new-api-dev-isolated-redis-1`（127.0.0.1:6380） | `NEW_API_REDIS_TEST_ADDR` + `_PASSWORD` | `TestRecharge*` 5 条 PASS（DB 14） |
| MySQL | 本机无长期实例，未运行 | `NEW_API_TEST_MYSQL_DSN` | 未覆盖；方言测试跳过 |

### 27.8 验证记录（2026-11-24）

| 命令 | 结果 |
| --- | --- |
| `go build ./...` | 退出码 0 |
| `go test ./model ./service ./controller ./middleware ./router ./relay/... ./oauth ./common ./setting -count=1` | 47 包全部 ok（model 40.5s、service 56.0s、controller 71.9s、relay/helper 23.4s） |
| `cd web/default && bun test` | 349 pass / 0 fail（55 文件） |
| `cd web/default && bun run lint` | 0 errors / 22 warnings（存量 `set-state-in-effect`） |
| `TSX_TSCONFIG_PATH` tsc 双工程 | 0 错误（前端子代理实测） |
| 方言/Redis 门控探针 | 见 27.7 |

首轮全量回归中 `controller` 的 `TestGetChannelReleasesHalfOpenProbeWhenResponsesPrecheckReturnsError` 单次失败、单独重跑与整包重跑均通过，判为高负载下的偶发；`middleware` 两条失败是 `Update` 契约变更后未同步的探针，已在 `dc6533c43` 修正。

### 27.9 本轮未修项（已确认、留待后续）

以下问题已由代理报告并经读码复核，但属于独立改动面，本轮未动：

- `ResetDueSubscriptions` 之后 `subscriptionResetAfterPreConsume` 的跨周期守卫在「重置先行、预扣后到」的同秒场景仍依赖 `ResetSeq` 快照，未做端到端并发探针。
- 生产 `docker-compose.yml` 的 `SQL_STARTUP_RETRY_ATTEMPTS=10 × 2s` 对虚拟机重启后 PostgreSQL 崩溃恢复窗口可能偏短（未实测）。
- 前端 `playground_messages` 跨账号残留（localStorage 不清）、`window.open` 对上游/管理员可控 URL 未校验协议、本地裸 `go run main.go` 缺 `new-api-release.json` 会 FATAL，均为前端代理报告的 P2，未在本轮改动。
