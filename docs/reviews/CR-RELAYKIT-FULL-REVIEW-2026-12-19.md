# CR：relaykit 迁移全维度全场景循环评审（第 1 轮处置 + 第 2 轮复评 + 第 3 轮全维度复核）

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

第 3 轮的发现与处置见 §12.2（P2 5 条、R3-1~R3-4、R3-8；P3 3 条、R3-5~R3-7），全部已修，
不计入上表的上界统计。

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
| BLK-2 | 随 P-2.5 并入宿主的钉点独有字段中，有 **8 个在宿主没有任何生产读取点**（第 3 轮实测：全仓 grep 在 relaykit 与测试之外零命中）：`AdvancedCustom`（任意 `upstream_path`）、`HTTPProtocol`、`HTTP2ConnectionShards`、`TaskPluginKey`、`TaskExtendPluginKeys`、`ResponsesWebSocketEnabled`、`DisableTaskPollingSleep`、`OllamaOpenAIChat`（同批的 `ToolLossPolicy` 已被 P3-4 接线） | 当前不产生行为差异（`http_protocol`/`http2_connection_shards` 只在保存路径被 `ValidateHTTPTransport` 校验，运行期不生效）；将来接线时必须补 allowlist 校验 | 记账，后续接线时随接线一并补校验 |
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

新增用例 33 条（全部先红后绿），另从基线迁回 13 条 dto 用例（承接补齐，迁移后直接通过）；其中 8 条做反变异验证（删掉生产调用点后必须变红）。golden 快照重录 10 个 stream 快照（本轮提交 `fd9007f14` 的 P-4.41；**这 10 个是 relaykit 侧快照**）。2026-12-20 复评逐份 diff 钉点后订正本句原措辞：10 份**都删掉了顶层 `usage` 键**（比较器 `golden_test.go` 的 `checkStreamEventsGolden` 只读 `events`，该键从不参与比较），`events` 内容里**只有 `gemini_to_openai` 一份变了**（首帧 `usage` 由全 0 对象变 `null`），其余 9 份的 `events` 子树逐字节相同（**文件整体并不相同**——10 份都少了顶层 `usage` 键）——原写「差异只有 usage 由估计值变 null」不准确。宿主侧 `service/testdata/golden/stream/openai_to_gemini` 的「事件框 6→5」与 `usage.billing_usage` 新增字段属于阶段 4 批 2（`b1c28f24c`）的重录，不在本轮这 10 个快照之内（见阶段 4 批 2 CR 的 golden 重录段与本文件 §11.4 的 G2-1）。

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

## 12. 第 3 轮：全维度复核（补齐前端面、CI 面与测试环境证据）

### 12.1 本轮新增覆盖面

第 1、2 轮覆盖了宿主 Go 代码、relaykit module、门禁与真实渠道；第 3 轮补上三处
此前**完全没有记录**的面：

1. **两个前端**：本 CR 前两轮全文没有任何一次 bun 命令，但分支相对 dev 改了 20 个
   前端文件——`web/default` 与 `web/classic` 的全局模型设置页各增
   `global.effort_tail_model_ids` 字段（提交 `af4bccd5a`）与 7 份语言文件。
2. **CI 门禁里此前未在 CR 记录过的作业**：`go vet`、两个 `-race` 作业、
   `web/default` 的 `format:check`、`frontend-bundle-versions`、`version.mjs check`、
   `changelog.mjs check`。
3. **测试环境的可复现证据**：此前 §1 只写了环境地址与端口，本轮把「镜像构建自 HEAD
   」「容器内 `--build-info` 的 commit 与 `git rev-parse HEAD` 逐字相同」「真实请求
   200」落成可核对的记录。

### 12.2 本轮发现与处置

| 编号 | 级别 | 问题 | 复核方式 | 处置 |
| --- | --- | --- | --- | --- |
| R3-1 | P2 | 宿主的 `ParseOpenAIReasoningEffortFromModelSuffix` 用本地副本解析（词表缺 `-max`、无家族白名单），而同仓库填充器路径走 kit 白名单解析——`qwen3-32b-high` 在兼容渠道被裁成 `qwen3-32b` 并写 `reasoning_effort=high`，在填充器路径保持原样。设计稿 §12.19 判据 ③④ 明确要 `gpt-*-max` 被裁、非 gpt/o 家族不裁 | 读码对照 kit 解析器；新增断言先红（`gpt-5.1-max` 的 effort 为空） | `e7ab48466`：解析整体转出 kit（`kitreasoning` 解析器 + `ShouldPreserveEffortTail` 逃生舱），`OpenAIEffortSuffixes` 改与 kit 同源 |
| R3-2 | P2 | 思考等级黑名单（`global.thinking_model_blacklist`）只在填充器路径生效：`relay/helper.ApplyReasoningModelSuffix` 解析前先查黑名单、命中保留完整模型名；而 OpenAI 适配器 chat/responses 两个等级尾缀落点只查 `effort_tail_model_ids`。实测黑名单登记 `gpt-5.1-high` 后，填充器保留完整名、适配器裁成 `gpt-5.1` 并写 `reasoning_effort=high`——同一个模型名两套答案；上游在 `upstream/main:relay/channel/openai/adaptor.go:264`、`:682` 两处都按 `ShouldPreserveThinkingSuffix` 置空 effort | 探针实测两条路径（填充器保留，适配器裁掉）；3 条新用例先红（effort 实测 `"high"`、模型名实测 `gpt-5.1`）、修后全绿；反变异：把适配器两处调用改指 kit 解析器（绕过宿主入口）后适配器 2 条变红、解析器 1 条仍绿 | `13a20c3c7`：在宿主的等级尾缀解析入口补同一份黑名单判定，四个直调点（OpenAI 适配器 chat/responses、`responses_handler`、`responses_reasoning_context`）一次性同口径 |
| R3-3 | P2 | 同 R3-2 的缺陷类在另两条路径：DeepSeek 适配器三处（OpenAI/Claude/Responses 三协议）与 xAI 适配器 grok-3-mini 的 `-high`/`-low` 裁剪，都不查思考等级黑名单。上游两处都有：`upstream/main:relay/channel/deepseek/adaptor.go:249`、`upstream/main:relay/channel/xai/adaptor.go:85` | 4 条新用例先红（DeepSeek 三协议模型名被裁成 `deepseek-v4-flash`、xAI `grok-3-mini-high` 被裁成 `grok-3-mini`）、各带 1 条未登记对照用例 | `4afd2c08e`：DeepSeek 三处与 xAI 一处补 `ShouldPreserveThinkingSuffix` 判定，黑名单语义在全部等级尾缀路径一致（第 4 轮订正：当时漏了 gemini `ThinkingAdaptor`，见 §13.2 F-2） |
| R3-4 | P2 | 复制渠道只校验 channel setting：`f87ddc658` 让复制路径走 `clone.ValidateSettings()`（与上游 CopyChannel 同形），但上游的 `ValidateSettings` 还覆盖 `other_settings`（`tool_loss_policy` 等），宿主把 `other_settings` 校验拆在控制器层的 `validateChannelOtherSettings` / `validateChannelParamOverride` 里，复制路径漏了这两步——脏行仍会被复制一份出来 | 4 条新用例先红（非法 `tool_loss_policy`、无法解析的 `other_settings`、无法解析的 `param_override` 改前复制成功）、1 条合法对照 | `668605d65`：复制路径补上两处校验；把 `validateChannelOtherSettings` 拆成纯校验（`validateChannelOtherSettingsContent`，不归一化）与归一化两段，复制路径只借纯校验以保证复制结果与源渠道逐字段一致（第 4 轮订正：当时只拆了 3 个判定，`validateChannel` 其余检查仍被绕过，见 §13.2 F-1） |
| R3-5 | P3 | `TestCopyChannelPreservesRuntimeConfiguration` 的夹具选了 Codex Profile 却只在 `param_override` 透传 `User-Agent`/`Originator`——按 `validateHeaderProfilePassthrough` 的 Codex 门禁（origin/dev 即存在），这份配置在新建/更新路径上本就会被拒，只是复制路径此前不校验才一直绿 | 改 R3-4 的修复让复制路径校验 `other_settings` 后该用例变红；确认门禁在 origin/dev 已存在 | `668605d65` 内订正夹具：补 `x-codex-session-id`，测试意图（复制保留全部运行期配置）不变 |
| R3-6 | P3 | 迁移 import 改写留下的 28 处 gofmt 漂移 | `gofmt -l` | `abffea7a5` |
| R3-7 | P3 | 第 1 轮 CR 与 `relaykit/LOCAL_PATCHES.md` 对 10 个重录 golden 快照的差异描述不准确（「差异只有 usage 由估计值变 null」） | 逐份 diff 钉点：10 份都删掉顶层 `usage` 键（比较器只读 `events`），`events` 内容里只有 `gemini_to_openai` 一份变了（首帧 `usage` 由全 0 对象变 `null`） | `2f9a28e29` 订正两处表述 |
| R3-8 | P2 | `b1c28f24c` 给 `thinking_model_blacklist` 加了 `re:` 正则条目语法（两个前端的设置页也写明了该语法），但实现是逐次调用重新 `regexp.Compile`；`ShouldPreserveThinkingSuffix` 在多个每请求路径上被调用（`relay_info` 构造、各通道 adaptor、填充器、等级尾缀解析），正则编译成本因此落到每个请求一次。origin/dev 的同名函数只做精确匹配、没有正则——编译成本是本分支引入的 | 实测 200k 次：compile+match 5.742µs/次、命中已编译正则 0.863µs/次、`strings.Join`（缓存 key）0.172µs/次；按每请求约 5 次调用计，一个 `re:` 条目每请求多花约 28µs | `ef022945c`：按上游 `upstream/main:setting/model_setting/global.go:96` 的 `compiledThinkingBlacklist` 同形加缓存（source key + RWMutex）；条目本身在配置管理器读锁内取——上游那份直接读包级变量、与本仓写入方（`config.GlobalConfig.Update`）构成竞态，本仓不能照抄；反变异：短路两处缓存命中判定后「复用已编译正则」变红 |

