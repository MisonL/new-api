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

按耗时分组的相关性（同一批 100 条，下称采样 A）：

- `use_time > 60` 的 80 条全部是流式、全部只尝试 1 个渠道。
- `use_time <= 60` 的 20 条里 4 条尝试了 2-3 个渠道，其余 16 条只尝试 1 个。

采样 A 的原始 JSON 没有落盘，第三轮补写的秒数区间拆解（`80 = 49 + 20 + 6 + 2 + 2`）
实算只有 79，属手写求和失配，已删除；改为在同一入口重采样一次（采样 B），命令与脚本
输出原样贴在下面。结论方向与采样 A 一致：超过 60s 的失败全部是流式且 `use_channel`
长度为 1，即这些请求一次都没有换过渠道。

```bash
node ~/.agents/skills/newapi/scripts/api.js GET '/api/log/?p=0&page_size=100&type=5' > type5.json
python3 -I count_type5.py
```

计数口径（不依赖脚本也能复算）：每行取 `use_time`（整字段，单位秒）、`is_stream`、
`other.admin_info.use_channel` 的长度、`other.status_code`、`content`；慢组条件
`use_time > 60`；签名按 `content` 去掉 `(request id: …)` 后压空白并截断到 70 字符。

```
n_total=100
n_use_time_gt_60=48
  of_slow is_stream_true=48
  of_slow len(use_channel)==1=48
  of_slow len(use_channel)>=2=0
n_use_time_le_60=52
  of_fast len(use_channel)>=2=0
sum_groups=100
slow by (signature, status_code):
  n=44 status=500 use_time=70..443  status_code=500, Qoder: connection lost mid-reply (ECONNRESET: The soc
  n=2 status=429 use_time=88..94  status_code=429, 这条线路此刻请求较多，触发了上游限流，不是您的账户问题。系统已自动帮您试过 3 条线路，这次都没成功；稍等
  n=1 status=429 use_time=66..66  status_code=429, 这条线路此刻请求较多，触发了上游限流，不是您的账户问题。系统已自动帮您试过 2 条线路，这次都没成功；稍等
  n=1 status=524 use_time=131..131  status_code=524, bad response status code 524
fast by (signature, status_code, channels):
  n=40 status=429 channels=1  status_code=429, Account balance exhausted. Please top up your balance
  n=7 status=500 channels=1  status_code=500, reasoning_effort "max" is not supported by Claude
  n=3 status=500 channels=1  status_code=500, upstream error: do request failed
  n=1 status=500 channels=1  status_code=500, Qoder: connection lost mid-reply (ECONNRESET: The soc
  n=1 status=502 channels=1  status_code=502, unexpected EOF
multi_channel_rows n=0 use_time=[]
```

`44 + 2 + 1 + 1 = 48`，由脚本给出而不是手写求和。采样 B 没有出现 `use_channel` 长度
大于等于 2 的行，采样 A 的 4 条多渠道行未在本批复现（时间窗不同），因此「慢请求不降级」
这一条以两批共同的单向证据为准：慢请求全部长度为 1。采样 B 的 `fast` 组同时给出
`reasoning_effort "max" is not supported by Claude` 7 条（`status=500`、渠道数 1），
即 §7 登记的该形态在现网仍在发生。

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
   第四轮定稿的判定形态：状态码白名单（400/404/409/422/500/502/503）先过，
   `err.Error()` 与 `openAIError.Message` 以 `"; "` 拼接（避免重复文本被空格缝成相邻），
   再由**一条**正则同时承担短语支（`\b` 收口 + 复数容忍）与邻接窗口支
   （`model` 后 120 字节内出现谓语，gap 不含逗号/分号、点号要求后接单词字符）；两份文本
   各自先把换行折成 `"; "` 再进判定，因为 `strings.Fields` 会把换行摊平成空格。
5. `relay/helper/common.go` + `relay/helper/stream_scanner.go`：新增
   `StreamHeadersAlreadyCommitted`，谓词取 `c.Writer.Written()` 而不是心跳计数，
   因此「只 flush 过头块、一个字节都没写」也被算作头块已上线；`copyCodexResponsesHeaders`
   在这种情况下把上游响应头改成**记一条警告日志**，不再静默丢弃。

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

