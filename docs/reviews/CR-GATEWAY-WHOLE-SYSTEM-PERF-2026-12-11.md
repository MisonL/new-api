# CR-GATEWAY-WHOLE-SYSTEM-PERF-2026-12-11 全系统性能审计与 Go 内优化落地记录

日期：2026-12-11（采样与实施均当日）。执行：Claude（主会话）+ 两条独立评审路线 × 两轮复评。

## 0. 范围与结论速览

在已落地的两项热路径优化（564d74a8b 选渠 jsontext 探测、c15e4af6c EstimateToken
快速路径）之后，对网关做全系统 CPU profile + Redis MONITOR + gorm 计数审计，把
证据支持、且可在 Go 体系内无行为风险落地的优化全部实施：

| 提交 | 任务 | 验收证据 |
| --- | --- | --- |
| de08b09ce | LocateTopLevelJSONString 重写为 jsontext（/v1/responses Codex 路径） | 等价性对照测试（固定语料 + 300 例随机文档 + 偏移逐字节断言）；基准 357KB 消息数组 130→194 MB/s（2.76ms→1.84ms），巨型字符串形状 20→56 MB/s |
| d6952bccb | 用户缓存读取单往返化 + Quota 定向读 | miniredis CommandCount 差值断言（cacheGetUserBase 一次 HGETALL）；每请求 user 哈希读 4×HGETALL → 1×HGETALL + 1×HGET |
| 2527ffc6f | 订阅活跃态 max(end_time) 缓存（创建写透、取消/删除/过期 DEL、SET-if-greater 单调协议） | gorm Query+Row 双回调计数：二次调用 0 次 user_subscriptions 查询；9 个场景全绿（含并发回填单调性、Redis 故障回源、写失败不影响购买） |
| dbfbd24ea | 出站体工具标记检测在审计挂载路径合并单遍（mountOutboundBodyForAudit） | 新旧逐位等价测试（22 body × repair 两态）；挂载真值表 6 例；基准 2000 消息普通体 4.2-4.5ms→3.4-3.6ms（-20%），分配 1.71MB→0.94MB（-45%） |

Task 1（生产 `SQL_MAX_LIFETIME`）是配置级建议，**未动生产，等用户授权**，见 §3。

完整实施方案与两轮评审修订记录：
`docs/superpowers/plans/2026-12-11-gateway-whole-system-perf-optimization.md`
（该目录被 .gitignore 的 `plans` 规则忽略，评审历史浓缩在本文 §5）。

## 1. 审计方法与基线

- 环境：完全隔离开发栈（容器 new-api-dev-isolated-new-api-1，PostgreSQL + Redis，
  端口 127.0.0.1:3001），镜像基线 c15e4af6c-dirty（-dirty 来自其它会话的未跟踪
  文件 `setting/sensitive_test.go`，非本任务改动）。
- 采样：ENABLE_PPROF（overlay /tmp/new-api-pprof-override.yml，18005→8005，收尾
  已撤）+ `go tool pprof` 100Hz；Redis MONITOR 记录命令序列；容器日志计数。
- 负载（当日 18 时前后）：
  - 混合非流式 60s：/v1/messages 0.52MB 中文 ×40、/v1/chat/completions ×60、
    count_tokens ×32，约 2.2 rps；CPU 2.59s 样本 / 4.32%；60 成功 / 72 个 429。
  - 流式 55s：/v1/messages stream ×30 并发；CPU 1.23s 样本 / 2.24%；
    12 成功 / 18 上游限流。
- 429 口径影响：失败路径占比放大请求侧任务（错误脱敏、TLS 重连），压低响应侧
  （帧编解码）；收益宣称全部标注测量条件（§2 各条）。
- 统计功效声明：60s 窗口 pprof 总样本仅 ~124-259，单项 2-5 样本差异在噪声内。
  每项收益的验收一律用基准/计数（go test -bench、miniredis CommandCount、gorm
  回调计数）；端到端 profile 复测只做「无回归」判定（≥300s 窗口 + 暖池 + repeat）。

## 2. 审计发现与处置