### 12.3 测试环境升级与复验

- 镜像 `new-api-local:relaykit-review` 由 `scripts/build-docker-local.sh` 从分支 HEAD
  构建（`HTTPS_PROXY=http://host.docker.internal:7890`，exit 0）。本轮共重建三次：
  `2f9a28e29` → `668605d65` → **`7bc777335`**（最后一次，build exit 0），并用
  `docker compose ... up -d --no-deps --force-recreate new-api` 重建容器。
- `docker exec relaykit-review-new-api-1 /new-api --build-info` 的 commit 为
  `7bc777335a8fa970bcd199bdd3886b68860e3948`。**分支 HEAD 只比它多若干条纯文档提交**
  （都是本文件自身的后续修订，不含任何 Go 代码变化），二进制输入无变化——最后一次 Go
  代码变更是 `ef022945c`（黑名单正则缓存），已在该镜像内。
- `GET http://127.0.0.1:3003/api/status` 200、`success=true`、`version=v1.3.0`（容器重建后实测）。
- 真实请求：`POST /v1/chat/completions`，`model=deepseek-v4.1-flash`（渠道 `review-openai`
  映射到上游），HTTP 200，`choices[0].message.content="ok"`，`usage.total_tokens=112`
  （重建前同一请求 `total_tokens=111`，差额在 completion/reasoning tokens，属上游抖动）。
- 负向探针：`deepseek-v4.1-flash-high` 与 `gpt-5.1-high` 均 503「No available channel」
  ——等级后缀不参与选渠，渠道 `models` 必须显式声明带后缀的模型名（与上游一致）。
- **R3-2 的运行时 A/B 验证**（在真实网关上跑通，验证完已把评审环境的
  `thinking_model_blacklist` 与渠道 5 的 `models` 还原）：把 `gpt-5.1-high` 登记进黑名单
  并加进渠道 5 的 `models` 后请求该模型——上游 magpie 回
  `404, magpie knows no model "gpt-5.1-high"`，即**带后缀的完整名到了上游**；
  把黑名单条目撤掉后同一请求——上游回 `401, OpenCode Zen: Missing API key`，
  即 magpie 认得这个模型名并把它路由给了某个 provider，说明**去掉后缀的 `gpt-5.1`
  才是上游收到的名字**。两次请求的网关日志分别记录于 channel #5 的 404 与 401 行。
- 未触碰端口 3001 的 `new-api-dev-isolated` 栈。

### 12.4 前端面验证（本轮补齐）

`web/default`（Rsbuild + Tailwind/Radix）：

```
bun run lint                 exit 0
bun run typecheck            exit 0
bun run format:check         exit 0（Prettier）
bun run test                 352 pass / 0 fail（56 文件）
bun run build                exit 0
```

`web/classic`（Vite + Semi Design）：

```
bun run lint                 exit 0（prettier --check && eslint）
bun test                     260 pass / 0 fail（25 文件）
bun run test:node            192 pass / 0 fail
bun run build                exit 0
bun run i18n:coverage        exit 0（7 个语言文件覆盖代码全部键）
bun run i18n:complete        exit 0
```

仓库级：`bun scripts/frontend-bundle-versions.mjs` exit 0（classic 打包 katex 0.18.11、
default 未打包）、`node scripts/version.mjs check` exit 0、`node scripts/changelog.mjs check` exit 0。

**`bun run i18n:sync` 会把英文原值逐字复制进 fr/ja/ru/vi，从而打破 `i18n:complete`
门禁（实测 exit 1，56 条未翻译）。** 本轮为验证执行过一次 `i18n:sync`，它向 4 个语言
文件补进 60 个与分支无关的键（ai-tools-search 遗留漂移，origin/dev 同样缺这些键），
并使 `i18n:complete` 从 0 变 1；随即用 `git show HEAD:<path>` 还原这 4 个文件与
`_sync-report.json`、删掉 4 个未跟踪的 `*.untranslated.json`，复查 `i18n:complete`
回到 exit 0。分支自身的 3 个新键在 `af4bccd5a` 已由人工补齐译文并在全部语言文件里，
这才是门禁通过的原因。

### 12.5 与 CI 门禁逐条对照的执行记录

对照 `.github/workflows/repo-gates.yml`（本轮实际跑过、退出码均为 0）：

```
GOWORK=off go build ./...
GOWORK=off go vet ./...
GOWORK=off go test ./... -count=1                                    # 宿主全量：72 个包 ok，0 FAIL
GOWORK=off go test -C relaykit ./... -count=1                        # relaykit：12 个包 ok，0 FAIL
GOWORK=off go test -race -count=1 -timeout 20m ./service ./model ./relay ./relay/common ./relay/helper  # 5 个包 ok
GOWORK=off go test -race -count=1 -timeout 20m -C relaykit ./...     # 12 个包 ok
cd web/default && bun audit --production                              # exit 0（593 个包，无漏洞）
cd web/classic && bun audit --production                              # exit 0（661 个包，无漏洞）
python3 scripts/relaykit-citation-check.py --ref 789c97019           # sha 47/47、裸引用 67/67（未解析 3）
python3 scripts/relaykit-gate-selfcheck.py
python3 scripts/relaykit-doc-structure-check.py                      # 2 个文档、0 个结构问题
python3 scripts/relaykit-c-symbols-check.py                          # C 行 8、符号 10、带锚点文件 17
bash scripts/relaykit-dto-compat.sh --strict                         # 计数与声明一致
```

未在本机复跑的两步：`bun install --frozen-lockfile`（依赖树未改动——本分支相对
dev 没有 `bun.lock`/`package.json` 差异，本机依赖已是最新）、`govulncheck`（见第 2 轮
记录，需用与 Dockerfile 相同的工具链）。

### 12.6 本轮确认的既有状态与限制

- **`ShouldPreserveThinkingSuffix` 的黑名单判定覆盖面（第 3 轮收口时点的状态）**：填充器
  `relay/helper.ApplyReasoningModelSuffix`、等级尾缀解析入口
  `setting/reasoning.ParseOpenAIReasoningEffortFromModelSuffix`（经它解析的
  `ParseLegacyModelSuffix` 同口径）、DeepSeek 适配器三处与 xAI 适配器 grok-3-mini
  一处都查黑名单；`setting/reasoning.TrimEffortSuffix` 本身不查，但调用点
  （gemini `GetRequestURL`、vertex）在调用前已查。第 4 轮补齐了 gemini
  `ThinkingAdaptor` 的入口判定（见 §13.2）；OpenAI 适配器的
  `senseNovaDeepSeekV4VariantFor` 仍只做变体识别、不改模型名，登记为残留观察项。
- **`global.thinking_model_blacklist` 的默认值不含 gpt/o 家族尾缀**（只含
  `moonshotai/kimi-k2-thinking`、`kimi-k2-thinking`），R3-2/R3-3 只在运营显式登记
  `gpt-5.1-high` 一类名字时才触发；`effort_tail_model_ids` 才是设计上管「真实模型名以
  等级词结尾」的逃生舱。
- **`model.Channel.ValidateSettings` 的覆盖面比上游窄**：上游版本还做 `ParseProxyURLStrict`
  与 `other_settings` 校验；宿主没有 `ParseProxyURLStrict`（全仓无此函数），`other_settings`
  校验在控制器层（`validateChannelOtherSettings`）。本轮已让复制路径补上后者（R3-4），
  `ParseProxyURLStrict` 未引入（会改变保存路径的既有行为，超出迁移范围）。
