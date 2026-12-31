# 渠道 Other Settings 说明

`Other Settings` 对应渠道 `settings` JSON 字段，实际结构见后端 `dto.ChannelOtherSettings`。

该字段适合承载：

- 某类渠道的附加开关
- 上游兼容性参数
- 请求头运行时策略
- 模型更新检查状态

不建议把无结构的临时配置长期堆进这里；新增字段前应先确认三库兼容、前后端序列化行为和运行时读取链路。

## 组模型路由辅助匹配

`GROUP_MODEL_ROUTE_HELPER_ENABLED` 是全局环境变量，不属于渠道 `settings` 字段，但会影响渠道能力匹配。

默认值为 `true`。启用后，渠道选路会先尝试请求里的原始模型名，再尝试 `FormatMatchingModelName()` 生成的归一化模型名。例如请求 `gpt-4o-gizmo-special` 时，可以继续命中配置为 `gpt-4o-gizmo-*` 的渠道能力。

如果显式设置为 `false`，渠道选路只按精确模型名匹配。该模式适合需要严格隔离模型名称、避免通配归一化扩大匹配范围的部署。

## 渠道权重选路

同一优先级内的渠道按权重随机选择。当前数据库路径和内存缓存路径统一使用 `weight + 10` 作为有效票数：

- `weight=0` 仍保留 10 票基础份额，不会完全失去被选中的机会。
- 同一优先级内，`weight=100` 与 `weight=0` 的有效票数分别是 110 和 10。
- 不同优先级之间仍按重试层级选择，权重只在同一优先级内生效。

历史内存缓存路径曾使用独立平滑逻辑。升级后缓存路径会与数据库回退路径保持一致，依赖旧缓存分布的部署应在低流量时段观察渠道命中比例。

## 常用基础字段

```json
{
  "force_format": true,
  "thinking_to_content": true,
  "proxy": "socks5://127.0.0.1:1080",
  "pass_through_body_enabled": false,
  "system_prompt": "You are a helpful assistant.",
  "system_prompt_override": true
}
```

字段说明：

| 字段                        | 类型     | 说明                                             |
| --------------------------- | -------- | ------------------------------------------------ |
| `force_format`              | `bool`   | 强制格式化返回为 OpenAI 风格响应                 |
| `thinking_to_content`       | `bool`   | 将 `reasoning_content` 拼接为 `<think>` 内容返回 |
| `proxy`                     | `string` | 上游请求代理地址                                 |
| `pass_through_body_enabled` | `bool`   | 允许更原始地透传请求体，是否可用取决于具体渠道   |
| `system_prompt`             | `string` | 渠道级系统提示词                                 |
| `system_prompt_override`    | `bool`   | 是否强制覆盖请求中的系统提示词                   |

## Claude usage 缓存口径判重

Anthropic 规范定义 `usage.input_tokens` 不含 `cache_read_input_tokens` 与
`cache_creation_input_tokens`，网关据此在转换与计费时再加一次缓存段。个别
兼容上游把缓存折进 `input_tokens` 又单列 `cache_read_input_tokens`，命中时
缓存段被计两遍：客户端读到的上下文约 2 倍，计费基数与 tiered 表达式的 `p`
变量同时重复计缓存。

| 字段                       | 类型     | 取值                                                  | 说明                                                       |
| -------------------------- | -------- | ----------------------------------------------------- | ---------------------------------------------------------- |
| `claude_usage_cache_scope` | `string` | 留空 / `cache_read` / `cache_read_and_creation`       | 声明上游 `input_tokens` 已经折进了哪几组缓存，默认不判重   |

- 留空（默认）：完全保持上游原值，守规范渠道必须留空。
- `cache_read`：只从 `input_tokens` 里扣掉 `cache_read_input_tokens`。
- `cache_read_and_creation`：两组都扣，`cache_creation` 按聚合值（缺失时取
  5m/1h 拆分之和）计算，口径与「转成 OpenAI usage 时加回多少」严格一致。
- 其他取值在保存渠道时报错；库里遗留的坏值在请求时按留空处理并记一条错误日志，
  不会静默生效。

