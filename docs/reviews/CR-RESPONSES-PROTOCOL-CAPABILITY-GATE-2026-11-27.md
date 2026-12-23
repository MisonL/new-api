# CR-RESPONSES-PROTOCOL-CAPABILITY-GATE-2026-11-27

采样时间：2026-11-27（+08），工作区 `dev`（基线 HEAD `5992f6ae2`），生产容器
`new-api`（commit `4527d7666-litefix2`）。范围：优化清单 F1「`/v1/responses`
落到 Anthropic 协议渠道必失败且 SkipRetry 不换渠」。性质：修复 + 测试。
方法：静态读码 + controller 包内 httptest 全链路用例 + 反向验证。

## 1. 结论

1. 在既有的 Responses 候选预检
   （`shouldSkipChannelForResponsesToChatCompatibility`，`controller/relay.go:1441`）
   顶部增加协议能力闸门：渠道类型按能力快照
   `ResolveResponsesChannelCapability(channel.Type).SupportsResponses`
   判定不原生支持 Responses，且没有任何可匹配的 responses-to-chat 桥规则时，
   跳过该渠道。首跳（`getChannel` 初始渠道路径与 distributor 选定路径）、
   重试循环、以及选渠器内部的 `CandidatePreflight` 三个入口全部生效。
2. 跳过使用新原因码 `unsupported_responses_protocol`，并返回新哨兵错误：
   `ErrorCodeChannelModelMappedError` + `503` + `SkipRetry`，文案只含渠道 ID
   与类型，不含密钥信息。哨兵已登记进 `isProtocolIncompatibleSkip`，因此
   优先级推进与终态错误选择正常工作。
3. 修复后的三种关键形态：
   - grok-4.6 形态（首跳 native 上游 4xx 后重试）：重试不再落到 type14，
     type14 上游调用次数为 0，客户端得到 503 哨兵（此前是上游 403 或
     type14 的转换错误）。
   - glm-5.3 形态（首跳即 type14、存在更低优先级 native）：首跳直接跳过
     type14，请求落到 native 渠道。
   - 全 type14 且无桥：明确失败（503 哨兵、SkipRetry），按跳过数有界推进
     优先级，不重复浪费重试、无上游调用。
4. 准入放行条件与协调者裁定一致：原生支持 OR 桥规则可用。桥启用时 type14
   继续走原逻辑，行为与现状一致；`/v1/chat/completions` 零影响（函数入口对
   非 `RelayModeResponses`/`RelayModeResponsesCompact` 直接返回 false）。
   未改 `shouldRetry` 语义，未扩大 SkipRetry 面，未新增第二份能力表，未改
   转换实现。
5. 本改动尚未部署到生产：生产二进制 `4527d7666` 无此代码，部署后生效。

## 2. 代码改动

- 闸门：`controller/relay.go:1465-1499`。位置在请求解析（含 opaque 判定）
  之后、Codex 动态头检查之前，`channelOtherSettings` 的解析从原 opaque 分支
  前上提到闸门处复用（原重复声明删除）。桥查找直接复用
  `service.FindResponsesViaChatRule`（`service/openai_chat_responses_compat.go:79`），
  仅 `RelayModeResponses` 下调用（该函数对非 Responses 模式恒返回 nil），
  渠道设置按候选渠道解析（`responsesCompactionChannelOtherSettings`、
  `nativeCompactionChannelSetting`）。规则查找错误（请求形状不合法）原样
  上抛，与既有约定一致。
- 哨兵与原因码：`errResponsesProtocolUnsupported`（`controller/relay.go:2119`）
  与 `unsupportedResponsesProtocolChannelError`（`:2124`），
  reason 常量 `unsupported_responses_protocol`（`:1850`）。
- 登记：`isProtocolIncompatibleSkip` 的 `errors.Is` 链（`:1438`）。
- 用户侧路由摘要：`model/log.go:201` 的
  `userVisibleResponsesRoutingReasons` allowlist 增加新原因码，与其余
  Responses 兼容性跳过原因保持一致（原因码为纯文本，不含渠道密钥信息）。

## 3. 测试与验证

新增 `controller/relay_protocol_capability_preflight_test.go`（7 个用例）：

1. `TestResponsesPreflightSkipsNonNativeProtocolChannelWithoutBridge`：
   type14 + Responses + 策略关闭被跳过、错误码/状态码/哨兵/登记正确；
   type1 放行。
2. `TestResponsesPreflightIgnoresProtocolGateForChatRelayMode`：
   chat 模式不进入闸门（chat 零影响固化）。
3. `TestResponsesPreflightKeepsNonNativeChannelEligibleWhenBridgeEnabled`：
   AllChannels 桥规则启用时 type14 放行。
4. `TestResponsesPreflightSkipsNonNativeChannelWhenBridgeRequiresToolBridgeButRequestDoesNot`：
   `OnlyWhenToolBridgeRequired` 且请求不需要桥时 type14 被跳过。
5. `TestGetChannelSkipsNonNativeResponsesInitialChannelAndSelectsCompatibleOne`
   （glm-5.3 形态）：首跳 type14 被跳过，选中 type1；`use_channel=["5101"]`。
6. `TestGetChannelExhaustsNonNativeResponsesChannelsWithProtocolError`
   （全 type14）：返回哨兵错误（`ErrorCodeChannelModelMappedError`/503/
   `errors.Is` 命中），`use_channel=["5201"]`。
7. `TestRelayResponsesFailoverSkipsNonNativeChannel`（handler 级全链路）：
   真实 `Relay` 入口 + 两个 httptest 上游；native 渠道返回 403 后，type14
   上游调用计数必须为 0，客户端得到 503 哨兵；`use_channel=["5102"]`；
   routing skips 含 `{ChannelID:5101, Reason:unsupported_responses_protocol}`；
   响应体不含令牌字样；预扣费已返还。

