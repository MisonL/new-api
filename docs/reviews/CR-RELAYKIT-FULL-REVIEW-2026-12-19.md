# CR：relaykit 迁移全维度全场景循环评审（第 1 轮处置 + 第 2 轮复评）

- 日期：2026-12-19
- 评审对象：worktree `/Volumes/GLOWAY/code/new-api/relaykit-migration`，分支 `feat/relaykit-migration`
- 评审起点：`6b83380d4`（相对 `origin/dev` 净改动 790 文件）
- 对照基线：`7f5a49e17`（dev 旧 HEAD，本地语义来源）；上游对照 `upstream/main`，relaykit 钉点 `789c97019`
- 处置提交：`3ade99c19`、`d3078b5d1`、`fd9007f14`、`4c8c34a3e`、`662004f81`、`3f62439f2`

## 1. 范围与环境

评审覆盖三层：

1. 本地开发状态：`feat/relaykit-migration` 相对 dev 的全部改动（宿主 790 文件 + `relaykit/` 独立 module）。
2. 测试环境：compose project `relaykit-review`（`127.0.0.1:3003` / PG `5435` / Redis `6382`，数据目录 `.dev-docker/runtime/relaykit-review`），镜像 `new-api-local:relaykit-review` 构建自本分支 HEAD。**未触碰 3001 的 `new-api-dev-isolated` 栈**。
3. 门禁：`scripts/relaykit-citation-check.py`、`relaykit-gate-selfcheck.py`、`relaykit-doc-structure-check.py`、`relaykit-c-symbols-check.py`、`relaykit-dto-compat.sh`。

本轮只做评审与修复，**不 push、不合并、不改生产**。

## 2. 编排与中断处理

6 路独立只读评审并行：A 转换正确性、B 思考与协议后缀、C 渠道设置与配置、D 测试有效性、E 兼容性与回归、F 文档与补丁台账；另有 2 条转换器深度通道（Responses/Claude Messages、Chat/toolconv）。

中断按「读断点、续跑、最多两次」处理：A、F 两路在 429 额度耗尽时被中断，已用 SendMessage 要求从断点续跑并给出「已完成/剩余/最终计数」的收束结论；两个更早的重复通道（同范围）不再续跑，避免重复消耗。

**评审者结论不直接采信**：每条进入处置的结论都由本会话独立复核（代码证据、探针或变异测试）；未复核的写在「未核实」里，不计入计数。

## 3. 计数

| 级别 | 第 1 轮发现 | 已修 | 裁定保留 | 遗留/阻塞 |
| --- | --- | --- | --- | --- |
| P0 | 0 | 0 | 0 | 0 |
| P1 | 4 | 4 | 0 | 0 |
| P2 | 16 | 11 | 4 | 1 |
| P3 | 14 | 7 | 1 | 6 |

来源分布：P2 = A 路 8 + B 路 4 + E 路 3 + D 路 1；P3 = A 路 1 + B 路 3 + C 路 3 + D 路 5 + E 路 2。

## 4. P1 明细（全部已修）

| 编号 | 来源 | 问题 | 复核方式 | 处置 |
| --- | --- | --- | --- | --- |
| P1-1 | B、E 两路独立撞上 | Gemini 原生通道的思考后缀全量丢失：`ApplyReasoningModelSuffix` 先剥后缀写 `info.ReasoningConversion`，而 `gemini.ThinkingAdaptor` 只按 `info.UpstreamModelName` 的后缀匹配（此时已被剥掉），`generationConfig.thinkingConfig` 恒不生成；宿主零调用 `ApplyGeminiThinkingConfigChecked` | 读码确认调用链断点；5 条新测试先红（thinkingConfig 为 nil） | `3ade99c19`：按 upstream main 在 `ConvertGeminiRequest` 首行接入 `relayconvert.ApplyGeminiThinkingConfigChecked`，并把转换失败映射改为 `newConvertRequestFailedError`（客户端错误 400） |
| P1-2 | E | Claude 原生通道（aws/vertex/zhipu_4v/ali）丢失默认 `max_tokens` 与思考渲染：迁移把这两件事从 `claude_handler` 下沉到 `relay/channel/claude` 适配器，而这四个通道不经过该适配器。Anthropic schema 必填 `max_tokens`，Vertex/Ali 预期上游 400 | 读 upstream main 对照（其 aws/vertex/zhipu_4v 本就委托 claude 适配器）；8 条新测试先红 | `d3078b5d1`：aws/vertex/zhipu_4v 委托 `claude.Adaptor`（与 upstream 同形）；ali 的 Anthropic 兼容端点只补 schema 必填的 `max_tokens`（该端点服务 qwen/kimi/glm 等非 Claude 模型，不套 Claude 思考规则）；claude 适配器改用 `ClaudeSettingsSnapshot()` 取默认值，消除热更新数据竞争 |
| P1-3 | D | Claude→OpenAI 流式严格校验接线无 handler 级测试：删掉 `validateClaudeStreamEventForOpenAI` 与 `withNormalizedClaudeStreamStopReason` 两个调用，全仓测试仍全绿 | 变异测试（删调用后跑测试） | `4c8c34a3e`：新增 `relay/channel/claude/claude_stream_strict_wiring_test.go`（4 条），反变异验证 3 条变红 |
| P1-4 | D | OpenAI→Gemini 流式校验接线无测试：删掉 `NormalizeOpenAIFinishReasonsForGeminiStream` 与 `ValidateOpenAIStreamToolCallsForGemini` 两个调用仍全绿 | 同上 | `4c8c34a3e`：新增 `relay/channel/openai/gemini_stream_strict_wiring_test.go`（4 条），反变异验证 3 条变红 |