| 发现 | 证据 | 处置 |
| --- | --- | --- |
| F1 用户缓存双往返 | cacheGetUserBase 先 HGetAll 校验再 RedisHGetObj 二次 HGETALL；MONITOR 实测每 relay 请求 4× hgetall user:79 | 已做（d6952bccb） |
| F2 subscription_first 默认偏好下每请求 SELECT user_subscriptions | billing_session.go:672 → model.HasActiveUserSubscription；mixed profile 0.08s，其中约 62% 实为建连（见 Task 1） | 已做（2527ffc6f），收益口径 = 每请求省 1 次 PG 往返 + ~0.2-0.4ms CPU |
| F3 repair ON 且无 OpenAI 标记的出站体被完整扫两遍 | mountOutboundBodyForAudit 串行调 HasOpenAIToolHistoryMarkers + LooksLikeClaudeMessagesBody；mixed profile 0.04s/60s | 已做（dbfbd24ea），仅 mount 路径合并，旧函数不动 |
| F4 LocateTopLevelJSONString 手写扫描器 ~90-128MB/s | 基准 1.4MB 体 10.7-12.2ms；调用点 responses_handler.go:1287/:1564 互斥 | 已做（de08b09ce）。折扣：同一 Codex 请求在 ingress 还有一次 ScanResponsesRequestMetadata（同速旧扫描器），该处纳入观察 |
| F5 流式帧编解码 ~12% 流式样本 | handleClaudeFormat cum 0.39s/55s；每帧 Unmarshal 0.08s + Marshal 0.07s | 观察。手写编码器只消除 Marshal 一半、透传位必须回退 common.Marshal、转义兼容风险高、绝对水位低 |
| F6 gorm 稳态写路径 | 每请求 LOG_DB INSERT、ReserveLegNet 1-3 次；Guarded 配额 UPDATE 无视 BatchUpdateEnabled | 记录不改。日志是计费事实源，异步化属行为变更 |
| PG 连接池 60s 回收 → 建连 + SCRAM | 流式 profile pbkdf2 13.8%；mixed GetTokenByKey First 100%、订阅检查 ~62% 为 stdlib.connector.Connect | Task 1 配置建议（需授权），见 §3 |
| 出站 TLS 4.24-5.02%（mixed） | 100% 为 persistConn.addTLS→clientHandshake，与 429 下连接重建同窗（因果未单独证明） | 无代码动作；Task 1 生效后预期同降，复测确认 |
| RemoveDisabledFields | gjson.GetManyBytes 六路（每路一次顶层扫描），且作用在 param_override 之前的 body，与工具修复扫描不同字节序列 | 不做（两轮评审确认无法合并；原「预筛」任务作废） |
| common.Marshal 换 jsonv2 直用 | 同机 1.4MB 结构体 StdMarshal 5.7-6.1ms vs V2Marshal 6.4-9.6ms；v1 兼容输出差异 | 不做。附带事实：v1 Unmarshal 比 v2 直连慢 ~2×，common.Unmarshal 已是 v2，勿改回 |
| MaskSensitiveInfo 2.70% | 全部落错误路径，429 负载放大占比 | 观察 |
| GC ~6.18%（mixed）/3.25%（stream） | gcBgMarkWorker；与分配速率相关 | 观察（本次四项合并后分配已降，无独立动作） |
| token 缓存 | MONITOR 配对窗口证实 miss→回填→命中正常；miss 与建连同窗 | 无需动作 |
| syscall ~15% | 网络读写与 PG/Redis I/O 本体 | 不动作 |

## 3. Task 1：SQL_MAX_LIFETIME 配置建议（2026-12-11 记录为待授权；2026-12-23 回填为已执行）

- 现状：`SQL_MAX_LIFETIME` 默认 60s（model/main.go:363/408）。生产（prod-665e2b9dd）
  同样每 60s 回收 PG 池全部连接；每连接 SCRAM-pbkdf2 ≈5ms CPU，>60s 空闲后的首个
  请求现场付建连+认证，是每波突发请求的尾延迟。
- 建议：生产 `.env` 显式 `SQL_MAX_LIFETIME=1800`。改前需确认生产容器现网生效值
  （docker inspect，避免贴敏感 env）与 PG 侧无连接超时/pooler 冲突。
- 边界：`.env` 变更 + 容器重启才生效，属生产变更，**未获授权不执行**。预期收益 =
  mixed 5.79% / stream 17.07% 的 DB.conn 份额消除（含其间的 TLS 握手重连放大），
  以授权后复测为准。

**2026-12-23 回填（只读复核）**：该项已在生产执行，不再是待授权状态。证据：`deploy/compose/prod-env-exact.yml:28` 写有
`SQL_MAX_LIFETIME: "1800"`，由提交 `59d306cf5 chore(deploy): SQL_MAX_LIFETIME 显式化（生产 1800s 生效，dev 对齐）` 引入；
生产容器 `new-api` 的 `docker inspect` env 现网值实测为 `SQL_MAX_LIFETIME=1800`。上文「默认 60s、每 60s 回收全池」的描述
仅对未设该变量的部署成立，2026-11-12 起的正式部署不再成立。本节原收益估算（mixed 5.79% / stream 17.07% 的 DB.conn 份额）
未按新配置复测，仍视为未验证。

