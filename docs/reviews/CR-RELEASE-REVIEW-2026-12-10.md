# 发布差集多路评审（2026-12-10）

## 范围

- 生产基线：`23558b3e2`（prod-23558b3e2，运行中）
- 评审对象：`23558b3e2..0921487c1`（29 个提交、73 个文件），即下一次发布将上线的全部改动
- 评审方式：按全局 AGENTS.md §13，多路独立评审后再分级：
  - 3 路只读 subagent（选路与限额、加密回放安全、前端交互各一路）
  - 1 路 Orca Codex worker（计费/额度/数据一致性与并发，dispatch `ctx_f9e01ceec060`）
- 纪律：评审员给出的每条 P0/P1 都独立复现后才采信；引用行号按其评审时提交核对。

## 首轮结论（复现后）

### P0（1 项，已修复）

1. **pass_headers 通配展开互相递归导致进程栈溢出**（security 评审提出，原判 P1，复核升 P0）
   - 机制：`relay/common/override.go` 中通配模式（如 `X-Codex-*`）展开时，把匹配
     到的请求头重新交给 `passRequestHeaderInContext` 分派；一个名字本身以 `*`
     结尾的请求头（`"x-codex-*"` 的全部字节都是 RFC 7230 token 合法字符，客户端
     可直接发送）会再次进入通配分支，两者无限互递归，触发 Go 运行时
     `fatal error: stack overflow`，进程整体退出，Gin Recovery 无法捕获。
   - 暴露面：`X-Codex-*` 模板随提交 `fdfbe9350` 进入本发布（不在基线），生产库
     渠道 218、114、106、171、224 的 param_override 已配置该通配模式。发布后
     任意登录用户发送一个名为 `x-codex-*` 的请求头即可击穿网关。
   - 独立复现：`go test -overlay` 注入外部测试调用 `ApplyParamOverride`
     （param_override `{"operations":[{"mode":"pass_headers","value":["X-Codex-*"]}]}`，
     请求头 `x-codex-*`），修复前输出 `fatal error: stack overflow`、退出码 1；
     修复后同用例通过（`TestApplyParamOverridePassHeadersWildcardForwardsLiteralWildcardRequestHeader`）。
   - 修复：提交 `9a6cb5f7c`，通配展开改为调用新增的
     `passRequestHeaderLiteralInContext`，不再重入分派。

### P1（5 项，均已处理）

1. **限额/预检跳过与 retryable 健康标记组合可令选路循环失去终止条件**（Codex + routing 评审）
   - 机制：`MarkChannelHealthSelectionRetryableForRoute` 只对 credential-scoped 的
     多 key 拒绝生效；`getChannelSelectionExcludedChannels`（service/channel_select.go:615）
     会把 retryable 渠道从 `use_channel` 排除集中删除。size-skip/协议预检的
     `continue` 位于 `SetupContextForSelectedChannel` 之前，原先唯一的循环出口
     （凭据复查分支的硬错误返回）被绕过，同一渠道可被反复选中并跳过；循环不检查
     ctx、无迭代上限。场景：分发器预选的多 key 渠道凭据冷却（标记 retryable）且
     请求超出该渠道 max_prompt_tokens。
   - 修复：提交 `8b2fcf389`，两处 size-skip 与两处预检跳过统一经
     `excludeChannelForRequest` 记录基路由范围的不可 retryable 排除，并在主循环
     开头检查请求 ctx 取消。回归：`TestChannelWideExclusionSurvivesRetryableHealthMark`、
     `TestExcludeChannelForRequestRecordsChannelWideExclusion`。
   - 注：同样的结构在基线即存在于预检跳过路径，本次一并封口。
2. **首次派发计价绑定在选路之前**（Codex）
   - 机制：`ModelPriceHelper` 在 `Relay()` 内、`getChannel` 之前按当时分组计价；
     选路（含跳过后重选、跨组 retry）落到其它分组时，`priceData.QuotaToPreConsume`
     与阶梯计费快照 `BillingSnapshot.GroupRatio` 仍是旧分组比例；非阶梯模型结算
     会按新分组重算而纠正预扣差额，阶梯模型按冻结快照结算，误差持续。
   - 独立核对：该结构在基线 `23558b3e2` 即存在（同一行号），非本发布引入；
     本发布使跨组重选更常见，顺手一并修复。
   - 修复：提交 `8b2fcf389`，新增 `firstDispatchPrice`：首次派发且
     `UsingGroup != pricedGroup` 时重算定价；FreeModel 判断随之刷新。
     测试：`TestFirstDispatchPriceRebindsWhenSelectedGroupChanges`。
