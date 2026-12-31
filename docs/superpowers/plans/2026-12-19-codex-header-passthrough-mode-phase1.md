# 渠道 Codex 动态头透传可选模式（阶段一）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把渠道"使用身份模板"与"透传真实客户端 Codex 动态头"拆成三档可选模式（`none` / `passthrough` / `auto`，默认 `auto`），透传清单改为运行时按当前内置预设注入，并让存量渠道行为保持不变，从而消除生产上高优先级渠道被选渠预检跳过的根因。

**Architecture:** 后端在 `param_override` 的 `pass_headers` 操作上引入来源标记（`template` / `manual`），选渠完成后由一个纯函数按模式重算本次生效的 param override（先摘除 template 操作，再按需把当前内置预设作为 template 操作追加在最前）；运行期校验拆成"来源可溯检查"（所有档都做，仅 Codex profile 渠道）与"完整性检查"（仅实际注入的档做）；选渠期不再因缺动态头跳过渠道。存量数据由一次性 marker 迁移按头名归属拆分。

**Tech Stack:** Go 1.27.5 + Gin + GORM（SQLite / MySQL / PostgreSQL 三库兼容）；`web/default`（Rsbuild + Tailwind/Radix，bun）、`web/classic`（Vite + Semi Design，bun）。

**Spec:** `docs/superpowers/specs/2026-12-19-codex-header-passthrough-mode-design.md`（本计划只覆盖 §7.1 的阶段一；§5.4–§5.7 的观测状态机、分类器、探测、补头重试，以及随之需要的"前端回显剔除 `codex_header_gate`"，均属阶段二，不在本计划内）

## Global Constraints

- 全程中文沟通；代码、注释、日志字符串、Markdown 不使用 Emoji 或装饰性 Unicode 符号。
- 业务代码禁止直接调用 `encoding/json` 的编解码函数，统一走 `common.Marshal` / `common.Unmarshal` / `common.UnmarshalJsonStr` / `common.DecodeJson` / `common.GetJsonType`（`common/json.go`）。
- 数据库访问使用 GORM 与参数化查询；不写单一方言迁移语句；引用 `options` 表的 `key` 列必须走 `model.KeyColumn()`（MySQL 保留字）。
- 后端最小验证命令：`go test ./controller ./relay ./relay/common ./relay/channel ./service ./model -count=1`（CI 的 `race-tests` 不含 `./relay/channel` 与 `./controller`，本地必须自己带上）。
- `web/default` 门禁：`bun run format:check`、`bun run lint`、`bun run typecheck`、`bun run test`、`bun run build`；新增文案用 `bun run i18n:sync`。
- `web/classic` 门禁：`bun run lint`、`bun test`、`bun run test:node`、`bun run build`、`bun run i18n:coverage`、`bun run i18n:complete`；**禁止**运行 `i18next-cli extract`，新词条手工按原始行写入全部 7 个语言文件（en、fr、ja、ru、vi、zh-CN、zh-TW）。
- 涉及 `CHANGELOG.md` 的提交前运行 `make verify-versioning`。
- 提交按显式路径 `git add`，不使用 `git commit -a` / 带路径提交；禁止 `git reset --hard`、`git checkout --`、`git clean`（共享工作区有其他会话的未提交改动）。
- 本计划不改生产配置、不改任何渠道的权重与优先级、不改模型路由；生产升级与发版不在本计划范围。
- 模式取值与缺省：`none` / `passthrough` / `auto`，缺省与无法识别的值一律按 `auto` 处理。
- 阶段一的 `auto` 语义（唯一口径，见 spec §5.4 注入决策表）：有存量透传配置 → 注入当前内置预设、不做完整性检查；无存量透传配置 → 不注入。

## Review Focus

实施与验收时必须专门盯住这五条——它们是 spec 逐轮评审中最容易被"实现了但没生效"的地方，每条在对应任务里都有钉死的测试：

1. **存量渠道上线后的出站头集合**：库里存的是旧清单（无 `source`）的渠道，阶段一之后实际出站必须等于**当前内置预设**（含 `X-Codex-Exclude`、`X-Codex-Exclude-Stream-Fields`、`X-Codex-*`），不是旧清单——否则生产症状原样保留。→ Task 3、Task 7。
2. **条件型 manual 清单**：带 `conditions` / `when` 的 `pass_headers` 不得被当成"有存量透传配置"，否则条件不满足的请求也会收到整份预设动态头，条件控制被绕过。→ Task 2。
3. **前端参数覆盖编辑器丢 `source`**：编辑器按白名单重建 operation，管理员编辑一次就把 `template` 抹成缺省 `manual`，`none` 再也关不掉。→ Task 8、Task 9。
4. **前端重建策略对象丢 `passthrough_mode`**：两前端有多处按字面量重建 `header_profile_strategy`，未显式改动时必须保留原值，否则模式被静默冲回 `auto`。→ Task 8、Task 9。
5. **迁移只加标记、可回退**：迁移不得增删任何头名；dry-run 不写库；单批失败只回滚该批；恢复一律按迁移前的原文快照，不提供"反向删标记"作为恢复路径。→ Task 7。

