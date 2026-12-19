# CR: relaykit 阶段 6 真实渠道验收（捕获阶段 + type-14 真实上游 + P-4.40 磁盘缓存线上观测）

采样时间：2026-12-19。执行分支：`feat/relaykit-migration`（基线 `7f5a49e17`，验收镜像 HEAD `9aff3af52`）。
依据：`CR-RELAYKIT-STAGE6-2026-12-18.md` §六「未连真实渠道端到端」边界。
约束：不动并行会话的 `new-api-dev-isolated`（3001）、不动生产；全部请求走独立验证栈。

## 一、验证栈与镜像

- 独立 compose project `relaykit-verify`（`deploy/compose/dev-isolated.yml` + 临时 env 覆盖）：new-api 3002、PostgreSQL 5434、Redis 6381、独立库 `new-api-relaykit-verify`、数据目录 `.dev-docker/runtime/relaykit-verify/`。验收结束已 `docker compose down` 并删除该数据目录与含密钥的临时文件，3002/5434/6381 已释放。
- 镜像 `new-api-local:relaykit-verify`：`scripts/build-docker-local.sh` 从分支 HEAD 构建。容器 `/new-api --build-info` 实测：`version=v1.2.1 commit=9aff3af52b6a2fa3240858889f70d6817f96a62f`。
- **镜像构建缺口（`9aff3af52` 修复）**：首次构建在 `go mod download` 失败：`reading relaykit/go.mod: open /build/relaykit/go.mod: no such file or directory`（根 `go.mod` 本地 `replace ./relaykit`）。修 `Dockerfile`（在 `COPY go.mod go.sum` 后补 `COPY relaykit/go.mod relaykit/go.sum ./relaykit/`，源码复制列表补 `COPY relaykit ./relaykit`）与 `Dockerfile.dev`（同样补 `ADD`）。`node --test scripts/dockerfile-contract.test.mjs` 19/19 通过后重建成功。该缺口合并前必然阻断镜像构建，属于迁移收口的一部分。
- 数据从 dev 库克隆（channels 41、abilities、users、tokens、options、models）。禁用全部 type-1 渠道（235,236,238,245,253）后，启用中的真实渠道只剩 5 个 type-14：244 napi.kid1412.qzz.io-136、248 api.futureppo.top、249 api.hcnsec.cn-136、251 api.tokenrouter.com-847、252 api.tokenrouter.com-136。
- V2 路由注意点：手工插入的 abilities 行需回填 `route_priority`、`route_weight_bps=10000`、`route_priority_configured=true`、`route_weight_bps_configured=true`，否则路由零流量（首见 503 `No available channel`）；改库后重启网关生效。

## 二、捕获阶段：网关实际发出的载荷（17/17 断言 PASS）

目的：证明验证镜像实际发出的转换后载荷符合 P-4.29–P-4.40。方法：本地捕获服务监听 3451（Claude）/3452（Gemini）并落 jsonl；验证库临时建 type-14/24 捕获渠道 264/265 指向 `host.docker.internal` 的捕获端口；捕获完成后停用（status=2）并删除 264 上误挂的 deepseek ability，再转入真实渠道阶段。驱动器 `/tmp/verify_capture.py`，17 个断言全部 PASS（首跑全 503 是上面的 V2 路由字段缺失，回填并重启后重跑通过）。

