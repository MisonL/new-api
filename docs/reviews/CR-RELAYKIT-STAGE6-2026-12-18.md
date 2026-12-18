# CR: relaykit 阶段 6（删除本地重复转换主体，语义回迁 relaykit）

采样时间：2026-12-18。执行分支：`feat/relaykit-migration`。
依据：设计稿 §7.1 阶段表第 6 行、12.15.4（通道级转换器收敛到 relaykit）。
前置状态：阶段 4 批 3（`e8763a586`…`1339166f3`）与阶段 5（`6061217a5`）已提交。

## 一、删除面

| 文件 | 删除内容 | 行数 |
| --- | --- | --- |
| `relay/channel/claude/relay-claude.go` | `RequestOpenAI2ClaudeMessage` 主体（530 行）+ 11 个只服务它的助手（`buildClaudeMediaMessageFromFile`、`resolveClaudeFileMimeType`、`normalizeClaudeMimeType`、`buildClaudeMediaMessageFromSource`、`hasNonEmptyToolCalls`、`claudeUserContentBlocks`、`normalizeClaudeInputSchema`、`countTopLevelKey`、`injectSchemaObjectType`、`claudeOutputFormatFromResponseFormat`、`mergeClaudeOutputConfig`，共 335 行）+ 文件尾的 `mapToolChoice`（62 行）+ `WebSearchMaxUses*` 常量（5 行）+ 6 个不再使用的 import | −939 |
| `relay/channel/gemini/relay-gemini.go` | `CovertOpenAI2Gemini` 主体（567 行）+ 随之失去调用者的 `hasFunctionCallContent`（22 行）、`getSupportedMimeTypesList` 与 `geminiSupportedMimeTypes`（31 行）；另删除阶段 4 起就已无调用者的 `getResponseToolCall`（5 行）与 `openAIFunctionArgumentsToGemini`（16 行），以及 `lo` import | −642 |

行为面核对（`git grep -n '<name>' -- '*.go'`，全部 0 命中）：

- 7 个真删名：`RequestOpenAI2ClaudeMessage`、`CovertOpenAI2Gemini`、
  `StreamResponseOpenAI2ClaudeWithError`、`ResponseOpenAI2ClaudeWithError`、
  `StreamResponseOpenAI2GeminiWithError`、`ResponseOpenAI2GeminiWithError`、
  `StreamResponseClaude2OpenAIWithState`。阶段 4 在两个注释与一个测试名里留下的
  `*WithError`/`WithState` 字样本次一并改写；`docs/reviews/` 的历史 CR 保留原文
  （过程记录不改写）。
- 4 个 facade 逐文件核对仍为一行 `return relayconvert.Xxx(...)`：
  `relay/channel/claude/relay-claude.go` 的 `StreamResponseClaude2OpenAI`、
  `ResponseClaude2OpenAI`；`relay/channel/gemini/relay-gemini.go` 的
  `responseGeminiChat2OpenAI`（宿主时间戳/ID 由调用处传入）、
  `streamResponseGeminiChat2OpenAI`。`service/convert.go` 无残留主体函数体。

## 二、语义回迁（relaykit 补丁 P-4.29–P-4.33）

旧主体删除后，本地测试里钉住的严格语义与能力必须由 relaykit 承担。
逐条落点见 `relaykit/LOCAL_PATCHES.md`，摘要：

