# new-api 网关全系统性能优化 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在已落地的两项 JSON 热路径优化（564d74a8b、c15e4af6c）之后，把全系统 CPU profile 与 Redis MONITOR 证据里剩余的可优化点全部处理掉：用户缓存双往返、订阅活跃态每尝试查库、出站体整包重复扫描、Codex 路径慢扫描器，并给出配置级建议。

**Architecture:** 全部改动限于网关进程内部的热路径实现（model 缓存层、relay 出站扫描、common JSON 工具），不改任何对外契约、计费语义、鉴权语义。每项独立提交、独立可回滚，均以「与旧实现逐值等价」的对照测试为门槛。验收以基准/计数为主，端到端 profile 复测只做无回归检查（见 §4 第 6 条）。

**Tech Stack:** Go 1.27.4（`encoding/json` v1 API 的 **Marshal** 已运行于 jsonv2 实现（同速），**Unmarshal** 兼容模式比 v2 直连慢 ~2×，故 `common.Unmarshal` 用 v2 直连）、GORM v2 + pgx、go-redis、tidwall/gjson、internal/jsontext（经 common.NewJsonTextDecoder 暴露；实测该版本 `jsontext.Token` 无 RawString 方法，原始字节须用 `ReadValue()` 获取且只在下一次 Peek/Read/Skip 前有效）。

**Spec / 证据来源:** 本文件自带证据附录（§2）。前置审计记录：`docs/reviews/CR-RELEASE-REVIEW-2026-12-10.md`（发布评审方法）、memory `new-api-go-json-hot-path-optimization`（前两轮优化与复测方法）。

## Global Constraints

- 中文沟通；结论必须挂代码、测试、profile、MONITOR 或命令输出证据。
- 业务代码禁止直接调用 `encoding/json` 编解码，统一走 `common.Marshal` / `common.Unmarshal` / `common.NewJsonTextDecoder`（AGENTS §3）；jsontext 类型引用除外。
- 三库（SQLite/MySQL/PostgreSQL）兼容；不写方言 SQL；新表/新列不在本计划范围。
- 不加静默回退、不吞错误、不伪成功：缓存语义必须保持「任何不确定态 → 回源 DB」。
- 共享工作区纪律：只按路径 `git add` 本次文件；禁止 `reset --hard` / `checkout --` / `clean`；不得触碰 `setting/sensitive_test.go`（其他会话所有）。
- 每任务提交信息以 `Co-Authored-By: Claude Fable 5 <noreply@anthropic.com>` 结尾。
- 测试基线命令：`go test ./controller ./model ./relay/common ./relay/helper ./service ./middleware ./common`（-count=1）。
- 生产环境（prod-665e2b9dd）本计划期间不动；发布是另一次授权动作。

## 1. 背景与已完成

new-api 网关在开发容器（isolated, PostgreSQL + Redis, 镜像 c15e4af6c）上做全系统审计：

| 负载 | 窗口 | CPU | 说明 |
| --- | --- | --- | --- |
| 混合非流式 60s（/v1/messages 0.52MB 中文 ×40、/v1/chat/completions ×60、count_tokens ×32，约 2.2 rps） | 2.59s 样本 | 4.32% | 60 成功 / 72 个 429（上游限流，网关正确记账；负载端记录，profile 不可复核） |
| 流式 55s（/v1/messages stream ×30 并发） | 1.23s 样本 | 2.24% | 12 成功 / 18 上游限流（同上） |

已提交优化：选渠 model/group 探测切 jsontext（564d74a8b，16.2→7.8ms/1.4MB）；`EstimateToken` 快速路径（c15e4af6c，中文 4.9×、代码 15×，等价性对照测试）。profile 中 `EstimateToken` 已从 20.4% 降至 ~6.2%。

**明确不做 / 只观察（证据在 §2 与 §6 评审修订记录）：**

