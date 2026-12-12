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

1. **P3-9 初始预扣 lost-ack**（机制未实测）：给预扣本身加持久化账本需要独立评审窗口。
2. **P3-11 订阅计划缓存跨实例**：L1 缓存 TTL 300s，跨实例陈旧上界一个 TTL；失效走
   InvalidateSubscriptionPlanCache，改造为分布式失效需新通道，按既有设计保留。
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
