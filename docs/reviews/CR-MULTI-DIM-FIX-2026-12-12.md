# CR-MULTI-DIM-FIX-2026-12-12 全维评审问题修复记录

日期：2026-12-12。对应评审：`CR-MULTI-DIM-REVIEW-2026-12-12.md`（P0=0；P1=2；P2=15；P3=16）。
本文记录全部处置：逐条修复、回归测试（含 RED 验证）、刻意保留项与理由、验证结果与边界。

## 0. 提交清单（11 个功能提交 + 1 个文档提交）

| 提交 | 覆盖项 |
| --- | --- |
| 21ba167b7 | P1-1 计费：handler 错误路径按已观测 usage 结算；Gemini/OpenAI 渠道不再丢弃部分用量；零值 usage 收敛为 nil 保持重试语义 |
| 939310cf0 | P1-2 配置切片原子快照（邮箱白名单/自动禁用关键词/支付方式/聊天列表）+ 充值页 append 前复制 |
| c2f5dc52c | P2-3 额度回填世代守卫 + 注释修正；P2-4 订阅写透失败 DEL 兜底 |
| 4200758b2 | P2-1 批量额度与守卫口径一致（定向落盘 + 回源叠加）；P2-2 刷盘批号幂等、失败整批重试、标记表迁移 |
| b9b8873c0 | P2-5 cohere/zhipu/tencent/cloudflare 空闲超时读取器 + xunfei/volcengine WS 读截止时间 |
| ec062c49c | P2-6 realtime 双读协程共享字段写纳入同一临界区 |
| cde95e662 | P2-8/9/10 维护循环按轮 recover（任务轮询/Midjourney/上游巡检首轮/Codex 凭证刷新）；P2-13 巡检间隔钳到 ≥1 分钟 |
| 4d9b51972 | P2-11 百度 token 后台刷新按 key 去重 + 30s 请求时限 |
| 88bae806d | P2-12 MySQL `timeout=10s` / PG `connect_timeout=10` DSN 连接建立超时 |
| d70d2db5e | P2-7 看板刷盘锁外执行；P2-14 关停等待在途退款；P2-15 登出递增会话世代 |
| e04a9215b | P3-10 来源结算失败仍结算令牌腿；P3-8 任务退款/下调对称回退 used_quota（不动请求计数） |
| cb556adf9 | P3 扫尾：pprof 不杀进程+文件上限、tokenizer/telegram 缓存上限与清扫、令牌增量 IfPresent、渠道轮询锁与预约账本清扫、perf 刷盘 recover、渠道缓存等待上限、mount 提前退出恢复、Locate 注释口径、日志权限 0750/0640 |
| （见 §5） | P2-12 修正：PG DSN 无查询串时连接超时改为 url.Parse 组装（部署冒烟发现的自我引入缺陷） |
| 903a8d902 | P3-11 落地：订阅计划缓存失效跨实例生效（版本化键名，保留项转已修） |
| 8931aad00 | P3-9 落地：预扣来源不确定失败落持久化对账记录（幂等账本按成本折中，见 §4） |
| 62f2afa09 | 性能移交项：元数据扫描 readJSONString 分块化，Codex 入口 2.2-2.5×（见 §6） |
| 5c4e6a190 | 中间件既有 flake 根治：限流窗口字典序比较替代 os.time（见 §6） |

## 1. 关键语义变化（发布前必读）

1. **错误路径计费**：上游已回报 usage 后失败（流中断/转换失败/终止帧缺失/写客户端失败）
   的尝试现在按已观测 usage 结算，不再整笔退款。零值 usage 仍整笔退款并允许换渠道重试，
   `ContextKeyUsageSettledBeforeRelayError` 语义不变。
2. **登出**：Logout 现在递增会话世代，该用户**全部已签发会话（含其它设备）立即失效**。
   这是与改密一致的既定机制；吊销失败只记日志、登出本身不失败。
