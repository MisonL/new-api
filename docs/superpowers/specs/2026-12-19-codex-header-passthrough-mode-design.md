# 渠道请求头身份模板与 Codex 动态头透传：可选模式重设计

日期：2026-12-19
状态：待批准
范围：`dto/header_profile.go`、`dto/channel_settings.go`、`controller/channel_header_profile_validation.go`、`controller/relay.go`、`relay/common/override.go`、`relay/channel/api_request.go`、`middleware/distributor.go`、`controller/channel-test.go`、`service/`、`model/`、`web/default/`、`web/classic/`

## 1. 意图与起因

渠道的「请求头身份模板」（Header Profile）当前把两件事绑死了：*用哪套固定身份头* 和 *是否必须透传真实客户端的动态头*。对 Codex 系模板（`codex-cli`、`codex-desktop`），代码给模板打了 `PassthroughRequired: true`，保存期校验强制渠道必须配置无条件 `pass_headers`，运行期选渠预检还会把"客户端发了但渠道没覆盖到的动态头"当成不可用、把渠道从候选里踢掉。

生产上这造成了两个可观测后果（2026-12-18 采样，`model=gpt-6.2-sol`，36 小时 4899 次请求）：

- 优先级 15 的渠道 189 / 213 / 204 每轮都被**首先选中**（首次选中次数分别 1565 / 1622 / 1540），却在选渠预检阶段被跳过，最终由优先级只有 7 的 171 承接全部 4733 次请求。`logs.other.admin_info.use_channel` 与 `responses_routing_channel_skips` 可复核。
- 跳过原因分布：189 / 213 / 180 为 `unsupported_codex_dynamic_headers`，204 为 `unsupported_responses_protocol`，114 为 `incompatible_opaque_replay_param_override`。

直接触发 189 / 213 / 180 被跳过的，是**透传清单是保存时的快照**：内置预设后来补了 `X-Codex-Exclude`、`X-Codex-Exclude-Stream-Fields`（提交 `82493372c`）并支持 `X-Codex-*` 通配（提交 `fdfbe9350`），两个提交都已在生产二进制 v1.2.1 内，但渠道 `param_override` 里存的旧清单没跟着更新。

因此本次要解决的不是"给 Codex 加个例外"，而是把语义拆开：**用模板身份**与**透传真实客户端动态头**必须成为两个独立的可选项，并且预设清单不再以快照形式落库。

## 2. 目标 / 非目标 / 反目标

### 目标

1. 渠道侧显式三选一：只用模板固定身份（不透传）、强制透传、自动（默认）。
2. "自动"档默认按**不透传**发起；仅当**检测到上游确实校验 Codex 身份**时才自动转为透传。
3. 预设透传清单在运行时解析，永不因快照过时而出错。
4. 管理端提供"立即检测"按钮，主动判定并可人工锁定结论。
5. 一次性补齐历史渠道缺失的预设头名。

### 非目标

- 不改 Claude Code / Gemini CLI / Qwen Code / Droid / Agy 等其它模板的既有透传语义。
- 不改 Codex 客户端本身，不做客户端版本适配逻辑。
- 不引入定时自动探测（探测只由管理员手动触发）。
- 不动生产渠道的业务配置，除第 7 节明确列出的一次性补齐（已获用户口头授权）。

### 反目标（做到就算失败）

- 为了让高优先级渠道"看起来被命中"而放宽校验：上游确实校验身份时必须仍然被拒。
- 让 auto 档在无观测时默认透传：那等于保留了旧语义，用户无法真正得到"只用模板值"的行为。
- 把检测逻辑做成黑盒：判定依据必须落库、可复核、可人工覆盖。

## 3. 约束

