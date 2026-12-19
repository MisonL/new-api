# relaykit 本地改动记录（LOCAL_PATCHES）

上游锚点见同目录 `VERSION`（钉点 `789c970199ea527e6a26e071915f4a4cd2c64178`，2026-09-28）。

本文件回答「我们改了什么」，`VERSION` 只回答「上游是哪天」。跟进上游时的用法：

1. 先按本文件定位会冲突的 hunk（每条给出落点与改动内容，不给「大概改了某个文件」）。
2. 再跑 `scripts/relaykit-citation-check.py --ref <新锚点>`（行号）与
   `KIT_REF=<新锚点> scripts/relaykit-dto-compat.sh --strict`（结构）复核。
3. 状态列只有「已落地」是本文件的断言范围；「计划中」的行来自设计稿
   `docs/superpowers/specs/2026-09-30-relaykit-migration-design.md` 的改动清单，
   落地时把状态改为「已落地」并补上真实落点与改动内容。

## 一、已落地的 relaykit 源码改动

差异清单（与钉点的机械对比，`diff -rq` 口径；只保留 `relaykit` 一侧的路径，
`Only in` 行按目录分组）：

```
Only in relaykit: LOCAL_PATCHES.md
Only in relaykit: VERSION
Only in relaykit/dto: channel_health.go
Only in relaykit/dto: channel_routing.go
Files relaykit/dto/channel_settings.go and relaykit/dto/channel_settings.go differ
Only in relaykit/dto: channel_settings_encrypted_replay_observation_test.go
Only in relaykit/dto: channel_settings_max_prompt_tokens_test.go
Only in relaykit/dto: channel_settings_opaque_replay_test.go
Only in relaykit/dto: channel_type_codes.go
Files relaykit/dto/claude.go and relaykit/dto/claude.go differ
Only in relaykit/dto: claude_test.go
Only in relaykit/dto: clear_tool_calls_test.go
Files relaykit/dto/gemini.go and relaykit/dto/gemini.go differ
Only in relaykit/dto: gemini_tools_malformed_test.go
Only in relaykit/dto: header_policy.go
Only in relaykit/dto: header_profile.go
Only in relaykit/dto: header_profile_test.go
Only in relaykit/dto: header_profile_version.go
Only in relaykit/dto: json_extra_fields.go
Files relaykit/dto/notify.go and relaykit/dto/notify.go differ
Files relaykit/dto/openai_image.go and relaykit/dto/openai_image.go differ
Only in relaykit/dto: openai_message_test.go
Files relaykit/dto/openai_request.go and relaykit/dto/openai_request.go differ
Only in relaykit/dto: openai_request_compaction_test.go
Only in relaykit/dto: openai_request_strict_test.go
Files relaykit/dto/openai_request_zero_value_test.go and relaykit/dto/openai_request_zero_value_test.go differ
Files relaykit/dto/openai_response.go and relaykit/dto/openai_response.go differ
Only in relaykit/dto: openai_response_test.go
Files relaykit/dto/openai_responses_compaction_request.go and relaykit/dto/openai_responses_compaction_request.go differ
Only in relaykit/dto: openai_responses_token_count_test.go
Files relaykit/dto/realtime.go and relaykit/dto/realtime.go differ
Only in relaykit/dto: responses_input_token_meta.go
Only in relaykit/dto: responses_routing.go
Only in relaykit/dto: responses_tools.go
Only in relaykit/dto: responses_tools_test.go
Only in relaykit/dto: tool_name.go
Only in relaykit/dto: tool_name_test.go
Files relaykit/dto/user_settings.go and relaykit/dto/user_settings.go differ
Files relaykit/relayconvert/convmeta/options.go and relaykit/relayconvert/convmeta/options.go differ
Only in relaykit/relayconvert: gemini_usage_test.go
Files relaykit/relayconvert/golden_test.go and relaykit/relayconvert/golden_test.go differ
Only in relaykit/relayconvert/internal/claude_messages: request_strict_test.go
Only in relaykit/relayconvert/internal/claude_messages: think_tags.go
Only in relaykit/relayconvert/internal/claude_messages: thinking_blocks_test.go
Files relaykit/relayconvert/internal/claude_messages/to_oai_chat_req.go and relaykit/relayconvert/internal/claude_messages/to_oai_chat_req.go differ
Files relaykit/relayconvert/internal/claude_messages/to_oai_chat_resp.go and relaykit/relayconvert/internal/claude_messages/to_oai_chat_resp.go differ
Files relaykit/relayconvert/internal/claude_messages/to_oai_responses_req.go and relaykit/relayconvert/internal/claude_messages/to_oai_responses_req.go differ
Only in relaykit/relayconvert/internal/claude_messages: tool_use_arguments_test.go
Only in relaykit/relayconvert/internal/gemini_chat: response_strictness_test.go
Files relaykit/relayconvert/internal/gemini_chat/to_oai_chat_req.go and relaykit/relayconvert/internal/gemini_chat/to_oai_chat_req.go differ
Only in relaykit/relayconvert/internal/gemini_chat: to_oai_chat_req_media.go
Files relaykit/relayconvert/internal/gemini_chat/to_oai_chat_resp.go and relaykit/relayconvert/internal/gemini_chat/to_oai_chat_resp.go differ
Files relaykit/relayconvert/internal/media/media.go and relaykit/relayconvert/internal/media/media.go differ
Only in relaykit/relayconvert/internal/oai_chat: gemini_stream_strict_test.go
Only in relaykit/relayconvert/internal/oai_chat: think_tags_resp.go
Files relaykit/relayconvert/internal/oai_chat/to_claude_messages_req.go and relaykit/relayconvert/internal/oai_chat/to_claude_messages_req.go differ
Only in relaykit/relayconvert/internal/oai_chat: to_claude_messages_req_branches_test.go
Only in relaykit/relayconvert/internal/oai_chat: to_claude_messages_req_media.go
Only in relaykit/relayconvert/internal/oai_chat: to_claude_messages_req_strict.go
Only in relaykit/relayconvert/internal/oai_chat: to_claude_messages_req_strict_test.go
Files relaykit/relayconvert/internal/oai_chat/to_claude_messages_req_test.go and relaykit/relayconvert/internal/oai_chat/to_claude_messages_req_test.go differ
Files relaykit/relayconvert/internal/oai_chat/to_claude_messages_resp.go and relaykit/relayconvert/internal/oai_chat/to_claude_messages_resp.go differ
Only in relaykit/relayconvert/internal/oai_chat: to_claude_messages_resp_gate_test.go
Files relaykit/relayconvert/internal/oai_chat/to_claude_messages_resp_test.go and relaykit/relayconvert/internal/oai_chat/to_claude_messages_resp_test.go differ
Files relaykit/relayconvert/internal/oai_chat/to_gemini_chat_req.go and relaykit/relayconvert/internal/oai_chat/to_gemini_chat_req.go differ
Only in relaykit/relayconvert/internal/oai_chat: to_gemini_chat_req_test.go
Files relaykit/relayconvert/internal/oai_chat/to_gemini_chat_resp.go and relaykit/relayconvert/internal/oai_chat/to_gemini_chat_resp.go differ
Only in relaykit/relayconvert/internal/oai_chat: to_gemini_chat_resp_media.go
Files relaykit/relayconvert/internal/oai_responses/to_claude_messages_req.go and relaykit/relayconvert/internal/oai_responses/to_claude_messages_req.go differ
Only in relaykit/relayconvert/internal/shared/claude: media.go
Files relaykit/relayconvert/internal/shared/claude/schema.go and relaykit/relayconvert/internal/shared/claude/schema.go differ
Only in relaykit/relayconvert/internal/shared/claude: usage_test.go
Only in relaykit/relayconvert/internal/toolconv: claude_attach_strict_test.go
Only in relaykit/relayconvert/internal/toolconv: claude_attach_websearch_test.go
Files relaykit/relayconvert/internal/toolconv/decode.go and relaykit/relayconvert/internal/toolconv/decode.go differ
Files relaykit/relayconvert/internal/toolconv/encode.go and relaykit/relayconvert/internal/toolconv/encode.go differ
Only in relaykit/relayconvert/internal/toolconv: gemini_attach_strict_test.go
Only in relaykit/relayconvert/internal/toolconv: strict_declarations_test.go
Files relaykit/relayconvert/kitutil/json.go and relaykit/relayconvert/kitutil/json.go differ
Files relaykit/relayconvert/kitutil/mask.go and relaykit/relayconvert/kitutil/mask.go differ
Files relaykit/relayconvert/request_registry_test.go and relaykit/relayconvert/request_registry_test.go differ
Files relaykit/relayconvert/response_registry.go and relaykit/relayconvert/response_registry.go differ
Files relaykit/relayconvert/testdata/golden/request/openai_to_claude.golden.json and relaykit/relayconvert/testdata/golden/request/openai_to_claude.golden.json differ
Only in relaykit/relayconvert/testdata/golden/response: openai_to_claude_deepseek.golden.json
Only in relaykit/relayconvert/testdata/golden/response: openai_to_claude_reasoning_suppressed.golden.json
Files relaykit/relayconvert/testdata/golden/stream/claude_to_openai.golden.json and relaykit/relayconvert/testdata/golden/stream/claude_to_openai.golden.json differ
Files relaykit/relayconvert/testdata/golden/stream/claude_to_openai_responses.golden.json and relaykit/relayconvert/testdata/golden/stream/claude_to_openai_responses.golden.json differ
Files relaykit/relayconvert/testdata/golden/stream/gemini_to_openai.golden.json and relaykit/relayconvert/testdata/golden/stream/gemini_to_openai.golden.json differ
Files relaykit/relayconvert/testdata/golden/stream/gemini_to_openai_responses.golden.json and relaykit/relayconvert/testdata/golden/stream/gemini_to_openai_responses.golden.json differ
Files relaykit/relayconvert/testdata/golden/stream/openai_responses_to_claude.golden.json and relaykit/relayconvert/testdata/golden/stream/openai_responses_to_claude.golden.json differ
Files relaykit/relayconvert/testdata/golden/stream/openai_responses_to_gemini.golden.json and relaykit/relayconvert/testdata/golden/stream/openai_responses_to_gemini.golden.json differ
Files relaykit/relayconvert/testdata/golden/stream/openai_responses_to_openai.golden.json and relaykit/relayconvert/testdata/golden/stream/openai_responses_to_openai.golden.json differ
Files relaykit/relayconvert/testdata/golden/stream/openai_to_claude.golden.json and relaykit/relayconvert/testdata/golden/stream/openai_to_claude.golden.json differ
Only in relaykit/relayconvert/testdata/golden/stream: openai_to_claude_deepseek.golden.json
Only in relaykit/relayconvert/testdata/golden/stream: openai_to_claude_reasoning_suppressed.golden.json
Files relaykit/relayconvert/testdata/golden/stream/openai_to_gemini.golden.json and relaykit/relayconvert/testdata/golden/stream/openai_to_gemini.golden.json differ
Files relaykit/relayconvert/testdata/golden/stream/openai_to_openai_responses.golden.json and relaykit/relayconvert/testdata/golden/stream/openai_to_openai_responses.golden.json differ
Only in relaykit/types: claude_error_code_test.go
Files relaykit/types/error.go and relaykit/types/error.go differ
Only in relaykit/types: error_test.go
Only in relaykit/types: error_type_vocabulary_test.go
```

计数口径（采样提交 `8590104f8`）：新增 56 个文件（根目录 2 + `dto` 25 +
`relayconvert` 26 + `types` 3）、改动 45 个文件；机械对比输出 101 行。
`dto` 的 25 个新增文件里，10 个是宿主 `dto/` 平移过来的本地独有协议文件、
1 个是新写的 `channel_type_codes.go`、14 个是平移过来的本地测试。
`relayconvert` 的 26 个新增文件是阶段 4/6 的转换补丁与验收用例（见第四节）：
`claude_messages/think_tags.go`、`claude_messages/thinking_blocks_test.go`、
`claude_messages/request_strict_test.go`、`gemini_chat/to_oai_chat_req_media.go`、
`oai_chat/think_tags_resp.go`、`oai_chat/to_claude_messages_req_media.go`、
`oai_chat/to_claude_messages_resp_gate_test.go`、`oai_chat/gemini_stream_strict_test.go`、
`oai_chat/to_gemini_chat_resp_media.go`、`shared/claude/media.go`、
`shared/claude/usage_test.go`（§7.1 的 `UsageSemantic=anthropic` 不减法验收）；
阶段 6 新增 `oai_chat/to_claude_messages_req_strict.go`（P-4.29 助手）、
`oai_chat/to_claude_messages_req_strict_test.go`、
`toolconv/claude_attach_strict_test.go`（P-4.31/P-4.32 用例）与
`testdata/golden/{response,stream}/openai_to_claude_{deepseek,reasoning_suppressed}.golden.json`
四个门控快照（`golden_test.go` 的 `TestGoldenClaudeReasoningGate`）；
阶段 6 评审新增 `oai_chat/to_gemini_chat_req_test.go` 与
`toolconv/gemini_attach_strict_test.go`（P-4.34–P-4.38 用例）；
Claude 方向与测试有效性复评新增 `oai_chat/to_claude_messages_req_branches_test.go`
（P-4.29 严格分支表）与 `toolconv/claude_attach_websearch_test.go`（P-4.39 用例）；
全维度评审新增 `relayconvert/gemini_usage_test.go`、
`internal/claude_messages/tool_use_arguments_test.go`、
`internal/gemini_chat/response_strictness_test.go`、
`internal/toolconv/strict_declarations_test.go`（P-4.41 用例）。
`kitutil/json.go`、`kitutil/mask.go`、`types/error.go` 属阶段 1 的既有分叉。