| 候选 | 结论 |
| --- | --- |
| `common.Marshal` 换 jsonv2 直用 | 无收益且有害：同机 1.4MB 结构体 StdMarshal 5.7-6.1ms vs V2Marshal 6.4-9.6ms；v1 API 在 v2 引擎上且保留 v1 兼容输出（HTML 转义、U+2028/2029、RawMessage compact），直换 v2 是输出字节变更而非零成本迁移。附带事实：v1 API 的 **Unmarshal** 比 v2 API 慢 ~2×（11.9-13.6 vs 7.0-7.6ms），`common.Unmarshal` 已是 v2，勿改回标准库 |
| 全量请求解析再提速 | `GetAndValidateClaudeRequest` 已经用 `common.Unmarshal`（jsonv2），16% 份额是业务必需的 DTO 解析 |
| 入站 TLS | 两份 profile 中 `serverHandshake` 为 0（压测走明文 HTTP）。混合 profile 的 TLS 相关份额 4.24-5.02%：握手与证书验证 2.70%（含 P-384 验签 1.16%）+ 记录层 ~2.3%，100% 是**网关→上游出站** `persistConn.addTLS→clientHandshake`，与 429 限流下的连接重建同窗出现（因果未单独证明）；生产同样存在但量小，无代码动作 |
| syscall ~15% | 网络读写与 PG/Redis I/O 本体 |
| PG SCRAM 每连接 ~5ms（流式 profile pbkdf2 13.8%；mixed 中 GetTokenByKey 的 First 100%、订阅检查 ~62% 实为建连） | 机制＝连接池回收后现场建连+SCRAM 认证；生产 `SQL_MAX_LIFETIME` 同样默认 60s，是每波突发首请求的尾延迟，见 §3 任务 1（升为第一优先，需授权）；「消掉 mixed 5.79%/stream 17.07% 的 DB.conn 份额」为预期值，按 Task 1 复测确认 |
| `middleware.decodeModelRequestFields`（jsontext 选渠探测）残余 6.56%（0.17s/60s） | last-wins 键语义要求全扫，已在 564d74a8b 优化到 jsontext 上限；仅作观察项记录 |
| `common.MaskSensitiveInfo` 2.70%（regexp.ReplaceAllString） | 全部落在错误路径（MaskSensitiveError/sanitizeOpenAIError/sanitizeRelayErrorField），429 限流负载放大了占比；生产错误率低时可忽略，观察 |
| `routeV2EntriesFromCacheWithRouteFilterState` 3.25%（流式） | 4 个样本，内存路由缓存命中路径，量小不动作 |
| GC 标记 ~8% | mixed 实测 `gcBgMarkWorker` 0.16s/6.18%，流式 3.25%；与存活堆和分配速率相关（RSS 采样：前序会话 `docker stats` 510MB，2026-12-11 早些时候），观察 |
| `RemoveDisabledFields` | 现行实现是 `gjson.GetManyBytes` 六路结构化路径（每条 path 各自一次 GetBytes 顶层扫描，最多 6 遍；`relay/common/relay_info.go:1410` 起），且作用在 param_override **之前**的 body（`relay/compatible_handler.go:176` vs :191/:195），与工具修复扫描不是同一字节序列，无法合并；不做 |
| 流式帧手写编码器 | 帧编解码合计 ~12% 流式样本（每帧 Unmarshal 0.08s + Marshal 0.07s，`-peek` 实测），手写编码器只消除 Marshal 一半、透传位（`any`/`json.RawMessage`）必须回退 common.Marshal、转义兼容风险高、绝对 CPU 水位低；转观察 |
| BatchUpdateEnabled | 生产 .env 已开启；但 `DecreaseUserQuotaGuarded`（`model/user.go:1379`）与 `DecreaseTokenQuotaGuarded`（`model/token.go:521`）无视该开关，是每请求同步 UPDATE（mixed profile `gorm.Updates` 0.02s/0.77%），留观察 |
| token 缓存 | 实证命中：MONITOR 3 顺序请求配对窗口 = 请求 1 冷启动 miss（token 回填 eval 14 HSET+2 HSETNX，user 回填 eval 8 HSET+1 HSETNX）后请求 2/3 纯命中（每请求 1×`hgetall token:` + 2×`hgetall user:`；count_tokens 无计费路径故 user 读 2 次，与 relay 全链 4 次不同口径）。miss 必然伴随 `cacheSetTokenAtGeneration` 回填 EVAL，窗口内其余 EVAL 全是 user 配额。profile 中 GetTokenByKey 的 First 均为建连成本（mixed 100%、stream 78%，流式为 30 并发冷启动首波），缓存本体工作正常 |

## 2. 审计发现（证据）

### F1 用户缓存双往返 + 每请求 4 次 HGETALL

- `model/user_cache.go:276 cacheGetUserBase`：先 `RDB.HGetAll`（:280）做完整性检查，随后 `common.RedisHGetObj`（:311）**再次 HGETALL** 同一 key 并反射回填。
- 每请求调用链两次：`middleware/auth.go:527 TokenAuth→GetUserCache`，以及 `model.GetUserQuota`（`service/billing_session.go:599`、`service/quota.go:180`）→ `getUserQuotaCache`（`model/user_cache.go:346-352`）→ `GetUserCache`。`getUserQuotaCache` 唯一调用方是 `GetUserQuota`，后者生产调用点全部 `fromDB=false`（已核）。
- 实测：Redis MONITOR 每请求 4× `hgetall user:79`（/tmp/redis-monitor.log，6 请求窗口 24 条，2026-12-11 18:05）。
- 混合 profile：`gorm.(*DB).First` 0.19s 中该项 0.08s（42%），其中 62% 是建连（见 F2 归因修正）；真实稳态收益 = 每请求省 2 次 Redis 往返 + 1 次整对象反射。

### F2 HasActiveUserSubscription 每请求 SELECT

- `service/billing_session.go:672`：默认 `subscription_first` 偏好（`common.NormalizeBillingPreference` 空设置即落默认，dev user 79 setting 为空实测）下执行 `model.HasActiveUserSubscription`（`model/subscription.go:782`，SELECT user_subscriptions WHERE user_id/status/end_time LIMIT 1）。无任何缓存。
- 触发频率（评审 A 第二轮 P3-4 修正）：`PreConsumeBilling` 在重试循环内受 `relayInfo.Billing == nil` 保护（`controller/relay.go:335`），普通 429 重试复用会话，HasActive 通常**每请求 1 次**，仅 bootstrap recovery / 已结算路径按尝试重置（`controller/relay.go:537`、`relay/compatible_handler.go:56`）。
- 归因修正（评审 B，已复核）：混合 profile 该项 0.08s 中约 0.05s（~62%，复核量级 50%）实为 `stdlib.connector.Connect`（现场建连+SCRAM），SELECT 本体 ~0.03s。真实稳态收益 = 每请求省 1 次 PG 往返 + ~0.2-0.4ms CPU。`trySubscription` 成功后还会再查一次订阅行（`model/subscription.go:1148`），属于消费事务，不可缓存。
- **active 集合/end_time 的全部写点（评审 A 枚举 + 作者逐条复核）**：
  1. `model/subscription.go:593` `tx.Create(sub)`（`CreateUserSubscriptionFromPlanTx`，覆盖支付回调与 AdminBindSubscription）；
  2. `model/subscription.go:846-852` `tx.Model(&sub).Updates({status: cancelled, end_time: now})`（AdminInvalidateUserSubscription）；
  3. `model/subscription.go:897` 硬删（AdminDeleteUserSubscription）；
  4. `model/subscription.go:951-956` `Updates({status: expired})`（ExpireDueSubscriptions 后台循环）。
  其余 `tx.Save`（1043/1063/1069/1077/1223/1559）只改 AmountUsed/NextResetTime/ResetSeq 等，不改 active 集合或 end_time（整行 Save 复活已取消行的并发竞态属既有问题，见 memory `gorm-save-stale-snapshot-reverts-columns`，不在本任务范围）。用户删除不级联 user_subscriptions，无需钩子。