| 补丁 | 内容 | 关键发现 |
| --- | --- | --- |
| P-4.29 | oai→Claude 请求：`n>1` 报错；`stop` 三形态严格解析；role 白名单；`tool`/`function` 缺 `tool_call_id` 报错；逐消息 `ParseToolCallsStrict`；`tool_use` id/name/arguments 校验；空 `tool_calls: []` 按无工具调用；合并与占位条件；`tool_result` 内容归一；system 块 text-only + `cache_control` | 上游 `stop: [42]` 会在裸断言处 panic；`tool_result` 追加路径对 `[]any` 内容裸断言会 panic；上游把未知 role 与无 ID 的 tool 消息静默改成 user |
| P-4.30 | assistant 历史 `ReasoningContent`/`ThinkingContent`/`Reasoning` → 前置 `thinking` 块（不伪造 signature）；DeepSeek 模型 tool_use 轮补空 thinking 块（经 `Options.IsDeepSeekModel` 钩子）；带 reasoning/tool_calls 的轮不注入 `"..."` 占位 | 上游完全丢弃历史 reasoning（用户明确要求的「thinking 历史回传」）；工具调用轮多发 `"..."` 文本块（golden `request/openai_to_claude` 更新 4 行） |
| P-4.31 | toolconv `attachClaudeRequest` 的函数工具 schema 改调 `FunctionParametersToInputSchemaForTool`（P-4.4 同一实现），空工具名报错；删除 `functionParametersMap`（P-2.10 的 Marshal 包装作废） | **生产管线里工具在 `ExtractRequest` 被摘出、转换后再由 `AttachRequest` 挂回**，converter 内的工具循环取不到工具；上游 `functionParametersMap` 走 map 往返会丢 `properties` 顺序并把 null/非 object type 静默放行——阶段 4 的 P-4.4 对这条路由其实从未生效 |
| P-4.32 | toolconv `encodeClaudeChoice`：Chat 来源的 `ChoiceOpaque`（未知字符串、非 function 的对象）直接报错；其他来源保持诊断 | 默认 `ToolLossPolicy=allow` 时 `unsupported_tool_choice` 诊断不会变错误，`tool_choice: "sometimes"` 被静默丢弃后按默认策略执行 |
| P-4.33 | `response_format` → `output_config.format`（json_schema 解包、json_object 开放对象、text 不产出、损坏/未知报错），在 `ApplyReasoning` 之后与 `effort` 合并；`web_search_options.search_context_size` → `max_uses`（1/5/10）、`user_location` 非对象报错；converter 内 `tool_choice` 严格映射；工具声明 type/name 严格校验 | 上游对 `response_format` 与 `search_context_size` 完全静默；旧本地 `response_format` 映射从未出现在 relaykit 生产路径 |

宿主测试入口：新增 `relay/channel/claude/request_conversion_helper_test.go` 的
`convertOpenAIRequestToClaude(c, request)`，按生产顺序先跑
`relay/helper.ApplyReasoningModelSuffix`（12.19 填充器）再调
`Adaptor.ConvertOpenAIRequest`（→ `service.ConvertRequest` → relaykit）。
29 处 `RequestOpenAI2ClaudeMessage` 调用点（`relay_claude_test.go` 21、
`claude_response_format_test.go` 4、`n_choice_validation_test.go` 2、
`system_message_merge_test.go` 2）全部改指该 helper；两个 schema 用例
（`relay_claude_schema_{order,type}_test.go`）由直接钉旧助手改为走生产入口。

## 三、对既有裁定/上游行为的取舍（不改回本地旧形态的项）

| 项 | 旧本地 | 现在（已落定） | 依据 |
| --- | --- | --- | --- |
| 无工具时 `tools` 字段 | 序列化 `"tools": []` | 空列表省略 | 语义等价；上游测试 `TestOpenAIChatRequestToClaudeMessagesOmitsEmptyTools` 钉住；阶段 4 起生产已如此 |
| `developer` 消息 | 保留 `developer` 角色、由 system 分支同处理 | 归一为 `system` | 输出等价（都进 system 块数组）；convert 前的同角色合并行为一致 |
| 内容块 `input_text` | 报「content type not supported」 | 按 text 块接受 | P-4.5 媒体分派表已定；与 `text` 等价 |
| 仅 system 消息时 | 产出空 `messages`（交上游 400） | 补占位 user 消息 | 上游行为，避免必然被拒的请求形态；无本地测试钉旧形态 |
| 思考等级预算 | `reasoning_effort` low/medium/high → 固定 1280/2048/4096；模型名后缀与请求字段冲突时请求字段胜出（显式 `reasoning_effort` 后写覆盖） | relaykit 渲染器：预算 = `max_tokens` × 档位百分比（low 20% / medium 50% / high 80%…）；模型名后缀与请求字段冲突时后缀胜出并落 `suffix_overrode_request` 诊断；`reasoning.max_tokens` 折算档位（≤8192 → medium） | 设计稿 §3.1「思考等级渲染：采用上游」、12.19 填充器定案 A；三个宿主用例的期望随渲染器更新（`NonOpus47ReasoningEffortUsesBudget` 显式给 `MaxTokens: 4096` 使 medium→2048 可确定性断言；`Opus47ThinkModelReasoningEffortStaysAdaptive` 期望 high；`Opus47ReasoningMaxTokensStaysAdaptive` 期望 medium，4.7 只能 adaptive 与清采样参数的硬约束不变） |
| `-thinking` 模型名裁剪 | converter 内分支裁剪并判 `ShouldPreserveThinkingSuffix` | 填充器 `ApplyReasoningModelSuffix` 剥后缀并写 `info.ReasoningConversion`，converter 不再解释模型名 | 12.19 定案 A 已落地；测试 helper 补跑填充器后与生产一致 |