## 5. P2 明细

已修（11 条）：

| 编号 | 来源 | 问题 | 处置 |
| --- | --- | --- | --- |
| P2-1 | A | Claude→Chat 响应的 `tool_use.input` 缺失时产出 `"arguments": "null"`，且 Marshal 错误被吞；基线是 nil→`"{}"`、非对象报错 | kit 归一 `"{}"`（`fd9007f14`）；宿主 `ValidateClaudeResponseForOpenAI` 拒绝非对象 input（`4c8c34a3e`） |
| P2-2 | A | Gemini→Chat 响应的 `isToolCall` 声明在 candidates 循环外，一个候选的工具调用会把后续纯文本候选的 `finish_reason` 标成 `tool_calls` | 移入循环内（`fd9007f14`） |
| P2-3 | A | Gemini 无参数 `functionCall` 产出 `"null"`；Marshal 失败时静默丢掉整个工具调用 | 产出 `"{}"`；编码失败不再丢调用（`fd9007f14`） |
| P2-4 | A | `UsageFromGeminiMetadata` 缺 VIDEO 模态，且纯图片 prompt 会把总量回填成 TEXT（明细翻倍），与宿主 `buildUsageFromGeminiMetadata` 不一致 | 补 VIDEO、补 `ImageTokens == 0` 守卫（`fd9007f14`） |
| P2-5 | A | registry 的 Gemini→Chat 流式路径把本地 prompt 估计当实测 usage 挂到每个 chunk（与状态机无状态分支自相矛盾） | 只在 `HasGeminiUsageMetadataTokens` 为真时构造 usage（`fd9007f14`，反向验证：去掉门控后测试报 `PromptTokens:42`） |
| P2-6 | A | toolconv 解码对畸形 `functionDeclarations`（非数组、非对象条目）静默丢弃，工具声明无声消失 | 显式报错（`fd9007f14`） |
| P2-7 | A | toolconv 编码对无 schema 的函数工具输出 `"parameters": null` | 省略该键（`fd9007f14`） |
| P2-8 | B | 非流式 oai→gemini 的 tool call 校验用宽松 `ParseToolCalls()`，畸形 `tool_calls` 被当成空列表 | 改 `ParseToolCallsStrict`（`4c8c34a3e`） |
| P2-9 | B | 流式 oai→gemini 缺基线的 `tool_call.type` 校验 | 宿主前置校验补齐（`4c8c34a3e`） |
| P2-10 | B | 流式 oai→gemini 缺「并行调用必须带 index」与负 index 报错，kit 改成按 position 补 index | 宿主前置校验补齐（`4c8c34a3e`） |
| P2-11 | D | `dto/openai_request_zero_value_test.go` 随 dto 迁入 relaykit 时整文件删除，13 个用例全仓无承接 | 迁回 `relaykit/dto/openai_request_zero_value_test.go`（`662004f81`） |

裁定保留（4 条）：见 §7。

阻塞（1 条）：见 §8。

## 6. P3 明细

已修（6 条）：

| 编号 | 来源 | 问题 | 处置 |
| --- | --- | --- | --- |
| P3-1 | A | Claude→Chat 响应里 `choice.ReasoningContent` 的死赋值（随后被 `choice.Message.ReasoningContent` 覆盖） | 合并为一个写入点（`fd9007f14`） |
| P3-2 | B | `relay/convert_request_error.go` 注释写「其余按默认重试策略返回」，实现是 500 + SkipRetry | 按实现改正注释（`3f62439f2`） |
| P3-3 | B | `global.effort_tail_model_ids` 逃生舱只在旧后缀解析器生效，Responses 方向（`responses_handler`、`responses_reasoning_context`、openai 适配器）仍裁真实模型 ID 的等级尾 | 宿主 helper 补逃生舱判定（`3f62439f2`） |
| P3-4 | C | 渠道保存路径未调用已存在的 `ChannelOtherSettings.ValidateToolLossPolicy`，非法 `tool_loss_policy` 静默入库、运行时按默认 allow 降级 | 接入校验（`662004f81`） |
| P3-5 | C | `Channel.ValidateSettings` 未调用 `ChannelSettings.ValidateHTTPTransport`，非法 `http_protocol` / `http2_connection_shards` 组合静默入库 | 接入校验（`662004f81`） |
| P3-6 | D | CI 的 `-race` 作业不含 relaykit module（独立 module，宿主 `./...` 覆盖不到），转换层流式状态机与诊断收集器无竞态覆盖 | `repo-gates.yml` 增补 relaykit 竞态步骤（`3f62439f2`）；本机 `go test -race -C relaykit ./...` 全绿 |

第七条 P3 来自 E 路（relaykit 独立测试跑标准库 codec、生产跑宿主 jsonv2 codec），以宿主侧补测收口：`relay/dto_host_codec_test.go` 用宿主 `common.Marshal/Unmarshal` 复跑零值契约（`662004f81`）。

裁定保留（1 条）：`service/response_converter.go` 的响应方向不经 `withGinContext` 包装，媒体解析钩子在响应方向拿不到 gin 上下文——当前响应方向不做媒体解析，属潜伏项，记账不改。

遗留（6 条，均为测试基建/可维护性，无生产行为影响）：`skip` 计数器不计裸 `t.Skip`；codex folded SSE 用例 70ms/100ms 时序余量仅 30ms；golden 的 `-update` 可静默重写快照；渠道类型 parity 用例只硬编码 22 对；`scripts/relaykit-dto-compat.sh` 的 `LOCAL_REF` 钉在仅功能分支存在的提交、`KIT_REF` 默认随 upstream 漂移且未进 CI；`service/response_converter.go` 每个 chunk 全量复制诊断（O(chunks×diagnostics)）。