### F3 出站体整包重复扫描

- `relay/tool_history_repair.go:48 mountOutboundBodyForAudit`：`HasOpenAIToolHistoryMarkers`（`relay/common/tool_history_repair.go:60` 定义，调用点 :52）为 true 直接挂载并返回（1 遍扫描）；否则 repair ON 时再 `LooksLikeClaudeMessagesBody`（:79 定义，:56 调用）——repair ON 且**无 OpenAI 标记**的 body（如 Claude 形状）才每 body 2 遍，有标记的 body 只 1 遍。混合 profile 0.04s/60s（~1.5%）。
- repair ON 的渠道整条链路扫得更多：`applyToolHistoryRepair:94` markers、`ToolHistoryRepairSkipReason` claude、`RepairOpenAIToolHistory` 自身解析、再加 mount 两遍；该函数的扫描不在本任务合并范围（见 Task 5 的接口约束）。

### F4 LocateTopLevelJSONString 是剩余最慢扫描器（/v1/responses，Codex 流量）

- `common/json_top_level_replay.go:26`：手写逐字节扫描器 ~90-128MB/s；基准 1.4MB 体 10.7-12.2ms（评审 B 复跑）；调用点 `relay/responses_handler.go:1287`（pass-through 分支）与 `:1564`（opaque replay 分支）互斥，实际每请求最多 1 次。
- 同一 Codex 请求在入口 middleware 还有一次完整旧扫描器扫描：`common.ScanResponsesRequestMetadata`（`middleware/codex_local_compaction_ingress.go:58`），与 `LocateTopLevelJSONString` 共用 `jsonTopLevelScanner` 类型（另有 `responses_request_metadata*.go` 三个文件使用）。只改 Locate 时 Codex 流量仍保留一遍同速扫描，收益按 ~1/2 打折；元数据扫描纳入后续观察。

### F5 流式帧路径 handleClaudeFormat 24-32%（流式 profile）

- `relay/channel/openai.handleClaudeFormat` cum 0.39s/55s；其中 `helper.ClaudeData` 0.30s：`FlushWriter` 0.17s（网络写，本体）、`common.Marshal` 0.07s（每帧事件序列化）、`gin.Render` 0.03s；同路径每帧还有 0.08s `common.Unmarshal`（上游事件解析）。帧编解码合计 ~12% 流式样本，但 429 使真实流占比偏低（30 并发仅 12 条真流），真实每成功请求帧成本约为份额的 2.5 倍。转观察项。

### F6 gorm 稳态写路径（记录，不在本计划改）

- 每请求同步 `LOG_DB` INSERT（RecordConsumeLog/RecordErrorLog）与 `ReserveLegNet` SELECT（`model/quota_refund.go:228`，wallet/subscription/token 三条腿每次计费会话 1-3 次）。日志是计费事实源，异步化属行为变更，风险大于收益；生产 `BATCH_UPDATE_ENABLED=true` 已把 users/tokens 配额 UPDATE 批量化（Guarded 变体除外，见 §1）。本计划不动，留观察。

## 3. 任务

**执行顺序与判定（两轮评审后确定；原 RemoveDisabledFields 预筛与流式编码器砍除，理由见 §1 观察表）：**

| 序 | 任务 | 判定 | 理由 |
| --- | --- | --- | --- |
| 1 | Task 1 `SQL_MAX_LIFETIME` 配置 | 做，**需用户授权** | 实测消掉 mixed 5.8% / stream 16.3% 的建连风暴与每波突发首请求尾延迟；零代码单变量 |
| 2 | Task 2 `LocateTopLevelJSONString` 重写 | 做（收益标注折扣） | 请求路径上的同步 wall-clock 成本（10.7-12.2ms/1.4MB 基准），Codex 大体积流量 TTFB 直接受益；CPU 份额之外的价值 |
| 3 | Task 3 用户缓存单往返化 | 做 | 4→2 Redis 往返/请求；miniredis 命令计数验收，不必每任务重建容器 |
| 4 | Task 4 订阅活跃态缓存 | 做（写透 + 失效，修正口径） | 稳态 SELECT 本体 ~0.03s/60s；真实收益 = 每请求省 1 次 PG 往返 + 每次尝试少一次池等待（不降低突发最大并发连接数）；gorm 回调计数验收 |
| 5 | Task 5 出站体工具标记合并单遍 | 做（限 mount 使用，旧函数不动） | repair ON 流量 2→1 遍扫描；默认流量不回归 |

T1、T2、T3、T4、T5 相互独立。

---

### Task 1: SQL_MAX_LIFETIME 配置建议（无代码；需用户明确授权，生产 .env）

1. `SQL_MAX_LIFETIME` 默认 60s（`model/main.go:363/408`）：PG 池全部连接每分钟重建，每连接 SCRAM-pbkdf2 ≈5ms CPU（流式 profile pbkdf2 13.8% 实测；mixed 中 GetTokenByKey 的 First 100%、订阅检查 62% 是建连）。生产每次 >60s 空闲后的首个请求都要现场付建连+认证，是**每波突发首请求的尾延迟**。建议生产显式设 `SQL_MAX_LIFETIME=1800`。改前先确认：生产容器现网生效值（`docker inspect` 查 env，避免贴出其它敏感值）、PG 侧无连接超时/pooler 策略冲突。`.env` 变更 + 重启才生效——按 AGENTS 属生产变更，**需用户明确授权**，不自行改。
2. dev 侧遗留清理（非生产）：收尾时按 §5 执行。
3. 2026-12-23 回填：用户已授权并落地。`deploy/compose/prod-env-exact.yml:28` 设 `SQL_MAX_LIFETIME: "1800"`（提交 `59d306cf5`），生产容器 env 实测 `SQL_MAX_LIFETIME=1800`。收益复测仍未做，见 `CR-GATEWAY-WHOLE-SYSTEM-PERF-2026-12-11.md` §3 同日期回填段。