- **合并就绪**：`git rev-list --left-right --count origin/dev...HEAD` 在本轮结束时为
  `4 67`（采样点 `c5f8604f1`）；`git merge-tree --write-tree origin/dev HEAD` exit 0（见合并就绪 CR 的采样记录）。
- **`scripts/relaykit-dto-compat.sh` 的 `LOCAL_REF`** 钉在 `c375b094b`（阶段 1 验收记录，
  仅本分支历史），合并进 dev 后该提交即成为 dev 历史的一部分，pin 解析不再依赖分支。
- **第 1 轮遗留的 TODO-1..6 在第 3 轮复核后仍然成立**（按「无生产行为影响、属测试基建与
  可维护性」维持遗留判定，不在本轮扩大改动面）：TODO-1 的 `skip` 计数器、TODO-2 的
  codex folded SSE 用例 70ms/100ms 时序余量 30ms（`relay/channel/codex/folded_sse_test.go`
  实测仍是 `codexFoldedReadTimeout = 100ms` 配 `time.Sleep(70ms)`）、TODO-3 的 golden
  `-update` 可静默重写快照、TODO-4 的渠道类型 parity 用例仍硬编码 22 对
  （`dto/relaykit_channel_type_parity_test.go:49-50` 实测）、TODO-6 的
  `service/response_converter.go` 每 chunk 复制诊断。TODO-5（dto-compat 未进 CI）已
  失效：`relaykit-gate-selfcheck.py` 内部按 `UPSTREAM_PIN` 跑 `dto-compat.sh --strict`
  与 `doc-structure-check.py`，而 selfcheck 本身在 CI 的 `relaykit-gates` 作业里。
  这 5 条作为明确的遗留项记账，各自有可判定的关闭条件（补门禁/补用例/改时序余量），
  责任在本分支后续批次。

### 12.7 第 3 轮经验

1. **同一机制的多条路径必须一起核**：R3-2 修了 OpenAI 路径，R3-3 才发现 DeepSeek 与
   xAI 路径同一缺陷；把「查黑名单」散落在各适配器里必然漏。评审这类「逃生舱 / 黑名单」
   机制时，先 grep 出全部后缀解析调用点再逐条对照上游。
2. **消费者与生产者要一起看**：R3-2 的填充器（生产者）保留了后缀，适配器（消费者）
   又把它裁掉——只看单侧代码各自都「对」。判「这个机制有没有生效」要沿「写入意图 →
   渲染字段」整条链路走一遍。
3. **夹具本身可能已经违反新规则**：R3-5 的旧测试一直绿，是因为复制路径不校验；修复
   让复制路径与新规则对齐后，夹具立即暴露。订正夹具时先确认「这份配置在新建路径上
   是否真的会被拒」，再改夹具，别改断言。
4. **归因要说清是「迁移引入」还是「既有分叉」**：R3-2/R3-3 的代码在 origin/dev 上
   就缺黑名单判定，属既有分叉；修它是因为上游有且本轮正在收口同一缺陷类，不是为了
   把既有代码全量对齐上游——CR 里写明这件事，下一轮不会再被当成「新回归」。

### 12.8 独立复评结果与处置

第 3 轮另起一路独立复评（独立会话，不带本会话的推理过程），范围
`3dde68756..2f9a28e29`（`git log` 区间语义 4 个提交：`e7ab48466`、`abffea7a5`、
`f87ddc658`、`2f9a28e29`；含边界 `3dde68756` 时按 5 个算），方法是逐提交读码到行 + 反向变异（改生产代码 →
确认测试变红 → 逐字节恢复）+ 上游 `upstream/main` 对照 + kit 探针实测。结论：
**无 P0、无 P1**；2 条 P2、3 条 P3、2 条观察项。评审者共做 5 处反向变异，全部先红
后绿并逐字节恢复（md5 与 HEAD 一致，工作区无残留）。

**评审者结论不直接采信**：下表每条都经本会话独立复核（代码证据、探针实测或
`git show` 对照），复核结论与评审者一致或给出不同理由。

| 编号 | 级别 | 评审者结论 | 本会话独立复核 | 处置 |
| --- | --- | --- | --- | --- |
| F-1 | P2 | 等级尾缀解析只查 `effort_tail_model_ids`、不查思考等级黑名单；上游两个 OpenAI 落点都查，宿主没有 | 一致——本会话在评审者报告到达**之前**已独立实测到同一现象（探针：黑名单登记 `gpt-5.1-high` 后填充器路径保留完整名、适配器却裁成 `gpt-5.1` 并写 `reasoning_effort=high`） | 已在基线后由 `13a20c3c7` + `4afd2c08e` 修掉（§12.2 R3-2/R3-3）。台账口径补记：`e7ab48466` 当时只消掉「家族白名单」这一维，「黑名单」这一维是后补的 |
| F-2 | P2 | 复制路径只校验 `setting` 一列，`other_settings`/`param_override` 漏；评审者另指出既有夹具「Codex Profile 无 `x-codex-*` 透传」在新建路径本就会被拒 | 一致——该 Codex 门禁在 `origin/dev` 即存在，夹具确实陈旧（复制路径此前不校验才一直绿） | 已在基线后由 `668605d65` 修掉（§12.2 R3-4/R3-5） |
| F-3 | P3 | 「其余 9 份逐字节相同」作用域有歧义（9 个**文件**并不逐字节相同，逐字节相同的只是 `events` 子树） | 一致——复核方式是逐份做「文件级」与「`events` 子树级」原始字节比对：文件级 10 份全不相同，`events` 级 9 份相同 | 已改：本文件 §9 与 `relaykit/LOCAL_PATCHES.md` 均改为「其余 9 份的 `events` 子树逐字节相同（文件整体并不相同——10 份都少了顶层 `usage` 键）」 |
| F-4 | P3 | `relaykit/LOCAL_PATCHES.md` 的 10 个快照文件名清单里 `openai_responses_to_openai_responses` 在磁盘上不存在 | 一致——`ls` 无此文件；`git show fd9007f14 --stat` 确认实际重录的是 `openai_responses_to_openai.golden.json`（该笔误沿袭自上一版，非本轮引入） | 已改：清单改为 `openai_responses_to_openai` |
| F-5 | P3 | `service/response_converter.go` 的值形态分支当前不可达（宿主 5 个 `ConvertResponse` 调用点实测全传指针） | 一致——保留该分支是正确的防御口径：kit 的 `inferResponseRelayFormat` 同时接受指针与值形态，宿主严格层若只认指针，将来任何一个值传参调用点都会静默绕过校验 | 保留，不处置（登记为观察项） |
| F-6 | P3 | §8 的 `BLK-2` 台账覆盖面窄于实际 | 一致并已扩到准确清单——全仓逐字段 grep（relaykit 与测试之外）：`AdvancedCustom`、`HTTPProtocol`、`HTTP2ConnectionShards`、`TaskPluginKey`、`TaskExtendPluginKeys`、`ResponsesWebSocketEnabled`、`DisableTaskPollingSleep`、`OllamaOpenAIChat` 共 **8 个**字段零生产读取点；同批的 `ToolLossPolicy` 已被 P3-4 接线 | 已改：§8 的 `BLK-2` 行改为 8 个字段的准确清单 |

**两条 P2 的独立性说明**：F-1 与 F-2 的现象在本会话收到评审者报告之前就已被独立
实测到并修掉，评审者的结论与本会话的独立结论一致——两条是独立同现，不是采纳
评审者报告的结果。评审者另建议把「与新建/更新对齐」收窄为「与新建/更新的 `setting`
列校验对齐」；该措辞已在 §12.2 R3-4 里按实际覆盖面写明（复制路径现已补上
`other_settings` 与 `param_override` 两列；第 4 轮复评发现保存路径还有 5 类
`other_settings` 判定与 `validateChannel` 的其余检查未进复制路径，已改为整条复用
`validateChannelContent`，见 §13.2 F-1）。

## 13. 第 4 轮：第 3 轮修复的独立复评

### 13.1 本轮动机与编排

