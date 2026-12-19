# 渠道请求头身份模板与 Codex 动态头透传：可选模式重设计

日期：2026-12-19
状态：第 3 轮修订（已吸收 6 路第 1 轮 + 3 路第 2 轮评审结论）
范围：`dto/header_profile.go`、`dto/channel_settings.go`、`controller/channel_header_profile_validation.go`、`controller/channel.go`、`controller/channel-test.go`、`controller/channel_test_runtime_config.go`、`controller/relay.go`、`relay/common/override.go`、`relay/channel/api_request.go`、`relay/responses_handler.go`、`middleware/distributor.go`、`controller/channel-test.go`、`controller/channel.go`、`model/`、`service/`、`web/default/`、`web/classic/`

## 1. 意图与起因

渠道的「请求头身份模板」（Header Profile）当前把两件事绑死了：*用哪套固定身份头* 和 *是否必须透传真实客户端的动态头*。对 Codex 系模板（`codex-cli`、`codex-desktop`），代码给模板打了 `PassthroughRequired: true`，保存期校验强制渠道必须配置无条件 `pass_headers`，运行期选渠预检与 `validateCodexProfileRuntimeHeaders` 还会把"客户端带了动态头但网关没原样透传"当成不可用。

生产上这造成了可观测后果（2026-12-18 采样，`model=gpt-6.2-sol`，36 小时 4899 次请求）：

- 优先级 15 的渠道 189 / 213 / 204 每轮都被**首先选中**（首次选中次数分别 1565 / 1622 / 1540），却在选渠预检阶段被跳过，最终由优先级只有 7 的 171 承接全部 4733 次请求。`logs.other.admin_info.use_channel` 与 `responses_routing_channel_skips` 可复核。
- 跳过原因分布：189 / 213 / 180 为 `unsupported_codex_dynamic_headers`，204 为 `unsupported_responses_protocol`，114 为 `incompatible_opaque_replay_param_override`。

**根因已定位到具体代码，不是"快照保存后没跟上"，而是前端在每次保存渠道时都主动写回一份过时的清单**：

- 后端预设清单（`setting/operation_setting/channel_affinity_setting.go:47`）已含 `X-Codex-Exclude`、`X-Codex-Exclude-Stream-Fields` 与 `X-Codex-*` 通配。
- 前端内置清单（`web/default/src/features/channels/lib/header-profile-utils.ts:78` 的 `CODEX_DYNAMIC_HEADER_PASSTHROUGH_HEADERS`）**仍是旧版**，缺上述三项。
- 前端保存渠道时会把这份旧清单**并集去重**后写进 `param_override`（同文件 `:692` 起，经 `channel-mutate-drawer.tsx` 调用；classic 侧同构于 `headerProfile.helpers.js:542-562`）。合并是取并集（`:605-615`），因此**已存在的新条目不会被删除**；问题是旧常量里没有那三项，**无法为尚未补齐的渠道加上它们**。
- 运行期预检按**后端**预设判定"客户端发了 `x-codex-exclude` 而渠道没覆盖" → 跳过渠道。

即：运行时按新预设要求覆盖全部动态头，而配置来源由前端按旧常量生成、永远补不上那三项，二者永不相交。生产上 189 / 213 / 180 的 `param_override` 里存的就是这份旧清单（缺 `X-Codex-Exclude`、`X-Codex-Exclude-Stream-Fields`、`X-Codex-*`）。

因此本次要解决的是三件事：**把语义拆开**（用模板身份与透传动态头成为两个独立可选项）、**消除"前端写快照 + 后端按预设判定"的错配**、**让自动判定不会在证据不足时扩大透传范围**。

## 2. 目标 / 非目标 / 反目标

### 目标

1. 渠道侧显式三选一：只用模板固定身份（不透传）、强制透传、自动（默认）。
2. "自动"档默认按**不透传**发起；仅当**以足够证据检测到上游确实校验 Codex 身份**时才自动转为透传。
3. 预设透传清单**不再落库**，由运行时按模式注入；前端不再把清单写回 `param_override`。唯一例外是显式 `passthrough` 档：保存期为表达管理员意图可把清单落库（§5.8），但运行时仍以当前预称为准。
4. 管理端提供"立即检测"按钮与人工锁定，可纠正自动判定。
5. 一次性把存量渠道的透传清单标记来源，区分"模板自动生成"与"管理员手写"。

### 非目标

- 不改 Claude Code / Gemini CLI / Qwen Code / Droid / Agy 等其它模板的既有透传语义。
- 不改 Codex 客户端本身。
- 不引入定时自动探测（探测只由管理员手动触发）。
- 不在本设计里引入"按模型/按 key 分别透传"的细粒度能力（见 §7 的遗留项）。

### 反目标（做到就算失败）

- 为了让高优先级渠道"看起来被命中"而放宽校验：上游确实校验身份时必须仍然被拒。
- 让 auto 档在证据不足时自动扩大透传范围（这会把用户的会话/窗口/turn 标识发给此前没收到过的上游）。
- 让"自动"成为不可关闭的黑盒：必须有关闭自动判定的一键开关，且自动判定留痕、可人工覆盖。
- 让存量渠道在发版瞬间被静默改行为：默认档与灰度步骤必须保证存量渠道行为不变或可一键回退。

## 3. 约束

- 业务代码禁止直接调用 `encoding/json` 的编解码函数，统一走 `common.Marshal` / `common.Unmarshal` / `common.UnmarshalJsonStr` / `common.DecodeJson` / `common.GetJsonType`（`AGENTS.md` §3）。
- SQLite / MySQL / PostgreSQL 三库兼容；迁移不得依赖单一方言；引用 `options.key` 等保留字列必须走 `model.KeyColumn()`。
- 代码、注释、日志与 Markdown 不使用 Emoji。
- classic 前端新增词条必须手工 raw-line 写入全部 7 个语言文件，禁止运行 `i18next-cli extract`；校验用 `bun run i18n:coverage` 与 `bun run i18n:complete`。`web/default` 新增文案用 `bun run i18n:sync`。
- `web/default` 提交前需跑 `bun run format:check`；`web/classic` 需跑 `bun run lint`。
- `AGENTS.md` §5：渠道侧只保存策略引用，不维护第二套零散请求头模板状态；禁止静默写库迁移或自动覆盖用户现有策略。本设计的存量标记迁移是**显式授权、只加来源标记、不改头名集合**的操作，且受 marker 保护、可回退；它**启动时自动执行**（与 `migrateChannelPinOrder` 同一条 `model/main.go` 迁移序列），marker 未完成时保存期拒绝显式写入 `none` / `passthrough`（§5.10）。
- 生产当前运行 v1.3.0（`26a29f381`）。本设计需要发版后才作用于生产；用户此前要求"暂不发布、等 Windows 真机验收"，实施完成后生产行为不变。

## 4. 方案取舍

### 方案 A（采纳）：运行时注入 + 来源标记 + 被动观测

- 预设清单运行时从内置预设解析并注入，不落库；前端不再写回清单。
- `param_override` 里的 `pass_headers` 操作增加来源标记，区分模板生成与管理员手写。
- 选渠期不再因缺动态头跳过渠道；完整性校验移到运行期。
- `auto` 靠被动观测判定上游是否校验身份，证据不足则不升档。

**代价**：新增模式字段、来源标记、观测状态机、错误签名分类器、探测接口、两前端改动、存量标记迁移；既有若干测试断言需要同步改写。

### 方案 B（未采纳）：保留落库快照，靠迁移补齐清单

**不采纳理由**：前端内置常量仍是旧清单，会继续为未补齐的渠道生成旧形态；而根因（配置来源与运行时判定各用一套清单）在方案 B 下原样保留——只要前端常量与后端预设是两份东西，下一次新增头就会重演本次事故。

### 方案 C（未采纳）：拆成"是否透传" + "缺头时是否跳过渠道"两个独立开关

语义最细，但两开关组合出四态，UI 容易配出自相矛盾的组合，且需要额外的兼容层。

## 5. 设计

### 5.1 三档模式与语义

新增渠道设置字段：

```
settings.header_profile_strategy.passthrough_mode: "none" | "passthrough" | "auto"
```

- 缺省视为 `auto`。
- 模式属于"使用这个身份模板时如何处理真实客户端动态头"，与用哪个模板内聚，故放在 `header_profile_strategy` 内；未启用任何 profile 的渠道不受本模式约束，其行为仍由自身 `param_override` 决定。

三档语义（**注入与否以 §5.4 的注入决策表为准**；第 3 轮统一，避免同一事实在两处给出不同答案）：

| 档位 | 预设动态头是否注入 | 选渠期是否因缺头跳过渠道 | 运行期完整性校验 | 上游身份校验被拒时 |
| --- | --- | --- | --- | --- |
| `none` | 否 | 否 | 不做 | 直接失败，不自动改档 |
| `passthrough` | 是 | 否 | 做（客户端发了就必须原样透传） | 直接失败 |
| `auto`（默认） | 有存量透传配置 → 是；无存量透传配置 → 否，直到阶段二观测判定 `enforced` | 否 | 仅当实际处于注入且阶段二结论为 enforced 时做 | 阶段二：记证据，达到阈值才升档并按透传重发一次 |

**适用范围：只作用于选择了 Codex 系 profile（`codex-cli` / `codex-desktop`）的渠道**（第 7 轮修订，评审 P1）。其它 profile（`claude-code` / `gemini-cli` / `qwen-code` / `droid` / 管理员自定义）的渠道一律不参与本机制：不拆分、不标来源、不摘除、不注入，其 `param_override` 原样生效，`passthrough_mode` 对它们无意义（保存期不校验、运行期不读取、UI 不展示）。

- 为什么必须收窄：`none` 档要摘除的是"该 profile 的预设清单"，而 `HeaderProfilePassThroughHeaders` 里每个 profile 各有一份预设（`setting/operation_setting/channel_affinity_setting.go:125`）。若按 Codex 预设对**全部**渠道拆分，生产渠道 160（`claude-code@latest`，库里存的却是整份 Codex 预设名，已核对 `channels.param_override`）会被标成 `source=template`，而注入与摘除只对 Codex 渠道执行 → 这条操作永远不会被摘除，`none` 在它身上形同虚设；反过来若把摘除放宽到全部 profile，`auto` 会摘掉管理员手写的清单再追加 claude 预设，等于改了别人的配置。两头都不接受，所以范围必须钉在 Codex 系 profile。
- 由此推出三条硬约束：§5.2 的摘除与注入、§5.10 的拆分迁移、§6 相关用例，**判据都是"该渠道的策略是否选中 `codex-cli` / `codex-desktop`"**（`StrategyHasCodexProfile`），不是"该渠道是否有 `pass_headers`"。