- [x] Step 1: 把该建议连同证据写进收尾 CR 与最终汇报，等用户拍板；不自行改生产。（2026-12-23 核：已随 `CR-GATEWAY-WHOLE-SYSTEM-PERF-2026-12-11.md` §3 交付，生产已由用户授权落地）

---

### Task 2: LocateTopLevelJSONString 重写为 jsontext（含偏移捕获）

**Files:**
- Modify: `common/json_top_level_replay.go`（新增基于 jsontext 的 Locate 实现；**旧 `jsonTopLevelScanner` 与 `readJSONString` 等成员保持原样**，`responses_request_metadata*.go` 三个文件与 `ScanResponsesRequestMetadata` 继续使用旧扫描器）
- Test: `common/json_top_level_replay_test.go`（新建，旧实现保留在测试文件作 reference）；`relay/responses_handler_test.go`（新增两处调用点的端到端替换测试，如无该文件则新建）

**机制（已实测验证，go1.27.5）：** 必须用 `common.NewJsonTextDecoder`（内含 AllowInvalidUTF8 + **AllowDuplicateNames**——jsontext 默认拒绝重复键，旧实现接受重复键，裸 `jsontext.NewDecoder` 会让钉子 2 在解码层直接失败）。`ReadToken` 读取结构与键 token；目标值用 `PeekKind() == '"'` 判定后 `ReadValue()` 取**原始字节**（`jsontext.Token` 无 RawString；`Value` 逐字节保留 `\uXXXX`/代理对/非法 UTF-8 原文，已实测无任何规范化），`InputOffset()` 之后的值即 End，`Start = End - len(raw)`，实测 `body[Start:End] == raw` 且起点与 `strings.Index` 一致。非目标值用 `SkipValue`。

**关键实现约束（评审 A 第二轮 P3-1）：**

- `ReadValue` 返回的字节只有到下一次 Peek/Read/Skip 前有效（后续调用会复用缓冲区，实测下一 token 后首字节被覆盖）——必须在继续读之前完成 `String()` 解码或拷贝，不能存 raw 切片延后使用。
- 键名按**解码后**比较（旧实现同语义）；语料要含转义键名（如 `{"model":"v"}`）。
- 64KB 上限按**原始字节**判定（旧实现口径：捕获成功时 raw 长度 ≤ cap+2），新实现应在 ReadValue 后按 `len(raw) > cap+2` 报错，测试钉 ±1 边界；ReadValue/ReadToken 会先物化整个 token，旧「超限键按不匹配降级」的行为在病态大键下由 body 大小限制兜底，任务记录注明。

**语义钉子（等价性对照测试逐条覆盖）：**

1. 根必须是对象（前后空白容忍）；键必须字符串；缺冒号报错；尾逗号报错；`field` 需 TrimSpace 非空。
2. 顶层同名键多次出现：取**最后一次字符串出现**；若最后一次是**非字符串** → 返回 `top-level JSON field %q must be a string`（`json_top_level_replay.go:132-134`，**不是** NotFound）；一次都未以字符串出现才返回 `ErrTopLevelJSONStringNotFound`。
3. `Start/End` 为原始字节偏移（含两侧引号）；`Value` 为解码后的字符串；断言「`body[Start:End]` 原文 === 原 token 字节」。
4. 值超 64KB（`maxTopLevelJSONStringCaptureBytes`）→ 报错；键超 64KB 捕获上限时按旧实现降级行为对齐（不作为目标键匹配）。
5. 非法 UTF-8 容忍（AllowInvalidUTF8）；`\uXXXX`、代理对、转义引号解码值与偏移分别正确。
6. 重复键+嵌套对象里出现同名字段（只认顶层）；嵌套深层大对象 SkipValue 跳过不解析内部；空对象 `{}`。
7. 根值之后尾随垃圾：旧实现 `expectEOF` 报错（错误文案从旧代码读后钉住；jsontext `SkipValue` 实测对尾随内容返回 nil，必须显式在根完成后 `ReadToken` 检查 `io.EOF`）。
8. 嵌套深度：旧实现上限 1000（`skipValue`:455 "JSON nesting depth exceeds 1000"），jsontext 默认 10000。接受 1000→10000 的行为变化（两个上限都拒绝病态深度），在测试与 CR 中注明。
9. `io.ReadSeeker` 读错误原样上抛（不吞成「未找到」）；结束后 `Seek(0)` 契约保留（`responses_handler.go` 后续 `NewBodyStorageReader` 依赖）。
10. 新旧偏移互操作：`metadata.ModelLocation`（旧扫描器产出）与新版 Locate 在同一 body 上的偏移一致（对同一批语料两实现对照）。

- [ ] Step 1: 写上述对照测试（固定语料 + 300 例随机 JSON 文档：随机顶层键序/类型/转义/长度），旧实现先跑绿作为行为快照。
- [ ] Step 2: jsontext 重写 Locate（ReadValue 偏移机制；尾随内容显式检查；非目标键/值 SkipValue）。
- [ ] Step 3: 对照测试对新实现全绿；基准 300KB 与 1.4MB body 旧/新 ns/op（旧实测 ~124MB/s，jsontext 预期 ~180MB/s，约 1.45×）；同时给 `ScanResponsesRequestMetadata` 跑同 body 基准，把 F4 的折扣比例钉在实测上（分流量类：普通 pass-through 收益 100%；Codex turn + pass-through 约 1/2；opaque replay 类接近 0，因其复用 ingress 元数据偏移）。
- [ ] Step 4: `go test ./common ./relay -count=1` 全绿；`relay/responses_handler.go` 两处调用点各加端到端替换测试（模型名替换后 body 逐字节正确）。
- [ ] Step 5: Commit `perf(common): LocateTopLevelJSONString 改用 jsontext 流式跳过`。

**风险：** 中。偏移错位会损坏 /v1/responses 出站体——Step 3 的「原文字节相等」断言 + Step 4 端到端替换测试是硬门槛。