3. **批量刷盘**：新增表 `batch_update_flush_batches`（AutoMigrate 自动创建）；失败周期
   整批挂起重试（批号稳定），不再逐条重排。关闭流程的 pending 计数包含挂起周期。
4. **任务结算**：任务失败退款与差额下调现在同步回退用户/渠道 `used_quota`；
   `quota_data` 看板聚合的负向调整仍按既有窗口语义（见 §4 保留项）。
5. **数据库 DSN**：未显式配置时自动追加连接建立超时；显式配置一律不覆盖。

## 2. 回归测试与 RED 验证（全部在提交前执行）

| 修复 | 测试 | RED 方式（回退实现后确认变红） |
| --- | --- | --- |
| P1-1 | `/v1/messages` 经 Gemini 渠道：首帧 usage、次帧转换失败 → 按观测 usage 扣费（controller/relay_claude_partial_usage_settle_test.go） | 移除 settle 调用 → FAIL；渠道 usage 丢弃阶段另有一次真实 RED |
| P1-2 | 充值页底层数组全容量比较；设置快照并发读写 + `-race` | 去掉 append 前复制 → FAIL（共享数组被写入） |
| P2-1 | 守卫看到在队充值增量/先落盘在队扣减/令牌同构/回源叠加（4 例） | 去掉三处接线 → 4 例全 FAIL |
| P2-2 | 同批号重试恰好应用一次；缺失目标丢弃其余照常提交 | 去掉幂等判定 → FAIL（二次入账） |
| P2-3 | 失效后迟到回填被拒绝 | 退回裸 HSETNX → FAIL |
| P2-4 | 写透失败（go-redis Hook 注入）后负缓存被删除、立即判 active | 去掉 DEL 兜底 → FAIL |
| P2-5 | 读取器单测 4 例；cohere 静默挂死须在超时内以错误收尾 | 去掉接线 → 挂死 5s 判红 |
| P2-7 | 慢速刷盘期间 LogQuotaData 不被阻塞 | 锁内执行版本实测阻塞 400ms 判红 |
| P2-13 | 间隔表驱动（0/0.4/-3 → 1 分钟） | — |
| P2-15 | 登出后 session_epoch 递增 | 去掉调用 → FAIL |
| P2-11 | 16 并发刷新合并为一次；完成后可再次调度 | — |
| P2-12 | DSN 追加/不覆盖/密码含 '?' 的表驱动 | — |
| P3-10 | 来源结算失败后令牌腿照常结算 | 提前返回 → FAIL |
| P3-8 | 退款/下调后 used_quota 与实际一致且请求计数不变 | — |
| P3-3 | 等价性测试收窄口径（claude 位在 openAIMarkers 命中后不再计算） | — |

## 3. 验证结果

- 全量基线：`go test ./controller ./model ./relay ./relay/common ./relay/helper ./service
  ./middleware ./common ./setting/... ./pkg/... ./logger -count=1` → 23 包 ok，退出码 0
  （日志 /tmp/new-api-fix/final-baseline.log）。
- `-race`：./common ./setting/... ./model ./controller 全 ok 无 DATA RACE 告警；
  `-race ./relay/channel/openai -run 'Realtime|Wss'` ok。
- `go vet`：主包全绿。
- dev 镜像重建（提交 cb556adf9 之上）并部署后：`batch_update_flush_batches` 迁移生效、
  /api/status 200（见 §5）。

## 4. 刻意保留项（不修改，理由在案）

1. **P3-9 初始预扣 lost-ack**（已按折中落地，见 8931aad00）：区分确定性失败（余额不足/
   无订阅，直接失败）与不确定失败（连接类错误，扣减可能已提交而回执丢失）；后者落带
   requestId 的持久化对账记录供人工核对。完整的幂等账本会给每个请求增加一次事务写，
   与热路径成本冲突，按此折中处理。