## 四、golden 合并

- `relaykit/relayconvert/golden_test.go` 新增 `TestGoldenClaudeReasoningGate`
  （复用 `marshalGolden`/`checkGolden`/`checkStreamEventsGolden`/`deepCopyFixture`，
  未复制同名助手）：DeepSeek 门控开/关 × response/stream 四个快照。
- 新增 `relaykit/relayconvert/testdata/golden/response/openai_to_claude_deepseek.golden.json`
  与 `stream/openai_to_claude_deepseek.golden.json`：与宿主
  `service/testdata/golden/` 下阶段 4 记录的同名快照**逐字节一致**
  （response 文件 `diff` 无差异；stream 的 `events` 数组 JSON 全等），
  证明门控从宿主 `goldenRelayInfo` 迁到 relaykit `convmeta.Values` 后行为不变。
- 另两个 `*_reasoning_suppressed` 快照为本轮新录（relaykit 门控关闭基线）。
- 宿主 `service/convert_golden_test.go` 保留（继续钉宿主 `RelayInfo` 与真实
  `model_setting` 的入口形态）。
- 按 `-update` 运行时顺带被改写的 10 个 stream 快照（上游文件中带有比较时
  并不读取的 `usage` 冗余键）已从 HEAD 原样恢复，未进入本次改动。

## 五、验证

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `GOWORK=off go build ./...` | 0 | 宿主全仓构建通过 |
| `GOWORK=off go test -p 2 ./... -count=1` | 0 | 宿主 70 个包 ok |
| `GOWORK=off go test -C relaykit ./... -count=1` | 0 | relaykit 11 个包 ok（6 个无测试文件） |
| `GOWORK=off go vet ./relay/channel/claude ./relay/channel/gemini ./relay/channel/aws ./relay/channel/vertex ./service` | 0 | 无输出 |
| `python3 -I scripts/relaykit-citation-check.py --ref 789c97019` | 0 | relaykit 87/87、宿主 152/152、upstream 47/47、sha 47/47、bare 67/67（3 个门禁自述 unresolved） |
| `python3 -I scripts/relaykit-gate-selfcheck.py` | 0 | 自述计数 22 处一致 |
| `KIT_REF=789c97019 scripts/relaykit-dto-compat.sh --strict` | 0 | `fieldSet=33 tag=5 type=7 embed=0 order=4 sig=12 equiv=20` |
| `python3 -I scripts/relaykit-doc-structure-check.py` | 0 | 0 个结构问题 |
| `python3 -I scripts/relaykit-c-symbols-check.py` | 0 | C 行 8/8、符号 10/10、锚点 17/17 |

### 反向验证（故障注入，改后还原并校验字节一致）