三档**都不做**选渠期跳过，但理由**不是"缺失集合恒为空"**（第 7 轮修订，评审 P2）：只有处于注入态的渠道（`passthrough`，以及 `auto` 判定为注入）才会覆盖全部动态头；`none` 与"不注入的 `auto`"渠道**就是有缺失**——客户端发了 `X-Codex-Window-Id`，该渠道就是不转发它。不跳过是**设计决定**而不是集合性质：管理员显式选了"用模板值、不透传"，就要让请求真的按这份配置发出去，由上游决定接受还是拒绝，网关不替它偷偷改路。

- 后果要写清并可验收：这类渠道落在"校验 Codex 身份"的上游时会直接失败。`none` 档失败即终态（§5.1 表）；不注入态的 `auto` 由 §5.4 的观测在阶段二收敛。
- 生产现状核对：除 189 / 213 / 180 / 171 / 204 / 114 / 227 这 7 个启用中的 Codex 渠道都有 `pass_headers`（判为"有存量"，阶段一注入）外，另有 **12 个**启用过 Codex profile 但库里没有 `pass_headers` 的渠道（1 / 2 / 72 / 115 / 116 / 119 / 120 / 130 / 138 / 141 / 146 / 206，当前均 `status=2` 已停用）。它们属于"无存量配置的 `auto`"，一旦重新启用就会以"不带动态头"发出，是否被上游接受取决于上游本身。**这条限制适用于任意无存量配置的 `auto` 渠道，不限于新建渠道**；重新启用这类渠道前，管理员要么显式切 `passthrough`，要么先确认上游不校验 Codex 身份（§7.1）。
- 原先 `RequireCodexDynamicHeaderIdentity` 那条"客户端必须带身份头"的门保持独立（§5.8）。

`none` 不做完整性校验；`auto` 仅在结论为 `enforced` 时做（§5.4 决策表）。两档都**仍然执行反伪造校验**（§5.3）：对启用了 Codex 系 profile 的渠道，出站动态头必须等于客户端原值或受信派生值，不允许用 `set_header` 伪造。

### 5.2 透传清单的来源标记与运行时注入

**问题**：现在两前端在选 Codex 模板时会把预设清单写进 `param_override`，库里的 `pass_headers` 分不清是模板生成还是管理员手写，`none` 档因此关不掉透传。

**改法**：

1. `param_override` 的 `pass_headers` 操作增加来源字段 `source`：`"template"`（模板自动生成）/ 缺省或 `"manual"`（管理员手写）。只有 `source=template` 的操作受模式控制；`source=manual` 的操作**始终生效**。
2. 前端**不再把预设清单写入 `param_override`**。选择 Codex 模板只影响模式与身份头；清单由运行时注入。
3. **注入 = 先摘除，再按决策表追加**（第 3 轮修订：只写"合并预设清单"是不够的）：注入点按当前模式与 §5.4 的结论处理本次请求生效的 param override，顺序是（**整个第 3 条只对选择了 Codex 系 profile 的渠道执行**，其他 profile 的渠道直接跳过、原样返回，见 §5.1 适用范围）：
   - **先摘除**库中所有 `source=template` 的 `pass_headers` 操作——**能走到这里的渠道任何模式下都摘除**。库里的 template 操作是旧快照，若保留就会与当前内置预设错配，这正是生产根因；摘除后由下面的决策表决定要不要用**当前内置预设**替代。
   - **再按决策表追加**"当前内置预设"，作为一个 `source=template` 的无条件 `pass_headers` 操作。
   - `source=manual` 的操作**始终保留**，排在 template 操作之后。
   `relay/common/override.go` 现有的 `pass_headers` 对 `info.ChannelMeta.ParamOverride` 里的每个 operation 一律执行、不区分来源，因此"摘除"必须由注入点显式完成，不能指望下游过滤。

   **决策表以 §5.4 的“注入决策”为准**（唯一口径，§5.2 / §5.4 / §7.1 共用）：`none` 一律不追加；`passthrough` 一律追加并做完整性校验；`auto` 按 §5.4 的“有存量 / 无存量”两列分别取值——有存量透传配置的渠道追加（维持现状），没有的渠道不追加（含新建渠道，也含今天没有 `pass_headers` 的存量渠道），等阶段二观测判定 `enforced` 后才追加。

   由此得到阶段一的 `auto` 语义：**有存量透传配置的渠道按当前内置预设透传但不做完整性校验；无存量透传配置的渠道（新建的，以及今天就没有 `pass_headers` 的存量渠道）不透传**。
   - 这修掉生产症状：出站头名集合以当前内置预称为准，不再被前端写回的旧清单决定，预检不再把高优先级渠道踢出候选。
   - 这也保持存量渠道行为不变：存量渠道今天就在透传动态头，阶段一之后仍透传，只是头名集合从旧快照换成当前预设。
   - “按现状保持”的确切定义：**保持的是"是否透传动态头"这一启用状态，不是旧快照里的头名集合**；头名集合一律以当前内置预称为准。
4. **注入点位置**（第 3 轮修订）：`middleware/distributor.go:957` 那一处早于凭据落定（`ContextKeyChannelKey` 在 `:1068`、`ChannelBaseUrl` 在 `:1080`），在该点算不出配置代次；`:953` 的 affinity 模板合并也在其前，其产出的预设清单会以 manual 身份进入。因此注入点必须**后移到凭据与 base_url 确定之后**，并把 affinity 模板产出的预设清单归类为 `source=template`（它本就是模板来源）。
   - **归类按头名归属，不按整条操作**（第 7 轮修订，评审 P2）：affinity 规则的 `param_override` 是管理员自己写的（`service/channel_affinity.go:493` 的 `mergeChannelOverride` 原样并入模板 operations），里面完全可以夹着 `X-Custom-*` 这类自定义头。因此只有**与当前 Codex 内置预设同名的头**归入 `source=template`，其余头名留在 `source=manual` 的操作里；整条判 template 会让自定义头在任何模式下被摘除且不再补回。
   - 与 §5.10 的迁移用同一套归属函数（同一份"预设头名集合 + `parseHeaderPassThroughNames`"实现），两处判定必须逐字一致，否则迁移结论与运行期结论会分叉。
5. 存量处置（一次性迁移，见 §5.10）：**按头名归属拆分**存量渠道中的无条件 `pass_headers` 操作——把属于模板预设的头名拆成独立的 `source=template` 操作，管理员手写的头名留在原 `source=manual` 操作里。拆分只重组操作、不增删任何头名，因此可逆。
   - **拆分范围同样只限选中 Codex 系 profile 的渠道**（第 7 轮修订，评审 P1）：预设头名集合取该渠道 profile 对应的那一份，而本机制只治理 `codex-cli` / `codex-desktop`。非 Codex profile 的渠道不进入扫描结果、不改写、不出现在迁移报告里——生产渠道 160（`claude-code@latest` + 整份 Codex 预设名）就是这条范围线的存在理由，它必须保持未标记，因为运行期永远不会为它摘除。
   - "预设头名集合"在这里必须显式写成 **`codex-cli` / `codex-desktop` 那两份**（`operation_setting.HeaderProfilePassThroughHeaders` 的这两个键），不能写成"当前内置预设"这种不含 profile 的说法。
   - 必须拆分而不是整操作判定的原因：旧前端会把预设清单**并进已有的无条件操作**（`web/default/.../header-profile-utils.ts:640-675` 的合并分支、`classic/.../headerProfile.helpers.js:659` 同构）。于是存量里存在"手写 `X-Custom-Trace` + 旧 Codex 清单"这种**混合操作**；按整操作判定它是 `manual`，`none` 档下模板头仍会被透传，核心目标在这个真实输入上直接失效。操作级来源标记无法同时表达"保留手写头"与"关掉模板头"，所以必须拆到头级归属。
   - 判定要按**归一化后的头名集合**做，不能按字符串原样比；头名大小写不敏感，`Session_id` 与 `Session-Id` 视为两个不同头名。取值形式**以现有解析器接受的全部输入为准，不得另写一份更窄的清单**：`parseHeaderPassThroughNames`（`relay/common/override.go:1640-1700` 一带）接受逗号分隔字符串、字符串化的 JSON 数组与对象（递归解析）、数组，以及对象形式且键为 `headers` / `names` / `header` 的三种（可并存）。迁移与运行时判定都必须复用该解析器，否则遇到库里已存在的合法形态会漏判、误归类或直接中止。
   - 迁移对每个渠道输出两份清单：**已归入 template 的头**与**未匹配、仍留在 manual 的头**。后者包括上述 `copy_header` 变体和任何不在预设集合内的自定义头——它们本就该始终生效，列出来只是让管理员确认。
6. 兜底：管理员手写的头名若恰好与预设同名，迁移无法区分。处置：迁移只做一次性拆分，拆分结果在渠道页可见、可人工纠正（把某个头在 `template` 与 `manual` 之间移动），并把"同名归属误判"记为一条 P2 遗留项（§7）。

**覆盖完整性判定**（"客户端发了、渠道覆盖不到"）以运行时的生效并集为准：预设清单 ∪ `source=manual` 的无条件清单 ∪ 命中条件的条件型清单（后者只在命中时透传，不计入完整性）。

### 5.3 选渠预检与运行期校验的拆分

现状有两道校验，本次把它们拆成职责明确的两个：

1. **选渠期**（`controller/relay.go` 的 `missingResponsesCodexDynamicHeaders`）：三档模式都不再因缺动态头跳过渠道；该函数只保留 `RequireCodexDynamicHeaderIdentity` 那条独立的客户端身份门（§5.8）。
2. **运行期**（`relay/channel/api_request.go` 的 `validateCodexProfileRuntimeHeaders`）：拆成两个独立检查——
   - **反伪造检查（所有模式都执行，但只对启用了 Codex 系 profile 的渠道生效）**：出站的动态头必须等于客户端原值，或等于受信派生值（`info.RuntimePassedRequestHeaders`）。覆盖范围是 `operation_setting.IsCodexDynamicRequestHeader` 认定的**全部**动态头——`session_id` / `session-id` / `thread-id` / `x-client-request-id` 以及全部 `x-codex-*`（判定函数见 `setting/operation_setting/channel_affinity_setting.go:72`）。只查 `x-codex-*` 前缀会漏掉"把真实会话值替换成固定值"这类伪造。
   - **完整性检查（仅 `passthrough`，以及 `auto` 且结论为 enforced 时执行）**：客户端发出的动态头必须都被原样透传。

反伪造检查不因模式放宽：它防的是"网关替客户端编造 Codex 身份"，与"要不要透传"无关。

