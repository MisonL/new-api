# CR-RESIDUAL-PROTOCOL-ISSUES-2026-11-28

采样时间：2026-11-28（+08），工作区 `dev`（评估时 HEAD `f2cefa60e`），生产
容器 `new-api`（commit `4527d7666-litefix2`）。范围：F1/F3 交付后的残留
协议问题复查。性质：先只读评估（一次临时探针运行后已删除，工作区无残留），
随后按批准方向在同一文档上追加已实施的修复（F1 能力表、F3 同类 rerank、
F2 转换驱动失败转移、F4 未知类型 fail-closed），各自独立提交。未重启任何
容器、未部署。

## 1. 结论摘要

1. **F1 闸门误伤原生支持 Responses 的渠道类型（潜伏回归，本批引入，已修）**：
   `defaultSupportsResponsesCapability` 只认 OpenAI/Azure/Codex，但 ali(17)、
   perplexity(27)、cloudflare(39)、deepseek(43)、volcengine(45)、xai(48) 的
   adaptor 都实现了 Responses 链路（转换透传 + 专用 URL + 响应处理）。F1 闸门
   在无 `supports_responses` 覆盖时会把这六类渠道从 `/v1/responses` 候选中
   剔除。生产当前只有 type 1/14 渠道（实测 55/13），因此**现网无影响**，但
   新增这些类型渠道后会立即失效。探针实测：上述六类 `skipped=true`，type 1
   `skipped=false`。已通过扩展能力默认表修复，见 §2。
2. **F2 已修（转换驱动失败转移）**：type14 渠道的 embeddings/图像/音频/
   Gemini 原生端点在 claude adaptor 上仍无转换实现，但错误现在以协议哨兵
   形式返回，中继层把它当作“本渠道无法服务该端点”处理：不消耗重试预算地
   换到下一个渠道；全部候选用尽时向客户端返回 503 + 明确文案；固定渠道
   （`specific_channel_id`）时不换渠、显式失败；本地协议不匹配不计入渠道
   健康、不触发自动禁用。机制与验证见 §3。
3. **F3 同类残留（已修）**：另有 16 个 adaptor 的 `ConvertRerankRequest` 原返回
   `(nil, nil)`，`RerankHelper` 会向不支持的端点 POST `null` 请求体
   （与 F3 修复前 claude 的行为相同）。生产无这些类型渠道，属潜伏。
4. **F4 已修（未知类型 fail-closed）**：`ChannelType2APIType` 对未登记类型
   原先返回 `(APITypeOpenAI, false)`，唯一会忽略 bool 的中继路径
   （`relay/common/relay_info.go:461`）把它当作 OpenAI 协议使用。现在 11 个
   OpenAI 兼容类型被显式登记，未登记值返回 `-1`（不是任何合法 APIType），
   既有 handler 的 nil-adaptor 防护把请求钉死为 `invalid_api_type` 显式
   错误，不会再以 OpenAI 协议请求上游。任务/Midjourney 类型保持无中继
   协议。见 §5。
5. **F5 未变**：Vertex 渠道的模型映射仍可切换上游子协议；生产无 Vertex 渠道。

## 2. F1 闸门误伤：证据

闸门位置：`controller/relay.go:1470`，判定
`channelOtherSettings.ResolveResponsesChannelCapability(channel.Type).SupportsResponses`。
修复前的默认值：`dto/channel_settings.go:631` 仅
`ChannelTypeOpenAI/ChannelTypeAzure/ChannelTypeCodex` 为 true；registry 覆盖
只在渠道显式配置 `supports_responses` 时生效，代码中没有自动观察写入路径。

被误伤的渠道类型及原生 Responses 实现证据：