已分叉但非新增的文件同样要在本台账登记，否则跟进上游时定位不到冲突 hunk：

- `relaykit/dto/openai_request_zero_value_test.go`：钉点已有同名文件，本地改为走宿主
  `common.Marshal`/`common.Unmarshal` 跑显式零值往返（P-4.41 用例；该文件是宿主
  `dto` 迁入时一并改写的测试，判定条件从标准库 codec 换成宿主 codec）。
- `relaykit/relayconvert/testdata/golden/stream/` 下 10 个流式快照
  （`claude_to_openai`、`claude_to_openai_responses`、`gemini_to_openai`、
  `gemini_to_openai_responses`、`openai_responses_to_claude`、
  `openai_responses_to_gemini`、`openai_responses_to_openai`、
  `openai_to_claude`、`openai_to_gemini`、`openai_to_openai_responses`）：
  `fd9007f14`（P-4.41）用 `-update` 重录。逐份 diff 钉点的实际差异：
  **10 份都删掉了顶层 `usage` 键**（比较器 `golden_test.go` 的
  `checkStreamEventsGolden` 只读 `events`，顶层键从不参与比较，重录器也只写
  `{"events": …}`，该键是历史遗留）；`events` 内容里**只有
  `gemini_to_openai` 一份变了**（首帧 `usage` 由全 0 对象变为 `null`，即
  去掉 Gemini 方向凭空捏造的 usage），其余 9 份的 `events` 子树逐字节相同
  （文件整体不相同——10 份都少了顶层 `usage` 键）。
  跟进上游重录时只比对 `events`，顶层键的有无不影响判定。

### P-1.1 `relaykit/relayconvert/kitutil/mask.go`：脱敏实现替换为本地加强版

- 状态：已落地（阶段 1）
- 上游形态：131 行，4 个正则（`maskURLPattern`、`maskDomainPattern`、`maskIPPattern`、
  `maskApiKeyPattern`），无 IPv6、无命名凭据键、无 JSON 引号键、无 Responses 事件名豁免。
- 本地形态：整文件替换为宿主 `common/str.go` 的原实现，宿主侧改为
  `common.MaskSensitiveInfo` 一行转发。新增/改变的代码块：
  - 正则集合新增 `maskIPv6Pattern`、`maskAuthTokenPattern`、`maskSensitiveHeaderPattern`、
    `maskStandaloneKeyPattern`、`maskNamedSecretPattern`、`maskJSONCredentialPattern`、
    `maskStandaloneProviderKeyPattern`；`maskApiKeyPattern` 由单行形式换为带引号与
    `[:=]` 两侧宽匹配的形式。
  - 新增 `protectedResponsesEventNames`（31 个 `response.*` 事件名）与 `isAuthSchemeProseWord`。
  - `maskHostForURL` 新增 `net.ParseIP` 判定与 `[***]` 分支；调用方改用 `u.Hostname()`
    并在保留端口时拼 `:<port>`。
  - `MaskSensitiveInfo` 的执行顺序改为：认证串 -> 独立 key -> 敏感头 -> 命名密钥 ->
    JSON 凭据键 -> 供应商裸 key -> URL -> 裸域名 -> IPv6 -> IPv4 -> api_key。
  - URL query 打码前对键名 `sort.Strings`，输出稳定。
- 验证：`common` 包脱敏用例（`TestMaskSensitiveInfo*`、`TestMaskURLCredentials*`）与
  `relaykit/types` 的 3 个迁入用例全绿。

### P-1.2 `relaykit/relayconvert/kitutil/json.go`：新增 `UnmarshalWithNumber`

- 状态：已落地（阶段 1）
- 上游形态：`Codec` 接口无 UseNumber 能力，`kitutil` 无等价导出。
- 本地改动：新增函数，直接用 `encoding/json` 的 `Decoder.UseNumber()`，不走 `codec`：

  ```go
  func UnmarshalWithNumber(data []byte, v any) error
  ```

- 原因：`relaykit/types` 的 `sanitizeErrorMetadata` 需要保留大整数（`json.Number`），
  而宿主原实现是 `common.UnmarshalWithNumber`；`types` 迁入后不得 import 宿主包
  （`relayconvert/boundary_test.go` 是硬门禁）。
- 与 12.0.4 的「3 个 `kitutil` 未提供符号」同源，阶段 2 迁 `dto` 时还会用到
  `JsonDelim`/`NewJsonDecoderUseNumber`/`DecodeJsonFromDecoder`。

### P-1.3 `relaykit/types/error.go`：以本地加固版为基线，而非上游版

- 状态：已落地（阶段 1）
- 规模：755 行（上游钉点 417 行）。本地文件是上游声明集合的超集
  （机械比对结论：上游独有 0 个、本地独有 21 个），故合并方向是
  「本地文件 + `common.*` 改 `kitutil.*`」，逐项替换为：
  `common.MaskSensitiveInfo` -> `kitutil.MaskSensitiveInfo`（10 处）、
  `common.UnmarshalWithNumber` -> `kitutil.UnmarshalWithNumber`（1 处）、
  `common.Marshal` -> `kitutil.Marshal`（1 处）、
  `common.GetPointer` -> `kitutil.GetPointer`（1 处）、
  `common.DebugEnabled` -> `kitutil.Debug.Load()`（1 处）。
- 上游没有、本文件带进来的内容（重钉时这些块上游可能已有新实现，逐个核）：
  - 新增方法：`(*OpenAIError).HasContent`、`(ClaudeError).HasContent`。
  - 新增函数：`IsOpenAIRequestParameterError`、`StandardErrorTypeForStatus`、
    `StandardErrorTypeName`、`standardErrorType`、`StandardizeErrorType`、
    `UpstreamHTTPStatusErrorCode`、`UpstreamHTTPStatusErrorMessage`、
    `IsUpstreamTransportInterruptedError`、`ErrOptionWithErrorCode`、
    `errorMessage`、`safeErrorMessage`、`safeError`、`sanitizeOpenAIError`、
    `sanitizeErrorMetadata`、`sanitizeErrorValue`。
  - 新增常量：`ErrorCodeChannelConcurrencyExceeded`、`ErrorCodeChannelConcurrencyUnavailable`、
    `ErrorCodeUpstreamRequestTooLarge`、`ErrorCodeUpstreamTransportInterrupted`
    （即改动清单第 8 行），以及 `standardErrorType*` 私有词表与 `standardErrorTypes` 集合。
  - `NewAPIError` 结构新增字段：`cause error`、`OriginalStatusCode int`、`RetryAfterSeconds int`。
  - 与上游行为不同的既有函数（上游有、本地语义更严，改动点如下）：
    - `Unwrap`：`cause` 优先于 `Err`。
    - `Error()`：返回前脱敏（上游返回 `e.Err.Error()` 原文）。
    - `MaskSensitiveError()`：无 `ErrorCodeCountTokenFailed` 例外（上游有该例外，
      钉点之后引入，本仓库不采用）。
    - `SetMessage()`：经 `safeError` 脱敏（上游直接 `errors.New(message)`）。
    - `ToOpenAIError()`：nil 接收者回退、`default` 分支用 `standardErrorType` 而非内部
      errorType、`sanitizeOpenAIError` 调用、`Message` 两级回退（上游无）。
    - `ToClaudeError()`：`Code` 为 nil 时 `<nil>` 字面量回退到内部码（上游直接把
      `fmt.Sprintf("%v", Code)` 写进 `Type`）。
    - `NewError`/`NewOpenAIError`/`InitOpenAIError`/`NewErrorWithStatusCode`：
      `errors.As` 带 nil 判定、`Err: safeError(err)` 与 `cause:`、`Type` 走
      `standardErrorType`（上游 `Type: string(errorCode)`）。
    - `WithOpenAIError`/`WithClaudeError`：入口先 `sanitizeOpenAIError` /
      `MaskSensitiveInfo`（上游不脱敏）。
    - `IsChannelError`：两个并发码归入 channel 类（上游只按 `channel:` 前缀）。
    - `ErrOptionWithHideErrMsg`：`kitutil.Debug.Load()` 门控 + 打印脱敏后的原始错误
      （上游无条件打印 `e.Err` 原文）。
- 同批迁入 `relaykit/types/` 的测试（3 个文件，仅把 `common.RawMessage`/`common.Marshal`
  改为 `json.RawMessage`/`kitutil.Marshal`）：`error_test.go`、
  `error_type_vocabulary_test.go`、`claude_error_code_test.go`。

### P-1.4 宿主侧接线（不改 relaykit 源码，但改变 relaykit 的运行语义）

- 状态：已落地（阶段 1）
- `common/json.go`：新增 `hostJSONCodec` 与 `init()` 里的 `kitutil.SetCodec(hostJSONCodec{})`。
  上游同名接线的 codec 是标准库 `encoding/json`；本地 codec 转发到宿主
  `common.{Marshal,Unmarshal,DecodeJson,ValidJson}`，即 `encoding/json/v2` 加
  `AllowInvalidUTF8`/`MatchCaseInsensitiveNames`/`AllowDuplicateNames` 的 v1 兼容语义。
  放 `init()` 而非 `main()`，使测试与生产用同一引擎。
- `main.go`：`kitutil.SetLogging(common.SysLog, func(m string){ logger.LogError(nil, m) })`、
  `kitutil.SetSystemErrorLogging(common.SysError)`、`kitutil.Debug.Store(common.DebugEnabled)`。
- `constant/endpoint_type.go`、`constant/finish_reason.go`：照抄上游别名转发
  （前者类型别名 + 常量别名并新增 `EndpointTypeOpenAIAlphaSearch`，后者变量别名）。
  除此之外宿主包不做别名转发，`types` 的 6 个迁出文件按上游做法直接改 import
  （本次改写 269 个宿主文件：259 个纯迁出符号、10 个同时用到保留符号的文件拆成
  `hosttypes` + `relaykit/types` 两个 import；纯迁出里有 2 个是单行
  `import "…/relaykit/types"` 写法：`dto/realtime.go`、
  `relay/channel/openai/relay_responses_compact_error.go`；`relay/relay_task.go`
  的保留符号引用仅在注释里，已回退为单 import，计入纯迁出一档）。

## 二、阶段 2 落地的 `relaykit/dto` 分叉

合并方向是「以钉点的 `relaykit/dto` 为底，回植本地独有内容」，与阶段 1 的
`types/error.go` 同法。逐文件核对（口径：`grep -E '^type |^func '` 的符号集合 +
共有结构体的字段名集合，脚本化对比）：

- 类型：钉点 156 → 本地 195，钉点独有 0 个。
- 函数/方法名：钉点 142 → 本地 295，钉点独有 0 个。
- 包级常量名：钉点 79 → 本地 185，钉点独有 0 个（`go/ast` 统计非测试文件包级
  `const` 名；2026-12-19 复核重跑，原写 62→164 只有剔除两侧 `realtime.go`、
  `notify.go` 才接近成立且仍差 1，超集结论不变）。
- 148 个共有结构体：钉点有、本地缺的字段 0 个。

即本地 `relaykit/dto` 是钉点 `relaykit/dto` 的符号超集，重钉时只需按下面
P-2.2–P-2.11 逐条把本地块往新版上贴，不需要反向找丢失的上游内容。

### P-2.1 `dto/openai_request.go`：presence 保真、严格解析、本地媒体与输入语义

- 状态：已落地（阶段 2，改动清单第 2 行与第 6 行）
- 规模：钉点 1265 行 → 本地 1737 行。
- 新增字段（均为钉点没有的本地字段）：
  - `StreamOptions`：`Extra json.RawMessage` + 未导出 presence 字段
    `includeUsageSet`、`includeObfuscationSet`、`includeUsageRaw`、`includeObfuscationRaw`。
  - `Reasoning`：`Extra` + `effortSet`、`summarySet`、`effortRaw`、`summaryRaw`。
  - `OpenAIResponsesRequest`：`Extra` + `effectiveToolsCache`、`effectiveToolsCacheSignature`、
    `effectiveToolsCacheErr`、`effectiveToolsCacheReady`（`EffectiveTools()` 的记忆化，改动清单第 7 行）。
  - `Message`：`ThinkingContent *string`（思考内容回传）。
  - `MessageFile`：`FileUrl`、`MimeType`。
  - `MediaInput`：`AudioData`、`AudioFormat`。
- 新增方法/函数：`StreamOptions.{Clone,UnmarshalJSON,MarshalJSON,HasIncludeUsageField,HasIncludeObfuscationField,RemoveIncludeUsage}`、
  `Reasoning.{Clone,UnmarshalJSON,MarshalJSON}`、`OpenAIResponsesRequest.{UnmarshalJSON,MarshalJSON,GetTokenCountMeta,HasCompactionTrigger}`、
  `ParseContentStrict`、`ParseToolCallsStrict`、`ResponsesInputHasCompactionTrigger`、
  `StringContent`（本地实现）、`GetReasoningContent`（三级回退）、`GetImageMedia`（string 形态 + `mimeType` 别名）、
  `GetFile`/`ToFileSource`（本地字段名兼容）、`ParseContent`/`ParseInput`（本地语义），
  以及私有助手 `mediaContentsString`、`mediaContentsStringFromAny`、`appendResponsesInputContent`、
  `parseResponsesMediaInput`、`responsesInputURLAndDetail`。