第 3 轮独立复评的范围是 `3dde68756..2f9a28e29`，不含其后为处置 F-1/F-2 提交的 4 个
代码修复（`13a20c3c7`、`4afd2c08e`、`668605d65`、`ef022945c`）。按「修完要找原来的
评审者，或者另一名独立评审者复评，不复评不算清零」，本轮另起一路独立复评（新上下文
评审者，brief 只给当前状态与判据、不带本会话结论），范围 `2f9a28e29..HEAD`（写作时
HEAD=`12cda51e1`，共 18 个提交：8 个代码修复 + 10 个文档/记录提交；**订正**：原文写
「14 个提交」，14 实为 HEAD=`0c1271685` 时的计数，与 F-5 同一错误类），方法同样是
逐提交读码到行 + 反向变异（改
生产代码 → 确认变红 → 逐字节恢复，md5 与 HEAD 一致）+ `upstream/main` 对照 + 定点
包测试。评审者两次因 API 渠道中断（ECONNREFUSED、http2 GOAWAY），每次续跑前先确认
工作区干净（`git status --porcelain` 为空、无残留变异编辑），从断点续跑后完成。
评审者共做 7 处反向变异，全部先红后绿并逐字节恢复；另用 `-overlay` 探针文件（放在
`/tmp`，不改工作区）实测复现 F-1 的 5+2 类场景。

### 13.2 评审者结论与本会话独立复核

结论：**无 P0、无 P1**；2 条 P2、3 条 P3、3 条观察项。评审者对 4 个代码修复本身
（黑名单接入、正则缓存、复制路径补校验）判定方向正确，无回归、无并发/锁序问题、
`nil` 边界无误；默认配置下无可观察行为变化（默认黑名单两条都不命中这些路径；唯一
可观察差异是 `ShouldPreserveThinkingSuffix` 每次调用多一次 `strings.Join` 分配与一次
`RLock`，量级 < 1µs）。

**评审者结论不直接采信**：下表每条都经本会话独立复核（读码到行、探针实测或
`git`/`md5` 对照）。

| 编号 | 级别 | 评审者结论 | 本会话独立复核 | 处置 |
| --- | --- | --- | --- | --- |
| F-1 | P2 | 复制路径 `other_settings` 校验只补了 3 条：保存路径其余 5 条判定（`header_policy_mode`、`ua_strategy`、`request_body_limit`、OpenAI 专有的 responses compact 两条）与 `validateChannel` 的其余检查（`max_concurrency`、`model_mapping`、VertexAI 部署地区、Codex key）仍被复制路径绕过，与 `668605d65` 注释及 §12.8「同一套校验」断言不符 | 一致：9 条新用例（对应上述 9 类脏行）先红——9/9 改前复制成功、改后全部被拒；每条子用例先对同形状渠道调用 `validateChannel` 证明保存路径确实拒绝该输入（对照），再走 `CopyChannel` | 已修：抽出 `validateChannelContent(channel, isAdd)`（`validateChannel` 的全部无副作用判定，不写回任何字段），`validateChannel` 改为先过 content 再写回校验期归一化；复制路径整条复用 `validateChannelContent(&clone, false)`。`validateChannelOtherSettingsContent` 改签名为带 `channelType` 并补 5 条判定（OpenAI 两条按渠道类型生效，与 `validateChannelOtherSettings` 的归一化分支同口径）；拆出 `validateRequestBodyLimitForChannelSettings`；订正「不做任何归一化改写」注释（`validateHeaderProfileStrategy` 会就地规整入参 `settings` 的内存副本，复制路径不写回 channel、被复制行逐字段一致） |
| F-2 | P2 | Gemini `ThinkingAdaptor`（`relay/channel/gemini/relay-gemini.go:112`，仅在 `gemini.thinking_adapter_enabled=true` 且请求无 `ThinkingConfig` 时进入）仍按黑名单外的后缀改写请求：命中黑名单的模型名会被当作等级/思考后缀注入 `thinkingConfig` 并设置 `info.ReasoningEffort`——与 R3-2/R3-3「黑名单语义在全部等级尾缀路径一致」不符 | 一致：读码到行；新用例先红（黑名单 `gemini-2.5-flash-high` 实测被注入 `ThinkingLevel:"high"`、`info.ReasoningEffort` 被设置）；该函数在 origin/dev 已存在（既有分叉，非本轮引入），上游无对应物 | 已修：入口按 `ShouldPreserveThinkingSuffix(info.OriginModelName) || ShouldPreserveThinkingSuffix(info.UpstreamModelName)` 短路返回 + 2 条用例（黑名单跳过 + 未登记对照仍注入）。评审者观察到的同族 4 处只查 `OriginModelName` 的判定一并收口（§13.3） |
| F-3 | P3 | `setting/reasoning/suffix.go` 注释称 `ParseOpenAIReasoningEffortFromModelSuffix` 是「等级尾缀的唯一解析入口」，但 `ParseLegacyModelSuffix` 的默认分支直连 `kitreasoning.ParseOpenAIReasoningEffortFromModelSuffix(bare, ShouldPreserveEffortTail)`，绕开本函数的黑名单判定（当前唯一调用方在调用前已查黑名单，无行为缺陷，属结构风险）；上游同形实现调的是宿主包装函数 `ParseOpenAIReasoningEffortFromModelSuffix(bare)` | 一致：`upstream/main:setting/reasoning/suffix.go` 的 `ParseLegacyModelSuffix` 调宿主包装函数；改前新用例红（`ParseLegacyModelSuffix("gpt-5.1-high")` 返回 found=true、base=`gpt-5.1`） | 已修：`ParseLegacyModelSuffix` 改调本文件的 `ParseOpenAIReasoningEffortFromModelSuffix(bare)`（与上游同形），注释改为准确表述；加用例 `TestParseLegacyModelSuffixHonorsThinkingBlacklist`（黑名单命中不解析 + 未登记对照仍解析） |
| F-4 | P3 | 合并就绪 CR 第 23 行采样点 `4afd2c08e` 的 merge-tree 哈希写成 `146d93db9…`，实测 `146d93db9…` 是上一采样点 `2f9a28e29` 的合并树；`4afd2c08e` 的合并树是 `8e91aceaf1ab2259cd837c61de49522234717b54` | 一致：`git merge-tree --write-tree origin/dev 2f9a28e29` = `146d93db9…`，`… 4afd2c08e` = `8e91aceaf…`，`… HEAD`（**订正：当时 HEAD=`12cda51e1`，未钉采样点**）= `6dfb2828…` | 已改：该行哈希改为 `8e91aceaf…` |
| F-5 | P3 | CR 两处断言与事实不符：§12.6「黑名单判定只在填充器与两处适配器生效」在 `13a20c3c7`/`4afd2c08e` 后已过时；§12.8「范围 `3dde68756..2f9a28e29`（5 个提交）」按 git 区间语义为 4 个提交（含边界 `3dde68756` 才是 5 个） | 一致：`git log --oneline 3dde68756..2f9a28e29` 为 4 条；提交时间序对照确认覆盖清单过时 | 已改：§12.6 该条重写为当前覆盖面与残留观察项；§12.8 写明「区间语义 4 个、含边界 5 个」；§12.2 R3-3/R3-4 两行与 §12.8 收尾句加第 4 轮订正指引 |

### 13.3 同族残留的收口（评审者观察项）

评审者另列 3 条「其他观察（未计 finding）」。其中第一条与本轮 F-2 属同一缺陷类、
且上游有两个名字判定的对照，本轮一并收口：

- **4 处后缀裁剪只查 `info.OriginModelName`、不查 `info.UpstreamModelName`**：
  `relay/channel/openai/adaptor.go` 的 OpenRouter `-thinking` 裁剪（上游
  `upstream/main:relay/channel/openai/adaptor.go:264` 用 `OriginModelName ||
  UpstreamModelName`）、`relay/channel/gemini/adaptor.go` 的 `GetRequestURL`、
  `relay/channel/vertex/adaptor.go` 的 `GetRequestURL`、`relay/channel/volcengine/adaptor.go`
  的 `ConvertOpenAIRequest`（上游 `upstream/main:relay/channel/volcengine/adaptor.go:310-311`
  同时查两个名字）。模型映射把别名指到黑名单模型名时，这 4 处仍会裁掉后缀/注入
  thinking。虽属既有分叉，但与本轮 F-2 同输出口径，本轮 4 处各补
  `ShouldPreserveThinkingSuffix(info.UpstreamModelName)` 判定 + 4 条新用例（先红后绿，
  带对照断言）。**订正（第 5 轮复评）：`12cda51e1` 提交信息写「4 条新用例」，该提交
  实际新增 3 个测试函数（openai / vertex / volcengine 各一）；gemini 的 1 条在
  `af8b1fe2c` 里，§13.2 F-2 行的「2 条用例」与本条「4 条」两处口径各按所在提交计，
  并非矛盾，但「4 处各补一条新用例」的说法以 3 为准。**

其余两条观察项的裁定（不修，登记）：

- `senseNovaDeepSeekV4VariantFor`（`relay/channel/openai/adaptor.go:104`）调
  `ParseDeepSeekV4ThinkingSuffix` 只做变体识别、不改模型名与后缀——登记为残留观察项。