| 用例 | 断言（全部 PASS） | 捕获到的上游载荷 |
| --- | --- | --- |
| C1 | strict 透传、tool_choice any、disable_parallel_tool_use | `tools[0].strict=true`；`tool_choice={"type":"any","disable_parallel_tool_use":true}` |
| C2 | web_search 工具、max_uses=10、user_location | `web_search_20250305`，`max_uses=10`，`user_location.approximate`（Hangzhou/CN） |
| C3 | thinking 块存在、不伪造 signature | 历史 `reasoning_content` → 无 signature 的 `thinking` 块 |
| C4 | system 合并块 | system+developer → `system:[{"text":"rule A rule B"}]` |
| C5 | output_config.format | `response_format json_schema` → `output_config.format`（含 schema） |
| C6 | DeepSeek 空 thinking 块 | 多轮 tool_calls 历史 → 空 `thinking` 块 |
| C7 | 拒绝不透明 tool_choice | `tool_choice:"sometimes"` → HTTP 500 `convert_request_failed`，文案 `tool_choice "sometimes" is not supported by Claude/Gemini` |
| G1 | includeThoughts 派生 | `thinking_budget=2048` → `thinkingConfig{includeThoughts:true, thinkingBudget:2048}` |
| G2 | max tokens 回退 | `max_completion_tokens:0` + `max_tokens:100` → `maxOutputTokens=100` |
| G3 | 换行连接 | 多段 system + developer → `systemInstruction.parts[0].text="rule1\nrule2\nrule3"` |
| G4 | content 键保留 | tool 结果字符串 `"null"` → `functionResponse.response={"content":null}` |
| G5 | 拒绝不透明 tool_choice | `tool_choice:"sometimes"` → HTTP 500 `convert_request_failed` |

## 三、真实渠道第一轮：连通性与 Claude 模型（1/8 通过）

| 用例 | 目标模型 | 结果 |
| --- | --- | --- |
| R1 Claude 非流式基础 | anthropic/claude-sonnet-4.6 | 403（251 先 502，252 返回 403） |
| R2 Claude 流式 | 同上 | 403 |
| R3 strict + required + parallel=false | 同上 | 403 |
| R4 web_search_options | 同上 | 403 |
| R5 response_format json_schema | 同上 | 403 |
| R6 无签名 thinking 历史 | 同上 | 403 |
| R7 DeepSeek 空 thinking 回显（多轮 tool 历史） | deepseek-v4.1-flash | 200（248/249 502 后 252 成功），`usage_source=anthropic` |
| R8 glm-5.3-flash 基础 | glm-5.3-flash | 500 `No available channel`（244/249 均 502） |

- Claude 的 403 响应体是 Anthropic 协议错误（`type: permission_error`，`Insufficient balance for this model. Some gift credits may not apply.`，带 tokenrouter request id）：转换后的请求已到达真实 Anthropic 协议端点并被其解析，但渠道账户余额不支持该模型，拿不到 200 验收。
- 5 个真实 type-14 渠道在验证窗口内只有 252 可用。248/249/251 均失败于 `502 upstream transport interrupted: do request failed`，网关日志细节为 `Post "...": unexpected EOF`；容器内 wget 对 248/249/252 的 base URL 均能得到 HTTP 响应（404），即 TLS/TCP 可达，上游是在收到请求后断开响应。根因在渠道账户/上游侧，未再追查。
- 验证库 logs 表核对：每个请求按优先级 248→249→(251)→252 逐渠道 failover，成功行（type=2）全部落在 channel_id=252。

## 四、真实渠道第二轮：DeepSeek Anthropic 端点 11 例（全部通过）

11 例全部经同一条 OpenAI Chat → Claude 转换路径打到 #252 `deepseek-v4.1-flash`（Anthropic 协议端点，日志 `usage_source=anthropic`）。D6 首跑因 `max_tokens=64` 被模型推理耗尽而截断（`finish=length`，非协议拒绝），按同载荷 `max_tokens=1024` 重跑通过。

| 用例 | 载荷要点 | 结果 |
| --- | --- | --- |
| D1 | 非流式基础文本 | 200 `收到` |
| D2 | 流式基础文本 | 200，15 个 SSE chunk |
| D3 | `strict:true` + `tool_choice:"required"` + `parallel_tool_calls:false` | 200，`tool_calls=[get_weather]`，参数 `{"city":"杭州","unit":"c"}`，`finish=tool_calls` |
| D4 | `tool_choice:"none"` | 200，无 tool_calls |
| D5 | `tool_choice` 指定函数 | 200，`tool_calls=[get_weather]` |
| D6 | `response_format` json_schema | 200，`content={"name":"张三"}`（structured output 被遵守） |
| D7 | system + developer 合并 | 200 `等于2` |
| D8 | 历史 `reasoning_content`（无签名 thinking 块） | 200 `OK` |
| D9 | tool_calls 历史 + tool 结果（空 thinking 回显） | 200 |
| D10 | `web_search_options`（web_search_20250305 + max_uses=10 + user_location） | 200，端点接受该服务端工具声明 |
| D11 | thinking + tool 混合历史 + `tool_choice:"required"` | 200，`tool_calls=[get_weather]` |