**INJ-D 的推论是错的，第四轮订正。** 当时的写法是「rc=0 说明这层挡不住任何回归，属死代码，
删掉」。两条独立评审线在第三轮各自构造出行为会翻而测试全绿的输入（B 线还专门做了反向
注入 J4：把词边界恢复回来，`TestClassifyChannelHealthFailure` 仍 rc=0，但
`No such models available` 的归类从 `model_unavailable` 翻成 `parameter`）：
「注入后 rc=0」只证明**没有用例能区分**，不证明**没有输入能区分**。按前者删掉的代码，
等于把一条真实行为差换成注释里的断言。后果在现网文案上是可测的：`no such model` 是
`no such model_name parameter` 的前缀，`unknown model name` 是 `unknown model namespace`
的前缀，子串匹配会把参数名错误判成线路死亡并 `Immediate` 摘线 30s。

第四轮处置：词边界语义不再作为「第二层」单独存在，而是并进同一条正则
（`(?i)\b(?:短语表)\b` 加邻接窗口支），并补上真正能区分的用例（见下方第四轮台账）。
同一个判据错误也出现在「gap 允许 `.` 所以不跨子句」这句话上——注释写着不跨子句，代码里
`.` 在 gap 类中照样跨。第四轮改成「点号后必须紧跟单词字符」并补三条跨句/多行负例。

> 本节以上一段落描述的「删除排除表 + 子串匹配」形态已被第四轮推翻，仅作为台账保留。

第四轮（两条评审线在同一处收敛后的重写；机器重启后在持久路径重跑，见 §9）。先红后绿：
第三轮代码 + 第四轮用例翻红 13 个子用例（`/Users/mison/new-api-evidence/failover-r4/verify4.log`，
`RED rc=1 subtests_red=13`），同一批用例在第四轮代码下 `GREEN rc=0`。逐条对应一个判定面。

```
Round4Boundaries/cool_double_quoted_model_name              漏判：gap 缺双引号
Round4Boundaries/cool_was_disabled_wording                  漏判：没有 was disabled 谓语
Round4Boundaries/keep_cross_sentence_after_period           误伤：句号在 gap 内，跨句缝合
Round4Boundaries/keep_unknown_model_namespace_word          误伤：子串吃进 namespace
ProbeShapes/cool_vertex_double_quoted_id                    漏判：Vertex 用双引号包 id
ProbeShapes/cool_bracketed_id                               漏判：方括号包 id
ProbeShapes/cool_parenthesised_id                           漏判：圆括号包 id
ProbeShapes/cool_at_suffix_version                          漏判：@ 版本后缀
ProbeShapes/keep_model_name_is_a_parameter                  误伤：no such model 是 model_name 的前缀
ProbeShapes/keep_multiline_body_period_then_new_sentence    误伤：多行体摊平后跨句
ProbeShapes/keep_two_sentences_period_space                 误伤：句号 + 空格跨句
ProbeShapes/keep_newline_separated_clause_lines             误伤：换行被 Fields 摊平后跨行缝合
ProbeShapes/cool_long_id_over_60_bytes                      漏判：81 字节 gap 被 60 上限挡住
```

同一批用例在第四轮代码下全绿。另有几条在第三轮代码下也是绿的，它们是钉而不是修复证据：
`cool_plural_no_such_models`、`cool_bedrock_arn_inner_model_word`、
`cool_long_id_over_60_bytes`、`status_whitelist` 的正负例。其中 ARN 那条最初被我当成
「窗口长度」的证据——实测它的匹配点是 `provisioned-model` 里的那个 `model`，gap 只有
14 字节，跟 60 上限无关；另加 gap 实测 81 字节的 `long_id_over_60_bytes` 才真正钉住放宽
后的窗口。

注入（每条要求扰动落上、指定用例翻红、还原后哈希一致；基线 `service/channel_health.go`
sha256 `ee69fd8e2adf06532ed45da949a5c36ffa89171ad4b6c52f7666242ffae183db`，全部跑完仍等于
该值）：

