# CR-RELAY-FAILOVER-KEEPALIVE-2026-12-29：流式保活心跳与停用模型的换渠道失效

## 1. 任务来源与结论摘要

用户要求「什么异常中断都应该自动重试，除非一直持续」，并要求按实际使用情况优化。
基于正式网关 2026-12-29 的错误日志采样与配置读取，定位到两道把跨渠道重试关掉的门，
本分支各修一处：

1. 上游失败前网关已向客户端写过 SSE 保活心跳（默认 60s 一次）时，`shouldRetry` 把
   「响应已写出任何字节」当成「响应已交给客户端」，于是不换渠道直接终态。
2. 上游回答「模型不认识或已停用」不会被渠道健康冷却：400 一律归为客户端参数错误
   （`parameter` / `request` / `ignore`，完全不冷却）；500 虽归为 `gateway` +
   `cooldown`，但要 60s 窗口内连续 3 次才生效，而现网单次尝试就 300s，永远凑不满，
   实际等价于不冷却。

## 2. 证据

采样命令（只读，newapi skill，不读 `.env`、不回显凭据）：

```bash
node ~/.agents/skills/newapi/scripts/api.js GET '/api/log/?p=0&page_size=100&type=5'
node ~/.agents/skills/newapi/scripts/api.js GET '/api/option/'
node ~/.agents/skills/newapi/scripts/api.js GET '/api/channel/?p=0&page_size=100'
```

日志字段取 `content`、`use_time`、`is_stream`、`other.admin_info.use_channel`、
`other.status_code`、`other.error_code`、`other.error_category`、`other.is_model_mapped`。
每条错误日志一行。`addUsedChannel` 有 6 个调用点（`controller/relay.go:363`、`:1342`、
`:1405`、`:1545`、`:1565`、`:4407`），其中 `:363` 在每轮上游尝试开始时追加，
`:1405` / `:1545` / `:1565` 在选路阶段被并发或健康门挡下时也追加、但并未发出上游请求。
因此 `use_channel` 长度是「被选中渠道数」的上界口径，可能高估真实上游尝试数；
本文只用它的单向结论：长度等于 1 即可断定该请求没有换过渠道（任何一次换渠道都会
在 `:363` 追加一条）。

最近 100 条 type=5 日志（采样时刻 2026-12-29，未加时间过滤）：

| 归一化签名 | 条数 | http | 尝试渠道数 | `use_time` 秒 |
| --- | --- | --- | --- | --- |
| `Qoder: connection lost mid-reply (ECONNRESET)` | 49 | 500 | 1 | 300 |
| `Qoder CN: unknown or disabled model ...` | 20 | 500 | 1 | 300-302 |
| `Qoder CN: unknown or disabled model ...` | 8 | 400 | 1 | 0-2 |
| `这条线路此刻请求较多，触发了上游限流...` | 6 | 429 | 1 | 64-98 |
| `upstream error: do request failed`（`client_canceled`） | 5 | 500 | 1 | 0-150 |
| `prompt is too long: ... more than efficient's context window` | 3 | 400 | 1 | 3-4 |
| 其余（524、transport interrupted、backend HTTP 429 等） | 9 | 多种 | 1-3 | 1-131 |

按耗时分组的相关性（同一批 100 条）：

- `use_time > 60` 的 80 条全部是流式、全部只尝试 1 个渠道。计数口径：逐条按
  `use_time > 60` 过滤（`use_time` 单位秒，取日志行的整字段），80 = 49（300s 整点断流）
  + 20（300-302s 停用模型）+ 6（64-98s 限流提示）+ 2（129-131s 524）+ 2（>60s 传输中断）；
  其余 20 条 `use_time <= 60`，其中 4 条 `use_channel` 长度为 2-3。
- `use_time <= 60` 的 20 条里 4 条尝试了 2-3 个渠道，其余 16 条只尝试 1 个。

现网配置（同次读取）：

```
general_setting.ping_interval_enabled = true
general_setting.ping_interval_seconds = 60
RetryTimes = 3
AutomaticRetryStatusCodes = 100-199,300-599
channel_affinity_setting.enabled = false
AutomaticDisableChannelEnabled = false
general_setting.channel_health_enabled = false
```

即：重试预算、重试状态码范围、渠道亲和都不构成阻碍；渠道健康总开关是关闭的。

