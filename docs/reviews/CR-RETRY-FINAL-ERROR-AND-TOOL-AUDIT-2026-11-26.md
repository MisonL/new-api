# CR-RETRY-FINAL-ERROR-AND-TOOL-AUDIT-2026-11-26

采样时间：2026-11-27（UTC）。范围：`bf867e789` 之上的两个提交
`f32780a75`（重试终态错误选择）与 `e5bc1baf6`（上游 4xx 只读工具历史审计），
外加对渠道孤儿工具历史修复（v2，`CR-TOOL-HISTORY-REPAIR-2026-11-26.md`）
审查遗留两项的收口，以及重试总时长上限的评测结论（仅评测，无代码）。

## 1. 任务 A（P1）：重试耗尽后返回最有信息量的错误

### 1.1 契约

- 失败尝试收集在既有的 `relayUpstreamErrorState`（context key
  `relay_upstream_error_state`）上：`relayErrorAttempt` 记录序号（1 起）、
  渠道 ID、状态码、错误码、`Retry-After` 秒数、错误分类与错误对象本身。
  一个请求一份错误状态，一次循环退出一次选择；未建平行的第二个收集器。
- 分类在尝试发生时记录（`classifyRelayErrorCategory` 当时的 relayInfo 与
  StreamStatus），避免事后用最后一轮的流状态误读早期尝试。
- 客户端可见错误的固定排序（协调者定死）：
  1. body 拒绝类 400（`category == upstream_4xx` 且 `status == 400`）；
  2. 带 `Retry-After` 提示的 429（`status == 429` 且 `retryAfterSeconds > 0`）；
  3. 其余上游 4xx；
  4. 最后一次尝试（= 旧行为）。
  同档取首次出现；保留所选尝试的上游原文、状态码与错误码，包括其
  `ResetStatusCode` 已作用的结果，不做第二次映射。400 优先于 429 的理由：
  请求体确定性非法，"等待 N 秒后重发"是假的行动指引。
- `model_not_found` 保留规则先判：`preservedModelNotFoundError` 只在
  "全部失败尝试都是同一确定性 model_not_found"时命中并直接返回；混入其它
  失败时落入四级排序（混合用例见 1.3）。
- 以下路径保持原样，选择逻辑显式让位：
  - `shouldRetry` 未改动；重试预算与状态码区间语义不变；
  - 已向下游写出内容（`c.Writer.Written()`，流式中途失败）；
  - usage 已按上游回报结算后 break（`ContextKeyUsageSettledBeforeRelayError`，
    错误必须描述计费归属的那次尝试）；
  - 违规扣费终态错误（`violation_fee.*` / CSAM 标记，扣费已按最后一次尝试
    在退款 defer 内完成）；
  - 计费、退款、预扣完全不变：选择发生在写错误响应的 defer（注册最早、
    运行最晚），退款 defer（注册较晚、运行较早）看到的仍是最后一次尝试的
    错误；
- 单次尝试（不重试）路径不变；不足两次尝试时不重排任何东西；
  - `status_code_mapping` 的语义不变（映射仍按各尝试自己的错误作用）。
- 每次尝试仍然各写各的错误日志，内容一字不改；不做历史日志回填；尝试
  清单只活在 context 上。
- 选择发生时输出 INFO 日志（与既有保留规则日志同款风格）：

  ```
  terminal error selected over last attempt: attempts=2 selected_sequence=1
  selected_channel=233 selected_status_code=400 selected_tier=body_rejection_400
  last_status_code=500 selected_error=<MaskSensitiveError 后的上游原文>
  ```

### 1.2 落点

- `controller/relay.go`：`relayErrorAttempt`、扩展
  `relayUpstreamErrorState.attempts`、`recordRelayErrorAttempt` 追加尝试、
  `pickTerminalRelayError` 与档位函数、写错误 defer 接入选择；
  `terminalRelayErrorAfterChannelExhaustion` 改为复用
  `preservedModelNotFoundError`（语义不变）。

### 1.3 测试（`controller/relay_terminal_error_test.go`）

处理器级（httptest 上游 + 隔离 SQLite + 真实 `Relay` 循环）：

```
TestRelayTerminalErrorPrefersBodyRejection400OverLater5xx
TestRelayTerminalErrorKeepsFirstBodyRejection
TestRelayTerminalErrorPrefersBodyRejection400OverRetryAfter429（429→400 / 400→429 两个方向）
TestRelayTerminalErrorKeepsRetryAfter429OverLater5xx
TestRelayTerminalErrorKeepsLastAttemptWithout4xx
TestRelayTerminalErrorSingleAttemptUnchanged
TestRelayTerminalErrorAttemptLogsKeepOriginalUpstreamText
```