- `deepSeekSuffixAllowed` 命中时直接 return，不复制上游 `deepSeekThinking` 的 `!ok`
  分支里 `info.SetReasoningEffort(request.Reasoning.Effort)` 赋值：宿主对任何非后缀
  DeepSeek 模型名走的就是同一早退路径（既有行为），responses 路径的
  `info.ReasoningEffort` 已在 `relay/responses_handler.go` 设置。
- `compiledThinkingBlacklist` 以 `strings.Join(entries, "\x00")` 做缓存 key，条目含
  NUL 字符理论上可碰撞——与上游同形，可忽略。

### 13.4 验证记录

先红后绿的新用例（**订正：改前实测失败的是判定用例；带「对照」标记的用例改前即通过，
其目的就是钉住未登记模型仍裁剪/仍注入的既有行为**，改后全部通过）：

```
controller    TestCopyChannelRejectsRowsThatSavePathRejects（9 个子用例；改前 9/9 复制成功，改后全部被拒；R5-7 后为 11 个子用例）
gemini        TestThinkingAdaptorSkipsBlacklistedEffortSuffixModel（改前注入 ThinkingLevel=high）
gemini        TestThinkingAdaptorStillAppliesUnlistedEffortSuffixModel（对照）
gemini        TestGenerateContentURLKeepsBlacklistedUpstreamModels
reasoning     TestParseLegacyModelSuffixHonorsThinkingBlacklist（改前 found=true/base=gpt-5.1）
openai        TestConvertOpenAIRequestKeepsBlacklistedOpenRouterThinkingModel
vertex        TestVertexGetRequestURLKeepsBlacklistedUpstreamModel
volcengine    TestConvertOpenAIRequestKeepsBlacklistedUpstreamThinkingModel
```

定点包（12 个包，exit 0）：

```
GOWORK=off go test ./controller ./setting/reasoning ./relay/channel/gemini ./relay/channel/openai \
  ./relay/channel/deepseek ./relay/channel/xai ./relay/channel/vertex ./relay/channel/volcengine \
  ./setting/model_setting ./relay/helper ./relay/common ./relay -count=1
```

宿主全量（exit 0）：

```
GOWORK=off go build ./...
GOWORK=off go vet ./...
GOWORK=off go test ./... -count=1                       # 72 个包 ok，0 FAIL
GOWORK=off go test -race -count=1 -timeout 20m ./service ./model ./relay ./relay/common ./relay/helper   # 5 包 ok
GOWORK=off go test -C relaykit ./... -count=1           # kit 全量
GOWORK=off go test -race -count=1 -timeout 20m -C relaykit ./...
```

5 个 relaykit 门禁（exit 0）：citation-check（`--ref 789c97019`）、doc-structure-check、
c-symbols-check、dto-compat `--strict`、gate-selfcheck。

前端面本轮无改动，仍跑了两个前端的门禁确认无漂移（exit 均为 0）：

```
web/default  lint / typecheck / format:check / test(352 pass) / build / audit(593 pkgs)
web/classic  lint / test(260 pass) / test:node(192 pass) / build / i18n:coverage / i18n:complete / audit(661 pkgs)
```

### 13.5 第 4 轮经验

- **跨路径的「逃逸舱」语义要按调用面枚举收口，而不是按提交逐个补**：思考等级黑名单
  的覆盖面连续三轮被独立评审逐点打回（R3-2/R3-3 → F-2 → 4 处 Origin/Upstream
  残留）。下结论「全部路径一致」之前，先把「所有解析/裁剪后缀的调用点 × 两个模型名
  （OriginModelName / UpstreamModelName）」列成矩阵逐格打勾，再用 grep 验证。
- **注释里的全称量词是评审最容易命中的点**：「唯一解析入口」「不做任何归一化改写」
  「同一套校验」「只在……生效」这类话，要么改成可核对的清单，要么用实现保证它成立。
- **复评范围要覆盖修复提交本身**：第 3 轮复评范围停在 `2f9a28e29`，修复提交
  （`13a20c3c7` 等）落在范围外，不得不用第 4 轮补——后续每轮修完即复评，范围到 HEAD。

### 13.6 测试环境升级到第 4 轮修复后的 HEAD

第 3 轮收尾时评审栈（`relaykit-review`）已拆除，第 4 轮又改了 Go 代码，因此按
「测试环境升级到最新版本」重新构建并铺设一遍，全部过程独立于 3001 开发栈与
13000 生产栈，未触碰它们。

构建与身份核对（2026-12-20）：

```
scripts/build-docker-local.sh new-api-local:relaykit-review     # 带 host 代理 7890，exit 0
docker compose -f deploy/compose/dev-isolated.yml --env-file /tmp/relaykit-review.env up -d
docker exec relaykit-review-new-api-1 /new-api --build-info
    commit=0793b3fefda4ebb24f7ab43f480abf1a1279605a
git rev-parse HEAD
    0793b3fefda4ebb24f7ab43f480abf1a1279605a            # 逐字相同
/api/status  200；GET /  200（3042 字节，内嵌前端）
```

栈布局不变：3003（new-api）/5435（PostgreSQL）/6382（Redis），数据、日志、PG
目录都在 `.dev-docker/runtime/relaykit-review/`，环境文件 `/tmp/relaykit-review.env`
权限 600，`SESSION_SECRET`/`CRYPTO_SECRET`/数据库与 Redis 密码均为当场随机生成。

运行时验证（真实 HTTP，非 mock）：

1. **F-1 复制渠道校验的运行时对照**。把 `channels.settings` 手工改成
   `{"responses_compact_mode":"auto","header_policy_mode":"bogus"}` 造一条脏行，然后：
   - `POST /api/channel/copy/1` → `{"success":false,"message":"复制渠道失败：渠道设置不合法"}`；
   - 同一非法值走保存路径（`POST /api/channel/` 新建）→
     `{"success":false,"message":"请求头优先级模式不合法"}`，与复制路径同一判定；
   - 对照：清洗回去后复制成功（返回新 id），随即删除复制体。
   操作后 `channels` 表恢复为 3 条（review-openai / review-anthropic / review-gemini，
   settings 均为 `{"responses_compact_mode":"auto"}`），无残留复制体。
2. **鉴权与选路错误面**：无 token → 401 `Invalid token`；未知模型 →
   503 `model_not_found`（`No available channel for model no-such-model-xyz`）。
3. **真实上游生成请求未覆盖**：本机 magpie（3425）当前 chat 通道整体不可用——
   直连 `POST /v1/chat/completions`（`auto/deepseek-v4.1-flash`、`auto/gemini-3.8-flash`、
   `qoder/efficient` 三个模型）均 45–120s 无字节返回；`GET /v1/models` 正常 200；
   magpie 自身日志（`~/Library/Logs/magpie/app.log`）同一时段持续出现
   `waiting for the plugin host: context deadline exceeded` 与上游 499
   `the agent canceled the request`，属其插件宿主故障，与网关无关。
   因此本轮「真实请求 200」这一条没有复验，如实记为未覆盖；网关侧可验证的部分
   （构建身份、健康、鉴权、选路、复制/保存校验一致性）均已实测。

搭建过程中遇到的运维坑（与代码无关，记录备查）：`dev-isolated.yml` 把
`DEV_SQL_DSN` 原样注入 `SQL_DSN`，而 `model.chooseDB` 只识别
`postgres://`/`postgresql://` 前缀的 PostgreSQL DSN；用 libpq 的
`host=... dbname=...` key=value 形式会被当成 MySQL DSN，启动即
`invalid DSN: missing the slash separating the database name` 并重启循环。
重建环境时 DSN 必须写成 `postgres://user:pass@host:port/db?sslmode=disable`。

## 14. 第 5 轮：第 4 轮修复批次的独立复评

### 14.1 编排与评审者结论

第 4 轮的修复提交（`d2c4d93bb`、`dd5dce83d`、`af8b1fe2c`、`12cda51e1` 与两个文档
提交）落在上一轮复评范围之外，按同一门槛另起第 5 轮独立复评：新上下文评审者
（brief 只给区间 `2f9a28e29..HEAD`、判据与只读约束，不带本会话任何结论），评审起点
HEAD=`0793b3fef`；评审期间分支前进到 `b09e4e5a5`（纯文档 CR §13.6，无 Go 变更，
Go 验证对新 HEAD 同样成立）。

评审者结论：**无 P0、无 P1；1 条 P2、6 条 P3 与 2 条观察项**。4 个代码修复被逐条
反向验证为真实修好（8 处 overlay 变异全部先红后绿，含用 `d2c4d93bb^` 复现「改前
9/9 脏行可复制」）；§13.4 列出的验证声明被抽样复跑，72 包全量、12 定点包、
relaykit 模块、5 个门禁、merge-tree 哈希与上游行号引用均对上。**P2 推翻了
`dd5dce83d` 提交信息里「无行为缺陷，属结构风险收口」的定性**——见 §14.2。