- 语义差异（钉点有同名符号但本地行为不同，重钉时必须逐处比对）：
  - `GeneralOpenAIRequest.GetTokenCountMeta()` 的 `MaxTokens` 取本地语义
    `int(r.GetMaxTokens())`，不采用上游「取 `max_completion_tokens` 与 `max_tokens` 最大值」，
    否则会放大预扣费（钉点之后上游版本若改成取大值，这里要显式保留本地写法）。
  - `OpenAIResponsesRequest.GetTokenCountMeta()` 走本地 `responsesInputTokenCountMeta` +
    `EffectiveTools()`，不使用上游实现。
  - `ParseInput`/`ParseContent` 的 file/video 分派与 URL/detail 提取按本地实现。
  - `ResponsesInputHasCompactionTrigger` 用标准库 `json.NewDecoder` + `UseNumber` 直接构造，
    不调宿主 `common.NewJsonDecoderUseNumber/JsonDelim/DecodeJsonFromDecoder`（边界门禁禁止），
    这是对 P-1.2 里「阶段 2 还要用到那 3 个符号」的收口：改为在 kit 内自给，未新增 `kitutil` 导出。

### P-2.2 `dto/openai_response.go`：compaction、tool_calls 清理与 Responses 响应侧扩展

- 状态：已落地（阶段 2）
- 规模：钉点 614 行 → 本地 713 行。
- 新增常量：`ResponsesOutputTypeCompaction`、`ResponsesOutputTypeCompactionSummary`、
  `ResponsesOutputTypeContextCompaction`、`BuildInToolWebSearchPreview2025_03_11`。
- 新增字段：`ChatCompletionsStreamResponseChoiceDelta.ThinkingContent`、
  `ToolCallResponse.Custom`、`IncompleteDetails.Reasoning`、
  `ResponsesOutput.{Namespace,Execution,Input,EncryptedContent}`、
  `ResponsesOutputContent.Refusal`、`ResponsesStreamResponse.{Error,CallId}`。
- 新增方法：`(*ChatCompletionsStreamResponse).ClearToolCallsAt`（`ClearToolCalls` 改为按 choice
  逐个调用，钉点版本是全量清理）、`(*Usage).GetOutputTokenDetails`、
  `(*OpenAIResponsesResponse).{HasImageGenerationCall,HasCompactionOutput,GetQuality,GetSize}`、
  `(*IncompleteDetails).EffectiveReason`。
- `IncompleteDetails.Reason` 的 tag 采用钉点形态（无 `omitempty`），`Reasoning` 为本地补充字段。

### P-2.3 `dto/claude.go`：thinking 块计入 token、document 块、未知工具类型不再静默跳过

- 状态：已落地（阶段 2）
- 规模：钉点 616 行 → 本地 688 行。
- `Tool.InputSchema` 由钉点的 `map[string]any` 改回本地 `json.RawMessage`，
  保留客户端 `input_schema` 的属性声明顺序（设计稿 12.0.8 的 12 处类型差异里唯一
  「不采用 relaykit 形态」的一处，即 dto-compat 基线 `type=7` 的由来）；
  钉点的 `Strict *bool` 一并保留。连带改动见 P-2.10。
- `GetTokenCountMeta`：system 与 messages 两处 content switch 各加 `case "document"`；
  messages switch 加 `case "thinking", "redacted_thinking"`，经新增助手
  `appendClaudeThinkingBlockTokenText`（取 `Thinking`/`Data`/`Signature`）计入 token；
  tools 循环改为直接 `string(t.InputSchema)`。
- `ProcessTools` 的 `default` 分支由钉点的「未知类型跳过」改为 `parseClaudeTool` +
  `isClaudeWebSearchTool`：无法识别的条目显式分流，不再静默丢弃。
- 新增 `(*ClaudeRequest).SearchToolNameByToolCallId`。

### P-2.4 `dto/gemini.go`：流式错误不被静默丢弃

- 状态：已落地（阶段 2）
- 规模：钉点 652 行 → 本地 664 行。
- 新增类型 `GeminiStreamError` 与字段 `GeminiChatResponse.Error`，并在
  `UnmarshalJSON` 的 aux 结构里加 `Error *GeminiStreamError json:"error,omitempty"` 后回写
  `r.Error = aux.Error`——不写这一行时自定义反序列化会静默丢掉错误体，属于本文件唯一
  必须与钉点 `UnmarshalJSON` 同步的位置。
- `GenerationConfig.IncludeThoughts` 采用钉点的 `*bool`（宿主合并前是 `bool`），
  宿主 7 处赋值点因此改为 `common.GetPointer(...)`，见 P-2.11。

### P-2.5 `dto/channel_settings.go`：以本地 1149 行版为基线重建

- 状态：已落地（阶段 2）
- 规模：宿主合并前 1149 行、钉点 680 行、合并后 1772 行。
- 本地独有（钉点没有）：Responses 能力注册表家族（`ResponsesChannelCapabilityRegistry`、
  `ResponsesChannelCapabilitySnapshot`、`ResponsesCapabilityObservation`、
  `ResponsesEncryptedReasoningReplayCapability`、`ResponsesEncryptedReplayObservation`、
  `ResponsesReasoningContextCapability`、`ResponsesToolCapabilityObservation`、
  `ResponsesToolCapabilityState`、`ResponsesRoutingChannelSkip`、`ResponsesUpstreamProfile` 等
  13 个类型 + 64 个函数/方法，其中 9 个是 `defaultSupports*Capability` 助手）、compact mode 家族
  （`ResponsesCompactMode`、`ResponsesCompactAutoFallbackDate`、
  `DefaultResponsesCompactSyntheticFallbackModel`）、`ChannelRequestBodyLimit`、
  `ChannelSettings.RepairToolHistory`、`ChannelOtherSettings` 的 23 个本地字段
  （`HeaderProfileStrategy`、`MaxPromptTokens`、`StripCodexEncryptedContext`、
  `AllowMissingCodexDynamicRequestHeaders`、`ResponsesUpstreamProfile` 等）。
- 钉点独有（本地合并前没有，整块拼入）：`ChannelSettings` 的 `TaskPluginKey`、
  `ResponsesWebSocketEnabled`、`TaskExtendPluginKeys`、`HTTPProtocol`、`HTTP2ConnectionShards`；
  `ChannelOtherSettings` 的 `DisableTaskPollingSleep`、`AdvancedCustom`、`OllamaOpenAIChat`、
  `ToolLossPolicy`；方法 `BindsTaskPlugin`、`TaskPluginBindings`、`ValidateHTTPTransport`、
  `ValidateToolLossPolicy`；以及 `AdvancedCustom` 整块（4 个类型
  `AdvancedCustomConfig`/`AdvancedCustomRoute`/`AdvancedCustomRouteAuth`/
  `advancedCustomPathModelState` + 27 个函数/方法，其中 4 个是上面那 4 个 TaskPlugin 与传输校验方法）。
- 合并结果是宿主版与钉点版两者的超集：钉点独有的 4 个类型 + 27 个函数、宿主独有的
  13 个类型 + 64 个函数，在合并后的文件里全部存在（脚本化符号集合比对）。
- 钉点文件里的 `constant.ChannelType*` 引用全部替换为本地常量（见 P-2.7）。

### P-2.6 `dto/openai_responses_compaction_request.go`：以本地 146 行版为基线

- 状态：已落地（阶段 2）
- 规模：钉点 50 行 → 本地 146 行。
- 本地独有：`UnmarshalJSON`/`MarshalJSON`（经 `collectUnknownJSONFields` 维护 `Extra`，
  见 P-2.8）、`ToResponsesRequest`、`clonePtr`、`IsStream(c *http.Request)`，以及
  `OpenAIResponsesCompactionRequest` 的 20 个钉点没有的字段（`Include`、`Conversation`、
  `ContextManagement`、`MaxOutputTokens`、`Stream`、`StreamOptions`、`Temperature`、
  `ToolChoice`、`TopP`、`Truncation`、`User`、`MaxToolCalls`、`Prompt`、`EnableThinking`、
  `Preset`、`Extra` 等）。
- 钉点独有：`PromptCacheOptions` 相关字段随钉点结构保留（共有字段声明顺序采用本地顺序，
  与钉点不同，见第五节 `order=1` 一条）。

### P-2.7 `dto/channel_type_codes.go`（新文件）：22 个渠道类型码

- 状态：已落地（阶段 2）
- 原因：钉点的 `channel_settings.go` 直接引用宿主 `constant.ChannelType*`，而
  `relayconvert/boundary_test.go` 禁止 kit 包 import 宿主 module。照 kit 的既有做法
  在 dto 内定义同值常量，避免为了一个引用放开边界。
- 内容：`OpenAI=1, Azure=3, OpenAIMax=6, OhMyGPT=7, Custom=8, AILS=9, AIProxy=10,
  API2GPT=12, AIGC2D=13, Ali=17, 360=19, OpenRouter=20, FastGPT=22, Perplexity=27,
  LingYiWanWu=31, Cloudflare=39, DeepSeek=43, VolcEngine=45, Xinference=47, Xai=48,
  Codex=57, Agnes=58`。
- 未收口：文件注释承诺「值与宿主 `constant.ChannelType*` 一致由宿主侧测试钉住」，
  宿主测试已落地（`dto/relaykit_channel_type_parity_test.go`），见第六节遗留项 L-2.1 的记录。

### P-2.8 从宿主平移进 `relaykit/dto` 的 10 个本地独有协议文件

- 状态：已落地（阶段 2）
- 文件：`channel_health.go`、`channel_routing.go`、`header_policy.go`、`header_profile.go`、
  `header_profile_version.go`、`json_extra_fields.go`、`responses_input_token_meta.go`、
  `responses_routing.go`、`responses_tools.go`、`tool_name.go`。
- 平移时的机械改写：`common.Marshal/Unmarshal/...` → `kitutil.*`；
  `common.RawMessage` → `json.RawMessage`。符号与语义均与宿主合并前一致，不做加工。
- `tool_name.go` 是工具名契约（native tool 身份识别）的唯一实现处，宿主侧不得再留副本。

### P-2.9 `dto/notify.go`、`realtime.go`、`user_settings.go`、`openai_image.go`：本地专有常量与字段

- 状态：已落地（阶段 2）
- `notify.go`：新增 `NotifyTypeGiftCode = "gift_code"`。
- `realtime.go`：新增 `RealtimeEventResponseTextDelta`、`RealtimeEventResponseOutputTextDelta`、
  `RealtimeEventResponseOutputAudioDelta`、`RealtimeEventResponseOutputAudioTranscriptDelta`。
  GA 与 beta 两套事件名都要认，漏认会让逐事件计数得 0。钉点这 5 行的对齐空格随 gofmt 变动，
  不是语义改动。
- `user_settings.go`：新增 `RecordRequestContentLog`、`RecordResponseContentLog`、
  `HeaderProfiles []HeaderProfile`。`HeaderProfiles` 放在结构末尾以保持 JSON 字段顺序
  （该结构无 `order` 差异，靠位置约定维持）。
- `openai_image.go`：`ImageRequest` 在 `ResponseFormat` 之后插入 `ReturnBase64 *bool`、
  `ExtraBody json.RawMessage`，保持与宿主合并前一致的语义位置。

### P-2.10 `relayconvert` 侧随 `Tool.InputSchema` 保序的两处签名改动

- 状态：已落地（阶段 2）
- `relayconvert/internal/shared/claude/schema.go`：
  `FunctionParametersToInputSchema(parameters any)` 的返回类型由 `map[string]any` 改为
  `json.RawMessage`（末尾 `kitutil.Marshal(schema)`）。原因见 P-2.3。
- `relayconvert/internal/toolconv/encode.go`：`functionParametersMap` 的结果先
  `kitutil.Marshal` 再赋给 `input_schema`，错误分支保持 `tools[%d].input_schema: %w` 包装。
  阶段 6 起该函数被 P-4.31 取代并删除：`attachClaudeRequest` 改为直接调用
  `sharedclaude.FunctionParametersToInputSchemaForTool`。
- 两个测试随之适配：`relayconvert/request_registry_test.go`、
  `relayconvert/internal/oai_chat/to_claude_messages_req_test.go`（后者新增
  `normalizeJSONNumbers` 助手，把 `json.Number` 归一到数值再比较，
  因为宿主 codec 用 `UseNumber` 语义）。
- 与改动清单第 10 行（schema 归一化改回本地严格语义）无关，那一行仍是计划中。

### P-2.11 宿主侧接线（阶段 2）

- 状态：已落地（阶段 2）
- 宿主 `dto/` 收缩为 6 个文件：`midjourney.go`、`opaque_openai_responses_request.go`、
  `opaque_openai_responses_request_test.go`、`suno.go`、`task.go`、`video.go`，
  加新增的 `dto/request.go`（`Request` 接口：`GetTokenCountMeta()`、`IsStream(*http.Request)`、
  `SetModelName(string)`）。`Request` 接口留在宿主是因为它的实现分散在宿主 relay 层。
- `dto/opaque_openai_responses_request.go` 的 `IsStream` 签名改为 `*http.Request`，
  与 `relaykit/dto.Request` 对齐。
- 改写 438 个宿主文件的 dto import：44 个文件同时用到宿主保留符号，拆成
  `hostdto "github.com/QuantumNous/new-api/dto"` + `relaykit/dto` 两个 import；
  其余直接指向 `relaykit/dto`。