```
INJ-E1 点号规则退化（|\.\w) -> |\.)   rc=1  keep_cross_sentence_after_period 与
       keep_two_sentences_period_space 两条翻红；keep_multiline_body_period_then_new_sentence
       此条不再翻红——它的换行已被 clauseSeparators 拦下，改由 INJ-E10 证明有牙
INJ-E2 短语支去掉 \b 收口               rc=1  namespace 与 model_name 两条负例翻红
INJ-E3 gap 去掉双引号                   rc=1  两条双引号正例翻红
INJ-E4 谓语去掉 was disabled            rc=1  was_disabled 与 @版本两条正例翻红
INJ-E5 gap 只加逗号                     rc=1  仅 keep_comma_ends_the_gap 翻红
INJ-E6 删除状态码白名单守卫             rc=1  KeepsAuthAndRateLimit… 翻红（429 的 Retry-After 被抢）
INJ-E7 gap 去掉 [ ] ( ) @               rc=1  方括号、圆括号、@版本三条正例翻红
INJ-E8 窗口上限退回 60 字节             rc=1  cool_long_id_over_60_bytes 翻红
INJ-E9 去掉复数容忍（no such models?）   rc=1  cool_singular_no_such_model 翻红
INJ-E10 去掉换行折叠                     rc=1  keep_newline_separated_clause_lines 翻红
```

INJ-E5 第一次跑的时候红点比预期多两条：脚本里「加逗号」的新串少写了一个字符，一次扰动
同时加了逗号又删了双引号，归因不干净。发现方式是把红点集合与预期逐条对照，不是看退出码
（两次退出码都是 1）。按单改动重跑后只剩 `keep_comma_ends_the_gap` 一条红，才是「逗号不在
gap 内」的证据。

第四轮门禁（`/Users/mison/new-api-worktrees/failover-fix`，被评稿工作区，基线提交
`cca62521b0b232c6960ebd81a1a752c72d362513` 之上未提交改动；日志在 `/Users/mison/new-api-evidence/failover-r4/`）：

```
go test ./controller ./model ./relay/common ./relay/helper ./service -count=1
  ok controller 33.697s / ok model 29.195s / ok relay/common 0.145s
  ok relay/helper 23.933s / ok service 41.577s                     FULL_EXIT=0
go vet ./controller ./model ./relay/common ./relay/helper ./service  VET_EXIT=0
gofmt -l <八个受改 Go 文件>                                          FMT_EXIT=0 无输出
timeout 300 make verify-versioning                                   VER_EXIT=0
go test -race -timeout 45m ./relay/helper ./service -count=1
  ok relay/helper 25.212s
  FAIL service 424.010s：1 条 WARNING: DATA RACE，被报在
  TestLoadSyntheticCompactStateUsesRedisTtlWhenExpiresAtMissing          RACE_EXIT=1
go test -race -timeout 45m ./service -count=1                        （重跑）
  ok service 449.392s，DATA RACE 计数 0                             BRANCH2_EXIT=0
go test -race -timeout 45m ./service -count=1                        （基线 510ec4ba8 独立工作树）
  ok service 300.321s，DATA RACE 计数 0                             BASE_RACE_EXIT=0
go test -race -timeout 45m ./service -count=1                        （基线第二次）
  ok service 365.362s，DATA RACE 计数 0                             BASE2_EXIT=0
```

那条 race 的两侧栈是 `model/synthetic_compact_state.go:102`（由
`service/responses_synthetic_compact_store.go:277/289/316` 调度的异步回填 goroutine 读）
与 `service/responses_synthetic_compact_test.go:1973` 的 `t.Cleanup` 写，本分支累计改动
10 个文件（`git diff --name-only 510ec4ba8` 加工作区）与 synthetic-compact 路径**不相交**。
取样次数：本分支树共 5 次全量 `-race ./service`（第一轮 10m 预算超时但日志内 DATA RACE
计数 0、第一轮 45m 预算 ok 685.265s、第三轮 ok 568.732s、第四轮先 FAIL 424.010s 后
ok 449.392s），即 1 红 4 绿；基线 `510ec4ba8` 独立工作树 2 次（ok 300.321s、ok 365.362s）
全绿。1/5 对 0/2 的样本量不足以判「与本分支无关」，也不足以判「由本分支引入」，
因此这一条**登记为跟进项而不是被忽略**：回填 goroutine 在测试结束后仍触达包级
`model.DB`，属本仓已知的跨用例残留一族（同型先例：`GetUserCache` 异步回填与
`t.Cleanup` 还原全局配置竞争）。开 PR 前必须再跑一次 `-race` 并在记录里写明结果；
若再红，按缺陷单独修（让回填可 join，或测试内等待回填收敛），不在本分支顺手改。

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
| B-N1 / A-N3 牙齿 | 排除表与「必须含 model」两道防线注入后测试仍全绿（B 的 I5/I6、A 的 INJ-2 均 RC=0） | 成立。本轮补 11 条用例（4 正向 + 7 反向），并对邻接窗口、词边界、头块谓词三条各做一次注入（见 §4 第三轮注入台账）；其中词边界那条注入 rc=0，当时据此判定「该层是死代码」，该推论在第四轮被两条评审线各自的行为反例推翻，见 §4 订正段 |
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
- 采样 A 的 80 条超 60s 失败中，49 条是上游在 300s 整点断流（`use_time` 全为 300，渠道
  211 magpie-local，映射模型 `Efficient`）；采样 B（§2 脚本输出）同族为 44 条，跨
  70-443s，签名一致。本改动只在「尚未下发真实帧」时放行重试；是否属于可放行范围取决于
  该时长内有没有转发内容帧，日志的 `completion_tokens` 在错误行恒为 0，不能据此判定，
  需真机或隔离栈复现确认。