---

### Task 3: 用户缓存单往返化（cacheGetUserBase 去重 + Quota 定向读）

**Files:**
- Modify: `common/redis.go`（从 `RedisHGetObj`:409 抽出 `ApplyRedisHashToStruct(result map[string]string, obj any) error`，`RedisHGetObj` 改为 HGetAll+apply，行为不变）
- Modify: `model/user_cache.go`（`cacheGetUserBase`:276 单次 HGETALL：完整性检查仍按现有 5 项（Role/Quota/SessionEpoch/Status/非空哈希），通过后 `ApplyRedisHashToStruct` 复用同一次结果；`getUserQuotaCache` 改定向 `HGET "Quota"`）
- Test: `model/user_cache_test.go`、`common/redis_test.go`（miniredis 已在 go.mod）

**Interfaces:**
- Produces: `common.ApplyRedisHashToStruct(result map[string]string, obj any) error`（导出；字段映射逐条搬移自 RedisHGetObj：指针空串跳过、gorm.DeletedAt、unsupported field type 文案不变。`Token`/`UserBase` 的字段种类全部在支持范围内，`cacheGetTokenByKey` 不按错误文案分支，均已核）
- Produces: `model.getUserQuotaCache(userId int) (int, error)`：`HGET user:<id> Quota`；`redis.Nil`（字段或键缺失）→ 返回 error（调用方 `GetUserQuota` 按未命中回源 DB）；解析失败 → error 回源。**不变量（写进注释）**：定向读只允许在「缺失 → 回源」语义下使用，禁止把缺失当 0 放行。已知窗口（评审 A 第二轮 P2-2 修正）：`updateUserQuotaCache`（`user_cache.go:393` 起，RedisHSetFieldIfAbsent、无世代校验）可能在键过期后重建只有 Quota 的单字段哈希，定向读会采信旧值；后续全量回填对 Quota 走 **HSETNX**（`common/redis.go:109-111`、`model/user_cache.go:85-123`），对已存在的陈旧字段是空操作——所以窗口维持到 TTL 或下一次 Invalidate，而不是一个请求内。后果有界：stale-low 最长 TTL 误拒，stale-high 由 `DecreaseUserQuotaGuarded` 的 SQL 守卫兜底不透支；这是既有弱点（gift_code.go:126-129 有同款注释），本任务不扩大范围，任务记录注明。可选顺手修：`updateUserQuotaCache` 改捕获世代 + Lua 校验（与 backfill 一致），评审定。

- [ ] Step 1: 写失败测试：`ApplyRedisHashToStruct` 与 `RedisHGetObj` 对同一 map 的输出逐字段一致（Token 与 UserBase 各构造完整 map、缺 Role map、空串指针字段、`gorm.DeletedAt` 有值/空值；错误分支文案不变）。
- [ ] Step 2: 运行确认失败 → 抽取实现 + cacheGetUserBase 单往返。`RedisHGetObj` 保留 `len(result)==0 → "key %s not found in Redis"` 错误（调用方不按文案分支，已核）。
- [ ] Step 3: `go test ./common ./model -count=1` 通过。
- [ ] Step 4: getUserQuotaCache 定向读 + 测试：哈希含 `Quota:"123"` → (123,nil)；键缺失 → err；`Quota` 字段缺失（其它字段在）→ err（不得视为 0）；值非数字 → err。
- [ ] Step 5: miniredis 命令计数证明「单往返」（`miniredis.(*Miniredis).CommandCount()` 为**全局**计数）：断言写成调用前后**差值**（预置缓存、确认窗口内无其他命令），或用 `SetPreHook` 只数 HGETALL。**不需要重建容器**。
- [ ] Step 6: 全量基线 `go test ./controller ./model ./relay/common ./relay/helper ./service ./middleware ./common -count=1` PASS。
- [ ] Step 7: Commit `perf(model): 用户缓存读取单往返化，Quota 走定向字段读`（结尾加 Co-Authored-By 行）。

**风险与回滚：** 低。HGET Quota 的「字段缺失」判定已被测试钉住；回滚即 revert 单提交。

---

### Task 4: 订阅活跃态缓存（消除 user_subscriptions 每请求 SELECT）

**Files:**
- Modify: `model/subscription.go`（`HasActiveUserSubscription`:782 改走缓存；新增内部缓存函数；在 F2 列出的 4 个写点挂失效/写透）
- Test: `model/subscription_cache_test.go`（新建）

**Interfaces:**
- Produces: 语义定义——缓存值为该用户「active 订阅的最大 end_time」（epoch 秒，回源用 `SELECT COALESCE(MAX(end_time),0) FROM user_subscriptions WHERE user_id=? AND status='active'`，参数化查询，不写方言）；`HasActiveUserSubscription = cachedMaxEndTime > now`。到期由时间比较兜住，不依赖失效钩子。Redis 未启用或任何读写错误 → 直接回源 DB，不引入新失败模式。
- Produces: 键 `user:sub_active:<userId>`（字符串，TTL = `common.RedisKeyCacheSeconds()`；与既有内存缓存 `sub:%d`（`GetSubscriptionPlanInfoByUserSubscriptionId`）命名空间区分，后者是进程内缓存语义，勿混用）。
- Produces: **单调写协议（评审 A 第二轮 P2-1，全部填充路径强制）**——缓存值只允许单调不减：创建写透与**读侧 miss 回源回填**统一用 SET-if-greater（Lua 比较后写，带 TTL；不得用裸 SET）；负方向（取消/删除/过期）只 DEL。否则存在「读侧回源读到 0 → 写透已写 T → 读侧把 0 盖回去」的竞态，把有金钱后果的 stale-false 重新引回来。Redis 写失败只记日志，**不得让购买事务失败**（测试要有「Redis 写失败、购买仍成功」用例）。
- 方向性（已核 `service/billing_session.go`）：stale-true（已取消/已删但缓存说 active）无害——trySubscription 拿到 ErrNoActiveSubscription 后 subscription_first 回落钱包、subscription_only 拒绝，均与真值一致；**stale-false（有订阅但缓存说无）有金钱后果**——会话以 WalletFunding 建立后 `Settle` 只作用于钱包，没有 wallet→subscription 事后补正，窗口 ≤ TTL。因此创建路径必须写透而不是 DEL，DEL 只用于把 active 变 false 的方向。
- 触发频率：`PreConsumeBilling` 在重试循环内受 `relayInfo.Billing == nil` 保护（`controller/relay.go:335`），`ResetBillingMetadata` 只出现在 bootstrap recovery（`controller/relay.go:537`）与「已 settled 且额度为 0」（`relay/compatible_handler.go:56`）两条路径——普通 429 重试复用会话，HasActive 通常**每请求 1 次**，特定路径才按尝试（评审 A 第二轮 P3-4 修正）。