- 因 `*bool`/`IntValue` 等形态差异需要的宿主改动：
  `relay/channel/gemini/relay-gemini.go`（7 处 `common.GetPointer`）、
  `service/openaicompat/chat_to_responses_response.go`、`service/responses_synthetic_compact.go`、
  `relay/channel/openai/responses_via_chat.go`（3 处 `dto.IntValue(createdAt)`）、
  `relay/channel/openai/chat_via_responses.go`（新增 `responsesStreamString` 解引用助手，替换
  4 处 `Text`/`Arguments` 读写）、`relay/common/relay_info.go`、`relay/common/relay_utils.go`、
  `service/responses_bootstrap_recovery.go`、`relay/responses_handler.go`、`relay/relay_task.go`、
  `relay/channel/openai/relay_responses_synthetic_compact.go`、
  `service/midjourney_task_merge.go`、`controller/midjourney.go`、`controller/task.go`、
  `relay/mjproxy_handler.go`、三个 task adaptor。
- 行为面变化：`client_metadata` 在 relaykit dto 里是类型化字段（不再落进 `Extra`），
  `controller/responses_native_tool_identity.go` 改读 `request.ClientMetadata` 并以 `Extra`
  兜底，`controller/relay_native_tool_identity_test.go` 的断言同步改为 `parsed.ClientMetadata`。
  这条是阶段 2 唯一由「字段类型化」引起的语义变化，重钉时要复核上游是否也做了同样处理。

## 三、阶段 3 落地的 convmeta 接线

阶段 3 只改宿主侧，relaykit 源码零改动；下面登记的是宿主为了实现 `convmeta.Meta`
而做的改动，重钉上游时不需要回贴，但阶段 4 的切换依赖它们。

### P-3.1 宿主 `RelayInfo` 实现 `convmeta.Meta`

- 状态：已落地（阶段 3）
- `relay/common/relay_info.go`：
  - `ClaudeConvertInfo` 由本地结构体改为类型别名 `= convmeta.ClaudeConvertInfo`，
    `LastMessageTypeNone/Text/Tools/Thinking` 四个常量改为 `convmeta` 同名常量的别名，
    与上游终态一致（上游把状态搬进 convmeta，宿主保留别名）。
  - 新增字段 `ReasoningConversion *dto.ReasoningConversionState`（阶段 4 的填充器写入，
    此前恒为 nil，转换器只读请求体里的显式字段）与未导出字段 `convOptions *convmeta.Options`。
  - 补齐 `convmeta.Meta` 的 13 个方法（接口 15 个减去宿主已有的 `AppendRequestConversion`
    与 `GetEstimatePromptTokens`）：`GetOriginModelName`、`GetUpstreamModelName`、
    `HasChannelMeta`、`GetChannelID`、`GetChannelType`、`GetIsStream`、`GetReasoningEffort`、
    `SetReasoningEffort`、`ReasoningState`、`EnsureClaudeConvertInfo`、`GetSendResponseCount`、
    `IncrSendResponseCount`、`ConvOptions`。加编译期断言 `var _ convmeta.Meta = (*RelayInfo)(nil)`。
  - `InitChannelMeta` 补 `info.convOptions = nil`：渠道身份参与设置快照
    （`OpenRouterDialect`、`ToolLossPolicy`），换渠道重试必须重建快照，
    否则会读到上一个渠道的残留。
  - `ConvOptions()` 的快照内容照抄上游：`Claude`/`Gemini` 两组选项、`OpenRouterDialect`、
    `PreserveThinkingSuffix`、`ToolLossPolicy`。
- 与上游的两处刻意差异：
  - `PreserveEffortTail` 未接线：本地还没有 `model_setting.ShouldPreserveEffortTail`
    （改动清单 A4，阶段 4 落地）。留 nil 即 convmeta.Options 的零值语义「从不保留」。
  - 上游 `InitChannelMeta` 还会按请求重算 `ReasoningEffort`/`ReasoningConversion`，
    本地不照抄：本地由各 relay handler 自己写 `info.ReasoningEffort`，
    照抄会覆盖本地既有赋值点。
- `service/convert.go` 的 22 处工具调用状态字段引用改写到 `convmeta.ClaudeStreamToolCall`：
  本地原来的 4 张按 Claude 块索引编排的 map（`ToolCallStarted`/`ToolCallIDs`/
  `ToolCallNames`/`ToolCallPendingArgs`）合并为 `ToolCallByIndex map[int]*ClaudeStreamToolCall`
  一张表，键仍是 Claude 块索引（不是 OpenAI tool index），编排方式不变；
  另新增私有助手 `claudeToolCallAt`/`ensureClaudeToolCallAt`。
  这一步只为让宿主继续编译并保持现有行为，阶段 4 切换到 relaykit 实现后本地主体删除。
- 新增用例 `relay/common/relay_info_convmeta_test.go`：nil 接收者安全、渠道作用域读取、
  `EnsureClaudeConvertInfo` 同一实例、快照会话内复用，以及换渠道后快照必须重建
  （反向验证：去掉 `info.convOptions = nil` 后该用例变红，失败原因是快照未重建）。

## 四、阶段 4 落地的 relaykit 侧转换补丁

宿主切换（facade 改指、钩子接线）之前，先把四个宿主语义差异以补丁形式
落进 relaykit 内部。这些补丁全部通过 `convmeta.Options` 钩子取宿主开关，
钩子为 nil 时保持上游钉点的默认行为——上游默认暴露测试保持绿就是
nil 语义的验证条件（改动清单第 9 行）。批 3 的 P-4.20–P-4.28 不经钩子，
直接改转换器与状态机的校验/映射语义（见第四节末「批 3 的转换补丁」）。

### P-4.1 `convmeta.Options` 新增思考暴露钩子（改动清单第 4 行）

- 落点：`relaykit/relayconvert/convmeta/options.go`。
- 新增字段与 nil 语义：
  - `RetainEmptyReasoning func(modelName string) bool`：nil = 从不保留
    （空 thinking 且带 signature 时按 opaque 错误处理）；
  - `RetainReasoningInClaudeResponse func(modelName string) bool`：
    nil = 始终保留（上游默认，响应方向）；
  - `IsDeepSeekModel func(modelName string) bool`：nil = 从不按 DeepSeek 处理；
  - `ExtractThinkTaggedHistory func(modelName string) bool`：nil = 从不拆 think 标签历史。
    判定面比 `IsDeepSeekModel` 宽（宿主实际接线为请求名/origin 名/上游名任一命中），
    与 opaque signature 豁免的单名判定面不同，故独立成钩子（设计稿原写「共 2 个钩子」，
    实际为 4 个：批 1 落 `RetainEmptyReasoning`/`RetainReasoningInClaudeResponse`/
    `IsDeepSeekModel` 三个，批 2 再加 `ExtractThinkTaggedHistory`；原因与宿主接线见 P-4.13）。
- 新增 nil 安全方法：`ShouldRetainEmptyReasoning`、`ShouldRetainReasoningInClaudeResponse`、
  `IsDeepSeekModelName`，指针接收者带 nil 接收者检查，供内部包直接调用。
- 宿主接线：`IsDeepSeekModel` 传宿主映射后的上游模型名判定（relaykit 只有
  模型名可用，宿主路由信息不在钩子覆盖范围内，见 P-4.2 的测试教训）。

### P-4.2 Claude thinking 块入站映射（补丁 1，改动清单第 1 行 + 第 5 行）

- 落点：`relaykit/relayconvert/internal/claude_messages/to_oai_chat_req.go`（Chat 方向）、
  `to_oai_responses_req.go`（Responses 方向）、新文件 `think_tags.go`（改动清单第 5 行，
  宿主 `service/convert.go` 的 think 标签剥离纯函数原样迁入）、
  新文件 `thinking_blocks_test.go`（10 个用例）。
- Chat 方向：content 块循环加 `case "thinking"`（非 assistant role 跳过；
  空 thinking 带 signature 时经 `Options.IsDeepSeekModelName` 判定，非 DeepSeek
  返回 `opaqueThinkingConversionError`，错误文案逐字迁自宿主）、
  `case "redacted_thinking"`（assistant 消息报错）、`default:` 显报错；
  text 块对 DeepSeek 模型拆 think 标签；循环结束后 `ReasoningContent`
  在 reasoningBuilder 非空时写回消息。
- Responses 方向：thinking 非空时 flush 当前内容后 append
  `{type:"reasoning", content:[{type:"reasoning_text", text:...}]}`，
  opaque/DeepSeek 豁免/redacted/default 语义与 Chat 方向一致。
- 测试教训（已写进用例注释）：relaykit 侧只见模型名，`deepSeekMeta` 的谓词
  用 `strings.Contains(modelName, "deepseek")` 而非全等——全等谓词会让
  非 DeepSeek 模型名（如 `claude-x`）意外命中豁免分支，暴露出宿主接线时
  必须传「映射后的上游模型名」。

### P-4.3 响应方向 reasoning 暴露门控（补丁 3，改动清单第 3 行）

- 落点：`relaykit/relayconvert/internal/oai_chat/to_claude_messages_resp.go`
  流式与非流式两条入口；新文件 `to_claude_messages_resp_gate_test.go`（5 个用例）。
- `retainReasoningInClaudeResponse(info, modelName)` 三名字门控：对
  `openAIResponse.Model`、`info.GetOriginModelName()`、（`HasChannelMeta()` 时的）
  `info.GetUpstreamModelName()` 各调一次 `ShouldRetainReasoningInClaudeResponse` 取或。
- 流式入口：在 reasoning/text 二选一**之前**归零被抑制的 reasoning（不是只守
  内层 thinking 分支——否则同一 chunk 携带的 text 会被静默丢弃），门控在索引
  分配之前执行，不留索引空洞；空串 reasoning 保持原样不改写（末块判定依赖
  `ReasoningContent != nil && *ReasoningContent != ""` 的上游语义）。
- 非流式入口：`ResponseOpenAI2Claude` 在 `reasoningContent != ""` 判断前同样归零。
- 上游两条依赖「无条件暴露 reasoning」的默认测试保持绿（改动清单第 9 行
  验证条件满足）；新增门控用例覆盖：门关闭时非流式抑制、门开启时保留、
  nil 钩子保留、流式抑制不留索引空洞、同 chunk text 不被丢弃。

### P-4.4 工具 schema 归一化严格语义（改动清单第 10 行）

- 落点：`relaykit/relayconvert/internal/shared/claude/schema.go` 重写；
  调用点 `internal/oai_chat/to_claude_messages_req.go` 工具循环、
  `internal/oai_responses/to_claude_messages_req.go`
  （`responsesFunctionDeclarationsToClaudeTools` 改 `([]any, error)` 返回）。
- 语义（设计稿 12.15.4.1 D1–D4）：nil parameters 补 `{"type":"object"}`；
  `json.RawMessage`/`[]byte` 直通（保序）；非 object 顶层、`type` 非 string、
  `type` 非 "object"、重复 `type` 键一律报错而非静默降级；
  `type` 缺失时按原键序注入 `{"type":"object",...}`（文本拼接保序）。
- 错误带工具名（`schemaErrorf`/`schemaWrap` 两个助手，`%w` 不得经
  Sprintf 中转——go vet 拦截过这一条）。
- 测试：`to_claude_messages_req_test.go` 按宿主 fail-closed 语义重写
  （上游旧测试断言非 string type 原样透传、补空 properties，与宿主语义冲突，
  已废弃），覆盖 omitted/missing type 注入、三类非法 schema 报错（含工具名）、
  RawMessage 字节级保序、重复 type 键报错。

### P-4.5 媒体分派补齐（改动清单第 11 行）

- 落点：新文件 `relaykit/relayconvert/internal/oai_chat/to_claude_messages_req_media.go`
  与 `internal/shared/claude/media.go`；`internal/oai_chat/to_claude_messages_req.go`
  媒体循环改调 `claudeMediaMessageFromContent`；`internal/media/media.go`
  `MediaResolver` 新增可选钩子 `MimeTypeByExtension func(ext string) string`
  与包级 `MimeTypeByExtension`（nil 钩子回退 `mime.TypeByExtension`，ext 归一去前导点）。
- 分派语义（设计稿 12.15.4.2 M1–M7）：`text`/`input_text` 含 CacheControl 走 text 块；
  `ContentTypeFile` 独立分支（`file_data`/`file_id`/`file_url`，handled=false 时
  落到文件源路径）；`ContentTypeImageURL` 断言结果为 image；
  `input_audio`/`video_url`/未知类型报错。
- MIME 三级探测：声明值 → 扩展名表（`MediaResolver.MimeTypeByExtension`）→
  `http.DetectContentType`，三级都到 octet-stream 报错。
- `shared/claude` 新增：`ClaudeMediaMessageFromResolvedFile`（`text/*` 解码为 text 块、
  `image/*`、`application/pdf` 前缀为 document、其余报错）、
  `NormalizeClaudeMimeType`（去 `;` 参数 + 小写 + trim）、
  `ResolveClaudeMediaBlock`（nil source 报错，经 `relaymedia.ResolveBase64Data`）。
- 宿主接线（阶段 4 后续）：`SetMediaResolver` 注册宿主的 GetBase64Data/
  DecodeBase64FileData/MimeTypeByExtension。

### P-4.6 Claude→Chat 响应转换的 nil 守卫（panic 防御）

- 落点：`relaykit/relayconvert/internal/claude_messages/to_oai_chat_resp.go`。
- 两个 facade 顶部对 nil response 判空返回；`input_json_delta` 的
  `PartialJson` 为 nil 时返回空响应而不是解引用。
- 动机（9.2.1 第 1/8 条裁定=保留的守卫半边）：上游在截断流或空参数帧上会直接
  panic；宿主原实现在同输入上返回错误对象，panic 会击穿整个 relay goroutine。

### P-4.7 Claude→Chat 响应：signature_delta 丢弃与 thinking 拼接