3. **观测证据可被单一用户伪造翻转**（security 评审 P2，复核后与 Codex 面合并处理）
   - 机制：任意登录用户发送 2 次带伪造 `encrypted_content` 的 Responses 请求，
     上游 4xx 消息命中 "encrypted content" 即累计拒绝证据（阈值 2，TTL 24h），
     渠道对所有用户的 opaque 回放选路被跳过；对所有候选渠道执行即全部 503。
   - 修复：提交 `cb93291bb`，证据按请求用户归因，翻转要求 >= 2 个不同用户；
     无用户身份的上下文不记证据；同一用户重复证据不延长 TTL、不写库。
4. **旧表单可把已清除/旧观测写回数据库**（Codex + frontend 评审）
   - 机制：`preserveResponsesCapabilityRegistryOnUpdate` 让带显式 registry 的
     客户端 payload 总是获胜；编辑表单回传打开弹窗时的旧 settings 快照，保存时
     把已清除的观测重新写回（classic 无 refetch；default 靠 invalidate 重置表单
     才不复活，代价是丢弃全部未保存编辑）。
   - 修复：后端提交 `cb93291bb`（`Channel.Update` 事务内行锁读取持久化 registry，
     EncryptedReplay 以服务端为准，手动 override 仍由客户端决定）+ 前端提交
     `78f7e19a3`（清除成功后同步表单 settings 快照；default 面板不再 invalidate
     详情查询）。测试：`TestChannelUpdateKeepsServerOwnedEncryptedReplayObservation`、
     `clearEncryptedReplayObservationInSettings` 用例。
5. **限额耗尽终态把真实上游失败报成 400**（routing 评审）
   - 机制：`promptTokenLimitExhaustedError` 固定 400 InvalidRequest；当部分渠道
     被限额跳过、另一渠道真实失败（5xx/429）时，客户端被误导为请求非法。
   - 修复：提交 `8b2fcf389`，上一错误为 5xx/429 时沿用其状态码与错误码，
     消息仍带跳过计数。测试：`TestPromptTokenLimitExhaustedError`。

### P2（已修复）

- **估算回退**：tool_history 修复缩小工作估算后，后续候选（自身不修复）的限额
  判断改为使用入站基线（提交 `8b2fcf389`，`TestChannelPromptTokenLimitUsesInboundBaselineAfterRepairShrink`）。
- **429 重映射**：拒绝签名判定优先取 `OriginalStatusCode`，状态码映射不再把上游
  429 洗成可计证据的 400（提交 `cb93291bb`）。
- **opaque 白名单漏连接前失败**：`ErrorCodeDoRequestFailed`（dial/DNS/TLS）加入
  传输级重试白名单（提交 `8b2fcf389`；"可重放已到达上游的请求"一项核对为 CR
  2026-12-08 设计内的 502/503/504/524 传输类，不属于缺陷）。
- **路由模式选项部分生效**：新增 `model.UpdateOptions` 整批事务写入后发布内存
  （提交 `a30b0c026`）。
- **前端两处**：见 P1-4 的 `78f7e19a3`。

### P3（保留，已记录）

- 音频转写/翻译估算按约 1000 tokens/分钟，与 dto.MaxPromptTokens 注释不符；
  小上限渠道可能跳过长音频。
- 能力面板仅对渠道类型 [1,3,57] 显示（后端解析覆盖全部类型）；classic
  智能展开未包含 max_prompt_tokens；classic 枚举展示英文原文；classic 清除
  按钮无 try/catch 与 pending 态。
  （2026-12-31 收口见 `CR-DEV-BACKLOG-2026-12-31.md`：后三条已修；第一条核对后不成立，
  `web/default/.../channel-mutate-drawer.tsx:3531` 同样按这三种渠道类型整段门控，两端一致。）
- max_prompt_tokens 无上限校验；无路由层集成测试与前端序列化测试；
  GetSubscription 测试只断言 error 非空。
- 影子路由（环境开关诊断模式）的候选预检会给未真正跳过的渠道写入 24h 跳过
  计数（仅诊断口径）。
- 观测写库"提交后更新缓存"存在并发乱序窗口：数据库为真源且行锁串行化，缓存
  面可能短暂回退；生产未启用 MEMORY_CACHE_ENABLED，影响面为零。