### 5.4 auto 的观测状态机（阶段二）

**适用范围**（第 4 轮修订）：

- 状态机**只对 `auto` 档生效**。`none` 与 `passthrough` 不参与自动升降档：`none` 的语义就是"直接失败，不自动改档"（§5.1）；`passthrough` 一直注入，无需判定。
- `auto` 里只有**无存量透传配置**的渠道从 `unknown` 起步参与判定；**有存量透传配置**的渠道固定在注入行为，阶段二也不自动降级（§7 遗留项），因此只读不写观测。
- 只有"当前不注入动态头"的请求才产生有效观测：注入了就看不到上游对"无身份请求"的反应。

**注入决策表（唯一口径，§5.1 / §5.2 / §5.4 / §7.1 共用）**（第 5 轮修订：此前该表随 §5.4 重写被删除，而多处仍引用它，导致引用落点失效）：

| 档位 | 有存量透传配置 | 无存量透传配置（新建渠道，或今天没有 `pass_headers` 的存量渠道） |
| --- | --- | --- |
| `none` | 不注入，不校验 | 不注入，不校验 |
| `passthrough` | 注入 + 完整性校验 | 注入 + 完整性校验 |
| `auto`（阶段一） | **注入**（维持现状），不校验 | **不注入**（默认不带） |
| `auto`（阶段二） | 注入（阶段二不自动降级，见 §7 遗留项） | 不注入，直到观测判定 `enforced` |

"有存量透传配置"的判定：**无条件**的 `source=template` 操作，或**无条件**的、含 Codex 动态头的 `source=manual` 清单。**条件型操作不计入**（条件不满足时它本就不生效，见 §5.4 阈值段与 §5.10）。


**状态结构**（落在渠道 `settings.responses_capability_registry.codex_header_gate`；第 4 轮修订：单一 `status/source/evidence_count` 撑不住规则——成功与拒绝要分开计数、"24h 内无拒绝"需要独立时间戳、去重需要证据标识、`probe` 与 `observed_calls` 需要并存）：

```
codex_header_gate: {
  scopes: {
    "<scope key>": {
      generation: <upstream_generation>,
      observed: {                       // source=observed_calls
        status: "unknown" | "enforced" | "not_enforced",
        success_count, last_success_at,
        rejection_count, last_rejection_at,
        evidence_keys: [...],           // 去重标识，最多保留 8 条
        last_error_signature            // 枚举值，不存上游原文
        observed_at, expires_at
      },
      probe: {                          // source=probe，结构同上（可无 rejection 计数）
        status, observed_at, expires_at
      },
      lock: "" | "enforced" | "not_enforced",   // 管理员锁定，独立于两类证据
      lock_conflict_count, lock_conflict_last_at
    }
  }
}
```

- 生效结论 = `lock` 优先 → 否则 `observed` 与 `probe` 按优先级取（`observed_calls` > `probe`）。沿用既有 registry 用 `Observed` / `Probe` 两个指针并存的做法（`dto/channel_settings.go:256-259`）。
- `lock` 为空即未锁定。锁定/解锁只改 `lock` 字段，**不清除**两类证据；解锁后按证据重新得出结论。

**作用域键（六元）**：

```
(channel_id, model, transport, profile_base_id, client_kind, upstream_generation)
```

- `model`：取 `info.OriginModelName`（请求侧模型名，不是映射后的上游模型名）。
- `transport`：`responses` / `responses_compact` 分开（`/v1/responses` 与 `/v1/responses/compact` 是不同契约，不共用结论）。
- `profile_base_id`：`codex-cli` / `codex-desktop`。
- `client_kind`：本次请求是否携带 Codex 动态头，判据统一用 `operation_setting.IsCodexDynamicRequestHeader`（宽口径：`x-codex-*` 加 `session_id` / `session-id` / `thread-id` / `x-client-request-id`）。**不要**用 `HasCodexDynamicHeader`（只认 `x-codex-*`）——两处判据不同会让同一请求被归到不同桶。
- `upstream_generation`：见下。

**`upstream_generation` 的定义与递增点**（第 4 轮修订：`model.Channel` 现有时间字段只有 `CreatedTime` / `TestTime` / `BalanceUpdatedTime`，算不出代次，必须新增）：

- 新增字段 `settings.header_profile_generation`（int64，创建时初始化为 0）。
- 渠道更新时比较持久化行与新 payload 的以下项，任一变化即 +1：`base_url`、key 集合（数量与指纹，**不存明文**）、`model_mapping`、`header_profile_strategy`、`param_override`。
- 递增写入点与渠道更新同一事务；代次变化时该渠道所有 scopes 立即失效（按代次过滤即可，无需删除）。
- 多 key 渠道每请求轮换实际 key 不改变 key 集合，因此不会误递增。

**阈值与去重**（第 4 轮修订，统一口径）：

- **升档**：同一 scope 内 `rejection_count ≥ 2`，且这 2 条拒绝的**去重标识不同**、时间间隔 ≥60 秒。去重标识取**客户端会话标识**：本次请求的 `session-id`（缺失时退化为 `thread-id`，两者都缺失时退化为请求指纹前 12 位）——同一会话的多次拒绝只计一条，避免单个调用方靠连发扩大透传范围。第 1 条只记证据、不改状态、不改发送行为。
- **不采用既有的 distinct-user 阈值**（`ResponsesEncryptedReplayRejectedDistinctUserThreshold = 2`，`dto/channel_settings.go:184`）：本部署是单用户网关（日志里 userId 恒为 1），按不同用户计数会让 auto 永不触发。
- **降档**：`not_enforced` 需要 `success_count ≥ 2`（同样按去重标识）。
- **`enforced` 不自动降档**（第 4 轮修订：原设计的降档行不可达——一旦升为 `enforced` 就注入动态头，"不带动态头的请求成功"这类事件根本不会发生）。`enforced` 只在 24 小时到期时回 `unknown`，由下一轮观测重新判定；要立即改变只能由管理员锁定或改档。
- **写入节流只针对"结论未变且没有新增证据"的重复刷新**（第 5 轮修订：既有先例 `ResponsesEncryptedReplayAcceptedRefreshSeconds = 3600` 节流的是"已接受结论"的重复刷新，不是未达阈值的拒绝证据）。规则：
  - 同一 scope、同一结论、且**没有新增去重键、没有计数变化**时，1 小时内不重复落库（沿用 3600 秒先例），避免每请求一次行锁 + 整列读改写；
  - **新增去重键、计数变化、首次拒绝、状态变化必须立即原子落库**，不受节流限制。否则会出现"先有一条成功 → 60 秒后第一条拒绝被节流丢弃 → 后续另一条成功被判为 `not_enforced`"，违反"同窗口内存在身份拒绝不得判不校验"的约束，也让其他实例看不到那条被跳过的拒绝。

**转移表**（未锁定态；`observed` 与 `probe` 各自适用，探测见 §5.6）：

| 当前状态 | 事件 | 新状态 | 本次请求动作 |
| --- | --- | --- | --- |
| `unknown` | 未注入且上游成功（第 1 条） | `unknown`（记证据） | 不注入，正常返回 |
| `unknown` | 未注入且上游成功（去重后 ≥2 条） | `not_enforced` | 不注入 |
| `unknown` | 命中身份拒绝签名（第 1 条） | `unknown`（记 pending 证据） | 不注入，按原样失败返回 |
| `unknown` | 命中身份拒绝签名（去重后 ≥2 条） | `enforced` | 本次注入并按透传重发一次（§5.7） |
| `unknown` | 非身份类 4xx | `unknown` | 不改状态，按原样失败返回 |
| `not_enforced` | 未注入且上游成功 | `not_enforced`（刷新计数与时间） | 不注入 |
| `not_enforced` | 命中身份拒绝签名（第 1 条） | `not_enforced`（记 pending 证据） | 不注入，按原样失败返回 |
| `not_enforced` | 命中身份拒绝签名（去重后 ≥2 条） | `enforced` | 本次注入并按透传重发一次 |
| `not_enforced` | 非身份类 4xx / 5xx / 超时 / 网络错误 | `not_enforced` | 不改状态 |
| `enforced` | 命中身份拒绝签名 | `enforced`（刷新计数） | 已按透传发，不再重发 |
| `enforced` | 非身份类 4xx / 5xx / 超时 / 网络错误 | `enforced` | 按原样失败返回 |
| `enforced` | 24h 到期 | `unknown` | 重新按 `unknown` 判定（**不存在自动降为 `not_enforced` 的路径**） |
| 任意 | 24h 到期 | `unknown` | 按 `unknown` 处理 |
| 任意 | 5xx / 超时 / 连接错误 | 不变 | 不改状态、不记证据（这类结果与身份无关） |
| 未锁定 → 锁定 | 管理员 `lock=enforced/not_enforced` | 状态不变，`lock` 写入 | 立即按锁定值发送 |
| 锁定 → 解锁 | 管理员清空 `lock` | 按 `observed` / `probe` 证据重新得出结论 | 按结论发送 |

**相反证据的取舍**：同一 24 小时窗口内**拒绝证据优先于成功证据**——存在身份拒绝证据时不得判为 `not_enforced`。理由：漏判（该透传而没透传）直接打断会话可用性；误判（不该透传而透传）只是多带了会话标识，而标识本就来自同一客户端、发给同一上游。管理员可用 `lock=not_enforced` 覆盖。

**scopes 容量与清理**：每渠道 scopes 上限 **64** 条，超出按 `last_*_at` 最旧淘汰；仅在代次变化与到期时失效（按代次过滤，不做额外清理动作，避免与代次机制重复）。

**可见性与并发**：生产未开内存缓存（`common.MemoryCacheEnabled` 为 false），观测写入后对所有实例立即可见。开启内存缓存的部署存在跨实例滞后（`SyncChannelCache` 周期，默认 60 秒），因此观测写入必须照 `model/channel_responses_encrypted_replay.go:46-48` 的做法：先取行锁、事务内读取合并再写，并用 `model.CacheUpdateChannelOtherSettings` 同步本地缓存。

### 5.5 身份校验错误签名分类器

新增 `ClassifyCodexIdentityRejection(err *types.NewAPIError) (signature CodexIdentityRejectionSignature, ok bool)`，落在 `relay/common/`。

**输入必须按现有错误对象的实际能力定**（第 4 轮修订：原设计写 `body []byte`，但挂接点只有 `NewAPIError`——`RelayErrorHandler` 读完即关体，Responses 侧 `showBodyWhenFail=false` 时非 JSON 体只剩状态行文本）：