- 落点：同 P-4.6 文件。
- `signature_delta` 在 Chat 协议无对应字段，丢弃而不是伪造成文本（上游会把它
  当普通 delta 输出）；多段 thinking 用 "\n" 拼接为一条 reasoning（基线
  `appendReasoningText` 语义），不覆盖前段。

### P-4.8 Gemini→Chat 响应：nil 守卫与 thought part 组装

- 落点：`relaykit/relayconvert/internal/gemini_chat/to_oai_chat_resp.go`。
- 两个 facade 顶部 nil 守卫（同 P-4.6）；非流式把多个 thought part 用 "\n"
  拼接为一条 `reasoning_content`；流式同一 chunk 的 thought/text/tools 三者都
  产出：thought 进 reasoning 字段、text 不被 tools 抑制（基线行为，上游形态是
  互斥丢弃）。

### P-4.9 oai→Claude / oai→Gemini 响应：同 chunk 多 delta 与 think 标签提取

- 落点：`relaykit/relayconvert/internal/oai_chat/to_claude_messages_resp.go`
  （流式与非流式）、`to_gemini_chat_resp.go`（非流式）、新文件
  `internal/oai_chat/think_tags_resp.go`。
- 流式（Claude 方向）：同一 chunk 同时携带 reasoning 与 text 时两个 delta 都
  产出（thinking 块收尾、text 块另起下标）；同一 chunk 的 reasoning/text 与
  tool_calls 也并存（文本分支先执行、工具分支不再是 if/else 互斥，tool_use 块
  随后另起下标）。上游每 chunk 只产出一个 delta，think 标签提取与推理+工具同帧
  都会真实触发这条路径（9.1 第 7 条裁定=保留）。
- 非流式（Claude 与 Gemini 两个方向）：字符串正文里的 think 标签提取
  （`splitThinkTaggedContent`，宿主原样迁入 `think_tags_resp.go`：完整标签对才拆、
  两种关闭标签变体、可见文本逐字节保留）；提取到标签对即解锁 Claude thinking
  块（tagUnlock，不再依赖模型名门控）；已有 reasoning 与标签内容按包含关系
  判重后追加；Gemini 方向标签推理解析为 thought part 并从可见文本移除。

### P-4.10 Claude→Chat 请求：assistant text 与 tool_use 并存

- 落点：`relaykit/relayconvert/internal/claude_messages/to_oai_chat_req.go`。
- 上游形态在带 tool_use 的消息上把 text 静默丢弃（content 为 null）；本地语义：
  全 text 块并入字符串 content 与 tool_calls 并存，出现非 text 块显式报错；
  无 media 但有 tool_calls/reasoning 时 content 显式置空串（不用 null）。

### P-4.11 oai→Gemini 响应：reasoning 转 thought part 且 text/tools 并存

- 落点：`relaykit/relayconvert/internal/oai_chat/to_gemini_chat_resp.go`。
- 非流式、无状态流式、状态机三处：reasoning 字段转 `{thought:true,text:...}`
  part；文本与工具调用并存（上游形态让 ToolCalls 抑制文本）。非流式 media part
  的转换由批 3 的 P-4.23 补齐（原「已知差异」已收口）。

### P-4.12 DeepSeek 空 reasoning 保留（请求与响应两个半边）

- 请求半边：`claude_messages/to_oai_chat_req.go` 消费
  `Options.ShouldRetainEmptyReasoning`——assistant 历史在 reasoningBuilder 为空
  且（带 tool_calls，或空 thinking 块且请求带 tools）时下发显式空
  `reasoning_content`（DeepSeek thinking 模式对缺键的 400 拒绝；空串不虚构推理
  内容）。`emptyThinkingBlock` 由 `case "thinking"` 计算（设计稿 §4.2 的口径）。
- 响应半边：`oai_chat/to_claude_messages_resp.go` 非流式——显式空 reasoning
  指针（`ReasoningContent`/`ThinkingContent`/`Reasoning` 任一非 nil）且带
  tool_calls 时保留空 thinking 块（基线 preserveEmptyReasoning 语义）。

### P-4.13 think 标签历史拆分（请求方向，含边界空格）

- 落点：`relaykit/relayconvert/internal/claude_messages/to_oai_chat_req.go`、
  `think_tags.go`（边界助手族：`needsVisibleTextBoundarySpace`/`firstRune`/
  `lastRune`/`isOpeningPunctuation`/`isLeadingPunctuation` 逐字迁自宿主）。
- 字符串正文与 text 块都拆标签；块间边界在 think 块被剥离、空白被吞时补一个
  空格（标点接缝不补）；整块只有标签时记 `previousTextWasThinkStripped` 参与
  后续边界判定（基线 `TestClaudeToOpenAIRequestPreservesThinkTagBoundaryAcrossEmptyTextBlock` 等语义）。
- 门控：`Options.ShouldExtractThinkTaggedHistory`（新钩子）或
  `Options.IsDeepSeekModelName` 任一为真；宿主接线
  `ExtractThinkTaggedHistory: HasDeepSeekModelName(modelName, info)`
  （请求名/origin 名/上游名任一命中）。`IsDeepSeekModel` 保持单名语义，供
  opaque signature 豁免使用（别名指向真实 Anthropic 上游时维持 fail-closed）。

### P-4.14 Gemini→Chat 请求：text/toolCalls 并存、functionResponse 前 flush、penalty 映射

- 落点：`relaykit/relayconvert/internal/gemini_chat/to_oai_chat_req.go`。
- flushMessage 语义（基线）：文本/媒体、tool_calls 与 reasoning 同时落到一条
  消息（上游形态让 toolCalls 抑制文本）；`functionResponse` 之前先收口已累积
  内容，tool 消息留在原本的位置（不把所有 tool 消息排到末尾）。
- 补 presence/frequency penalty 映射（上游漏掉这两项；基线有）。

### P-4.15 Claude→Chat 请求：tool_result 前 flush 与 tool-result 媒体延后

- 落点：`relaykit/relayconvert/internal/claude_messages/to_oai_chat_req.go`。
- 文本先收口再落 tool 消息（基线 `:397-400`；OpenAI 要求 tool 消息紧跟
  assistant 轮）。
- tool_result 拆出的图片媒体不在每条 tool_result 处 flush（否则插进 tool 消息
  序列破坏连续性），攒到本条 Claude 消息收尾时拼在后续文本之前（上游
  `KeepsParallelToolResultsContiguous` 语义）。

### P-4.16 Claude→Chat 请求：tool_use nil input 归一为 "{}"

- 落点：同 P-4.15 文件。`Marshal(nil)` 产出的 `null` 归一为 `{}`（基线
  `NormalizesNilToolInputToObject`）。

### P-4.17 Claude→Chat 请求：role 白名单与 system 块校验

- 落点：同 P-4.15 文件。
- messages 角色白名单 user/assistant/system，未知 role 显式报错（不静默当
  user）；`role=system` 的消息按基线保留为 system 消息，非 text 块报错。
- 顶层 system 的两个分支（OpenRouter 与普通 Chat）都校验块类型与 text 必填
  （基线 `RejectsNonTextSystemBlock`）。

### P-4.18 Claude→Chat 请求：工具列表解析失败显式报错

- 落点：同 P-4.15 文件。上游 `tools, _ := Any2Type[...]` 吞错；本地改为返回
  `failed to parse Claude tools`。生产链路上宿主 shim 的 hosted-tool 解码器
  （`toolconv`）会先报 `invalid Claude tools`，两条报错均为 fail-closed；其余
  tool 校验（built-in 工具拒绝、缺名、默认 input_schema）随批 3 裁定。

### P-4.19 oai→Claude 流式首帧 usage 不预填估算输入

- 落点：`relaykit/relayconvert/internal/oai_chat/to_claude_messages_resp.go`
  的 message_start 分支。
- 上游把 `EstimatePromptTokens` 作为首帧 input_tokens；本地基线留 0——首帧
  估算含缓存命中 token，Anthropic 客户端只在 message_delta 的 input_tokens > 0
  时覆盖首帧值，全缓存命中时会把总量当净输入（`MessageStartDoesNotPreCountInput`）。
  首帧若已带真实 usage 仍照常使用。上游对应测试
  `TestStreamResponseOpenAI2ClaudeMessageDeltaCorrectsEstimatedFirstFrame`
  已按本地语义改写断言。

### 批 3 的转换补丁（P-4.20–P-4.28）

批 3 对 §9.1、§9.2、§9.2.1、§9.2.3 的 34 个裁定点、§9.2.2 a–e 的 5 个
裁定点及 §9.2.4/§9.2.5 的 20 个裁定点保留本地严格性或本地语义；
§9.2.2 f 与 §9.2.5 #11 另作一致性确认。D3 的三项例外单独记录。
宿主侧的前置校验与归一写进宿主文件（见 CR
`docs/reviews/CR-RELAYKIT-STAGE4-BATCH3-2026-12-18.md`），下列补丁是落在
relaykit 内部的转换与校验语义。

### P-4.20 Claude→Chat 请求：image 块 source 必填并按 source.type 分派（9.2 #2/#4）

- 落点：`relaykit/relayconvert/internal/claude_messages/to_oai_chat_req.go`
  `case "image"`。
- 上游形态：不判 `Source`（nil 解引用 panic），不按 `source.type` 分派，
  url 型 source 被拼成 `data:<mime>;base64,%!s(<nil>)`。
- 本地改动：`Source == nil` 报错；`type` 去空白小写后分派——`base64` 要求
  `Data` 为 string、`media_type`/`data` 非空且 `media_type` 前缀 `image/`，
  产出 `data:<mime>;base64,<data>`；`url` 要求 `url` 非空，原样透传；
  其他 type 报错。
- 测试：`internal/claude_messages/request_strict_test.go`（7 种拒绝 + url 透传）。

### P-4.21 Claude→Chat 请求：tool_use 块 id/name 必填（9.2 #6）

- 落点：同文件 `case "tool_use"`。
- 本地改动：`Id`/`Name` TrimSpace 后为空报错（上游不校验，产出空 id/name 的
  tool_call）。测试同上。

### P-4.22 Claude→Chat 请求：tool_result 角色与名字解析失败报错（9.2 #6 同族）

- 落点：同文件 `case "tool_result"` 与 `unnamedToolResults` 收尾循环。
- 本地改动：`claudeMessage.Role != "user"` 报错；`tool_use_id` 必填；名字解析
  失败（tool_use_id 不在 `toolNames` 或名字为空白）报错
  `Claude tool_result cannot resolve tool name for tool_use_id %q`（上游把
  Name 置空照常下发）。
- 测试：`request_registry_test.go` 的
  `TestConvertRequestClaudeToChatRejectsUnresolvedToolResultName`（新增）、
  `TestConvertRequestClaudeToChatResolvesToolResultNames`（移除上游的
  "missing" 期望空名用例）。

### P-4.23 oai→Gemini 非流式响应：multipart content 媒体转换（9.1 响应侧）

- 落点：`relaykit/relayconvert/internal/oai_chat/to_gemini_chat_resp.go`、
  新文件 `to_gemini_chat_resp_media.go`、`relayconvert/response_registry.go`。
- 本地改动：`ResponseOpenAI2Gemini` 改为调新增的
  `ConvertOpenAIChatResponseToGemini(openAIResponse, info) (*dto.GeminiChatResponse, error)`
  （nil 响应报错）；assistant content 非 string 时走 `ParseContentStrict` +
  `openAIMediaContentToGeminiParts`（text/image_url/input_audio/file/video_url，
  报错文案同基线），其余仍走原 StringContent + think 标签路径。registry 的
  `convertOAIChatResponseToGeminiChat` 改为透传错误。
- 测试：宿主 `service/gemini_response_media_test.go`（经 `ConvertResponse`）。

### P-4.24 oai→Gemini 流式状态机：usage-only 即时下发与累积参数完整性（9.1 流式族）

- 落点：同文件 `ConvertChunk` 与 `finishChoice`；新测试
  `internal/oai_chat/gemini_stream_strict_test.go`。
- 本地改动：
  - `ConvertChunk` 顶部：`len(Choices)==0 && Usage != nil && !usageEmitted`
    时立即返回一帧 `newGeminiStreamResponse(nil, usage, info)` 并置
    `usageEmitted`（上游把 usage 留到 Finalize，流提前结束时客户端拿不到
    usage；此前宿主以 flush 伪帧规避）。
  - `finishChoice`：累积参数 TrimSpace 后为空或 `"null"` 之外，必须
    `kitutil.Unmarshal` 成非 nil map，否则报
    `OpenAI chat choice %d tool %q arguments must be a complete JSON object`
    （上游 `geminiFunctionArguments` 把不完整参数包成 `{"arguments": <raw>}`
    静默降级——这段在 `finishChoice` 已改为本地严格；状态机外的
    `streamResponseChoiceToGemini` 无生产调用）。

### P-4.25 oai→Gemini 请求：role/name/ID 空白归一与空 ID 生成 call_N（9.2.5 #3/#6/#7/#9/#10）

- 落点：`relaykit/relayconvert/internal/oai_chat/to_gemini_chat_req.go`。
- 本地改动：`message.Role` 先 TrimSpace 再分支（system/developer/tool/function）
  与写入 `GeminiChatContent.Role`；tool 消息 `Name`、`ToolCallId` 查找、
  tool call 的 `ID`/`FunctionName` 全部 TrimSpace；空 call ID 按出现序生成
  `call_N`（并登记到 `toolCallIDs` 供后续 tool 消息配对）。复核修正：结果侧
  `functionResp.ID` 同样 TrimSpace 后再编码（与调用侧归一一致，历史可按 ID
  配对）；`message.Name` 显式为空/空白时与缺省同样回填 `toolCallIDs` 的调用名。