### 14.2 R5-1（P2）：黑名单名字形式分叉——复核与修复

**现象**（评审者实测，本会话独立复核一致）：黑名单登记裸名 `gpt-5.1-high`、请求
`openai/gpt-5.1-high` 时，填充器路径经 `ParseLegacyModelSuffix` 先拆命名空间、按
裸名查黑名单而**保留**完整名；OpenAI chat（`relay/channel/openai/adaptor.go:749`，
`HasPrefix "o"` 让 `openai/…` 进入该分支）与 responses（`:1033`）适配器按**完整名**
查黑名单，不命中，仍裁成 `openai/gpt-5.1` 并注入 `reasoning_effort=high`——同一个
模型名两条路径两套答案，黑名单意图被静默推翻。改前（`dd5dce83d^`）两条路径一致
裁剪；黑名单是本仓功能，上游无对应物，故该分叉是本提交新引入。

**根因**：`ShouldPreserveThinkingSuffix` 只精确匹配完整名（正则也只对完整名），而
同族的 `ShouldPreserveEffortTail` 文档化语义是「匹配完整名与去命名空间的裸名」。
填充器链路恰好把裸名喂给了黑名单检查，适配器链路喂的是完整名。

**修复**（`6837e90f3`）：`ShouldPreserveThinkingSuffix` 与
`ShouldPreserveEffortTail` 对齐——精确条目与 `re:` 正则条目都同时匹配完整名与
去命名空间的裸名。所有调用点（填充器、宿主包装 `ParseOpenAIReasoningEffortFromModelSuffix`、
各通道适配器的 `Origin||Upstream` 判定）随同一实现收口，不再需要在每个落点各查
一种名字形式。方向选择的依据：黑名单的目的是「真实模型 ID 不被当作后缀拆分」，
用户登记裸 ID 时必须对带命名空间的同一模型生效，否则上游只认完整名时仍是 404；
两形式匹配是纯扩大的安全方向（只会多保留、不会多裁剪）。

**匹配方向是单向的（R6-P3-1 订正措辞）**：裸名是从**请求名**派生的，因此「裸名条目
覆盖带命名空间的请求」，而「带命名空间的条目不覆盖裸名请求」（`entry =
openai/gpt-5.1-high` + `target = gpt-5.1-high` → false）。这与
`ShouldPreserveEffortTail` 的行为一致，配置时应优先登记裸模型 ID。

**默认黑名单的行为扩大（R6-P3-2 补记）**：默认两条条目
`moonshotai/kimi-k2-thinking` 与 `kimi-k2-thinking` 现在对任意命名空间的同名模型
生效（overlay 实测 `openrouter/kimi-k2-thinking` 由 false 变 true）。方向同样是
「多保留」，但属于默认配置的可观察行为变化，发布说明需要提及；若不想扩散，只能
只登记带命名空间的条目（如仅保留 `moonshotai/kimi-k2-thinking`，放弃裸名请求
`kimi-k2-thinking` 的命中）。**订正（R7-P3-3）**：原文建议「改用
`re:^kimi-k2-thinking$` 锚定写法阻止扩散」不成立——正则同样会对从请求名派生的
裸名判定（实测该锚定条目下 `openrouter/kimi-k2-thinking` 仍为 true）；在这个
单向派生语义下「覆盖裸名请求但不覆盖同名带命名空间请求」不可配置，只能二选一。

**测试**（5 条先红后绿，改前分别红在「裸名条目未命中」「正则未覆盖裸名」
「适配器仍裁剪并注入 effort」三类断言上）：

```
model_setting  TestShouldPreserveThinkingSuffixMatchesBareEntryForNamespacedModel（红）
model_setting  TestShouldPreserveThinkingSuffixRegexMatchesBareFormForNamespacedModel（红）
reasoning      TestParseOpenAIReasoningEffortFromModelSuffixHonorsThinkingBlacklistForNamespacedModel（红）
openai         TestConvertOpenAIRequestKeepsBlacklistedEffortTailModelForNamespacedModel（红）
openai         TestConvertOpenAIResponsesRequestKeepsBlacklistedEffortTailModelForNamespacedModel（红）
reasoning      TestParseLegacyModelSuffixHonorsThinkingBlacklistForNamespacedModel（改前即绿，钉住填充器侧行为）
```

### 14.3 第 5 轮 P3 清单与处置

| 编号 | 级别 | 内容 | 处置 |
| --- | --- | --- | --- |
| R5-2 | P3 | §13.1「范围 14 个提交」计数失真（写作时实为 18，14 是 HEAD=`0c1271685` 的计数）；§13.2 F-4 复核单元格的 `6dfb2828…` 未钉采样 HEAD | 已订正：§13.1 改写为 18（8 code + 10 docs，采样 HEAD=`12cda51e1`）并标注订正来源；F-4 单元格补「当时 HEAD=`12cda51e1`」 |
| R5-3 | P3 | §13.4 标题「改前全部实测失败」与表内「对照」用例矛盾（对照用例改前 PASS，已复现） | 已订正：标题改为「改前实测失败的是判定用例；对照用例改前即通过」 |
| R5-4 | P3 | gemini `ThinkingAdaptor` 守卫的 `UpstreamModelName` 臂无用例钉住（只留 Origin 臂的变异全绿） | 已补 `TestThinkingAdaptorSkipsBlacklistedUpstreamModelWithUnlistedOrigin`（Origin=别名、Upstream=黑名单名 → 必须跳过）；overlay 变异实测：去掉整条守卫与该臂分别红，且只红在预期的用例上 |
| R5-5 | P3 | `12cda51e1` 提交信息「新用例 4 条」实为 3 个测试函数；§13.3 口径与本条不一致 | 提交信息不可改写（不改历史）；§13.3 加订正说明，两处结论均以「3 个测试函数 + gemini 1 条在 `af8b1fe2c`」为准 |
| R5-6 | P3 | 保存路径重复校验：`validateChannel` 先 `validateChannelContent` 再 `validateChannelOtherSettings`，other_settings 内容校验与 header_override/param_override 各跑两遍 | 登记不修：仅管理员端点、无正确性影响；合并该链路会改动保存路径的归一化写回时序，超出本轮边界 |
| R5-7 | P3 | 复制路径新用例覆盖 9 类脏行，但同批新纳入的 `header_override` 模板与渠道类型合法性无对应用例 | 已补两个子用例（`header_override` 非法字符串表、未登记渠道类型 999），复制路径用例现为 11 类 |
| R5-8 | 观察 | 非 OpenAI 渠道的越界 responses compact 辅助字段：保存路径归一化时清掉、复制路径按「逐字段一致」原样保留 | 登记：与「复制=原样保留源行」的语义自洽，不修 |
| R5-9 | 观察 | `openai/adaptor.go:749`、`:1033` 经 wrapper 只查被解析名（完整名），上游同点查 `Origin||Upstream` | R5-1 修复后该矩阵闭合：wrapper 按完整名+裸名两形式判定，填充器另覆盖 Origin 维度，已不可构造「一留一裁」的有害分叉；登记，不再逐点补查 |

### 14.4 第 5 轮验证记录

先红后绿：§14.2 的 5 条用例（`/tmp/r5-p2-red.log` 记录改前红、改后全绿）；R5-4 的
守卫臂变异与 R5-7 的两类新子用例单独实测。

```
GOWORK=off go build ./...                                              exit 0
GOWORK=off go vet ./setting/... ./relay/channel/openai ./relay/channel/gemini ./controller   exit 0
gofmt -l（改动文件）                                                   无输出
GOWORK=off go test ./... -count=1                                       exit 0，72 包 ok，0 FAIL（/tmp/r5-full-host.log）
GOWORK=off go test -race -count=1 -timeout 20m \
  ./setting/model_setting ./setting/reasoning ./relay/channel/openai \
  ./relay/channel/gemini ./controller                                   exit 0，5 包 ok（/tmp/r5-race.log）
GOWORK=off go test -C relaykit ./... -count=1                           exit 0，12 包 ok（/tmp/r5-kit.log）
```

前端面本轮零改动（改动全部在 host Go 侧），未重跑前端门禁。

### 14.5 第 5 轮经验

- **「同形」不等于「同语义」**：`dd5dce83d` 以「与上游同形」为由把调用改道宿主包装，
  但上游那个包装函数没有黑名单判定、本仓的包装函数有——结构同形掩盖了行为差异。
  移植/对齐上游结构时必须同时核对被调函数**内部**的判定集合，而不只是调用形状。