归一化发生在上游 usage 入库点，四条出口同源：计费基数、日志行 usage、转成
OpenAI 语义的 `prompt_tokens`、以及原生 Claude 客户端读到的
`usage.input_tokens`（流式 `message_start`/`message_delta` 与非流式响应体）。
渠道开启 `pass_through_body_enabled` 或全局透传时不改对客 payload，只改计费基数。
上游自相矛盾（`input_tokens` 小于缓存段）时钳到 0，不出现负数。

不自动识别：形状检测只举证不改数。守规范上游若同时满足「新输入不少于缓存」与
「网关 token 估算偏低至少一半」，其上报形状与已折入完全一致，逐请求无法区分，
因此扣减必须由渠道显式声明。每笔请求的判定结果写进日志行
`other.admin_info.claude_usage_cache`：

| 键               | 含义                                                                     |
| ---------------- | ------------------------------------------------------------------------ |
| `scope_source`   | `off` / `declared` / `unknown`：该渠道是否声明了口径，声明值是否合法     |
| `shape`          | `none` / `inclusive_suspected` / `estimate_missing`：按估算锚点判定的形状 |
| `action`         | `none` / `suspected` / `deduped` / `declared_but_not_deduped`            |
| `deduped_tokens` | 本笔实际扣掉的 token 数                                                  |

排查某渠道是否属于该形态：先按渠道聚合日志里的 `shape=inclusive_suspected`，
与上游控制台或第二家代理对账确认，再决定是否声明。声明后同一渠道的
`prompt_tokens` 应下降恰好 `cache_read`（或加 `cache_creation`）的量。

注意事项：

- 不要用 `PUT /api/channel` 提交「只有这一个键」的 settings。后端保存渠道时是按
  提交上来的整份 `settings` 重新序列化落库的，没写进去的键会被静默清掉，等于顺手
  删了该渠道的其它其他设置。请走渠道编辑表单（两前端已提供该字段），或先读回现有
  `settings`、合并后再整体提交。
- 无论走表单还是走接口，改完都要回读核对键集合：表单在解析该渠道既有 `settings`
  失败时会退回空对象再提交，同样会清掉其它键。改前先留一份原值（只读账号
  `SELECT id, other FROM channels WHERE id IN (...)`），保存后用同一条查询回读、
  逐键比对，缺键按原值回填。
- 计费侧还有一条重复扣减的要防：`service/text_quota.go` 对 OpenRouter 的
  Claude 语义渠道本来就会从 prompt 里减一次缓存。渠道声明口径后，响应入口已经
  扣过，计费侧会看这笔 usage 自带的 `ClaudeUsageCacheDeduped` 标记跳过自己那次扣减，
  避免同一笔缓存被减两遍（那会把 prompt 夹到 0，从超收翻成漏收）。标记挂在 usage
  上而不是 `RelayInfo` 上：选渠重试会复用同一个 `RelayInfo`，请求级状态会串到下一
  条渠道。

## Responses 流启动恢复

`responses_stream_bootstrap_recovery_enabled` 控制该渠道是否参与 `/v1/responses` 流式请求首包前的启动恢复窗口。

启用条件：

- 全局设置 `general_setting.responses_stream_bootstrap_recovery_enabled=true`。
- 渠道 `settings.responses_stream_bootstrap_recovery_enabled=true`。
- 请求路径为 `/v1/responses`，请求体 `stream=true`。
- 请求还没有向客户端写出真实 `response.*` payload。

行为边界：

- 无可用渠道时，如果存在匹配分组和模型且开启该开关的候选渠道，服务端会保持当前 SSE 连接，在等待窗口内发送 `: PING` 并持续探测可用渠道。
- 已选渠道在首包前失败时，如果错误属于可恢复范围，服务端可以继续等待或切换到其他符合条件的渠道。
- 首包发出后不会跨渠道续传。此时继续切换会破坏 Responses SSE 事件序列和模型输出连续性。
- 如果经过反向代理，需确保代理不会缓冲 SSE，否则客户端可能无法及时收到 `: PING` 保活注释。

配置注意：

- 全局设置必须保存为 `general_setting.responses_stream_bootstrap_*` 分层 key。
- 不要只写整段 `general_setting` JSON；该写法只会进入普通 OptionMap，不会更新运行时 `GeneralSetting` 快照。