| 类型 | 编号 | 转换 | 上游 URL | 响应 |
| --- | --- | --- | --- | --- |
| ali | 17 | `ali/adaptor.go:236-238` 透传 | `:116` RelayModeResponses 分支 | `:244+` 非 Claude 走 openai adaptor |
| perplexity | 27 | `perplexity/adaptor.go:78-80` 透传 | `:47` | `:86-90` 委托 openai |
| cloudflare | 39 | `cloudflare/adaptor.go:67-69` 透传 | `:42` | `:131-136` OaiResponses(Stream)Handler |
| deepseek | 43 | `deepseek/adaptor.go:173+` 归一化 | `:68-70` `<base>/responses` | `:253-261` openai adaptor |
| volcengine | 45 | `volcengine/adaptor.go:328+` 透传 | `:281` `/api/v3/responses` | 默认分支 openai adaptor |
| xai | 48 | `xai/adaptor.go:103-107` 透传 | `:118` | `:118-123` OaiResponses(Stream)Handler |

临时探针（`controller/zz_probe_gate_types_test.go`，运行后已删除）在策略关闭
状态下直接调用 `shouldSkipChannelForResponsesToChatCompatibility`：

```text
channel_type=43 skipped=true
channel_type=48 skipped=true
channel_type=45 skipped=true
channel_type=17 skipped=true
channel_type=27 skipped=true
channel_type=1  skipped=false
```

生产渠道分布（只读）：

```sql
SELECT type, count(*) FROM channels GROUP BY type;
-- 1|55
-- 14|13
```

影响：当前生产无类型 17/27/39/43/45/48 渠道，无现网故障；但代码层回归成立，
未来添加任一上述类型的渠道，其 `/v1/responses` 会被闸门跳过并返回 503 哨兵
（此前可正常服务）。现有测试未覆盖「原生支持 Responses 的非 OpenAI 类型不被
跳过」，因此 controller 全量测试未能暴露该回归。

修复（已实施，与本文档同一提交）：

- `defaultSupportsResponsesCapability` 扩入上述六个类型
  （`dto/channel_settings.go:631`），注释写明依据是 adaptor 的转换/URL/响应
  三段实现；registry 覆盖语义不变（`supports_responses` 显式配置仍优先），
  未改 `defaultSupportsChatCapability` 与 `defaultSupportsResponsesCompactCapability`。
- compact 同构关系：扩表后这六类与 Azure 完全同构——都在 SupportsResponses
  默认表内、都不在 compact 默认表内（`defaultSupportsResponsesCompactCapability`
  只认 OpenAI），因此 `/v1/responses/compact` 上继承既有的合成/跳过逻辑，
  不是新行为。
- 回归用例（`controller/relay_protocol_capability_preflight_test.go`）：
  1. `TestResponsesPreflightKeepsNativeResponsesChannelTypesEligible`：六类
     能力快照 SupportsResponses 为 true，且 `/v1/responses` 预检不跳过。
  2. `TestGetChannelSelectsExtendedNativeResponsesChannelTypes`：ali 与 xai
     各一条 getChannel 级用例（type14 高优先级首跳被跳过，native 类型被选中）。
  3. `TestResponsesPreflightCompactTreatsExtendedResponsesTypesLikeAzure`：
     Azure 与 ali 的 SupportsResponses/compact 能力一致，compact 模式预检
     结果相同（都不被跳过）。
- 反向验证：临时回退扩表后上述三组用例全部变红（含 ali/xai 两个子用例），
  恢复后全绿，证明用例对改动敏感。
- 既有 type14 跳过用例、全量回归保持不变（见第 6 节验证命令）。
- 备选的结构性修复（adaptor 层暴露 `SupportsResponsesProtocol()`，由能力
  快照汇总）未实施，留待后续避免 dto 表与 adaptor 能力再次漂移。

## 3. F2 残留：type14 的其它原生端点（已修）