- **两种名字形式（完整名 / 裸名）要和两种模型名（Origin / Upstream）分开建矩阵**：
  前四轮的矩阵只覆盖了 Origin/Upstream 这一维，命名空间维度是这次才补上的。
  同一模型的所有名字形式 × 所有后缀解析/裁剪调用点，应一次性列全。
- **逃生舱语义要写在同一个函数里对照**：`ShouldPreserveEffortTail` 早已文档化
  「完整名 + 裸名」，`ShouldPreserveThinkingSuffix` 却只匹配完整名，并排放着就是
  诱导下一个人做错选择。本轮把两者对齐后，这两个 `Should*` 的语义才真正一致。

### 14.6 测试环境在修复后的复验

R5-1 修复提交（`6837e90f3`）与文档提交（`052691b27`）落定后，用新 HEAD 重建镜像并
只重建 `new-api` 容器（`--no-deps --force-recreate`，PostgreSQL/Redis 容器与数据不动）：

```
docker exec relaykit-review-new-api-1 /new-api --build-info
    commit=052691b27aed2a2a2f860d8dd99bd8be20208dcd
git rev-parse HEAD
    052691b27aed2a2a2f860d8dd99bd8be20208dcd            # 逐字相同
/api/status  200；GET /  200；容器 healthy
```

复跑运行时探针（与 §13.6 同口径）：把 `channels.settings` 造脏（`header_policy_mode:
bogus`）后 `POST /api/channel/copy/1` 仍返回
`{"success":false,"message":"复制渠道失败：渠道设置不合法"}`；清洗后 `channels` 表恢复
3 条、无复制体。鉴权与选路错误面：无 token → 401 `Invalid token`，未知模型 → 503
`model_not_found`。

真实上游生成请求仍未覆盖：本机 magpie（3425）chat 通道自 §13.6 起持续故障
（`/v1/models` 200，`POST /v1/chat/completions` 12s 无字节），R5-1 的运行时表现
（带命名空间模型名是否被改写成基础名）只能在上游侧观察，本轮因此以单元用例 +
overlay 反向变异为准，如实记为未覆盖。

复验完成后评审栈已拆除（`docker compose down`、删除运行时目录
`.dev-docker/runtime/relaykit-review`、删除镜像 `new-api-local:relaykit-review`、
删除 `/tmp/relaykit-review.env` 与令牌文件），证据保留在本节与 §13.6。

## 15. 第 6 轮：第 5 轮处置的独立复评

### 15.1 编排与结论

第 5 轮的修复与文档提交（`6837e90f3`、`052691b27`、`4988a95bc`）按同一门槛另起
第 6 轮独立复评：新上下文评审者（brief 只给区间 `b09e4e5a5..HEAD` 与判据），
评审起点 HEAD=`4988a95bc`，只读、全部变异在 `/tmp` 副本上以 `go test -overlay`
完成，工作区 `git status --porcelain` 为空。

结论：**无 P0、无 P1、无 P2；8 条 P3 与 4 项未核**（订正：原文写「7 条」，表内
与评审者报告均为 8 条，`60a4ef0e6` 的提交信息里同一句计数也沿用 7，以本节为准）。
`6837e90f3` 被判定
「已核实修好」：评审者枚举了 9 个宿主文件、17 处 `ShouldPreserveThinkingSuffix`
调用（7 个通道适配器各 2 处 + 填充器 2 处 + 解析入口 1 处；订正：原文写「9 处调用」
且括号分解与总数不自洽，按第 7 轮复评实测更正），确认全部经同一谓词；反向
变异全部精确红在预期断言上；并用 overlay 探针把「`dd5dce83d` 引入分叉、`dd5dce83d^`
两条路径一致裁剪、HEAD 两条路径都保留」三段行为逐一复现。边界矩阵实测：多重斜杠、
首尾空白、大小写敏感均符合预期；新语义只会把 false 变 true（多保留方向）。

评审者同时指出两个此前没写进文档的行为面（P3-1/P3-2，见 §15.2）与三条同族残留。

### 15.2 P3 清单与处置（修复提交 `605214fd8` + 本文档）

| 编号 | 级别 | 内容 | 处置 |
| --- | --- | --- | --- |
| R6-P3-1 | P3 | 注释/CR 把两形式匹配写成双向，实现只从请求名派生裸名（裸名条目覆盖带命名空间的请求；带命名空间的条目不覆盖裸名请求） | 已订正：`global.go`/`suffix.go` 注释写明单向覆盖语义；§14.2 补「匹配方向是单向的」一段；两处测试注释的同类措辞在第 7 轮复评后一并订正（R7-P3-4） |
| R6-P3-2 | P3 | 默认黑名单（`moonshotai/kimi-k2-thinking`、`kimi-k2-thinking`）现在对任意命名空间的同名模型生效（`openrouter/kimi-k2-thinking` 由 false 变 true），CR 未显式记录 | 已在 §14.2 补记，并写明发布说明需要提及；想禁止扩散只能只登记带命名空间的条目（放弃裸名请求命中，R7-P3-3 订正：锚定正则挡不住派生裸名） |
| R6-P3-3 | P3 | 尾随斜杠拆出空裸名（`openai/` → 空串），`^$` 一类正则会借空裸名命中畸形模型名 | 已修：正则分支补 `bare != ""` 守卫；用例 `TestShouldPreserveThinkingSuffixDoesNotMatchEmptyBareForm` 先红（改前 `re:^$` + `openai/` 为 true）后绿 |
| R6-P3-4 | P3 | 填充器侧只有 parser 级用例，handler 端到端（`parseRequestModelName` 早退）无带命名空间断言 | 已补 `TestApplyReasoningModelSuffixBlacklistDoesNotTrimNamespacedModel`（裸名条目 + `openai/gpt-5.1-high` → 上游名保留、无思考意图） |
| R6-P3-5 | P3 | kit 的 `gemini_chat/to_oai_chat_req.go` 只按单一模型名判定 | 登记观察：该处只决定 suffix intent 是否合并、不改发往上游的模型名，不构成 404 类分叉；若要统一 `Origin||Upstream` 口径另开条目 |
| R6-P3-6 | P3 | `relay/gemini_handler.go` 的 `trimModelThinking` 零调用且不查黑名单，将来接线会重新引入同族分叉 | 已删（`605214fd8`，全仓 `rg` 确认无引用；删除后 build/vet 干净） |
| R6-P3-7 | P3 | §13.4 仍写复制路径「9 个子用例」，与 §14.3 的「11 类」并存未互指 | 已改：§13.4 该行加「R5-7 后为 11 个子用例」 |
| R6-P3-8 | P3 | 正则用例只有两条 True，缺未登记对照 | 已补 `require.False(ShouldPreserveThinkingSuffix("openai/gpt-5.6-high"))` |

评审者的 4 项未核：`4988a95bc` 的容器证据（栈已拆除、本轮不操作 Docker，只确认
声称删除的路径不存在）；§13.2 F-4 的历史 merge-tree 哈希（`origin/dev` 已前进，
文档已注明哈希随 dev 移动）；§14.1 对第 5 轮评审者结论的转述（属自述，未见报告
原文——转述与本会话收到的报告一致）；R5-1 的真实上游运行时表现（上游仍不可用）。

### 15.3 验证记录

```
GOWORK=off go test ./setting/model_setting -run 'TestShouldPreserveThinkingSuffix' -count=1
    改前：--- FAIL: TestShouldPreserveThinkingSuffixDoesNotMatchEmptyBareForm
    改后：ok
GOWORK=off go test ./relay/helper -run 'TestApplyReasoningModelSuffixBlacklist' -count=1   ok
9 个受影响包（model_setting/reasoning/helper/openai/gemini/vertex/volcengine/deepseek/xai）  ok
GOWORK=off go build ./...                                                exit 0
GOWORK=off go vet ./setting/... ./relay/helper ./relay/channel/openai ./relay/channel/gemini ./controller   exit 0
GOWORK=off go test ./... -count=1                                         exit 0，72 包 ok，0 FAIL（/tmp/r6-full-host.log）
GOWORK=off go test -race -count=1 -timeout 20m \
  ./setting/model_setting ./setting/reasoning ./relay/helper \
  ./relay/channel/openai ./relay/channel/gemini ./controller             exit 0，6 包 ok（/tmp/r6-race.log）
GOWORK=off go test -C relaykit ./... -count=1                             exit 0，12 包 ok（/tmp/r6-kit.log）
5 个 relaykit 门禁                                                        全部 exit 0
gofmt -l（改动文件）                                                      无输出
```

前端面本轮零改动，未重跑前端门禁。

### 15.4 第 6 轮经验