## 7. 裁定（不修，含理由）

1. **Gemini 流式 `finish_reason: ""` 的终止语义**：基线把「非 nil 即终止」，迁移后的 relaykit 要求「TrimSpace 后非空」才算终止（B 路 P2）。保持上游形态：基线语义会在上游中途发空 `finish_reason` 时把流截断，而 relaykit 的 `Finalize` 在流结束时为未结束 choice 补 STOP 终止帧，客户端仍能拿到终止块。基线的提前截断是缺陷而非保护。
2. **relaykit 内 Gemini 未知 `finishReason` → `content_filter`**（A 路 P2）：宿主已有前置严格层 `validateGeminiChatResponseForOpenAI`（`relay/channel/gemini/response_strict.go`）对未知值 fail-closed，kit 保持上游宽松映射，与本仓「宿主严格层 + kit 转换」的既定分工一致。
3. **`usage.billing_usage` 新增可见字段**（E 路 P2）：批 2 CR 已裁定采用上游终态并重录 golden，不重复评审。
4. **请求转换失败的状态码 400→500**（E 路 P2）：`relay/convert_request_error.go` 与 upstream main 同形（上游同样对非客户端错误返回 500 + SkipRetry），且本轮已把 Gemini 转换失败的调用点对齐 upstream 的 `newConvertRequestFailedError`。

## 8. 遗留与阻塞项

| 编号 | 问题 | 影响 | 状态 |
| --- | --- | --- | --- |
| BLK-1 | `global.effort_tail_model_ids` 与 `ThinkingModelBlacklist` 的 `re:` 正则语法未接入 `web/default`、`web/classic` 的设置页（本分支 `b1c28f24c` 新增该设置） | 逃生舱只能经 `/api/option` 接口写入；默认 5 项对 OpenAI 模式仅 `gpt-5.1-codex-max` 生效，运营侧无法自助调整 | **已解决**（第 2 轮复核时补记）：提交 `af4bccd5a` 已在两个前端补上该 JSON 数组字段入口、黑名单 `re:` 正则说明与 i18n |
| BLK-2 | `relaykit/dto/channel_settings.go` 的 `AdvancedCustom`（任意 `upstream_path`）等新字段并入宿主 DTO 后未接线 | 当前无生产读取点，不产生行为差异；将来接线时必须补 allowlist 校验 | 记账，后续接线时随接线一并补校验 |
| TODO-1..6 | §6 列出的 6 条 P3（测试基建与可维护性） | 无生产行为影响 | 后续批次 |

## 9. 验证记录

本轮实际执行（退出码均为 0）：

```
GOWORK=off go build ./...                                  # 宿主
GOWORK=off go test ./relay/... ./service/... ./common/... -count=1
GOWORK=off go test ./controller/ ./model/ -count=1
GOWORK=off go test -C relaykit ./... -count=1
GOWORK=off go test -race -count=1 -timeout 20m -C relaykit ./...
python3 scripts/relaykit-citation-check.py --ref 789c97019  # 87/87、宿主 152/152、upstream-full 47/47、sha 47/47、裸引用 67/67（未解析 3）
python3 scripts/relaykit-gate-selfcheck.py
python3 scripts/relaykit-doc-structure-check.py
python3 scripts/relaykit-c-symbols-check.py
```

新增用例 33 条（全部先红后绿），另从基线迁回 13 条 dto 用例（承接补齐，迁移后直接通过）；其中 8 条做反变异验证（删掉生产调用点后必须变红）。golden 快照重录 10 个 stream 快照（本轮提交 `fd9007f14` 的 P-4.41；**这 10 个是 relaykit 侧快照**）。2026-12-20 复评逐份 diff 钉点后订正本句原措辞：10 份**都删掉了顶层 `usage` 键**（比较器 `golden_test.go` 的 `checkStreamEventsGolden` 只读 `events`，该键从不参与比较），`events` 内容里**只有 `gemini_to_openai` 一份变了**（首帧 `usage` 由全 0 对象变 `null`），其余 9 份逐字节相同——原写「差异只有 usage 由估计值变 null」不准确。宿主侧 `service/testdata/golden/stream/openai_to_gemini` 的「事件框 6→5」与 `usage.billing_usage` 新增字段属于阶段 4 批 2（`b1c28f24c`）的重录，不在本轮这 10 个快照之内（见阶段 4 批 2 CR 的 golden 重录段与本文件 §11.4 的 G2-1）。

citation 门禁必须带 `--ref 789c97019`：脚本默认 ref 是会漂移的 `upstream/main`，
不带参数运行当前退出码为 1（relaykit 组 78/87，9 处「引用行为空白」）。这是设计稿
§7「版本锚定 / 行号引用的机械核对」段已记录的既有状态（第 40 轮实测），不是本轮
回归；`scripts/relaykit-gate-selfcheck.py` 内部本来就按设计稿声明的锚点跑
（`UPSTREAM_PIN`），故自述计数比对仍然全绿。

## 10. 第 1 轮经验