- 判据字段（按真实类型取，第 5 轮修订：`NewAPIError` 本身没有 `Message` / `Param`，那是 `ToOpenAIError()` 返回的 `OpenAIError` 的字段）：
  - `err.GetErrorCode()`、`err.StatusCode` / `err.OriginalStatusCode`、`err.Metadata`、`err.RelayError` —— 取自外层 `*types.NewAPIError`（`types/error.go:305-320`）；
  - 脱敏后的 `Message` 与 `Param` —— 先 `err.ToOpenAIError()` 转换，再从 `OpenAIError` 上读（`types/error.go:406` 一带）。
- **状态码取原始值**（`OriginalStatusCode` 一类字段），不能用可能被 5xx→400 重写、或被渠道 `status_code_mapping` 改写后的 `StatusCode`。
- **白名单必须按脱敏后的文本固化**：`Message` / `Param` 已过 `common.MaskSensitiveInfo`（`sess-` / `sk-` 之类会被替换成 `***`），照原文写的规则在真实数据上永远匹配不上。
- 拿不到可判文本（非 JSON 体且状态行无身份信息）→ 返回 `ok=false`，即"无法判定"，不改状态、不升档。

**判据**（保守，宁可漏判不误判）：

- 状态码属于 400 / 401 / 403；
- **必须点名某个 Codex 动态头**（`session-id` / `session_id` / `thread-id` / `originator` / 具体 `x-codex-*` 头名），且与"缺失/非法"语境同句出现；
- **禁止**仅凭 `codex` + `invalid`/`unsupported` 之类泛化组合判定（`The Codex model is unsupported`、`Invalid model gpt-6.2-codex: unsupported` 都是必须不命中的负例）；
- 优先使用结构化错误字段（`error.code` / `error.param`），只有结构化字段缺失时才退回文本判定。

**签名枚举**（命名空间统一为 `codex_identity_*`，只存枚举、不存上游原文）：`codex_identity_missing_header`、`codex_identity_invalid_value`、`codex_identity_forbidden`、`codex_identity_unsupported_client`。

**证据与授权分离**：单次命中只记 `pending` 证据；按 §5.4 的去重阈值（≥2 条、去重标识不同、间隔 ≥60 秒）才升为 `enforced`。因此上游单次措辞变化、或被诱导返回一条精心构造的错误，都不足以让网关开始扩大透传范围。

**实施前置条件**：从真实上游采集身份类拒绝样本并固化为白名单。生产现网没有这类样本（当前是网关自己在预检阶段就跳过了），**在采到样本之前 auto 不会自动升档**——这是有意的保守默认，也意味着阶段二上线初期 `auto` 的行为等同阶段一。

### 5.6 管理端"立即检测"

新接口（管理权限，注册在 `router/api-router.go` 的 AdminAuth 分组）：`POST /api/channel/:id/codex_header_gate/probe`。

**固定实验条件**：

- 两次请求必须使用**同一个 key、同一个模板、同一个 transport 端点、同一个模型、同一份最小 body**，唯一差异是动态头集合。
- 只有"不带动态头那次失败**且命中 §5.5 白名单**、带动态头那次成功"才产出 `enforced`；"不带成功 + 带失败"、两次都失败、失败非身份拒绝（429 / 5xx / 超时 / 连接错误）一律**无法判定**、不写状态。
- 探测可产出 `enforced` 与 `not_enforced` 两种结论（`not_enforced` 来自"不带且成功、带且也成功"这一对；仍要求两次条件严格一致）。

**动态头取值**（第 4 轮修订：原设计说"可从该渠道近期请求的审计里选取"不可行——`service/channel_header_policy_runtime.go:60-67` 的可见键只有 `originator` / `session_id` / `user-agent` / `x-client-request-id` / `x-codex-beta-features` / `x-codex-window-id` 六个，其余一律 `[redacted]`，且记的是**出站生效值**而非客户端原值）：

- 只接受管理员在探测对话框里**粘贴的真实客户端头**。
- 系统不伪造 `session-id` / `turn-metadata` 等标识：伪造值本身可能被上游拒绝，会把结论判歪。渠道测试链路还会丢弃 `{client_header:` 占位（`relay/channel/api_request.go:301`），拿不到真实值。
- 没有有效样本时接口返回"无法判定"，不写状态。
- 使用合成样本的探测必须记 `synthetic=true`，且**不参与**自动升档。

**执行与计费**：

- 探测需要一条**不写消费日志、不扣用户额度**的独立执行路径，具体改动点：
  - `controller/channel-test.go:108-112` 强制要求 `testUserID`，探测需允许匿名执行，否则消费记录会挂到调用管理员或 root 名下。
  - `controller/channel-test.go:616-633` 的成功路径无条件 `settleTestQuota` 并按 testUserID 调 `model.RecordConsumeLog`（TokenName 为"模型测试"、类型为消费），`DataExportEnabled` 时还会写 `LogQuotaData` 进入 quota_data 聚合。探测必须整体跳过这条结算与日志链路，而不只是跳过其中一处。
  - 给 `channelTestOptions` 增加"不结算、不写日志"的选项，探测走该选项。
- **探测必须绕过模式注入与运行期硬校验**：两次请求要分别带与不带动态头，不能套用 §5.2 的生效并集，也不能被 `validateCodexProfileRuntimeHeaders` 拦下。
  - `info.IsChannelTest` 在渠道测试的 setup **之后**才置位（`controller/channel-test.go:345` 一带），而模式注入发生在 setup 阶段，注入点在测试链路里同样生效。因此需要**一个在 setup 之前置位的独立上下文标记**（如 `ContextKeyChannelHeaderProbe`），供注入点与运行期校验识别并旁路；复用 `IsChannelTest` 做不到，置位时机不对。
  - 渠道测试自身的模板准备会重建 `dto.HeaderProfileStrategy` 字面量且只保留 4 个字段（`controller/channel_test_runtime_config.go:270-282` 一带），新增的 `passthrough_mode` 会被静默丢弃，使渠道测试与复用它的探测都退化成默认 `auto`。该处必须补上新字段。
- 探测证据写入 scope 的 `probe` 子对象，不得覆盖 `lock`。
- **限流与冷却**：路由挂 `middleware.CriticalRateLimit()`（同类先例 `npm_version_options/refresh`）；每渠道冷却 **5 分钟**，落点为 `options` 表（`model.KeyColumn()` 引用键列）而非进程内状态，保证多实例一致。
- 它消耗的是该渠道自己的上游额度，界面需如实说明，并要求管理员显式点击才发起。多 key 渠道禁用探测（结论无法归属到具体 key）。

**审计**：探测、锁定、解锁都写 `model.RecordLog(..., model.LogTypeManage, ...)`（controller 包内非测试代码已有 14 处该写法，另有 10 处在测试中；参照 `controller/channel_tag_policy.go:126`）。

### 5.7 同渠道补头重试

**适用范围**（第 4 轮修订）：

- 只覆盖普通 Responses 请求。opaque 加密回放请求走 `executeOpaqueOpenAIResponsesRequest`（`relay/responses_handler.go:582` 一带，注释明确"不做兼容性转换与重试处理"），**第一版不参与** `auto` 观测与补头重试，其既有 4xx 重试契约不被触碰。
- 理由：opaque 请求体是加密回放内容，重建它需要重开受管存储并保持字节一致，牵动既有加密回放契约，收益（会话透传）远小于风险。

**挂接点与请求体**（第 4 轮修订：顺序坑必须写明）：

- 参照 413 压缩恢复路径：在同一 `for {}` 循环内重建请求后 `continue` 一次。
- 请求体只能通过 `info.UpstreamRequestGetBody()` 工厂重新取得。`managedResponsesRequestBody` 只有 `io.Reader` 与 `Close`，**不可 Seek**，不能当作可复用请求体。
- **必须先分离存储 owner 与每次 HTTP attempt 的 reader 生命周期**（第 5 轮修订：这是补头重试能否成立的前提，之前的"先取新体再关旧体"只约束了重试分支内部顺序，管不住更早发生的关闭）：
  - 现状：普通转换路径把 `managedResponsesRequestBody`（其 `Close` 会关掉存储 owner，`relay/responses_handler.go:69-80`）直接交给 `http.NewRequestWithContext`（`relay/channel/api_request.go:702`），而 `doRequestWithClient` 在**返回响应之前**就调用 `req.Body.Close()`（`relay/channel/api_request.go:1118`）；存储一旦关闭，`UpstreamRequestGetBody()` 就返回 `ErrStorageClosed`（`common/body_storage.go:372` 与 `:530`）。
  - 也就是说：第一次真实发送返回时工厂就已经不可用——即使命中白名单并达到升档阈值，本次补头重试仍会因取不到请求体而失败。
  - 因此阶段二实施必须包含这一项改动：**发给 HTTP 端的是每次尝试新建的 reader**（由 `UpstreamRequestGetBody()` 产生，或对其做 `NopCloser` 包装使其 `Close` 不影响 owner），**存储 owner 只在整次请求结束时由 `defer closeManagedResponsesRequestBody` 关闭**。改动后 HTTP 客户端关闭请求体不再关闭存储。
  - 在此基础上，补头重试仍是"先取新体、成功后再关旧体"；取不到新体就不重试。
  - 验收必须经**普通 Responses 转换入口**与真实 HTTP 上游替身，覆盖"第一次身份拒绝 → 第二次补头成功"。
- `buildOpenAIResponsesRequestBody` 入口会把 `info.UpstreamRequestGetBody` 置 nil（`:1083` 一带），因此补头重试不能直接复用该入口重建，需要在重建前保存工厂引用或走显式传入工厂的分支。
- 与 413 先例的差别：413 是**重建**请求体（换内容），补头重试只改头，body 内容不变——因此复用工厂取到的原体即可，但必须重新走一遍 header override 构建。

**注入一致性**：

- 注入逻辑必须抽成共享函数（形如 `BuildEffectiveParamOverride(channelMeta, strategy, gateState, baseOverride)`），`middleware/distributor.go` 的注入点与 relay 内的补头重试都调用它；两处各算一遍必然漂移。签名用 `ChannelMeta` 而不是 `model.Channel`——relay 侧只拿得到 meta。
- 补头重试还要复位请求级头覆盖状态：`info.RuntimeHeadersOverride` 与 `info.UseRuntimeHeadersOverride`（`relay/common/relay_info.go:264` 与 `:269`）必须复位，否则上一轮的覆盖会带进重发。

**安全门**（与 413 恢复路径同口径，并补齐既有例外）：