反向验证（临时扰动后恢复）：

- 禁用闸门（条件改为 `if false && ...`）：5 个用例变红（1、4、5、6、7），
  其中 5 报 `expected 5102, actual 5101`；7 的日志显示
  type14 渠道确实被调用（Claude 转换返回 400）且客户端得到上游 403，
  正是本缺陷的现场复现。
- 移除 `isProtocolIncompatibleSkip` 中哨兵登记：3 个用例变红（1、6、7），
  说明终态错误返回路径确实依赖该登记。
- 恢复后 7 个用例全绿。

完整验证（本次运行）：

```bash
go build ./...                                    # exit 0
go test ./controller ./relay ./relay/common ./model ./service -count=1
# ok controller 20.5s / relay 4.7s / relay/common 0.1s / model 15.7s / service 23.3s
# model/log.go 改动后复跑：ok model 15.4s / service 28.8s；go build ./... exit 0
```

controller 全量包含既有 Responses 预检/路由/重试全部用例，均保持通过。

测试骨架说明：第 5、6 个用例刻意不预设 `relayInitialChannelConsumedKey`
与 `use_channel`，让 `getChannel` 走首跳路径。此前版本预置了这两项，导致
选渠器在任意 retry 下都会把初始渠道从排除集合剔除，用例在闸门关闭时也能
通过（对闸门不敏感）；已修正并完成上述反向验证。

## 4. 边界（协调者要求记录）

- `specific_channel_id` 钉住 type14 + Responses：预检对首跳同样生效，跳过时
  返回新哨兵错误而不是静默换渠。这是刻意的行为变化：此前请求会发向 type14
  并在转换阶段失败（错误为协议转换不支持或上游错误），现在提前显式失败且
  错误信息指明原因。钉住的渠道不会被替换。
- `OnlyWhenToolBridgeRequired` 规则且请求不需要桥：`FindResponsesViaChatRule`
  返回 nil，type14 被跳过。即该规则只覆盖真正需要桥的请求，其余请求仍被
  闸门拦截。
- Compact 模式不查桥（`FindResponsesViaChatRule` 对非 Responses 模式恒返回
  nil），type14 在 `/v1/responses/compact` 上总被跳过；具体 compact 兼容性
  仍由既有分支判断，本改动未改变其语义。
- 能力覆盖：渠道可通过 capability registry 覆盖 `SupportsResponses`（例如
  实际能讲 Responses 协议的非原生类型代理），闸门尊重该覆盖，不会误伤。
- opaque replay 请求（`request` 为 nil）：桥判定视为不可桥，type14 在闸门被
  跳过；与既有 opaque 分支的跳过结果一致，仅哨兵/原因码不同。
- 终态错误：native 渠道单次失败后进入全 type14 时，由于只有一次真实尝试，
  `pickTerminalRelayError` 不重排（attempts<2），客户端得到 503 哨兵。若
  此前已有多次真实失败尝试，终态仍按既有规则选择（例如带 Retry-After 的
  429 或 4xx），本改动不改变该选择逻辑。
  （2026-12-24 补充：多次真实尝试后，协议哨兵让位给尝试账本——有 4xx 仍按
  既有档位选择，全 5xx/超时/传输类改取最后一次真实上游尝试，不再返回本地
  协议哨兵；见 `CR-TERMINAL-ERROR-LEDGER-2026-12-24.md`。）
- F4：未知渠道类型静默回退 OpenAI 协议的问题仍存在，见
  `CR-PROTOCOL-PATH-EVALUATION-2026-11-27.md` §F4；本批次不修。
- F2（Anthropic 渠道不支持的其它原生端点）、F5（模型映射可改变上游子协议）
  同见 P3-10 CR，本批次不修，仅记录。

## 5. 未覆盖边界

- 未在生产验证：未部署、未重启生产容器；全部行为验证在 controller 包内，
  使用内存 SQLite 与 httptest 上游。
- 桥启用时 type14 端到端转换成功链路未新增 httptest 用例；既有 Responses
  桥相关用例在 controller 全量中保持通过。
- 本改动无 SQL/迁移变更，未覆盖 MySQL/PostgreSQL 差异。
- 新原因码在前端按既有 usage-logs 渲染路径显示为纯文本，未单独做前端验证。

## 6. 同批次 F3：rerank 转换失败前置

`claude`/`xai`/`mistral` 的 `ConvertRerankRequest` 由返回 `(nil, nil)` 改为返回
包裹 `service.ErrProtocolConversionUnsupported` 的明确错误
（`relay/channel/claude/adaptor.go:105-107`、`relay/channel/xai/adaptor.go:94-96`、
`relay/channel/mistral/adaptor.go:61-63`）。此前该路径会把 `null` 作为请求体
发往上游（`relay/rerank_handler.go:54-62` 的 `common.Marshal(nil)`）；现在
`RerankHelper` 在本地以 `convert_request_failed` + SkipRetry 失败，不发上游请求。
仅影响 `/v1/rerank` 打到这三类渠道的请求，无正常路径变化。

新增 `relay/rerank_protocol_conversion_test.go`：三渠道表驱动（转换必须返回
可 `errors.Is` 命中哨兵的错误）+ RerankHelper 层（错误码
`convert_request_failed`、SkipRetry、哨兵）。反向验证：回退 claude 为
`(nil, nil)` 后两个用例失败，链路直接尝试发出上游请求。

验证：`go build ./...` exit 0；
`go test ./relay ./relay/channel/claude ./relay/channel/xai ./relay/channel/mistral ./relay/common ./controller ./model ./service -count=1`
全部 ok（relay 4.3s，controller 18.0s，model 11.9s，service 20.5s）。
