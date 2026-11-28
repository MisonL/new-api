# CR-RESIDUAL-PROTOCOL-ISSUES-2026-11-28

采样时间：2026-11-28（+08），工作区 `dev`（HEAD `f2cefa60e`），生产容器
`new-api`（commit `4527d7666-litefix2`）。范围：F1/F3 交付后的残留协议问题
复查。性质：只读评估 + 一次临时探针（运行后已删除，工作区无残留）。未修改
任何代码、未提交功能改动、未重启任何容器。

## 1. 结论摘要

1. **F1 闸门误伤原生支持 Responses 的渠道类型（潜伏回归，本批引入，已修）**：
   `defaultSupportsResponsesCapability` 只认 OpenAI/Azure/Codex，但 ali(17)、
   perplexity(27)、cloudflare(39)、deepseek(43)、volcengine(45)、xai(48) 的
   adaptor 都实现了 Responses 链路（转换透传 + 专用 URL + 响应处理）。F1 闸门
   在无 `supports_responses` 覆盖时会把这六类渠道从 `/v1/responses` 候选中
   剔除。生产当前只有 type 1/14 渠道（实测 55/13），因此**现网无影响**，但
   新增这些类型渠道后会立即失效。探针实测：上述六类 `skipped=true`，type 1
   `skipped=false`。已通过扩展能力默认表修复，见 §2。
2. **F2 仍未修**：type14 渠道的 embeddings/rerank/图像/音频/Gemini 原生端点
   在 claude adaptor 上仍是 `not implemented` 或（rerank 已由 F3 改为显式
   错误）。生产 13 个 type14 渠道中至少 3 个承载了 embedding/rerank/TTS/
   图像/ASR 模型名（渠道 215/226/227），端点结构性不可用且 SkipRetry 不
   换渠；P3-10 采样窗口内这些端点无流量。
3. **F3 同类残留（已修）**：另有 16 个 adaptor 的 `ConvertRerankRequest` 原返回
   `(nil, nil)`，`RerankHelper` 会向不支持的端点 POST `null` 请求体
   （与 F3 修复前 claude 的行为相同）。生产无这些类型渠道，属潜伏。
4. **F4 未变**：未知渠道类型仍静默回退 OpenAI 协议
   （`common/api_type.go:82`，调用方忽略 bool：`relay/common/relay_info.go:461`）。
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

## 3. F2 残留：type14 的其它原生端点

- claude adaptor 现状：`ConvertEmbeddingRequest`、`ConvertImageRequest`、
  `ConvertAudioRequest`、`ConvertGeminiRequest` 均返回 `not implemented`
  （`claude/adaptor.go:22,31,36,109`）；rerank 已由 F3 改为显式哨兵错误。
- 生产 type14 渠道承载的模型名包含 embedding/rerank/TTS/图像/ASR 家族，
  例如渠道 215（`Qwen3-Embedding-8B`、`stepaudio-2.5-tts`）、渠道 226
  （`rerank-english-v3.0`、`embed-english-v3.0`、`cogtts-tts`、`gpt-image-2.6`）、
  渠道 227（`Qwen3-Embedding-8B`、`stepaudio-2.5-asr`）。这些模型若被客户端
  用对应原生端点调用且选中 type14 渠道，会以转换错误失败且 SkipRetry 不换渠。
- 流量：P3-10 的 7 天窗口内这些端点无流量（仅 `/v1beta` 1 条），属未观测缺口。
- F1 闸门只覆盖 Responses/Compact，不覆盖本节端点；同类根因仍在。

## 4. F3 同类残留：rerank 转换（已修）

以下 16 个 adaptor 的 `ConvertRerankRequest` 原返回 `(nil, nil)`，
`RerankHelper` 会把 `common.Marshal(nil)` 的 `"null"` 作为请求体发往其上游端点：
aws、ollama、baidu、dify、zhipu_4v、deepseek、xunfei、gemini、mokaai、
vertex、volcengine、minimax、tencent、zhipu、palm、perplexity。生产无这些类型
渠道（仅 1/14），属潜伏；type 1 走 openai 透传，type14 已由 F3 修复。

已修（同一提交）：16 处改为返回包裹 `service.ErrProtocolConversionUnsupported`
的明确错误，链路在本地以 `convert_request_failed` + SkipRetry 失败；pass-through
（全局或渠道级）路径不经转换，行为不变。表驱动测试由 3 个渠道扩展到 19 个
（`relay/rerank_protocol_conversion_test.go`）；反向验证把 volcengine 整文件
回退到旧实现后仅其子用例变红（断言失败而非编译错误），恢复后全绿。全量验证
见 §6。

## 5. F4 / F5 现状

- F4：`common/api_type.go:82` 对未登记类型返回 `APITypeOpenAI,false`；
  `relay/common/relay_info.go:461` 忽略 bool。新增渠道类型若漏配 adaptor，
  会以 OpenAI 协议请求上游。未修，生产未出现其他类型。
- F5：Vertex 按上游模型名前缀选择子协议，`ModelMapping` 映射成 `claude*`
  即切换协议。未修，生产无 Vertex 渠道。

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

## 7. 未覆盖边界

- 未对类型 17/27/39/43/45/48 的 Responses 链路做端到端 httptest 验证；
  「原生支持」结论来自 adaptor 的转换/URL/响应三段静态证据。
- 未重查 P3-10 之后（11-27 至 11-28）的端点流量，F2 的「无流量」沿用
  P3-10 的 7 天窗口。
- 探针仅覆盖闸门判定，未验证生产部署后的行为（生产二进制不含 F1/F3）。
- 未评估 `supports_responses` registry 的运维配置现状之外的影响；
  该字段目前无自动观察写入。