---

### Task 1: 模式与来源标记的数据结构

**Files:**
- Modify: `dto/header_profile.go`（`HeaderProfileStrategy` 结构体附近，约 `:47-52`）
- Modify: `relay/common/override.go`（`ParamOperation`，`:59-69`）
- Test: `dto/header_profile_passthrough_mode_test.go`（新建）
- Test: `relay/common/param_operation_source_test.go`（新建）

**Interfaces:**
- Consumes: 无
- Produces:
  - `dto.HeaderProfilePassthroughMode`（string），常量 `HeaderProfilePassthroughModeNone = "none"`、`HeaderProfilePassthroughModePassthrough = "passthrough"`、`HeaderProfilePassthroughModeAuto = "auto"`
  - `dto.HeaderProfileStrategy.PassthroughMode HeaderProfilePassthroughMode`，JSON 键 `passthrough_mode`
  - `func (s *dto.HeaderProfileStrategy) GetPassthroughMode() dto.HeaderProfilePassthroughMode`（`s == nil`、字段为空或无法识别时返回 `auto`）
  - `common.ParamOperation.Source string`，JSON 键 `source`；常量 `common.ParamOperationSourceTemplate = "template"`、`common.ParamOperationSourceManual = "manual"`
  - `func (op common.ParamOperation) IsTemplateSourced() bool`
  - `func common.ParseParamOperations(raw map[string]interface{}) ([]common.ParamOperation, bool)`（把现有未导出的 `tryParseOperations` 提为导出函数，行为不变）

- [ ] **Step 1: 写失败测试** — `dto/header_profile_passthrough_mode_test.go`

```go
func TestGetPassthroughModeDefaultsToAuto(t *testing.T) {
    var nilStrategy *dto.HeaderProfileStrategy
    require.Equal(t, dto.HeaderProfilePassthroughModeAuto, nilStrategy.GetPassthroughMode())
    require.Equal(t, dto.HeaderProfilePassthroughModeAuto, (&dto.HeaderProfileStrategy{}).GetPassthroughMode())
    require.Equal(t, dto.HeaderProfilePassthroughModeAuto,
        (&dto.HeaderProfileStrategy{PassthroughMode: "unknown-value"}).GetPassthroughMode())
    require.Equal(t, dto.HeaderProfilePassthroughModeNone,
        (&dto.HeaderProfileStrategy{PassthroughMode: dto.HeaderProfilePassthroughModeNone}).GetPassthroughMode())
}

func TestPassthroughModeJSONRoundTrip(t *testing.T) {
    // 经 common.Marshal / common.UnmarshalJsonStr 往返，字段名必须是 passthrough_mode
}
```

- [ ] **Step 2: 写失败测试** — `relay/common/param_operation_source_test.go`

```go
func TestParamOperationSourceOmittedMeansManual(t *testing.T) {
    ops, ok := common.ParseParamOperations(map[string]any{
        "operations": []any{map[string]any{"mode": "pass_headers", "value": []any{"Thread-Id"}}},
    })
    require.True(t, ok)
    require.False(t, ops[0].IsTemplateSourced())
}

func TestParamOperationSourceTemplateRoundTrip(t *testing.T) {
    // {"mode":"pass_headers","source":"template"} 解析后 IsTemplateSourced() 为真；
    // 序列化回 JSON 时 source 为空则不输出该键（omitempty）
}
```

- [ ] **Step 3: 运行确认失败**

Run: `go test ./dto ./relay/common -run 'PassthroughMode|ParamOperationSource' -count=1`
Expected: 编译失败（字段与方法未定义）

- [ ] **Step 4: 实现** — 在 `dto/header_profile.go` 加模式常量、字段与 `GetPassthroughMode`；在 `relay/common/override.go` 的 `ParamOperation` 加 `Source` 字段、来源常量、`IsTemplateSourced`，并把 `tryParseOperations` 改名导出为 `ParseParamOperations`（同步全部调用点）。

- [ ] **Step 5: 运行确认通过**