单测级探针（`/private/tmp/retry-probe`，detached `510ec4ba8`，只读诊断，不入库）按
生产错误形状调用 `shouldRetry`：

| 形状 | 已写字节 | `shouldRetry` |
| --- | --- | --- |
| model_disabled_http400 | false | true |
| model_disabled_http400_after_ping | true | false |
| model_disabled_http500 | false | true |
| prompt_too_long_http400 | false | true |
| econnreset_mid_reply_http500 | false | true |
| econnreset_mid_reply_http500_after_ping | true | false |
| rate_limit_429_after_ping | true | false |

探针同时给出 `isDeterministicModelNotFoundError`、
`isDeterministicContentPolicyRefusalError`、`IsSkipRetryError`、`IsChannelError` 均为
false，排除了这几道门。

机制定位：`doRequestWithClient`（`relay/channel/api_request.go:1159`）在发出上游请求
之前就调用 `helper.SetEventStreamHeaders(c)`（`:1167`）并启动 `startPingKeepAlive`
（`:1172`），心跳由 `helper.PingData`（`relay/helper/common.go:203`）写 `: PING`
注释帧；而
`shouldRetry` 的门槛是 `c.Writer.Written()`。任何耗时超过 60s 的尝试都会命中该门槛。

## 3. 改动

1. `constant/context_key.go`：新增 `ContextKeyStreamKeepAlivePingBytes`，承载
   `*atomic.Int64`，由 `SetEventStreamHeaders` 在主 goroutine 安装，ping goroutine 只做
   `Add`，不写 `c.Keys`。
2. `relay/helper/common.go`：`SetEventStreamHeaders` 安装计数器；`PingData` 累加写出的
   心跳字节；新增 `OnlyStreamKeepAliveWritten`，按「响应已写字节 == 心跳字节」判定
   客户端目前只收到心跳。用字节核算而不是新增一个需要各方自觉置位的标记：任何写出
   真实帧的适配器都会让已写字节超过心跳字节，从而自动失去重试资格。
3. `controller/relay.go`：`shouldRetry` 的 `Written()` 门槛增加
   `!helper.OnlyStreamKeepAliveWritten(c)`，其余门槛（客户端取消、usage 已结算、
   确定性内容策略拒绝等）不变。半截流仍禁止重放。
4. `service/channel_health.go`：新增 `ChannelHealthFailureClassModelUnavailable`
   与 `isUpstreamModelUnavailableError`，在参数错误分支之前判定，命中即
   `cooldown` + `Immediate` + `AutoBanAction=suppress` + `RequestRetry=retry`，
   线路级冷却而不禁用整个渠道。措辞表刻意收窄，不含容量、能力、上下文窗口类文案。

## 4. 门禁与反向验证

新测试（先红后绿）：

| 测试 | 红的形态 | 绿 |
| --- | --- | --- |
| `TestShouldRetryAllowsFailoverAfterKeepAlivePingOnly` | `--- FAIL`（rc=1，改动前 retry=false） | `ok controller` |
| `TestClassifyChannelHealthFailureTreatsDisabledModelAsRouteFailure` | 3 个子用例全 `--- FAIL` | `ok service` |
| `TestOnlyStreamKeepAliveWrittenTracksPingThenPayload` | 改动前 `undefined: OnlyStreamKeepAliveWritten` | `ok relay/helper` |
| `TestShouldRetryStopsFailoverAfterStreamPayload`（半截流仍禁止） | 改动前即绿，作为边界钉 | `ok` |
| `TestClassifyChannelHealthFailureKeepsRequestLevelErrorsOutOfRouteCooldown`（超长/未知参数仍 ignore） | 改动前即绿，作为边界钉 | `ok` |

反向验证（每次注入后用 grep 证明扰动落到文件，再按 sha256 核对还原）：

```
A 撤掉 shouldRetry 的心跳放行分支 -> controller 探针引用计数 0 -> rc=1，
  TestShouldRetryAllowsFailoverAfterKeepAlivePingOnly FAIL，半截流边界测试仍 PASS
  还原：ctrl 哈希与基线一致
B 短路 model_unavailable 分支 -> service rc=1，三个停用模型子用例 FAIL，
  请求级边界测试仍 PASS -> 还原：yes
C 去掉字节核算（return true） -> helper rc=1 FAIL -> 还原：yes
还原后复跑：controller rc=0，relay/helper rc=0
```