1. **迁到独立 module 的 DTO 测试会整体消失**：dto 迁 relaykit 时，测试文件随目录一起搬走，但「搬走」不等于「承接」——原仓库的 `dto/` 目录消失后，全仓检索找不到等价断言。迁移验收要把「原测试文件 → 新位置」的映射逐个核对。
2. **「宿主严格层 + kit 转换」的双层架构里，kit 的宽松语义不是缺陷**：评审者把 kit 的宽松 default 报成 P2 的比例很高；正确判据是宿主是否在调用前 fail-closed。已 fail-closed 的记为裁定，不重复加厚 kit。
3. **接线缺失要用变异测试判定**：本轮两条 P1（严格校验接线无测试）的共同特征是「删掉调用，全仓仍绿」。这类缺陷只能靠「删调用后测试必须变红」发现，读代码看不出来。
4. **填充器与渲染器必须成对**：后缀填充器（剥后缀、挂意图）与协议渲染器（把意图渲染成 provider 字段）分离后，只接渲染器或只留填充器都会让后缀静默失效；评审时按「意图 → 字段」的链路逐跳查。

## 11. 第 2 轮：P0/P1 定向猎取与可达性收敛

第 1 轮把「6 路 + 2 深度通道」的全量面巡查收口后，第 2 轮只问一个问题：还有没有
会出事的 P0/P1。方法是 3 路独立只读评审 + 主代理逐条独立复核 + **先证明可达性、
再定严重度**。

### 11.1 评审面与评审者

- 对象：同一 worktree 与分支，评审时 HEAD `b57926319`（第 1 轮处置 + 台账刷新提交
  之后）；语义基线 `7f5a49e17`，上游钉点 `789c97019`（`relaykit/VERSION`）。
- 评审对象仍是「本分支相对 dev 的净改动」。第 2 轮不复查第 1 轮已裁定的项，改用
  3 路「只找 P0/P1」的定向猎取：
  - **G1** `relaykit/relayconvert/internal/oai_responses/`（并 `claude_messages` 的
    宿主流桥、`to_oai_responses_req.go`、`think_tags.go`、`citations.go`）：输入条目
    类型覆盖、`function_call` 配对、`reasoning` 签名保留、`sequence_number` 单调性、
    hosted bridge 终态。
  - **G2** `service/` 响应方向与结算层：usage 来源、转换分派、错误路径、
    `openaicompat` 双桥、compact/recovery。
  - **G3** `middleware/`、`controller/`、`router/` 的净改动面：请求体再编码丢字段、
    鉴权、限流与并发、上下文传递。
- 3 路评审者全程只读，未改任何文件；每条进入处置的结论都由主代理独立复核（读码
  定位到行、用探针复现、或用反变异验证）。复核不到的写进「未核实」，不计入计数。

### 11.2 可达性前提（决定严重度，先说清）

G1 的全部发现落在**本分支不接线的 relaykit Responses 转换面**，三条独立证据：

1. **请求方向仍走宿主实现**。设计稿 12.15 裁定 `service/openaicompat/` 整体保留
   （按能力切分在函数粒度不成立），故 `/v1/responses` 的双向桥调的是
   `service.ResponsesRequestToChatCompletionsRequestWithState`
   （`relay/responses_via_chat.go:104`）与
   `service.ChatCompletionsRequestToResponsesRequestWithOptions`
   （`relay/chat_completions_via_responses.go:111`），不是
   `relaykit/relayconvert/internal/oai_responses/`；宿主侧 `service.ConvertRequest`
   的 5 个调用点（claude / gemini / aws / vertex 适配器）传的都是
   `*dto.GeneralOpenAIRequest`。
2. **`responses → claude/gemini` 按设计稿 D2 不接线**（不新增
   `relay/channel/{claude,gemini}/relay_responses.go`，两个
   `ConvertOpenAIResponsesRequest` 继续返回 `ErrProtocolConversionUnsupported`）。
3. **Claude 托管工具流桥在上游只被 `relay/channel/claude/relay_responses.go` 使用**，
   而该文件本分支不引入。

全仓检索复核：`PrepareOpenAIResponsesRequest`、`OpenAIResponsesRequestToClaudeMessages`、
`OpenAIResponsesRequestToGeminiChat` 在宿主侧零引用；`service.ConvertRequestByID` /
`service.ConvertRequestVia` 两个宿主 shim 也无调用点。

因此这些缺陷**在今天的生产链路上不可达**，严重度按「潜伏」记，不按「线上缺陷」
记；实际生效的宿主 `service/openaicompat` 路径对同样的输入是 fail-closed 的
（见 §11.6 第 6 条）。

### 11.3 G1 结论（6 条潜伏缺陷 + 1 条观察，全部裁定保留）