## 请求头策略字段

这部分是当前仓库里最容易混淆的区域，当前推荐口径是：

1. `header_override`

   - 独立渠道字段，不在 `settings` 里。
   - 仅作为旧版静态请求头 JSON 兼容字段。
   - 新配置建议显式导入或保存为 `Header Profile` 后再选择。

2. `header_profile_strategy`

   - 位于 `settings` 中。
   - 控制渠道选择哪些 `Header Profile` 资产以及选择模式。
   - `User-Agent` 只是 `Header Profile.headers` 中的普通字段。
   - 常规渠道应优先使用该字段管理完整请求头。

3. `ua_strategy`
   - 位于 `settings` 中。
   - 历史兼容字段，保留后端读取和校验。
   - 新的渠道表单不再提供独立 UA 池入口。
   - 如需多组 User-Agent 轮询或随机，使用多个只包含或包含不同 `User-Agent` 的 `Header Profile`。

示例：

```json
{
  "header_profile_strategy": {
    "enabled": true,
    "mode": "round_robin",
    "selected_profile_ids": ["chrome-macos", "codex-cli"],
    "passthrough_mode": "auto"
  }
}
```

字段说明：

| 字段                                           | 类型       | 允许值                                                       | 说明                                                                     |
| ---------------------------------------------- | ---------- | ------------------------------------------------------------ | ------------------------------------------------------------------------ |
| `header_profile_strategy.enabled`              | `bool`     | `true` / `false`                                             | 是否启用 Header Profile 选择                                             |
| `header_profile_strategy.mode`                 | `string`   | `fixed` / `round_robin` / `random`                           | Profile 选择模式                                                         |
| `header_profile_strategy.selected_profile_ids` | `string[]` | 非空字符串数组                                               | 选中的 Profile ID 列表                                                   |
| `header_profile_strategy.passthrough_mode`     | `string`   | `auto` / `none` / `passthrough`                              | 仅对选中 `codex-cli` / `codex-desktop` 的渠道生效，控制是否透传客户端的 Codex 动态请求头；缺省或无法识别按 `auto` |

| `header_policy_mode`                           | `string`   | `system_default` / `prefer_channel` / `prefer_tag` / `merge` | 历史兼容：渠道级与标签级旧请求头策略的优先级模式                         |
| `override_header_user_agent`                   | `bool`     | `true` / `false`                                             | 历史兼容：是否用 `ua_strategy` 结果覆盖静态 `header_override.User-Agent` |
| `ua_strategy.enabled`                          | `bool`     | `true` / `false`                                             | 历史兼容：是否启用 UA 运行时策略                                         |
| `ua_strategy.mode`                             | `string`   | `round_robin` / `random`                                     | 历史兼容：UA 池选择模式                                                  |
| `ua_strategy.user_agents`                      | `string[]` | 非空字符串数组                                               | 历史兼容：UA 候选池                                                      |

保存时的关键校验：

- `header_profile_strategy.mode=fixed` 时必须且只能选择 1 个 Profile。
- `header_profile_strategy.mode=round_robin/random` 时至少要选择 1 个 Profile。
- 内置 AI Coding CLI 预置 Profile 只固定客户端身份，不自动补 `pass_headers`；默认使用 `latest` 版本语义，运行时会按后端定时记录的 npm 可用清单解析最新版本，清单暂不可用时保留保存时的请求头快照。版本化快照的 `version_meta.platform` 支持 `macos-x64`、`macos-arm64`、`linux-x64`、`linux-arm64`、`windows-x64`、`windows-arm64`，缺省按 `macos-x64` 兼容旧配置。需要真实客户端动态头时，在高级参数覆盖中显式选择对应 CLI 请求头透传模板。自定义 Profile 若标记为 `passthrough_required`，WebUI 仍会在 `param_override.operations` 中合并对应 `pass_headers` 规则。
- 非法 `header_policy_mode` 会在保存阶段直接拒绝。
- 非法 `ua_strategy.mode`、空 UA 池、启用策略但无合法 UA，都会在保存阶段直接拒绝。
- `passthrough_mode=none` 不再要求渠道预置 Codex 动态头透传规则；`passthrough_mode=passthrough` 保存时会自动并入当前内置预设清单。
- 存量 `pass_headers` 的来源拆分迁移未完成时，保存显式 `passthrough_mode` 会被拒绝；详见下面「Codex 动态请求头透传模式」。