问题形态（修复前）：claude adaptor 的 `ConvertEmbeddingRequest`、
`ConvertImageRequest`、`ConvertAudioRequest`、`ConvertGeminiRequest` 返回
`not implemented`（`claude/adaptor.go:22,31,36,109`），rerank 已由 F3 改为
显式哨兵；链路以 `convert_request_failed` + SkipRetry 失败，不换渠。生产
13 个 type14 渠道中至少 3 个承载了 embedding/rerank/TTS/图像/ASR 模型名
（渠道 215/226/227），端点结构性不可用；P3-10 的 7 天窗口内这些端点无流量，
属未观测缺口。

选型：不建第二张静态能力表（F1 的能力表已发生过漂移；`Convert*` 返回成功
也不等于端点可服务；pass-through 路径绕过转换）。改为由转换错误本身驱动
失败转移：

- 新哨兵 `relay/channel.ErrEndpointProtocolUnsupported` 与构造函数
  `EndpointUnsupportedError(protocol, endpoint)`（`relay/channel/endpoint_unsupported.go`）。
  claude adaptor 四个端点转换改为返回该哨兵错误（Gemini native、`/v1/audio`、
  `/v1/images`、`/v1/embeddings`）。
- `relay/endpoint_protocol_errors.go`：`IsEndpointProtocolUnsupported` 同时
  识别新哨兵与 `service.ErrProtocolConversionUnsupported`（后者覆盖 rerank
  转换及既有的 Responses 转换错误）。双哨兵共存是因为包依赖环：
  `relay/channel` 不能 import `service`，`service` 不能 import
  `relay/channel`。后续合并应把两个哨兵下移到一个两者都可 import 的包。
- `EndpointProtocolUnsupportedAPIError` 把该错误映射为
  `ChannelModelMappedError` + 503（**不**带 SkipRetry）。映射错误码与 F1
  预检跳过共用，使健康分类器把它识别为协议不匹配而非上游故障。
- 五个 handler（embedding/image/audio/gemini/rerank）在转换错误处插入分类
  短路：命中哨兵时以 503 映射错误返回，其余转换错误保持原有失败路径。
- `controller/relay.go` 主循环：`isProtocolIncompatibleSkip` 登记新判据
  （processChannelError 据此置 `AutoBan=false`）；细分支在
  `processChannelError` 之后运行——若错误为协议哨兵：
  `specific_channel_id` 固定时不转移（`break`，保持显式失败）；请求
  context 已取消时 `break`；否则 context 跳过计数 +1，并把
  `retryParam.SetRetry(retry+1)` 补偿后 `continue`。补偿使协议不匹配的
  优先级层**不消耗重试预算**：4 个不兼容层 + RetryTimes=3 仍能推进到兼容层。
- getChannel 入口把 context 中的协议跳过计数 seed 为
  `skippedProtocolIncompatibleChannels`，并把该计数计入终态分支条件：全部
  候选都因协议被跳过时，客户端收到协议错误而不是“无可用渠道”之类的泛化
  文案。

健康影响（实测，非推断）：`ChannelModelMappedError` 的错误码字符串为
`channel:model_mapped_error`，`ClassifyChannelHealthFailure` 返回
Class=ignore、RequestRetry=retry、AutoBanAction=allow、
`ShouldExcludeChannelForRetry=false`。即本地协议不匹配不冷却、不禁用渠道，
也不把渠道从后续健康选渠中排除。

测试矩阵（`controller/relay_endpoint_protocol_preflight_test.go`，7 用例）：

1. `TestEmbeddingFailoverSkipsProtocolIncompatibleChannel`：不兼容上游零
   调用，兼容渠道 1 次，`use_channel` 为 `[6101,6102]`。
2. `TestEmbeddingFailoverAdvancesPastIncompatiblePriorityLayers`：4 层
   type14（优先级 40/30/20/10）+ type1（优先级 0），RetryTimes 保持默认 3，
   结果 200，`use_channel` 长度 5。
3. `TestEmbeddingAllIncompatibleChannelsTerminateWithProtocolError`：全部
   候选不兼容时 503 + `does not support the /v1/embeddings endpoint`，
   `use_channel` 长度 2，上游零调用。