- 请求已取消、usage 已结算（`ContextKeyUsageSettledBeforeRelayError`）、响应已写出（`c.Writer.Written()`）、流式首帧已下发、请求体无法重新取得——任一成立则不重试，直接返回错误。
- 沿用既有的 prelude-retry-safe 例外判定（流式前导已写但仍在可安全重试窗口内的既有规则），不得另立一套。
- 不占渠道重试预算：独立的 `passthroughRetryUsed` 标记，每请求最多一次。
- 重发成功只结算一次（与 §8"不改计费口径"一致，测试需断言）。

### 5.8 旧开关、模板语义与保存期校验

三个开关的优先级必须写死（第 1 轮修订：原设计把 `require_codex_dynamic_header_identity` 说成"保持现状不动"是错的——现状下 `allow_missing_codex_dynamic_request_headers=true` 会提前 `return nil`，把 `require` 那条一起短路掉）：

| 设置 | 语义 | 与新模式的关系 |
| --- | --- | --- |
| `header_profile_strategy.passthrough_mode` | 新三档 | 显式设定（`none` / `passthrough`）时最终决定本次的注入与校验行为 |
| `allow_missing_codex_dynamic_request_headers` | 旧开关，等价于"该渠道不做透传要求" | **只在 `passthrough_mode` 缺省或为 `auto` 时生效**：`true` 时视为该渠道处于 `none` 行为；不再短路 `require` |
| `require_codex_dynamic_header_identity` | 独立门：客户端请求必须带 `x-codex-*` 身份头 | 三档下都生效，不再被 `allow_missing` 短路 |

**优先级定死**（第 7 轮修订，评审 P2）：`passthrough_mode` 显式为 `none` 或 `passthrough` 时**忽略** `allow_missing`（管理员显式选的档位优先）；`passthrough_mode` 缺省或为 `auto` 时，`allow_missing=true` 把本次行为固定为 `none`，否则按 §5.4 的 `auto` 决策表（含存量 / 无存量）走。同一渠道两条同时命中时只有这两条规定，没有第三种解释。

改动 `allow_missing` 的短路行为属于有意的行为变更，必须在 CHANGELOG 里写明，并同步改写既有断言。

#### 模板语义清理

`dto.HeaderProfile.PassthroughRequired`：

- 字段保留（存量快照兼容），语义从“使用该 profile 必须透传”改为“该 profile 建议透传”。
- **仅对 Codex 系 profile（`codex-cli` / `codex-desktop`）** 不再作为保存期硬校验、运行期预检或运行期完整性校验的依据（第 4 轮修订）。非 Codex 的自定义 profile 若标了 `PassthroughRequired=true`，`collectRequiredHeaderProfilePassthroughHeaders` → `requireParamOverridePassHeaders` 的保存期强制清单契约**保持不变**（`controller/channel_header_profile_validation.go:76-92`）。
- UI 用它给新建渠道填默认模式建议（`codex-cli` / `codex-desktop` 建议 `auto`，其余模板不变），用户可改。

#### 保存期校验改写

`controller/channel_header_profile_validation.go` 的 `validateHeaderProfilePassthrough` 相应改写：

- 模式 `passthrough`：用户在 `param_override` 里没有无条件 `pass_headers` 时，**自动并入预设清单**再保存，并在响应里回报“已自动补齐 N 个头”（不再硬错误）。自动并入的操作标 `source=template` 并与已有条目**去重**（第 3 轮修订：标 manual 会导致之后切到 `none` 时它仍始终生效，达不到“关掉模板头”的目的；不去重则会在同一条操作里出现重复头名）。注意运行期 passthrough 档会用**当前内置预设替代**这条落库操作（§5.2 决策表：先摘除 template 操作再追加当前预设），因此保存期落库表达的是“管理员选择了透传”这一意图，而不是运行时的头名集合。这需要两处改动：`controller/channel.go:603-652` 的 `validateChannelOtherSettings` 目前只返回 error，要能返回补齐条数；`AddChannel` 的响应体（`controller/channel.go:984-987` 一带）需要带上该信息。
- 模式 `auto` / `none`：不再要求 `param_override` 里有 `pass_headers`；`validateCodexHeaderProfilePassthrough` 里“必须至少透传一个 x-codex-* 头”的要求随之取消。
- 注意与 §5.2 的关系：`passthrough` 档的“自动并入”是**保存时落库**（管理员显式选择了透传，把清单固化下来没有歧义），而 `auto` / `none` 档不落库、由运行时注入。这是有意的差别——显式选择可以固化，隐式推导不能。

### 5.9 存量测试与前端写回

**既有测试会被本设计打破**（第 1 轮修订：原设计只列了新增用例）：

| 位置 | 现状断言 | 改写方向 |
| --- | --- | --- |
| `controller/relay_codex_dynamic_headers_test.go:79` | 缺覆盖时 `missingResponsesCodexDynamicHeaders` 返回缺失头 | 改为断言三档下均不再跳过渠道 |
| `controller/channel_header_profile_test.go:380` 等 | 选 Codex 模板但未配 `param_override` 时保存被拒 | 改为断言不再硬拒绝 |
| `controller/channel_header_profile_test.go:1032`（`AddChannelRejectsBuiltinCLIHeaderProfileWithoutParamOverride`） | 内置 CLI/Codex profile 未配清单时保存被拒 | 改为断言不再硬拒绝 |
| `controller/channel_header_profile_test.go:698/841/1525` | 带 `PassthroughRequired` 的**自定义** profile 保存被拒 | 按 §5.8 **保持不变**（这三条是自定义 profile 的保存期拒绝测试，不受 Codex 放宽影响） |
| `relay/channel/api_request_test.go:413` | Codex profile 运行期校验 | 同上 |
| `web/default/tests/channel-header-profile-strategy.test.ts:322` | 快照写入 `passthrough_required` | 改为来源标记与模式序列化断言 |
| `web/classic/.../headerProfile.helpers.test.js:1482/2109/2144/2179/2470` | 同上 | 同上 |

**前端写回必须改掉**：两前端在保存渠道时会把预设清单并入 `param_override`（`web/default/.../channel-mutate-drawer.tsx:304,1226` → `header-profile-utils.ts:681-698`；classic `EditChannelModal.jsx:2577` → `headerProfile.helpers.js:542-562`）。这一行为要**只删除 Codex 系模板分支**（与 §5.11 一致；`passthroughRequired` 自定义 profile 的分支必须保留），改为只提交模式与身份头；`source` 标记由后端在注入时产生，前端不再需要维护那份会过时的清单常量（`header-profile-utils.ts:78` 的 `CODEX_DYNAMIC_HEADER_PASSTHROUGH_HEADERS` 随之删除）。

**前端回显必须剔除服务端字段**（第 3 轮修订落点修正）：真实回显是整份 `settings` 原样回传——`web/default/.../channel-form.ts:401,403` 与 `classic/.../EditChannelModal.jsx:1789`；`channel-form.ts:770` 与 `EditChannelModal.jsx:401` 那两处是"清除加密回放观测后同步本地快照"，不是回显落点。新增的 `codex_header_gate`（含人工锁定）必须在这条回显链路上剔除，否则管理员打开旧表单再保存就会把观测与锁定带回去（§5.10 的服务端无条件覆盖只能保护那 4 个既有字段）。

### 5.10 观测的持久化协议与存量标记迁移

**服务端所有权**（第 1 轮修订：`model/channel.go` 的服务端观测保留清单目前只有 `EncryptedReplay` / `Observed` / `ObservedTools` / `Source`，新观测不加进去就会被表单保存抹掉）：

- `model/channel.go:997` 的 `mergeServerOwnedCapabilityObservation` 在 Update 事务内**无条件**用持久化行的 `EncryptedReplay` / `Observed` / `ObservedTools` / `Source` 四个字段覆盖 payload（第 3 轮修订：此前表述为"仅在 payload 省略整个 registry 时保留"不准确——`controller/channel.go:1669` 的 `preserveResponsesCapabilityRegistryOnUpdate` 才是只兜省略的情况）。`codex_header_gate` 必须进这个无条件覆盖名单，否则表单回显会覆盖或抹掉它。
- 创建渠道与复制渠道的清理路径同样要纳入 `codex_header_gate`。
- 人工锁定必须走专用写入入口（服务端合并 + 校验 `upstream_generation`），不能靠表单回显整份 settings 写入。
- 观测写入必须带行锁与事务内读改写（照 `model/channel_responses_encrypted_replay.go:46-48` 的行锁与合并写入），避免并发写互相覆盖。服务端保留入口是 `controller/channel.go:1669` 的 `preserveResponsesCapabilityRegistryOnUpdate`，`model/channel.go:997` 的 `mergeServerOwnedCapabilityObservation` 是它的实现侧，两者都要扩展到新字段。

**存量标记迁移**：

- marker：`migration.channel_codex_passthrough_source.20261219`（沿用 `migration.<name>.<YYYYMMDD>` 命名，既有先例 `migration.channel_pin_order.20260829` 等）。
- **执行方式定死：启动时自动执行**（第 7 轮修订，评审 P2），与既有 `migrateChannelPinOrder()`（`model/main.go:804` 调用、`:859` 实现）同一条序列——服务进程起来时在 DB 初始化阶段跑完，不接受"等管理员点 apply"的方案，理由有三：① 管理员可能在迁移之前就把渠道切成 `none`，此时库里的旧清单仍是 `manual`，运行期永不摘除，`none` 静默失效；② 生产是多实例 + 容器重建，靠人工 apply 会让"迁移是否跑过"变成每个环境的隐式状态；③ marker 幂等后自动跑没有重复风险。管理员侧只保留**只读预览**（dry-run 报告与"重新核对来源"入口），不提供"跳过迁移先把模式切成非 auto"的路径。
- **marker 未完成时的门禁**：`marker` 不存在即视为迁移未跑完。此时保存期校验对**显式** `passthrough_mode`（`none` / `passthrough`）的写入直接拒绝，返回明确原因"来源拆分迁移未完成，暂时不能显式指定透传模式"；`auto`（含缺省）不受影响，因此升级窗口内渠道行为不变。dry-run 环境变量（见下）同样按 marker 未完成处理，避免"预览模式跑一半、渠道已被切成 none"。
- **唯一动作 = 按头名归属拆分**（第 3 轮修订：正文曾同时保留"整操作标记"与"混合操作拆分"两套算法，实施者会得到不同结果，现统一为后者）：**扫描范围只限"策略选中了 `codex-cli` 或 `codex-desktop`"的渠道**（第 7 轮修订，评审 P1），非 Codex profile 的渠道一律不进扫描、不改写、不进报告。对范围内的每个渠道的每个无条件 `pass_headers` 操作，按归一化后的头名集合拆成 template 部分（属于 `HeaderProfilePassThroughHeaders["codex-cli"]` / `["codex-desktop"]` 对应那一份预设）与 manual 部分（其余）：
  - 两部分都非空 → 拆成两个操作，template 在前、manual 在后，保持原有的相对顺序；
  - 只有 template 部分 → 整条标 `source=template`；
  - 只有 manual 部分 → 保持缺省（即 `manual`）；
  - 条件型操作（带 `conditions` / `when`）不参与拆分，保持 `manual` 且不受模式控制；
  - `keep_origin` 等非来源字段原样复制到拆出的两个操作上。
  - 头名归一化按 §5.2 第 5 条（存量处置）：**复用 `parseHeaderPassThroughNames`**，覆盖逗号串、字符串化 JSON 数组/对象、数组，以及对象键 `headers` / `names` / `header` 的全部形态；大小写不敏感，`Session_id` 与 `Session-Id` 视为两个不同头名。
  - **通配条目按字面归属、不展开**：`X-Codex-*` 本身就是内置预设的一项（`channel_affinity_setting.go:63`），因此库里已有的 `X-Codex-*` 归入 template；管理员手写的其它通配（如 `X-Custom-*`）不在预设集合内，保持 manual。拆分时通配条目整体移动，不做展开匹配。
  - 迁移对每个渠道输出两份清单：**已归入 template 的头**与**未匹配、仍留在 manual 的头**（后者含 `copy_header` 变体与任何自定义头，它们本就该始终生效，列出来供管理员确认）。
