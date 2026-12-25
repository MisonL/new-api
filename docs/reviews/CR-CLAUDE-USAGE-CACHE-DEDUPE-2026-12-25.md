# CR-CLAUDE-USAGE-CACHE-DEDUPE-2026-12-25：Anthropic 兼容上游缓存段重复计费

范围：渠道级 `claude_usage_cache_scope` 声明、Claude/AWS 响应 usage 入库点归一化、
日志取证。提交 `6cf10e0c4`（分支 `MisonL/usage-cache-dedupe`，底 `49011eeb3`）。
本轮按 owner 要求只改代码与测试：未 push、未出镜像、未部署、未重启容器，未改
任何生产渠道配置（含 217）。

## 1 问题与证据

| 项 | 内容 |
| --- | --- |
| 现象 | 渠道 217（api.tokenrouter.com，`deepseek/deepseek-v4.1-flash-1214-free`）命中缓存时，客户端 `prompt_tokens` 约为真实上下文 2 倍，计费同步放大 |
| 机制 | Anthropic 规范定义 `usage.input_tokens` 不含 `cache_read_input_tokens` / `cache_creation_input_tokens`；网关按此在 `buildOpenAIStyleUsageFromClaudeUsage` 无条件再加一次缓存段，`service/text_quota.go` 的 anthropic 语义分支也不从基数中扣缓存 |
| 上游事实 | 该上游把缓存折进 `input_tokens` 又单列 `cache_read_input_tokens`（生产日志行 6663181：prompt 321,322 / cache 320,512，dsh 侧收到 prompt 641,834） |
| 账单证据 | 行 6874471 按 tiered 表达式 `off_peak = (p*0.15 + c*0.60 + cr*0.003)/2` 算得 27687 = 实收；按规范口径 p 应为 102,260、quota 约 8065，超收约 3.4 倍 |
| 复现状态 | 12-25 探测未复现，原因是选路迁移（217 大缓存行 28637 → 3634 → 15，211 升到 43607 → 67088），不是缺陷已消失：12-24 19:39 仍有行 6874471 |

## 2 接手底数核对（与交接说明不一致）

交接邮件写「`cd36a16aa` 已核是祖先」，实测不成立：

```
git -C /Volumes/GLOWAY/code/new-api/amphipod merge-base --is-ancestor cd36a16aa dev
cd36a16aa NOT ancestor of dev
git rev-list --left-right --count cd36a16aa...dev   -> 124   85
git rev-list --left-right --count cd36a16aa...origin/dev -> 124  36
git branch -r --contains 93054bb11                  -> 空（未推送）
```

`cd36a16aa` 是 2026-12-18 的 `Merge pull request #31 from MisonL/dev`，属发布线，
与 dev 各自向前。因此本轮不用那个工作树继续改，而是按仓库评审口径在冻结底
`49011eeb3`（dev HEAD）上另开工作树 `/Volumes/GLOWAY/code/new-api/usage-cache-dedupe`
重做，amphipod 原样保留。

重做的三条理由：

1. 归一化点太靠后。原补丁在 `HandleStreamFinalResponse` / `HandleClaudeResponseData`
   末端扣减，而 `RelayFormatClaude` 非流式分支是 `responseData = data`（上游原始
   body 直接下发），流式 `message_delta` 的补写又只在字段缺失时写入
   （`setMessageDeltaUsageInt` 不覆盖已有值）。结果是 Anthropic 格式客户端仍读到
   翻倍的 `input_tokens`，只有网关日志与账单被修正——「响应变了、账单没变」的反面。
2. 扣减范围过宽。原实现无条件扣 `cache_read + cache_creation`，但只有 cache_read
   是否折入有实测证据；上游没折 cache_creation 时一起扣会把真实新输入算少。
3. `TotalTokens` 与 `PromptTokens` 的钳位不同步：clamp 到 0 时仍按整段 overlap 减
   total，input 与 total 口径分叉。

## 3 现行口径