当前内置 `Header Profile`：

| Profile ID        | 名称            | 请求头快照与版本语义                                           | 是否自动补 `pass_headers` |
| ----------------- | --------------- | -------------------------------------------------------------- | ------------------------- |
| `chrome-macos`    | Chrome macOS    | 浏览器常见导航请求头                                           | 否                        |
| `codex-cli`       | Codex CLI       | `latest` 解析为 `codex-tui/<npm latest> ...`，并保留 `Originator: codex-tui`，平台由 `version_meta.platform` 决定 | 否 |
| `codex-desktop`   | Codex Desktop   | `User-Agent: Codex Desktop/0.142.4 ... (Codex Desktop; 26.623.70822)`、`Originator: Codex Desktop` | 否 |
| `claude-code`     | Claude Code     | `latest` 解析为 `claude-cli/<npm latest> (external, sdk-cli)`  | 否                        |
| `gemini-cli`      | Gemini CLI      | `latest` 解析为 `GeminiCLI/<npm latest>/gemini-3.1-pro-preview ...`，平台由 `version_meta.platform` 决定 | 否 |
| `qwen-code`       | Qwen Code       | `latest` 解析为 `QwenCode/<npm latest> (...)`，平台由 `version_meta.platform` 决定 | 否 |
| `droid`           | Droid CLI       | `latest` 解析为 `factory-cli/<npm latest>`                     | 否                        |
| `agy`             | Antigravity CLI | `User-Agent: antigravity/cli/1.0.14 (aidev_client; os_type=darwin; arch=amd64)` | 否                        |
| `postman-runtime` | Postman Runtime | Postman Runtime 调试请求头                                     | 否                        |

`codex-cli` 的请求头默认按 `latest` 解析，清单不可用时回落到保存时快照，代表交互式 TUI 场景。`codex-desktop` 的固定快照代表 Codex App / Codex Desktop 产品身份，两者不能互相替代；其中 UA 前缀版本来自内置 Codex core/app-server 客户端，括号尾部版本来自桌面 App。`codex exec` 的 non-interactive 请求会使用 `codex_exec`，不能作为 `Codex CLI` 内置 Profile 模板。Antigravity CLI 预置 `agy` 只固定客户端身份，不自动补 `pass_headers`。上表的「是否自动补 `pass_headers`」描述 Profile 自身的固定行为；选中 `codex-cli` / `codex-desktop` 时，出站是否真的补 Codex 动态头由 `passthrough_mode` 决定，见下一节。

## 请求头模板与透传规则

模板内容本身不保存在 `settings`，但会影响 `header_override` 的合法性。

当前合法规则：

- 必须是 JSON 对象
- key 不能为空
- value 只支持字符串、数字、布尔值
- key 支持三类写法：
  - 标准请求头名，例如 `User-Agent`
  - `*`
  - `re:<pattern>` 或 `regex:<pattern>`

示例：

```json
{
  "User-Agent": "Mozilla/5.0",
  "X-App": "new-api",
  "re:^x-openai-": "passthrough"
}
```

注意：

- 非法正则现在会在保存时直接失败，不再延迟到请求真正转发时才报错。
- 规范化后重复的 key 也会被拒绝，例如大小写不同但归一化后相同的请求头名。

### `pass_headers` 与 CLI 客户端

`pass_headers` 不生成固定请求头，只从当前客户端请求里读取同名请求头并写入上游请求。它用于保留 Codex CLI、Codex Desktop、Claude Code、Gemini CLI 等真实客户端携带的动态元数据。

Codex CLI 与 Codex Desktop 透传模板当前包含同一组动态头：

```json
[
  "User-Agent",
  "Originator",
  "Session_id",
  "Session-Id",
  "Thread-Id",
  "X-Codex-Beta-Features",
  "X-Codex-Turn-Metadata",
  "X-Codex-Window-Id",
  "X-Client-Request-Id"
]
```