- `setting/sensitive_test.go` 为并行会话的未跟踪文件，未纳入本提交。

## 验证

首轮修复后门禁（2026-12-10，均在本轮实际运行）：

- `go build ./...` 退出码 0；`go vet ./controller ./service ./model ./dto ./relay/common` 退出码 0
- `go test -count=1`：controller（46.4s）、service（33.9s）、model（18.2s）、dto、relay/common 全绿
- web/default：`bun run lint` 0 error、`bun run typecheck` 0、`bun run build` 0、`bun test src/features/channels/lib/channel-form.test.ts` 12/12
- web/classic：`bun run lint` 0 error（5 warning 既有）、`bun test` 260/260、`bun run test:node` 0、`bun run build` 0
- 观测语义、选路排除语义、计价重绑、选项批量写入、计数回收均有新增回归测试

第二轮修复后门禁（提交 `db79f9157`、`1d2069790` 之上实际运行）：

- `go build ./...` 退出码 0
- `go vet ./controller ./service ./model ./dto ./relay/common` 退出码 0
- `go test -count=1 ./controller ./service ./model ./dto ./relay/common` 全绿
- `go test -count=2 -run 'TestUpdateOptions|TestChannelRouting' ./model/` 通过（验证测试间配置不再泄漏）
- `go test -count=1 ./model/`（14.7s）全绿

## 复评

- 修复提交范围：`0921487c1..78f7e19a3`（5 个提交）
- 复评方：Orca Codex worker（原首轮评审员，dispatch `ctx_10253f8a7d54`），对
  12 项修复逐条验证成立性与回归面。

### 第二轮复评结论：NO-GO（P0 0 项 / P1 2 项 / P2 7 项，按修复项计）

第 1、2、12 项（P0 通配递归、P1 选路循环、前端清除同步）通过。第 3、9 项判定为
本轮**引入的新问题**（P1）；第 4、5、6、7、8、10、11 项部分成立（P2）。另实测
`-count=2` 下选项批量测试污染 ConfigManager 配置，
`TestChannelRoutingStrictWritesDefaultsToV2State` 在第二轮执行时失败。

| 复评项 | 判定 | 要点 |
| --- | --- | --- |
| 3 | P1 引入 | `firstDispatchPrice` 重算后未回写 `pricedGroup`：免费分组派发（Billing=nil）后重试回付费分组，复用免费报价、跳过预扣，阶梯快照按零倍率结算；bootstrap 退款清空 Billing 同样受影响 |
| 9 | P1 引入 | `ErrorCodeDoRequestFailed` 整码进白名单；该码覆盖请求已写出后的 `ResponseHeaderTimeout`，重放会重复消耗上游 |
| 4 | P2 部分 | 修复开关+请求体透传同时开启时候选原样发送，预筛仍用缩小估算；跳过日志的估算与判定不一致 |
| 5 | P2 部分 | 直接 502/429 路径已成立；但后续协议预检跳过会覆盖 `LastError`，最后一次真实上游错误与限额摘要丢失 |
| 6 | P2 部分 | 首次同用户重复仍把证据数 1 改 2 并刷新 TTL；应从第一次重复起就不写库 |
| 7 | P2 部分 | 429 映射已修；但 `service/error.go` 5xx 参数错误改 400 时未存原始码，违规错误重建同样丢码，证据分类仍可能被洗白 |
| 8 | P2 部分 | 服务端 registry 为 nil 时放行客户端观测；省略 settings 的载荷会重建非空 settings 取代 GORM 零值跳过语义并抹掉其它设置；观测/工具观测/来源字段未全部由锁内快照恢复 |
| 10 | P2 引入 | 每次跳过都在全局锁内遍历全部键，单键成本放大为全实例成本 |
| 11 | P2 部分 | 批量写已事务化，但逐键发布可反序、读取方可见混合配置；批量测试只恢复 OptionMap，ConfigManager 快照泄漏 |

### 第二轮修复（提交 `db79f9157`、`1d2069790`）

- 第 3 项：`firstDispatchPrice` 返回 `(priceData, pricedGroup, error)`，调用方
  跨轮跟踪分组；免费组→付费组回切与退款重建会话均按当次分组重算。
  用例 `TestFirstDispatchPriceRebindsWhenSelectedGroupChanges`。