## 4. 逐项实施与验收

### 4.1 Task 2 · LocateTopLevelJSONString → jsontext（de08b09ce）

机制：`common.NewJsonTextDecoder`（内含 AllowInvalidUTF8 + AllowDuplicateNames，
后者必须——jsontext 默认拒绝重复键而旧实现 last-wins）。目标值 `PeekKind()=='"'`
后 `ReadValue()` 取原始字节（逐字节保留 \uXXXX/代理对/非法 UTF-8，实测无规范化），
`Start = InputOffset() - len(raw)`；raw 只在下一次 Peek/Read/Skip 前有效，读取后立即
解码。非目标值 `SkipValue()`。根完成后显式 ReadToken 检查 io.EOF，尾随内容按旧文案
报错。旧 jsonTopLevelScanner 保留给 responses_request_metadata*.go（观察项）。

验收：`go test ./common -count=1` 全绿，其中对照测试把新实现与旧实现逐字节输出
（found/错误类别/location/Value）对比：固定语料 ~29 例（含转义键、重复键 last-wins、
末次非字符串 → must be a string、64KB ±1 边界、`body[Start:End]===raw` 硬断言、
ReadSeeker 错误传播、Seek(0) 契约、与 metadata 偏移互操作）+ 300 例随机文档。
已知差异（钉进测试）：嵌套深度上限 1000→10000，1001 层旧报错新通过、10001 层两者
都拒。

基准（本机 -count 多次取中位）：357KB messages 数组 130→194 MB/s；1.4MB 巨型单
字符串 20→56 MB/s；分配 332KB→276KB。收益按流量类折算：普通 pass-through 100%；
Codex turn + ingress 双扫约 1/2；opaque replay 接近 0（复用 ingress 元数据偏移）。

### 4.2 Task 3 · 用户缓存单往返（d6952bccb）

- `common.ApplyRedisHashToStruct` 从 RedisHGetObj 反射回填循环逐字抽出；
  RedisHGetObj = HGetAll + Apply，行为不变（等价测试 + DeletedAt 写入端跳过断言 +
  非指针/不支持类型错误文案钉住）。
- `cacheGetUserBase` 单次 HGETALL：完整性检查（Role/Quota/SessionEpoch/Status/非空）
  与字段回填基于同一份快照。
- `getUserQuotaCache` 定向 `HGET user:<id> Quota`；不变量（写进注释与测试）：任何
  缺失/非法一律 error → 调用方回源 DB，禁止当 0 放行。
- 已知窗口（评审 A 二轮 P2-2 修正入注释）：updateUserQuotaCache 可能在键过期后重建
  单字段哈希，定向读采信旧值至 TTL/Invalidate；后果有界（stale-low 误拒 ≤TTL、
  stale-high 由 DecreaseUserQuotaGuarded SQL 守卫兜底）。既有弱点，本任务不扩大。

验收：miniredis `CommandCount` 差值断言第二次调用整窗口 1 条命令；
TestCacheGetUserBaseRejectsIncompleteHash 逐个删字段必须 miss；
TestGetUserQuotaCacheDirectedRead 四态。实测换算：relay 全链 user 哈希读
4×HGETALL → 1×HGETALL + 1×HGET。

### 4.3 Task 4 · 订阅活跃态缓存（2527ffc6f）

语义：缓存「active 订阅最大 end_time」（`user:sub_active:<uid>`，TTL =
SyncFrequency），判定 `值 > now`——到期由时间比较兜住，不依赖失效钩子。回源
`SELECT COALESCE(MAX(end_time),0) ... WHERE user_id=? AND status='active'`（gorm
参数化，三库兼容）。写协议单调（评审 A 二轮 P2-1）：创建写透与读侧回填统一 Lua
SET-if-greater；取消/硬删/过期只 DEL。方向性：stale-true 无害（trySubscription 拿
ErrNoActiveSubscription 回落钱包），stale-false 有金钱后果（WalletFunding.Settle 无
wallet→subscription 补正），故创建方向必须写透。4 个写点全覆盖（评审 A 枚举 + 作者
逐条复核，无第 5 处）；Redis 任何错误 → 回源/仅记日志，购买事务不受影响。

验收：`model/subscription_cache_test.go` 9 例全绿，含：二次调用 0 次回源（Query+Row
双回调计数——回源 MAX 走 Row 回调，评审 B 二轮实测只数 Query 会真空通过）；过期靠
时间不靠失效；创建写透立即生效；取消/删除/清缓存；过期任务清缓存；Redis 关闭回源；
单调回填（setIfGreater(T) 后迟到写 0 不盖回）；Redis 挂掉仍判定正确。