Run: `go test ./dto ./relay/common -run 'PassthroughMode|ParamOperationSource' -count=1`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add dto/header_profile.go dto/header_profile_passthrough_mode_test.go relay/common/override.go relay/common/param_operation_source_test.go
git commit -m "feat(header-profile): 新增透传模式字段与 pass_headers 来源标记"
```

---

### Task 2: 生效并集与注入决策纯函数

**Files:**
- Create: `service/channel_header_passthrough.go`
- Test: `service/channel_header_passthrough_test.go`

**Interfaces:**
- Consumes: Task 1 的 `dto.HeaderProfileStrategy.GetPassthroughMode`、`common.ParamOperation.Source` / `IsTemplateSourced` / `ParseParamOperations`；`operation_setting.HeaderProfilePassThroughHeaders`、`operation_setting.IsCodexDynamicRequestHeader`
- Produces:
  - `func service.CodexPassthroughPresetHeaders(profileBaseID string) []string` — 直接返回内置预设（原样含 `X-Codex-*` 通配，不展开）
  - `func service.StrategyHasCodexProfile(strategy *dto.HeaderProfileStrategy) bool` — 按 `@` 前缀判定 `codex-cli` / `codex-desktop`
  - `func service.HasUnconditionalPassthroughConfig(strategy *dto.HeaderProfileStrategy, base map[string]any) bool`
  - `func service.ShouldInjectCodexPassthrough(strategy *dto.HeaderProfileStrategy, hasExistingConfig bool) bool`
  - `func service.BuildEffectiveParamOverride(strategy *dto.HeaderProfileStrategy, injectPreset bool, base map[string]any) map[string]any`
  - `func service.CodexDynamicHeaderNamesCovered(strategy *dto.HeaderProfileStrategy, effective map[string]any) []string` — 生效并集（供 Task 4 完整性检查复用）

- [ ] **Step 1: 写失败测试** — 存量判据与条件型排除（Review Focus 第 2 条）

```go
func TestHasUnconditionalPassthroughConfigExcludesConditionalOps(t *testing.T) {
    conditional := map[string]any{"operations": []any{map[string]any{
        "mode": "pass_headers", "value": []any{"X-Codex-Window-Id"},
        "conditions": []any{map[string]any{"path": "metadata.user_fields.send_identity", "mode": "equals", "value": "true"}},
    }}}
    require.False(t, service.HasUnconditionalPassthroughConfig(codexStrategy(), conditional))
}

func TestHasUnconditionalPassthroughConfigAcceptsManualDynamicHeaders(t *testing.T) {
    // 无条件 manual 清单含 X-Codex-Window-Id → true；只含 X-Custom-Trace → false
}
```

- [ ] **Step 2: 写失败测试** — 注入 = 先摘除再追加，且 template 排在最前

```go
func TestBuildEffectiveParamOverrideStripsTemplateThenAppendsPreset(t *testing.T) {
    base := map[string]any{"operations": []any{
        map[string]any{"mode": "pass_headers", "source": "template", "value": []any{"Thread-Id"}},
        map[string]any{"mode": "pass_headers", "value": []any{"X-Custom-Trace"}, "keep_origin": true},
    }}
    out := service.BuildEffectiveParamOverride(codexStrategy(), true, base)
    ops, ok := common.ParseParamOperations(out)
    require.True(t, ok)
    require.Len(t, ops, 2)
    require.True(t, ops[0].IsTemplateSourced(), "template 操作必须排在最前（旧前端只并入第一条）")
    require.Subset(t, service.CodexPassthroughPresetHeaders("codex-cli"), namesOf(ops[0]))
    require.Equal(t, []string{"X-Custom-Trace"}, namesOf(ops[1]))
}

func TestBuildEffectiveParamOverrideWithoutInjectionDropsTemplateOnly(t *testing.T) {
    // injectPreset=false → 仅剩 manual 操作，模板头一条不剩
}

func TestBuildEffectiveParamOverrideIsIdempotent(t *testing.T) {
    // 连续两次调用结果一致（不重复追加、不丢 manual）
}
```

- [ ] **Step 3: 写失败测试** — 取值形态全覆盖（与现有解析器同口径）

```go
func TestPresetMatchingCoversAllValueShapes(t *testing.T) {
    // 逗号串、字符串化 JSON 数组、字符串化 JSON 对象、数组、{"headers":..}、{"names":..}、{"header":..}
    // 七种写法都要被 HasUnconditionalPassthroughConfig 与摘除/追加逻辑正确识别
}