- 业务代码禁止直接调用 `encoding/json` 的编解码函数，统一走 `common.Marshal` / `common.Unmarshal` / `common.UnmarshalJsonStr` / `common.DecodeJson` / `common.GetJsonType`（`AGENTS.md` §3）。
- SQLite / MySQL / PostgreSQL 三库兼容；迁移不得依赖单一方言。
- 代码、注释、日志与 Markdown 不使用 Emoji。
- classic 前端新增词条必须手工 raw-line 写入全部 7 个语言文件（en / fr / ja / ru / vi / zh-CN / zh-TW），禁止运行 `i18next-cli extract`；校验用 `bun run i18n:coverage` 与 `bun run i18n:complete`。`web/default` 新增文案用 `bun run i18n:sync`。
- `web/default` 提交前需跑 `bun run format:check`（prettier）；`web/classic` 需跑 `bun run lint`（含 eslint `no-undef`）。
- `AGENTS.md` §5：渠道侧只保存策略引用，不维护第二套零散请求头模板状态；旧 `header_override` 仅允许显式导入，禁止静默写库迁移或自动覆盖用户现有策略。本设计的第 7 节补齐是**只增不删**的显式补齐，且受迁移 marker 保护。
- 生产当前运行 v1.2.1；本改动需发版后才会作用于生产，而用户此前明确"暂不发布、等 Windows 真机验收"。实施完成后生产行为不变。

## 4. 方案取舍

### 方案 A（采纳）：运行时以内置预设为准 + 三档模式 + 被动观测

- 透传清单运行时从内置预设解析，存储的 `param_override` 只作显式补充。
- 选渠预检只在显式 `passthrough` 档保留。
- `auto` 档靠被动观测判定上游是否校验身份。

**代价**：新增模式字段、观测状态机、错误签名分类器、探测接口；存量快照不再被信任，需要一次性补齐与一个迁移。

### 方案 B（未采纳）：保留存储快照，靠迁移补齐

只加模式分支与迁移。**不采纳理由**：内置清单以后再变还得再迁移一次；这次事故的根因（快照与预设脱钩）原样保留。

### 方案 C（未采纳）：拆成"是否透传" + "缺头时是否跳过渠道"两个独立开关

语义最细，但两开关组合出四态，UI 容易配出自相矛盾的组合，且需要额外的兼容层。

## 5. 设计

### 5.1 模式落点与取值

新增渠道设置字段：

```
settings.header_profile_strategy.passthrough_mode: "none" | "passthrough" | "auto"
```

- 缺省视为 `auto`。
- 模式属于"使用这个身份模板时如何处理真实客户端动态头"，与用哪个模板内聚，故放在 `header_profile_strategy` 内；未启用任何 profile 的渠道不受本模式约束，其透传行为仍由自身 `param_override` 决定。

三档语义：

| 档位 | 预置动态头是否注入 | 缺动态头时是否跳过渠道 | 上游身份校验被拒时 |
| --- | --- | --- | --- |
| `none` | 否 | 否 | 直接失败，不自动改档 |
| `passthrough` | 是（按运行时预设） | 是 | 直接失败 |
| `auto`（默认） | 取决于该渠道的观测状态 | 否 | 记 `enforced`，本次补透传重试一次，之后按透传 |

用户在 `param_override` 里显式写的 `pass_headers`（无条件或条件）**始终生效**，模式只决定"是否自动注入预设透传"和"是否因缺头而跳过渠道"。`none` 与"用户自己写了 pass_headers"是允许的组合，但 UI 需提示二者语义叠加后的实际效果。

### 5.2 运行时预设解析（消除快照过时）

新增解析函数（建议落在 `service/`，与 `service/channel_header_profile_selection.go` 同域）：

```
ResolveEffectiveCodexPassthroughHeaders(profileID string, userParamOverride map[string]any) []string
```

- 预设部分：`operation_setting.HeaderProfilePassThroughHeaders[baseProfileID]`（`codex-cli` 与 `codex-desktop` 当前同源于 `CodexCliPassThroughHeaders`，含 `X-Codex-Exclude`、`X-Codex-Exclude-Stream-Fields` 与 `X-Codex-*` 通配）。
- 用户部分：其 `param_override` 中**无条件** `pass_headers` 操作声明的头名（条件型不参与"覆盖完整性"判定，只在命中条件时透传）。
- 两者取并集、去重（头名大小写不敏感）。

覆盖完整性判定（"客户端发了、渠道覆盖不到"）一律以这个并集为准，不再读任何落库快照。

**注入点**：预设清单不落库，靠请求期解析生效。渠道被选中后，`middleware/distributor.go` 里设置 `constant.ContextKeyChannelParamOverride` 的那一步，按当前模式与 5.4 的状态，把"无条件 `pass_headers`（预设清单 + 用户显式并集）"合并进本次请求生效的 param override；`relay/common/override.go` 现有的 `pass_headers` 操作负责把客户端真实头复制到出站请求。这样选渠预检、运行期校验、真正出站三处共用同一份生效值，不会各自算出不同结论。