全量与静态检查（`/private/tmp/failover-fix`，基线 `510ec4ba8`）：

```
go test ./controller ./model ./relay/common ./relay/helper ./service -count=1
  ok controller 40.739s / ok model 33.408s / ok relay/common 1.429s
  ok relay/helper 25.408s / ok service 38.081s   EXIT=0
go vet ./controller ./model ./relay/common ./relay/helper ./service   VET_EXIT=0
go test -race ./relay/helper ./controller ./service -count=1
  relay/helper ok 25.218s / controller ok 493.770s
  service 在默认 10m 预算上被无关的 TestPrepareCodexLocalCompactionIngress... 拖到
  panic: test timed out after 10m0s，日志中 WARNING: DATA RACE 计数为 0
go test -race -timeout 45m ./service -count=1   ok 685.265s，EXIT=0，DATA RACE 计数 0
gofmt -l <四个受改 Go 文件>   无输出
timeout 300 make verify-versioning   rc=0（Unreleased section: has entries）
```

评审修复后的第二轮注入（针对本轮新增的三条回归测试是否有牙）：

```
I1 取消状态码白名单（switch 目标钉成 400）        -> 注入后 grep 计数 0 证明落上
   TestClassifyChannelHealthFailureKeepsAuthAndRateLimitAheadOfModelUnavailable rc=1 FAIL
I2 加回 types.ErrorCodeModelNotFound 码捷径        -> 注入证明计数 1
   TestClassifyChannelHealthFailureDoesNotCoolLocalOrParameterErrors rc=1 FAIL
I3 去掉 "model + 谓语" 窗口判定                    -> 注入后 grep 计数 0
   TestClassifyChannelHealthFailureCoversQuotedModelWordings rc=1 FAIL
I4 词边界匹配退回裸 Contains                       ->
   TestClassifyChannelHealthFailureDoesNotCoolLocalOrParameterErrors rc=1 FAIL
四轮还原后 sha256 均等于基线 72635cf8935a314280a081926ce4ec6e4dcf981bb8e7bc38c912abce3dca6d03；
复跑 ./service -run TestClassifyChannelHealthFailure 全绿 rc=0
```

提交纪律：`git add -a` 曾在这轮注入进行中抓走过 `service/channel_health.go` 的扰动态
（暂存 blob `4267323786…`，含本应删除的码捷径）。已等脚本结束、按还原哈希重新暂存
（`72635cf893…` 与工作区一致）后才提交。教训：故障注入与暂存必须串行，不能在同一工作树并行。

第三轮注入（针对本轮新判定是否有牙，日志 `/tmp/rev4.log`）：

```
INJ-B 邻接窗口退回"同串共现"          -> 注入后 grep 计数 0 证明落上
   TestClassifyChannelHealthFailureModelUnavailableWindowAndExclusions rc=1
   5 条负例全部翻红（route / payload field / previous_response / tool list / uploaded file）
INJ-C 头块谓词退回 ping 计数           -> 注入证明计数 1
   TestStreamHeadersAlreadyCommittedTracksFirstByte rc=1 FAIL（flush-only 用例抓住）
INJ-D 词边界退回裸 Contains            -> rc=0 全绿：该层已无用例可区分
```

INJ-D 的 rc=0 不是"测试太松"，而是这层代码在删掉裸 `unknown model` / `unrecognized model`
之后已经挡不住任何回归——与第二轮删排除表是同一个判据。处置：删除
`containsBoundedPhrase` / `isPhraseWordByte`，短语表改用子串匹配，并把"为什么子串安全"
写进注释（表内每条都自带完整语义，碰撞源已整条删除），由
`TestClassifyChannelHealthFailureDoesNotCoolLocalOrParameterErrors` 与
`keep_unknown_model_field_is_parameter` 两条用例钉住实际行为。

## 5. 评审第一轮（被评稿 `b7315f7fb`）与处置

两路独立评审各自在 `git worktree add --detach` 的检出里读稿（`/private/tmp/failover-rev-a`
读重放安全，`/private/tmp/failover-rev-b` 读健康分类与运营后果），均自行做过故障注入并
核对还原。原报级别与我的处置：