- 恢复方式：反向拆分（把 template 与 manual 合并回一条）不是字节级可逆，因此迁移前必须把原始 `param_override` 文本快照落盘（按渠道 id 归档），回滚时按快照原样还原。
- 原子性与并发：分批处理，每批在事务内提交；批内失败回滚该批并记录失败渠道；游标写进 marker 旁的进度项，支持断点续跑；全部成功后才写完成 marker。
- dry-run：仓库已有先例可参照——`model/channel_route_scope.go:1159` 的 `EnsureRouteFieldsBackfilled(tx, dryRun bool)` 就是"只读预览 + 显式应用"的写法，并有对应的 preview/apply 管理路由（第 4 轮修订：此前写作"没有先例"不准确）。本次照此提供 dry-run：打印将拆分/标记的渠道与操作清单，不写库。启动自动执行时由环境变量 `NEW_API_CODEX_PASSTHROUGH_MIGRATION_DRY_RUN=true` 切到只读模式（该模式下**不写 marker**，因此仍受上面"marker 未完成"的门禁约束）。
- 引用 `options.key` 必须走 `model.KeyColumn()`（MySQL 保留字）。

**回滚路径**：

- 旧二进制不认识 `passthrough_mode` 与 `codex_header_gate`：`common.UnmarshalJsonStr` 基于 jsonv2 且全仓未启用 `DisallowUnknownFields`（已核对 `common/json.go` 与全仓 grep），所以旧版读取新字段不报错。
- **但"读得到"不等于"能用"**：新版允许 `none` / `auto` 渠道不再落库 `pass_headers`，而旧版的选渠预检与运行期校验仍要求"客户端发了动态头就必须原样透传"（`controller/relay.go:2160`、`relay/channel/api_request.go:378`）。因此这类渠道在旧镜像下会被预检跳过、或被运行期校验拒绝，出现可用性回归。
- 因此**切回旧镜像前必须先执行一次配置回填**：把新版改为运行时注入的预设清单写回这些渠道的 `param_override`（等价于旧版的期望配置），回填完成并核对条数后才能切换镜像。注意**回填是面向旧二进制的兼容转换，不是迁移的逆操作**，两者不能混为一谈（见下方恢复方式）。
- **前端随镜像嵌入，回滚镜像即回滚前端**（第 3 轮修订：`main.go:45/51` 的 `go:embed all:web/*/dist` 与 `Dockerfile` 把 dist 拷进镜像）。切回旧镜像后旧前端会重新生效，而旧前端每次保存渠道都会把过时清单并入 `param_override` 的**第一个无条件 `pass_headers` 操作**（`web/default/.../header-profile-utils.ts:619-679` 一带）。因此：
  - **回填范围必须覆盖全部 Codex 渠道**（含 189 / 213 / 180 这类已存旧清单的），不能只覆盖"新版 `none`/`auto` 且无 `pass_headers`"的那些；
  - **回填内容必须是当前后端预设**（含 `X-Codex-Exclude`、`X-Codex-Exclude-Stream-Fields`、`X-Codex-*` 通配），否则旧镜像的预检仍会判缺失并跳过渠道；
  - **回滚验收必须包含"用旧前端保存一次渠道后，仍能通过旧预检"**；只验"回填后立即可用"不够。
- **`source=template` 的操作必须排在 `source=manual` 之前**（第 3 轮修订）：旧前端只并入**第一个**无条件 `pass_headers` 操作。template 在前时，旧清单被并进 template 操作（升级后 `none` 仍可摘除）；manual 在前时，旧清单被并进 manual 操作（`none` 关不掉，且迁移 marker 已完成不会重新拆分）。这是硬性契约，不只是实现细节。
- 回滚验收还要用旧路由与旧出站校验入口跑一遍"新版 `none`/`auto` 且无 `pass_headers`"的渠道，确认回填后旧镜像能正常服务这类渠道。
- 回滚后 `source` 标记的存活范围要分清：旧后端对 `param_override` 是 `*string` 原样存取（`model/channel.go:51` 与 Update 路径），**不会**删 `source`；但旧前端的结构化参数覆盖编辑器仍会删——因此"回滚后 source 存活"只在后端成立。
- **回滚窗口内丢失的来源标记必须有恢复路径**（第 4 轮修订）：上面的顺序是真实可达的——迁移完成 → 回滚旧镜像 → 管理员用旧版结构化编辑器保存渠道（`param-override-editor-dialog.tsx:777` 与 `ParamOverrideEditorModal.jsx:1413` 按白名单重建操作，会删掉 `source`）→ 再升级。此时原 template 操作退化成缺省 manual，而 marker 已完成、迁移不会重跑，`none` 档就再也关不掉这些头。因此必须规定：
  - 升级时执行一次**来源核对**：扫描"marker 已完成、但存在无 `source` 标记且头名集合与当前内置预设等值或为其子集的无条件 `pass_headers` 操作"的渠道，重新按 §5.10 的拆分规则标注，并输出核对清单；
  - 管理端提供"重新核对来源"的手动入口，用于覆盖核对规则覆盖不到的情况；
  - 验收必须包含完整往返顺序：迁移 → 回滚 → 旧编辑器保存 → 再升级 → 切 `none` 后检查真实出站头。
- 但旧版**写回** `settings` 时会按结构体重新序列化整个对象（`controller/channel.go:608-650` 一带），未知字段会被丢弃 → 回滚后再升级，`passthrough_mode` 回落为 `auto`（等价默认），`codex_header_gate` 回落为 `unknown`。这属于可接受的降级，但必须在发版说明里写明。
- **恢复方式只有一种**：迁移前的原始 `param_override` 文本快照按渠道 id 落盘，恢复时按快照原样写回。**不要用"删除 `source` 字段"充当恢复**——混合操作被拆成两条后，删标记既恢复不了原来那一条操作，也恢复不了原文与原有相对结构（第 4 轮修订：此前文档同时写了两种不等价的恢复口径）。
- 面向旧二进制的**回填**单独定义为兼容转换，与恢复互不替代：回填改变的是头名集合（补当前预设），恢复改变的是整条操作的原文。

**灰度与止血**：

- 新增全局开关（系统设置项）`codex_header_passthrough_auto_enabled`：关闭后 `auto` 一律退回"维持渠道现状"（存量渠道保持透传、新建渠道保持不带），用于发版后快速止血。
- 发版顺序：先发只带模式与开关、不改默认行为的版本 → 在生产把关键渠道显式锁定 → 再逐步放开 `auto` 判定。
- `auto` 的默认档必须保证**存量渠道行为不变**：存量渠道（已标记 `source=template` 或已配透传清单）在 `unknown` 态下的默认动作是"按渠道现有配置发送"，而不是一律不带。这与"新建渠道默认 auto=不带"并存，靠"是否已有透传配置"区分（§7 的定死项）。

### 5.11 前端

**阶段一 UI 范围**（第 7 轮修订，评审 P3：原条目把"立即检测 / 证据 / 人工锁定"与三档选择器并列，但那三项依赖 §5.5–§5.6 的观测与探测端点，属阶段二）：

- `web/default`：`features/channels/components/header-profile-strategy-editor.tsx` 增加三档选择器与每档语义说明；`lib/header-profile-utils.ts` 删除**它自己那份**过时清单常量（`:78` 的 `CODEX_DYNAMIC_HEADER_PASSTHROUGH_HEADERS`）与写回逻辑，改为只提交模式。
- `web/classic`：`components/table/channels/modals/HeaderProfileStrategySection.jsx` 与 `headerProfile.helpers.js` 同步；删除同源的写回逻辑。

**阶段二 UI 范围**（随 §7.1 阶段二的端点一起交付，不在阶段一计划内）：

- "立即检测"按钮（含真实头样本输入）、当前观测结论与证据展示、人工锁定 / 解锁入口，两前端各一套。
- 阶段一交付时这些入口**完全不出现**，不留"按钮在但点了报错"的半成品。
- **前端删除写回的范围只限 Codex 系模板**（第 3 轮修订）：`collectHeaderProfileRequiredPassHeaders` 有两个分支——Codex 模板分支（写 `CODEX_DYNAMIC_HEADER_PASSTHROUGH_HEADERS`）与 `passthroughRequired` 自定义 profile 分支（写该 profile 自己的头名）。**只删 Codex 分支**。自定义分支必须保留：后端 `collectRequiredHeaderProfilePassthroughHeaders` 对 `PassthroughRequired=true` 的非 Codex profile 仍要求清单（`controller/channel_header_profile_validation.go:76-92`），整体删除会让这类渠道新建时无法保存。内置非 Codex 模板（claude-code / gemini-cli / qwen-code / droid / agy）的 `PassthroughRequired` 为 false，不受影响。
- **参数覆盖编辑器必须保留并回写 `source`**（第 3 轮修订）：`web/default/.../param-override-editor-dialog.tsx`（`normalizeOperation` 与 `buildOperationsJson`）与 `web/classic/.../ParamOverrideEditorModal.jsx` 都按白名单重建 operation，管理员编辑一次参数覆盖就会把 `source` 静默删掉 → 该操作变成 `manual` → 永远生效 → `none` 又关不掉。`source` 必须纳入编辑器字段并原样回写；模板按钮（`channel-affinity-template.constants.js` 一带）插入的预设清单也必须带 `source=template`。
- **写回必须保留 `passthrough_mode`**（第 3 轮修订）：范围不止序列化函数一处——
  - 类型定义与读侧只有 4 个键（`web/default/.../header-profile-utils.ts:32-37` 与 `:1042`、`classic/.../headerProfile.helpers.js:440`），要加第 5 个键并解析它；
  - 策略对象被**按字面量重建**：`web/default/.../header-profile-strategy-editor.tsx` 的 `updateStrategy` 定义在 `:734`，7 处调用在 `:808/:861/:923/:997/:1016/:1037/:1063`，classic 侧 `EditChannelModal.jsx:1075/1083/1126/1168/1179/1213/1272/1318` 共 8 处；只给 `buildHeaderProfileStrategySettings`（`:1242` / `helpers.js:498`）加键不够——那些字面量重建点写入的是 undefined，仍会把模式冲回 `auto`。
  - 统一要求：**未显式改动模式时，保留 `settings` 里的原值**；只有管理员在 UI 里显式切换时才写入新值。
  - 缺 `passthrough_mode` 视为 `auto` 只解决“读”，“写”会把管理员选好的模式静默冲回 `auto`。