| 注入 | 期望变红的用例 | 结果 |
| --- | --- | --- |
| 删 `n>1` 守卫 | relaykit `...RejectsMultipleChoices`、宿主 `TestConvertOpenAIRequestToClaudeRejectsMultipleChoices` | 均红 |
| `reasoningContent != ""` 分支改假 | 宿主 `PreservesAssistantReasoningContentWithToolCalls`、relaykit `...AssistantReasoningAndEmptyToolCalls` | 均红 |
| DeepSeek 条件改假 | relaykit `...DeepSeekEmptyThinking` | 红 |
| `response_format` 合并块改假 | relaykit `...ResponseFormat`、宿主 `...MapsJsonSchema` | 均红 |
| `encodeClaudeChoice` 不透明分支改返回空 | relaykit `TestAttachClaudeRequestRejectsUnknownChatToolChoice`、宿主 `RejectsUnknownToolChoice` | 均红 |
| `attachClaudeRequest` 恢复 map 往返 schema | relaykit `TestAttachClaudeRequestPreservesToolSchemaOrderAndType`、宿主 `RejectsInvalidToolSchemaType` | 均红 |
| `stop` 非字符串分支改成跳过 | relaykit `...RejectsMalformedStopSequence` | 红 |
| 未知 role 改成塞 `user` | relaykit `...RejectsUnsupportedRoles` | 红 |
| 忽略 `search_context_size` | relaykit `...MapsWebSearchOptions` | 红 |

## 六、边界与未覆盖

- 阶段 6 依赖的独立评审分三路：Gemini 方向语义对齐见 §七（主会话逐段对照 +
  生产入口实证）；Claude 方向语义对齐与测试有效性（test integrity）两路为独立
  评审者，结论到达后补记。三路未收口前不得称阶段 6 评审通过。

- 未连真实渠道端到端：以上全部为两个 module 的离线测试、golden 快照与门禁；
  真实 Anthropic/DeepSeek 上游对无签名 thinking 块与空 thinking 块的表现仍属
  渠道验收范围。
- MySQL/PostgreSQL DSN 未配置，本阶段不涉及数据库行为。
- 阶段 7（上游重钉 `6e40d9a63`）不在本次范围；上游在钉点之后自实现的
  `FunctionParametersToInputSchema` 三值签名、`shared/claude/media.go` 重写等
  与本批补丁的重合点届时按 §11 第 58 轮表复核。
- `gofmt -l` 对改动目录仍列出 4 个既有未格式化文件（`gemini/tool_call_id_test.go`、
  `service/channel_auto_disable_test.go`、`service/upstream_rate_limit_retry.go`、
  `service/violation_fee.go`），均非本次改动文件，未顺手格式化。

## 七、Gemini 方向语义对齐复审（P-4.34–P-4.38）

### 方法与范围

- 旧基线：`git show e66f3a348~1:relay/channel/gemini/relay-gemini.go` 全文
  （`CovertOpenAI2Gemini` 567 行与 `ThinkingAdaptor`）；上游钉点：
  `git show 789c97019:relaykit/relayconvert/internal/oai_chat/to_gemini_chat_req.go`
  逐段对照；生产路径读过 guard、toolconv 编解码、`sharedgemini.ApplyThinkingConfig`、
  `reasoning` 渲染器与宿主 `ConvOptions` 接线。
- 实证：临时探针测试走生产入口（`convertOpenAIRequestUsingAdaptor` =
  `ValidateOpenAIRequestForGeminiConversion` + `service.ConvertRequest`），打印
  `generationConfig`/`toolConfig`/`systemInstructions`/`contents`；确认后落成断言
  测试 `relay/channel/gemini/stage6_parity_test.go`，探针文件删除。
- 裁定依据：设计稿 §9.2.5 的 11 行严格性表、`CR-RELAYKIT-STAGE4-BATCH3` 的逐条
  裁定表与 `LOCAL_PATCHES.md` 均未覆盖以下 5 处行为差（按
  `MaxOutputTokens`/`max_tokens`/`IncludeThoughts`/`SystemInstructions`/
  `contentMap` 等关键字检索无命中）。按「与旧基线不一致必须逐条裁定」补回本地
  语义，落点见 `LOCAL_PATCHES.md` P-4.34–P-4.38。

### 发现与处置