- 采样 A 的 11 条 `use_time <= 60` 且只尝试 1 个渠道的快速 400（8 条停用模型、3 条超长）
  无法由本改动解释：已排除渠道亲和、SkipRetry、确定性模型缺失、重试预算与状态码范围，
  剩余候选未定位，登记为待复现项。采样 B 的快速组由 40 条 429「余额耗尽」主导，未复现
  该 11 条的形状。
- `reasoning_effort "max" is not supported by Claude`（客户端显示「模型服务暂时异常」）：
  现网仍在发生。我自己回查两批：最近 100 条 type=5 里 7 条（§2 采样 B），最近 1000 条
  （跨 162 分钟）里 68 条，占该批 500 类（668 条）的 10.2%，全部 `status_code=500`、
  `error_code=convert_request_failed`、渠道 211、`model_name=deepseek-v4.1-flash` 映射到
  上游 `efficient`、`use_channel` 长度为 1、`use_time` 0-1s。B 线另给过「按 7 天窗口 27 条、
  占 400 类 48.7%」，我在同一入口按状态码复核时核不到 400 这一档（那 1000 条里
  `status_code=400` 为 0 条），故本条只引用自己测得的数字。
  生产跑 v1.3.0，该错误由 `relay/channel/claude/relay-claude.go:580` 产生并被统一包成
  500 + SkipRetry。`510ec4ba8`（v1.4.0）已在 `relay/compatible_handler.go:70-81` 三分：
  unsupported 档按 400 且保留 failover（`relay/compatible_handler_reasoning_effort_test.go`
  三条测试钉住），无效档 400 + SkipRetry，其它保持原语义。因此这一条由「挂 500 且不换线」
  变成「挂 400 且换线」，但仍是终态：没有把 `max` 降到渠道能表达的档位，也没有「只在支持
  的渠道里选路」的编排，候选渠道都不支持时请求照旧失败。是否补降级属产品语义，需用户拍板，
  不在本分支。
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
    `err.Error()`），仍可能被判成线路死亡；`isUpstreamModelUnavailableError` 的注释已写明
    「只允许在确实发出过上游请求的位置调用」，但这是注释级护栏，不是代码级。