2. **P3-11 订阅计划缓存跨实例**（已落地，见 903a8d902）：失效 INCR 全局版本、读取按
   版本前缀键名，旧键在其它实例上自然 miss；Redis 未启用按 0 处理退化为旧 TTL 语义。
3. **P3-14 RootAuth discovery 的 SSRF**：内网 IdP 的 OIDC discovery 是 root 的合法
   使用场景（企业自建 Keycloak 等），按既有信任边界保留。
4. **P3-16 ApiError 内部错误回显**：数据库错误签名已统一脱敏；其余为本服务自有文案，
   全量屏蔽会吞掉可操作的校验错误。
5. **P3-1 ReadValue 超长值瞬态缓冲**：受请求体上限约束，放大系数约 ×2，无累积。
6. **quota_data 看板聚合的任务退款负向调整**：聚合按窗口落盘，负向回退会改变既有窗口
   语义；used_quota 已对称修复，看板聚合保留窗口语义。
7. 任务计费的令牌层失败重试、订阅结算回退等既有语义未动。

## 5. 运行环境与边界

- 生产（prod-665e2b9dd / 代码 d3ed8bb18）全程未动；发布是另一次授权动作。
- dev 隔离环境重建为含本批修复的镜像并重启冒烟。部署冒烟发现并拦下一个本批
  自我引入的缺陷：`ensurePostgresConnectTimeout` 对**无查询串**的 DSN（dev 正是
  这种）直接拼接 "&connect_timeout=10"，参数粘进库名（库名被解析成
  "new-api-dev&connect_timeout=10"），容器启动即崩。已改为 url.Parse 组装查询
  参数并补无查询串回归用例；该修正经「重建镜像 → 强制重建容器 → build-info /
  /api/status / 迁移表存在」三步验证后才算收口。单测只覆盖了带查询串的形态，
  库名污染的失败路径只有真实部署能暴露。
- 本批含 `batch_update_flush_batches` 迁移（AutoMigrate），部署冒烟核对了表已创建。
- 未覆盖：真实 MySQL/PG/Redis 集群与主从切换、真实上游的流中断端到端注入、
  多实例部署下的缓存一致性实测。以上项的语义覆盖以单测/模型测试为准（见 §2）。
- 遗留观察（来自评审 CR，非本批范围）：`ScanResponsesRequestMetadata` 同速扫描器、
  流式帧手写编码器、`RemoveDisabledFields` 六路扫描、Guarded 配额在极端窗口的行为观察。

## 6. 第二轮推进（同日）

- **元数据扫描分块化**（62f2afa09）：首轮性能计划移交的
  `ScanResponsesRequestMetadata`（Codex turn / compact 入口，旧手写扫描器
  ~110-116MB/s）。pprof 显示逐字节 `readJSONString` 占其 CPU ~83%；
  改为 `bufio.ReadSlice` 分块扫描，块内顺序完成控制字符/转义/`\uXXXX`
  校验，仅跨块边界回退 readByte。0.86MB Codex 形请求体 7.5-7.8ms →
  3.1-3.8ms（229-279MB/s，2.2-2.5×）。差分测试：逐字节参照 + 固定语料 +
  1200 例随机转义组合 + 64KB 缓冲边界，值/捕获位/错误文案/偏移完全一致；
  既有 1900 行元数据测试全绿。
- **限流窗口 flake 根治**（5c4e6a190）：成功配额脚本用 `os.time` 解析条目，
  miniredis 沙箱没有该函数（只有 clock），窗口解析分支在测试环境从来无法
  通过、8 包并行调度下偶发 500。改为服务端统一写入 UTC 定宽 RFC3339、
  脚本用字典序比较（定宽 UTC 字典序即时间序），不再依赖 os.time；新增
  窗口边界测试（窗口外旧条目放行、窗口内拒绝）首次真实覆盖该分支，
  原并发用例 `-count=5` 稳定通过。滚动升级期间旧版本本地时区条目短暂
  混排（偏保守多拒），随窗口过期。