选择函数级（直接构造尝试清单）：

```
TestPickTerminalRelayErrorTreatsBare429AsOther4xx      （无提示 429 仍在 5xx 前）
TestPickTerminalRelayErrorKeepsLastForAll5xx           （全 5xx 保持现状）
TestPickTerminalRelayErrorStaysPutAfterUsageSettled    （usage 已结算不改写）
TestPickTerminalRelayErrorStaysPutAfterDownstreamWrite （写流后不改写）
TestPickTerminalRelayErrorKeepsViolationFeeError       （违规扣费不被顶掉）
TestPickTerminalRelayErrorMixedModelNotFoundFallsToTierOrder
TestPickTerminalRelayErrorPreservesPureModelNotFoundBatch
```

混合批次的定死语义（回答"model_not_found + 其它 4xx/5xx 同时存在时最终回哪个、
为什么"）：保留规则的判定条件是 `modelNotFoundAttempts > 0 && otherFailures ==0`，
混入任何其它失败即不命中，落入四级排序；404 的 model_not_found 属于"其余 4xx"档，
若批内还有 400 body 拒绝则 400 胜出（400 解释请求体本身坏了，优先级更高），
若批内没有 400 则 model_not_found 按首次出现胜出。纯 model_not_found 批次的
既有语义（保留确定性答案）不变。

## 2. v2 审查遗留两项收口

- `LooksLikeClaudeMessagesBody` 不再是测试孤儿：跳过原因细分为
  `claude_shape`（Claude 块形状）与 `no_tool_fields`（普通 body 完全无工具
 字段），入口 `ToolHistoryRepairSkipReason`。`non_openai_shape` 值废止，
  v2 文档同步改写（`CR-TOOL-HISTORY-REPAIR-2026-11-26.md` §2）。
- 处理器级"缺 role"用例：`TestTextHelperFailsClosedOnToolCallsMessageWithoutRole`
  钉住 dto 把缺 role 序列化为 `role:""`、修复层对带 `tool_calls` 的空 role
  消息显式失败（400 `invalid_request` + SkipRetry，请求不达上游）；
  `TestTextHelperSkipsMessageWithoutRoleAndWithoutToolFields` 钉住无工具字段
  的缺 role 消息按 `no_tool_fields` 跳过、body 原样发出。

## 3. 任务 B（P2）：上游 4xx 的只读工具历史审计

### 3.1 契约

- `relay/common.AnalyzeOpenAIToolHistory(body []byte) ToolHistoryAudit`：
  单次线性扫描，只读。字段：`has_messages`、`message_count`、
  `role_sequence`（上限 50 + `role_sequence_truncated`）、
  `assistant_call_ids` / `tool_reply_ids`（各上限 50 + truncated 标志）、
  `unanswered_call_ids`、`orphan_reply_ids`、`duplicate_call_ids`、
  `duplicate_reply_ids`、`malformed`。
- 与修复器共用同一配对口径（实现直接镜像
  `RepairOpenAIToolHistory` 的相邻段、首条回复归属、批内重复 id 整组歧义、
  空/空白 id 丢弃不报错），严格解析同样复用修复器的判定
  （非对象消息、非字符串 role、非 assistant 带 tool_calls、tool_calls 非数组、
  调用元素缺字符串 id 都算 malformed）。
- 只记 id 与计数，绝不带出 content / name / arguments（哨兵用例钉住）。
- 挂载：最终出站 body 只读挂到 `RelayInfo.OutboundRequestBodyForAudit`，
  四个点——`TextHelper` 普通分支、`ClaudeHelper` 普通分支、
  `chatCompletionsViaResponses`（均在 repair 之后，审计描述真正发出的
  bytes），以及 pass-through分支（仅当渠道开关打开或解析后的请求带工具
  字段时才从 storage 取 bytes，普通流量零成本）。挂载条件：body 带 OpenAI
  工具标记，或渠道开关打开且 body 不是 Claude 形状（Claude 原生块没有
  OpenAI 消息级字段，审计只会输出误导性的全零，所以不挂）。
  `InitChannelMeta` 每轮尝试重置，重试不串场。
- 写入：`recordRelayErrorLog` 在尝试分类为 `upstream_4xx` 时追加
  `logs.other.tool_history_audit`。5xx、成功请求、无 messages 的 body 不写。

### 3.2 测试

