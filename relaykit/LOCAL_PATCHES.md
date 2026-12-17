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

差异清单（与钉点的机械对比，`diff -rq` 口径）：

```
Only in relaykit: VERSION
Only in relaykit/types: claude_error_code_test.go
Only in relaykit/types: error_test.go
Only in relaykit/types: error_type_vocabulary_test.go
Files relaykit/relayconvert/kitutil/json.go differ
Files relaykit/relayconvert/kitutil/mask.go differ
Files relaykit/types/error.go differ
```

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
  （本次改写 269 个宿主文件：258 个纯迁出符号、11 个同时用到保留符号的文件拆成
  `hosttypes` + `relaykit/types` 两个 import、2 个单行 import 文件）。

## 二、改动清单中尚未落地的行

以下行来自设计稿的改动清单，落地时移入第一节并补真实落点。

| # | 改动 | 落点 | 阶段 | 状态 |
|---|---|---|---|---|
| 1 | content block switch 加 `case "thinking"`、非 assistant role 门控、补 `default:` 显报错 | `relayconvert/internal/claude_messages/to_oai_chat_req.go`、`to_oai_responses_req.go` | 4 | 计划中 |
| 2 | DTO presence 保真（本地既有实现带进 relaykit） | `relaykit/dto/*` | 2 | 计划中 |
| 3 | 响应方向 reasoning 暴露门控（在索引分配之前） | `relayconvert/internal/oai_chat/to_claude_messages_resp.go` 流式与非流式两条入口 | 4 | 计划中 |
| 4 | `convmeta.Options` 新增钩子字段 `RetainEmptyReasoning`、`RetainReasoningInClaudeResponse` | `relayconvert/convmeta/options.go` | 4 | 计划中 |
| 5 | think 标签剥离纯函数迁入 | 新增文件（宿主 `service/convert.go` 原样移入） | 4 | 计划中 |
| 6 | `ParseContentStrict`/`ParseToolCallsStrict` 迁入 | `relaykit/dto/openai_request.go` | 2 | 计划中 |
| 7 | `EffectiveTools()` 及缓存字段 | `relaykit/dto` | 2 | 计划中 |
| 8 | 4 个本地专有 `ErrorCode` 与 2 个判定函数 | `relaykit/types` | 1 | 已落地（见 P-1.3） |
| 9 | 上游两条依赖「无条件暴露 reasoning」的测试保持绿 | `internal/oai_chat/to_claude_messages_resp_test.go` | 4 | 计划中（验证条件） |
| 10 | schema 归一化改回本地严格语义（补 error 返回与 `type` 非 string 校验） | `relayconvert/internal/shared/claude/schema.go` | 4 | 计划中 |
| 11 | 媒体分派补齐（`ContentTypeFile` 独立 case、`text/*`、不支持 MIME 报错、`ToFileSource()==nil` 报错、MIME 归一化） | `relayconvert/internal/oai_chat/to_claude_messages_req.go` | 4 | 计划中 |
| 12 | finish_reason 严格语义注入 | 定案 B：`relaykit/reasonmap` 零改动 | 4 | 不适用 |
| 13 | 共享助手 `stopReasonOpenAI2ClaudeStrict` + `openAIFinishReasonToGemini` 迁出 | 宿主新文件（不进 relaykit） | 4 | 计划中 |
| 14 | 填充器 A1–A5 移植 + A6 保持本地实现 | 宿主侧文件（见下 A1–A6 逐项） | 4 | 计划中 |
| 15 | `HasChannelMeta` | `convmeta.Meta` 接口方法，已在阶段 3 的 13 个方法之内 | 3 | 已核查，无需动作 |

### A1–A6 与 DeepSeek 例外（宿主侧差异，登记以便识别与上游的分叉）

| 项 | 内容 | 落点 | 状态 |
|---|---|---|---|
| A1 | 思考等级后缀解析 `ParseLegacyModelSuffix`（加性补齐，含私有助手 `splitModelNamespace`） | `setting/reasoning` | 计划中（阶段 4） |
| A2 | 宿主填充器 `relay/helper/reasoning_suffix.go` 保留 | `relay/helper/reasoning_suffix.go` | 计划中（阶段 4） |
| A3 | `ParseClaudeModelSuffix`/`ParseGeminiModelSuffix`/`ParseEffort` 经 `kitreasoning` 调用 | `setting/reasoning/suffix.go` | 计划中（阶段 4） |
| A4 | `model_setting.ShouldPreserveEffortTail` 与 `convmeta.Options.PreserveEffortTail` 接线 | 宿主 `setting/model_setting` + relaykit 字段（第 4 行） | 计划中（阶段 4） |
| A5 | 请求改写入口 `relay/helper/model_modifier.go` 保留 | `relay/helper/model_modifier.go` | 计划中（阶段 4） |
| A6 | DeepSeek 空 thinking 的 UUID 形态 signature 豁免 | 宿主 `service/convert.go` 的 thinking 分支 | 计划中（阶段 4） |
| 例外 | `IsDeepSeekModelName` 保留在宿主，不进 relaykit | 宿主 | 计划中（阶段 4） |