- [ ] Step 1: 复核写点清单（F2 已列 4 点；`rg -n 'UserSubscription' model/ controller/ service/ relay/ -g '!*_test.go'` 独立重跑一遍确认无第 5 处）。清单贴进任务记录。
- [ ] Step 2: 写失败测试（SQLite 内存库 + gorm 回调计数，参照仓库既有 callback 测试写法 `controller/secure_verification_lookup_test.go`、`model/channel_sort_test.go`，缓存用 miniredis）：**计数器必须同时注册 `Callback().Query()` 与 `Callback().Row()`（或按 gorm Logger 的 SQL 文本计数 `user_subscriptions`）**——回源 `MAX` 查询走 Row 回调不经过 Query 回调，只数 Query 会在实现错误时真空通过（评审 B 第二轮 P2-1 实测）。回填写缓存必须是**同步 SET**（或测试对缓存键做 Eventually 等待），避免 gopool 异步回填与断言竞争。用例：(a) 无订阅 → false；(b) active 且 end_time>now → true，第二次调用 **两个回调合计 0 次** user_subscriptions 查询；(c) 创建路径写透后立即 true（不等 TTL）；(d) 经取消/删除/过期写路径失效 → false；(e) 到期：把缓存值的 end_time 置于 now 之前 → false（不依赖失效）；(f) Redis 关闭/不可用 → 回源 DB 仍正确；(g) **创建并发回源竞态**：miss 回源读到 0 与写透交错，最终缓存值单调不减（构造读侧回填晚于写透的执行序）；(h) **Redis 写失败、购买仍成功**（写透/失效的 Redis 错误只记日志）。缓存必须是 Redis（跨进程），不得用进程级 sync.Once/map（跨测试污染前车之鉴）。
- [ ] Step 3: 实现，注意时钟域：`HasActiveUserSubscription` 用应用钟（`common.GetTimestamp`），`PreConsumeUserSubscription` 用 DB 钟（`GetDBTimestamp`）——缓存判定与应用钟一致即可，时钟偏差属既有问题，任务记录注明。
- [ ] Step 4: `go test ./model ./service -run 'Subscription|Billing' -count=1` PASS；全量基线 PASS。
- [ ] Step 5: Commit `perf(model): 订阅活跃态走 max(end_time) 缓存，创建写透、取消失效`（结尾加 Co-Authored-By 行）。

**过期 DEL 落点（评审 A 第二轮 P3-3）：** `ExpireDueSubscriptions` 的 `for userId := range userIds` 循环内、每用户 `DB.Transaction` 成功返回之后（`model/subscription.go:992-994` 的错误检查之后）无条件 DEL；DEL 不能放进事务体（读侧会按未提交旧行回填旧 max，虽无害但白做）。

**风险与回滚：** 中。失效钩子挂在 model 函数内部（4 点覆盖全部上层入口）；单调写协议闭合创建方向竞态。最坏情况=漏挂失效导致的 stale-false（钱包扣费无补正）≤ TTL。

**止损线（评审 B 第二轮建议）：** (1) Step 1 枚举若发现第 5 个改变 active 集合/end_time 的写点 → 停；(2) Step 3 基准：热池单次 SELECT（gorm+pgx）与 Redis GET+SET 往返在同环境测差值，若净省 < 0.1-0.2ms（噪声级）→ 停；(3) 任一钩子失败路径无法把 stale-false 上界收敛在 TTL 内 → 停；(4) 反向测试（缓存遇 Redis 错误必须回源、缺失视为未命中）不能以「故意注入错误必红」证明 → 停。停止时 revert 或放弃本任务，其余任务不受影响。

---

### Task 5: 出站体工具标记合并单遍扫描（mountOutboundBodyForAudit）

**Files:**
- Modify: `relay/common/tool_history_repair.go`（新增 `ScanOutboundToolMarkers(body []byte, needClaudeBit bool) (openAIMarkers, claudeLike bool)`：一次 `gjson.GetBytes(body,"messages")` 遍历；每 message 检查 `tool_calls`/`tool_call_id` 的 `Exists()`（**必须 Exists 语义：`{"tool_calls":null}` 也命中**，与旧实现一致，已探针实测）；`needClaudeBit` 为 true 时同循环检查 `content[].type ∈ {tool_use,tool_result,thinking,redacted_thinking}`，并检查顶层 `system` 的 `Exists()`（`{"system":null}` 也算存在））
- Modify: `relay/tool_history_repair.go:48 mountOutboundBodyForAudit`（改用新函数：markers → 挂载返回；否则 `needClaudeBit = info.ChannelSetting.RepairToolHistory`，仅当 repair ON 才求 claude 位再判定）
- **不改** `HasOpenAIToolHistoryMarkers` / `LooksLikeClaudeMessagesBody` 两个旧函数（`applyToolHistoryRepair:94` 等调用方保持原成本，禁止薄封装）
- Test: `relay/common/tool_history_repair_test.go` 追加

**Interfaces:**
- Produces: `relaycommon.ScanOutboundToolMarkers(body []byte, needClaudeBit bool) (openAIMarkers, claudeLike bool)`；旧两函数保持独立实现。