| 编号 | 级别 | 问题 | 复核方式 | 处置 |
| --- | --- | --- | --- | --- |
| L1 | P2（潜伏） | `custom_tool_call_output` 输入项被丢弃：`to_oai_chat_req.go` 的 switch 只认 `function_call_output`，该类型落到默认分支，被改写成一条空 `user` 消息，工具结果整段消失 | 读码定位 `responsesInputItemToChatMessages` 的 switch 与 `:178` 的 pendingMedia 冲刷条件（两处都漏该类型） | 裁定保留：上游 `335ebcff7` 已把 `responsesInputTypeCustomToolOutput` 与 `function_call_output` 并列处理，该提交在钉点之后，随阶段 7 重钉带入 |
| L2 | P2（潜伏） | Responses 自定义工具对 Chat 目标不可表达：定义经 toolconv 只记一条 `semantic_loss` 诊断即丢弃（默认策略 `Allow`，请求照样成功）；`custom_tool_call` 编码成 `{"type":"custom",…}`（Chat 的 `tool_calls[].type` 只接受 `function`）；`tool_choice` 原样透传 `{"type":"custom"}` | 读码定位 toolconv 的 default 分支与 `responsesCustomToolCallItemToChatToolCall`；`convmeta.Options.EffectiveToolLossPolicy` 默认 `Allow` | 裁定保留：上游 `335ebcff7`（Chat）与 `1a4166d8e`（Claude/Gemini）已修，均在钉点之后 |
| L3 | P2（潜伏） | `reasoning` / `item_reference` 输入项在三条 Responses→* 链上被静默改写或丢弃：无 role 的 `reasoning` 变成空 `user` 轮、`reasoning_text` part 原样进 Chat content、Claude/Gemini 转换器因 parts 为空整项丢弃 | 读码定位三条链的 item 分派与媒体分派函数 | 裁定保留：上游已把该路径重写为 `reasoning.FromOpenAIResponses` + `ApplyToOpenAIChat`，重钉时复核 |
| L4 | P2（潜伏） | Claude hosted 流桥只有 `Convert` 没有 `Finalize`：流在 `content_block_stop` 前结束时，挂起的 `server_tool_use` / `mcp_tool_use` 被静默吞掉，终态仍是 `response.completed` | 读码定位 `claude_messages/to_oai_responses_hosted_stream.go`（对比 `gemini_chat` 同名桥有 `Finalize`） | 裁定保留：上游 main 同一缺口仍在（继承缺陷），且该桥在本分支不可达（§11.2 第 3 条） |
| L5 | P2（潜伏） | Responses→Claude 的 `tool_result.content` 保持 Responses 部件形状（`{"type":"input_text"}`），Claude 只认 `{"type":"text"}` | 读码定位 `responsesToolOutputValue` 与 Claude `tool_result` 构造 | 裁定保留：上游已改为 `responsesToolOutputToClaude`（映射 text/image/document 块），重钉带入 |
| L6 | P2（潜伏） | `function_call_output` 缺 `call_id` 时产出空 `tool_call_id`（同文件 `responsesCallID` 会回退 `id`，两处口径不一致），Chat 上游 400 | 读码对比 `responsesInputItemToChatMessages` 的 `item["call_id"]` 与 `responsesCallID` | 裁定保留：上游 main 同一形态仍在（两侧一致）；宿主基线是提前报错，若日后接线 Responses→Chat 需先修 |
| L7 | 观察（非缺陷） | `sequence_number` 分配器本身正确（基数 0、每事件 +1、被丢弃的事件不占号、无重复无回退）；但宿主没有任何地方启用 `EmitSequenceNumber`，在跑的 Responses SSE 不带 `sequence_number` | 读码定位唯一分配器 `oai_chat/to_oai_responses_stream_resp.go` 与宿主唯一的状态构造点 | 非回退：基线同样不发（`constant.ContextKeyResponsesStreamSequenceNumber` 在基线与当前都只写不读）；上游在 3 处启用了该开关（含本分支未引入的两个 `relay_responses.go`） |

G1 的计数：P0 0、P1 0、P2 6（全部裁定保留、全部潜伏）、P3 0。

### 11.4 G2 结论（service 响应方向与结算层）

G2 报 P0 0、P1 1、P2 3、P3 2，另附 1 条流程问题（报告里的「已核实 / 未核实」
分栏不完整，主代理把 6 条发现逐条重做了一遍）。复核结果：**原判的 1 条 P1 不成立**
（降为 P2 行为变更，且该差异早已被阶段 4 批 2 CR 记录并采用上游终态）；其余
5 条分别是潜伏项、死接口与记录订正。本轮据此落地 2 处改动（严格层 fail-closed、
帧位回归测试），其余裁定保留并登记。