单请求用量量级：prompt 35–385 tokens、completion ≤ 78 tokens（logs 表 type=2 行）。

## 五、P-4.40 磁盘缓存清理的线上观测（PASS）

- 配置：验证库 options 写入 `performance_setting.disk_cache_enabled=true`、`performance_setting.disk_cache_threshold_mb=1` 并重启网关（`disk_cache_path` 为空 → `os.TempDir()`，容器内即 `/tmp/new-api-body-cache`）。
- 请求：Chat `deepseek-v4.1-flash`，`image_url` 为 512×512 随机 PNG 的 data URL（base64 1,049,432 字节 ≥ 1 MiB 阈值）。0.3 秒轮询 `docker exec ... ls /tmp/new-api-body-cache`。
- 观测时间线：
  - 请求前：无缓存目录/0 文件。
  - t=0.27s：`body-cf0421e9-...tmp`（1,049,658 字节）出现——请求体磁盘缓存（`common.CleanupBodyStorage` 路径）。
  - t=0.79s：`file-d07c2b70-...tmp`（1,049,432 字节）出现——FileSource 磁盘缓存，即 P-4.40 所在路径（`ResolveBase64Data` → 宿主钩子 → `LoadFileSource` → `loadFromBase64`）。
  - 请求在此期间重试 248/249/251 后由 252 于 t=53.0s 前返回 HTTP 400（真实上游：`content block type 'image' is not supported by deepseek`，是 deepseek 端点不支持图片块的能力边界，不是转换失败）。
  - t=53.0s：目录归零，两个文件都被删除。
- 结论：`ginContextFrom` 恢复了 gin 上下文，`registerSourceForCleanup` 登记成功，请求结束 `middleware.BodyStorageCleanup` → `CleanupFileSources` 删除了 `file-*.tmp`。修复前 `ctx.(*gin.Context)` 类型断言失败（relaykit 转换链把 ctx 包成了 `context.WithValue`）→ nil gin ctx → 不登记 → 文件残留到 `CleanupOldDiskCacheFiles` 兜底。单测级反向注入（`ginContextFrom` 返回 nil 变红）见 STAGE6 CR §八。

## 六、未覆盖边界与保留项

- Claude 模型（anthropic/claude-sonnet-4.6）真实 200 验收被上游账户余额 403 阻断：R3–R6 在真实 Claude 上的接受与否未取得 200 证据（403 响应体为 Anthropic 错误格式，只能证明请求到达端点）。迁移前宿主转换器在同一真实渠道的表现未直接对照（未动 3001 并行会话环境）；源码对照：base `7f5a49e17` 的 `relay/channel/claude/relay-claude.go` 809–826 行同样生成不带 signature 的 thinking 块，P-4.30 与旧本地实现同形。
  **§八已用「映射模型 id」补做**：真实 Anthropic/Gemini 方言端点（本机 magpie 的 `qoder/ultimate`）两方向均取到 200；官方 api.anthropic.com 语义仍未验。
- 3 个 type-14 渠道（248/249/251）在验证窗口内全部 502 `unexpected EOF`，未取得其上游 200。
- 无真实 Gemini 渠道：Chat→Gemini 只完成捕获阶段载荷观测（G1–G5），未做真实上游接受性验收。
  **§八已补**：经 magpie 的 Gemini 方言端点跑通 10 例真实上游验收。