- [ ] Step 1: 写等价性失败测试：对既有 `TestHasOpenAIToolHistoryMarkers` 每条 body 断言 `ScanOutboundToolMarkers(body, true)` 两个返回位分别等于旧两函数独立调用结果；另加：messages 非数组、message 非对象、content 为字符串、body 非 JSON、`system` 存在但无 messages、空 body、`{"tool_calls":null}`、`{"system":null}`；`needClaudeBit=false` 时 claudeLike 恒 false 且不遍历 content。
- [ ] Step 2: 确认失败 → 实现 → `go test ./relay/common ./relay -count=1` 全绿。
- [ ] Step 3: 基准对 1.4MB body（0.5MB 中文 Claude 形状 + OpenAI 工具形状）跑旧 mount 路径 / 新 mount 路径对比，记录 ns/op。
- [ ] Step 4: Commit `perf(relay): 出站体工具标记检测在审计挂载路径合并为单遍`（结尾加 Co-Authored-By 行）。

**风险：** 低。纯读扫描，无状态；与旧函数并存保证其它调用方零变化。

---

### Task 6: 复测、记录、环境收尾

- [ ] Step 1: 全量测试基线：`go test ./controller ./model ./relay/common ./relay/helper ./service ./middleware ./common -count=1`（写命令+退出码进 CR）。
- [ ] Step 2: 重建 dev 镜像（**只重建这一次**，含全部已合入提交；构建带 `HTTPS_PROXY=http://host.docker.internal:7890`，脚本 `scripts/build-docker-local.sh`；工作区有其它会话未跟踪文件时镜像带 -dirty 标，记录来源即可）。端到端 profile 复测按 §4 第 6 条：混合 + 流式各 **≥300s 窗口、负载先跑 60-120s 暖池、repeat ≥2 次交叉比对**，只做「无回归」判定；每任务收益以 Task 内基准/计数为准。
- [ ] Step 3: 前后对比表写入 `docs/reviews/CR-GATEWAY-WHOLE-SYSTEM-PERF-2026-12-11.md`（命令、退出码、profile 文件路径、每项收益与未覆盖项、429 限流对口径的影响、失败路径不计入完整管线成本的说明）。
- [ ] Step 4: 恢复 dev compose 为不带 pprof 覆盖的标准命令（去掉 /tmp/new-api-pprof-override.yml 起的 overlay）；`rm /tmp/new-api-agent-token /tmp/redis-monitor.log`；确认 18005 端口不再 listen（`nc -G 3 -z 127.0.0.1 18005; echo $?` 期望非 0）。
- [ ] Step 5: `git status --short --branch` 收尾检查；提交 CR 文档（单独提交，docs:）。

## 4. Review Focus（评审必须逐条过的失败模式）

1. **不完整哈希 ≠ 未命中**：用户哈希写入是多命令时序（整对象 HSET → HSETNX Quota → HSET-if-greater SessionEpoch），任何「单字段读」把缺失当 0/空放行都会绕过现有防护（Task 3/4 重点）。
2. **缓存方向性**：Task 4 的 stale-false 有金钱后果（钱包扣费无补正）、stale-true 无害；创建路径必须写透，任何方向搞反都是事故。失效钩子完备性由评审独立枚举复核。
3. **字节偏移类重写**：Task 2 的 splice 正确性只有「body[Start:End] === 原 token 字节」级断言才算被测试覆盖；ReadValue 的原始字节保留、结构与键用 ReadToken、尾随内容显式检查是三个关键点。
4. **计费与鉴权语义回归**：Task 4 影响 billing 偏好选择、Task 3 影响预扣额度读取；回归测试要含 wallet↔subscription 回退路径既有用例。
5. **profile 归因外推**：开发负载（小 body、短流、无并发暖池、429 占比高）外推到生产（大 body、长流、9k-41k req/day）的每个收益宣称要标注测量条件；429 使请求侧任务占比虚高、响应/帧侧虚低。
6. **统计功效**：pprof 100Hz 采样，60s 窗口总样本 ~124-259 个，单项收益 2-5 个样本全部在噪声内。**验收不得用同等时长 profile 判差异**——任务级收益以基准（go test -bench）、gorm 回调计数、miniredis 命令计数为准；profile 复测只做「无回归」（≥300s 窗口 + 暖池 + repeat）。

## 5. 收尾清单（执行完成后逐项勾）

- [ ] 各任务：代码+测试+基准/计数证据入各自提交与 CR 文档；被砍任务（RemoveDisabledFields、流式编码器）在 CR 写明砍除原因。
- [ ] 全量测试基线命令+退出码记录。
- [ ] dev 环境恢复标准 compose（无 pprof overlay）、临时文件清理、临时端口关闭确认。
- [ ] 生产未动确认：`git -C . log --oneline -3` 与 prod 容器 build-info 分离状态写明。
- [ ] 观察项移交：SQL_MAX_LIFETIME 授权决策、帧编解码观察项、MaskSensitiveInfo/getModelFromJSONBody 残余成本、ScanResponsesRequestMetadata 后续机会记录。

## 6. 评审修订记录

### 第一轮 · 路线 B（证据与优先级）

