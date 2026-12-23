# CR：块级 `<thinking>` 标签提取与 OpenAI 协议路径接入（2026-12-23）

## 背景

生产渠道 222（straitapi，OpenAI 兼容，模型 `deepseek-v4.1-flash`）在长上下文里偶发把整段推理写进 `content`，用 `<thinking>...</thinking>` 包住，而不是返回 `reasoning_content`。dsh 会话文件（`session.v4.jsonl.zstd`）里能直接看到这些 `text` 块；直连上游探针正常返回 `reasoning_content`，说明是模型偶发行为。

网关侧原有两处缺口，导致原文显示在客户端界面上：

1. `relay/common/think_tag.go` 的 think 标签抽取只认 ` think`/`</think>` 与 DeepSeek V3 全角闭合形式，不认 `<thinking>`/`</thinking>`。
2. OpenAI 协议客户端（dsh / dsh-tui 走 `/v1/chat/completions`）的响应路径没有接抽取：流式 `HandleStreamFormat` 的 `RelayFormatOpenAI` 分支直接原样转发，非流式 `OpenaiHandler` 也不调用 `ExtractThinkTags*`；只有 Claude/Gemini 客户端路径接了。

## 改动

### 块级 `<thinking>` 识别

`relay/common/think_tag.go`：

- 新增 `thinkTagOpenThinking` / `thinkTagCloseThinking`，只在内容开头（允许前导空白）或紧接上一个块之后识别；正文里对这对标签的引用（前面已有可见文本）按原文保留，避免把讨论标签的普通回答改写。
- 未闭合的块按「不是标签」处理，原样输出；`ThinkTagStreamSplitter` 记录 `openTag`，流尾 `Flush` 按原始开标签字节归还，`visibleHasText` 与 `SplitThinkTaggedContent` 的块首规则保持一致。
- `SplitThinkTaggedContent` 与 `ExtractThinkTagsFromMessage` 的预筛同步接受 `<thinking>`。

`service/convert.go` 的 `splitThinkTaggedText`（Claude 请求历史转 OpenAI）同样识别块级 `<thinking>`，规则与响应侧一致；原先「`<thinking>` 不算 think 标签」的用例改为钉住「正文中的 `<thinking>` 引用保持可见」。

### OpenAI 协议路径接入

- `relay/channel/openai/helper.go`：`HandleStreamFormat` 的 `RelayFormatOpenAI` 分支在非 `thinking_to_content` 时逐帧调用 `ExtractThinkTagsFromChatChunk`；`HandleFinalResponseWithError` 的 OpenAI 分支在 usage/[DONE] 之前释放仍被 splitter 缓冲的字节（覆盖末帧走 `HandleStreamFormat` 的渠道路径）。
- `relay/channel/openai/relay-openai.go`：`OaiStreamHandler` 的末帧被压后到流结束才下发，这里补一次提取与 `FinishThinkTagStream`，把跨帧、未闭合、标签前缀等缓冲字节并入末帧；非流式 `OpenaiHandler` 对 OpenAI 客户端调用 `ExtractThinkTagsFromTextResponse`，仅在确有改写时重新序列化响应体。
- `thinking_to_content` 渠道是运维显式要求把推理写成带标签正文的开关，所有新增提取都跳过它。

## 验证

Go 1.27.5，工作树 `/Volumes/Work/code/new-api`：

```
gofmt -l relay/common/think_tag.go relay/common/think_tag_test.go service/convert.go service/convert_claude_request_test.go relay/channel/openai/helper.go relay/channel/openai/relay-openai.go relay/channel/openai/think_tag_openai_format_test.go
go vet ./relay/common ./service ./relay/channel/openai
go test -count=1 ./relay/common ./service ./relay/channel/openai
```

三条命令退出码均为 0；`go test` 输出三个包 `ok`。

反向验证：临时移除 `helper.go` 的 OpenAI 分支提取、`relay-openai.go` 的末帧提取/flush 与非流式提取后，`TestOaiStreamHandlerExtractsBlockThinkingForOpenAIClient`、`TestOaiStreamHandlerFlushesUnterminatedBlockThinkingForOpenAIClient`、`TestOpenaiHandlerExtractsBlockThinkingForOpenAIClient` 三条用例按预期变红，恢复后转绿；两个 `thinking_to_content` 开关用例保持通过。

新增用例：

- `relay/common/think_tag_test.go`：块级成对/连续块提取、正文引用与未闭合保持可见、流式跨帧重装与未闭合回吐、`ExtractThinkTagsFromChatChunk`。
- `service/convert_claude_request_test.go`：Claude 历史中的块级 `<thinking>` 提取与正文引用保留。
- `relay/channel/openai/think_tag_openai_format_test.go`：OpenAI 协议流式提取（跨帧）、未闭合块末帧 flush、非流式提取与两条 `thinking_to_content` 开关用例。

## 端到端验收（2026-12-23 补）

一次性私有网关实例 + 本地上游替身，跑通了从 HTTP 入站到上游回包的完整链路。

环境（验证后已全部清理：临时进程、临时端口 3002/3999、临时 SQLite 库与令牌、`dist` 临时元数据文件）：

- 二进制由 `go build` 自当前 HEAD `9ee8dc4ba` 产出，`--build-info` 实测 `version=v1.3.0 commit=9ee8dc4ba115215ceafa2a9f0aa216d00bdabdc6`。
- 独立 SQLite 库（`SQL_DSN` 与 `REDIS_CONN_STRING` 置空），不复用隔离开发环境的 PostgreSQL/Redis，避免影响其他会话；渠道与令牌通过管理端接口创建。
- 上游替身是本地 OpenAI 兼容服务，把整段思考写进 `content`：`<thinking>reasoning</thinking>answer`，且不返回 `reasoning_content`，与渠道 222 的上游形态一致。
- 基线 A（直连替身，绕过网关）：`content='<thinking>reasoning</thinking>answer'`、`reasoning_content` 缺失、响应含字面标签。这就是用户报的现象。

结果 B（经网关，同一条上游回包）：

- `POST /v1/chat/completions` 非流式：HTTP 200，`content='answer'`、`reasoning_content='reasoning'`，整个响应 JSON 中不再出现 `<thinking>` 字面量，usage 与 `finish_reason` 正常。
- `POST /v1/chat/completions` 流式：共 6 帧，`content` 增量合计 `'answer'`、`reasoning_content` 增量合计 `'reasoning'`，原始 SSE 文本无字面标签；`finish_reason=stop` 帧与 usage 终止帧顺序未变。上游替身刻意把开标签拆成 `<thinking>re` 与 `asoning</thinking>answer` 两帧，验证了跨帧重装。
- `POST /v1/messages` 流式（Claude 入站协议）：`content_block_start` 依次为 `thinking`、`text`，`thinking_delta` 为 `reasoning`、`text_delta` 为 `answer`，原始 SSE 无字面标签。

未覆盖：真实渠道 222 的 A/B 需生产发布后复测；本轮上游是本地替身，不等于真渠道契约验收；`thinking_to_content` 渠道与 dsh/Claude Code 真机客户端只在单测层面覆盖，未在端到端复测。

## 边界

- 端到端用的是本地替身上游与私有实例，真实 222 渠道的复验要等发布；生产发布需用户明确授权。
- 只处理完整成对的 `<thinking>`；未闭合块按原文保留（与既有 ` think` 规则一致），客户端仍会看到未闭合标记。
- 未改动 Claude/Gemini 路径已有的逐帧提取与终端 flush 逻辑。