`relay/common/tool_history_audit_test.go`（纯函数 11 例）：合法历史、孤儿调用、
孤儿回复、重复回复、重复调用（整组歧义）、畸形 tool_calls、role 错误携带
tool_calls、messages 非数组、无 messages、超限截断 + 三个 truncated 标志、
内容哨兵不泄漏。

`controller/relay_tool_history_audit_test.go`（处理器级 6 例）：上游 4xx 带审计
且计数正确（开关关闭也一样，审计是只读诊断）、开关打开 + 完整历史仍挂审计、
上游 5xx 无审计、200 成功无审计、无工具字段 body 无审计、pass-through 渠道
开关打开时审计描述原样发出的 body、malformed 直接落 `tool_history_audit`。
另在 `relay/tool_history_repair_test.go` 的 `InitChannelMeta` 用例补审计挂载
重置断言。

## 4. 任务 C（P3）：重试总时长上限 vs 单渠道超时（仅评测）

现状（以代码为据，2026-11-27 读取）：

| 机制 | 值 | 出处 |
| --- | --- | --- |
| `RELAY_TIMEOUT`（整体 client 超时） | 默认 0 = 不设 | `common/init.go:125`、`service/http_client.go:435` |
| `RELAY_RESPONSE_HEADER_TIMEOUT`（等响应头） | 默认 300s | `common/init.go:199` |
| TCP 拨号 | 30s | `service/http_client.go:302` |
| `STREAMING_TIMEOUT`（流内两帧间隔） | 默认 300s | `common/init.go:190` |
| `RetryTimes` | 默认 3（4 次尝试） | `common/constants.go:152` |
| 上游限流跟进上限 | 默认 1 次额外尝试 | `service/upstream_rate_limit_retry.go` |
| 重试循环总时长上限 | 无 | `controller/relay.go` 循环体无 deadline |

评测结论：

1. 最坏挂起已经被单渠道级超时逐段封顶：挂起型上游（连接接受但不响应）
   每尝试最多约 `max(30s 拨号, 300s 响应头)`，重试预算 4 次时整体最坏约
   20 分钟；卡死的流每尝试封顶 `STREAMING_TIMEOUT`（非流式无此段）。
   不存在"无上限"的环节，但"重试中每次尝试都接近封顶"的病态组合下总时长
   可达 RetryTimes 倍。
2.加总时长上限与现有机制的冲突点：
   - 流式请求一旦开始向下游写出，总预算耗尽也必须继续到流自然结束
     （写后的字节收不回），总上限实际只能管"还没写出任何东西"的段，
     收益被响应头超时压缩；
   - 合法的长生成（大 max_tokens、慢推理模型）整体时长可以远超任何固定
     秒数，总上限会把正常慢请求误杀为 504，且误杀后无法区分"网关放弃"
     与"上游故障"，反而污染本次任务 A 的错误归因；
   - 换渠道重试时上游已可能开始计费（如已接收请求），总时长截断在中间
     会放大"上游消耗了但网关不认"的对账缺口，与计费侧
     `ContextKeyUsageSettledBeforeRelayError` 的保护方向相抵触。
3. 取舍建议：保持"逐尝试封顶"的现有结构。若观测到真实的"多次慢尝试叠加"
   事故（生产 `use_time` 分布右尾），优先收紧该渠道的
   `RELAY_RESPONSE_HEADER_TIMEOUT`（渠道级已有 SSRF 客户端同款字段可仿照），
   或降低 `RetryTimes`；两者都不引入新的跨层预算语义。
   本轮不做代码改动。

## 5. 验证记录

### 5.1 单元/回归（本机，2026-11-27）

```
go test ./controller ./relay ./relay/common ./service -count=1
# exit 0
# ok  controller 30.170s / relay 16.774s / relay/common 0.215s / service 35.899s
go vet ./controller  # exit 0（gofmt 无输出）
```

测试期间上游 `TestRelayStopsAfterOneOutboundUpstreamRateLimitFollowup` 的状态码
断言从 502 更新为 429：该用例钉的是"限流只跟进一次"（调用次数与渠道序列断言
不变），终态错误按新排序选择了首个上游 429（其余 4xx 档）而非跟进尝试的 502，
属任务 A 的预期行为变化。

### 5.2 反向验证（`go test -overlay`，不改工作区）

- `pickTerminalRelayError` 替换为直通桩：`TestRelayTerminalErrorPrefersBodyRejection400OverLater5xx`
  等 5 个选择用例 + `TestPickTerminalRelayErrorTreatsBare429AsOther4xx`、
  `TestPickTerminalRelayErrorMixedModelNotFoundFallsToTierOrder` 共 7 条按预期红
  （400→500 回落 500 等），429 提示与无 4xx 两条基线用例保持绿（它们断言的
  就是"不重排"）。
