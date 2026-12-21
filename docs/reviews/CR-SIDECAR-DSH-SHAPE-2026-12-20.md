# CR：Claude 边车接纳 dsh 内置 web 搜索形态（2026-12-20）

方案依据：`docs/architecture/ai-tools-search-support-plan-v2.md`（v2.4）§3.4 通道 B 边车识别条件。分支 `feat/sidecar-dsh-shape`（worktree `/Volumes/GLOWAY/code/new-api/ai-tools-search`，base `origin/dev` = `7835df04d`）。

## 背景

dsh（DeepSeek harness CLI）内置 web 搜索的 provider 是 `@deepseek-ai/dsh-web-search-deepseek`（`DeepSeekSearchProvider`）。它向 `{baseURL}/messages` 发出的请求与边车同形，但有两处差异：

| 条件 | Claude Code 边车 | dsh 内置 web 搜索 |
| --- | --- | --- |
| 工具 | 单个 `web_search_20250305` | 相同 |
| 消息 | 单条 user 消息，以 `Perform a web search for the query:` 开头 | 相同 |
| `tool_choice` | `type=tool` 且 `name` 指向该工具 | **缺省** |

原识别条件要求 `tool_choice` 显式指向工具，因此 dsh 请求会落到「内置 web_search 工具只支持边车形态」的 400（非原生渠道默认 `unmatched_tool_policy=reject`），或者被 strip 后透传上游。dsh 自己的问题是 DeepSeek key 无效（`web_search 后端认证失效`），把它的 endpoint 指向网关后应复用网关的搜索后端；不接纳该形态就解决不了。

## 改动

`relay/claude_search_sidecar.go` 的 `matchClaudeSearchSidecar`：

- `tool_choice` 显式给出时仍要求 `type=tool` 且 `name` 等于工具名，其它显式取值（`auto`/`any`/别的工具）一律非边车，行为不变。
- `tool_choice` 缺省时，只有消息条件（单条 user 消息 + 固定前缀 + query 非空）也命中才算全匹配。消息不匹配时返回非边车（`claudeSidecarNoMatch`），保持原样透传，不改走 `unmatched_tool_policy`。

后者是关键的保守选择：带 `web_search` 工具但没写 `tool_choice` 的普通请求，此前是透传，改动后如果按 partial 处理会被默认策略改成 400 或被 strip——等于用一个客户端的新形态改坏另一批既有请求的路径。只有「缺省 `tool_choice` 且消息也命中」这组条件同时成立，才可以没有歧义地判定为边车。

同时更新了 partial 匹配的 400 文案（「`tool_choice` 缺省或指向该工具」），补了文件头注释。

回归测试 `TestMatchClaudeSearchSidecar/缺省 tool_choice 且消息命中视为边车形态`：

- 缺省 `tool_choice` + 命中前缀 → `claudeSidecarFullMatch`，query 正确；
- 缺省 `tool_choice` + 消息被改写 → `claudeSidecarNoMatch`（不是 partial）。

先红后绿：先加断言，此时缺省 `tool_choice` 返回 NoMatch，用例失败；改 `matchClaudeSearchSidecar` 后转绿。

## 文档

- `docs/architecture/ai-tools-search-support-plan-v2.md`：§3.4 识别条件 2 改为「`tool_choice` 指向该工具，或 `tool_choice` 缺省且消息条件命中」；客户端矩阵与架构图把 dsh 从「未覆盖」改为「通道 B 本地仿真（endpoint 指向网关）」；§6 推翻项 7 更新。
- `docs/operations/search-backend.md`：新增 §1.1 客户端形态，列出 Claude Code（默认/CCR）、dsh（缺省 `tool_choice`，把 endpoint 指向 `/v1/messages`）、Codex/Kimi/通用客户端各自的通道。

## 验证

单元测试（Go 1.27.5 工具链，本机 worktree）：

```
gofmt -l relay/claude_search_sidecar.go relay/claude_search_sidecar_test.go   # 无输出
go test ./relay/ -count=1                                                     # ok
```

端到端（隔离环境 `deploy/compose/dev-isolated.yml`，容器 `new-api-dev-isolated-new-api-1`，镜像按 HEAD 重建）：