- 第 9 项：opaque 传输白名单移除 `ErrorCodeDoRequestFailed`，仅保留
  `IsUpstreamTransportInterruptedError` 与 502/503/504/524；
  `relay_response_body_retry_integration_test.go` 对应用例改为不可重试。
- 第 4 项：`channelRepairsToolHistory` 要求 `RepairToolHistory` 且非请求体透传
  （局部与全局）；判定返回估算，跳过日志与判定使用同一数值。
- 第 6 项：拒绝证据只随新调用者计数；同一调用者重复不写库、不延长 TTL；
  首次写入即归一化并限长。model 与 controller 两层用例同步更新。
- 第 7 项：`service/error.go` 改写 400 时补 `OriginalStatusCode`；
  `service/violation_fee.go` 两处重建错误携带原码。
  用例 `TestRelayErrorHandlerNormalizesGatewayWrappedRequestParameterErrors`、
  `TestNormalizeViolationFeeErrorPreservesUpstreamStatus*`。
- 第 8 项：`mergeServerOwnedCapabilityObservation` 三分支——载荷无 settings 不写列
  （保留 GORM 零值跳过语义）；服务端无 registry 时丢弃客户端机器观测；否则以
  锁内行快照覆盖 `encrypted_replay`/`observed`/`observed_tools`/`source`。
  用例 `TestChannelUpdateKeepsServerOwnedObservedCapabilityFields`、
  `TestChannelUpdateDropsForgedMachineObservationWithoutServerRegistry`、
  `TestChannelUpdateWithoutSettingsPayloadKeepsSettingsColumn`。
- 第 10 项：写入路径全局回收至多每整点小时一次（`lastPruneHour` 闸门），读路径
  保留即时回收；过期桶不会计入读数，仅在内存中短暂滞留。
  用例 `TestResponsesSkipCounterPruneRunsAtMostOncePerHour`。
- 第 11 项：`optionWriteMutex` 串行化 `UpdateOption`/`UpdateOptions` 的持久化与
  发布；批量写对已注册模块一次 `GlobalConfig.Update` 发布整个快照并统一后处理；
  批量测试清理还原 ConfigManager 快照，`-count=2` 实测通过。
  后续提交 `1d2069790` 撤销了同批修改中"从存储整表重建 OptionMap"的做法——
  那会丢掉 `InitOptionMap` 预置的默认项与模块导出项，OptionMap 恢复逐键更新。

### 遗留研判（发布决策人确认）

- **复评第 5 项（终态错误合成）**：显式遗留。彻底修法是把"上游尝试错误"记录
  从单槽 `LastError` 拆成独立账本，终态按账本合成；这轮结构改动会触碰
  `pickTerminalRelayError` 的既有排序规则（真实上游 4xx 优先、结算态保护等），
  在本轮复审预算内无法安全完成。当前表现：请求既有真实上游失败又有协议预检
  跳过时，客户端可能收到本地协议错误而非最后一次上游错误，限额摘要一并丢失
  （混合罕见场景，状态码多为 4xx 类）。代价：该场景可观测性与排障信息变差，
  不造成资金或数据错误。按 §13 评审循环上限，留待后续专项任务。
  - 2026-12-24 已由 `3d577a027` 专项关闭，见 `CR-TERMINAL-ERROR-LEDGER-2026-12-24.md`。
- 复评方注明未覆盖：MySQL/PostgreSQL 并发行为（仅源码核对 FOR UPDATE 路径，
  SQLite 行为已用测试覆盖）、浏览器端清除→保存全流程、真实渠道调用。
  本次发布前如需更高保证，应在隔离环境补 MySQL/PG 并发演练。

### 第三轮复核（`db79f9157`，续跑 dispatch `ctx_b13e9e63abdf`）

- 复核方对 9 项的判定：第 3、4、6、7、9、10 项**已修复**（各自定向用例通过）；
  第 5 项**部分修复，按约定延期**（补充观察：`relay.go` 直接 502/429 路径之外的
  合成回退仍可能把"compact 可归因 400"挤出终态候选列表，与既有 `LastError`
  单槽问题同源，归入同一遗留项）；第 8、11 项判"部分修复/引入新问题"。
- 第 11 项的判定绑定的是 `db79f9157`；该提交里的"从存储整表重建 OptionMap"已由
  `1d2069790` 撤销（复核方指出的症状——保存路由配置后 `/api/option` 失去
  `PasswordLoginEnabled` 等预置默认项——正是该撤销的理由）。复核方同时指出原有
  `-count=2` 用例起始 OptionMap 为空、覆盖不到该缺陷，属实；已补
  `TestUpdateOptionsKeepsSeededOptionMapEntries`，并以 `go test -overlay` 把旧
  实现注入临时副本反证该用例在旧实现下变红、在当前 HEAD 变绿。