- 分类器（第四轮收口后）仍留的判定面，都在 `channel_health_enabled=true` 之后才生效：
  - 窗口只认「model 在前、谓语在后」。反向写法（`Not found: model X`、
    `No deployment found for model X`）不冷却；补反向交替会把
    `upstream route not found for this model request` 这类路由错误吃进来，取舍写在
    `service/channel_health.go` 的 `modelUnavailablePattern` 注释里。
  - 上游把客户端文本回显进 `error.message` 时（`Your message contains disallowed text:
    'model not found'`、`upstream returned an unexpected tool result: model not found`）
    会被当成线路死亡。爆炸半径有限：冷却键含 group + model + route，默认 30s、上限 300s，
    半开探测自愈；但 `Immediate=true` 意味着单条构造文案即可摘线 30s。中继主路径只带上游
    `error.message`：`RelayErrorHandler(ctx, resp, showBodyWhenFail)` 只有在
    `showBodyWhenFail=true` 时才把响应体拼进消息（`service/error.go:161-211`，且经
    `LocalLogPreview` 截断与 `MaskSensitiveInfo` 掩码），而全仓唯一传 `true` 的调用点是
    `controller/channel-test.go:564`（渠道测试），中继与任务轮询路径都传 `false`。
    所以面收窄但没有关死。
  - 带裸换行的相邻写法（`Error: model\nnot found`）不再冷却——折行把它当两个子句处理，
    方向取保守，登记在此。
  - 句号后不留空格的写法（`… normally.The field not found`）仍会被缝成相邻：RE2 没有向前
    否定，gap 用 `\.\w` 表达「点号只在后接单词字符时算」，代价是这种没空格的句尾挡不住。
  - 状态码白名单含 500/502/503：一条真·网关 500 若文案带模型措辞，会走单点 `Immediate`
    冷却而不是 threshold=3 连续观测。负例 `gateway_500_route_wording_keeps_threshold` 钉住
    「谓语先于 model 的 500 文案仍走网关态」，注入 INJ-E6 证明白名单本身有牙。
  - 403 不在白名单，`disabled for your organization` 一类不冷却（方向保守）。
  - 503 同时被 `isChannelCredentialUnavailable` 使用：凭证不可用与线路死亡在 503 上共用
    状态码，谁先命中取决于分支顺序，属词表合表评审的一部分。
- 上面三条（503 凭证抢占、403 漏判、`model` 词表与 `isDeterministicModelNotFoundError`
  双词表漂移）连同前面的 Kind 与前端映射项，统一作为**生产打开
  `general_setting.channel_health_enabled` 之前必须收口的前置项**，不是无限期跟进：
  现网该开关为 `false`，本分支合并不改变线上行为，风险全部集中在启用那一刻。

## 8. 评审第三轮（两路，被评稿 `cca62521b`）与第四轮处置

被评稿提交号 `cca62521b0b232c6960ebd81a1a752c72d362513`，比较基线 `510ec4ba8`。
A 线看回放安全与分类器，B 线看健康分类与运营后果；两线各自在自己的 detached 检出里
读稿、各自做故障注入，未共享中间结论。