| 编号 | 原判 | 问题 | 复核方式 | 处置 |
| --- | --- | --- | --- | --- |
| G2-1 | P1 | Gemini 流式工具调用的**帧位**变了：基线「参数聚合完整即单发 functionCall 帧」，relaykit 状态机把 functionCall 当原子 part，与 choice 的 `finishReason` 同帧下发 | 读码对比基线 `service.StreamResponseOpenAI2GeminiWithError` 与 kit `internal/oai_chat/to_gemini_chat_resp.go` 的 `finishChoice`；核快照事件数（基线 `service/testdata/golden/stream/openai_to_gemini.golden.json` 6 帧、当前 5 帧）；核 kit 快照 `relaykit/relayconvert/testdata/golden/stream/openai_to_gemini.golden.json` 无工具调用用例 | **降为 P2 行为变更**：工具调用、参数、id 都在终态帧里，无数据丢失；阶段 4 批 2 CR 已逐事件核对并裁定「采用上游终态」（参数不完整的 functionCall 不会离开服务端）。本轮补回归测试钉住帧位（`gemini_stream_strict_test.go` 的 `TestGeminiStreamStateEmitsToolCallOnlyInFinishFrame`，含反变异验证，见 §11.6 第 13 条） |
| G2-2 | P2 | Claude 流式 usage 合并语义可疑（`MergeClaudeUsageNonZero` 是逐字段「后到非零覆盖」） | 读 `relaykit/dto/usage_merge.go:149-180` 与 `internal/oai_chat/to_claude_messages_resp.go:92-104`、`:419-463` | **复核不成立**：合并逐字段覆盖而非累加，`message_delta` 仍是单个终态帧；kit 形态比基线快照更完整（补 `CacheCreationInputTokens` 等字段），不构成缺陷 |
| G2-3 | P2 | kit 的 Claude 侧 cache-write token 变体在结算链路被丢弃 | 读 `relay/channel/claude/relay-claude.go:692-694`（宿主用自己的 `buildOpenAIStyleUsageFromClaudeUsage` 覆盖转换结果）与结算读点 `service/text_quota.go:338`、`service/tiered_settle.go:25`（读 `PromptTokensDetails.CachedCreationTokens`） | **潜伏，非缺陷**：结算是宿主口径（OpenAI 形态的 `PromptTokensDetails`），kit 的 Claude 形态字段本就不进结算；两套口径各自闭环，强行打通反而会重复计费 |
| G2-4 | P2 | `service/response_converter.go` 的严格层用类型断言 `response.(*dto.OpenAITextResponse)`，**值形态**的响应会静默绕过校验 | 读码 + 全仓检索 3 个 Claude 目标调用点的实参类型：`relay/channel/openai/relay-openai.go:491`（`&simpleResponse`）、`relay/channel/openai/chat_via_responses.go:320`（`chatResp` 是 `*dto.OpenAITextResponse`）、`relay/channel/gemini/relay-gemini.go:1031`（`fullTextResponse` 是 `*dto.OpenAITextResponse`）——线上三处都是指针，不绕过 | **潜伏，本轮已修**：包装层改为指针与值形态都校验（`switch typed := response.(type)`），值形态不再绕过；新增 `service/openai_to_claude_strict_test.go` 的 `TestValidateOpenAITextResponseForClaudeRejectsMultipleChoicesInValueForm`（先红后绿：修前静默转换无报错，修后报 `multiple choices`） |
| G2-5 | P3 | `SendResponseCount` 在 Gemini 路径被记两次：宿主 `HandleStreamFormat` 顶部自增 1 次，kit 的 `prepareResponseStreamInfo` 对 OpenAI→Claude/Gemini 再自增 1 次 | 读码 + 全仓检索读取方：kit 侧只有 `internal/oai_chat/to_claude_messages_resp.go:185` 的 `GetSendResponseCount() == 1` 门控，宿主侧只有 `relay/channel/gemini/relay-gemini.go:901` 的 `== 0` 判断，两者都不在 OpenAI→Gemini 这条链上；Claude 目标走无状态 `service.ConvertStreamResponse`，不触发 kit 自增 | **潜伏，登记不改**：线上链路上无人读该计数，`message_start` 门控成立。登记的触发条件：日后把 Claude 路径改成状态机（`ConvertStreamResponseChunk`）时，`SRC==1` 门控会被打破 |
| G2-6 | P3 | `service/convert.go` 的 4 个响应 facade 只剩测试调用点，是死接口 | 全仓检索 `ResponseOpenAI2Claude` / `ResponseOpenAI2Gemini` / `StreamResponseOpenAI2Claude` / `StreamResponseOpenAI2Gemini` 的调用点：只有 `service/convert_test.go`、`service/think_tag_claude_test.go`、`service/convert_gemini_think_test.go` | **属实但不改**：facade 是设计稿 12.20 的迁移契约（照抄上游终态），删掉会与上游形态分叉；死接口成本为零，记入遗留 |
| G2-7 | 流程 | 第 1 轮 CR §9 的 golden 结论「差异只有 usage 由估计值变 null」口径过宽 | 核 `fd9007f14` 的 10 个快照 diff（只删末帧的估计 usage 块）与 `b1c28f24c` 的宿主侧重录（`billing_usage` 新增字段、事件框 6→5） | **已订正**：§9 补明这 10 个是 relaykit 侧快照，宿主侧两类差异属阶段 4 批 2 重录 |

G2 的复核后计数（按「逐条处置」口径，不按原判级别）：P0 0、P1 0（原判 1 条降为
P2）、P2 4（G2-1 降级、G2-2 复核不成立、G2-3 潜伏非缺陷、G2-4 潜伏已修）、
P3 2（G2-5 潜伏登记、G2-6 死接口不改），另 1 条记录订正（G2-7）。本轮落地 2 处
改动，其余 4 条裁定保留并登记备查。

### 11.5 G3 结论（middleware / controller 净改动面）

**可达 P0/P1：0。** G3 报告的 4 条 P2/P3 全部落在 `origin/dev` 已存在、本分支只改
import 的文件上（`relay/claude_search_sidecar.go`、`middleware/rate-limit.go`、
`router/search-router.go`、`controller/search_native.go`），即 dev 既有代码的既有问题，
**不是本分支引入**，本轮不修、不计入本轮计数，只登记备查：

1. Claude 搜索侧车的计价按客户端写的模型名取价（`NewSearchPriceSnapshot(settings.BillingToolName, info.OriginModelName, …)`），与通道 A/D 的固定 `search:*` 口径不一致；运营侧配置 `web_search:search*` 前缀时侧车搜索会落到默认价。
2. 新的 `SW` 限流只挂在通道 A/D 端点，侧车的本地搜索不计入该预算。
3. 通道 D 的 `/v1/search/fetch` 超时缺 `<= 0` 兜底（通道 A 有），配置 0 时该端点必 502。
4. 侧车的 `strip` 决策写在共享的 `info.Request` 上（换渠道重试时不可逆）。

G3 同时确认了本轮范围内的正面结论：请求体没有被「解码成 typed struct 再重编码」
（`common.UnmarshalBodyReusable` 解码后还原，`relaykit/dto.OpenAIResponsesRequest` 以
`Extra` + 自定义 `UnmarshalJSON` 保留未知字段）；鉴权无削弱；限流与并发无共享状态
回归；上下文无丢失；渠道设置的 `ValidateToolLossPolicy` 接线已闭合（对应第 1 轮 P3-4）。

### 11.6 主代理独立复核清单

1. **台账机械对比复现**：`diff -rq /tmp/relaykit_pin/relaykit relaykit` = 新增 56、
   改动 45、101 行；台账内嵌的 101 行与实测逐行相同（仅路径前缀写法不同）。
