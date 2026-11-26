# CR-CHANNEL-224-REASONING-ECHO-2026-11-25

## 0. 采样与基线

- 采样时间：2026-11-25 18:30-20:30（+08）。生产网关 `new-api` 容器，监听 `127.0.0.1:13000`；
  生产二进制 `4527d7666a37f9151a57f08ca0bc5e8e08b8fb46-litefix2`（date 2026-09-08）。
- 本地仓库 `dev` 分支 HEAD 远高于该提交；本记录中凡引用源码结论，均以上述生产提交
  （`git show 4527d7666:<path>`）而非工作区 HEAD 为准，二者在 `relay/claude_handler.go`、
  `relay/common/override.go`、`service/convert.go`、`relay/channel/openai/adaptor.go`
  四个文件上存在大量差异。
- 数据库 `new-api`（PostgreSQL 15），`logs.created_at` 为 Unix 秒，会话时区 `Etc/UTC`；
  本文所有"今天"都以 `1795536000` = 2026-11-25 00:00 +08 为界。
- 工作区另有其他会话的未跟踪文件 `setting/sensitive_test.go`，未触碰；本次没有修改仓库代码。

## 1. 问题与定位

客户端报错固定为：

```
400 The `reasoning_content` in the thinking mode must be passed back to the API.
```

归因结论（已在上一轮确认，本轮复核）：

- 2026-11-24 00:00 +08 至今，全库只有渠道 224（motoapi.com）产生该文案，共 946 行，
  时间跨度 11-24 08:42 至 11-25 19:58；其他渠道 0 行。
- 渠道 224 当前 `type=1`（OpenAI 兼容），`models=deepseek-flash,deepseek-v4-pro,deepseek-v4.1-flash`，
  优先级 13。客户端走 `/v1/messages`，网关把树内 `Claude Messages` 转换为 `OpenAI Compatible`
  后转发 `{base}/v1/chat/completions`（`relay/channel/openai/adaptor.go` 的 `ConvertClaudeRequest`
  与 `GetRequestURL`）。
- 失败行 `other` 中没有 `upstream_request_path`，即错误发生在转换后、上游调用前的网关侧校验/
  上游首帧之前，日志只带上游返回的 400 文案；成功行均有 `upstream_request_path=/v1/chat/completions`。

## 2. 上游接受度矩阵（直连 motoapi，绕过网关）

用渠道 224 的真实 key 直接打 `https://motoapi.com/v1/chat/completions`，模型 `deepseek-v4.1-flash`：

| 用例 | 消息形态 | 结果 |
| --- | --- | --- |
| A | 所有消息（含 system）都带 `reasoning_content` | 200，47 帧流式完整 |
| B | 仅末轮 user 带、system 不带 | 200 |
| C | 仅 assistant 带 `""`，其余不带 | 200 |
| D | 多轮 assistant 部分缺失 | 200 |
| E/F | 无工具、纯对话，全部缺失 | 200 |
| G | 末轮 assistant 带 `tool_calls`、无 `reasoning_content` | 400 reasoning_content |
| H | 末轮 assistant 带 `tool_calls` 但缺 tool 回填 | 400（另一文案：tool_calls 必须被 tool 消息应答） |
| I | 两轮 tool_calls，仅第一轮有 `reasoning_content` | 400 reasoning_content |
| J | 两轮 tool_calls 都带（第二轮为 `""`） | 200 |
| K | `reasoning_content: null` | 400 reasoning_content |
| L | 声明了 `tools` 但消息里没有 tool_calls | 200 |
| M | 未声明 `tools`、消息含 tool_calls | 400 reasoning_content |

补充两组精确边界：

- `user + assistant(无 rc) + tool` 失败；`user + assistant(无 rc) + tool + user` 成功。
- `assistant(rc="") + tool` 成功。即该字段只要存在且为字符串（可为空串），无论 role 是否
  assistant，上游都接受；空串是合法值，`null` 不是。

结论：触发条件是"带 `tool_calls` 的 assistant 消息缺 `reasoning_content` 键（或为 null）"，
且只要该字段为 `""` 即可通过。这与 DeepSeek 官方"thinking 模式必须回传 reasoning_content"的
校验一致，属于上游行为，不是 motoapi 的私有缺陷。