- 第 8 项复核方补测 `TestReviewUpdateChannelPreservesOmittedSettings`：真实编辑
  入口（`controller/channel.go` `validateChannelOtherSettings`）会先把 settings
  重新序列化写回，PUT 省略 settings 时原有 `max_prompt_tokens` 归零。核对基线
  `23558b3e2`：同一函数在基线即有此行为（PUT 全量替换语义，非本发布引入）；
  前端两个主题保存时都携带完整 settings 快照，正常 UI 流程不受影响；
  模型层"省略 settings 不写列"的防线保留，防御其它直接调用 `Channel.Update`
  的内部路径。此差异记录为 API 契约说明，不计入本发布缺陷。
- 复核方确认范围外未覆盖项不变：真实上游、生产、MySQL/PostgreSQL 运行、
  浏览器全流程。

### 第四轮定向确认（dispatch `ctx_d3c5f547977c`）

- 第 11 项：**确认已解决**。复核方在 `1d2069790` 的临时副本上以 overlay 换回
  `db79f9157` 的实现，`TestUpdateOptionsKeepsSeededOptionMapEntries` 因
  `PasswordLoginEnabled` 为空退出 1；目标实现上 `-count=2` 双轮通过。
- 第 8 项：**确认归为基线契约**。`23558b3e2` 的 `controller/channel.go` 编辑链
  （608、650、751、1412、1519）在基线即按"省略 settings = 默认对象"写回，
  两个常规编辑表单都携带 settings；`model/channel.go` 对空字符串载荷的保护
  保留，作为其它内部调用路径的防御，该项以源码核对收束。
- 第 5 项维持显式遗留（见上），待发布决策人决定是否安排专项。

### 第五轮评审（2026-12-10 晚，两路全新独立只读评审 + 方言实测）

- 范围：`23558b3e2..HEAD`，重点为修复提交 `9a6cb5f7c..89bd8265a`。
- 评审方：2 路全新只读 subagent（中继/计费/错误分类；数据层/配置层/前端）。
  第三路 Orca worker 因 Codex（2 次）与 DeepSeek（1 次）渠道传输故障未能执行，
  按 §18 停止；该覆盖缺口以两路 subagent + 下述实测补足并如实记录。
- 关键核对：两路均确认既有修复成立，未发现 P0/P1。修复提交 `8b2fcf389` 单独
  存在、由 `db79f9157` 收口的 `pricedGroup` 回写中间态在最终 HEAD 已无问题。
- **新修复（本轮）**：
  - [P2 确认] 创建/复制渠道路径绕过机器观测保护：两处创建 `tx.Create`
    入口（`InsertChannel` 用于复制渠道，`BatchInsertChannels` 是
    `POST /api/channel` 全部模式的落库函数）都会把客户端载荷中的
    `encrypted_replay{rejected,2 users}` 原样落库，新渠道出生即被判
    "不支持回放" 24h。修复：两处入口统一清除四个机器字段（手动 override
    保留）。复评第一轮指出只覆盖 `InsertChannel`、漏掉主创建入口
    `BatchInsertChannels`，已补齐。用例
    `TestInsertChannelDropsMachineObservationsKeepsManualFields`、
    `TestBatchInsertChannelsDropsMachineObservations`，均以
    `go test -overlay` 反证旧实现下变红。
  - [P3 确认] 限额耗尽沿用 429 时未透传 `Retry-After`：采纳上游状态时同步
    复制 `RetryAfterSeconds`，并在 `writeRelayErrorResponse` 的 JSON 出口
    写 `Retry-After` 头（此前该字段在客户端出口无消费方，复评指出后补齐）；
    `TestPromptTokenLimitExhaustedError`（含 4xx 不泄漏断言）与
    `TestWriteRelayErrorResponseEmitsRetryAfter`。
- **复评闭环（追加）**：F1 首轮修复（`b7b7b03a4`）经原评审员复评指出漏掉
  主创建入口 `BatchInsertChannels`，补齐于 `d3ed8bb18`（含批量创建回归用例
  与 overlay 反证），原评审员确认"已解决"——三个创建路径（POST /api/channel
  全模式、复制渠道、Channel.Insert）均不再继承机器观测；Retry-After 出口
  消费经原评审员确认无副作用（仅 JSON 出口设置头，SSE/WS 路径不受影响），
  4xx 不泄漏断言已固化。