| 决策 | 内容 | 依据 |
| --- | --- | --- |
| 声明而非猜测 | `other_settings.claude_usage_cache_scope` 取 `cache_read` / `cache_read_and_creation`，留空不判重 | 布尔无法表达折进了哪几组缓存；非法值保存期报错、运行期按未声明处理并记日志 |
| 入库点单点归一化 | `FormatClaudeResponseInfo` 的 message_start / message_delta 赋值处、`HandleClaudeResponseData` 各扣一次 | 计费、日志、OpenAI 转换、原生 Claude payload 四条出口同源；message_delta 未报 input 时不再扣，避免同一笔缓存扣两遍 |
| 与加回口径复用同一函数 | 扣减量走 `cacheCreationTokensForOpenAIUsage` | 「加回多少」与「扣回多少」必须一致，否则 5m/1h 拆分缺失时两处取到不同聚合值 |
| 客户端可见值同步 | 流式改写 `message_start` / `message_delta` 的 input_tokens，非流式改写响应体 `usage.input_tokens` | 只改已存在的键，不给上游 body 造字段；钳到 0 也照写 |
| 透传优先 | 全局透传或渠道 `pass_through_body_enabled` 时不改对客 payload，只改计费基数 | 透传契约是「原样交给客户端」，判重不该偷偷改写；这条边界有用例钉住 |
| 举证不改数 | 写日志行 `other.admin_info.claude_usage_cache`（scope_source / shape / action / deduped_tokens），可疑且未声明时按渠道每 10 分钟一条日志 | 自动扣减不可证：见下 |

自动判重为何只到「举证」：设真实上下文 P、缓存段 C、网关估算 E = dP。守规范上游
的超量 `input + C - E = P(1-d)`，已折入上游约为 C。要误判成可疑，需同时满足
`input >= C`（新输入不少于缓存）与 `1 - d >= 0.5`（估算偏低一半以上）。合规上游把
一段长工具输出追加到已缓存前缀后正是这种形状，因此比值判别不能用来扣钱。这条
不是推断：`TestClassifyClaudeCacheShape/合规上游但估算偏低（假阳性风险）` 直接断言
它被判为可疑，扣减仍必须由渠道声明。

## 4 验收记录

命令与退出码（工作树 `/Volumes/GLOWAY/code/new-api/usage-cache-dedupe`）：

```
go test -count=1 ./dto/                                   exit 0
go test -count=1 ./relay/channel/claude/                  exit 0（30 个 RUN，含子用例）
go test -count=1 -timeout 600s -run Claude ./service/     exit 0
go test -count=1 -timeout 900s ./relay/... ./service ./controller ./model ./dto ./common
                                                          wide_exit=0，45 个包 ok，无 FAIL
                                                          （含 relay/channel/aws 3.301s）
gofmt -l <改动的 10 个 Go 文件>                            无输出
```

新增测试 28 个函数：`dto/claude_usage_cache_scope_test.go` 3 个、
`relay/channel/claude/usage_cache_dedupe_test.go` 21 个、
`service/claude_usage_cache_billing_test.go` 4 个。覆盖矩阵：两种上游口径
（守规范 / 已折入）× 冷启动无缓存、部分命中、全命中、含 cache_creation ×
流式与非流式 × `RelayFormatClaude` 与 `RelayFormatOpenAI`，外加透传渠道、
上游自相矛盾钳位、5m/1h 拆分回退、非 Anthropic 渠道形状不受影响。
`go build ./...` 在本工作树因前端产物未构建而失败于 main 包的
`all:web/classic/dist` embed，属工作树现状、与本次改动无关。

计费口径用真实 `PostTextConsumeQuota` + 真实 sqlite 钉住（ModelRatio 1、
CompletionRatio 5、CacheRatio 0.1）：

| 情形 | 入库 input | 实扣 quota |
| --- | --- | --- |
| 守规范上游（input 1000 + cache_read 5000） | 1000 | 2000 |
| 已折入上游经判重后 | 1000 | 2000（逐 quota 相同） |
| 已折入上游未判重 | 6000 | 7000（3.5 倍，差额恰为整段缓存按输入原价） |