- 全仓 `go test ./...`：70 包 ok、22 包无测试、退出码 0。

## 7. 第三轮推进（同日）

- **RemoveDisabledFields 预筛单遍化**（3141b228f）：六路 `gjson.GetManyBytes`
  各做一次顶层扫描（0.6MB 普通体 1.3-1.5ms）→ `gjson.ParseBytes().ForEach`
  单次遍历，命中即真（重复键任一出现即算存在）。基准 0.35-0.5ms（3-4×）。
  否决方案（如实记录）：jsontext 校验式 SkipValue 因完整语法/UTF-8 校验
  反而更慢（1.6-3.3ms），实测后弃用。
- **RemoveDisabledFields 删除路径改 sjson 原地编辑**（aabd322fd）：命中可删
  字段时不再整包 Unmarshal→map→Marshal 重编码（0.86MB 体 4.4-7.4ms、1.4MB
  分配、键序/转义/空白全被重排），改为逐字段 `sjson.DeleteBytes`，非目标
  字节原样保留。基准 4.4-7.4ms → 1.05-1.15ms（4-6×）。`stream_options`
  清空后连对象删除、任何删除失败整体回退原 body，与旧实现净行为一致；
  顶层重复键只删首个命中的边界差异已在注释与本 CR 记录。畸形输入不在
  等价契约内（全部生产调用点均为自有 Marshal 产物），单独钉「不报错
  不 panic」。
- **P1-1 残余核查（桥接路径）**（7e455b033）：`OaiResponsesToChatStreamHandler`
  错误返回改为携带已观测 usage（与文本路径一致）。但如实结论：该 handler
  的客户端写帧经 gin.Render、写错误被吞掉，usage 又只在终态事件累计，
  现状下「usage 已观测 + 同函数内错误」无可构造路径——本项为防御性一致性，
  不宣称修复可观测漏洞；原评审该处的「渠道侧不再丢弃累计 usage」残余
  在核实后仅存在于理论路径。测试侧尝试用失败 writer 构造时序失败，因
  Render 吞错而不可达，已撤除该测试并记录。
- 全仓 `go test ./...`：70 包 ok，退出码 0。

## 8. 第四轮推进（同日）：收口项与生产配置

- **计划缓存版本号 1 秒进程内缓存**（19e7fefd0）：版本读取在订阅扣费的每次
  预扣路径上，直查 Redis 多一次往返；1 秒本地缓存把往返降到每实例每秒一次，
  跨实例失效传播 ≤1 秒（旧实现为各实例 TTL，最长 300 秒），本实例 bump
  立即覆盖本地缓存。miniredis CommandCount 断言窗口内零查询、过期后恢复。
- **元数据扫描 64KB 缓冲池化**（ce8d88f06）：sync.Pool 复用 bufio.Reader，
  分配 709KB/op → 177KB/op（-75%）；时间在本机噪声内无可辨差异。
- **请求内用户快照（评估后不做，留档）**：TokenAuth 已把用户缓存快照写入
  上下文（WriteContext），理论上预扣可复用它省 1 次 Redis HGET（~0.1-0.2ms/
  请求）。但预扣准入的新鲜度语义会从「读时现取」放宽到「中间件时点」，
  而钱包结算腿（WalletFunding.Settle → DecreaseUserQuota）无 SQL 守卫，
  透支保护依赖准入的新鲜度——属计费一致性改动，收益与风险不成比例，
  按「需独立评审」暂不实施。
