# CR-MULTI-DIM-REVIEW-2026-12-12 全维独立评审（性能之外：正确性 / 计费 / 安全 / 并发资源）

日期：2026-12-12。触发：用户在全系统性能优化收尾后要求「再次评审本项目还有其他问题吗」。
方法：四路独立只读评审员（新提交对抗性正确性、计费/配额/订阅并发、安全、并发与资源生命周期）
+ 主审逐条复核。**所有 P0/P1 与列出的 P2 均由主审重新读码验证**；子代理报告中行号失实或
机制不成立的主张已剔除；未做真机故障注入（未连真实 DB/Redis 集群、未打真实上游）。

计数口径：同一机制跨多个文件合并为一条；「已知维持」「已验证修复」不计入新发现数。

**结论：P0 = 0；P1 = 2（均为新发现）；P2 = 15（14 新 + 1 已知维持）；P3 = 16。**

## 1. P1（新发现）

### P1-1 计费：多 handler 在上游回报 usage 后失败时不结算，controller 整笔退款（漏扣）

- 位置：`relay/claude_handler.go:220-229`；同族 `relay/audio_handler.go:67-73`、
  `relay/embedding_handler.go:83-88`、`relay/rerank_handler.go:98-104`、
  `relay/image_handler.go:113-119`、`relay/responses_handler.go:1628-1633`、
  `relay/gemini_handler.go:299-304`（embedding 分支）。
- 机制：`DoResponse` 返回 `(usage, error)` 时这些 handler 直接 return，不调用
  `settleUsageAfterResponseError`；controller 错误 defer（`controller/relay.go:266-278`）
  对整笔预扣执行 `Refund`。对照：OpenAI 文本路径 `relay/compatible_handler.go:221-227`
  与 Gemini chat `relay/gemini_handler.go:217-221` 已调用 settle。
- 可达性（已复核样例）：`POST /v1/messages` 无渠道类型过滤（`router/relay-router.go:103`）；
  AWS Converse 支持 Claude 格式输入且在流错误时返回带 `state.Usage` 的错误
  （`relay/channel/aws/converse.go:1006-1063,1164,1279`）；Gemini 适配器错误时返回
  usage 且注释明确写「外层 relay 会结算这部分用量」（`relay/channel/gemini/relay-gemini.go:1830-1839`）；
  Dify（`relay-dify.go:436`）、讯飞（`relay-xunfei.go:205`）、Ali（`ali/adaptor.go:266`）、
  Cohere（`relay-cohere.go:219`）、Ollama（`stream.go:313,316`）、xAI（`text.go:85`）、
  Zhipu（`relay-zhipu.go:306-308`）同形态。Vertex/OpenAI-终端两处置信子审计，未逐文件复核。
- 失败场景：上游已输出部分内容并回报 usage 后断流 → 该 usage 被丢弃 → 整笔预扣退还 →
  客户端拿到部分内容但计费 0。`responses` 路径的适配器在错误时返回 `(nil, err)`
  （`relay-responses.go:1407-1428`），补 settle 前还需渠道侧不再丢弃累计 usage。
- 复核：已复核（handler 覆盖盘点、退款 defer、AWS/Gemini 返回链均逐一读码）。无回归测试覆盖
  （全仓 `settleUsageAfterResponseError` 仅 2 个调用点 + 1 个测试注释）。

### P1-2 并发：全局配置切片热更新无锁整体替换，与请求路径构成数据竞争

- 位置（写侧）：`model/option.go:489-491`（`common.EmailDomainWhitelist = strings.Split(...)`）、
  `:706-707`（`AutomaticDisableKeywords` → `setting/operation_setting/operation_setting.go:24-37`
  两段式「先赋空切片再 append」）、`setting/operation_setting/payment_setting_old.go:43-49`
  （`PayMethods = loaded`）。
- 读侧（无锁）：`controller/misc.go:411` 遍历 EmailDomainWhitelist、`:264` 读 `setting.Chats`；
  `service/channel.go:74` 遍历 AutomaticDisableKeywords；`controller/topup.go:28-51`
  （`payMethods := PayMethods` 后 `append`，cap 有余时写入共享底层数组）。
- 机制：写侧持有 `OptionMapRWMutex` 只保护 OptionMap 本身，不保护这些独立全局切片；
  读侧无任何同步。Go 内存模型下整 slice 头（ptr/len/cap）三字写非原子，撕裂读可越界 panic；
  两段式赋值期间读者可看到空/半截列表（自动禁用关键词短暂失效、支付方式短暂为空）。
  同文件已有正确范式：`setting/operation_setting/status_code_ranges.go:35-46` 的
  `atomic.Pointer[[]StatusCodeRange]`。