2. **阶段 1 的「259 纯迁出 / 10 拆双 import」复现**：在 `e33d1070f` 上统计，274 个
   改动文件里 259 个只引用迁出符号（`numstat` 全为 2 行，除 import 行外无改动行）、
   10 个拆双 import、3 个不引用（`common/json.go`、`common/str.go`、`main.go`），
   另有 `constant/` 两个别名转发文件单列——259 + 10 = 269 与文档口径一致。
3. **阶段 2 的计数复现**：在 `b604a9acd` 上，438 个文件在父提交 import 宿主 `dto`，
   其中 422 个改指 `relaykit/dto`（412 块式无别名 + 9 单行 `import "…"` + 1 带
   `relaykitdto` 别名即 `relay/mjproxy_handler.go`），16 个只用宿主保留符号，44 个带
   `hostdto` 别名 = 28 双 import + 16 只用；422 + 16 = 438 无遗漏。
4. **第 1 轮 P1-2 修复与上游同形**：钉点 `789c97019` 的 aws / vertex / zhipu_4v 适配器
   同样先委托 `claude.Adaptor`，ali 的 Anthropic 兼容端点同样直接返回请求；本分支的
   修法（三个委托、ali 只补 `max_tokens`）与上游形态一致。
5. **`client_metadata` 的类型化 vs `Extra` 双口径**：正常解码进类型字段
   （`relaykit/dto.OpenAIResponsesRequest.ClientMetadata` 是已声明字段，不再进
   `Extra`），Codex 413 恢复入口的字段分派没有 `client_metadata` case、落进 `Extra`，
   `codexLiteCodeModeToolIdentities` 的类型优先、`Extra` 兜底两条分支都能命中。
6. **宿主 Responses 桥的 fail-closed 复核**（G1 潜伏缺陷的对照）：`custom_tool_call_output`
   有专门 case（未开桥时报错）、缺 `call_id` 提前报错、`reasoning` 项并入 assistant 轮、
   未知 item 类型直接报错——与 relaykit 侧的 fail-open 形成对照，也说明本分支的线上
   路径没有 L1/L3/L5/L6 那几类丢数据。
7. **L7 的非回退判定**：`constant.ContextKeyResponsesStreamSequenceNumber` 在基线
   `7f5a49e17` 与当前都只有一处写、零处读；基线的 Responses SSE 同样不带
   `sequence_number`。
8. **G1 发现的代码位置逐条读码复核**：L1（`to_oai_chat_req.go` 的 item switch 与
   pendingMedia 条件）、L2（toolconv default 分支 + `EffectiveToolLossPolicy` 默认
   `Allow`）、L3（三条链的 item / 媒体分派）、L4（hosted 桥无 `Finalize`）、
   L5（`responsesToolOutputValue`）、L6（`responsesCallID` 与 `item["call_id"]` 口径不一致）。
9. **钉点落后量**：`git rev-list --count 789c97019..upstream/main -- relaykit/relayconvert/`
   = 43；`335ebcff7`、`1a4166d8e` 经 `git merge-base --is-ancestor` 判定**不在钉点内**、
   在 `upstream/main` 内。
10. **台账刷新提交 `b57926319` 所改 7 个文档的每处计数逐条复算**：LOCAL_PATCHES 的
    56/45/101（第 1 条）、阶段 1 的 259/10（第 2 条）、阶段 2 的常量名 79|185 与
    422/16/44（第 3 条）、阶段 4 批 2 的「钩子共 4 个」（`convmeta.Options` 的
    `RetainEmptyReasoning` / `RetainReasoningInClaudeResponse` / `IsDeepSeekModel` /
    `ExtractThinkTaggedHistory` 四项俱在）、阶段 6 的「`CovertOpenAI2Gemini` 只剩注释
    提及」（`relay/channel/gemini/stage6_parity_test.go:15` 与
    `relaykit/relayconvert/internal/oai_chat/to_gemini_chat_req_test.go:15` 各 1 处，
    定义与调用点 0）、设计稿的 `KIT_REF` 默认取 `relaykit/VERSION` 钉点
    （`scripts/relaykit-dto-compat.sh:30-31`）、`docs/reviews/README.md` 索引行 ——
    全部复算通过。
11. **反变异复验第 1 轮 P1-1 的接线测试**：把 `relay/channel/gemini/adaptor.go` 的
    `ApplyGeminiThinkingConfigChecked` 调用临时注掉，`native_thinking_suffix_test.go`
    的 5 条断言全部变红（`thinkingConfig` 为 nil），恢复后全绿、`git diff` 为空——
    与第 1 轮记录的「先红后绿」一致。
12. **G2 的 7 条逐条复核**：G2-1（基线 `service.StreamResponseOpenAI2GeminiWithError`
    与 kit `finishChoice` 的帧位差异 + 两份 golden 快照的事件数 6/5）、G2-2
    （`usage_merge.go:149-180` 的逐字段覆盖语义）、G2-3（`relay-claude.go:692-694`
    的宿主覆盖 + `text_quota.go:338` / `tiered_settle.go:25` 的结算读点）、G2-4
    （3 个 Claude 目标调用点的实参类型逐个核对，全是 `*dto.OpenAITextResponse`）、
    G2-5（`SendResponseCount` 的全部读取方全仓检索）、G2-6（4 个 facade 的调用点
    全仓检索）、G2-7（`fd9007f14` 与 `b1c28f24c` 的快照 diff）。