### 4.4 Task 5 · mount 合并单遍（dbfbd24ea）

`ScanOutboundToolMarkers(body, needClaudeBit)` 一次 messages 遍历同时得出两位，
Exists 语义与旧函数逐位一致（tool_calls:null / system:null 也算存在）；
needClaudeBit=false 时不遍历 content（与旧实现短路一致）。旧两函数原样保留，
applyToolHistoryRepair 等调用方成本不变。

验收：22 body × repair 两态等价对照 + 挂载真值表 6 例 + nil info。基准（2000 消息、
无 system、无标记、repair ON——旧实现完整两遍的形状）：4.2-4.5ms → 3.4-3.6ms，
1.71MB/2038 allocs → 0.94MB/2024 allocs。首轮基准误把 body 带 system（两路径都
O(1) 短路，测不出差异），修正为真实收益形状后复测。

## 5. 方案评审记录（浓缩）

流程按 AGENTS §13：两路独立评审（路线 A 正确性与语义、路线 B 证据与优先级），各两轮。

- 第一轮 B（证据与优先级）：F2 建连归因修正（62%）；TLS 全为出站；RemoveDisabledFields
  已是 gjson 多路扫描、作废；验收方法改为基准/计数为主（60s 窗口统计功效不足）。
- 第一轮 A（正确性与语义）：HasActive 写点替换为 4 个真实写点；删除「结算按订阅补正
  链路已存在」的错误表述（stale-false 有金钱后果 → 创建必须写透）；ReadValue 偏移机制
  与 5 条语义钉子；mount 合并加 needClaudeBit 且旧函数不动。
- 第二轮（复评）：A 路 P0/P1 清零；补 Task 4 单调写协议（SET-if-greater 闭合读侧回填
  盖回竞态）、Task 3 已知窗口精确化（HSETNX 不修复陈旧字段，窗口 = TTL）、
  NewJsonTextDecoder/AllowDuplicateNames 写死。B 路 P0/P1 清零；补 Task 4 验收必须
  Query+Row 双回调；止损线 4 条入 Task 4。
- 判定：两位评审的复评放行条件满足，方案冻结后实施。实施期间未偏离方案；Task 5 基准
  形状修正在 §4.4 注明。

## 6. 端到端复测（无回归判定）

**方法**：新镜像 dbfbd24ea 部署于隔离开发栈（ENABLE_PPROF overlay，18005→8005）；
负载与基线同形状（0.52MB 中文体；混合 = /v1/messages:chat:count_tokens 按 40:60:32
每 60s 节奏 ≈ 2.2 rps 目标；流式 = /v1/messages stream 30 并发）；暖池 90s 后，
混合 300s ×2 轮 + 流式 300s ×2 轮，profile 100Hz 300s 窗口与负载并发采集。
驱动与产物：/tmp/new-api-perf/（run_profiles.sh、after-{mixed,stream}-{1,2}.pprof、
load-*.json）。

**口径声明（评审 §4 第 5/6 条要求）**：复测窗口内上游渠道显著变慢——0.52MB 请求
平均延迟约 30s，混合实测 0.10-0.14 rps（基线 2.2 rps），成功率从基线 45% 升到 95%+
（TimeoutError 49/660、20/660 等）。网关在窗口内大部分时间等上游，混合窗口总样本
仅 3.50s / 2.67s（基线 2.59s/60s），绝对 CPU% 与基线**不可比**；本复测按冻结口径
只做「无回归、无新热点」判定，不宣称端到端提升（每项收益以 §4 的基准/计数为准）。

| 窗口 | 样本 | CPU 份额 | 请求与结果 |
| --- | --- | --- | --- |
| mixed-1 | 3.50s | 1.17% | 660：messages 179×200+21 超时，chat 272×200+28 超时，count 160×200 |
| mixed-2 | 2.67s | 0.89% | 660：messages 192×200+8 超时，chat 288×200+12 超时，count 160×200 |
| stream-1 | 9.74s | 3.25% | 274：242×200 + 32 超时 |
| stream-2 | 9.32s | 3.11% | 442：439×200 + 3 超时 |

**改动函数的窗口份额（cum）**：