- **两份预设按钮都要带 `source=template`**（第 3 轮修订；第 7 轮点明保留哪一份，评审 P3）：除了策略编辑器，参数覆盖编辑器里还有独立的预设清单来源——`web/default/.../param-override-editor-dialog.tsx:355` 的 `CODEX_CLI_HEADER_PASSTHROUGH_HEADERS`（这份比 `:78` 还少 `Installation-Id` / `Parent-Thread-Id` / `Turn-State` 三个头）与 classic 同源的 `constants.js:48-60,117-121`。**这两处常量保留、不删**（编辑器"插入预设"按钮仍以它为数据源），只给它们产出的操作补 `source=template`；§5.11 上一节点名删除的是 `lib/header-profile-utils.ts:78` 的 `CODEX_DYNAMIC_HEADER_PASSTHROUGH_HEADERS` 与写回逻辑，不是这两处。清单内容与后端预设不一致不构成问题：运行期按 `source=template` 先摘除再追加当前内置预设（§5.2），落库清单只是编辑器插入时的占位；但两处按钮插入的操作必须带 `source=template`，否则会被当成 manual 而始终生效。
- **UI 要能纠正来源并查看生效结果**：提供"该头属于模板还是手写"的切换入口（§5.2 第 5 点的兜底），以及"查看本次请求最终生效的透传并集"的只读入口（排查用）。
- 两前端的渠道表单序列化：缺 `passthrough_mode` 视为 `auto`；回显时剔除服务端观测字段（含 `codex_header_gate`）。
- 文案：classic 需补 7 个语言文件词条（手工 raw-line 写入）；`web/default` 走 `bun run i18n:sync`。

### 5.12 观测状态的留痕

请求日志的 `request_header_policy`（`service/channel_header_policy_runtime.go`）新增字段（**注意命名冲突**：已有 `header_profile_mode` 指 fixed/round_robin/random，不能复用）：

- `codex_header_passthrough_mode`：`none` / `passthrough` / `auto`。
- `codex_header_gate_status`：本次生效的观测结论。
- `codex_header_gate_scope_key`：本次使用的观测作用域键。
- `codex_passthrough_injected`：本次是否注入了预设动态头。

`last_error_signature` 只落枚举。

## 6. 测试

Go 单测（`go test ./controller ./relay ./relay/common ./relay/channel ./service ./model`；注意 CI 的 `race-tests` 只覆盖 `./service ./model ./relay ./relay/common ./relay/helper`，`./relay/channel` 与 `./controller` 需单独跑，且本次改动落在 `relay/channel`）：

1. 三档模式的选渠期行为：`none` / `auto` / `passthrough` 均不因缺动态头跳过渠道。
2. 运行期校验拆分：`none` / `auto` 只做反伪造检查（`set_header` 伪造 `x-codex-*` 仍被拒）；`passthrough` 与 `auto`+enforced 额外做完整性检查。
3. §5.2 解析：预设注入位置正确；`source=manual` 的操作在 `none` 档仍生效；`source=template` 的操作在 `none` 档不生效。
4. 状态机：按 §5.4 转移表逐格断言（含先成功后拒绝、锁定期间拒绝、到期回 unknown、同级相反证据取 enforced）。
5. 分类器：命中 / 不命中样本各若干，含 `The Codex model is unsupported`、`Invalid API key` 等负样本；单次命中不升档，两条独立证据才升档。
6. 探测：固定 key/模板/端点/body；**不带动态头失败且命中身份拒绝白名单 + 带动态头成功** → 结论为 `enforced`；不带成功 + 带失败、或两次都失败、或失败非身份拒绝 → 一律"无法判定"、不写状态；不写消费日志、不扣额度；受冷却与限流约束；`source=probe` 不覆盖 `locked_*`。
7. 同渠道补头重试：注入预设后重建出站并重发一次；已取消 / 已结算 / 首帧已写 / 请求体不可 rewind 四种情况均不重试；重发成功只结算一次。
8. 观测持久化：渠道编辑保存（表单回显整份 settings）不抹掉观测与锁定；创建与复制渠道按预期清理；并发写观测不互相覆盖。
9. 迁移：按头名归属拆分、不改头名集合；幂等；断点续跑；中途失败回滚该批；dry-run 不写库；恢复一律按原文快照还原（不提供反向清标记作为恢复路径）。
10. 旧二进制兼容：带新字段的 settings 用旧解析路径读取不报错（以旧结构体反序列化断言）。
11. 保存期校验：`auto` / `none` 不再硬错误；`passthrough` 自动补齐并回报补齐条数。
12. 既有断言改写：按 §5.9 表格逐条更新，并保留原有覆盖意图。
13. 混合操作拆分（§5.2 第 5 条（存量处置））：存量“手写头 + 旧 Codex 清单”混合操作迁移后被拆成 template 与 manual 两个操作；切到 `none` 后模板头不再出站、手写头仍在。
14. 状态机边界（第 5 轮修订）：`not_enforced` 遇到第 1 条身份拒绝**不升档**（只记 pending），去重后 ≥2 条才升；`enforced` **不自动降档**（注入态下拿不到降档所需的成功证据），只随 24 小时到期回 `unknown`；`locked_*` 在任何事件下不变，解锁后按证据重新判定且证据保留。
15. 多 key 渠道（§5.4）：不参与自动升档与降档；探测接口对其禁用并返回明确提示。
16. 探测负控（第 2 轮修订）：不带动态头得到 429/5xx/超时 + 带动态头成功 → 结论为“无法判定”，不写状态；只有命中 §5.5 身份拒绝白名单的失败才构成负控。
17. opaque 路径（§5.7）：opaque 加密回放请求不进入观测与补头重试，其既有 4xx 重试契约不变；普通路径的 body 重开走 `info.UpstreamRequestGetBody` 工厂。
18. 反伪造覆盖范围（§5.3）：固定伪造 `Session_id` / `Thread-Id` / `X-Client-Request-Id` 在三种模式下都被拒（不只 `x-codex-*`）；受信派生值仍然放行。
19. 回滚（§5.10）：回填脚本把运行时注入的预设清单写回 `param_override`；回填后用旧路由与旧出站校验入口验证“新版 `none`/`auto` 且无 `pass_headers`”的渠道可正常服务。
20. 条件型 manual 清单不计入存量判据（§5.4 第 4 轮）：渠道仅有条件型 `pass_headers`（含 `conditions` 或 `when`）时不被判为"有存量透传配置"；条件命中走透传、条件不命中不注入预设，两条入口都断言真实出站头。
21. 迁移解析形态（§5.10 第 4 轮）：库里 `pass_headers` 的 value 分别为逗号串、字符串化 JSON、数组、`{"headers":[...]}`、`{"names":...}`、`{"header":...}` 时都能正确归一化拆分，与现有 `parseHeaderPassThroughNames` 的接受范围一致。
22. 回滚窗口往返（§5.10 第 4 轮）：迁移 → 回滚旧镜像 → 旧编辑器保存（丢 `source`）→ 再升级，来源核对把退化成 manual 的模板操作重新标回 template，切 `none` 后模板头不再出站。
23. 分类器接口（§5.5 第 4 轮）：以 `NewAPIError` 构造被 5xx→400 重写与渠道 `status_code_mapping` 改写过的错误，断言仍按原始状态码判定；`Message` 含 `sess-` / `sk-` 时按脱敏后文本命中；`showBodyWhenFail=false` 且无结构化字段时返回"无法判定"。
24. 观测阈值与去重（§5.4 第 5 轮）：去重粒度为**客户端会话标识**——同一 `session-id`（或 `thread-id`）的多次拒绝只计一条，不同会话且间隔 ≥60 秒的两条才升档；单用户部署下也能触发（不按 distinct user 计数）。
25. `enforced` 不自动降档（§5.4 第 5 轮）：升档后即使出现成功证据也不降为 `not_enforced`；24 小时到期才回 `unknown`；scope 的失效靠代次与到期**过滤**，不做额外删除动作。
26. 观测写入节流与 scopes 上限（§5.4 第 5 轮）：同 scope 同结论**且无新增证据**时 1 小时内不重复落库；新增去重键 / 计数变化 / 首次拒绝 / 状态变化立即原子落库；scopes 超过 64 条按最旧淘汰。
27. 补头重试的请求体顺序（§5.7 第 4 轮）：先取新体再关旧体，工厂在旧体关闭后不可用时不做重试；`buildOpenAIResponsesRequestBody` 把工厂置 nil 的分支不被误用；共享注入函数在选渠期与 relay 内给出相同生效值。
28. 锁定与解锁（§5.4 第 4 轮）：锁定立即改变本次发送行为且不被证据覆盖；解锁后按证据重新得出结论，证据不被清除。
29. 非 Codex profile 渠道不参与（§5.1 第 7 轮）：`claude-code` 渠道存着整份 Codex 预设名（复刻生产渠道 160 的形态）时，注入不摘除、不追加 claude 预设；迁移不拆分、不标来源、不进报告；三种模式对它都无效果。
30. affinity 模板归类的头级限制（§5.2 第 4 条）：affinity 规则里的 `pass_headers` 同时含预设名与 `X-Custom-*` 时，只有预设名归 `template`，`X-Custom-*` 留在 `manual`；切 `none` 后预设头不再出站，`X-Custom-*` 仍在。
31. 旧开关与模式的优先级（§5.8 第 7 轮）：`passthrough_mode=passthrough` 且 `allow_missing=true` 时按 `passthrough` 走（注入并从当前预设取）；`passthrough_mode` 缺省或 `auto` 且 `allow_missing=true` 时按 `none` 走（不注入、不做完整性校验）；`allow_missing=true` 不再短路 `require_codex_dynamic_header_identity`。
32. 迁移门禁（§5.10 第 7 轮）：marker 未完成时保存显式 `none` / `passthrough` 被拒并给出原因；`auto` 仍可保存；marker 完成后放行。