- 测试：宿主 `relay/channel/gemini/request_guard_test.go` 与
  `service/gemini_request_parity_test.go`。

### P-4.26 Gemini→Chat 请求：nil 守卫、part 严格校验与 ResponseFormat 映射（9.2.4）

- 落点：`relaykit/relayconvert/internal/gemini_chat/to_oai_chat_req.go`、
  新文件 `to_oai_chat_req_media.go`。
- 本地改动：
  - `geminiRequest == nil` 报错；`convertGeminiRoleToOpenAI` 入参 TrimSpace。
  - part 循环：thought part 记 `reasoningSeen`（含显式空文本 thought——必须
    回传空的 `reasoning_content`，不静默丢弃）；`InlineData` 要求 mimeType/
    data 非空并经 `geminiInlineDataToChatMedia` 分派 image/audio/video/
    default；`FileData` 要求 fileUri 非空并经 `geminiFileDataToChatMedia`；
    `FunctionCall` 的 arguments 经 `geminiFunctionArgumentsJSON`（nil →
    `"{}"`；string 必须解析为 map；其他须编码为 object，否则报错），Name
    TrimSpace；`ExecutableCode`/`CodeExecutionResult` 报错；空 part（无
    ThoughtSignature）报 `has no supported content`。
  - `MaxOutputTokens` 只在 >0 时设置；`ResponseMimeType == "application/json"`
    → `ResponseFormat{Type: "json_object"}`；`ResponseSchema` /
    `ResponseJsonSchema` 编码为
    `ResponseFormat{Type: "json_schema", JsonSchema: {"name":"response","schema":…}}`；
    复核修正：`ResponseJsonSchema` 为显式 `null`（或空字节）与宿主 guard 同判
    据视为未启用，不把 `json_object` 覆盖成 `schema:null`。
  - history：reservedIDs / add / match 的 ID 与 name 均 TrimSpace。
- 测试：宿主 `service/gemini_request_parity_test.go`。

### P-4.27 oai→Gemini 请求：采样参数补齐、reasoning 回传 thought、markdown 图片后文本

- 落点：同 P-4.25 文件。
- 本地改动：`TopK`/`PresencePenalty`/`FrequencyPenalty` 映射与 `N` →
  `CandidateCount`（上游漏掉）；assistant/model 消息带 reasoning 字段时先
  产出 `{Thought: true, Text: GetReasoningContent()}` part（
  `AttachThoughtSignatureBypass` 作用于该 part，thinking 历史回传能力）；
  markdown 图片解析后的剩余文本 `else if text != ""` 补回文本 part。
- 测试：宿主 `relay/channel/gemini/protocol_conversion_test.go`（
  `TestConvertOpenAI2GeminiMapsSamplingAndPenaltyParameters`、
  `TestConvertOpenAI2GeminiPreservesReasoningAndToolCallID`、
  `TestConvertOpenAI2GeminiPreservesTextAfterMarkdownImage` 等，均改指生产
  入口 helper `convertOpenAIRequestUsingAdaptor`）。

### P-4.28 tool 类型/名称空白归一在 toolconv 解码与声明侧（9.2.5 #2）

- 落点：`relaykit/relayconvert/internal/toolconv/decode.go`、
  `oai_chat/to_gemini_chat_req.go` 工具声明循环。
- 本地改动：`tool.Type` 与 `tool.Function.Name` TrimSpace 后再判
  `function`/空并解码 pseudo-hosted 工具；声明写入前 `tool.Function.Name`
  TrimSpace。宿主 guard 接受带空白的 `" function "`/`" lookup "` 后，toolconv
  不再以原串判错。
- 测试：宿主 `relay/channel/gemini/request_guard_test.go` 的
  `TestGeminiAdaptorNormalizesToolDefinitionsWithoutMutatingRequest`。

### 批 6 的收敛补丁（P-4.29–P-4.33）

阶段 6 删除 `relay/channel/claude/relay-claude.go` 的旧请求转换主体
（`RequestOpenAI2ClaudeMessage` 530 行 + 11 个只服务它的助手）与
`relay/channel/gemini/relay-gemini.go` 的 `CovertOpenAI2Gemini`（567 行）后，
原先只由这两个函数承载的本地语义必须回迁到 relaykit，否则宿主测试里钉住的
fail-closed 行为与 thinking 历史回传会随删除一起消失。裁定与验证记录见
`docs/reviews/CR-RELAYKIT-STAGE6-2026-12-18.md`。

### P-4.29 oai→Claude 请求：n/stop/role/tool_calls 与内容块严格语义

- 落点：`relaykit/relayconvert/internal/oai_chat/to_claude_messages_req.go`；
  新文件 `to_claude_messages_req_strict.go`（`claudeStopSequences`、
  `claudeUserContentBlocks`、`hasNonEmptyToolCalls`）。
- 语义（全部保留本地严格性）：
  - `n>1` 报 `n>1 is not supported by the Claude Messages API`（上游静默只回 1 个 choice）；
  - `stop` 支持 string/`[]string`/`[]any`，非字符串元素报 `stop[%d] must be a string`，
    其他类型报 `stop must be a string or an array of strings`。上游的 `[]any` 分支用
    裸断言，`stop: [42]` 会 panic，未知类型则静默丢弃停止条件；
  - role 白名单：只接受 `""`/`user`/`assistant`/`system`/`developer`/`function`/`tool`，
    `function`→`tool`、`developer`→`system`，其余报
    `message role %q is not supported by Claude`（上游把未知 role 静默改成 user）；
  - `tool` 消息缺 `tool_call_id` 报错（上游静默改成 user，工具结果变成一句普通用户话）；
  - 每条消息先 `ParseToolCallsStrict`，错误带下标 `messages[%d]: %w`；
  - `tool_use` 块的 id/name 必填、type 为空或 `function`、arguments 必须是 JSON object，
    否则报 `invalid arguments for function %s: %w`（上游解析失败只记日志并把 Input 降级为空）；
  - 空数组 `tool_calls: []` 按「无工具调用」处理，不阻断同角色相邻消息合并，也不强制走块形态；
  - 合并与 `"..."` 占位只在没有 reasoning 且没有非空 tool_calls 时进行（上游无条件补占位，
    会让带推理/工具调用的轮次多出一个 `"..."` 文本块）；
  - 工具结果并入前一条 user 消息时按 nil/string/`[]ClaudeMediaMessage`/`[]any` 归一，
    其他类型报错（上游裸断言 `[]ClaudeMediaMessage`，`[]any` 内容会 panic）；
  - system 内容只允许 text 块（非 text 报 `Claude system content type %q is not supported`），
    且保留 `cache_control`（上游重建块时丢掉它，提示缓存静默失效）。
- 测试：`relaykit/relayconvert/internal/oai_chat/to_claude_messages_req_strict_test.go`
  的 `TestOpenAIChatRequestToClaudeRejectsMultipleChoices`、
  `...RejectsUnsupportedRoles`、`...RejectsMalformedStopSequence`、
  `...RejectsMalformedToolArguments`、`...PreservesCacheControl`；宿主
  `relay/channel/claude/{relay_claude_test.go,n_choice_validation_test.go,system_message_merge_test.go}`
  的 29 处旧调用点全部改指生产入口 helper `convertOpenAIRequestToClaude`
  （`Adaptor.ConvertOpenAIRequest` + 宿主填充器，见下）。

### P-4.30 oai→Claude 请求：assistant reasoning 历史回传与 DeepSeek 空 thinking

- 落点：同 P-4.29 文件；`relaykit/relayconvert/testdata/golden/request/openai_to_claude.golden.json`
  随之更新（assistant 工具调用轮不再多发 `"..."` 文本块）。
- 语义：assistant 历史里的 `ReasoningContent`/`ThinkingContent`/`Reasoning`
  在非流式与块路径前置成 `thinking` 块，且**不伪造 signature**（OpenAI 协议不承载签名，
  真实上游若强制签名会拒绝请求，不静默当成功）；无 reasoning 但带 tool_calls 的
  assistant 轮，在 `convmeta.Options.IsDeepSeekModel` 为真时补一个空 thinking 块
  （DeepSeek 的 Anthropic 端点要求 tool_use 轮回传 thinking）。上游两条都没有——
  前者是用户明确要求保留的「thinking 历史回传」，后者是已知渠道契约。
- 测试：`TestOpenAIChatRequestToClaudeAssistantReasoningAndEmptyToolCalls`、
  `TestOpenAIChatRequestToClaudeDeepSeekEmptyThinking`；宿主
  `TestConvertOpenAIRequestToClaude_PreservesAssistantReasoningContentWithToolCalls`、
  `..._DoesNotMergeAssistantReasoningWithAdjacentText`、`..._DoesNotFabricateThinkingSignature`、
  `..._AddsEmptyThinkingForDeepSeekToolCalls`、`..._DoesNotAddThinkingForOtherModels`。
- 反向验证：把 `reasoningContent != ""` 分支改假 → 前两个宿主用例与
  `TestOpenAIChatRequestToClaudeAssistantReasoningAndEmptyToolCalls` 变红；
  把 DeepSeek 条件改假 → `..._DeepSeekEmptyThinking` 变红。

### P-4.31 toolconv Claude 挂载：函数工具 schema 严格校验与工具名必填

- 落点：`relaykit/relayconvert/internal/toolconv/encode.go` 的 `attachClaudeRequest`
  `KindFunction` 分支；删除已无调用者的 `functionParametersMap`（P-2.10 记录的
  Marshal 包装随之作废）。
- 原因：oai→Claude 的生产管线由 `ExtractRequest` 把 `tools`/`tool_choice`/
  `web_search_options` 摘出、转换后再由 `AttachRequest` 挂回，converter 内的
  工具循环在生产路径上取不到工具。上游 `functionParametersMap` 走 map 往返，
  会（1）`type` 缺失时补 `"object"` 但对 `null`/`array`/`string`/数字一律放行、
  （2）`parameters` 为 nil 时补空 `properties`、（3）空工具名照发、对 raw 输入
  按字典序重排 `properties`。改为调用 P-4.4 的
  `sharedclaude.FunctionParametersToInputSchemaForTool`，并在名字 TrimSpace
  后为空时报 `tool name is required`。
- 保序边界（复评更正）：宿主 HTTP 路径用 `common.Unmarshal` 把
  `tools[].function.parameters` 解成 `map[string]any`，属性顺序在解码层已经丢失
  （探针实证：输入 reasoning→answer→thought，解出按字典序排列；迁移前的宿主
  `FunctionRequest.Parameters` 同样是 `any`，不是本次引入的回归）。因此
  `FunctionParametersToInputSchema` 的 raw 字节保序分支（`json.RawMessage`/
  `[]byte`）只对直传 raw 的调用方可达，`map[string]any` 形态下顺序由 Marshal
  决定；两条形态都覆盖的是严格 type 校验与缺 type 注入。
- 测试：`relaykit/relayconvert/internal/toolconv/claude_attach_strict_test.go`
  （`TestAttachClaudeRequestPreservesToolSchemaOrderAndType` 走 raw 形态并注明
  仅 raw 可达；`TestAttachClaudeRequestRejectsInvalidToolSchemaAndName`）；宿主
  `relay/channel/claude/relay_claude_schema_type_test.go` 按生产形态（整份 JSON
  经 `common.Unmarshal` 解码，断言 `Parameters` 为 `map[string]any`）钉住非法
  type 拒绝与缺 type 注入后顶层 `type` 键恰出现一次。原宿主顺序用例
  `relay_claude_schema_order_test.go` 使用 HTTP 不可达的 `[]byte` 形态，已删除；
  反向验证：在 `FunctionParametersToInputSchemaForTool` 注入旧 map 往返语义
  （`type == nil` 补 `object`、其余放行）→ 宿主 5 个非法 type 子例全红，恢复后
  全绿。

### P-4.32 toolconv Claude 挂载：Chat 来源的不透明 tool_choice 报错

- 落点：`relaykit/relayconvert/internal/toolconv/encode.go` 的 `encodeClaudeChoice`
  （签名改为三返回值）与 `attachClaudeRequest` 调用点。
- 语义：`source == openai` 的 `ChoiceOpaque`（未知字符串如 `sometimes`、
  `type` 非 `function` 的对象）返回错误 `tool_choice %s is not supported by Claude`，
  不再只产出一条 `unsupported_tool_choice` 诊断后把约束丢掉——默认的
  `ToolLossPolicy` 是 allow，诊断不会变成错误，客户端要求 `required` 就会被静默降级为
  模型默认策略。其他来源（Gemini/Claude 原生）保持上游的诊断行为：它们的不透明值
  描述的是宿主没有先例的 hosted-tool 策略。
- 测试：`TestAttachClaudeRequestRejectsUnknownChatToolChoice`、
  `TestAttachClaudeRequestKeepsLossDiagnosticForOtherSources`、宿主
  `TestConvertOpenAIRequestToClaudeRejectsUnknownToolChoice`。

### P-4.33 oai→Claude 请求：response_format、web_search_options 与 tool 声明映射

- 落点：`to_claude_messages_req.go`、`to_claude_messages_req_strict.go`
  （`claudeOutputFormatFromResponseFormat`、`mergeClaudeOutputConfig`、
  `mapOpenAIToolChoice`、`claudeWebSearchMaxUses*` 常量）。