func TestWildcardHeaderAssignedByLiteralMembership(t *testing.T) {
    // 库里已有的 "X-Codex-*" 归入 template（它是预设的一项）；
    // 手写的 "X-Custom-*" 保持 manual，且拆分时通配条目整体移动不展开
}
```

- [ ] **Step 4: 运行确认失败**

Run: `go test ./service -run 'PassthroughConfig|EffectiveParamOverride|PresetMatching|WildcardHeader' -count=1`
Expected: 编译失败（函数未定义）

- [ ] **Step 5: 实现** — 新建 `service/channel_header_passthrough.go`。要点：一律用 `common.ParseParamOperations` 解析，用 `relay/common` 的 `parseHeaderPassThroughNames`（需导出为 `ParseHeaderPassThroughNames`）取头名，避免另写一份更窄的解析；`ShouldInjectCodexPassthrough` 按 `passthrough`→true、`none`→false、`auto`→`hasExistingConfig` 三分支；`BuildEffectiveParamOverride` 保留非 `pass_headers` 操作原样与相对顺序，只重排 `pass_headers`。

- [ ] **Step 6: 运行确认通过**

Run: `go test ./service -run 'PassthroughConfig|EffectiveParamOverride|PresetMatching|WildcardHeader|ShouldInject' -count=1`
Expected: PASS

- [ ] **Step 7: 提交**

```bash
git add service/channel_header_passthrough.go service/channel_header_passthrough_test.go relay/common/override.go
git commit -m "feat(header-profile): 新增透传清单生效并集与注入决策纯函数"
```

---

### Task 3: 选渠后的注入接线

**Files:**
- Modify: `middleware/distributor.go`（`setupContextForSelectedChannel`，函数起点 `:805`；在 `:1080` 设置 `ContextKeyChannelBaseUrl` 之后插入注入）
- Test: `middleware/distributor_header_passthrough_test.go`（新建）

**Interfaces:**
- Consumes: Task 2 的 `service.StrategyHasCodexProfile`、`service.HasUnconditionalPassthroughConfig`、`service.ShouldInjectCodexPassthrough`、`service.BuildEffectiveParamOverride`
- Produces: `constant.ContextKeyChannelParamOverride` 中存放的是**本次请求生效**的 param override（已按模式摘除/注入）

- [ ] **Step 1: 写失败测试** — 三档 × 存量/新建 的生效值（Review Focus 第 1 条）

```go
func TestSetupContextAppliesPassthroughModeMatrix(t *testing.T) {
    // 表驱动：mode ∈ {none, passthrough, auto}，存量配置 ∈ {有, 无}
    // 断言 context 中的 param_override：
    //   none            → 无 template 操作
    //   passthrough     → 首条为 template，且含 X-Codex-Exclude / X-Codex-*
    //   auto + 有存量    → 首条为 template，且含当前预设（不是旧清单）
    //   auto + 无存量    → 无 template 操作
}