- 验证栈两轮（§一至§五 一轮、§八 一轮）结束后均已 `docker compose down`、删除数据目录与含密钥临时文件；验证镜像 `new-api-local:relaykit-verify` 留在本机，未推任何 registry。

## 七、结论

阶段 6 的「未连真实渠道」边界按当前环境能力收口：Chat→Claude 转换载荷在真实 Anthropic 协议端点（DeepSeek via tokenrouter #252）上 11 例接受性验收通过，覆盖 P-4.29–P-4.33、P-4.39 的关键载荷；P-4.40 在真实镜像上完成线上可观测验证；另修掉镜像构建缺口 `9aff3af52`。Claude 模型侧 200 验收、3 个 502 渠道与 Gemini 真实渠道因环境缺失（账户余额、渠道可达性、无 Gemini 渠道）登记为保留项。§八按「映射模型 id」补做了两个方向的真实方言端点验收，§九把 Chat/Claude/Gemini/Responses 四种入站协议在真实上游补全（23 例 200、2 例按设计被能力闸门拒），官方 Anthropic/Gemini API 语义仍是保留项。

## 八、映射模型 id 的补做验收（Claude 与 Gemini 两方向，2026-12-19）

用户指示：没有资源的模型不再追；或改用模型 id 映射。先摸可用性，再决定映射对象。

**上游可用性探测（只读，不落库）**

| 目标 | 结果 |
| --- | --- |
| tokenrouter `anthropic/claude-{haiku-4.5,opus-5.5,fable-5.2,sonnet-4.6}` 直连 `/v1/messages` | 全部 403 `Insufficient balance for this model`；`/v1/models` 173 个模型里 anthropic 13 个、无 `-free` 变体，映射换 id 绕不过额度规则 |
| tokenrouter 直连 `deepseek-v4.1-flash` | 404 `model_not_found`——该渠道 `model_mapping` 把它映射到 `deepseek/deepseek-v4.1-flash-1017-free`（§四 的 200 是走 free 变体，映射本身在生产路径上生效） |
| magpie `opencode-zen/*`（Claude 与 Gemini 模型） | 401 `OpenCode Zen: Missing API key`；`/v1/magpie/quotas` 同源报错 |
| magpie `devin/claude-{fable-5-2,opus-5-5}` | 502 `Devin: This model is no longer available for your account` |
| magpie `workbuddy-ai/gemini-3.8-flash`、`auto/gemini-3.8-flash` | 429 `Credits exhausted`、401 `Missing API key` |
| magpie `qoder/ultimate`、`qoder/cmodel` | `qoder/ultimate` 在 `/v1/messages` 与 `/v1beta/models/{model}:generateContent` 双方言均 200，`qoder/cmodel` 在 `/v1/messages` 200；`qoder` 账户余 19.75 credits，`ultimate` 标 `free: true` |

**映射做法**：复用 dev 克隆库里的渠道 241（magpie-local，type 14，base_url `http://host.docker.internal:3425`，key 6 字符占位——magpie 不校验），置 `models=claude-sonnet-4.6`、`model_mapping={"claude-sonnet-4.6":"qoder/ultimate"}`、清空 `settings`/`other_info`（去掉 dev 上的 Claude Code Header Profile 与模型更新检查），删除其 306 行 magpie-* ability 后按 V2 口径重建 1 行 ability；再新建 type 24 渠道 `magpie-gemini-verify`（同 base_url），`models=gemini-2.5-flash`、`model_mapping={"gemini-2.5-flash":"qoder/ultimate"}`，同样补 ability。其余渠道保持停用。镜像、库、令牌与 §一至§五 同一套（`new-api-local:relaykit-verify`，commit `9aff3af52`）。

**结果（11 + 10 全通过）**