`BuildTieredTokenParams` 另钉住阶梯口径：判重后 `p=1000 / cr=5000 / len=6000`，
未判重 `p=6000 / len=11000`，虚高的 `len` 还会把请求推过阶梯边界。

反向注入六处，全部如期变红，还原后 `diff -q` 与备份逐字节一致并重新全绿：

| 注入 | 变红用例 |
| --- | --- |
| 入库点不扣减（`apply` 换成只算不扣） | `TestClaudeCacheScopeReadNormalizesNativeStreamFrames` 等 7 个 |
| 删掉流式帧改写 | 同上 3 个 payload 用例（含钳位为 0 的写入） |
| 删掉非流式响应体改写 | `TestClaudeCacheScopeNonStreamRewritesClaudeBody` |
| 删掉 `AppendClaudeUsageCacheAuditInfo` 接线 | `TestGenerateTextOtherInfoCarriesClaudeUsageCacheAudit` |
| 忽略声明、连 cache_creation 一起扣 | `TestClaudeCacheScopeReadDoesNotDeductCacheCreation` |
| 改成默认开启 | 5 个「默认不改行为」钉子用例（含逐字节不变断言） |

## 5 未覆盖

- 未做真实渠道验收：本轮不许碰生产实例与渠道配置，隔离实例要跑通也需要给某渠道
  开声明，与「不改生产渠道配置」冲突。已覆盖语义与协议层，未覆盖现网真实响应。
- 未做生产日志抽样统计：假阳性的经验比例要从 `logs` 表按渠道聚合
  `shape=inclusive_suspected` 的行数与缓存分布得出，这要读 13000 那套生产库，
  需 owner 授权（只读账号即可）。
- 未跑三库真实环境差异：本轮改动不涉 DDL 与方言 SQL，仅 GORM 无关的纯 Go 计算。
- 前端无开关入口：本轮按「只改代码」交付。要在现网安全启用，需按第 6 节第 0 步
  先补两前端的表单字段（否则只能整份 `settings` JSON PUT，漏键会静默清掉其它
  other_settings）。

## 6 上线步骤（写出，未执行，需 owner 批准）

0. （建议）补 `web/classic` 与 `web/default` 渠道表单的该字段，i18n 按仓库口径
   手工补齐 / `i18n:sync`，两前端 lint + typecheck + build 过门禁。
1. 合入 dev 前跑本文件第 4 节命令，并按仓库发布流程过 `make verify-versioning`。
2. 出镜像、在隔离端口 + 隔离库部署新二进制，用一个测试渠道按上游真实端点跑
   冷启动 / 部分命中 / 全命中三组请求，核对日志行 `claude_usage_cache` 与
   `prompt_tokens`。
3. 只读方式核对 217 现网形状：按渠道聚合日志 `shape=inclusive_suspected` 占比，
   与上游控制台账单对账，确认折入的是哪几组缓存。
4. 给 217 写声明（`cache_read` 或 `cache_read_and_creation`），观察一段窗口内的
   `quota`、`dsh` 侧上下文与上游账单，再推广到 222。
5. 回滚：清空该渠道 `claude_usage_cache_scope` 即恢复旧行为（无库表迁移、无缓存
   结构变更）；渠道缓存未开内存缓存时改库即生效，否则按仓库口径刷新渠道缓存。

## 7 保留项

- 上游 `input_tokens` 与 `total_tokens` 之外的自定义用量字段不在改写范围；若某
  上游另有合计字段，需要按渠道再补口径。
- 举证阈值 50% 是本轮拍的常数，`claudeCacheShapeOvershootPercent` 未做全局配置。
- `clearCachedHomePageContent` 等首页性能轮遗留项见
  `CR-HOME-LOAD-PERF-2026-12-24.md`，与本文件无关。