- **生产 SQL_MAX_LIFETIME=1800（已执行，用户授权）**：
  - 注入链：`prod-env-exact.yml` 用 `environment: !override` 整体替换环境，
    只改 `.env` 不生效，必须加进 overlay 的精确清单；已在清单内新增
    `SQL_MAX_LIFETIME: "1800"`（带日期与理由注释）。
  - 执行：备份 `.env` 与 overlay 到 `.deploy-backups/20261212-sql-max-lifetime/`
    （gitignored）；按 AGENTS §7 命令 `up -d --no-deps new-api` 重建。
  - 验证：容器 env 含 SQL_MAX_LIFETIME=1800；build-info 仍为
    prod-665e2b9dd（镜像未重建，只有环境变量变化）；/api/status 200；
    healthy；启动日志无 fatal/panic。
  - 回滚：恢复 `.deploy-backups/` 中的 overlay 后用同一命令重建即可
    （.env 未改动）。
- 变更后 dev 全量 profile 复核与生产连接池效果抽样：见 §9。

## 9. 第四轮验证记录

- **生产连接池证据**（SQL_MAX_LIFETIME=1800）：容器重建 2 分钟后，
  `pg_stat_activity` 仍有一个空闲连接存活，backend_start 为启动时刻
  （旧行为下 60s 到期即被关闭）——回收已停止，直接见证生效。
- **dev 变更后 profile 抽查**（镜像 19e7fefd0，暖池 60s + 混合/流式各
  300s；上游本次依旧慢：混合 0.12 rps、流式 0.8 rps，40/291 超时）：
  - 混合窗口样本 2.69s/0.90%：top 仍为 syscall 14.9%、UTF-8 rune 解码
    ~18%、jsonv2 字符串解码 17.5%、EstimateToken 16.4%——与既有基线同类；
  - 流式窗口样本 14.46s/4.82%：syscall 25.2%、futex 8.9%、AppendQuote 7.0%；
  - 本轮改动函数份额均 ≤1%（RemoveDisabledFields 0.74%/0.97%、
    cacheGetUserBase 1.86%/0.55%、HasActiveUserSubscription 0.37%/0.69%），
    版本号读取与扫描器分块路径未进入 top——无新热点、无回归。
  - 口径限制同前：上游延迟与成功率波动使绝对 CPU% 不可与历史窗口直接
    比较，本抽查只做「无新热点/无回归」判定。
- dev 环境已恢复标准 compose（pprof overlay 撤除、18005 关闭），临时
  token 与 overlay 文件已删除，无残留负载进程。

## 10. 第五轮推进（同日）：EstimateToken 字节快路径实验（否决）

- 背景：profile 中 UTF-8 rune 解码仍占混合窗口 ~18%（中文负载）。
- 方案：对常见 CJK 区段做字节前缀判定（E5-E9 必在 4E00-9FFF；E4 需次字节
  ≥B8；E3 81/82 为假名区；EA/EB/EC/ED 按韩文边界；续字节、代理区、截断
  一律回退逐 rune 解码），先内联实现、后抽独立函数两种形态。
- 受控测量（GOMAXPROCS=1、多轮取最小值，排除本机其它会话负载的干扰）：
  中文形状仅 +6%，代码形状 **-37%**（非命中分支与调用开销抵不过跳过多字节
  解码的收益）；多线程下曾出现 +1.8× 的「收益」经复测确认为环境噪声。
- 处置：按证据否决并回退（`git checkout --` 仅回退本人本轮未提交改动，
  归属已确认），未进入生产代码；保留新增的任意字节差分测试与参照基准
  （195c73162）作为未来尝试的回归网。教训与既有 memory 一致：微优化
  必须在受控条件下 A/B，跨会话噪声会伪造收益。

## 11. 第五轮推进（同日）：前端包体基线测量（只读，未改代码）

- 范围：两个前端各跑一次 `bun run build`（default-exit=0、classic-exit=0），
  对 dist 产物做字节测量；不涉及源码修改。
- web/default（Rsbuild）：dist 共 17MB；入口 `index-*.js` 2.8MB 原始
  /783,281 B gzip；`lib-react` 213KB/68,813 B gzip；dist 内无 `.map`。