**运行期硬校验同样要模式感知**：`relay/channel/api_request.go` 的 `validateCodexProfileRuntimeHeaders` 目前是"选了 Codex 模板 + 客户端带了动态头 + 出站没有原样透传 → 直接报错"。若不改，`none` 与 `auto` 的首次请求会在网关本地被拒，根本到不了上游，auto 的被动观测也无从发生。改法：

- 模式 `passthrough`，或 `auto` 且当前状态为 `enforced` / `locked_enforced`：保留现状的严格校验。
- 模式 `none`，或 `auto` 且状态为 `unknown` / `not_enforced` / `locked_not_enforced`：**跳过该严格校验**，请求按模板固定头发往上游，由上游判定是否接受；接受则记 `not_enforced`，拒绝则按 5.4 观测。

该函数同时要按 5.2 的生效并集判断"出站是否已透传"，不再依赖落库快照。

### 5.3 选渠预检的处置

现状：`controller/relay.go` 的 `missingResponsesCodexDynamicHeaders` 计算缺失头，缺失即 `markResponsesCompatibilityChannelSkip(..., unsupported_codex_dynamic_headers, ...)` 把渠道从候选里跳过。

改后：

- 模式为 `passthrough`：保留该行为，但缺失集合改用 5.2 的运行时并集计算。
- 模式为 `auto` 或 `none`：**不再因缺动态头跳过渠道**。auto 的判定移到请求之后（见 5.4）。

`dto.ChannelOtherSettings.AllowMissingCodexDynamicRequestHeaders`（`allow_missing_codex_dynamic_request_headers`）当前是同一诉求的旧开关。新模式下它被 `none` 覆盖，保留字段但标注为兼容别名：`true` 视为 `none`，`false`/未设置按模式走。

`dto.ChannelOtherSettings.RequireCodexDynamicHeaderIdentity`（`require_codex_dynamic_header_identity`）与本次的透传模式**正交**：它约束的是"客户端请求本身是否必须携带 `x-codex-*` 身份头"，不约束网关是否透传。因此三档模式下它都保持现状语义（显式开启时，缺 `x-codex-*` 身份的请求仍会跳过该渠道），不做任何改动。

### 5.4 auto 的观测状态机

状态落在渠道 `settings.responses_capability_registry` 下新增一项 `codex_header_gate`，复用现有 observed_calls 结构的字段习惯（`source` / `observed_at` / `expires_at` / 证据计数）：

```
codex_header_gate: {
  status: "unknown" | "enforced" | "not_enforced" | "locked_enforced" | "locked_not_enforced",
  source: "observed_calls" | "probe",
  observed_at, expires_at, evidence_count,
  last_error_signature
}
```

- `enforced`：上游确认校验 Codex 身份 → 按透传发。
- `not_enforced`：上游确认不校验 → 按不透传发。
- `locked_enforced` / `locked_not_enforced`：管理员在管理端手动锁定，覆盖自动判定。
- `unknown`：无结论。`auto` + `unknown` 首次按**不透传**发。

请求路径（`/v1/responses` 与其他走 Responses 协议的路径）：

1. 解析模式与当前状态，决定本次是否注入预设动态头。
2. 若本次未注入动态头，且上游响应命中"Codex 身份校验"错误签名：
   - 写 `codex_header_gate.status = enforced`（`source=observed_calls`，带 `observed_at` / `expires_at` / 证据计数）到该渠道；
   - 在**同一渠道、同一次请求内**换档重试一次（重试时按透传发）。这次重试不占渠道重试预算，但每个请求最多一次；
   - 若响应内容已经开始下发给客户端（流式已出首帧），不再重试，直接把错误返回——身份拒绝通常发生在首帧前，这是兜底。
3. 若本次未注入动态头且上游返回成功：记 `not_enforced`（`source=observed_calls`，一条证据即足够；同一渠道短时间内的重复证据只刷新 `observed_at`）。
4. 若本次已按透传发且上游仍因身份拒绝失败：只刷新 `enforced` 证据，不重复重试。

**证据优先级与有效期**：`locked_enforced` / `locked_not_enforced`（管理员锁定）> `source=observed_calls`（真实业务流量）> `source=probe`（主动探测）。冲突时高优先级覆盖低优先级；同优先级只刷新证据计数与 `observed_at`。有效期沿用现有观测常量（24 小时，见 `dto.ChannelOtherSettings` 同域的 `ResponsesToolCapabilityObservationTTLSeconds`），到期回 `unknown`；`locked_*` 不过期。

