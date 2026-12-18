# CR: relaykit 阶段 4 批 3（严格语义裁定）

采样时间：2026-12-18。执行分支：`feat/relaykit-migration`。
起点：`1d7d3fab7`。依据：迁移设计稿 §7.1，relaykit 钉点 `789c97019`。

## 范围与裁定口径

本批处理阶段 4 第 3、6、7、8、18 项，补齐第 17 项 a–e 裁定与批 2 的 usage 时序遗留。
§9.1/9.2/9.2.1/9.2.3 按原表行计为 33 条条件；§9.2.3 #5 拆分后为 34 个裁定点。
§9.2.2 a–e 为 5 个裁定点，f 为一致性确认。
§9.2.4/9.2.5 为 20 个裁定点与 1 行一致性确认。
D3 的 3 项不计入上述数字。

全部既有严格语义保留：不可表示或畸形输入显式报错，不以静默丢弃或默认终态代替错误。
转换由 relaykit 承担；宿主 guard 负责协议入口校验，必要的映射补丁登记为 P-4.20–P-4.28。

## 第 6 项逐条裁定

### §9.1（响应与类型语义）

| 项 | 裁定 | 落点或依据 |
| --- | --- | --- |
| 1 | 保留 OpenAI→Claude 严格终态映射 | `service/finish_reason_strict.go` 的非流式、流式归一；未知报错，空串/空白/function_call 保留基线映射 |
| 2 | 保留多 choice 拒绝 | `ValidateOpenAITextResponseForClaude` 在 `service.ConvertResponse` 之前执行 |
| 3 | 保留 ThinkingContent 三级回退 | `relaykit/dto.Message.GetReasoningContent`，阶段 2 已落地 |
| 4 | 保留本地状态语义，采用 convmeta 结构 | 阶段 3 别名与阶段 4 状态 API；换渠道时清空状态 |
| 5 | 保留本地 Responses 事件字段 | `relaykit/dto.ResponsesStreamResponse` 保留 Error/CallId 等字段，阶段 2 已落地 |
| 6 | 保留本地 DTO 方法 | 阶段 2 迁入；边界门禁禁止反向依赖宿主 |
| 7 | 保留同 chunk reasoning/text/tools 并存 | P-4.9；不再由互斥分支丢弃文本 |
| 8 | 保留 OpenAI→Gemini 严格终态映射 | `NormalizeOpenAIFinishReasonsForGemini*`；非流式先 TrimSpace，未知报错，length/content_filter 分别为 MAX_TOKENS/SAFETY |

### §9.2（请求严格性）

| 原表条件 | 裁定 | 落点 |
| --- | --- | --- |
| 未知 content block | 保留显式报错 | P-4.2 的 default |
| Chat image 缺 source | 保留显式报错 | P-4.20，消除 nil 解引用 |
| Responses image 缺 source | 保留上游无 panic 的保护路径 | `claudeSourceURL` 原有 nil 守卫；本条不扩为 Responses 方向的新契约 |
| image source.type | 保留 base64/url 分派及非法值报错 | P-4.20 |
| 非 assistant thinking | 保留跳过 | P-4.2 |
| tool_use 缺 id/name | 保留显式报错 | P-4.21；tool_result 同族角色、ID 与名字解析校验见 P-4.22 |
| input_schema 归一 | 保留 JSON-object/type 严格语义 | P-4.4，RawMessage 保序 |
| 媒体分派 | 保留 text/image/pdf 分派及不可表示值报错 | P-4.5 |

### §9.2.1（Claude→OpenAI 响应）

| 项 | 裁定 | 落点 |
| --- | --- | --- |
| 1 | 未知事件报错 | `validateClaudeStreamEventForOpenAI` 的事件白名单 |
| 2 | 未知块报错 | 同校验器 content_block_start 分支；非流式 `ValidateClaudeResponseForOpenAI` |
| 3 | 未知 delta 报错 | 同校验器 delta 白名单 |
| 4 | tool_use 缺 id/name 报错 | 流式与非流式校验器；Claude handler 与 AWS converse 生产接线 |
| 5 | 缺 partial_json 报错，facade 不 panic | 生产入口校验；P-4.6 的无状态 facade 返回 nil，生产不使用该 facade |
| 6 | 缺 content_block 报错 | 流式入口校验 |
| 7 | text_delta 缺 text 报错 | 流式入口校验 |
| 8 | redacted_thinking 不可表示时拒绝 | 流式与非流式校验器 |
| 9 | signature_delta 不产出文本 | P-4.7；不向客户端注入换行 |

合法 hosted 工具块的 6 类继续放行，由 relaykit 状态机处理；citations_delta 继续放行（D3-2）。

### §9.2.3（Gemini→OpenAI 响应）