- 触发：管理员保存配置或 `SyncOptions` 每 60s 重载（`main.go:107`）与注册/充值/中继流量并发。
  概率低但属于未定义行为，`-race` 可报。
- 历史：`docs/reviews/CR-RUNTIME-FLAG-RACES-2026-11-26.md:61-67` 已把这些列为「待单独设计」，
  但未覆盖请求侧读写对验证；本条为落实该遗留。
- 复核：已复核（三处写点与三处读点均读码；append 共享数组风险按 Go 语义成立）。

## 2. P2（14 新 + 1 已知维持）

### 计费 / 配额 / 订阅（4 新）

| # | 位置 | 机制与场景 | 复核 |
| --- | --- | --- | --- |
| P2-1 | `model/user.go:1295-1343`（批量先改缓存）、`:1379-1403`（守卫直查 DB）、`model/token.go:521-549`；生产 `BATCH_UPDATE_ENABLED=true`（`deploy/compose/prod-env-exact.yml:24`，间隔 5s） | 缓存已含增量而 DB 未落：退款后立即重试准入看到高值、守卫按旧 DB 值拒绝 → 伪 403（≤5s）；反向：缓存失效期间回源读到未落库的高值 → 守卫放行新扣减 → flush 后余额可为负，正是守卫要防的 | 已复核 |
| P2-2 | `model/utils.go:246-302`（任何 error 一律 requeue，无幂等标记） | `result.Error != nil` 不证明 UPDATE 未提交；连接错误但已提交时重投使增量二次入账（多退/多扣）。仓内正确范式：`model/usedata.go:266-289` 的 AttemptToken 回读、`model/quota_refund.go:31-42` 去重记录 | 已复核 |
| P2-3 | `model/user_cache.go:349-367`（定向读）、`:404-416`（HSETNX 无世代）、`model/user.go:1192-1217`（读库后延迟回填） | 充值失效（`user_cache.go:450-468` INCR 世代 + DEL）与迟到 HSETNX 交错 → 重建仅含 Quota 的陈旧哈希 → 定向读采信至 TTL(60s) → 刚充值用户被误判额度不足。方案评审二轮已记录「键过期」窗口，本条把可达路径扩到「充值 DEL + 迟到回填」，且代码注释声称的「全量 GetUserCache 兜底」对 Quota 不成立（全量回填对 Quota 也是 HSETNX）。stale-high 由 SQL 守卫兜底不透支 | 已复核 |
| P2-4 | `model/subscription.go:596-602`（写透失败仅 SysLog）、`:804-818`（单调 Lua）、`:858-877`（读侧） | 写入失败且缓存已有负值 0（无订阅用户首次计费必写入，TTL 60s）→ 购买成功后 ≤60s 内仍判无订阅 → subscription_first 回落钱包：用户已付费的请求再次从钱包扣费。单调协议无法自愈（写透值从未落缓存，负值命中即返回）。测试未覆盖「写透失败 + 既有负缓存」 | 已复核；时序为代码推断，未做故障注入 |

### 并发与资源（10 新）

