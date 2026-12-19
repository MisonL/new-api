# CR: relaykit 迁移阶段 4 批 2（facade 切换与转换补丁）

采样时间：2026-12-18
执行位置：独立 worktree `/Volumes/GLOWAY/code/new-api/relaykit-migration`，分支 `feat/relaykit-migration`
起点提交：`fb3b5d421`（阶段 4 四个转换补丁）
依据：`docs/superpowers/specs/2026-09-30-relaykit-migration-design.md` 阶段 4 批次表（实施口径以 §7.1 为准；上游钉点 `789c97019`）

## 结论

阶段 4 批 2（一个原子动作）已落地：C1/C2/C5/C6/C7/C8、第 9 项接入、第 17 项、
填充器 A1–A6 与换装，以及切换后逐测试收口时新暴露的三类本地语义差异
（think 标签历史、DeepSeek 空 reasoning、流式 tool_calls 并存）全部按裁定
打为 relaykit 本地补丁（P-4.6–P-4.19，登记于 `relaykit/LOCAL_PATCHES.md`）。

验证结果（本轮实跑）：

| 命令 | 退出码 | 摘要 |
| --- | --- | --- |
| `GOWORK=off go build ./...`（宿主） | 0 | 全部包编译通过 |
| `GOWORK=off go test ./... -count=1`（宿主） | 0 | 70 个包 ok，无 FAIL |
| `GOWORK=off go test -C relaykit ./...` | 0 | 10 个包 ok（含 `TestGolden` 全部快照） |
| `python3 -I scripts/relaykit-citation-check.py --ref 789c97019` | 0 | sha 47/47、bare 67 条（3 条示例行 unresolved，门禁自述口径） |
| `python3 -I scripts/relaykit-gate-selfcheck.py` | 0 | 22 处自述计数一致 |
| `KIT_REF=789c97019 scripts/relaykit-dto-compat.sh --strict` | 0 | `fieldSet=33 tag=5 type=7 embed=0 order=4 sig=12 equiv=20`，与记录一致 |
| `python3 -I scripts/relaykit-doc-structure-check.py` | 0 | 0 个结构问题 |
| `python3 -I scripts/relaykit-c-symbols-check.py` | 0 | C 行 8/8、符号 10/10、锚点引用 17/17 |

未覆盖：真实渠道端到端（阶段 6/7 验收范围）；三库（MySQL/PG）用例因 DSN
未设置仍跳过（与阶段 0 口径一致）。

## 宿主侧落点

- `service/convert.go`：5 个 facade 一行转发 relaykit；`ClaudeToOpenAIRequest`/
  `GeminiToOpenAIRequest` 移到 `service/request_converter.go` 作同名 shim
  （init 注册 MediaResolver；gemini shim 先跑 `validateGeminiRequestForOpenAIConversion`）。
- `service/request_converter.go`（新）：`ConvertRequest`/`ConvertRequestByID`/
  `ConvertRequestVia` 包装（诊断落账）、两个同名 shim。
- `service/finish_reason_strict.go`：`stopReasonOpenAI2ClaudeStrict`、
  `openAIFinishReasonToGemini` 与 4 个 `Normalize*` 包装（第 9/17 项宿主前置
  校验与归一，在调 relaykit 前执行；生产调用点 10 处、分布 6 个文件，计数口径为
  `grep -rn "Normalize\(OpenAI\|ClaudeStopReason\)" --include="*.go"` 排除测试、
  relaykit 目录、函数声明行与注释行后按调用行计）。
- `relay/channel/claude/{relay-claude.go,adaptor.go}`：C6 通道级 4 个 facade 与
  adaptor 改指；流式改走 relaykit per-attempt 状态机（`claudeToChatStreamState`，
  `InitChannelMeta` 重置）；4 个 `*WithError` 删除。
- `relay/channel/{aws,vertex,gemini}`：请求方向改指 `service.ConvertRequest`；
  gemini 入口前置 `ValidateOpenAIRequestForGeminiConversion`（9.2.4 保留项）。
- 填充器换装：`ApplyReasoningModelSuffix` 接入
  `relay/claude_handler.go`、`relay/compatible_handler.go`、`relay/gemini_handler.go`
  （两处）、`relay/responses_handler.go`、`controller/channel-test.go`；
  `relay/channel/claude/adaptor.go` 的 `ConvertClaudeRequest` 换装为
  `relayconvert.ApplyClaudeThinkingModel`。
- 其它新文件：`relay/helper/{reasoning_suffix.go,model_modifier.go}`、
  `relay/common/deepseek_model.go`、`relay/convert_request_error.go`、
  `service/gemini_request_strict.go`、`service/openai_to_gemini_strict.go`、
  `service/log_info_generate.go` 诊断落盘、`relay/channel/gemini/response_strict.go`。

## relaykit 补丁（P-4.6–P-4.19）

逐条落点、语义与 nil 钩子行为见 `relaykit/LOCAL_PATCHES.md` 第四节。摘要：