- 语义：
  - `response_format` → `output_config.format`：`json_schema` 解包 OpenAI 的
    name/strict 外壳只保留 JSON Schema，`json_object` 映射为开放对象，`text`
    不产出 `output_config`，schema 损坏或类型未知一律报错（不产出约束）；
    写入时机在 `ApplyReasoning` 之后并与已有 `effort` 合并，二者不互相覆盖；
  - `web_search_options.search_context_size` → Claude 工具的 `max_uses`
    （low/medium/high = 1/5/10），`user_location` 非 JSON 对象报错：converter 内的
    这条只在直调 converter 时可达，生产管线里 `ExtractRequest` 已把该选项摘出，
    映射与校验分别落在 `toolconv.attachClaudeRequest`（P-4.39）与
    `toolconv.decodeOpenAIChatLocation`（`invalid web_search_options.user_location`）；
  - converter 内的 `tool_choice` 严格映射（`auto`/`required`/`none`/具名 function，
    其他报错）为直调入口；走管线时的等价规则由 P-4.32 承担（`stage6_parity_test.go`
    与 `claude_attach_strict_test.go` 各钉一层）；
  - 工具声明：`type` 非空且非 `function` 报错、`function.name` TrimSpace 后必填
    （上游按 `!ok && type != "function"` 静默 `continue`，非法声明被丢弃且无错误）。
    走管线时同名规则的落点不同：`toolconv` 解码对「`type` 非 function 且无
    `custom` 载荷」报 `tools[%d] has unsupported type %q without a native payload`，
    带 `custom` 载荷的按上游解析成 hosted 定义（P-4.39 之外无本地改动，见下节记录）。
- 测试：`to_claude_messages_req_strict_test.go` 的
  `TestOpenAIChatRequestToClaudeResponseFormat`（6 例）、
  `TestOpenAIChatRequestToClaudeMapsWebSearchOptions`、
  `TestOpenAIChatRequestToClaudeValidatesTools`、
  `TestOpenAIChatRequestToClaudeRejectsUnknownToolChoice`；
  `to_claude_messages_req_branches_test.go` 补齐其中没有覆盖的严格分支
  （`messages[%d]` 下标包装、stop 的 default 分支与两条正例、role 归一
  `function`→`tool`/`""`→`user`、system 非 text 块、tool_result 并入 user 的
  四种内容形态与不支持类型、tool_call 缺 id/name 与非 function type、
  `response_format.json_schema is required`）；宿主
  `relay/channel/claude/claude_response_format_test.go`（9 处调用点改指生产入口）、
  `relay/channel/claude/stage6_parity_test.go`（管线形态）。

### 批 6 评审的 Gemini 方向补丁（P-4.34–P-4.38）

阶段 6 的独立评审里，Gemini 方向语义对齐由主会话亲自做：读旧
`CovertOpenAI2Gemini` 全文、与钉点转换器逐段对照，再用生产入口
（`Adaptor.ConvertOpenAIRequest` = guard + `service.ConvertRequest`）探针取实证。
探针确认 5 处与旧基线不一致、且设计稿 §9.2.5 表、批 3 裁定表与本文都没有裁定的
行为差，逐条按旧基线补回。评审过程与保留项见
`docs/reviews/CR-RELAYKIT-STAGE6-2026-12-18.md` §七。

### P-4.34 toolconv Gemini 挂载：Chat 来源的不透明 tool_choice 报错

- 落点：`relaykit/relayconvert/internal/toolconv/encode.go` 的 `encodeGeminiChoice`
  （加 `source types.RelayFormat` 参数并改三返回值）与 `attachGeminiRequest` 调用点。
- 语义：P-4.32 的 Gemini 对偶。`source == openai` 的 `ChoiceOpaque`（未知字符串如
  `sometimes`、`type` 非 `function` 的对象）返回错误
  `tool_choice %s is not supported by Gemini`；上游形态只产出一条
  `unsupported_tool_choice` 诊断并把 `toolConfig` 置空，默认 `ToolLossPolicy=allow`
  下诊断不会变成错误，客户端要求 `required`/具名工具就被静默降级。其他来源保持
  上游的诊断行为。旧基线在 `convertToolChoiceToGeminiConfig` 里就是报错，该函数
  随阶段 6 旧主体一起删除。
- 测试：`toolconv/gemini_attach_strict_test.go` 的
  `TestAttachGeminiRequestRejectsUnknownChatToolChoice`、
  `TestAttachGeminiRequestKeepsLossDiagnosticForOtherSources`；宿主
  `relay/channel/gemini/stage6_parity_test.go` 的
  `TestConvertOpenAIRequestRejectsOpaqueChatToolChoice`。
- 保留项：converter 内直调的 `sharedgemini.OpenAIToolChoiceToConfig`（未知字符串
  静默映到 `AUTO`、非 function 对象返回 nil）保持上游形态——生产路径上 toolconv
  先把 tools 摘出，`if textRequest.Tools != nil` 分支取不到工具，该映射只在直调
  converter 时可达，未打补丁。

### P-4.35 oai→Gemini 请求：`extra_body` 的 thinking_budget 派生 include_thoughts

- 落点：`relaykit/relayconvert/internal/oai_chat/to_gemini_chat_req.go` 的
  `extra_body.google.thinking_config.thinking_budget` 分支。
- 语义：旧基线由预算符号派生 `include_thoughts`（`>0` 为 true、`<=0` 为 false），
  随后显式 `include_thoughts` 键覆盖；上游形态只写 `thinkingBudget`，探针实证
  产物是 `{"thinkingConfig":{"thinkingBudget":2048}}`。Gemini 的
  `includeThoughts` 默认 false，只给 `thinking_budget` 的请求因此不再回传思考摘要，
  而 thinking 历史回传是本迁移的保留能力，故补回派生（在 `ApplyThinkingConfig`
  之前写入，原生配置带强度时该函数只补可移植字段、不会覆盖它）。
- 测试：`oai_chat/to_gemini_chat_req_test.go` 的
  `TestGeminiRequestDerivesIncludeThoughtsFromThinkingBudget`（5 例：正预算、0、
  负预算、显式 false 覆盖、0 预算 + 显式 true）；宿主
  `TestConvertOpenAIRequestDerivesIncludeThoughtsFromThinkingBudget`。
- 未补回：旧基线用 `if !strings.HasSuffix(upstreamModelName, "-nothinking")` 把
  整个 `extra_body` 思考块与 `adaptorWithExtraBody`（抑制 `ThinkingAdaptor`）绑在
  一起。新架构由宿主填充器 `ApplyReasoningModelSuffix` 与 `reasoning` 渲染器接管
  后缀（设计稿 12.19 定案 A、§3.1「思考等级渲染采用上游」），该门与抑制标志都失去
  对应物，属采用上游行为，记在 CR §七，不作补丁。

### P-4.36 oai→Gemini 请求：非正数 max tokens 不下发

- 落点：同文件的 `MaxCompletionTokens`/`MaxTokens` 映射。
- 语义：旧基线是 `if maxTokens := textRequest.GetMaxTokens(); maxTokens > 0`，
  即 `max_completion_tokens` 非零优先、否则回退 `max_tokens`，且 0 视为未指定；
  上游按指针判空，探针实证 `max_completion_tokens=0` + `max_tokens=100` 下发
  `maxOutputTokens: 0`（丢掉 100），`max_tokens=0` 下发 `maxOutputTokens: 0`
  （旧基线省略该字段）。改回 `GetMaxTokens()` 形式（`relaykit/dto` 已有该方法，
  `to_claude_messages_req.go` 同样写法）。
- 测试：`TestGeminiRequestSkipsNonPositiveMaxTokens`（3 例）；宿主
  `TestConvertOpenAIRequestSkipsZeroMaxTokens`。

### P-4.37 oai→Gemini 请求：system/developer 多段 text 以换行连接

- 落点：同文件的 `role == "system" || role == "developer"` 分支。
- 语义：旧基线对每个 text part 单独入列、最后 `strings.Join(systemContent, "\n")`，
  缺省 content 不入列；上游用 `message.StringContent()`，一条消息内的多个 part 被
  无分隔拼接（探针实证 `"rule1rule2"`），且缺省 content 记成空串导致
  `systemInstruction` 出现空 part。改为按 `ParseContent()` 逐 part 入列并只取
  `ContentTypeText`（非 text 的拒绝仍由宿主 guard 承担，见 §9.2.5 #6）。
- 测试：`TestGeminiRequestJoinsSystemTextPartsWithNewline`、
  `TestGeminiRequestSkipsSystemMessageWithoutContent`；宿主
  `TestConvertOpenAIRequestJoinsSystemTextPartsWithNewline`。

### P-4.38 oai→Gemini 请求：tool 结果为 JSON null 时保留 content 键

- 落点：同文件的 tool/function 分支。
- 语义：内容是 `"null"` 时 `Unmarshal` 成功但 map 仍为 nil，旧基线有
  `if contentMap == nil { contentMap = map[string]any{"content": nil} }` 兜底；
  上游形态没有，探针实证发出 `"response": null`。补回兜底守卫。
- 测试：`TestGeminiRequestKeepsContentKeyForNullToolResponse`；宿主
  `TestConvertOpenAIRequestKeepsContentKeyForNullToolResponse`。

### 批 6 复评的 Claude 方向与测试有效性补丁（P-4.39–P-4.40）

阶段 6 复评的两路（Claude 方向语义对齐、测试有效性）都在生产形态上发现了
阶段 6 首轮遗漏的行为缺口或测试空洞；裁定与采用上游清单见
`docs/reviews/CR-RELAYKIT-STAGE6-2026-12-18.md` §八。

### P-4.39 toolconv Claude 挂载：Chat 的 search_context_size 派生 max_uses

- 落点：`relaykit/relayconvert/internal/toolconv/encode.go` 的
  `attachClaudeRequest` `KindWebSearch` 分支、新增
  `claudeMaxUsesFromSearchContextSize`，`claudeWebSearchDiagnostics` 增加
  `searchContextSizeMapped` 参数。
- 语义：旧基线把 Chat 的 `web_search_options.search_context_size` 映射为 Claude
  `web_search` 工具的 `max_uses`（low/medium/high = 1/5/10）。P-4.33 的
  converter 级映射在生产不可达：`ExtractRequest` 先把 `web_search_options` 摘出并
  置空，converter 拿不到它；复评探针实证 `search_context_size: "high"` 的请求在
  修复前到达上游时工具无 `max_uses`，且带一条 `unsupported_search_context_size`
  诊断（"max_uses is deliberately not inferred"）。修复后：`set.Source` 为 Chat
  且条目没有显式 `MaxUses` 时按词表派生（显式 `max_uses` 优先，Claude 原生来源
  不受影响）；派生成功后不再发该诊断，未识别的值（如 `huge`）保留诊断且不写
  `max_uses`。宿主 `relay/helper/valid_request.go` 的 size 词表校验与默认
  `medium` 未动。
- 测试：`relaykit/relayconvert/internal/toolconv/claude_attach_websearch_test.go`
  的 `TestAttachClaudeRequestMapsChatWebSearchOptions`（1/5/10、user_location
  透传为 `{"type":"approximate",...}`、无诊断）与
  `TestAttachClaudeRequestKeepsLossDiagnosticForUnmappedContextSize`；宿主
  `relay/channel/claude/web_search_options_test.go` 的
  `TestConvertOpenAIRequestToClaudeMapsSearchContextSizeToMaxUses`（low/medium/high
  三例）与 `...MapsSearchUserLocation`。
- 反向验证：把派生条件加 `false` 后先跑测试 →
  `TestAttachClaudeRequestMapsChatWebSearchOptions` 4 个子例红在诊断断言
  （仍出现 `unsupported_search_context_size`），宿主
  `TestConvertOpenAIRequestToClaudeMapsSearchContextSizeToMaxUses` 3 个子例红在
  `max_uses` 不等；`...KeepsLossDiagnosticForUnmappedContextSize` 与
  `...KeepsLossDiagnosticForOtherSources` 不受影响。还原后全绿。

### P-4.40 宿主接线：service/request_converter 经 context 包装恢复 *gin.Context

- 落点：`service/request_converter.go`（宿主文件，非 relaykit 源码）：
  新增 `ginContextKey`/`withGinContext`/`ginContextFrom`；`init` 里
  `realymedia.ResolveBase64Data` 钩子改用 `ginContextFrom(ctx)`；
  `ConvertRequest`/`ConvertRequestByID`/`ConvertRequestVia` 把 `withGinContext(c)`
  传给 `relayconvert.ConvertRequest*`。
- 原因：relaykit 的媒体解析经 `realymedia.ResolveBase64Data(c context.Context, ...)`
  调回宿主钩子，而上游链路会把传入的 context 再包一层（如
  `convdiag.WithCollector(c)` 的 `context.WithValue`）。钩子原来直接做
  `ctx.(*gin.Context)` 断言，包装后恒为 false → `c=nil` → `service.GetBase64Data`
  跳过请求内 context 去重与 `registerSourceForCleanup`，请求结束的
  `CleanupFileSources` 收不到登记（磁盘缓存降级为 10 分钟兜底扫描、请求内重复
  base64 反复解码）。阶段 4 接线起即存在，不是阶段 6 引入。
- 语义：`withGinContext(nil)` 返回 `context.Background()`；非 nil 时以
  `context.WithValue(c, ginContextKey{}, c)` 保留原 context 行为并把断言目标放进
  value；`ginContextFrom` 先走 `ctx.(*gin.Context)` 快速路径（未包装时零开销），
  再查 value。
- 测试：`service/request_converter_gin_context_test.go` 的
  `TestConvertRequestRecoversGinContextForMediaResolver`：gin 测试上下文 +
  `data:image/png;base64,...` 的 `image_url` 请求走 `ConvertRequest`，断言
  `constant.ContextKeyFileSourcesToCleanup` 在 gin 上下文里出现。