| 函数 | mixed-1 | mixed-2 | stream-1 | stream-2 | 对照 |
| --- | --- | --- | --- | --- | --- |
| model.cacheGetUserBase | 1.71% | 0.37% | 0.21% | 0.64% | 基线为 2×HGETALL 实现 |
| model.HasActiveUserSubscription | 0.57% | 0.75% | 0.41% | 0.32% | 基线与 gorm First 混合约 3% |
| relay.mountOutboundBodyForAudit | 1.43% | 2.25% | 5.54% | 4.94% | 基线 0.04s/60s（~1.5%，132 请求）；份额差异来自流式窗口请求密度（274-442 请求 vs 混合 ~30）与 0.52MB 单字符串体的固有 gjson 扫描成本，新旧同为单遍 |
| service.EstimateToken（对照） | 12.29% | 13.86% | 6.57% | 7.40% | c15e4af6c 后基线 ~6.2%（混合），无回退 |
| openai.handleClaudeFormat（对照） | — | — | 12.22% | 12.34% | 基线流式 31.7%（429 口径不可直接比） |
| gorm.(*DB).First（对照） | 2.00% | 0.75% | 2.16% | 3.22% | 基线混合 7.3%（含 62% 建连），下降 |

**判定**：四轮窗口 top 函数全部为 syscall（网络 IO）、UTF-8 rune 解码
（EstimateToken/JSON 字符串）、jsonv2 Unmarshal、gjson 扫描、gorm 执行——与基线
同类，未出现新热点；改动函数份额小且不高于其旧实现同类成本；gorm First 份额下降
（订阅缓存生效）；EstimateToken 无回退。**无回归。**

**未覆盖**：LocateTopLevelJSONString（de08b09ce）服务于 /v1/responses Codex 路径，
本轮端到端负载不含该端点，其验收以 §4.1 的等价性对照与基准为准。

## 7. 测试基线与环境收尾

- **全量基线**（HEAD=dbfbd24ea）：
  `go test ./controller ./model ./relay ./relay/common ./relay/helper ./service ./middleware ./common -count=1`
  → 8/8 包 ok，退出码 0（日志 /tmp/new-api-perf/baseline-final.log）。
- 早前一次同命令在 middleware 出现既有 flake（与本轮改动无关，见 §8 观察项）：
  TestRedisModelRateLimitSuccessQuotaIsAtomicUnderConcurrency 单测 -count=5、
  整包 -count=1 ×3 均绿。
- **dev 环境恢复**：`docker compose -f deploy/compose/dev-isolated.yml --env-file
  deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api`（不带 pprof
  overlay）；build-info commit=dbfbd24ea（-dirty 来源：其它会话未跟踪文件
  setting/sensitive_test.go，全程未触碰）；/api/status 200；18005 已关闭
  （nc -G 3 -z 退出码 1）。
- **临时产物**：已删 /tmp/new-api-agent-token（token 秘密）、/tmp/redis-monitor.log、
  /tmp/new-api-pprof-overlay.yml；无残留 monitor/负载/pprof 进程。复测证据
  （四份 pprof、负载计数 JSON、基线日志）保留在 /tmp/new-api-perf/。

## 8. 生产状态与移交

- 生产未动：容器仍为 new-api-local:prod-665e2b9dd（代码 d3ed8bb18），本计划全部改动
  只在 dev 分支与隔离开发环境。发布是另一次授权动作。
- 移交项：Task 1 SQL_MAX_LIFETIME 授权决策；ScanResponsesRequestMetadata 后续机会；
  帧编解码观察；Guarded 配额 UPDATE 未走 BatchUpdate；RemoveDisabledFields 六路扫描；
  MaskSensitiveInfo 错误路径占比。
- **既有测试环境缺口（本次定位，未修）**：middleware 成功配额并发测试在 8 包并行
  （go test 默认包级并发）CPU 争抢时偶发失败——迟到协程的预占在其它请求落账后执行，
  进入 `redisSuccessQuotaScript`（middleware/model-rate-limit.go:49 起）的窗口解析
  分支，而 miniredis v2.38 的 Lua 沙箱 os 库只有 clock 没有 time（lua.go:303），
  `os.time` 必报 "attempt to call a non-function object"。真实 Redis 提供 os.time，
  生产不受影响；即该分支在 miniredis 下从未被真正覆盖。originating 35b747bd2，
  与本轮改动无关。
- **mount 扫描预筛观察**：mountOutboundBodyForAudit 在 0.52MB 单字符串体上约
  2.25ms/请求（gjson 对 "messages"/"tool_calls"/"content" 的多次子串扫描）。
  可考虑 `bytes.Contains` 预筛，但 gjson 按解码后键名匹配（`"tool_calls"`
  转义形态会绕过预筛），需转义安全的预筛设计，本轮不做。