| 原报 | 内容 | 处置 |
| --- | --- | --- |
| A-P1 | 换渠道后本轮上游的 `X-Codex-Turn-State` / `X-Reasoning-Included` 因响应头块已提交而送不到客户端，真服务器实证；仓库单测用 `ResponseRecorder` 结构上抓不到 | 部分接受定性：丢头本身不是本提交引入——Responses bootstrap 恢复（`controller/relay.go:735-742`、`middleware/distributor.go:732-741`）与 Claude prelude 重试（`ContextKeyResponsesStreamPreludeRetrySafe`）在改动前就是「先写头+ping 再换渠道」，本提交只是让更多请求走到该组合，而该组合改动前的另一端是整条请求直接失败。不接受 Trailer 预声明：那会把 `Trailer` 与头块同名并存的协议问题带进所有 SSE 响应，且 Codex 客户端是否读 trailer 未验证。改为 `copyCodexResponsesHeaders` 检测已提交并记警告日志（`relay/helper/common.go` 新增 `StreamHeadersAlreadyCommitted`），把静默丢弃变成可见；取舍写进本文件 §6 与 CHANGELOG |
| B-P2-1 | 新分支排在凭证 / 429 之前，会吃掉 `Retry-After` 冷却与凭证级线路归因 | 成立（我核 `service/channel_health.go:1240` 对 `:1286` / `:1299` 的位置）。改：状态码白名单排除 401/403/408/429/504/524，新增 429 保留 Retry-After 与 401 归凭证类的回归测试 |
| B-P2-2 | `err.GetErrorCode() == types.ErrorCodeModelNotFound` 不看来源，而该码在 `middleware/distributor.go:311/315` 被网关自己用作「此刻没有空闲渠道」，`abortWithOpenAiMessage` 还会写进客户端 code | 成立（我核两处调用点与 `middleware/utils.go:17-32`）。改：删除码支判定（含 `openAIError.Code` 子串匹配），只按消息文本判定；新增本地 503 形状的回归测试 |
| B-P2-3 / A-P2-2 | `strings.Contains` 无词边界，`unknown model_name field` 误伤；同时 ``model 'qwen3:32b' not found`` 这类插名写法漏判 | 成立。改：短语改词边界匹配，另设「同串出现 model 且出现 not found / does not exist / is disabled」窗口判定，并加容量、上下文窗口、not supported、参数名等反向排除；新增两侧回归测试 |
| B-P2-4 / A-P2-1 | 注释、断言与 CHANGELOG 写「保留跨渠道重试」，但 404 / `model_not_found` 形状仍被 `isDeterministicModelNotFoundError`（`controller/relay.go:829-871`）钉在当前渠道 | 成立。改：分类注释、测试断言与 CHANGELOG 改成「健康层不追加线路排除；本请求是否换渠道仍由 `shouldRetry` 决定」；两份词表的合并登记为阻塞后跟进项（下表） |
| A-P1 之外 | 计数口径 74 与 80 不一致；`PingData` 行号是基线口径；`addUsedChannel` 口径写错；「500 原先记 ignore」不准确 | 全部按实测订正（见 §2、§1） |
| A-P2-3 | 同源 `Written()` 门槛还有 3 处未放宽（`isUnsafeReadResponseBodyRetry`、`pickTerminalRelayError`、`responses_handler.go:691/777`） | 登记为跟进，不在本分支扩大改动面 |
| A-P2-4 | 转换器状态（`ClaudeConvertInfo` / `GeminiConvertInfo`）不随尝试复位，字节门成为唯一防线 | 已写入 `OnlyStreamKeepAliveWritten` 注释；把分配移进 attempt 边界登记为跟进 |
| A-P2-5 / A-P2-6 | `relay/relay_task.go:246-299` 的缓冲写让 `Size()` 不等于已交付字节；websocket/realtime 绕过 `Size()` | 两条均判当前不可达（前者 `IsStream` 为假不装计数器，后者 `GenRelayInfoWs` 走 `isStream=false`），评审已核实为 fail-closed；登记为跟进 |
| A-P3-2 | 一个提交做了两件事（keepalive 与 model_unavailable），违反项目 §10 原子提交 | 承认。本轮不再拆分（评审与验证记录已按两条线分别登记），下一批同类改动按主题分提交 |
| A-P3-3 | 函数名暗示「只有保活心跳」，实际计数含扫描器 ping 与 bootstrap 探测 ping | 已在注释里点名三类来源 |
| B-P3-1 | 新分类在观测面不可见：`record.Kind` 仍是 transport，前端只显示普通传输冷却 | 成立，登记为跟进（需要 `record.Kind` 与前端映射一起改） |
| B-P3-4 | `channel_health.go:1397-1400` 在记录构造失败时不释放半开探测租约 | 既有缺陷，非本提交引入，登记为跟进 |