func TestSetupContextLeavesNonCodexChannelUntouched(t *testing.T) {
    // 未启用 Codex profile 的渠道：param_override 与入参逐字节一致
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./middleware -run 'SetupContextAppliesPassthroughMode|NonCodexChannelUntouched' -count=1`
Expected: FAIL（当前实现不做摘除/注入）

- [ ] **Step 3: 实现** — 在 `setupContextForSelectedChannel` 内、凭据与 base_url 已写入 context 之后（`:1080` 之后），用 Task 2 的函数重算 param override 并重新 `common.SetContextKey(c, constant.ContextKeyChannelParamOverride, effective)`。同时把生效结论写入请求级上下文（新增 `constant.ContextKeyChannelCodexPassthroughInjected`，bool），供 Task 4 与 Task 10 的日志字段使用。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./middleware -run 'Passthrough|NonCodexChannel' -count=1`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add middleware/distributor.go middleware/distributor_header_passthrough_test.go constant/context_key.go
git commit -m "feat(distributor): 选渠完成后按透传模式重算生效的 param_override"
```

---

### Task 4: 运行期校验拆成来源可溯与完整性两项

**Files:**
- Modify: `relay/channel/api_request.go`（`validateCodexProfileRuntimeHeaders`，`:351`）
- Test: `relay/channel/api_request_codex_headers_test.go`（新建）

**Interfaces:**
- Consumes: Task 2 的 `service.CodexDynamicHeaderNamesCovered`；Task 3 写入的 `ContextKeyChannelCodexPassthroughInjected`
- Produces:
  - `func validateCodexDynamicHeaderProvenance(profileID string, info *common.RelayInfo, c *gin.Context, headers map[string]string) (string, []string, error)` — 所有档执行，仅 Codex profile 渠道
  - `func validateCodexDynamicHeaderCompleteness(profileID string, info *common.RelayInfo, c *gin.Context, headers map[string]string) (string, []string, error)` — 仅实际注入且需要完整性保证时执行
  - 原 `validateCodexProfileRuntimeHeaders` 保留为按模式分派的入口（调用点不改）

- [ ] **Step 1: 写失败测试**

```go
func TestProvenanceCheckRejectsForgedSessionIdInNoneMode(t *testing.T) {
    // mode=none，set_header 把 session-id 固定成常量 → 必须 rejected
    // 覆盖 session-id / session_id / thread-id / x-client-request-id / x-codex-* 五类
}

func TestNoneModeDoesNotRequireCompleteness(t *testing.T) {
    // mode=none，客户端发了 x-codex-window-id 但出站没有 → 通过（absent/passed），不再拒
}

func TestPassthroughModeStillRequiresCompleteness(t *testing.T) {
    // mode=passthrough，客户端发了 x-codex-window-id 而出站没有 → rejected
}

func TestNonCodexProfileSkipsBothChecks(t *testing.T) {
    // 未启用 Codex profile 的渠道：set_header 固定 x-codex-* 仍按既有行为放行
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./relay/channel -run 'CodexDynamicHeader|NonCodexProfileSkips' -count=1`
Expected: FAIL（当前实现两项混在一起，`none` 档也会被完整性拒绝）

- [ ] **Step 3: 实现** — 把现有函数体按"来源可溯"与"完整性"两段拆出：来源可溯沿用现有对 `info.RuntimePassedRequestHeaders` 的比对（`relay/channel/api_request.go:378-395` 的两段循环），完整性只在注入态且需要保证时执行，判据用 `service.CodexDynamicHeaderNamesCovered`。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./relay/channel -run 'CodexDynamicHeader|NonCodexProfileSkips' -count=1`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add relay/channel/api_request.go relay/channel/api_request_codex_headers_test.go
git commit -m "refactor(relay): Codex 动态头校验拆为来源可溯与完整性两项"
```

---

### Task 5: 选渠期不再因缺动态头跳过渠道

**Files:**
- Modify: `controller/relay.go`（`missingResponsesCodexDynamicHeaders` `:2120`；调用点 `:1711`）
- Test: `controller/relay_codex_dynamic_headers_test.go`（改写既有断言）

**Interfaces:**
- Consumes: Task 1 的模式；`dto.ChannelOtherSettings.RequireCodexDynamicHeaderIdentity`
- Produces:
  - `func missingResponsesCodexDynamicHeaders(c *gin.Context, info *relaycommon.RelayInfo, channel *model.Channel) []string` — 语义收窄为**只**服务 `RequireCodexDynamicHeaderIdentity` 那条客户端身份门

- [ ] **Step 1: 改写既有测试**（spec §5.9 表格）

```go
func TestCodexDynamicHeaderPreflightDoesNotSkipAnyMode(t *testing.T) {
    // 原 :79 的 TestCodexDynamicHeaderPreflightRequiresCoverageForCodexClient
    // 改为：三档模式下缺覆盖都返回空（不跳过渠道）
}

func TestRequireIdentityGateStillSkipsWithoutCodexHeaders(t *testing.T) {
    // require_codex_dynamic_header_identity=true 且请求无 x-codex-* → 仍返回 ["x-codex-*"]
}

func TestAllowMissingAliasBehavesAsNone(t *testing.T) {
    // allow_missing_codex_dynamic_request_headers=true 时 require 门不再被短路（spec §5.8 的有意变更）
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./controller -run 'CodexDynamicHeaderPreflight|RequireIdentityGate|AllowMissingAlias' -count=1`
Expected: FAIL

- [ ] **Step 3: 实现** — 删除 `missingResponsesCodexDynamicHeaders` 里基于 `MissingCodexDynamicRequestHeaders` 的缺头计算，只保留 `RequireCodexDynamicHeaderIdentity` 分支；把 `allow_missing_codex_dynamic_request_headers=true` 从"提前 return nil 短路一切"改为等价于该渠道按 `none` 处理（仍执行 require 门）。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./controller -run 'CodexDynamicHeader|RequireIdentity|AllowMissing|ResponsesPreflight' -count=1`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add controller/relay.go controller/relay_codex_dynamic_headers_test.go
git commit -m "fix(relay): 选渠期不再因缺 Codex 动态头跳过渠道"
```

---

### Task 6: 保存期校验放宽与自动补齐

**Files:**
- Modify: `controller/channel_header_profile_validation.go`（`validateHeaderProfilePassthrough` `:19`、`validateCodexHeaderProfilePassthrough` `:36`）
- Modify: `controller/channel.go`（`validateChannelOtherSettings` `:603`、`AddChannel` `:886`、`UpdateChannel` `:1303`）
- Test: `controller/channel_header_profile_test.go`

**Interfaces:**
- Consumes: Task 1 模式；Task 2 的 `service.CodexPassthroughPresetHeaders`
- Produces:
  - `func validateHeaderProfilePassthrough(strategy *dto.HeaderProfileStrategy, passedHeaders map[string]struct{}) (addedHeaders []string, err error)`
  - `func validateChannelOtherSettings(channel *model.Channel, passedHeaders map[string]struct{}) (addedHeaders []string, err error)`
  - `AddChannel` / `UpdateChannel` 成功响应体新增 `data.passthrough_headers_added`（int）

- [ ] **Step 1: 写失败测试**

```go
func TestUpdateChannelAllowsCodexProfileWithoutPassHeadersInAutoMode(t *testing.T) {
    // 改写原 :1032 AddChannelRejectsBuiltinCLIHeaderProfileWithoutParamOverride 的语义：
    // mode 缺省（auto）或 none 时保存不再被拒
}

func TestPassthroughModeAutoAppendsPresetAsTemplateOnce(t *testing.T) {
    // mode=passthrough 且无无条件 pass_headers → 保存后 param_override 首条为 source=template
    // 且响应 data.passthrough_headers_added == 预设头数
    // 再次保存不重复追加（去重）
}

func TestCustomPassthroughRequiredProfileStillEnforced(t *testing.T) {
    // 保留 :698 / :841 / :1525 三条自定义 PassthroughRequired profile 的拒绝语义
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./controller -run 'CodexProfileWithoutPassHeaders|AutoAppendsPreset|CustomPassthroughRequired' -count=1`
Expected: FAIL

- [ ] **Step 3: 实现** — `validateCodexHeaderProfilePassthrough` 的强制要求只在 mode 为 `passthrough` 时生效，且此时改为自动并入预设（`source=template`、去重、排在最前）并返回新增头名；`none` / `auto` 直接放行。`collectRequiredHeaderProfilePassthroughHeaders` 对非 Codex 的 `PassthroughRequired` profile 保持不变。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./controller -run 'HeaderProfile|Passthrough|ParamOverride' -count=1`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add controller/channel_header_profile_validation.go controller/channel.go controller/channel_header_profile_test.go
git commit -m "feat(channel): Codex 模板保存期不再强制透传，passthrough 档自动并入预设"
```

---

### Task 7: 存量来源拆分迁移

**Files:**
- Create: `model/channel_header_passthrough_migration.go`
- Modify: `model/main.go`（在既有迁移调用处注册，参照 `channelPinOrderMigrationOptionKey` `:854`）
- Test: `model/channel_header_passthrough_migration_test.go`

**Interfaces:**
- Consumes: Task 2 的解析与归属判定；`model.KeyColumn()`
- Produces:
  - `const migrationChannelCodexPassthroughSourceOptionKey = "migration.channel_codex_passthrough_source.20261219"`
  - `func MigrateCodexPassthroughSources(dryRun bool) (CodexPassthroughMigrationReport, error)`
  - `type CodexPassthroughMigrationReport struct { Scanned, Updated, Split, Failed int; Backups int; ErrorsByChannel map[int]string }`
  - 快照表列：迁移前把每个被改渠道的原始 `param_override` 文本写入 `channel_param_override_snapshots`（新建表，GORM AutoMigrate，三库兼容）

- [ ] **Step 1: 写失败测试** — 拆分与归属（Review Focus 第 5 条）

```go
func TestMigrationSplitsMixedOperationIntoTemplateAndManual(t *testing.T) {
    // 输入 value = ["X-Custom-Trace","X-Codex-Turn-Metadata"]
    // 期望拆成两条：template 含 X-Codex-Turn-Metadata 且排前，manual 含 X-Custom-Trace
    // 头名集合不得增删；keep_origin 等非来源字段复制到两条
}

func TestMigrationIsIdempotentAndDoesNotRewriteHeaderNames(t *testing.T) {
    // 跑两次结果一致；所有头名与原值集合相等（只重排、只加 source）
}

func TestDryRunWritesNothing(t *testing.T) {
    // dryRun=true 时 report.Updated>0 但库内 param_override 未变、marker 未写
}

func TestBatchFailureRollsBackOnlyThatBatch(t *testing.T) {
    // 注入一个渠道更新失败：该渠道保持原值，其余批次已提交；进度游标可续跑
}

func TestRestoreFromSnapshotIsByteIdentical(t *testing.T) {
    // 按快照恢复后 param_override 与迁移前逐字节相同（证明"反向删标记"不是恢复路径）
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./model -run 'MigrationSplitsMixed|DryRunWritesNothing|BatchFailureRollsBack|RestoreFromSnapshot|Idempotent' -count=1`
Expected: 编译失败

- [ ] **Step 3: 实现** — 分批（每批 100 条，按 `id` 游标）在事务内：读渠道 → 快照落盘 → 调 Task 2 归属函数重排 → 写回；marker 与进度键都经 `model.KeyColumn()` 读写；`dryRun` 只统计不写。启动时若 marker 未完成则执行（`dryRun` 由环境变量 `NEW_API_CODEX_PASSTHROUGH_MIGRATION_DRY_RUN=true` 控制）。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./model -run 'CodexPassthrough|MigrationSplits|DryRun|RestoreFromSnapshot' -count=1`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add model/channel_header_passthrough_migration.go model/channel_header_passthrough_migration_test.go model/main.go
git commit -m "feat(model): 存量 pass_headers 按头名归属拆分来源标记的一次性迁移"
```

---

### Task 8: web/default 前端

**Files:**
- Modify: `web/default/src/features/channels/lib/header-profile-utils.ts`（删 `:78` 常量与 `:681-698` 的 Codex 写回分支；`:32-37` 类型、`:1042` 读侧、`:1242` 写侧加 `passthrough_mode`）
- Modify: `web/default/src/features/channels/components/header-profile-strategy-editor.tsx`（`:734` 的 `updateStrategy` 与 `:808/:861/:923/:997/:1016/:1037/:1063` 七处调用；新增三档选择器）
- Modify: `web/default/src/features/channels/components/dialogs/param-override-editor-dialog.tsx`（`:356-363` 预设清单、`:776` `normalizeOperation`、`:1816` `buildOperationsJson` 保留/写入 `source`）
- Modify: `web/default/src/features/channels/lib/channel-form.ts`（`:766` 一带写回保留 `passthrough_mode`）
- Modify: `web/default/src/features/channels/components/drawers/channel-mutate-drawer.tsx`（`:304`、`:1226` 不再并入清单）
- Test: `web/default/src/features/channels/lib/channel-form.test.ts`、`web/default/tests/channel-header-profile-strategy.test.ts`

**Interfaces:**
- Consumes: 后端字段名 `passthrough_mode`、`source`
- Produces: 提交给 `/api/channel` 的 `settings` JSON 含 `header_profile_strategy.passthrough_mode`；`param_override` 中的操作含 `source`

- [ ] **Step 1: 写失败测试**（Review Focus 第 3、4 条）

```ts
// channel-form.test.ts
it('preserves passthrough_mode when strategy is rebuilt without explicit change', () => { /* 未改动 → 原值保留 */ })
it('stops writing codex preset headers into param_override', () => { /* 选 codex-cli 后 param_override 不再出现预设清单 */ })
it('keeps passthroughRequired custom profile branch writing headers', () => { /* 非 Codex 自定义 profile 行为不变 */ })

// channel-header-profile-strategy.test.ts
it('param override editor keeps source field through normalize and build', () => { /* source=template 往返不丢 */ })
```

- [ ] **Step 2: 运行确认失败**

Run: `cd web/default && bun run test`
Expected: 新增用例 FAIL

- [ ] **Step 3: 实现数据层** — `header-profile-utils.ts`（删 `:78` 常量与 `:681-698` 的 Codex 写回分支；`:32-37` 类型与 `:1042` 读侧、`:1242` 写侧加 `passthrough_mode`）、`channel-form.ts`（`:766` 一带写回保留 `passthrough_mode`）、`param-override-editor-dialog.tsx`（`:776` `normalizeOperation` 与 `:1816` `buildOperationsJson` 保留 `source`；`:356-363` 预设按钮写入 `source=template`）。

- [ ] **Step 4: 实现 UI 层** — `header-profile-strategy-editor.tsx` 新增三档选择器（复用现有 Radix 控件形态，文案走 i18n）；`channel-mutate-drawer.tsx:304`、`:1226` 去掉并入清单的调用。`updateStrategy` 的七处调用一律基于当前 strategy 合并 patch，不得整体替换字面量对象。

- [ ] **Step 5: 运行门禁确认通过**

Run: `cd web/default && bun run i18n:sync && bun run format:check && bun run lint && bun run typecheck && bun run test && bun run build`
Expected: 全部 PASS，退出码 0

- [ ] **Step 6: 提交**

```bash
git add web/default/src/features/channels web/default/tests/channel-header-profile-strategy.test.ts web/default/src/features/channels/lib/channel-form.test.ts web/default/src/i18n
git commit -m "feat(web/default): 渠道请求头模板改为三档透传模式并保留来源标记"
```

---

### Task 9: web/classic 前端

**Files:**
- Modify: `web/classic/src/components/table/channels/modals/HeaderProfileStrategySection.jsx`（三档选择器）
- Modify: `web/classic/src/components/table/channels/modals/headerProfile.helpers.js`（`:440` 读侧、`:498` 写侧加 `passthrough_mode`；`:542-562` 删 Codex 写回分支；`:187-190` 保留 source）
- Modify: `web/classic/src/components/table/channels/modals/EditChannelModal.jsx`（`:1075/:1083/:1126/:1168/:1179/:1213/:1272/:1318` 八处策略字面量重建保留模式；`:1789` 回显剔除服务端观测键；`:2577` 不再并入清单）
- Modify: `web/classic/src/components/table/channels/modals/ParamOverrideEditorModal.jsx`（`:1413`、`:1881` 保留/写入 `source`；预设按钮带 `source=template`）
- Modify: `web/classic/src/constants/channel-affinity-template.constants.js`（`:48-60`、`:117-121` 预设按钮清单带 source）
- Modify: 7 个语言文件（手工按原始行加词条）
- Test: `web/classic/src/components/table/channels/modals/headerProfile.helpers.test.js`

**Interfaces:**
- Consumes: 同 Task 8 的字段名
- Produces: 与 `web/default` 一致的提交结构

- [ ] **Step 1: 写失败测试**

```js
// headerProfile.helpers.test.js
test('passthrough_mode survives strategy object rebuild when untouched', () => { /* ... */ });
test('codex profile selection no longer writes preset into param_override', () => { /* ... */ });
test('source field is preserved when normalizing operations', () => { /* ... */ });
```

- [ ] **Step 2: 运行确认失败**

Run: `cd web/classic && bun test && bun run test:node`
Expected: 新增用例 FAIL

- [ ] **Step 3: 实现数据层** — `headerProfile.helpers.js`（`:440` 读侧与 `:498` 写侧加 `passthrough_mode`；`:542-562` 删 Codex 写回分支；`:187-190` 一带保留 `source`）、`ParamOverrideEditorModal.jsx:1413` 与 `:1881` 保留 `source`、`channel-affinity-template.constants.js:48-60` 与 `:117-121` 的预设按钮带 `source=template`。

- [ ] **Step 3b: 实现 UI 层** — `HeaderProfileStrategySection.jsx` 新增三档选择器；`EditChannelModal.jsx` 的 `:1075/:1083/:1126/:1168/:1179/:1213/:1272/:1318` 八处策略字面量重建改为合并保留 `passthrough_mode`，`:2577` 去掉清单并入。新增词条按原始行同时写入 en、fr、ja、ru、vi、zh-CN、zh-TW 七个文件（不得运行 `i18next-cli extract`）。

- [ ] **Step 4: 运行门禁确认通过**

Run: `cd web/classic && bun run lint && bun test && bun run test:node && bun run i18n:coverage && bun run i18n:complete && bun run build`
Expected: 全部 PASS，退出码 0

- [ ] **Step 5: 用真实浏览器复验**（classic 构建不校验未定义标识符，必须实跑）

启动隔离后端并把 `web/default` 或 classic 页面加载到渠道编辑弹窗，逐项切换三档并保存，确认控制台无报错、保存后回显保留模式。

- [ ] **Step 6: 提交**

```bash
git add web/classic/src/components/table/channels web/classic/src/constants/channel-affinity-template.constants.js web/classic/src/locales
git commit -m "feat(web/classic): 渠道请求头模板改为三档透传模式并保留来源标记"
```

---

### Task 10: 全量回归、日志字段与文档收尾

**Files:**
- Modify: `service/channel_header_policy_runtime.go`（新增审计字段 `codex_header_passthrough_mode`、`codex_passthrough_injected`；注意与既有 `header_profile_mode` 区分，不得复用该键名）、`service/log_info_generate.go`
- Modify: `CHANGELOG.md`（`[Unreleased]` 的 Changed / Fixed 各加一条）
- Create: `docs/reviews/CR-CODEX-HEADER-PASSTHROUGH-PHASE1-<实施日期>.md`
- Test: 无新增（复用前序任务测试）

**Interfaces:**
- Consumes: Task 3 写入的 `ContextKeyChannelCodexPassthroughInjected`
- Produces: 请求日志 `other.request_header_policy` 中可复核"本次是否注入、按哪档"

- [ ] **Step 1: 写失败测试** — 日志字段

```go
func TestRequestHeaderPolicyLogsPassthroughModeAndInjection(t *testing.T) {
    // 注入与不注入两种场景，断言 other 里 codex_header_passthrough_mode 与
    // codex_passthrough_injected 取值正确，且 header_profile_mode 仍是 fixed/round_robin/random
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./service -run 'RequestHeaderPolicyLogsPassthrough' -count=1`
Expected: FAIL

- [ ] **Step 3: 实现** — 在 `channel_header_policy_runtime.go` 的审计结构体加两字段并在生成处填充；`log_info_generate.go:601` 附近写入。

- [ ] **Step 4: 全量后端回归**

Run: `go test ./controller ./relay ./relay/common ./relay/channel ./service ./model -count=1`
Expected: 全部 ok，退出码 0

- [ ] **Step 5: 端到端验证并记录**

在完全隔离开发环境（`deploy/compose/dev-isolated.yml`）里：给一个渠道配置 Codex 模板、分别切三档保存，用带 `x-codex-*` 动态头的真实请求打到隔离渠道替身，记录替身侧收到的头集合；把命令、退出码、结论写入 `docs/reviews/CR-CODEX-HEADER-PASSTHROUGH-PHASE1-<日期>.md`，并明确标注"未覆盖真实上游与生产"。

- [ ] **Step 6: 版本与变更校验**

Run: `make verify-versioning`
Expected: PASS

- [ ] **Step 7: 提交**

```bash
git add service/channel_header_policy_runtime.go service/log_info_generate.go CHANGELOG.md docs/reviews
git commit -m "docs(review): 记录 Codex 头透传可选模式阶段一实施与验证"
```