- **方言实测（前两轮未覆盖维度，本轮关闭）**：真实 MySQL 8.4 与 PostgreSQL 15
  上——现有门控测试基线全绿；新增 `channel_capability_merge_dialect_test.go`
  强制非 SQLite 分支实测 `SELECT ... FOR UPDATE` 观测合并（旧表单不得抹掉
  机器观测、省略 settings 不得重写列）两端通过。提交 `ff504d775`。
- **记录为遗留（不阻塞发布）**：
  - [P2→存量] merge 未覆盖 registry 之外的机器写入字段
    （`request_body_limit`、`responses_compact_auto_fallback_*`、
    `upstream_model_update_last_*`）：这些字段与全量替换语义在基线
    `23558b3e2` 即共存，属存量契约问题，非本发布引入；按 §13 历史问题
    不并入本次修复，记录待专项。
  - [P3] opaque 回放传输白名单只按粗粒度错误码取舍：dial/DNS/TLS 等
    连接前失败与 ResponseHeaderTimeout 同码，当前保守拒绝重放（与发布
    基线持平）；后续可按错误链细分恢复连接前失败的重试。
  - [P3] 跨组重试且 Billing 已存在时预扣 hold 不重算（结算按冻结快照，
    多退少补，无资金错误）；`loadOptionsFromDatabase` 周期 reload 不受
    optionWriteMutex 约束（既有竞态，自愈）；清除观测后 default 详情
    缓存短暂停留旧值（后端合并兜底）；classic 清除逻辑无独立测试等。

### 第六轮（发布就绪核验，2026-12-10 深夜）

本轮代码与第五轮两路评审确认的 `d3ed8bb18` 完全一致（`d3ed8bb18..HEAD`
仅 6 行文档），不再重复同代码的人工评审，改做此前从未覆盖的发布就绪维度：

- **数据库与部署兼容**：发布差集 `23558b3e2..HEAD` 在 `model/` 无任何新增
  `gorm` 标签或 `AutoMigrate` 变更——所有新状态都写在既有 JSON settings 列，
  生产升级无需迁移步骤；差集无新增必填环境变量（`CHANNEL_ROUTING_V2_ENABLED`
  基线已存在且生产为 false，新路由配置默认"跟随该开关"即传统模式），
  上线后路由行为不因发布改变除非管理员显式切换。
- **并发压测（overlay 注入临时用例，未入库）**：同一渠道上 4 个观测写者 ×
  4 个编辑写者并发读-改-写，`-race` 下——
  - SQLite：写冲突以 `database locked/deadlocked` 错误显式返回（观测写 7 次、
    编辑写 31 次），但数据完整性全部成立（观测未丢、证据数=阈值、手动
    settings 存活）；观测写错误在中继路径仅记日志不阻塞请求（"observations
    never change routing"），下次请求自然重试，方向安全；
  - MySQL 8.4（真实实例，行锁分支）：0 错误，全部不变量成立。
- **浏览器冒烟（隔离容器，运行 `d3ed8bb18`，与该轮评审代码一致）**：首页正常
  渲染（classic 主题），控制台 0 错误。管理员"清除观测→保存"端到端仍缺
  凭据未覆盖（状态不变）。环境镜像重建至 HEAD 标签因 Alpine CDN 经代理的
  多次 SSL 中断暂未完成；`d3ed8bb18..HEAD` 仅文档差异，运行代码即最新。
- 结论：无新增缺陷，无发布阻断项。

### 最终结论

首轮 P0×1、P1×5、P2×5、复评新增 P1×2、P2×7、第五轮新增 P2×1 与 P3×1，
均已修复或按契约收束；未修复项均记录在案：复评第 5 项
（终态错误合成）按 §13 评审循环上限记为由发布决策人裁定的显式遗留；第五轮
确认的 `request_body_limit` 等 registry 外机器字段回滚属基线存量契约问题，
另开专项。MySQL/PostgreSQL 运行验证（第五轮）已覆盖观测合并的锁路径与既有
门控测试；仍未覆盖：真实上游、生产环境、浏览器端清除→保存全流程、非
SQLite 并发压测——发布前如需更高保证应补隔离环境的浏览器验收与并发演练。