4. `TestRerankFailoverSkipsProtocolIncompatibleChannel`：走第二个哨兵
   （`service.ErrProtocolConversionUnsupported`）的同一路径。
5. `TestRerankPassThroughBypassesProtocolGate`：渠道级
   `PassThroughBodyEnabled` 时请求照常发往所选渠道，不触发哨兵。
6. `TestEmbeddingSpecificChannelFailsExplicitly`：固定渠道 6701 时不换到
   6702，返回 503 与明确文案。
7. `TestEndpointProtocolUnsupportedClassification`：双哨兵判定、503 +
   `ChannelModelMappedError`、无 SkipRetry、健康分类各字段断言。

反向验证（两组，均恢复后全绿）：

- 组 1：临时删除 `controller/relay.go` 主循环的协议分支后，
  `TestEmbeddingFailoverAdvancesPastIncompatiblePriorityLayers` 与
  `TestEmbeddingAllIncompatibleChannelsTerminateWithProtocolError` 变红；
  基础 failover 用例仍绿——因为 503 在默认可重试状态码范围内，既有
  `shouldRetry` 能兜底换渠一次，不消耗预算的推进与终态文案靠新分支。
- 组 2：临时删除 embedding handler 的分类短路后，
  `TestEmbeddingAllIncompatibleChannelsTerminateWithProtocolError` 变红
  （终态不再是 503 + 映射错误码）；两个 failover 用例仍绿——错误链仍被
  主循环分支的 `IsEndpointProtocolUnsupported(newAPIError)` 捕获。两层
  各管一件事：handler 分类决定客户端可见状态码/错误码，循环分支决定预算
  外推进。

已知边界：

- claude（type14）之外的其它约 28 个 adaptor 仍有未包裹哨兵的
  `not implemented` 端点转换（embeddings/audio/images/gemini 等）；选中后
  仍以转换错误 + SkipRetry 失败、不换渠。生产只有 type1/type14 渠道（type1
  走 openai adaptor 完整实现），这些类型不可达，属可机械补齐的 Phase 2。
- embeddings/audio 端点没有 pass-through 分支（仅 image/gemini/rerank 有），
  embedding 请求总会经过转换；pass-through 绕过仅对后三者成立。
- 固定渠道（`specific_channel_id`）语义与 F1 一致：不静默换渠，显式失败。
- 未在真实环境验证：生产仍无 type14 的 embeddings/rerank 流量，且本轮改动
  未部署。

## 4. F3 同类残留：rerank 转换（已修）

以下 16 个 adaptor 的 `ConvertRerankRequest` 原返回 `(nil, nil)`，
`RerankHelper` 会把 `common.Marshal(nil)` 的 `"null"` 作为请求体发往其上游端点：
aws、ollama、baidu、dify、zhipu_4v、deepseek、xunfei、gemini、mokaai、
vertex、volcengine、minimax、tencent、zhipu、palm、perplexity。生产无这些类型
渠道（仅 1/14），属潜伏；type 1 走 openai 透传，type14 已由 F3 修复。

已修（同一提交）：16 处改为返回包裹 `service.ErrProtocolConversionUnsupported`
的明确错误，pass-through（全局或渠道级）路径不经转换，行为不变。该契约随后
被 §3 的 F2 变更取代：rerank 转换错误同样命中协议哨兵，映射为
`ChannelModelMappedError` + 503（不带 SkipRetry），由 controller 主循环做
不消耗重试预算的优先级推进（`relay/rerank_protocol_conversion_test.go`
断言已同步更新）。表驱动测试由 3 个渠道扩展到 19 个；反向验证把 volcengine
整文件回退到旧实现后仅其子用例变红（断言失败而非编译错误），恢复后全绿。
全量验证见 §6。

## 5. F4 现状（已修）/ F5 现状