| # | 位置 | 机制与场景 | 复核 |
| --- | --- | --- | --- |
| P2-5 | `relay/channel/cohere/relay-cohere.go:124-208`、`zhipu/relay-zhipu.go:201-322`、`tencent/relay-tencent.go:150-215`、`cloudflare/relay_cloudflare.go:60-120`、`volcengine/tts.go:264-296`、`xunfei/relay-xunfei.go:338-381` | 自建 scanner/WS 循环无空闲超时；共享扫描器有 300s ticker（`relay/helper/stream_scanner.go:214,501-503`），这些路径没有。`RELAY_TIMEOUT` 默认 0（`common/init.go:125`），`ResponseHeaderTimeout` 只封顶响应头。上游发完头后静默挂死 → handler 永久阻塞，goroutine、上游连接与渠道并发租约（`controller/relay.go:221`）不释放，该渠道挂满后不可用 | 已复核 |
| P2-6 | `relay/channel/openai/relay-openai.go:570`（usageMu）、`:613`（RealtimeTools 锁外写）、`:728-729`（音频格式锁外写）、`:739`（target 侧 CountTokenRealtime 锁外） | realtime 双读协程对 `info.RealtimeTools`/`InputAudioFormat`/`OutputAudioFormat` 的读写不同步（读侧 `service/token_counter.go:318,331,349-351`）。切片头撕裂可 panic，计数撕裂致计费偏差。2026-10-27 修复声明称已纳入临界区，实际写入点在锁外（残留） | 已复核 |
| P2-7 | `model/usedata.go:207-210`（全局锁）、`:258-285`（锁内无超时 DB 事务）；请求侧 `model/log.go:499-503` | 周期刷盘持 `CacheQuotaDataLock` 跑无 ctx 事务；DB 阻塞时所有 `LogQuotaData` 协程排队堆积，关闭路径（`main.go:287-298`）也要先抢同一把锁，30s 超时形同虚设 | 已复核 |
| P2-8 | `service/task_polling.go:625-698`、`controller/midjourney.go:33-90` | 两条任务主循环裸跑，无按轮 recover（同仓 `RunMaintenanceTickSafely` 未用）；一次 panic 后 gopool 吞异常、循环静默死亡，异步任务结算/清扫/退款停摆且无告警 | 已复核 |
| P2-9 | `controller/channel_upstream_update.go:703-711` | 上游模型巡检**首轮**裸调用（后续轮才包 MaintenanceTickSafely），首轮任何 panic 直接终止整个进程 | 已复核 |
| P2-10 | `service/codex_credential_refresh_task.go:41-52` | Codex 凭证自动刷新循环两处均无 recover（同包 `npm_cli_version_cache.go:68-76` 有现成范式）；panic 后凭证到期不再刷新 | 已复核；可 panic 输入未构造 |
| P2-11 | `relay/channel/baidu/relay-baidu.go:236-247,262-276` | token 距过期 <1h 时每请求起一个无条件刷新 goroutine（无 singleflight），`http.NewRequest` 无 ctx、共享 client 整体超时 0；高流量 + OAuth 端点慢时刷新风暴 | 已复核 |
| P2-12 | `model/main.go:229-245`（MySQL DSN 无超时参数）、`:178-181`（backgroundDB 不加 ctx）；热路径样例 `model/channel.go:662-668`、`model/user.go:1295`、`model/log.go:305` | 驱动默认 dial/read/write timeout 全 0、调用不带 context：DB 网络黑洞/锁表时每个请求在等槽/读处无界阻塞，客户端断开无法取消，DB 恢复前不自愈 | 代码事实已复核；端到端后果未实测 |
| P2-13 | `controller/channel-test.go:1497-1500` + `setting/operation_setting/monitor_setting.go:48-59` | 巡检间隔 `math.Round(frequency)` 无下限：配置 0.4 或 0 → Sleep(0) → 背靠背全量渠道巡检（两次全量 DB 查询/轮），日志与 DB 被刷爆。配置写入无语义钳制 | 已复核 |
| P2-14 | `service/billing_session.go:125-186`（WaitPendingRefunds 仅测试引用）、`main.go:275-305`、`common/gopool.go:16`（无任务数上限） | SIGTERM 后退出不等 gopool 派生的退款/看板聚合任务：在途退款可能未提交（有 recordRefundFailure 日志），最近聚合增量可能丢失；DB/Redis 故障时 fire-and-forget 任务无界堆积。部分已知（2026-11-14 CR），「退款等待接口生产零调用」为本轮确认 | 已复核 |

### 安全（1 已知维持）

| # | 位置 | 内容 | 复核 |
| --- | --- | --- | --- |
| P2-15 | `controller/user.go:198-213`、`middleware/auth.go:78-91` | 登出只清客户端 cookie，服务端会话不吊销（30 天 cookie 有效期内窃取的会话仍可用），仅改密/禁用/轮换 SESSION_SECRET 才失效。`CR-MULTI-AGENT-REVIEW-2026-11-14.md` §25.3 记录为维持设计 | 已复核（现状与文档一致） |

## 3. P3（16 条，摘要）

新发现（13）：