Codex CLI 与 Codex Desktop 透传模板还会追加一条 `copy_header` 规则：当上游请求尚未存在 `Session_id`，且客户端请求带有 `X-Client-Request-Id` 时，将 `X-Client-Request-Id` 复制为 `Session_id`。这用于兼容部分上游对稳定会话头更敏感的缓存策略；如果客户端已经带有真实 `Session_id`，模板会保留原值。新版 Codex 客户端同时会发送 `Session-Id` 与 `Thread-Id`，模板会按原始名称透传。

Claude Code 透传模板当前包含：

```json
[
  "X-Claude-Code-Session-Id",
  "X-Stainless-Arch",
  "X-Stainless-Lang",
  "X-Stainless-OS",
  "X-Stainless-Package-Version",
  "X-Stainless-Retry-Count",
  "X-Stainless-Runtime",
  "X-Stainless-Runtime-Version",
  "X-Stainless-Timeout",
  "X-App",
  "Anthropic-Beta",
  "Anthropic-Dangerous-Direct-Browser-Access",
  "Anthropic-Version"
]
```

Gemini CLI 透传模板当前包含：

```json
["X-Goog-Api-Client"]
```

Qwen Code 透传模板当前包含：

```json
[
  "X-Stainless-Arch",
  "X-Stainless-Lang",
  "X-Stainless-OS",
  "X-Stainless-Package-Version",
  "X-Stainless-Retry-Count",
  "X-Stainless-Runtime",
  "X-Stainless-Runtime-Version"
]
```

Droid CLI 透传模板当前包含：

```json
[
  "X-Stainless-Arch",
  "X-Stainless-Lang",
  "X-Stainless-OS",
  "X-Stainless-Package-Version",
  "X-Stainless-Retry-Count",
  "X-Stainless-Runtime",
  "X-Stainless-Runtime-Version"
]
```

OpenCode 当前不作为内置 `Header Profile` 提供。本机 live capture 中，模型 upstream 请求头来自 AI SDK provider 运行时，而不是 OpenCode 自身固定 UA；不要把 OpenCode CLI 默认参数当作上游请求头模板。

如果客户端原始请求里没有这些头，`pass_headers` 不会伪造值；这类缺失应通过真实客户端调用链路修复，而不是用固定 UA 模板替代。

请求日志只应依赖 `applied_header_keys` 判断是否透传了 `X-Codex-Turn-Metadata`。该头包含会话与工作区元数据，日志审计会保留 key 但不记录完整值。

### Codex 动态请求头透传模式

`header_profile_strategy.passthrough_mode` 控制「选中 Codex CLI / Codex Desktop 模板时，是否把客户端带来的 Codex 动态请求头转发给上游」。只有当 `enabled=true` 且 `selected_profile_ids` 命中 `codex-cli` / `codex-desktop`（含 `codex-cli@<版本>` 这类版本化 ID，按 `@` 前的基础名匹配）时该字段才生效，其他渠道或未启用策略时填了也不改变行为。

| 模式 | 运行时是否补模板透传 | 运行期校验 | 适用场景 |
| --- | --- | --- | --- |
| `auto`（缺省） | 渠道已有存量 `pass_headers` 规则则补；没有则不补 | 只做来源可溯 | 存量渠道保持原行为；新建渠道默认不改动态头 |
| `none` | 一律不补模板透传，只用 Profile 的固定请求头 | 只做来源可溯 | 上游不校验 Codex 身份，或要排除动态头干扰 |
| `passthrough` | 一律按当前内置预设清单补透传 | 来源可溯 + 完整性（动态头必须全部覆盖） | 上游会校验 `x-codex-*` / 会话头，缺头会直接失败 |

判定与实现口径：