- **谓词扩张必须写清方向**：「条目匹配完整名与裸名」读起来像双向，实际是
  请求名派生裸名的单向覆盖。文档里的全称表述（第 4 轮经验第 2 条）在这里又一次
  差点变成错误承诺——写「哪些条目覆盖哪些请求」比写「匹配什么」更准确。
- **默认配置的行为变化要视同发布面**：默认黑名单条目从「只匹配完整名」变为
  「跨命名空间生效」，这是用户可观察的变化，即使方向安全也要进发布说明。
- **死代码里的同类判定也要删**：`trimModelThinking` 不查黑名单，今天不可达，
  明天接线就是新的分叉。删除比留注释便宜。

### 15.5 第 7 轮：第 6 轮 P3 处置的复评（原评审者续跑）

按「修完找原来的评审者复评」，第 6 轮评审者以原上下文续跑，复评区间
`4988a95bc..HEAD`（`605214fd8` 代码 + `60a4ef0e6` 文档），只读、变异在 `/tmp`。

结论：**8 条 P3 中 6 条完全成立、2 条部分成立；新增 4 条 P3（全部为文档/注释
文字）；无 P0/P1/P2**。处置与订正：

| 编号 | 级别 | 内容 | 处置 |
| --- | --- | --- | --- |
| R7-P3-1 | P3 | §15.1 与 `60a4ef0e6` 提交信息把 P3 条数写成 7，表内实为 8 行 | §15.1 已订正为 8 并标注提交信息沿用旧数；提交信息不改写 |
| R7-P3-2 | P3 | §15.1「9 个宿主文件的 9 处调用」与实测不符（9 个文件、17 处调用，括号分解 7×2+2+1=17） | §15.1 已订正 |
| R7-P3-3 | P3 | §14.2/§15.2 的「改用 `re:^kimi-k2-thinking$` 阻止跨命名空间扩散」不成立——正则同样对派生裸名判定，锚定挡不住 | §14.2 与 §15.2 已订正为「只能只登记带命名空间的条目（放弃裸名请求命中），不可两全」 |
| R7-P3-4 | P3 | R6-P3-1 的措辞收口漏了两处测试注释（仍写「两形式匹配」） | 两处测试注释已补「单向覆盖」方向说明 |

评审者本轮的关键复验证据：R6-P3-3 守卫在改前代码 overlay 下红在
`TestShouldPreserveThinkingSuffixDoesNotMatchEmptyBareForm`，且守卫不过度
（`re:^gpt` + `openai/gpt-5.1-high` 仍命中裸名）；R6-P3-4 的 handler 用例在
「只回退谓词」时仍绿（`parseRequestModelName` 早退被 `ParseLegacyModelSuffix`
兜住），只有「谓词 + 解析入口改道」同时回退才红在预期断言——作为端到端钉住有效，
但不区分哪一层兜底；R6-P3-6 删除后 `trimModelThinking` 代码/测试零引用、
`strings` 仍被使用；R6-P3-7 复制路径实测 11 个子用例；R6-P3-8 的对照可翻转
（换 `re:^gpt-5\.\d-high$` 后同名为 true）。评审者另确认两处非缺陷：精确分支
无空裸名守卫但编译期已丢弃空条目（将来改编译逻辑时应补）；handler 用例不受
旁路泄漏影响（`-shuffle=on` 整包绿）。

本轮之后的行为面已无待处置项：R7-P3-1..4 全部为文字订正，零行为改动；未覆盖项
只剩需要真实上游或已拆除环境的运行时证据（见 §14.6、§15.1 未核列表），已如实登记。

**第 7 轮经验**：

- **摘要句不要复写表里的计数**：§15.1 的「7 条」是手写摘要对表格的第二次计数，
  与第 40 轮的同名教训（见 `relaykit-migration-spec-review-rounds` 记忆）再次重合；
  摘要里写「见下表」比复写数字安全。
- **测试注释和生产注释要一起改**：措辞收口只改了生产代码注释，两处测试注释仍带
  旧语义，下一轮复评照样会被点名。
- **技术建议本身要实测**：锚定正则挡不住派生裸名——建议写成前先用探针跑一遍。

### 15.6 第 8 轮：第 7 轮文字订正的核验（原评审者续跑）

同一评审者只读核验区间 `60a4ef0e6..HEAD`（`c936a0fe6`，零行为改动）。四条
R7-P3 全部核实：§15.1 的 7→8 与 9→17 两处订正落位正确（残留的旧数字均为订正
注或回引，不是断言）；§14.2/§15.2 的锚定正则建议已替换为「只能只登记带命名
空间的条目、不可两全」，全仓无仍推荐锚定写法的句子；两处测试注释已补单向覆盖
说明，且 `git show c936a0fe6 -- '*.go'` 的非注释改动行为零。第 7 轮新问题：无。
评审者结论：区间文字面收口完成，未覆盖项仅剩需要真实上游或已拆除环境的运行时
证据（已如实登记）。

### 15.7 循环评审收口状态（2026-12-20）

- 第 1–8 轮全部 P0–P3 已处置并复验；最后两轮的收尾项全部是文字/注释订正，
  由原评审者逐条核实。登记的非缺陷观察项：复制路径按「原样保留」保留越界的
  responses compact 辅助字段（§14.3 R5-8）；kit `gemini_chat` 只按单一名字判定
  但不改上游模型名（§15.2 R6-P3-5）；精确分支空裸名守卫省略（编译期已丢空条目，
  将来改编译逻辑时应补）；保存路径重复校验（§14.3 R5-6）。
- 需要真实上游才能覆盖的运行时项：带命名空间模型名在真实渠道上的改写行为
  （本机 magpie chat 通道自 §13.6 起故障，未覆盖）。测试环境证据见 §13.6/§14.6。

## 16. 第 8 轮：最终 HEAD 的测试环境复验与 R5-1 真实链路 A/B

循环评审收口（§15.7）后，按「测试环境升级到最新版本」用最终 HEAD `1ffd22def`
（含 `605214fd8` 的空裸名守卫与死代码删除）重建镜像并重新铺设评审栈
（`relaykit-review`，3003/5435/6382，随机密钥，独立于 3001 开发栈与 13000 生产）：

```
docker exec relaykit-review-new-api-1 /new-api --build-info
    commit=1ffd22def1abaf53573c502ba8841bb484e90c14
git rev-parse HEAD
    1ffd22def1abaf53573c502ba8841bb484e90c14            # 逐字相同
/api/status 200；GET / 200；容器 healthy
```

运行时探针（与 §13.6/§14.6 同口径）：脏行（`header_policy_mode: bogus`）复制被拒
「复制渠道失败：渠道设置不合法」；无 token 401；未知模型 503。

**真实上游链路恢复并可用了**：本机 magpie（3425）的 chat 通道在本次复验时已恢复，
在最终 HEAD 上首次拿到真实生成 200（`deepseek-v4.1-flash` → `qoder/efficient`，
1.3–2.4s，`finish_reason=stop`、usage 正常、`logs` 记录 quota>0；此前 §13.6/§14.6
记为未覆盖，本次补上）。

**R5-1 的真实链路 A/B**（同一镜像、同一渠道，仅改黑名单与映射）：

| 配置 | 上游收到的模型名 | 证据 |
| --- | --- | --- |
| 黑名单 `["gpt-5.1-high"]`，映射 `deepseek-v4.1-flash → openai/gpt-5.1-high` | **`openai/gpt-5.1-high`（保留完整名）** | magpie 日志 19:23:21 `gateway: other's call to openai/gpt-5.1-high on (none) failed: 404 … unknown model`；网关 500 响应体引用同一名 |
| 黑名单 `[]`，同一映射 | `openai/gpt-5.1`（被裁） | magpie 日志 19:23:55 `other's call to openai/gpt-5.1 …`；错误体同 |

两次都是 404 unknown model（magpie 不认识该模型），差异只在模型名：黑名单条目的
存在与否直接决定发往上游的是完整名还是裁剪名——第 5 轮修复在真实 HTTP 链路上
可观察地生效，且对照排除「因其它路径改变」的可能。之后已把黑名单恢复为默认两条
（`moonshotai/kimi-k2-thinking`、`kimi-k2-thinking`）、渠道映射恢复为
`qoder/efficient`，烟测再取 200。

运维坑（记录备查）：`DEV_CHANNEL_ROUTING_V2_ENABLED=true` 时，渠道 PUT 的请求体
带 `priority` 或 `weight` 会被拒（`新路由模式下 priority/weight 已迁移到 route
scope，请使用 /api/channel-route-scopes`）；沿用 GET 回来的对象做 PUT 时需先去掉
这两个字段。

复验完成后评审栈按惯例拆除（`docker compose down`、删除运行时目录、镜像与
`/tmp` 环境/令牌文件），证据保留在本节。