## 3. 网关侧的缺口

- 树内 HEAD 有 `relay/channel/claude/thinking_echo.go`（`ensureDeepSeekThinkingEcho`，
  提交 `dce79bf6e`，2026-10-21），但它只对 **Claude 原生 Anthropic 端点**补 thinking 块，
  且生产提交不包含该文件（`git merge-base --is-ancestor` 为否，
  `strings /new-api | grep -c ensureDeepSeekThinkingEcho` 为 0）。
- 生产提交的 `service/convert.go` 只在两条路径写 `ReasoningContent`：入站 assistant 消息里真的
  带 `thinking` 块（`case "thinking"`），或开启 `extractThinkTaggedHistory` 且正文里出现 think 标签。
  入站历史完全不含 thinking 块时，`tool_calls` 消息不会得到 `reasoning_content` 字段——
  这正是 224 上全部 400 的来源。客户端实际只有很小比例的历史 tool_use 轮次携带 thinking 块，
  所以绝大多数带工具的多轮请求都会命中。
- 生产提交的 `relay/claude_handler.go:156-176` 的调用顺序是
  `ConvertClaudeRequest` -> `RemoveDisabledFields` -> `ApplyParamOverrideWithRelayInfo`，
  即 param override 作用在"已转换的 OpenAI 请求"上；`relay/common/override.go` 在
  生产提交里已含 `keep_origin`（第 61、490 行）与 `expandWildcardPaths`（第 1577 行），
  通配符展开对数组按下标逐项产出路径、末级键缺失时也会产出路径，因此 `set` 会给缺失字段补键。
  生产二进制中 `keep_origin` 字符串出现 16 次、`expandWildcardPaths` 1 次，与源码一致。

## 4. 已应用的兼容配置

渠道 224 原本 `param_override` 为空。现已写入：

```json
{"operations":[{"path":"messages.*.reasoning_content","mode":"set","value":"","keep_origin":true}]}
```

- `keep_origin: true` 保证已存在的真实 reasoning 文本（来自 thinking 块或 think 标签）不被空串覆盖；
  只会给缺失的键补 `""`。
- 写入方式：直接更新生产库 `channels.param_override`，前置条件
  `where id=224 and (param_override is null or param_override='')`，避免覆盖并发写入；
  影响 1 行。未改动仓库代码，未重启容器。
- 生效路径：生产未设 `MEMORY_CACHE_ENABLED`（默认 false），渠道按请求从数据库读取，
  无需等缓存刷新。实测配置写入后立刻对同一请求生效。

## 5. 验证

全部通过生产网关 `127.0.0.1:13000`，使用 `Bearer sk-<token>-224` 的管理员固定渠道后缀
（`middleware/auth.go:598`：仅管理员可用后缀指定渠道）。

| 验证项 | 结果 |
| --- | --- |
| 修复前：末轮 assistant `tool_use` 的历史（Claude 格式，无 thinking 块） | 400 reasoning_content（复现） |
| 修复后：同一请求 | 200，返回 thinking + text，`input_tokens=334` |
| 修复后：流式 + 多轮工具循环（第一轮带 thinking，第二轮不带） | 200，24 事件，message_start/message_delta/message_stop 齐全 |
| 修复后：`deepseek-v4-pro` | 200 |
| 修复后：`deepseek-flash` | 200 |
| 修复后：`/v1/responses` 固定 224 | 200，`status=completed` |
| 修复后：重复同一请求 | `cache_read_input_tokens=128`，缓存命中未被破坏 |
| 生产日志 | 近 30 分钟无任何 param override 解析错误 |
| 修复后 224 实时流量（19:59-20:30） | 成功 9 行、失败 3 行，失败全部是"上下文超限"（见下） |
| 修复前同一渠道（11-25 00:00-19:59） | 成功 432 行、`reasoning_content` 失败 506 行 |

修复后 3 条失败都是客户端请求本身携带约 190 万 token 输入：224 报
"maximum context length is 1048576"；同一 request_id 在 222 报参数错误、213 报超长、226 报 429，
只有 217（长上下文渠道）成功。属于请求规模问题，与 224 无关，也不是本次配置引入。
同类请求中 217 的成功行 `prompt_tokens` 为 658200/536274（计费口径的压缩值），与 224 报的
156 万/152 万不是同一计数方式，不能据后者推断客户端真实长度。