- 优先级：显式 `none` / `passthrough` 优先于全局开关 `allow_missing_codex_dynamic_request_headers`；未设置或 `auto` 且该开关为 `true` 时表现为 `none`。
- 注入顺序：每次请求先摘除 `param_override.operations` 里所有 `source=template` 的 `pass_headers` 规则，再按上面的模式追加当前内置预设，标记为 `source=template` 并排在最前；`source=manual` 的手工规则始终保留，且始终排在模板规则之后。因此内置清单更新后不需要重新保存渠道，旧前端写回的过时清单也不会决定出站头集合。
- 运行期两类校验分开：来源可溯校验所有模式都做，出站动态头的值必须等于客户端原值或网关可信派生值，否则拒绝该渠道；完整性校验只在「本次确实注入且模式要求」时做，即 `passthrough` 必做，`auto` 在阶段一不做。
- 存量迁移：升级后会把已有 `pass_headers` 按头名归属一次性拆成 `source=template` 与 `source=manual`，迁移标记未完成时保存显式 `passthrough_mode` 会被拒绝。迁移演练用 `NEW_API_CODEX_PASSTHROUGH_MIGRATION_DRY_RUN=true`，该模式不写标记。
- 观测：请求日志新增 `codex_header_passthrough_mode`（本次生效模式）与 `codex_passthrough_injected`（本次是否注入），不复用既有的 `header_profile_mode` 字段。
- 界面入口：两个前端都在「渠道编辑 → 上游请求策略」内提供三档下拉（自动 / 只用模板值 / 透传）。`web/classic` 的控件在「上游请求策略」弹窗里，侧栏只有摘要卡片和「更换模板」「高级设置」两个入口。
- 已知限制：阶段一没有自动识别能力，无存量透传配置的 `auto` 渠道若落在会校验 Codex 身份的上游会持续失败，需管理员发现后显式切到 `passthrough`。上线前建议对关键渠道显式指定模式，不要依赖缺省值。

## 模型更新检查相关字段

这组字段用于“上游模型自动检查/自动同步”能力：

| 字段                                         | 类型       | 说明                     |
| -------------------------------------------- | ---------- | ------------------------ |
| `upstream_model_update_check_enabled`        | `bool`     | 是否启用上游模型更新检查 |
| `upstream_model_update_auto_sync_enabled`    | `bool`     | 是否自动同步上游模型更新 |
| `upstream_model_update_last_check_time`      | `int64`    | 上次检查时间戳           |
| `upstream_model_update_last_detected_models` | `string[]` | 最近检测到可新增的模型   |
| `upstream_model_update_last_removed_models`  | `string[]` | 最近检测到可移除的模型   |
| `upstream_model_update_ignored_models`       | `string[]` | 忽略列表                 |

## 渠道专属字段

下列字段只在对应渠道类型下有意义：

| 字段                        | 类型     | 说明                                               |
| --------------------------- | -------- | -------------------------------------------------- |
| `azure_responses_version`   | `string` | Azure Responses API 版本                           |
| `vertex_key_type`           | `string` | `json` 或 `api_key`                                |
| `aws_key_type`              | `string` | `ak_sk` 或 `api_key`                               |
| `openrouter_enterprise`     | `bool`   | OpenRouter Enterprise 标志                         |
| `claude_beta_query`         | `bool`   | Claude 渠道是否追加 `?beta=true`                   |
| `allow_service_tier`        | `bool`   | 是否允许 `service_tier` 透传                       |
| `allow_inference_geo`       | `bool`   | 是否允许 `inference_geo` 透传                      |
| `allow_speed`               | `bool`   | 是否允许 `speed` 透传                              |
| `allow_safety_identifier`   | `bool`   | 是否允许 `safety_identifier` 透传                  |
| `disable_store`             | `bool`   | 是否禁用 `store` 透传                              |
| `allow_include_obfuscation` | `bool`   | 是否允许 `stream_options.include_obfuscation` 透传 |

## 使用建议

- 先优先使用已有表单入口，不要手工拼接未知 JSON。
- 涉及请求头能力时，先区分你要改的是：
  - `header_profile_strategy`
  - 旧版静态 `header_override`
  - 标签级请求头策略
  - 历史兼容 `ua_strategy`
- 任何需要进入真实转发链路的配置，都必须在隔离环境做真实请求验证，不能只看表单保存成功。
- 渠道模型测试窗口的运行配置说明见 [渠道模型测试运行配置说明](./model_test_runtime_config.md)。