| 项 | 裁定 | 落点 |
| --- | --- | --- |
| 1 | nil 响应报错 | 宿主 `response_strict.go`；P-4.8 保护 facade |
| 2 | 未知 finishReason 报错 | 宿主响应校验器，禁止默认为 content_filter |
| 3 | 多字段/混排/不可表示 part 报错 | `validateGeminiResponsePartForOpenAI` |
| 4 | inlineData 缺 MIME/data 报错 | 同校验器 |
| 5a | 非流式非 image MIME 拒绝 | 不采用可读文本降级 |
| 5b | 流式非 image MIME 拒绝 | 不采用静默丢弃 |
| 6 | functionCall 缺 name 报错 | 宿主响应校验器 |
| 7 | arguments 非 object/编码失败报错 | 宿主响应校验器 |
| 8 | 保留确定性合成 ID | `assignGeminiResponseToolCallIDs`；显式 ID 保持，跨 chunk ordinal 继续累计 |

## 第 17 项：§9.2.2

| 项 | 裁定 | 映射 |
| --- | --- | --- |
| a | 保留未知值报错 | 不透传非法 finish_reason |
| b | 保留空串正常结束 | 空串归一 end_turn，relaykit 下发 stop |
| c | 保留空白与大小写归一 | TrimSpace + ToLower |
| d | 保留上下文窗口耗尽 | model_context_window_exceeded 下发 length |
| e | 保留可续跑轮次语义 | pause_turn 下发 stop，不采用 length |
| f | 两侧一致 | end_turn/stop_sequence/max_tokens/tool_use/refusal |

落点：`StopReasonClaude2OpenAIStrict` 与 `NormalizeClaudeStopReasonForOpenAI`。
非流式空串不再被前置早退跳过；归一化响应使用浅拷贝。

## 第 18 项：Gemini 双向请求

| §9.2.4 项 | 裁定 | 落点 |
| --- | --- | --- |
| 1 | nil request/info 报错 | 宿主 shim，kit nil request 守卫 |
| 2 | 未知 role 报错，合法 role 去空白 | 宿主 guard + P-4.26 |
| 3 | 多字段/混排/不可表示元数据报错 | `validateGeminiRequestPartForOpenAI`；thoughtSignature 沿用当前基线可丢弃的元数据语义，不拒绝合法 gemini-cli 回传 |
| 4 | 重复显式 functionCall ID 报错 | guard + `prepareGeminiRequestForOpenAI` |
| 5 | functionCall 缺 name 报错 | guard；response 有已匹配 ID 时允许回填 name，无 ID 时按非空 name 匹配 |
| 6 | 未知/已消费调用或 name 不匹配报错 | pending 历史配对；禁止生成未对应调用的伪 ID |
| 7 | 不可表示生成字段与非 object schema 报错 | guard；P-4.26 映射合法 ResponseFormat |
| 8 | topK/stop/candidateCount 越界报错 | guard，禁止截断 |
| 9 | server-side tool/声明解析失败/缺 name 报错 | guard 与 toolconv |
| 10 | systemInstruction role/part 校验 | guard；保留 gemini-cli 的 role=user 合法形态 |

归一化复制 request/contents/parts 及被改写的 functionCall/functionResponse，不修改输入对象。
空 ID 生成时避开显式调用 ID；缺省 arguments 为 `{}`，字符串参数必须表示 object。

| §9.2.5 项 | 裁定 | 落点 |
| --- | --- | --- |
| 1 | stop 超过 5 条报错 | `ValidateOpenAIRequestForGeminiConversion` |
| 2 | 不支持 tools.type 报错 | guard；合法 type/name 去空白由 P-4.28 贯穿 toolconv |
| 3 | 函数声明缺 name 报错 | guard + P-4.25/P-4.28 |
| 4 | 重名函数声明报错 | guard |
| 5 | parameters 非 object 报错 | guard |
| 6 | system 非 text part 报错 | guard；P-4.25 归一 role |
| 7 | 无法解析 tool response 名字报错 | guard；P-4.25 归一 ID/name |
| 8 | tool response 非 text part 报错 | guard |
| 9 | 未知 message.role 报错 | guard；合法角色去空白 |
| 10 | 非 function tool call/缺 name 报错 | guard；P-4.25 |
| 11 | 保留无文件源/非法 MIME 报错 | 复核发现 nil file source 实际仍静默 continue，已改为 error；不沿用设计表的“完全一致”断言 |

采样/惩罚参数、reasoning 历史、markdown 图片后文本由 P-4.27 补齐。
旧请求测试改走 guard + `service.ConvertRequest`，不再钉已无生产调用的旧 Gemini 转换主体。

## 其他裁定与边界

- 第 3 项：4 个专有 ErrorCode 与 2 个错误判定函数已在 relaykit/types，沿用阶段 1 结果。
- 第 7 项：hosted 工具继续使用 relaykit/toolconv，不复制第二套桥接。
- 第 8 项：custom tool bridge 继续留在 service/openaicompat，禁用时 fail-closed。
- 阶段 4 用量验收：新增 `relaykit/relayconvert/internal/shared/claude/usage_test.go`，
  钉住 `UsageFromOpenAI` 在 `UsageSemantic=anthropic` 时不扣减缓存读写、
  在 OpenAI 口径时按基线扣减。