- web/classic（Vite）：dist 共 19MB；`index` 3.2MB 原始/968,522 B gzip；
  `semi-ui` 1.7MB/490,684 B gzip；`visactor` 2.2MB/623,003 B gzip；
  `markdown-core` 188,205 B gzip；`Setting` 117,637 B gzip；无 `.map`。
  index.html 预加载链（entry preload）= index + react-core + semi-ui +
  markdown-core + toast/auth-widgets/Status，首屏 JS 合计约 1.9MB gzip；
  `visactor` 不在预加载链——图表已由 LazyVChart 动态引入，按需加载。
- 服务方式：两套 dist 均经 `embed.FS` 编进 Go 二进制（`ThemeAssets`），
  `static.Serve` + `gin-contrib/gzip` 在线压缩（DefaultCompression），
  哈希文件名 + `Cache-Control: max-age=604800`（一周），静态路径豁免
  Web 全局限流（middleware/rate-limit.go:205）。
- 候选优化与取舍（记录在案，未实施）：
  - 构建期预压缩（dist 内生成 `.gz` 并让静态层按 `Accept-Encoding` 直发）：
    省掉缓存未命中时对 1-3MB chunk 的在线压缩 CPU；但浏览器缓存一周 +
    文件名哈希，命中率极高，收益只落在版本切换/首次访问；实现要动
    embed 资源校验（validateFrontendReleaseAssets）与主题 FS 包装，收益
    与改动面不成比例，暂不做。
  - classic 入口 946KB gzip 的进一步拆分：entry 已按 vendor 分组拆分到位，
    主 chunk 体积来自路由与页面代码本身，继续拆需要改页面加载架构，
    需单独立项。
- 结论：前端侧无与后端同量级的「低风险纯收益」项，本轮不做代码改动；
  若后续做，顺序为先预压缩后入口拆分，均需独立评审。

## 12. 第六轮推进（2026-12-13 凌晨）：请求体读取预分配与选渠探测跳值改造

- 归因（对 after4 profile 重新挖到调用链级）：mixed 窗口 `v2.Unmarshal`
  19.33% 全是 660 个请求体解码，其中 `jsonwire.ConsumeStringResumable`
  17.47% 是逐 rune 的 UTF-8 校验；`CreateBodyStorageFromReader → io.ReadAll`
  7.43%。stream 窗口 `decodeModelRequestFields → jsontext SkipValue` 4.15%，
  同样是对被跳过内容做逐 rune 校验。
- 引擎决策（先测后动）：中文重负载（~0.8MB ClaudeRequest）v2 4.95ms vs
  v1 9.27ms、ASCII 2.08ms vs 2.71ms（GOMAXPROCS=1、五轮最小值）——v2 在
  两种形状都优，解码引擎不动；常驻基准补中文语料（5f78ee224），防止后续
  按 ASCII 口径误判。
- W6-1 请求体读取按 Content-Length 预分配（462e739dd）：432KB body 读取
  内核 250µs→98µs（2.5×），分配 22→4 次、字节 −53%；声明长度超 8MB 限幅
  按未知处理（谎报不放大内存），读取上限仍由 LimitReader(maxBytes+1) 决定；
  与旧实现逐字节对照的语料矩阵 + 两次故障注入确认能变红。实测 mixed 窗口
  CreateBodyStorageFromReader 0.20s→0.09s（−55%）。
- W6-2 选渠探测改字节级跳值（53c52ab92）：新增
  common.ProbeTopLevelStringFields，与元数据扫描共用池化字节扫描器，被跳过
  的值不做 UTF-8 校验；目标字段（model/group）仍完整解码、非法 UTF-8 照旧
  替换为 U+FFFD；重复键/ null / 根必须为对象 / 尾随内容报错等契约不变，
  中间件错误文案保持不变。与 jsontext 参照实现 50 形状差分矩阵（含深嵌套、
  截断、坏转义、超长值）+ 哨兵错误 + 故障注入；两处已记录差异：跳过的内容
  不校验 UTF-8（本意），目标值超 64KB 捕获上限显式报错（谎报防护）。实测
  stream 窗口每请求 2.06ms→1.47ms（−29%）；mixed 窗口 wash（0.04→0.05s），
  与微基准结论一致。