| 方向 | 用例 | 结果 |
| --- | --- | --- |
| Chat→Claude（channel 241 → `/v1/messages`） | D1–D11，载荷与 §四 完全一致（非流式、流式、strict+required+disable_parallel、tool_choice none/指定函数、`output_config.format`、system+developer 合并、无签名 thinking 历史、空 thinking 回显、web_search_options、thinking+tool 混合历史） | 11/11 200；`D6` 结构化输出 `{"name":"张三"}`，`D3/D5/D11` 均 `finish_reason=tool_calls` |
| Chat→Gemini（channel 264 → `/v1beta/models/{model}:generateContent`） | G1 非流式、G2 流式、G3 system+developer、G4 tools+required、G5 tool_choice 指定函数、G6 tool 结果 `"null"` 历史、G7 `thinking_budget=2048`、G8 `max_completion_tokens:0` 回退、G9 `response_format` json_schema、G10 不透明 `tool_choice` | 10/10 符合预期（G1–G9 200 且 G9 返回 `{"name":"张三"}`；G10 在网关侧 500 拒绝，未打到上游） |

证据链：网关响应 `model` 字段回显 `qoder/ultimate`（映射在真实请求上生效）；验证库 logs 归属 channel 241 成功 12 条（含 1 条冒烟）、channel 264 成功 9 条 + 1 条 `type=5` 的 `tool_choice "sometimes" is not supported by Gemini`。

顺带观测：Responses 入站（`/v1/responses`）打这两个渠道被宿主协议能力闸门 503 拒绝（`responses protocol unsupported by channel type: channel #241 (type 14) ... no responses-to-chat conversion rule applies`），未进入转换层，与既有能力闸门口径一致。

**这条证据的边界（必须写清）**：magpie 的 `qoder/ultimate` 是**第三方对 Anthropic/Gemini 方言的实现**——它自己再把 Anthropic 请求转成 OpenAI Chat 发给 qoder。所以本轮证明的是「网关发出的 Anthropic/Gemini 方言载荷被独立实现接受并走通端到端（含 `model_mapping`、type 14 与 type 24 两条 relay 路径）」，**不等于 api.anthropic.com / generativelanguage.googleapis.com 官方校验通过**；`strict`、`web_search_20250305` 这类字段在 magpie 侧被吸收而非按 Anthropic 语义校验。官方端点的 200 验收仍登记为保留项，需要 Claude/Gemini 侧有额度的渠道才能补做。

## 九、入站协议矩阵补全（Claude / Gemini / Responses 入站 → 真实上游）

前八节只覆盖 Chat 入站。§八 的映射通道还在，就把其余入站协议也打到真实上游。验证库里并排三个渠道，全部指向本机 magpie 的 `qoder/ultimate`（渠道 `model_mapping` 映射）：

| 渠道 | 类型 | 上游方言 | 模型 |
| --- | --- | --- | --- |
| 241 magpie-local | 14 | Anthropic `/v1/messages` | claude-sonnet-4.6 |
| 264 magpie-gemini-verify | 24 | Gemini `/v1beta/models/{model}:generateContent` | gemini-2.5-flash、claude-sonnet-4.6 |
| 265 magpie-openai-verify | 1 | OpenAI `/v1/chat/completions` 与 `/v1/responses` | claude-sonnet-4.6、gemini-2.5-flash、deepseek-v4.1-flash |

每次只启用一组（其余 `status=2`），改 ability 后重启容器（`CHANNEL_CACHE_SYNC_ENABLED=false`，SQL 改动不自动同步）。镜像与 §一至§八 同一套（`new-api-local:relaykit-verify`，commit `9aff3af52`）。