- D3-1：采用 relaykit dense tool index，非 tool 块不占工具编号。
- D3-2：采用 citations_delta 转 annotations 的能力增益。
- D3-3：hosted 块非 input_json_delta 的行为差异按 §7.1 保持已知边缘差异，不追加补丁。
- usage-only 帧立即下发 usage，但不伪造 choice 结束；Finalize 不重复发送。宿主 think-tag flush 仍用于排空文本缓冲，不能删除。
- 工具参数完整性在状态机 finishChoice 检查累积值，宿主不逐帧判断完整 JSON，避免误拒最后一个参数片段。
- 非流式 OpenAI→Claude 额外保留 multipart text-only、tool id/name/arguments 严格校验，接在 `service.ConvertResponse`。
- 本批未重录 golden；阶段 4 批 2 的既有差异说明仍有效。

## 复核修正（5 项，均已复现后修复）

批 3 提交后由独立只读评审报回 5 项边界问题（P1 × 2、P2 × 3），逐条复现并修复：

1. P1：oai→gemini 的调用侧 ID TrimSpace 后，结果侧 `functionResponse.ID` 仍用
   原串编码，" call_1 " 两侧归一不一致、历史无法按 ID 配对。修复：结果侧同样
   TrimSpace 后再编码（P-4.25），`TestConvertOpenAI2GeminiTrimsWhitespaceRoleNameAndToolID`
   增加 `FunctionResponse.ID == "call_1"` 断言。
2. P1：gemini→oai 的显式空 thought part（`{thought:true,text:""}`）被静默跳过，
   丢失空 `reasoning_content` 回传语义。修复：恢复基线 `reasoningSeen` 逻辑
   （P-4.26），含显式空文本的 thought 也写回空 reasoning_content；
   `TestGeminiRequestConversionPreservesExplicitEmptyThought`。
3. P2：oai→gemini 的 tool 消息 `name:""` 显式非 nil 时转换器不回填调用名，
   与 guard 的放行口径不一致、产物留下空 `functionResponse.name`。修复：
   TrimSpace 后为空即回填 `toolCallIDs`（P-4.25）；`TestGeminiAdaptorBackfillsEmptyToolResponseName`。
4. P2：gemini→oai 的 `responseJsonSchema:null` 被按「非空字节」进入 schema
   分支，覆盖 `json_object` 并产出 `schema:null`。修复：与宿主 guard 同判据，
   空字节与显式 null 视为未启用（P-4.26）；`TestGeminiRequestConversionNullSchemaKeepsJsonObject`。
5. P2：`functionResponse.ID` 为 `null`/`""` 被当成非空 ID 报未知调用，数字等
   非字符串类型被静默改写为字符串。修复：解码区分——空/缺省/null 视为未提供
   并按名配对，合法 JSON 字符串按值返回，其他类型报 `must be a string`
   （`normalizeGeminiFunctionResponseID` 改为返回 error）；
   `TestGeminiRequestConversionFunctionResponseIDDecoding`（null/"" 按名回退、
   数字 7 拒绝）。

复核修正后重跑：`GOWORK=off go test -C relaykit ./... -count=1` 11 包 ok、
`GOWORK=off go test -p 2 ./service ./relay/channel/gemini -count=1` exit 0。
其余 host 包未受本轮修复触及（上一轮全量 70 包 ok）。

## 验证记录

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `GOWORK=off go test -p 2 ./... -count=1` | 0 | 宿主全部测试包 ok（恢复意外截断的旧测试后重跑） |
| `GOWORK=off go test -C relaykit ./... -count=1` | 0 | relaykit 11 个测试包 ok，含 golden、边界门禁与新增 usage 用例 |
| `GOWORK=off go vet ./service ./relay/channel/{claude,gemini,aws,vertex}` | 0 | 无诊断 |
| `python3 -I scripts/relaykit-citation-check.py --ref 789c97019` | 0 | relaykit 87/87、宿主 152/152、upstream 47/47、sha 47/47、裸引用 67/67（3 条 unresolved 为门禁自述口径） |
| `python3 -I scripts/relaykit-gate-selfcheck.py` | 0 | 22 处自述计数一致 |
| `KIT_REF=789c97019 scripts/relaykit-dto-compat.sh --strict` | 0 | `fieldSet=33 tag=5 type=7 embed=0 order=4 sig=12 equiv=20` |
| `python3 -I scripts/relaykit-doc-structure-check.py` | 0 | 0 个结构问题 |
| `python3 -I scripts/relaykit-c-symbols-check.py` | 0 | C 行 8/8、符号 10/10、锚点 17/17 |

未验证真实渠道、未执行生产变更；MySQL/PG DSN 未配置，不能据此宣称三库验收。

## 后续阶段

阶段 5 核验分派/门控与空模式配置语义；阶段 6 删除两个无生产调用的旧请求主体，将本地 golden 独有矩阵并入 relaykit。阶段 7 重钉上游按 §7.1 D1 不在本实施范围。
