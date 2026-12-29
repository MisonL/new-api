# CR-RELAY-FAILOVER-KEEPALIVE-2026-12-29：流式保活心跳与停用模型的换渠道失效

## 1. 任务来源与结论摘要

用户要求「什么异常中断都应该自动重试，除非一直持续」，并要求按实际使用情况优化。
基于正式网关 2026-12-29 的错误日志采样与配置读取，定位到两道把跨渠道重试关掉的门，
本分支各修一处：

1. 上游失败前网关已向客户端写过 SSE 保活心跳（默认 60s 一次）时，`shouldRetry` 把
   「响应已写出任何字节」当成「响应已交给客户端」，于是不换渠道直接终态。
2. 上游回答「模型不认识或已停用」被渠道健康归为客户端参数错误（`parameter` /
   `request` / `ignore`），该线路不会被冷却，每个新请求重新撞一次同样的失败。

## 2. 证据

采样命令（只读，newapi skill，不读 `.env`、不回显凭据）：

```bash
node ~/.agents/skills/newapi/scripts/api.js GET '/api/log/?p=0&page_size=100&type=5'
node ~/.agents/skills/newapi/scripts/api.js GET '/api/option/'
node ~/.agents/skills/newapi/scripts/api.js GET '/api/channel/?p=0&page_size=100'
```

日志字段取 `content`、`use_time`、`is_stream`、`other.admin_info.use_channel`、
`other.status_code`、`other.error_code`、`other.error_category`、`other.is_model_mapped`。
每条错误日志一行，`use_channel` 在每次尝试开始时由 `addUsedChannel`
（`controller/relay.go:363`）追加，因此其长度等于该请求实际尝试过的渠道数。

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

- `use_time > 60` 的 80 条全部是流式、全部只尝试 1 个渠道。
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

机制定位：`doRequestWithClient`（`relay/channel/api_request.go:1166-1167`）在发出上游
请求之前就调用 `helper.SetEventStreamHeaders(c)` 并启动 `startPingKeepAlive`，心跳由
`helper.PingData`（`relay/helper/common.go:195`）写 `: PING` 注释帧；而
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

## 5. 保留项与未覆盖边界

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