`expires_at` 到期后回到 `unknown`（与现有 `observed_tools` / `encrypted_replay` 的过期语义一致）。

### 5.5 身份校验错误签名分类器

新增 `ClassifyCodexIdentityRejection(statusCode int, body []byte) (signature string, ok bool)`，建议落在 `relay/common/`（与 `MissingCodexDynamicRequestHeaders` 同域）。

判定条件（初版，实施第一步需以真实样本校准）：

- 状态码属于 400 / 401 / 403；
- 响应体文本命中"身份类信号"之一：`session-id` / `session_id` / `thread-id` / `originator` / `x-codex-` / `codex`；
- 且同段文本命中"缺失或非法"语义：`missing` / `required` / `invalid` / `not allowed` / `unsupported` / `must` / `forbidden`。

签名归一化后写入 `last_error_signature`，便于复核与去重。分类器必须保守：宁可漏判（退回普通失败）也不误判（把无关 4xx 当成身份校验并自动开透传）。

**实施第一步的调研项**：从生产日志里采集上游真实的身份类拒绝样本，把确切文案固化进白名单。生产现网尚无该类拒绝样本（当前是网关自己在预检阶段就跳过了），因此初版以上述规则为准，并在管理端"立即检测"里允许人工确认。

### 5.6 管理端"立即检测"

新接口（管理权限）：`POST /api/channel/:id/codex_header_gate/probe`。

- 行为：用该渠道当前可用模型发两次最小请求——一次不带客户端动态头、一次带——比较结果：
  - 不带失败 + 带成功 → `enforced`；
  - 不带成功 → `not_enforced`；
  - 两次都失败 → 保持原状态（`unknown` 不覆盖），并把两次的错误摘要返回给管理员。
- 结果写入 `codex_header_gate`，`source=probe`。
- 管理员可在同一界面手动锁定 `locked_enforced` / `locked_not_enforced`；锁定优先于自动判定。
- **执行路径**：复用渠道测试链路（`controller/channel-test.go`），不扣用户额度、不写用户消费日志；它消耗的是该渠道自己的上游额度，界面需如实说明这一点，并要求管理员显式点击才发起。
- **探测必须绕过模式注入与运行期硬校验**：探测要分别发出"带动态头"与"不带动态头"两次请求，因此走独立构造的请求，不能套用 5.2 的生效并集，也不能被 `validateCodexProfileRuntimeHeaders` 拦下。两次请求用同一模型、同一最小 body，差异只有动态头。

### 5.7 历史缺失补齐（一次性迁移）

- marker：`migration.channel_codex_passthrough_list.20260719`（沿用仓库既有 `migration.*` 命名）。
- 范围：`header_profile_strategy.enabled = true` 且存在**无条件** `pass_headers` 操作的渠道。
- 动作：把 5.2 的预设清单中缺失的头名并入该操作（保持用户已有头名不变，不动条件型操作）。
- 幂等：重复执行无变化；marker 写入 `options` 表后不再执行。
- 日志：打印补齐的渠道数与具体头名，便于复核。
- 定位：清理存量脏数据。运行时已不依赖快照，因此后续内置清单再变也无需迁移。

### 5.8 模板语义清理

`dto.HeaderProfile.PassthroughRequired`：

- 字段保留（快照兼容），语义从"使用该 profile 必须透传"改为"该 profile 建议透传"。
- 不再作为保存期硬校验或运行期预检的依据。
- UI 用它给新建渠道填默认模式建议（`codex-cli` / `codex-desktop` 建议 `auto`，其余不变），用户可改。

保存期校验 `controller/channel_header_profile_validation.go` 相应改写：

- 模式 `passthrough`：用户在 `param_override` 里没有无条件 `pass_headers` 时，**自动并入预设清单**再保存，并在响应里回报"已自动补齐 N 个头"（不再硬错误）。
- 模式 `auto` / `none`：不再要求 `pass_headers`；`validateCodexHeaderProfilePassthrough` 的"必须至少透传一个 x-codex-* 头"要求随之取消。

### 5.9 前端