| 发现 | 判定与处置 |
| --- | --- |
| A 线 N-6：`.` 在 gap 类里，注释却写「不跨子句」 | 成立。第四轮把点号规则改成「后接单词字符才算 gap」，补负例 `keep_cross_sentence_after_period`、`keep_two_sentences_period_space`、`keep_multiline_body_period_then_new_sentence`（三条在第三轮代码下全红） |
| A 线 N-7 / B 线 T3：gap 缺双引号，doc 串与代码串不一致 | 成立。gap 补 `"`、`[]()`、`@`；正例 `cool_double_quoted_model_name`、`cool_bracketed_id`、`cool_parenthesised_id`、`cool_at_suffix_version`、`cool_vertex_double_quoted_id`；§3 第 4 项与 CHANGELOG 措辞按实际正则改写 |
| A 线 N-8 / B 线 T1：裸子串碰撞 | 成立（两线同一处）。词边界不再是「第二层」，并进同一条正则的短语支 `\b(?:…)\b`；正例补 `cool_singular_no_such_model` 钉复数容忍，负例补 `keep_unknown_model_namespace_word`、`keep_model_name_is_a_parameter` |
| B 线 T2：「换行不在 gap 内故不跨子句」这句是空的 | 成立，且比我原来的说法更准——`strings.Fields` 在进正则之前就把换行摊平成空格，所以「不允许换行」这条保护永远用不上。第四轮两处补齐：点号规则（后接单词字符才算 gap）+ `clauseSeparators` 把 `\n`/`\r\n` 折成 `"; "` 再进判定，并补负例 `keep_multiline_body_period_then_new_sentence`、`keep_newline_separated_clause_lines`；注入 INJ-E10（去掉折行）证明后者有牙。代价登记在 §7：`Error: model\nnot found` 这类裸换行不再冷却 |
| B 线 T4：60 字节窗口挡长模型 id | 成立。上限放到 120；正例 `cool_long_id_over_60_bytes`（gap 实测 81 字节）。同时记一笔反面教训：我最早写的 ARN 用例在第三轮代码下也是绿的，因为匹配点是 `provisioned-model` 里的 `model`、gap 只有 14 字节——它钉的不是窗口长度，别拿它当长度证据（换成 gap 81 的那条才是） |
| B 线 T5：客户端文本被上游回显进 `error.message` 的误伤 | 成立，登记为保留项（§7）。不在本分支加「最小上下文要求」：那会重新引入一层没有用例可钉的防误伤，正是第三轮刚犯过的错；爆炸半径由冷却键（group + model + route）、默认 30s / 上限 300s 与半开探测限界 |
| B 线 T6：`80 = 49 + 20 + 6 + 2 + 2` 实算 79 | 成立。手写求和连续三轮出问题，§2 删除该句，改为脚本逐条计数（采样 B：`44 + 2 + 1 + 1 = 48`），并把命令与输出贴进文档 |
| B 线 T6-3：本轮台账缺还原哈希 | 成立。第四轮台账补记基线哈希与每条注入的还原校验（§4） |
| B 线 T7：缺注释级护栏 | 成立。`isUpstreamModelUnavailableError` 注释新增前置条件段：只允许在确实发出过上游请求的位置调用，新增调用点前先收紧本函数 |
| B 线观测 ③：`reasoning_effort "max"` | 观察成立、处置不同、数字部分未复现。`convertOpenAIRequestError` 的三分支**已有**测试（`relay/compatible_handler_reasoning_effort_test.go` 三条，含「必须允许降级到其他渠道」），缺的不是测试而是「降档或按能力选路」的产品语义。我在 §7 原条目里写的「最近 100 条里 0 条、无证据」是错的，已按实测改写为最近 100 条 7 条、最近 1000 条 68 条；但 B 线给的「占 400 类 48.7%」我核不到——那 1000 条里 `status_code=400` 是 0 条，该形态在日志里全是 500，分组口径需 B 线补命令后再对 |
| A 线重放安全 | 收口。第二轮已确认，本轮复核 `OnlyStreamKeepAliveWritten` 与 `shouldRetry` 自第一轮起未被改动、字节不变量单调、`Written()` 无反向误判（flush-only 由 `StreamHeadersAlreadyCommitted` 单独钉住） |
| B 线 N4 / N5 / N6 | 接受非阻塞，但按 B 线建议改口径：连同词表合表、Kind 与前端映射一起，作为**生产打开 `general_setting.channel_health_enabled` 之前必须收口**的前置项，不再是无限期跟进（§7） |

## 9. 环境事故：机器重启清掉 /tmp，未提交改动丢失后重建

第四轮改动原本在 `/private/tmp/failover-fix` 工作树里，尚未提交；14:36 机器重启把
`/private/tmp` 整个清空，第四轮的工作树、`/tmp/round4` 下的注入脚本与全部日志一起没了。
已提交的第一到第三轮（`b7315f7fb`、`6e8c23b26`、`d9299ad48`、`cca62521b`）与两条未推分支
（`fix/relay-keepalive-failover`、`perf/relay-idle-conn-timeout` 顶端 `1a14f0342`）都在
对象库里，PR #48 的 `6058f19b1` 也已推到 `origin/fix/json-nul-sanitization`，没有损失。

重建口径：第四轮的分类器改动、三个新测试函数与本文档改动按会话内的原文重新落盘，
`service/channel_health.go` 重建后 sha256 与重启前的最终值
`ab4c268d1da383c2317c5cc8e5214c9ba381fbeefc766587bb9e153d016597fb` 逐字节相同，
测试文件差异行数 127 也与重启前一致。第四轮的红/绿与注入台账因此**在重建后的文件上重跑**，
不是引用重启前的输出。工作树与证据目录改放重启不会清的位置：
`/Users/mison/new-api-worktrees/failover-fix`、`/Users/mison/new-api-evidence/failover-r4`。

15:21 本机第二次重启。这一轮已经在持久路径上，`service/channel_health.go`（
`ee69fd8e2adf06532ed45da949a5c36ffa89171ad4b6c52f7666242ffae183db`）与测试文件
（`e219acadda568e295774325e5811206cd647be5ebb4fdc7cf54f93da7b65a439`）重启后逐字节仍在，
未提交改动没有第二次损失；结论是这条纪律有效，不是巧合。第二次重启前已完成的是
`-race ./service` 基线归因（见 §4 门禁段），重启把它的结果文件留在 `$HOME` 里，
因此不必重跑。