| 编号 | 级别 | 旧基线 | 上游转换器实证（补丁前） | 处置 |
| --- | --- | --- | --- | --- |
| F-S6-1 | P1 | `convertToolChoiceToGeminiConfig` 对未知字符串与非 function 对象报错 | `tool_choice: "sometimes"` 只打一条 `unsupported_tool_choice` 诊断、`toolConfig: null`、转换成功（默认 `ToolLossPolicy=allow` 不拒绝） | P-4.34：`encodeGeminiChoice` 加 `source` 参数，Chat 来源 `ChoiceOpaque` 报错，镜像 P-4.32 |
| F-S6-2 | P1 | `thinking_budget > 0` 派生 `include_thoughts=true`（`<= 0` 为 false，显式 `include_thoughts` 键后写覆盖） | `{"thinkingConfig":{"thinkingBudget":2048}}`，无 `includeThoughts`；Gemini 默认不回传 thought 摘要 | P-4.35：预算分支补回派生，显式键仍可覆盖 |
| F-S6-3 | P2 | `GetMaxTokens() > 0` 才设上限：`max_completion_tokens` 非零优先、否则回退 `max_tokens`，0 视为未指定 | `max_completion_tokens=0` + `max_tokens=100` 下发 `maxOutputTokens: 0`（丢掉 100）；`max_tokens=0` 下发 `maxOutputTokens: 0` | P-4.36：改回 `GetMaxTokens() > 0` |
| F-S6-4 | P2 | system/developer 逐 text part 入列、最终 `"\n"` 连接；缺省 content 不入列 | 多段 `[rule1, rule2]` 得到 `"rule1rule2"`（无分隔）；缺省 content 产出空 part | P-4.37：按 `ParseContent()` 逐 text part 入列 |
| F-S6-5 | P3 | tool 结果 `"null"` 兜底成 `{"content": nil}` | `"response": null` | P-4.38：补回 nil 守卫 |

### 采用上游行为（未打补丁，记录在案）

| 项 | 旧本地 | 现在 | 依据 |
| --- | --- | --- | --- |
| `-nothinking` 名称门与 `adaptorWithExtraBody` 抑制 | 模型名以 `-nothinking` 结尾时跳过 `extra_body` 思考块并抑制 `ThinkingAdaptor` | 由宿主填充器 `ApplyReasoningModelSuffix` 与 reasoning 渲染器接管后缀，无对应门 | 设计稿 12.19 定案 A、§3.1「思考等级渲染采用上游」；该后缀只有开启 `ThinkingAdapterEnabled` 才解析、才被裁剪，未开启时原样发给上游本就不可用 |
| safety 空 threshold | 每条类别一律发射，空串也发 | 跳过空串，全空则省略 `safetySettings` | 默认配置 `{"default":"OFF"}` 下两边都发 4 条 OFF；仅管理员显式置空时有差异，省略优于发空串 |
| `thinking_budget` 数值校验 | `int(v)` 截断（小数/NaN 静默） | 拒绝非整数/NaN/Inf/越界 | 严格化，与 9.2.5 族一致；合法整数输入行为不变 |
| 直调 converter 的 `OpenAIToolChoiceToConfig` | 旧函数报错 | 未知字符串静默 `AUTO`、非 function 对象返回 nil | 上游形态；生产路径上 toolconv 先摘出 tools，`if textRequest.Tools != nil` 分支取不到工具，此映射不可达（见 P-4.34 保留项） |
| `extra_body` 思考块与模型后缀冲突 | `extra_body` 胜（后写） | 模型名后缀胜并落 `suffix_overrode_request` 诊断 | `ApplyThinkingConfig` 优先级，采用上游 |
| `response_format.json_schema` 解析失败 | 静默忽略（`err == nil` 才设） | 相同 | 行为一致，无需处置 |

### 死代码与陈旧注释

- 删除 `relay/channel/gemini/relay-gemini.go` 的 `convertToolChoiceToGeminiConfig`
  （注释 11 行 + 实现 48 行；阶段 6 删除旧主体后唯一调用点消失）与
  `removeAdditionalPropertiesWithDepth`（40 行，只自递归）。删除前用
  `git ls-files '*.go'` 全量宿主清单核对，除自身递归外 0 命中（含测试）。
  两处合计 101 行（含分隔空行），`relay-gemini.go` 本轮只有删除无新增。