前端测试：`web/default/src/features/channels/lib/channel-form.test.ts` 与 `web/classic/src/components/table/channels/modals/headerProfile.helpers.test.js` 补三档序列化、来源标记、旧数据兼容、**保存后不抹掉服务端观测**（评审指出这一条原设计完全没覆盖）。

CI 门禁沿用 `.github/workflows/repo-gates.yml`。

## 7. 实施前必须定死的决策（第 1 轮评审要求从"实施中确定"提升）

| 事项 | 建议取值 | 影响 |
| --- | --- | --- |
| 分类器白名单来源 | 从真实上游采集拒绝样本后固化枚举；采集不到则 auto 不自动升档 | 决定 auto 何时才能真正工作 |
| `auto` 未知态的默认动作 | 存量渠道（已有透传配置）按现状发送；无透传配置的渠道按"不带"发送 | 决定发版是否改变存量行为 |
| 相反证据取舍 | 取 `enforced`（§5.4） | 决定可用性与隐私的偏重 |
| 全局止血开关默认值 | 随版本默认开启 `auto` 判定，但保留一键关闭 | 决定发版后的可回退性 |
| 观测作用域粒度 | §5.4 的六元键（channel_id、model、transport、profile_base_id、client_kind、upstream_generation） | 决定模型/模板/凭据变化时的失效规则 |
| 来源标记误判（手写清单恰好等于预设） | 先只做一次性迁移 + UI 可人工纠正 | 遗留项 P2，见 §5.2 第 6 条 |
| 存量渠道在阶段二是否自动降级 | 不自动降级（维持注入），要降级需管理员显式切换；抽样观测另立项 | 遗留项：决定"存量渠道永远透传"是已知行为而非缺陷 |
| 多 key 渠道的自动判定 | 禁止自动升降档与探测（§5.4） | 遗留项：key 维度无法在不泄露密钥的前提下稳定标识 |
| 证据去重标识 | **以客户端会话标识为唯一去重键**：优先 `session-id`，缺失时回退 `thread-id`，两者都缺失才回退请求指纹前 12 位；同一会话的多次拒绝只计一条，两条证据还需间隔 ≥60 秒（与 §5.4、§6 第 24 项同口径） | 决定单个调用方能否靠连发两次失败扩大透传范围 |
| `enforced` 的回落方式 | 只在 24 小时到期时回 `unknown`，不自动降为 `not_enforced` | 注入态下拿不到"无动态头请求成功"这类事件，自动降档不可达 |
| 观测写入节流 | **仅当“同 scope 同结论且无新增去重键、无计数变化”时才节流** 1 小时（沿用 3600 秒先例）；新增去重键、计数变化、首次拒绝、状态变化必须立即原子落库（与 §5.4、§6 第 26 项同口径） | 既避免每请求一次行锁与整列读改写，又不丢弃尚未达阈值的拒绝证据 |
| scopes 容量 | 每渠道 64 条，超出按最旧淘汰 | settings 是整列读改写，需限制放大 |
| 探测冷却 | 5 分钟，落 `options` 表（多实例一致） | 探测会真实消耗上游额度 |
| 分类器白名单来源 | 从真实上游采集拒绝样本后固化；采不到则 auto 不自动升档 | 阶段二上线初期 `auto` 行为等同阶段一 |
| 混合操作（手写头 + 模板头混在一个操作） | 迁移时按头名归属拆成 template 与 manual 两个操作 | 决定 `none` 档能否真正关掉模板头 |
| 多 key 渠道的自动判定 | 禁止自动升/降档，只允许显式模式或人工锁定 | 决定 auto 的适用范围 |
| opaque 加密回放请求是否参与 | 第一版不参与观测与补头重试 | 避免触碰既有 opaque 重试与字节保持契约 |
| 回滚到旧镜像前的配置回填 | 必须先回填预设清单再切镜像 | 否则旧镜像会拒绝新版 `none`/`auto` 渠道 |
| `not_enforced` 证据的适用范围 | 只接受“客户端携带 Codex 动态头”的请求 | 普通客户端没有动态头可透传，其成功与“上游是否校验身份”无关 |
| 作用域键的代次字段 | 新增 `settings.header_profile_generation`，不含密钥材料 | `model.Channel` 现无此类字段；作用域键不能放 key |
| 注入点位置 | 后移到凭据与 base_url 落定之后 | `distributor.go:957` 早于 `:1068`/`:1080`，算不出代次 |
| affinity 模板产出的预设清单归类 | **只把与当前 Codex 内置预设同名的头**归入 `source=template`，其余头名留在 `source=manual`（§5.2 第 4 条） | 它本就是模板来源，不该被当成管理员手写而始终生效；但整条操作判 template 会把管理员在规则里夹的自定义头一起摘掉且不再补回 |
| 本机制的 profile 适用范围 | **只限策略选中 `codex-cli` / `codex-desktop` 的渠道**；其他 profile 不拆分、不标记、不摘除、不注入（§5.1 / §5.2 / §5.10） | 非 Codex profile 渠道里存的 Codex 头名清单（生产渠道 160）若被标成 template，运行期永远不会为它摘除，`none` 静默失效 |
| 迁移执行方式 | 启动时自动执行（marker 幂等 + dry-run 环境变量），管理员侧只读预览；marker 未完成时拒绝显式写入 `none` / `passthrough` | 决定"先切 none 后迁移导致 none 不生效"是否可达 |

## 7.1 交付分期

本设计的复杂度集中在 `auto` 的自动判定，而生产的实际问题（189 / 213 / 180 被选渠预检跳过、优先级不生效）**只靠阶段一即可解决**。因此分两期交付：

- **阶段一（解决生产命中问题）**：三档模式 + `pass_headers` 来源标记 + 前端不再写回清单 + 运行时注入预设 + 运行期校验拆分（反伪造 / 完整性）+ 存量来源拆分迁移 + 两前端 UI + 既有测试改写。
  - 阶段一还必须包含**渠道测试入口的模式保留修复**（第 3 轮修订：`controller/channel_test_runtime_config.go:270-282` 的 `prepareChannelTestRequestHeaders` 重建 `HeaderProfileStrategy` 时只保留 4 个字段，`passthrough_mode` 会在进入 setup 之前被丢弃）。否则管理员用阶段一 UI 测试 `none` 或 `passthrough` 渠道时，实际发出的请求按缺省 `auto` 走，测试行为与业务请求的显式模式不一致。同时把普通 `TestChannel` 的三档出站测试纳入阶段一；探测专用的旁路标记随阶段二实现。
  - 阶段一之后，存量渠道的模板清单由运行时按**当前内置预设**注入，不再被前端的旧清单覆盖，预检不再把高优先级渠道踢出候选——生产症状直接消失。
  - 阶段一的 `auto` 行为按 §5.4 的注入决策表执行：**有存量透传配置的渠道维持透传**（头名集合换成当前内置预设，启用状态不变），**无存量透传配置的渠道不注入**。
  - **"阶段一不改变存量行为"只说一半**（第 7 轮修订，评审 P2）：对有存量透传配置的存量渠道成立；对**无存量透传配置的 `auto` 渠道不成立**——选渠期跳过被移除后，它们从"被跳过"变成"被选中但不带动态头发出"，上游若校验 Codex 身份就会拒绝。生产有 12 个这样的渠道（1 / 2 / 72 / 115 / 116 / 119 / 120 / 130 / 138 / 141 / 146 / 206，均 `status=2` 已停用），阶段一上线**不自动**为它们切换模式，重新启用前由管理员显式选择（切 `passthrough` 或确认上游不校验）。
  - **迁移不写 `passthrough_mode`**（第 3 轮明确）：存量渠道缺省即 `auto`，而 `auto` 对“有存量透传配置”的渠道就是注入当前预设——正是修复所需行为。迁移只加来源标记、不改模式，避免把“没配过透传”的渠道错误地标成有配置。
  - 判定依据是**拆分后是否存在 `source=template` 操作或含 Codex 动态头的 manual 清单**；生产现状核对为 26 个渠道带 Codex profile，`allow_missing_codex_dynamic_request_headers` 与 `require_codex_dynamic_header_identity` 两个旧开关当前均无渠道启用。
  - **适用范围只限 Codex 系 profile 渠道**（第 7 轮修订，评审 P1）：非 Codex profile（如 `claude-code`）的渠道不参与迁移拆分、不标来源、不摘除、不注入，行为与今天一致（生产渠道 160 属此类）。
  - 已知限制（第 3 轮补充，第 7 轮扩大）：阶段一没有自动识别能力，**任意无存量透传配置的 `auto` 渠道**（不只是新建渠道）若落在“会校验 Codex 身份”的上游，会持续失败直到阶段二上线；管理员发现后显式切 `passthrough` 即可。阶段一上线前应对关键渠道显式指定模式。
- **阶段二（自动判定，需前置条件）**：`auto` 的被动观测、错误签名分类器、观测状态机与作用域键、探测接口、同渠道补头重试、全局止血开关与灰度；**以及两前端的"立即检测 / 观测结论与证据 / 人工锁定"界面**（§5.11，与端点一起交付）。
  - 前置条件：阶段一已在生产稳定运行；已从真实上游采集到身份拒绝样本并固化为白名单；§5.5 的分类器经独立评审。
  - 没有样本之前，阶段二的自动升档保持关闭（只记 pending 证据），这是有意的保守默认。

## 8. 给实施者的说明

- 实现顺序建议：先落模式字段与前端"不再写回清单"（§5.2 / §5.11），再拆运行期校验（§5.3），然后是状态机与分类器（§5.4 / §5.5），接着是同渠道补头重试（§5.7）与探测接口（§5.6），最后是观测持久化协议、迁移与文档（§5.10）。
- 每一步都要有先红后绿的测试；不要为"先跑通"加静默回退。
- 隔离环境验证：不要用 `SYNC_UPSTREAM_BASE`——它控制的是模型与供应商元数据 JSON 的地址（`controller/model_sync.go:46`），不是 Responses 上游基址。正确做法是给隔离环境配置一个指向本地替身的渠道 `base_url`，并在替身侧观察出站请求头。
- 本设计不改变任何计费口径，不改变 `/v1/responses` 的协议转换行为；但同渠道补头重试必须断言不重复结算。