- 复核通过：§2 全部可复核数字（First 0.19/0.08/42%、ClaudeHelper children、handleClaudeFormat 0.39/ClaudeData 0.30、EstimateToken 6.18%、MONITOR 4×/请求、F3 代码描述、F2 默认分支）。
- P1-1 采纳：F2 归因修正（62% 建连），Task 4 收益改为「每尝试 1 次 PG 往返」，与 Task 1 去重计数。
- P1-2 采纳：F5 补每帧 Unmarshal 0.08s；流式编码器砍为观察。
- P1-3 采纳：RemoveDisabledFields 已是 gjson.GetManyBytes 单遍，原任务作废。
- P1-4 采纳：TLS 5.02% 全为出站，§1 表述修正。
- P1-5 采纳：§4 第 5/6 条，验收方法改基准/计数为主。
- P1-6 采纳：§1 观察表补 getModelFromJSONBody 残余、MaskSensitiveInfo、routeV2、GC。
- P2-1/2/3/4 采纳：token 缓存论证补强（后经路线 A 修订为反向证明）、Task 3 不变量注释、miniredis 验收替代重建、Task 4 gorm 回调计数与 Redis 跨进程缓存约束。
- P2-5 采纳：Marshal 论据改写（StdMarshal vs V2Marshal 实测 + 转义风险；v1 API Unmarshal 慢 2× 的警示入表）。
- P2-6 采纳：Task 1 升第一优先，生产同样按 60s 回收连接。
- P3 采纳：-dirty 来源说明、负载构成标注、帧编解码合并观察、入站持久连接建议。

### 第一轮 · 路线 A（正确性与语义）

- P1-1 采纳：RemoveDisabledFields「子串语义」基线作废（确认第二遍）。
- P1-2 采纳：F2 写点清单替换为 4 个真实写点（593/846-852/897/951-956）；原 Save 清单只改用量字段。
- P1-3 采纳：删除「结算按订阅补正链路已存在」的错误表述；明确 stale-false 为有金钱后果方向（WalletFunding.Settle 只作用于钱包），创建路径改写透而非 DEL。
- P1-4 采纳：token 缓存结论改用 MONITOR 无回填写 + profile 建连归因 + PG 表扫描增量三重证据（任务 6 前若有疑问可再加计数器）。
- P2-1 采纳：Task 3 定向读的已知窗口与收敛机制写入接口注释与任务记录。
- P2-2 采纳：mount 合并扫描加 needClaudeBit，旧函数保持独立实现，默认流量不回归。
- P2-3 采纳：偏移机制改为 PeekKind+ReadValue（Token 无 RawString，已实测）；补尾随内容/深度上限/错误传播/Seek 契约/新旧偏移互操作 5 条钉子；钉 #2 错误文案修正为 "must be a string"。
- P2-4 采纳：帧编码器砍除（透传位 any/RawMessage 必须回退 Marshal，转义基线复杂）。
- P2-5 采纳：RemoveDisabledFields 与工具修复扫描作用于不同阶段 body（override 前后），不可合并（确认第二遍）。
- P3-2 采纳：F4 补 ScanResponsesRequestMetadata 同速扫描，收益按 ~1/2 打折标注。
- P3-5 采纳：F6 补 Guarded 配额更新无视 BatchUpdateEnabled 的事实。
- P3-6/7/8 采纳：命名统一为 ApplyRedisHashToStruct、时钟域与缓存键命名注明。
- P3-1/3/4/9 采纳：F3 行号修正、TLS 归属修正、Marshal 论据修正、无法核实项标注。

### 第二轮 · 路线 A（复评）

- P0 清零、P1 清零。
- P2-1 采纳：Task 4 单调写协议——所有填充路径（创建写透 + 读侧 miss 回填）统一 SET-if-greater，负方向只 DEL；否则读侧回填可把写透值盖回 0，重新引入有金钱后果的 stale-false。补「创建并发回源竞态」「Redis 写失败、购买仍成功」测试。
- P2-2 采纳：Task 3 已知窗口表述修正——回填对 Quota 走 HSETNX 不修复陈旧字段，窗口维持到 TTL/Invalidate，不是「一个请求内」；后果有界（stale-low 误拒 ≤TTL、stale-high 由 SQL 守卫兜底）。
- P3-1 采纳：Task 2 机制写死 `common.NewJsonTextDecoder`（AllowDuplicateNames 必需，jsontext 默认拒绝重复键）；补 ReadValue 生命周期（下个 Peek/Read/Skip 前必须拷贝）、转义键名语料、64KB 按原始字节 ±1 边界、物化说明。
- P3-3 采纳：Task 4 过期 DEL 落点（每用户事务成功后、循环内）；写透提交前可见=stale-true 无害分析确认；确认无第 5 类写路径（续费=新建行、升级/降级只写 users.group）。
- P3-4 采纳：F2 触发频率修正（通常每请求 1 次，特定路径才按尝试）。
- P3-5 采纳：§1 措辞修正（GetManyBytes 每条 path 各一次顶层扫描；GC 6.18%；TLS 4.24-5.02%；SQL_MAX_LIFETIME 预期值按复测确认）。
- P3-6 采纳：token 缓存归因改为「miss 与建连同窗，冷启动并发波与 TTL 过期均可解释」。
- P3-7 采纳：Task 2 Files 补 relay 侧端到端测试文件。

### 第二轮 · 路线 B（复评）

- P0 清零、P1 清零（其 P1-1 ReadValue 生命周期已由路线 A 第二轮 P3-1 的同一修订覆盖）。
- P2-1 采纳：Task 4 验收计数器必须同时注册 Query 与 Row 回调（回源 MAX 查询走 Row 回调，只数 Query 会真空通过）；回填写缓存改为同步 SET 或断言语义加 Eventually。
- P3 全部采纳：§1 token 行精确化（HSET/HSETNX 拆分、mixed 100%/stream 78%、count_tokens 口径）；TLS 行重分组（握手 2.70% 含 P-384 验签 1.16% + 记录层 ~2.3%，429 因果未单独证明）；F4 分流量类折扣 + ScanResponsesRequestMetadata 基准；GC 行 RSS 采样时间注明；F3「repair ON 且无 OpenAI 标记的 body 才 2 遍」；Task 3 CommandCount 差值口径；Tech Stack Marshal/Unmarshal 分开表述。
- 止损线采纳：写入 Task 4 风险段落（4 条）。

**P0-P2 清零判定**：路线 A 第二轮 P2-1/P2-2 与路线 B 第二轮 P2-1 均已修订，两位评审的复评条件（「修掉这两条后可按 P0-P2 清零放行」「两项最小修订完成后即可清零」）已满足。方案冻结，开始实施。
