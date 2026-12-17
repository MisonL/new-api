# CR-AI-TOOLS-SEARCH 阶段 2/3 交付与阶段 4 流式计数补齐（2026-12-18）

方案依据：`docs/architecture/ai-tools-search-support-plan-v2.md`（v2.4）阶段 2、3 与 §3.5 流式计数缺口。分支 `feat/ai-tools-search`（worktree `/Volumes/GLOWAY/code/new-api/ai-tools-search`）。

## 提交

| 提交 | 内容 |
|---|---|
| `af9363677` | 阶段 2 通道 A 三组显式端点（Kimi/Codex/CCR） |
| `42dd9a747` | 阶段 3 Claude web_search 边车仿真（通道 B） |
| `79d93c688` | 阶段 4 流式 `server_tool_use.web_search_requests` 计数补齐 |

## 阶段 2 通道 A（af9363677）

- `/coding/v1/search|fetch`（`enable_coding_endpoints`）：`search_mode` 未知忽略并记 `LogInfo`；`text_query` 必填；fetch 输出 `text/markdown; charset=utf-8`，正文 Markdown 回退纯文本。
- `/v1/alpha/search`（`enable_codex_standalone`）：`commands` 为按命令名索引的对象；`search_query` 上限 4、q 空 400、未知命令 501；逐条 `SearchWithChain`，首次失败停止并返回含 `search_query #N`、`okCount==0` 全额退款 502；部分成功按 `okCount` 结算不退款（M2）。
- `/v1/code/sessions/:sessionId/worker/web-search|web-fetch`（`enable_worker_endpoints`）：业务失败 HTTP 200 + `error:{error_type,error_message}`，`error_type` 取 `ProviderError.Class`（`-`→`_`）并校验 `^\w{1,64}$`、非法回退 `search_error`；`search_profile` 忽略记日志；sessionId 不入日志。
- 公共前置 `prepareSearchEndpoint(c, gate, count)`：总开关 `enabled` 优先，404 JSON；`UsingGroup=="auto"` 400（通道 A/D 不挂 Distribute，方案 §3.5 定案）；价格快照 + `ComputeSearchQuota(count)` + `ReserveSearchQuota`。
- `TokenAuth` 的 `x-api-key` 映射扩展到 `/v1/code/sessions/*/worker/*`（仅 CCR 路径，`/coding/v1/*` 仍只认 Authorization，有测试钉住不扩大）；`/coding` 加入 `isRelayNotFoundPath`。

## 阶段 3 Claude 边车（42dd9a747）

- `relay/claude_search_sidecar.go`：三条件识别（单 `web_search*` 工具 + `tool_choice.type=tool` 且 name 一致 + 单条 user 消息前缀 `Perform a web search for the query:`），不依赖 system 提示词。
- 钩子位于 `controller/relay.go` 重试循环内、`IsStream` 恢复之后、模型预扣与 `addUsedChannel` 之前：成功返回 nil（无 use_channel、无渠道 used_quota、无上游请求），失败 `break` 返回带 `SkipRetry` 的 `NewAPIError`（非 ChannelError），由控制器 `writeRelayErrorResponse` 统一写 502 Claude 错误信封（未写帧）或补单个错误帧（已写帧）——边车绝不自己写错误体。
- 计费：自建可退款会话；`ReserveSearchQuota` → 搜索 → 写响应并 Flush 成功 → `SettleSearchQuota` 四腿（`RequestedCount=1, OkCount=1`）；仅 Provider 阶段失败（搜索失败、客户端中断、响应写出失败）退款。付费价断言：`web_search=10`、`QuotaPerUnit=500000` 时预扣=实收 5000，用户余额 100000→95000、request_count+1、日志一行、渠道零增量。
- 半开探针：命中后 `ReleaseChannelHealthProbe`；反向验证去掉该调用后，控制器 finalize 的 `MarkChannelHealthProbeSuccess` 会把状态清成 healthy，测试变红。
- `unmatched_tool_policy`：原生三渠道（Anthropic/AWS/Vertex）透传；其余默认 reject 400（文案注明边车形态）；strip 剥离 `tools`/`tool_choice` 后透传（`relay/claude_tool_rejection_test.go`）。
- SSE 事件序列 8 帧逐事件断言：`server_tool_use.id == web_search_tool_result.tool_use_id`、`input_json_delta.partial_json` 含字面键 `query`、无 `encrypted_content`。

## 阶段 4 流式计数（79d93c688）

- `HandleStreamResponseData` 在两条格式分支之前读 `usage.server_tool_use.web_search_requests`（message_delta.usage 与 message_start.message.usage 取较大值不累加），写 `claude_web_search_requests`；Claude 透传、OpenAI 转换与 AWS Bedrock 流式共用该函数，计费消费点 `service/text_quota.go:153`。反向验证：去掉消费块后测试红（实际 0，期望 2）。

## 验证

命令与结果（本机 worktree，Go 1.27.5 工具链）：

```
go vet ./controller/ ./router/ ./middleware/ ./relay/          # 退出 0
go test ./controller/ ./router/ ./middleware/ ./service/search/ ./relay/common/ ./common/ ./setting/operation_setting/ -count=1   # 全 ok
go test ./relay/ ./controller/ ./middleware/ ./router/ ./service/search/ -count=1   # 全 ok（含边车）
go test ./relay/channel/claude/ -count=1                       # ok
```

覆盖的验收条目（方案 §5 清单）：1-9、10（unmatched 分流）、11（非流式边车）、12（客户端中断）、13（结算失败注入，service 层已有测试）、19（Codex 部分成功）、20（跨配置校验，已有）、28/35/36 已在阶段 1b。

## 未覆盖 / 留待后续

- 真实 Claude Code / Codex / Kimi 客户端抓包实测（方案 §6 第 1-3、15 条）：需真实客户端与真实 key，未在本轮离线环境执行；字段名依据仍为二进制字符串池证据。
- `ModelRequestRateLimit` 下边车占用模型请求额度的真实计数观测（方案阶段 3 清单）：需启用限流的运行环境实测，文档口径已按「接受该副作用」写入。
- 前端设置页（阶段 4 余项：搜索配置区、引擎测试/探测按钮、引擎状态/禁用入口）尚未开始。
- 通道 B 边车命中时的 `unmatched_tool_policy=strip` 对原生渠道不生效（原生渠道先走透传分支）——按方案语义（strip 仅非原生渠道）为预期行为。

## 可复用经验

- 同一 `httptest.ResponseRecorder` 只能写一次状态码：多请求断言要拆子测试或各自 setup，否则第二次写入的 413 会被吞成 200 假象。
- `splitTokenKey` 以 `-` 分段：测试 token key 不能含连字符（否则 `WHERE key = "ccr"` 查无此行）。
- middleware 限流测试的 limiter 在路由构造时固化：验证关闭语义必须重建 router，不能中途改开关。
- 递归/组装型 `gzip` 请求在 handler 前经过 `DecompressRequestMiddleware`（引擎级 `router.Use`），64KB 上限因此作用于解压后大小；测试可用 `gin.New()+engine.Use` 复现。
- 半开探针可由 `service.ObserveChannelHealthFailure` + `miniredis.FastForward` + `EvaluateChannelHealthSelection` 在测试内完整驱动，无需内部状态构造。