- `web/default`：`features/channels/components/header-profile-strategy-editor.tsx` 增加三档选择器与每档语义说明；新增"立即检测"按钮、当前结论与证据展示、人工锁定入口。相关工具函数在 `features/channels/lib/header-profile-utils.ts`。
- `web/classic`：`components/table/channels/modals/HeaderProfileStrategySection.jsx` 与 `headerProfile.helpers.js` 同步同样的三档与检测入口。
- 文案：classic 需补 7 个语言文件词条（手工 raw-line 写入）；`web/default` 走 `bun run i18n:sync`。
- 两个前端的渠道表单序列化都要能读回旧数据（缺 `passthrough_mode` 视为 `auto`）。

## 6. 测试

Go 单测（`go test ./controller ./relay/common ./service ./model`）：

1. 三档模式在选渠期的行为差异：`none` / `auto` 不因缺动态头跳过渠道，`passthrough` 仍跳过。
2. 5.2 的解析：预设 + 用户显式并集、通配匹配、条件型不计入完整性。
3. auto 状态机：`unknown` → 不带 → 命中签名 → 记 `enforced` → 本次重试带 → 成功；`expires_at` 过期回 `unknown`；`locked_*` 覆盖自动判定。
4. 签名分类器：命中 / 不命中各若干样本（含"4xx 但与身份无关"的负样本）。
5. 迁移幂等性：跑两次结果一致，只补不改。
6. 保存期校验：`auto` / `none` 不再硬错误；`passthrough` 自动补齐并回报补齐条数。
7. 运行期硬校验的模式感知：`none` / `auto`+`unknown` 时真实 Codex 客户端的请求不被网关本地拒绝，能到达上游；`passthrough` / `auto`+`enforced` 时未透传仍被拒。
8. 证据优先级：`locked_*` 不被 `observed_calls` 覆盖，`observed_calls` 覆盖 `probe`；`expires_at` 到期回 `unknown`。
9. auto 换档重试只发生一次、不占渠道重试预算；流式已出首帧后不再重试。

前端测试：`web/default` 的 `channel-form.test.ts` 与 `web/classic` 的 `headerProfile.helpers.test.js` 补三档序列化与旧数据兼容用例。

CI 门禁沿用 `.github/workflows/repo-gates.yml`（两前端 lint/format/typecheck/build/test + Go 测试）。

## 7. 需要在实施中确定的事项（已尽量给出默认）

| 事项 | 默认取值 | 说明 |
| --- | --- | --- |
| `passthrough` 档缺 `pass_headers` 时 | 自动补齐并回报 | 用户已表达"要透传"的意图，不应再因配置繁琐而失败 |
| 签名分类器初版白名单 | 5.5 的规则式判定 | 实施第一步采集真实样本后固化 |
| 探测请求用哪个模型 | 渠道 `test_model`，缺省用该渠道已启用的第一个模型 | 探测请求体取最小可用形态，避免触发计费大额 |
| 探测的额度归属 | 复用渠道测试链路，不扣用户额度、不写消费日志 | 只消耗该渠道自己的上游额度，界面如实说明 |
| auto 换档重试 | 同渠道同请求内一次，不占渠道重试预算 | 流式已出首帧则不重试 |
| 证据优先级 | `locked_*` > `observed_calls` > `probe` | 真实流量证据比主动探测可信 |
| 观测有效期 | 24 小时（沿用 `ResponsesToolCapabilityObservationTTLSeconds`） | 到期回 `unknown`；`locked_*` 不过期 |
| `require_codex_dynamic_header_identity` | 保持现状，三档下均不变 | 它约束客户端身份，与网关是否透传正交 |
| 迁移执行时机 | 服务启动时按 marker 执行一次 | 与仓库既有 `migration.*` 一致；执行前先 dry-run 打印将改的清单 |
| 生产数据 | 本次不改生产渠道 | 迁移在发版后才会在生产执行；用户已授权"把历史缺失的补上" |

## 8. 给实施者的说明

- 实现顺序建议：先落模式字段与运行时预设解析（5.1 / 5.2），再改选渠预检（5.3），再做观测状态机与分类器（5.4 / 5.5），然后是探测接口与前端（5.6 / 5.9），最后是迁移与文档（5.7）。
- 每一步都要有先红后绿的测试；不要为"先跑通"加静默回退。
- 生产与隔离开发环境都要能验证：隔离环境可用 `SYNC_UPSTREAM_BASE` 之类既有开关做上游替身。
- 本设计不改变任何计费口径，不改变 `/v1/responses` 的协议转换行为。