13. **帧位回归测试的反变异验证**：新增的
    `TestGeminiStreamStateEmitsToolCallOnlyInFinishFrame` 先绿；把 kit
    `to_gemini_chat_resp.go` 里的 `finishChoice` 临时移出 `if hasFinish` 分支
    （模拟基线「参数完整即单发」），该用例变红，报 `Should be empty, but was [...]`
    ——即测试确实能抓住帧位回退；恢复后该生产文件 `git diff` 为空、包内全绿。
14. **严格层值形态旁路的先红后绿**：`TestValidateOpenAITextResponseForClaudeRejectsMultipleChoicesInValueForm`
    在改 `service/response_converter.go` 之前运行失败，报
    `An error is expected but got nil`——证明值形态的响应确实被静默转换；
    改为指针与值形态都校验后转绿。
15. **BLK-1 与合并就绪计数复核**：`af4bccd5a` 的 diff 覆盖两个前端的全局模型设置
    页与 i18n，BLK-1 的阻塞理由已消失；合并就绪文档记的 `4 50` 在本轮提交前实测
    为 `4 53`（采样点 `af4bccd5a`），已在该文档补记并注明「分支每加一条提交该数字
    同步 +1」。

### 11.7 验证记录

本轮实际执行（退出码均为 0）：

```
GOWORK=off go build ./...                                   # 宿主
GOWORK=off go test ./... -count=1                           # 宿主全量：71 个包 ok，0 FAIL
GOWORK=off go test -race -count=1 -timeout 20m ./service ./model ./relay ./relay/common ./relay/helper  # 宿主竞态（与 CI 同一条命令）：5 个包 ok
GOWORK=off go test -race -count=1 -timeout 20m ./...        # relaykit module（在 relaykit/ 下）：12 个包 ok，0 FAIL
python3 scripts/relaykit-gate-selfcheck.py                   # ok
python3 scripts/relaykit-doc-structure-check.py              # ok（2 个文档、0 个结构问题）
python3 scripts/relaykit-c-symbols-check.py                  # ok（C 行 8、符号 10、带锚点文件 17）
python3 scripts/relaykit-citation-check.py --ref 789c97019   # ok：87/87、宿主 152/152、upstream-full 47/47、sha 47/47、裸引用 67/67（未解析 3）
```

`scripts/relaykit-citation-check.py` **不带 `--ref` 的默认运行退出码为 1**（默认 ref 是
会漂移的 `upstream/main`，relaykit 组 78/87），这是设计稿 §7 已记录的既有状态；第 1 轮
CR 曾把该命令记成「退出码 0」，本轮已订正为带 `--ref` 的写法。

本轮按 §11.4 落地的 2 处改动，其验证与全量回归如下（退出码均为 0）：

```
GOWORK=off go test ./service -run 'TestValidateOpenAITextResponseForClaude' -count=1  # 修前红（值形态无报错）、修后 ok
GOWORK=off go test -C relaykit ./relayconvert/internal/oai_chat -count=1               # ok（反变异时新用例红，见 §11.6 第 13 条）
GOWORK=off go build ./...                                   # 宿主
GOWORK=off go test ./... -count=1                           # 宿主全量
GOWORK=off go test -C relaykit ./... -count=1               # relaykit module 全量
python3 scripts/relaykit-citation-check.py --ref 789c97019   # ok
python3 scripts/relaykit-gate-selfcheck.py                   # ok
python3 scripts/relaykit-doc-structure-check.py              # ok
python3 scripts/relaykit-c-symbols-check.py                  # ok
```

宿主全量与 relaykit 全量的实测结果：宿主 `go build ./...` exit 0、`go test ./... -count=1`
71 个包 ok、0 FAIL；relaykit `go test -C relaykit ./... -count=1` 12 个包 ok、0 FAIL。
本轮新增用例 2 条（1 条宿主严格层、1 条 kit 帧位），均先红后绿。

### 11.8 第 2 轮经验

1. **先证明可达性，再定严重度**：G1 报的 6 条里有 6 条落在本分支不接线的路径上；把
   「上游遗留缺陷」当成「本地回退」会凭空造出 P0/P1。可达性的证据要落到具体调用点
   （本轮用的是「宿主 `ConvertRequest` 的 5 个调用点传的都是 Chat 请求」+「宿主
   `ConvertRequestByID` / `ConvertRequestVia` 零调用点」）。
2. **上游已修而钉点未含的缺陷，处置是「随重钉带入」而不是本地打补丁**：就地补丁会
   与上游重写（`reasoning.FromOpenAIResponses`）冲突，且本地补丁台账会多出一条与
   上游重复的分叉。
3. **潜伏缺陷要对照线上路径复核**：同一类输入，宿主 `service/openaicompat` 是
   fail-closed、relaykit 侧是 fail-open，说明线上没有风险——不复核这一层就写
   「数据丢失」，等于把未接线的代码当成在跑。
4. **门禁命令要连 ref 一起记**：默认 ref 会漂移，CR 里只写命令名会让下一轮复核
   按错误的退出码判断通过与否。
5. **严格层的类型断言要覆盖值形态**：relaykit 的 `inferResponseRelayFormat` 同时接受
   `*dto.OpenAITextResponse` 与 `dto.OpenAITextResponse`，宿主包装层只认指针就成了
   静默旁路。判「这条校验有没有生效」要同时看**调用点传的是什么形态**，不能只看
   校验函数本身。
6. **形态类差异要钉成回归测试**：帧位从「参数完整即单发」变成「与 finishReason 同帧」
   这类差异，即使已裁定采用上游终态，也只写在 CR 里是不够的——本轮补了断言后，
   反变异（把 `finishChoice` 移回 `hasFinish` 之外）能立刻报红，形态回退不会再
   只靠人读代码发现。