- `service/convert_claude_tool_choice_test.go` 的注释（
  `TestClaudeToOpenAIRequestMapsAnyToolChoiceToRequired` 上方）改指 relaykit
  `oai_chat` 的 `mapOpenAIToolChoice`（转调 `shared/claude` 的
  `MapOpenAIToolChoice`），不再引用已删除的 `relay/channel/claude` `mapToolChoice`。

### 反向验证（补丁前先跑测试取红）

新增用例在补丁落地前先运行，失败原因与五处分歧逐条对应，补丁后全部转绿：

| 用例 | 补丁前失败输出（摘要） |
| --- | --- |
| relaykit `TestAttachGeminiRequestRejectsUnknownChatToolChoice`、宿主 `TestConvertOpenAIRequestRejectsOpaqueChatToolChoice` | `An error is expected but got nil`；宿主日志打出 `unsupported_tool_choice severity="error"` 诊断后转换成功 |
| relaykit `TestGeminiRequestDerivesIncludeThoughtsFromThinkingBudget`（正预算/0/负预算）、宿主 `TestConvertOpenAIRequestDerivesIncludeThoughtsFromThinkingBudget` | `Expected value not to be nil`（`IncludeThoughts` 为 nil） |
| relaykit `TestGeminiRequestSkipsNonPositiveMaxTokens`（mct=0/mt=0）、宿主 `TestConvertOpenAIRequestSkipsZeroMaxTokens` | `expected: 0x64 actual: 0x0`；`Expected nil, but got (*uint)(0x...)` |
| relaykit `TestGeminiRequestJoinsSystemTextPartsWithNewline`、宿主 `TestConvertOpenAIRequestJoinsSystemTextPartsWithNewline` | `expected: "rule1\nrule2\nrule3" actual: "rule1rule2\nrule3"`；`expected: "rule1\nrule2" actual: "rule1rule2"` |
| relaykit `TestGeminiRequestKeepsContentKeyForNullToolResponse`、宿主 `TestConvertOpenAIRequestKeepsContentKeyForNullToolResponse` | `expected: map[string]interface {}{"content":nil} actual: map[string]interface {}(nil)` |

其中 relaykit `TestGeminiRequestSkipsSystemMessageWithoutContent` 同样在补丁前
取红（`Expected nil, but got: &dto.GeminiChatContent{Parts:[{Text:""}]}`）。

### 补入 P-4.34–P-4.38 后的验证（2026-12-18 复核运行）

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `GOWORK=off go build ./...` | 0 | 宿主全仓构建通过（含删除两处死代码后） |
| `GOWORK=off go test -p 2 ./... -count=1` | 0 | 宿主 70 个包 ok |
| `GOWORK=off go test -C relaykit ./... -count=1` | 0 | relaykit 11 个包 ok |
| `GOWORK=off go vet ./relay/channel/gemini ./relay/channel/vertex ./service` | 0 | 无输出 |
| `GOWORK=off go test ./relay/channel/gemini -count=1`（gofmt 后复测） | 0 | ok |
| `python3 -I scripts/relaykit-citation-check.py --ref 789c97019` | 0 | sha 47/47、bare 67/67（3 个门禁自述 unresolved） |
| `python3 -I scripts/relaykit-gate-selfcheck.py` | 0 | 自述计数 22 处一致 |
| `KIT_REF=789c97019 scripts/relaykit-dto-compat.sh --strict` | 0 | `fieldSet=33 tag=5 type=7 embed=0 order=4 sig=12 equiv=20` |
| `python3 -I scripts/relaykit-doc-structure-check.py` | 0 | 0 个结构问题 |
| `python3 -I scripts/relaykit-c-symbols-check.py` | 0 | C 行 8/8、符号 10/10、锚点 17/17 |

`relaykit/LOCAL_PATCHES.md` 的文件计数随之重算（口径：
`git diff --diff-filter=A|M --name-only 789c97019 HEAD -- relaykit` 按目录归并）：
新增 50（根目录 2 + `dto` 25 + `relayconvert` 20 + `types` 3）、改动 34、删除 0。