- 总账（mixed 同 660 请求窗口）：总样本 2.69s→2.33s（−13%）；
  scanObject 0.19→0.11s；ConsumeStringResumable 0.47→0.28s（探测侧校验
  消失 + 运行间方差，只能归因一部分）。
- 口径限制：两轮 stream 吞吐不可比（291 请求 + 40 超时 vs 498 请求 0 超时），
  绝对值只做 per-request 对比；mixed 两轮请求数相同，绝对秒可对比。
- 遗留候选（记录在案，未做）：
  - 跳值路径的字级（SWAR）扫描：`readJSONString` flat 0.62s 已是 stream
    跳值主成本，字级检测控制字符/反斜杠理论上还能压 2-3×，但收益 ≤3%
    stream CPU，复杂度与回归面不成比例；
  - gzip 在线压缩（flate.writeByte mixed 1.72%）：SSE 逐帧压缩是带宽与
    CPU 的产品取舍，不属性能专项可单方面决定；
  - AppendQuote（stream 4.58%，帧解码转义）：协议转换固有成本。
- 运维备忘：手工造负载令牌时，`tokens.key` 存储形态是无 `sk-` 前缀、无
  连字符的原始 key（TokenAuth 会去前缀并按 `-` 切段取第一段查库）；本轮
  曾因格式不符得到 record not found，改用整行复制既有令牌的格式后冒烟
  200 才重跑。

## 13. 第七轮推进（2026-12-13）：微优化候选的受控否决与一项确定的 O(n²) 修复

- 方法：不再按 profile 份额猜优化对象；每个候选先写可复现微基准/差分测试，
  确认能变红、量出收益，再决定动不动。所有被否决的候选都没有进入代码。
- 否决 1（SWAR 跳值）：readJSONString 的全部调用只占 stream CPU 2.61%
  （0.72s/23.78s），其中 95.83% 来自 skipValue。为 ≤3% 的 CPU 上限引入
  字级扫描的差分风险不成比例，不做。
- 否决 2（单键形状 map）：`mergeResponsesShapeCountMap(&m, map[string]int{k:1})`
  每 item 构造临时 map；改成专用 increment 函数后 1.4MB Codex 体的
  4767 allocs 只降到 4765，收益在噪声内，实验已完整还原。
- 否决 3（用户设置反序列化）：UserBase.WriteContext 每请求解析 Setting JSON，
  实测 2µs/864B/7 allocs；660 请求窗口合计 1.3ms，不值得增加缓存层与失效
  复杂度，不做。
- 否决 4（解码引擎再评估）：中文 v2 4.95ms vs v1 9.27ms（第五/六轮测量），
  已锁定，无新证据不重开。
- 采纳（6b28f3801）：`service.CountTokenInput` 的 `[]string` 分支用
  `text += s` 循环拼接——2000 段中文（0.4MB）产生 353MB 分配 / 161ms，
  典型 O(n²)。改为 strings.Builder 一次预留总长后 37ms / 10.4MB
  （3.7× 加速、分配字节 −97%），拼接字节完全一致。等价性测试对照逐段 +=
  的旧实现；故障注入（跳过任一段写入）确认测试会变红。
- 沿用既有基准基准口径（GOMAXPROCS=1、多轮，关注最小值），不使用本机
  多线程的波动数字；主回归测试集（controller/model/relay/common/relay/helper/
  service）全绿。
- 临时 heap 剖面采集因上游极慢、warmup 窗口被拖长，未完成；本轮结论不依赖
  它，所有采纳/否决项都有独立微基准证据。