## 6. 边界与未覆盖

- 已覆盖语义：转换 + override 的缺键补齐、真实 reasoning 保留、流式与非流式、三个模型、
  `/v1/messages` 与 `/v1/responses`、prompt 缓存命中。
- 更正 §6 的一条判断：参数覆盖的审计行**会**写入 `logs.other.po`（`service/log_info_generate.go` 的
  `appendParamOverrideInfo`，`messages.*` 前缀在敏感路径表内）。2026-11-26 复查，224 近 5 小时的
  成功行中 100/103 条带 `po`，内容形如 `set messages.0.reasoning_content = `，可直接观察补齐了哪些下标；
  其余 3 条为空是因为入站没有可展开的消息。
- 未覆盖：生产二进制的 `-litefix2` 补丁内容未独立核对（无源码）；只验证了它包含并执行
  `keep_origin` 与通配展开。参数覆盖的审计行不会写入 `logs.other`（生产提交的
  `info.ParamOverrideAudit` 在本仓库中没有落日志的消费方），因此无法从日志直接观察"补了几个键"，
  只能由上游是否再报 400 间接判断。
- Claude 专有语义在 OpenAI 路径上本来就会丢失：`cache_control` 断点不生效（缓存由上游按前缀
  自行命中，实测仍有 128 token 命中）、thinking `signature` 不被上游校验、`thinking.budget_tokens`
  等参数对 224 无意义。这是 `type=1` 渠道的固有取舍，不是本次配置造成的。
- 渠道 224 当前 `type=1`，若管理员把类型改回 14（Anthropic 原生），本配置的
  `messages.*.reasoning_content` 路径对 Anthropic 协议体没有意义（字段名不同），需要同时
  迁移到 thinking 块方案（即树内的 `ensureDeepSeekThinkingEcho`，但生产二进制不含该改动）。
- 224 的 524（Cloudflare 120 秒超时）今天仍出现过多次，属于上游慢响应，与本次配置无关；
  该类错误不是 400，不会触发降级渠道，客户端会直接看到超时。

## 7. 附带结论：两张 401 截图

两张卡片的文案与 request id 都不属于本机网关：

- `当前会话包含异常内容，服务商已拦截` 与 `access_token_denied ... 未授予当前接口访问权限`
  在源码、生产二进制、隔离开发二进制中均不存在（用已知存在的控制串校验过检索方法），
  生产库今日 `status_code=401` 共 29 行，内容全部是上游渠道的其它错误
  （`OpenCode Zen: Missing API key`、`Invalid token`），没有这两条。
- 卡片 2 的 request id `20261124144722767082441x6gPpL2` 为 35 字符，不符合本仓库
  `GetTimeString()` + `_bp` + 8 位随机串的 39 字符格式；会话上下文指向泛微 e-cology 的
  `/ecode/api/pub/testEcho`，属于 OA 平台的 token 权限拒绝。
- `_bp` 标记 `8268d9d6` 不是本实例签名，而是
  `hex(sha256("github.com/QuantumNous/new-api")[:4])`，所有模块路径相同的构建都会相同；
  它只能区分"不是本模块"，不能区分具体部署。

## 8. 追加：渠道 222 的同类 400 与副本渠道 228 验证

采样时间 2026-11-25 23:30 至 2026-11-26 00:10。222（straitapi.com，`type=14` Anthropic 原生）
从 23:31 起持续出现同一文案的 400（11-25 23:31 至 11-26 11:38 共 1158 条），全部由管理员 token 触发，全部在重试后由
224 或 213 救回。

### 8.1 222 的 Anthropic 端点不接受任何注入形态

用 222 的 key 直连 `https://straitapi.com/v1/messages`（`x-api-key` 鉴权），
在一段含 `tool_use` 的历史上穷举注入方式，全部 400：

| 注入 | 结果 |
| --- | --- |
| 空 thinking 块 / 非空 thinking 块 | 400 |
| thinking 块带 UUID 形态 signature / 空 signature | 400 |
| `redacted_thinking` 块 | 400 |
| assistant 消息级 `reasoning_content` 空串 / 非空文本 | 400 |
| 请求级 `thinking` 参数 enabled / disabled | 400 |
| 两轮工具历史两轮都带非空 thinking | 400 |
| 回放 222 自己刚返回的 tool_use（原 id、无 thinking） | 200 |