| 组 | 入站 | 上游 | 用例 | 结果 |
| --- | --- | --- | --- | --- |
| A | Claude `/v1/messages` | 14（Anthropic 原生） | A1 基础、A2 流式、A3 `tool_choice={"type":"tool"}`、A4 `tool_result` 历史、A5 `system`、A6 带 signature 的 thinking 历史 | 6/6（A1/A5/A6 返回 `stop_reason=end_turn`，A3 返回 `tool_use` 且 `input={"city":"杭州","unit":"c"}`） |
| A | Gemini `/v1beta/...:generateContent` | 24（Gemini 原生） | B1 基础、B2 `:streamGenerateContent?alt=sse`、B3 functionCall+functionResponse 历史、B4 `systemInstruction`+`maxOutputTokens` | 4/4（B2 帧内 `modelVersion=qoder/ultimate`、尾帧 `finishReason=STOP` 带 `usageMetadata`） |
| B | Claude `/v1/messages` | 1（OpenAI，Claude→OpenAI 转换） | C1 基础、C2 流式、C3 tools+tool_choice、C4 tool_result 历史 | 4/4（响应仍是 Claude 形态：`type=message`、`stop_reason=end_turn`、`tool_use` 块） |
| B | Gemini `/v1beta/...` | 1（OpenAI，Gemini→OpenAI 转换） | D1 基础、D2 流式、D3 function 历史 | 3/3（响应仍是 Gemini 形态：`candidates[].content.parts[].text`、`finishReason=STOP`） |
| B | Responses `/v1/responses` | 1 | E1 基础、E2 流式、E3 tools | 3/3（E1 `object=response` 且 output 有文本；E2 事件序列 `response.created → response.output_text.delta → …done`；E3 `output` 含 `function_call`） |
| C | Chat `/v1/chat/completions` | 1（OpenAI 原生） | F1 基础、F2 流式、F3 tools+required、F4 `response_format` json_schema | 4/4（F4 返回 `{"name":"张三"}`） |
| C | Claude `/v1/messages` | 24（Claude→OpenAI→Gemini） | F5 基础 | 1/1 |
| C | Gemini `/v1beta/...` | 14 | F6 | 预期拒绝：503 `endpoint protocol unsupported: the native Claude Messages protocol does not support the Gemini native endpoint` |
| C | Responses `/v1/responses` | 24 | F7 | 预期拒绝：503 `responses protocol unsupported by channel type: channel #264 (type 24) ... no responses-to-chat conversion rule applies` |

合计 25 例：23 例 200，2 例为宿主能力闸门按设计拒绝（F6/F7），无转换层误拒、无 5xx 非预期错误。验证库 logs 核对：`type=2` 成功日志 45 条（含 §八 与前几轮重跑），`type=5` 仅 2 条，正是 F6/F7 的闸门拒绝。

三点结论：

1. **入站方向全覆盖**：Chat / Claude / Gemini / Responses 四种入站协议各自至少一条真实上游链路 200 通过，且跨协议转换（Claude→OpenAI、Gemini→OpenAI、Claude→OpenAI→Gemini）在响应方向把上游方言正确还原为入站方言（Claude 入站拿到 `type=message`/`stop_reason`，Gemini 入站拿到 `candidates`/`finishReason`）。这是前面各阶段只在离线测试与 golden 里钉过的行为。
2. **闸门不对称是既有设计**：Claude 入站可以打到 Gemini 渠道（F5 通），Gemini 入站不能打 Claude 渠道（F6 拒）；Responses 入站只认原生 Responses 渠道（F7 与 §八 一致）。两条 503 都发生在选渠/派发阶段、带明确 `type=5` 日志，不是 relaykit 转换失败，也不属于本次迁移引入的行为变化。
3. **证据边界**：上游仍是本机 magpie 的第三方方言实现（内部再转 OpenAI Chat 发给 qoder），`strict`、`web_search_20250305`、thinking `signature` 这类 Anthropic 专有字段由 magpie 吸收，不等于 api.anthropic.com / Gemini 官方校验通过。官方端点 200 验收仍是保留项。

补充过程（不算缺陷，记录以免重复踩）：B2/D2 首轮 FAIL 是驱动脚本自己的 SSE 解析没覆盖 `candidates` 形态、E2 首轮直接抛 `AttributeError`（Responses 的 `delta` 是字符串而非对象）；两处脚本修正后重跑全绿。改 ability 时 `docker exec psql` 必须带 `-i`，否则 heredoc 不进去、SQL 静默不执行（表现为 503 `No available channel`）。