| 补丁 | 方向 | 内容 |
| --- | --- | --- |
| P-4.6 | Claude→Chat 响应 | nil response / nil `PartialJson` 守卫（panic 防御） |
| P-4.7 | Claude→Chat 响应 | `signature_delta` 丢弃；thinking 块 "\n" 拼接 |
| P-4.8 | Gemini→Chat 响应 | nil 守卫；非流式多 thought 拼接；流式 thought/text/tools 三者并存 |
| P-4.9 | oai→Claude / oai→Gemini 响应 | 同 chunk reasoning+text、text+tools 并存；非流式 think 标签提取 + tagUnlock |
| P-4.10 | Claude→Chat 请求 | assistant text 与 tool_use 并存（非 text 块报错） |
| P-4.11 | oai→Gemini 响应 | reasoning→thought part；text/tools 并存（三处） |
| P-4.12 | 请求 + 响应 | DeepSeek 空 reasoning 保留（请求：`ShouldRetainEmptyReasoning`；响应：显式空指针 + tool_calls） |
| P-4.13 | Claude→Chat 请求 | think 标签历史拆分（字符串正文、text 块、边界空格；新钩子 `ExtractThinkTaggedHistory`） |
| P-4.14 | Gemini→Chat 请求 | text/toolCalls 并存；functionResponse 前 flush；presence/frequency penalty 映射 |
| P-4.15 | Claude→Chat 请求 | tool_result 前 flush；tool-result 图片媒体延后到收尾 user 消息 |
| P-4.16 | Claude→Chat 请求 | tool_use nil input 归一 `{}` |
| P-4.17 | Claude→Chat 请求 | role 白名单（user/assistant/system）与 system 块校验 |
| P-4.18 | Claude→Chat 请求 | 工具列表解析失败显式报错 |
| P-4.19 | oai→Claude 响应 | 流式首帧 usage 不预填估算输入 |

新钩子说明：设计稿 §4.2 写「本迁移共新增 2 个钩子」；批 1 已新增 3 个
（`RetainEmptyReasoning`、`RetainReasoningInClaudeResponse`、`IsDeepSeekModel`），
本批再加 `ExtractThinkTaggedHistory`，合计 4 个。
第三个 `ExtractThinkTaggedHistory` 是必须的：宿主基线里 think 标签历史的门控是
`hasDeepSeekModelName(model, info)`（请求名/origin/上游名任一命中），而 opaque
thinking signature 的豁免是单名 `IsDeepSeekModelName(claudeRequest.Model)`。
两者判定面不同（公共名是别名、实际打真实 Anthropic 上游时必须维持 fail-closed），
不能用同一个钩子表达。宿主接线：

```go
RetainEmptyReasoning:      func(modelName string) bool { return HasDeepSeekModelName(modelName, info) },
ExtractThinkTaggedHistory: func(modelName string) bool { return HasDeepSeekModelName(modelName, info) },
IsDeepSeekModel:           IsDeepSeekModelName, // 单名，opaque signature 豁免专用
```

## 前置裁定（随批 2 落地，验证随批 3）

- 9.2.1 第 1/4/5/9 条：保留本地严格性（事件白名单、tool_use id/name、未知事件
  报错；`web_search_blocks_test.go` 改写到校验器与状态 API）。
- 9.2.3 第 1/8 条：保留确定性 tool-call ID 预填（`assignGeminiResponseToolCallIDs`）
  与 relaykit 透传；`tool_call_id_test.go` 按状态 API 重写并新增确定性用例。
- 9.1 第 7 条：同 chunk reasoning+text 双 delta 保留（P-4.9）。
- 9.2.2 e：`pause_turn` → `stop` 映射保留。
- D3-1（`StreamResponseClaude2OpenAI` 流式索引）：采用 relaykit 语义（索引从 0 起），
  测试期望值同步调整。

## 测试改写清单（均为架构位移，不是行为放弃）