最后一行说明它要的推理内容不在请求体里，而在它自己的调用状态中：只有完全由它产出的
tool_call 才能通过。历史里只要有一轮工具调用来自其它渠道（211/224/213 都产出过），
再打到 222 的 `/v1/messages` 必然 400。单轮带 tools、多轮纯文本带 tools 均 200。

### 8.2 222 的 OpenAI 端点可用，但 1017 模型不可用

同一 key 打 `https://straitapi.com/v1/chat/completions`（`Authorization: Bearer` 鉴权，
与 Anthropic 端点的鉴权头不同）：

| 用例 | 结果 |
| --- | --- |
| 带 `tool_calls` 的历史，缺 `reasoning_content` | 400（同一文案） |
| 同请求补 `reasoning_content: ""` | 200 |
| 流式 + 工具 + `stream_options.include_usage` | 200，76 帧，usage 完整 |
| 两轮工具循环（一轮真实推理、一轮空串） | 200 |
| `deepseek-flash` / `deepseek-v4.1-flash` | 200 |
| `deepseek-v4.1-flash-1017`，非流式 | 524（127 秒） |
| `deepseek-v4.1-flash-1017`，流式 | 524（127 秒） |
| 同一 OpenAI 端点、同一鉴权，改为 `deepseek-v4.1-flash` | 200（3 秒） |

1017 在 222 的 Anthropic 路径上今天有 1209 次成功（平均首字节 6.9 秒，最长 116 秒），
因此 1017 只能继续走 222 的 Anthropic 端点；它与 flash 在该上游分属不同协议路径。

### 8.3 副本渠道 228

用 `insert into channels ... select` 克隆 222 建成渠道 228：`type=1`、`base_url=https://straitapi.com`、
`models=deepseek-v4.1-flash`（1017 在 OpenAI 路径验证失败后已从模型清单移除）、
`param_override` 同 224 的补齐规则、`priority=1`。`abilities` 同步只保留
`default/deepseek-v4.1-flash`。验证完成后置为停用（`status=2`），停用后固定请求返回
403 `This channel has been disabled`。

用 `Bearer sk-<token>-228` 固定该渠道的实测：

| 用例 | 结果 |
| --- | --- |
| `/v1/messages` 带 tool_use 历史（无 thinking 块） | 200，上游 `/v1/chat/completions` |
| `/v1/messages` 流式 | 200，20 个事件齐全 |
| `/v1/messages` 跨渠道混合历史（一轮有 thinking、一轮没有） | 200 |
| `/v1/chat/completions` 原生 OpenAI 工具历史（无 reasoning） | 200 |
| `/v1/responses` | 200，completed |
| `deepseek-v4.1-flash-1017` | 524，与直连一致 |

全部 7 条日志的 `admin_info.use_channel` 都是 `["228"]`，即只收到固定请求，
没有普通请求被路由进来（优先级 1，且未超过重试层级）。

### 8.4 边界

- 228 是直接写库创建的，没有走管理 API；界面可见、可编辑、可删除，但创建动作本身不在
  `channels` 之外留下审计记录。
- 若把 222 的 flash 流量切到 228，222 需保留 Anthropic 类型以继续服务 1017；
  即"按模型拆渠道"，而不是整条渠道改类型。
- 2026-11-26 复查：222 的类型仍为 1（OpenAI），模型清单扩展为 deepseek-flash、deepseek-v4.1-flash、
  deepseek-v4.1-flash-1017、deepseek-v4-pro，priority 14；228 仍为停用副本。按 OpenAI 端点补 reasoning_content
  的做法对 222 本身依然适用（8.2 已验证），但若请求按 OpenAI 协议直发且缺该字段，仍会 400。
- 1017 仍留在 222 的 Anthropic 路径上，跨渠道工具历史打过去仍会 400；它今天占 222 请求量的
  约 2.7%，失败后会重试到其它拥有该模型的渠道，未单独评估。
- 222 每天 68 条 `/v1/responses` 失败的原因仍未定位，切到 228 后该路径改由网关转换，
  行为与现在不同，未验证。