- 用 dsh 自己的 provider 直接调用网关：`new DeepSeekSearchProvider(... baseURL: 'http://127.0.0.1:3001/v1' ...)`，`search({query: 'hello world'})` 返回 **8 条来源**，首条 `https://zh.wikipedia.org/wiki/Hello_World | Hello World - 維基百科，自由的百科全書`，`truncated: false`，耗时 3640ms。
- 计费证据（隔离库 `logs`）：id 436139，model `deepseek-v4.1-flash`，`prompt_tokens=0`、`completion_tokens=0`、`quota=5000`、type 2——本地工具按次计费，未消耗上游模型 token，证明请求由边车本地应答而非转发上游。
- 请求经 `x-api-key`（Anthropic 风格）认证，`middleware/auth.go` 转 Bearer，与 dsh 默认行为一致。

真实 dsh CLI 形状（2026-12-21 补充）：用本地抓包服务（`--patch` 覆盖 `web-search-deepseek.baseURL`）捕获 dsh 0.2.2-rc.5 `headless` 的 `tool-web` 路径实际请求。形状为：`tools` 恰好 1 个 `web_search_20250305`、`tool_choice` 缺省、`messages` 1 条 user 且 content 为 text 块数组（正文 `Perform a web search for the query: Hello World wikipedia`）、`thinking: {type: disabled}`、无 system。新增用例 `TestMatchClaudeSearchSidecar/dsh CLI 抓包形状` 用该 JSON 原文走 `dto.ClaudeRequest` 解码后断言 `claudeSidecarFullMatch` 与 query；反向验证：临时停用 text 块提取后该用例以 `NoMatch` 变红，恢复后转绿。

本次 CLI 实跑：抓包当时隔离容器运行的提交 `71026cd56`（另一会话的本地 dev 线）不包含本改动，因此改用本工作树构建的二进制在 3002 端口直接运行（宿主进程，PG/Redis 指向隔离实例的 5433/6380 端口），dsh 0.2.2-rc.5 `headless` 经 `--patch` 把模型与 `web-search-deepseek` 的 baseURL 都指向 3002，`web_search` 正常返回结果，代理报告首条 `Hello, world - Wikipedia` / `https://en.wikipedia.org/wiki/Hello,_world`。计费证据（隔离库 `logs`，id 436225）：`channel_id=0`、model `deepseek-v4.1-flash`、type 2、`prompt_tokens=0`、`completion_tokens=0`、`quota=5000`，Content 为「内置搜索本地执行：provider=searxng, 成功=1/1」；同轮模型回合走渠道 253 正常计费。宿主进程无法解析 `host.docker.internal`，测试窗口内把 `search_setting.providers` 的 searxng endpoint 临时改为 `127.0.0.1:8888`，结束后已恢复 `host.docker.internal:8888`。隔离容器更新到 dev 最新代码后可用容器直接复跑同一命令。

## 无效路径与边界

- 缺省 `tool_choice` + 消息不匹配：保持透传（非边车），有用例钉住。
- 显式 `tool_choice=auto`/`any`/指向别的工具：非边车，行为不变（既有用例覆盖）。
- 非原生渠道在 partial 匹配时仍按 `unmatched_tool_policy` 处理（默认 400，文案已加「`tool_choice` 缺省或指向该工具」）。
- dsh 的 endpoint 需要手动指向网关（`web-search-deepseek` 设置命名空间）；网关侧无法发现或改写客户端配置，这一跳由用户配置完成。
- 未验证：dsh 在流式禁用/启用两种模式下的完整交互（本轮只覆盖其 `search()` 非流式路径，与 dsh provider 实际调用的路径一致）；非流式错误信封与真实客户端仍与阶段 5 同一边界。

## 收尾

- 隔离环境搜索设置已恢复到基线（`search_setting.enabled=false`、`enable_anthropic_sidecar=false`、`timeout_ms=30000`、`total_timeout_ms=30000`、`max_fetch_chars=20000`、`fetch_timeout_ms=15000`、`multi_max_engines=3`）；期间发现的其他会话遗留改动按文档基线复位。
- 临时令牌与本地临时脚本已清理；生产未部署，发布需用户明确授权。