1. `common/json_top_level_replay.go:85-92`：`ReadValue` 在 64KB 上限检查前整体缓冲超长 model 值（受请求体 128MB 上限约束，仅内存放大）。
2. 同文件 `:79`：键长上限按「解码后长度」判定，旧实现按「raw 字节」；注释声称口径一致不准确。现调用方 field 均为 "model"，差异不可达。
3. `relay/common/tool_history_repair.go:129`：repair ON 且标记在首位时不再提前退出（claude 位不会被 mount 使用却继续全扫）；旧 mount 路径该形状更快。基准只覆盖了无标记形状，此方向未测。
4. `common/pprof.go:15-19`：`percent[0]` 未判空、错误即 panic，裸 `go common.Monitor()`；生产未启用 ENABLE_PPROF，仅诊断环境；另无 pprof 文件数量上限。
5. `service/tokenizer.go:14-53`：`tokenEncoderMap` 以请求模型名为键、无上限无淘汰；未知模型缓存的是共享默认 codec，增长慢但无界。
6. `controller/telegram.go:45,62`：`telegramUsedAuth` 注释称有懒惰清理，代码无任何 Delete/Range；Redis 未启用时每次登录永久增一条（Redis 路径有 24h TTL）。
7. `model/token.go:338-371` + `model/token_cache.go:146-180`：管理端 `includeBilling` 绝对写已有 cache generation 守卫（比子代理描述窄）；残余形态为 bump 与写之间的并发 HINCRBY 可能被拒而静默丢增量。
8. `service/task_billing.go:57,303-420`：任务失败退款/下调不回退 `used_quota`/`quota_data`（统计高估，不影响余额）。
9. `service/billing_session.go:400-434`：初始预扣 lost-ack 无账本/对账记录（机制成立，未做故障注入——未核实）。
10. `model/subscription.go:957-996` 硬删订阅与在途请求交错：`applyUserSubscriptionDeltaTx` NotFound → Settle 早退，令牌预扣靠错误 defer 退（未核实端到端金额）。
11. `model/subscription.go:147-155`：计划缓存失效只清本进程 L1（TTL 300s），多实例下配额周期判定陈旧。
12. 裸类型断言 `usage.(*dto.Usage)`：`relay/audio_handler.go:73`、`relay/image_handler.go:134,137`、`relay/claude_handler.go:248`；OpenAI 路径（`compatible_handler.go:228-231`）有守卫，此处无。是否会 nil 未构造（未核实）。
13. `model/channel.go:1082-1116` 渠道轮询锁清理函数零调用；`common/rate-limit.go:45-70` reservationBook 无独立清扫；`pkg/perf_metrics/flush.go:13-24` 刷盘循环无按轮 recover；`model/channel_cache.go:110-126` 刷新在途时 10ms 无上限自旋（四项同族合并）。

已知维持（3）：

14. `controller/custom_oauth.go:345`：仅 RootAuth 的 discovery 用裸 http.Client（信任边界，2026-10-21 CR 记录）。
15. `common/init.go:87-89` + `logger/logger.go:106-107`：日志目录 0777、文件 0644、名称可预测（依赖 umask/部署身份）。
16. `common/gin.go:254-297`：ApiError 仅对 DB 错误签名脱敏，其余内部错误回显（RelayError 链路另有 MaskSensitiveInfo）。

## 4. 已验证修复的历史问题（抽查）

- `http.Request.Clone` 丢 SSRF 标记：已修（`controller/video_proxy.go:178-184,635`）。
- 改密/重置吊销旧会话：epoch 与密码同事务（`model/user.go:771-799`），鉴权统一比对。
- 结算后重放禁止：`constant.ContextKeyUsageSettledBeforeRelayError` + `shouldRetry`（`controller/relay.go:966,2553`）。
- realtime WS 双重扣费：已修（`service/quota.go:242-264`、`service/billing_session.go:56-123`、`relay/websocket.go:62-68`），回归测试齐备。
- 桌面 OAuth handoff：10 分钟一次性 + 确认码 + 会话世代绑定。

## 5. 未覆盖范围

- 前端（web/default、web/classic）、desktop（Tauri）、部署脚本与 CI 配置未评审。
- 未连真实 MySQL/PG/Redis 集群与主从切换，未做故障注入；P2-4/P2-12/P3-9/P3-10 的时序为代码推断。
- `/v1/responses` Codex 复杂路径仅覆盖已列点，未做全端点模糊测试。

## 6. 建议处理顺序

1. P1-1（计费漏扣，影响收入）：先给 Claude/audio/embedding/rerank/image handler 补
   `settleUsageAfterResponseError`（与 OpenAI 路径同一门禁语义），再逐渠道确认错误时
   不丢累计 usage；补「错误前已回报 usage」回归测试。
2. P1-2（数据竞争）：按 `status_code_ranges.go` 范式把请求侧读取的全局切片改为
   `atomic.Pointer`（或整体快照），写入侧单点发布。
3. P2-3/P2-4（我刚落地缓存的两处边界）：注释修正 + 迟到回填加世代守卫（复用
   `userCacheBackfillScript`）；订阅写透失败时补一次 DEL 兜底。
4. 其余 P2 按区域批量修：计费 P2-1/P2-2（批量幂等与守卫口径）、并发 P2-5～P2-10
   （超时与 recover，多数有现成范式可复用）、可靠性 P2-12/P2-14。
5. P3 随版本收口，不单独开轮。