- 反向验证：修复前跑同一用例 → `Should be true` 失败（文件源未登记）；修复后
  通过。

### 批 6 的宿主入口与 golden 合并

- 宿主测试入口：新增 `relay/channel/claude/request_conversion_helper_test.go` 的
  `convertOpenAIRequestToClaude`，按生产顺序先跑
  `relay/helper.ApplyReasoningModelSuffix`（思考等级后缀解析，12.19 填充器）
  再调 `Adaptor.ConvertOpenAIRequest`，因此旧实现里由 converter 自己做的
  `-thinking` 裁剪现在由填充器承担。
- golden 合并：本地独有的 DeepSeek 门控用例并入
  `relaykit/relayconvert/golden_test.go` 的 `TestGoldenClaudeReasoningGate`
  （复用该文件的 `marshalGolden`/`checkGolden`/`checkStreamEventsGolden`/
  `deepCopyFixture` 助手，不复制同名符号），新增
  `testdata/golden/{response,stream}/openai_to_claude_deepseek.golden.json` 与
  `..._reasoning_suppressed.golden.json`。两个 `_deepseek` 快照与宿主
  `service/testdata/golden` 下阶段 4 记录的快照逐字节一致（response 文件全等、
  stream 的 events 数组全等）。宿主 `service/convert_golden_test.go` 保留，
  继续钉宿主 `RelayInfo` + 真实 `model_setting` 的入口形态。

### P-4.41 全维度评审修复：响应转换的严格语义与可用性补丁

本轮来自 `feat/relaykit-migration` 全维度评审（第 1 轮）的独立复核，逐条按
9.1/9.2 裁定「保留本地严格性」与「不可用输入显式报错」修入。

- `relaykit/relayconvert/internal/claude_messages/to_oai_chat_resp.go`：
  `tool_use` 的 `input` 缺失时归一为 `{}` 而非 `null`（与请求方向 P-4.16
  同口径）；thinking 字段的死赋值删除，只有一个生效的写入点。
- `relaykit/relayconvert/internal/gemini_chat/to_oai_chat_resp.go`：
  `isToolCall` 从 candidates 循环外移入循环内，避免一个候选的工具调用污染
  后续纯文本候选的 `finish_reason`；无参数的 `functionCall` 产出 `{}` 而非
  `null`，且 Marshal 失败不再静默丢整个工具调用；
  `UsageFromGeminiMetadata` 补 VIDEO 模态并把纯图片 prompt 的 TEXT 回填加
  `ImageTokens == 0` 守卫，与宿主 `buildUsageFromGeminiMetadata` 一致。
- `relaykit/relayconvert/response_registry.go`：Gemini→Chat 的 usage 只在
  `HasGeminiUsageMetadataTokens` 为真时构造，剔除无 usage 帧时用本地估计
  prompt 伪造 usage 的路径，与状态机无状态分支同口径。
- `relaykit/relayconvert/internal/toolconv/decode.go`：畸形
  `functionDeclarations`（非数组、非对象条目）显式报错，不再静默丢弃工具
  声明；`encode.go` 的无 schema 函数工具不再输出 `"parameters": null`。
- 测试：`claude_messages/tool_use_arguments_test.go`、
  `gemini_chat/response_strictness_test.go`、`toolconv/strict_declarations_test.go`、
  `relayconvert/gemini_usage_test.go`；全部先跑红再修绿，反向验证含
  registry 估计 usage 注入（关掉门控后测试报 `PromptTokens:42`）。
- 宿主配套：`relay/channel/claude/relay-claude.go` 的
  `ValidateClaudeResponseForOpenAI` 拒绝非对象 `tool_use.input`；
  `service/openai_to_gemini_strict.go` 非流式改 `ParseToolCallsStrict`，流式补
  `tool_call.type` 校验（必须 string 且为 function）、并行缺 index 与负
  index 报错，均有先红后绿用例。

## 五、改动清单中尚未落地的行

以下行来自设计稿的改动清单，落地时移入第一节或第二节并补真实落点。

| # | 改动 | 落点 | 阶段 | 状态 |
|---|---|---|---|---|
| 1 | content block switch 加 `case "thinking"`、非 assistant role 门控、补 `default:` 显报错 | `relayconvert/internal/claude_messages/to_oai_chat_req.go`、`to_oai_responses_req.go` | 4 | 已落地（见 P-4.2） |
| 2 | DTO presence 保真（本地既有实现带进 relaykit） | `relaykit/dto/openai_request.go`（`StreamOptions`/`Reasoning`/`OpenAIResponsesRequest` 的 `Extra` + 未导出 presence 字段） | 2 | 已落地（见 P-2.1） |
| 3 | 响应方向 reasoning 暴露门控（在索引分配之前） | `relayconvert/internal/oai_chat/to_claude_messages_resp.go` 流式与非流式两条入口 | 4 | 已落地（见 P-4.3） |
| 4 | `convmeta.Options` 新增钩子字段 `RetainEmptyReasoning`、`RetainReasoningInClaudeResponse` | `relayconvert/convmeta/options.go` | 4 | 已落地（见 P-4.1） |
| 5 | think 标签剥离纯函数迁入 | 新增文件（宿主 `service/convert.go` 原样移入） | 4 | 已落地（见 P-4.2，`think_tags.go`） |
| 6 | `ParseContentStrict`/`ParseToolCallsStrict` 迁入 | `relaykit/dto/openai_request.go` | 2 | 已落地（见 P-2.1） |
| 7 | `EffectiveTools()` 及缓存字段 | `relaykit/dto`（`openai_request.go` 的 4 个缓存字段 + `responses_tools.go` 的 `EffectiveTools`） | 2 | 已落地（见 P-2.1、P-2.8） |
| 8 | 4 个本地专有 `ErrorCode` 与 2 个判定函数 | `relaykit/types` | 1 | 已落地（见 P-1.3） |
| 9 | 上游两条依赖「无条件暴露 reasoning」的测试保持绿 | `internal/oai_chat/to_claude_messages_resp_test.go` | 4 | 已落地（验证条件满足，见 P-4.3） |
| 10 | schema 归一化改回本地严格语义（补 error 返回与 `type` 非 string 校验） | `relayconvert/internal/shared/claude/schema.go` | 4 | 已落地（见 P-4.4） |
| 11 | 媒体分派补齐（`ContentTypeFile` 独立 case、`text/*`、不支持 MIME 报错、`ToFileSource()==nil` 报错、MIME 归一化） | `relayconvert/internal/oai_chat/to_claude_messages_req.go` | 4 | 已落地（见 P-4.5） |
| 12 | finish_reason 严格语义注入 | 定案 B：`relaykit/reasonmap` 零改动 | 4 | 不适用 |
| 13 | 共享助手 `stopReasonOpenAI2ClaudeStrict` + `openAIFinishReasonToGemini` 迁出 | `service/finish_reason_strict.go`（含 5 个 Normalize* 包装） | 4 | 已落地（批 2） |
| 14 | 填充器 A1–A5 移植 + A6 保持本地实现 | 宿主侧文件（见下 A1–A6 逐项） | 4 | 已落地（批 2） |
| 15 | `HasChannelMeta` | `convmeta.Meta` 接口方法，已在阶段 3 的 13 个方法之内 | 3 | 已核查，无需动作 |

### A1–A6 与 DeepSeek 例外（宿主侧差异，登记以便识别与上游的分叉）

| 项 | 内容 | 落点 | 状态 |
|---|---|---|---|
| A1 | 思考等级后缀解析 `ParseLegacyModelSuffix`（加性补齐，含私有助手 `splitModelNamespace`） | `setting/reasoning/suffix.go`（`ParseLegacyModelSuffix`、`ParseDeepSeekV4ThinkingSuffix`、`ParseOpenAIReasoningEffortFromModelSuffix`、`TrimEffortSuffixWithSuffixes`、私有 `splitModelNamespace`） | 已落地（批 2） |
| A2 | 宿主填充器 `relay/helper/reasoning_suffix.go` 保留 | `relay/helper/reasoning_suffix.go`（`ApplyReasoningModelSuffix`；内部只调用 `convmeta.Options.ShouldPreserveThinkingSuffix`，判定函数本体在 `setting/model_setting/global.go`：`ShouldPreserveThinkingSuffix`/`ShouldPreserveEffortTail`） | 已落地（批 2） |
| A3 | `ParseClaudeModelSuffix`/`ParseGeminiModelSuffix`/`ParseEffort` 经 `kitreasoning` 调用 | `setting/reasoning/suffix.go` | 已落地（批 2） |
| A4 | `model_setting.ShouldPreserveEffortTail` 与 `convmeta.Options.PreserveEffortTail` 接线 | `setting/model_setting/global.go:ShouldPreserveEffortTail` + `relay_info.go` 的 `ConvOptions()` 快照接线 | 已落地（批 2） |
| A5 | 请求改写入口 `relay/helper/model_modifier.go` 保留 | `relay/helper/model_modifier.go` | 已落地（批 2） |
| A6 | DeepSeek 空 thinking 的 UUID 形态 signature 豁免 | relaykit `claude_messages/to_oai_chat_req.go` 的 thinking 分支（经 `Options.IsDeepSeekModelName`，见 P-4.2） | 已落地（批 2，随补丁 1 收口） |
| 例外 | `IsDeepSeekModelName` 保留在宿主，不进 relaykit | `relay/common/deepseek_model.go`；`service/convert.go` 同名函数一行转发 | 已落地（批 2） |

## 六、dto-compat 的两个比较口径（阶段 2 有意重录）

阶段 2 把协议面整体搬进 `relaykit/dto`，宿主 `dto/` 只剩 6 个文件。dto-compat 的
「本地侧」若继续取 HEAD，比较对象就从「合并前的宿主 dto 全量」退化成「合并后剩下的
骨架」，七维计数会变成 `(0,0,0,7,0,0,0)`，不再表示任何东西。因此口径分两个：

**口径 1（门禁口径）：本地侧冻结在合并前的最后一个提交。**
`scripts/relaykit-dto-compat.sh` 的默认 `LOCAL_REF` 已写成
`c375b094ba42f3b479bb967a25330a255e562938`（该提交的 `dto/` 仍是 55 个 .go 文件），
`KIT_REF` 仍取钉点。命令、计数与设计文档 12.0.6/12.0.8 的自述一字未改：

```bash
KIT_REF=789c97019 scripts/relaykit-dto-compat.sh --strict
# 计数: fieldSet=33 tag=5 type=7 embed=0 order=4 sig=12 equiv=20
# strict: counts match the recorded expectation
```

`scripts/relaykit-gate-selfcheck.py` 的调用不需要额外传参（它只覆盖 `KIT_REF`），
2026-12-17 实测：自述计数 22 处全部一致，退出码 0。重钉上游时只改 `KIT_REF`：
计数变化即「上游相对我们合并源的漂移」，这正是这个门禁要报警的东西。

**口径 2（分叉口径）：本地侧也指 `relaykit/dto`，看我们相对钉点的分叉面。**

```bash
LOCAL_REF=HEAD LOCAL_DIR=relaykit/dto scripts/relaykit-dto-compat.sh
# 计数: fieldSet=18 tag=0 type=1 embed=0 order=1 sig=0 equiv=0
```

口径说明：该计数只统计「两侧同名类型」的差异，不含本地独有的 39 个类型，也不含
新增的 25 个文件；文件级分叉面看第一节的 `diff -rq` 清单。两个口径互补，不可互相替代。

2026-12-17 实测（本地 `relaykit/dto` 对钉点 `relaykit/dto`）：

- `fieldSet=18`：18 个共有类型的字段集合与钉点不同（本地多出的 presence 字段与本地专有字段）；
- `type=1`：`Tool.InputSchema`（钉点 `map[string]any`、本地 `json.RawMessage`），
  即设计稿 12.0.8 的 12 处类型差异中唯一保留本地形态的一处；
- `order=1`：`OpenAIResponsesCompactionRequest` 的共有字段声明顺序不同——
  本地在 `Instructions` 之后是 `ParallelToolCalls`、`Reasoning`、`ServiceTier`、
  `PromptCacheKey`、`PromptCacheOptions`、`PromptCacheRetention`、`Text`，
  钉点在 `Instructions` 之后直接接 `PreviousResponseID`、`Tools`；
- `tag`/`embed`/`sig`/`equiv` 均为 0：`tag=0` 说明本地新增的 `Extra` 与未导出
  presence 字段没有改变 JSON 形状，阶段 4 切换协议映射时要再复核这一点。

## 七、遗留项（阶段 2 未收口）

| 项 | 内容 | 落点 | 状态 |
|---|---|---|---|
| L-2.1 | 22 个渠道类型码与宿主 `constant.ChannelType*` 的一致性测试（`channel_type_codes.go` 的注释已承诺） | `dto/relaykit_channel_type_parity_test.go` | 已落地（阶段 2 收尾，22 项逐一断言；反向验证：把 kit 侧 `ChannelTypeDeepSeek` 改成 44 后该用例变红并点名 DeepSeek，改回 43 后恢复） |
| L-2.2 | 口径 2（分叉口径）尚未接入 `relaykit-gate-selfcheck.py`：接进去要新增一类声明与自述计数，属门禁自述体系改动 | `scripts/relaykit-gate-selfcheck.py` | 未做，阶段 7 重钉前补 |
| L-2.3 | `client_metadata` 类型化后，代码走 `request.ClientMetadata`、`Extra` 仅作兜底；现有用例只覆盖类型化路径，兜底路径无独立回归用例 | `controller/responses_native_tool_identity.go` | 未做 |