## 6. 评审第二轮（被评稿 `d9299ad48`）与处置

两路 delta 复评均在自己那把只读工作树里 `checkout d9299ad48` 后核对 HEAD 与空 status，
并各自做了新的注入。一致结论：`d9299ad48` 不可收口。

| 编号 | 内容 | 处置 |
| --- | --- | --- |
| A-N1 / B-N8 | `StreamHeadersAlreadyCommitted` 只认 ping 计数，恰好漏掉我用来论证「丢头非本提交引入」的前导帧路径（Claude `message_start`、Responses bootstrap 从不写 ping 就换渠道），那些路径仍静默 | 成立。谓词换成 `c.Writer.Written()`：「能不能重放」要字节核算，「还能不能加响应头」只要头块上线（gin v1.12.0 `WriteHeaderNow` 把 size 从 -1 置 0、`Written()` 判 `size != -1`），两个问题在注释里分开写 |
| A-N3 / B-N3 | 「同串出现 model 且出现谓语」没有邻接约束：`upstream route not found for this model request`、`Previous response ... not found for model gpt-5`、`Tool ... not found in the model's tool list`、`uploaded file not found; model ...` 全被判成线路死亡且 `Immediate` 首次即摘线 | 成立。改成邻接正则 `\bmodel\b[\w .\'`"/:_-]{0,60}?\b(not found|not exist|does not exist|is disabled|has been disabled)\b`，gap 不含逗号分号换行故不跨子句；另外 `err.Error()` 与 `openAIError.Message` 常为同一段文字，拼接分隔符从空格改为 `; `，否则重复文本缝出的假相邻会让负例全挂 |
| B-N2 | 排除表整串否决，把 `Model not found. Available models: gpt-4o (128000 tokens)`、`The model gpt-6x was not found or not supported`、`This model is disabled for your plan (0 tokens remaining)` 挡在门外（A4 直接退回本类要修的 `parameter`） | 成立。收窄后验证为死代码并整表删除：容量与上下文窗口文案在新窗口判定下不会产生 `model` 紧邻谓语的形态，留一张没有用例能触达的排除表只会掩盖回归 |
| B-N1 / A-N3 牙齿 | 排除表与「必须含 model」两道防线注入后测试仍全绿（B 的 I5/I6、A 的 INJ-2 均 RC=0） | 成立。本轮补 11 条用例（4 正向 + 7 反向），并对邻接窗口、词边界、头块谓词三条各做一次注入（见 §4 第三轮注入台账） |
| A-N-3 短语表 | 裸 `unknown model` / `unrecognized model` 会吃掉 `unknown model field in body` | 成立。两条裸短语删除，改为 `unknown model name` / `unrecognized model name`，方向上宁可漏判 |
| A-N-4 | 提交信息「不再静默丢掉」只对写过心跳的子集成立 | 随 A-N1 修复后措辞成立；CHANGELOG 补「或只 flush 过头」 |
| B-N4 / N5 / N6 | 503 仍在白名单而 `isChannelCredentialUnavailable` 也吃 503；403 被排除导致 `disabled for your organization` 不冷却；model 分支排在 first-data-timeout 的 `RequestRetry=exclude` 之前 | 成立、登记为跟进（同族顺序问题，一轮改到位更省事），不阻塞 |
| A-N7 / B-N7 | 「字节门是唯一挡住转换器状态泄漏的东西」这句过强：门保证客户端没收到内容帧，不保证上游没把帧读进转换状态 | 成立。注释改为「未闭环假设」，`ClaudeConvertInfo`/`GeminiConvertInfo` 移进 attempt 边界仍是跟进项 |
| A §3 | 头块已提交时记的警告会在**从未换渠道**的慢首字节流上出现，措辞 "on this relay attempt" 误导 | 成立。日志改为不暗示换渠道："response header block already sent to the client, upstream header X cannot be added to this response" |
| A §0 / B §0 | 独立核实提交未被注入态污染：`git cat-file blob d9299ad48:service/channel_health.go` = `72635cf893…`，与文档记录的还原哈希一致，且文件内已无码支判定 | 通过，无需处置 |
| B §4 | 文档仍有两处行号偏差（`addUsedChannel` 末位 `:4406` 应为 `:4407`；`isUnsafeReadResponseBodyRetry` 实际 `2766-2778`），「80 条」缺可复算口径 | 成立，本轮一并订正（见 §2） |