- 摘掉三个守卫（usage 已结算 / 写流后 / 违规扣费）：对应用例红。
- `AnalyzeOpenAIToolHistory` 替换为返回零值：10/11 纯函数用例红（唯一绿的
  `NoMessages` 断言的就是零值本身）。
- `mountOutboundBodyForAudit` 替换为空桩：4xx 审计与开关打开两条处理器用例红。
- 摘掉 `recordRelayErrorLog` 里的审计追加调用：审计用例红。

### 5.3 隔离环境真实验收（2026-11-27 13:20 UTC+8 前后）

环境：`deploy/compose/dev-isolated.yml`，镜像由 `e5bc1baf6`（本任务提交后源码）
经 `scripts/build-docker-local.sh new-api-local:dev` 重建并 force-recreate；
`/new-api --build-info` 输出 `commit=e5bc1baf6e2af18d0a17218358297beac0ea4051-dirty`；
`/api/status` 200。（dirty 后缀来自其它会话的未跟踪文件
`setting/sensitive_test.go`，与本任务无关，未触碰。）

装置（全部隔离，验收后已删除）：隔离网络内两个 alpine mock 上游容器——
`accept-mock-400`（校验孤儿 tool_call 历史并返回真实上游原文 400
`insufficient tool messages following tool_calls message`）、
`accept-mock-502`（返回 502）；隔离库副本渠道 233（400 mock，priority 210，
`repair_tool_history=false`）与 234（502 mock，priority 205），模型 `gpt-4o-mini`
（已定价、隔离库无其它渠道占用）；临时令牌 `accept-tool-audit`（id 145，
管理员用户1）。

请求：带孤儿工具历史的 `/v1/chat/completions`，`Authorization: Bearer sk-acceptaudittoken001`。

```
结果：
客户端响应          http=400，body 为渠道 233 的上游原文（既非最后渠道的 502，
                    也非重试耗尽后本地报出的 500）
INFO 日志           terminal error selected over last attempt: attempts=2
                    selected_sequence=1 selected_channel=233 selected_status_code=400
                    selected_tier=body_rejection_400 last_status_code=500
                    （fallback 的 500 是第三次循环 getChannel 报"没有更多可用渠道"，
                     选择把它换成首个上游 400，链路符合设计）
错误日志            每尝试一行：430716/渠道233 upstream_4xx 400 带 tool_history_audit；
                    430717/渠道234 upstream_5xx 502 不带
审计内容            {"has_messages":true,"message_count":3,"role_sequence":["user","assistant","user"],
                    "assistant_call_ids":["call_orphan_1"],"unanswered_call_ids":1,
                    "orphan_reply_ids":0,"duplicate_call_ids":0,"duplicate_reply_ids":0}
                    （无 content/arguments/name 泄漏）
成功路径            完整历史请求 200，消费日志 430718 不带 tool_history_audit
request_id          失败 202611270520367456005338268d9d6huX2Km38
清理                渠道 233/234、abilities、令牌 145、mock 容器已删除（复查 count=0）
```

## 6. 边界与未覆盖

- 档位判定用尝试记录的 `category == upstream_4xx`：本地产生的 4xx（如请求体
  过大 413 映射、修复层 invalid_request）按分类不是 upstream_4xx，不参与前三档，
  与"最有信息量的上游错误"的目标一致。
- `Retry-After` 为 HTTP-date 时解析为秒差（`service/error.go:209`），负值/不可解析
  按 0 处理，即该 429 落入"其余 4xx"档。
- 审计描述的是渠道开关关闭或修复未改动时的出站 body；开关打开且修复生效时
  审计显示"修复后仍存在的异常"（通常为 0），这是只读诊断的正确口径，两个
  字段（`tool_history_repair` / `tool_history_audit`）在日志里并存、互不覆盖。
- pass-through 挂载依赖 `storage.Bytes()`，磁盘存储时多一次全量读；门控限定在
  带工具标记或开关打开的尝试，普通流量不触发。
- 未跑前端门槛（本轮无前端改动）；未覆盖真实 MySQL/SQLite 方言（日志读写走
  GORM 既有路径，无新 SQL）；Claude 原生块出站（tool_use/tool_result）没有
  OpenAI 消息级字段，审计不适用（设计上不挂载）。
- 生产未部署：本记录只证明源码与隔离环境行为，正式环境仍是旧二进制。