| 文件 | 改写 | 理由 |
| --- | --- | --- |
| `service/convert_claude_request_test.go` | facade 化、think 标签/DeepSeek 用例改指 relayconvert 入口；新增边界用例 | C1/C2 换装 |
| `service/convert_claude_stream_test.go` | 两个 `function_call` 停止映射用例改为镜像生产链路（先 `NormalizeOpenAIFinishReasonsForClaudeStream` 再转换） | finish_reason 归一在宿主入口层（第 9 项落点），转换器不再做非严格映射 |
| `service/convert_claude_usage_test.go` | 首帧 usage 断言改 0；facade 化 | P-4.19 本地语义 |
| `service/think_tag_claude_test.go` | 提取在调用前经宿主 `ExtractThinkTagsFromChatChunk` | 剥离纯函数与门控归位（P-4.13） |
| `service/convert_test.go` | gemini 流式改状态机 helper（`newGeminiStreamStateForTest`/`convertGeminiStreamChunkForTest`）；validator 用例改带 info；畸形工具列表断言改 `invalid Claude tools` | 生产路径走 per-attempt 状态机；宿主 shim 的 hosted-tool 解码器先于 relaykit 内报错 |
| `service/convert_gemini_think_test.go` | 非流式 think 标签用例保持（P-4.9 响应半边满足） | 无改写需要，随补丁转绿 |
| `service/convert_golden_test.go` | stream/openai_to_gemini 子用例改走 `NewResponseStreamState` + `ConvertStreamResponseChunk`（生产路径） | 裸 `StreamResponseOpenAI2Gemini` 会把参数分片包成 `{"arguments":<raw>}` 发出，无生产调用点 |
| `relay/channel/claude/{relay_claude_test.go,web_search_blocks_test.go}` | WithError 删除后的校验器/状态 API 改写 | C6 |
| `relay/channel/gemini/{protocol_conversion_test.go,tool_call_id_test.go}` | 状态机 helper；确定性 ID 用例 | C6、9.2.3 第 8 条 |
| `relay/channel/openai/thinking_to_content_stream_test.go` | 终端帧改取最后一个带 candidates 的帧 | relaykit 终止后补发 `candidates:[]` 的 usage 帧 |
| relaykit 内 `to_claude_messages_resp_test.go` | `MessageDeltaCorrectsEstimatedFirstFrame` 首帧断言改 0 | P-4.19 本地语义 |

## Golden 重录（逐条解释，非盲 `-update`）

6 个快照的差异全部逐条核对后重录，只有两类：

1. **`usage.billing_usage` 新增字段（6 个快照都有）**：relaykit 的 usage 构建器
   在 Claude/Gemini usage 上附带计费快照（`source`/`semantic`/`openai_usage`），
   宿主基线没有。属上游增强（设计稿 §3.1 的「新增能力」一类），客户端按未知
   字段忽略；采用上游终态。
2. **`stream/openai_to_gemini` 的事件框（1 个快照）**：基线在参数聚合完整时
   立即单发 functionCall；relaykit 状态机按「functionCall part 是原子的」在
   choice 结束帧一次性发出（`finishReason: STOP` + usage 同帧），事件从 6 帧
   变 5 帧，且不再出现单独的无 finishReason 中间帧。采用上游终态（更安全：
   参数不完整的 functionCall 永不离开服务端）。

核对方法：先用临时探针把状态机路径的事件序列 dump 出来，与旧快照按
`billing_usage` 递归剔除后逐事件比较——除上述两类差异外完全一致；之后才用
`-update` 重录。请求方向两个快照（`request/claude_to_openai`、
`request/gemini_to_openai`）本轮再次确认逐字节一致。

## 与设计稿的偏差（已知且有意）

1. **钩子数 2→3**：见上（`ExtractThinkTaggedHistory`）。
2. **C5 落点**：按 §7.1 D2 排除 3 条本地不支持路径，最终只落
   `relay/channel/openai/helper.go` 的 `handleGeminiFormat` 一处构造点。
3. **`responses_handler` opaque 站点跳过填充器**：`ApplyReasoningModelSuffix`
   包在 `!hasOpaqueEncryptedContent` 内。基线 `buildOpenAIResponsesRequestBody`
   在 opaque 加密回放输入上早退到 `buildOpaqueOpenAIResponsesRequestBody`，
   从不解析后缀、不写 `info.ReasoningEffort`
   （`TestResponsesHelperDoesNotInjectLogicalEffortForOpaqueReplay`）；
   上游 `PrepareResponsesRequest` 的无条件调用在本地会破坏该语义。
4. **工具列表报错文案**：宿主 shim 的 hosted-tool 解码器先报 `invalid Claude tools`；
   relaykit 内的 P-4.18 报错保留但生产不可达。两者均为 fail-closed。
5. **`response_strict.go`（gemini 通道）与 `gemini request guard`**：严格校验落宿主，
   未进 relaykit（与第 18 项「9.2.4/9.2.5 宿主前置校验」一致）。

## 遗留项（批 3 范围）

以下差异本轮未裁定，均已按「测试不红则不动」原则保持 relaykit 上游形态，
不得当作已处置：

- 9.2.4/9.2.5 的 21 个裁定点（gemini 两个请求方向的入口严格性）——当前由
  `gemini_request_guard.go`/`gemini_request_strict.go` 全套保留，批 3 逐条决定；
- 9.2.2 其余条目、9.1 其余条目（如 oai→gemini 非流式 media part 转换、
  claude→chat tool_use id/name 空值校验、tool_result 角色/必填校验）；
- `relaykit` gemini 状态机对上游 `usage-only` 帧的补发时序（已在宿主
  `handleGeminiFormat` 以 flush 伪帧规避，未在状态机内修）。

## 回滚

单点回滚面：宿主 `service/convert.go` + `service/request_converter.go` +
两个 module 的 patch 文件；`relaykit/LOCAL_PATCHES.md` 的 diff 清单列出了全部
分叉文件，`git revert <批 2 提交>` 即可整体回到 `fb3b5d421`。