F4 修复前：`common/api_type.go` 对未登记类型返回 `(APITypeOpenAI,false)`；
`relay/common/relay_info.go:461` 忽略 bool，未知类型渠道会以 OpenAI 协议
请求上游。`controller/channel.go:720` 在创建/编辑时校验
`constant.IsValidChannelType`，所以未知类型只能来自直写数据库或历史脏行，
属潜伏缺陷。

修复方式（显式登记 + 只对真正未知值 fail-closed）：

- `common/api_type.go` 显式登记 11 个此前依赖静默兜底的 OpenAI 兼容类型：
  Azure(3)、OpenAIMax(6)、OhMyGPT(7)、Custom(8)、AILS(9)、AIProxy(10)、
  API2GPT(12)、AIGC2D(13)、360(19)、FastGPT(22)、LingYiWanWu(31)。
  登记总数 47（36 个既有映射 + 11 个兼容类型）。
- 未登记值的返回值从 `APITypeOpenAI` 改为 `-1`。`-1` 不是任何合法
  APIType，`relay.GetAdaptor(-1)` 返回 nil，所以每个 handler 既有的
  nil-adaptor 防护（compatible/claude/gemini/embedding/rerank/audio/
  image/responses/websocket）都会以 `invalid_api_type` + SkipRetry 显式
  失败。不改 handler 签名、不改 `InitChannelMeta` 签名（其无错误返回值，
  12 处调用方）。
- 7 个任务/Midjourney 平台类型（Midjourney 2、MidjourneyPlus 5、
  SunoAPI 36、Kling 50、Vidu 52、DoubaoVideo 54、Sora 55）保持无中继
  协议：它们经 `GetTaskAdaptor` 或 Midjourney 代理分发，不应被当作
  OpenAI 聊天渠道。Unknown(0) 同样不登记。二者在测试表中列为「显式不
  登记」，任何人新增渠道常量而漏配时全量表断言会失败。
- 附带影响：`controller/model.go` 的按类型模型清单与 `channelOwnerName`
  依赖 bool，登记后这 11 个类型会走到 OpenAI adaptor（与它们的实际中继
  协议一致）；任务类型因仍返回 false 不受影响。`service/channel_health.go`
  的路由标签对未知类型落 default（openai 标签），仅用于健康分桶，不参与
  协议选择。

测试（`common/api_type_test.go`、`relay/relay_adaptor_test.go`、
`relay/common/relay_info_test.go`、`controller/relay_unknown_channel_type_test.go`）：

1. `TestChannelType2APITypeCoversEveryRegisteredChannelType`：以
   `constant.ChannelTypeNames`（断言 55 项）为全量清单，逐一要求进入
   47 项映射表或 8 项显式不登记表；新增常量漏配即红。
2. `TestChannelType2APITypeUnknownValuesNeverFallBackToOpenAI`：-1、28-30、
   32、Dummy、99、1000 全部返回 `(-1,false)`。
3. `TestGetAdaptorRejectsChannelTypesWithoutRelayProtocol`：
   `GetAdaptor(-1) == nil`，并覆盖 Unknown/Sora/Midjourney。
4. `TestInitChannelMetaLeavesNoAPITypeForUnknownChannelType`：类型 99 的
   RelayInfo `ApiType == -1`。
5. `TestRelayUnknownChannelTypeFailsClosed`：类型 999 的渠道走完整
   embeddings 中继，返回 500 + `invalid api type` +
   `invalid_api_type`，`use_channel` 仅 `[6801]`，无上游可达。

反向验证：临时把兜底恢复为 `APITypeOpenAI` 后，上述 5 个用例（分布在
4 个包）全部变红；恢复后全绿。

未覆盖边界：控制器级用例没有真实上游（歧义值是类型 999，本来就没有
端点），「未触达上游」由 `invalid api_type` 先于任何 HTTP 调用返回证明；
未在 MySQL/PG 上单独复跑（本任务不涉及数据库方言）。