## 7. 保留项与未覆盖边界

- 未在隔离栈做端到端前后对照：完全隔离开发环境的管理端登录凭据不在本会话内，
  3001 上的渠道/令牌接线无法执行。已覆盖的是单元与判定链语义，未覆盖真实链路。
- `general_setting.channel_health_enabled` 现为 `false`，第 4 项改动在现网不产生冷却
  效果；需要显式打开该开关（属生产配置变更，需用户授权）。
- 现网 80 条超 60s 失败中，49 条是上游在 300s 整点断流（`use_time` 全为 300，渠道
  211 magpie-local，映射模型 `Efficient`）。本改动只在「尚未下发真实帧」时放行重试；
  是否属于可放行范围取决于该 300s 内有没有转发内容帧，日志的 `completion_tokens` 在
  错误行恒为 0，不能据此判定，需真机或隔离栈复现确认。
- 11 条 `use_time <= 60` 且只尝试 1 个渠道的快速 400（8 条停用模型、3 条超长）无法由
  本改动解释：已排除渠道亲和、SkipRetry、确定性模型缺失、重试预算与状态码范围，
  剩余候选未定位，登记为待复现项。
- `isUpstreamModelUnavailableError` 与 `isDeterministicModelNotFoundError` 在
  `no such model` / `model does not exist` 等措辞上重叠：健康侧冷却该线路，重试侧仍
  禁止换渠道。存在渠道级模型映射时该禁止是否成立需单独评审，不在本分支处理。
- 未做 Codex / Claude Code 真机复验。客户端在只收到 SSE 注释帧后接收新的完整流是
  协议允许的行为，且仓库已有同形态先例（Responses bootstrap 恢复在换渠道前先
  `SetEventStreamHeaders` + `PingData`）。
- 本分支不改 `relay/responses_handler.go:554` 的同名门槛（其语义是同一渠道内的
  Responses 兼容重试，不是跨渠道换线）。
- 时长放大的取舍（评审 A 路未量化的一条）：放行后一个每轮都卡到上游超时的流式请求，
  最坏占用 `RetryTimes` 轮长尝试（现网 `RetryTimes=3`，样本单轮 300s）。预算仍由该既有
  运营参数决定，本分支不新增超时开关；要收窄请在管理端调 `RetryTimes`。
- 评审登记的跟进项，均不在本分支处理：
  - 其余三处同源 `Written()` 门槛未同步放宽（`controller/relay.go:2766-2778`
    `isUnsafeReadResponseBodyRetry`、`controller/relay.go:1056-1058`
    `pickTerminalRelayError`、`relay/responses_handler.go:691/777`），因此"心跳不阻断换渠道"
    目前只在 `shouldRetry` 一条链上成立；前两处漏改方向是 fail-closed。
  - `isDeterministicModelNotFoundError`（`controller/relay.go:829-871`）与
    `modelUnavailablePhrases` 是两份会各自漂移的词表：同一句"线路已死"的信号，
    一种措辞会换渠道、另一种不换。合并成单一事实源需要同时评审重试语义，单独开。
  - 转换器状态 `ClaudeConvertInfo` / `GeminiConvertInfo` 按请求分配、不随尝试复位
    （`relay/common/relay_info.go:82-95`、`:627`），目前只靠字节门挡住残留状态跨轮泄漏。
  - `model_unavailable` 在观测面上仍显示为普通传输冷却：`record.Kind` 未区分
    （`service/channel_health.go` 记录构造处），前端也没有对应文案，需要 Kind 与前端映射一起改。
  - `service/channel_health.go:1397-1400` 在记录构造返回 false 时不释放已预留的半开探测
    租约（既有缺陷，非本提交引入，默认 15s 后自愈）。
  - 本地错误若把上游"model not found"文案嵌进消息（`middleware/distributor.go:311` 会带
    `err.Error()`），仍可能被判成线路死亡；当前靠"选路错误不含该文案"这一事实而非代码护栏。