F5 未变：Vertex 渠道按上游模型名前缀选择子协议（`ModelMapping` 映射成
`claude*` 即切换协议）；生产无 Vertex 渠道，本轮未处理。

## 6. 验证（修复提交）

能力表扩表（§2）：

```bash
go build ./...                                   # exit 0
go test ./controller ./relay ./relay/common ./model ./service ./dto \
  ./relay/channel/claude ./relay/channel/xai ./relay/channel/mistral -count=1
# ok controller 50.9s / relay 29.6s / relay/common 0.3s / model 35.1s /
# service 57.7s / dto 0.2s / claude 0.2s / xai 0.2s / mistral 0.2s，退出码 0
```

新增用例单独运行全绿；反向验证（临时回退扩表）三组用例全红，恢复后全绿。

rerank 转换（§4）：

```bash
go build ./...                                   # exit 0
go test ./relay/... ./controller ./model ./service ./dto ./relay/common -count=1
# exit 0；relay 25.0s（单独复跑）/ controller 30.7s / model 26.5s /
# service 35.6s / dto 0.2s；19 个 rerank 表驱动子用例全绿
```

反向验证：把 volcengine 整文件回退到旧实现后，仅其子用例以断言失败变红
（不是编译错误），其余 18 个子用例保持绿；恢复后全绿。
既有 type14 跳过、grok/glm 形态、handler 全链路与 compact 用例均保持通过。

F2 转换驱动失败转移（§3）：

```bash
go build ./...                                   # exit 0
go test ./controller ./relay ./relay/common ./model ./service ./dto \
  ./relay/channel/claude ./relay/channel/xai ./relay/channel/mistral -count=1
# controller ok（18.2s 单独复跑）/ relay 首次复跑有 3 个失败子用例，更新
# rerank 旧契约断言后 ok（3.5s）；relay/common、model、service、dto、
# claude、xai、mistral 均 ok，退出码 0
```

说明：`relay/rerank_protocol_conversion_test.go` 在 F3 时期断言 rerank
转换错误为 `convert_request_failed` + SkipRetry；F2 有意改变该契约
（协议哨兵 → 503 + `channel:model_mapped_error`、无 SkipRetry，换渠交给
主循环分支），因此同步更新该用例的三行断言（新增 503 与
`IsSkipRetryError=false` 断言）。这不是为了让测试变绿而放宽断言：旧断言
描述的“SkipRetry 失败且不换渠”正是不再成立的行为。

新增 7 个用例单独运行全绿；两组反向验证见 §3。

F4 未知类型 fail-closed（§5）：

```bash
go build ./...                                   # exit 0
go test ./controller ./relay ./relay/common ./model ./service ./dto ./common \
  ./relay/channel/claude ./relay/channel/xai ./relay/channel/mistral -count=1
# exit 0；controller 18.8s / relay 4.3s / relay/common 0.1s / model 16.1s /
# service 20.2s / dto 0.1s / common 0.5s / claude 0.1s / xai 0.1s / mistral 0.1s
```

反向验证：临时把兜底恢复为 `APITypeOpenAI` 后，上述 5 个用例（分布在
4 个包）全部以断言失败变红；恢复后全绿。

## 7. 未覆盖边界

- 未对类型 17/27/39/43/45/48 的 Responses 链路做端到端 httptest 验证；
  「原生支持」结论来自 adaptor 的转换/URL/响应三段静态证据。
- 未重查 P3-10 之后（11-27 至 11-28）的端点流量；F2 修复前的暴露面沿用
  P3-10 的 7 天窗口（该窗口内无流量）。修复后即使有流量也会换渠或显式
  503，但真实上游的兼容行为未实测。
- 探针仅覆盖闸门判定，未验证生产部署后的行为（生产二进制 `4527d7666`
  不含 F1/F2/F3/F4 任何一项）。
- 未评估 `supports_responses` registry 的运维配置现状之外的影响；
  该字段目前无自动观察写入。
