# CR-RELAYKIT-MERGE-READINESS-2026-12-23 relaykit 分支合并就绪测绘

采样时间：2026-12-23 12:30—13:10（Asia/Shanghai）。方法：在临时 worktree 里以
`git merge --no-commit --no-ff dev` 试合并，读出冲突面后 `--abort`，原分支与工作树未改动。

## 1. 基线事实

| 项 | 值 | 来源 |
| --- | --- | --- |
| 分支 HEAD | `6d5719210 docs(reviews): 最终 HEAD 的环境复验与 R5-1 真实链路 A/B` | `git worktree list` |
| 工作树 | `/Volumes/GLOWAY/code/new-api/relaykit-migration`，`git status --porcelain` 为 0 行 | 实测 |
| 与 dev 关系 | 领先 88、落后 52 | `git rev-list --count` |
| 合并基 | `241cfa37729141cf4e95aa377afa13c709b5d34d` | `git merge-base` |
| 冲突文件 | 7 个、9 处 hunk | 试合并 |
| 阶段 7 定位 | 上游跟进/重钉，设计稿明确「不在本实施方案内」 | `docs/superpowers/specs/2026-09-30-relaykit-migration-design.md:607`、第 59 轮 D1 |

结论先说：relaykit 欠的不是「再写一个阶段」，而是**把 88 个提交合回 dev 并重新过一遍门禁**；
上一轮的合并就绪核验是对着 52 个提交之前的 dev 做的，已失效。

## 2. 冲突逐条判型

| 文件 | hunk | 类型 | 解法 |
| --- | --- | --- | --- |
| `service/channel_affinity.go` | 1 | 机械（import 块） | 两侧 import 并存，注意宿主 `dto` 与 `relaykit/dto` 同名，需按分支既有约定给别名或改符号引用 |
| `controller/channel_header_profile_validation.go` | 1 | 机械（import 块） | 同上，dev 侧多 `service`、`relaycommon` |
| `controller/channel_header_profile_test.go` | 1 | 机械（import 块） | 同上 |
| `relay/channel/claude/relay_claude_test.go` | 1 | 机械（import 块，分支侧删了 `constant`/`dto`） | 取分支删除 + 保留 dev 新增用例的 import，编译后再定 |
| `relay/channel/claude/relay-claude.go` | 1 | 语义（分支把函数搬进 relaykit，dev 在同文件别处改了逻辑） | 取分支的删除；dev 的 `63910a576`/`9d1a6a1c4` 改动另见第 3 节移植项 |
| `service/convert.go` | 1 | 语义（分支整文件改 facade，dev 改了 `ClaudeToOpenAIRequest` 主体） | 取 facade；dev 新增的 `output_config.effort → reasoning_effort` 转发需落到 relaykit，见第 3 节 |
| `controller/channel.go` | 4 | 语义（两次并行重构撞在同一组校验函数上） | 见下 |

`controller/channel.go` 是唯一的真冲突源：分支把校验拆成 `validateChannelOtherSettingsContent(channelType, *settings, passedHeaders) error`，
dev 把同一条链改成返回「保存期自动并入 pass_headers 的头名」（`validateChannel(...) ([]string, error)`，spec §5.8 的补齐回报）。
两者不矛盾，但必须重做：把 `addedHeaders` 穿进分支的新分解（`validateChannelOtherSettingsContent` 返回 `([]string, error)`），
并同步 `validateChannel`、复制路径与 `channel_header_profile_test.go` 的调用点。dev 侧的「按头名归属重标 template 操作」
（提交 `3bdd9e2e0`）也要一并保住，否则分支会把这条修复吞掉。

## 3. 必须先移植进 relaykit 的两项行为（否则合并即回退）

1. **`reasoning_effort: max` 的放行与错误语义**。dev 用 `63910a576` + `9d1a6a1c4` 落了两件事：档位表加 `max`，
   以及把跨协议转换失败拆成两类——`ErrReasoningEffortInvalid`（400 + 可跳过重试）与
   `ErrReasoningEffortUnsupportedByModel`（不标 SkipRetry，换 OpenAI 型渠道可能成功），落点在
   `relay/common/reasoning_effort.go`、`relay/compatible_handler.go`、`RequestOpenAI2ClaudeMessage`。
   分支侧 `git show HEAD:relay/common/reasoning_effort.go` 不存在该文件，但
   `relaykit/relayconvert/reasoning/intent.go:21-22` 已有 `EffortXHigh`/`EffortMax` 全量档位表——
   即**档位值已覆盖、错误二分未覆盖**。移植落点是 `relaykit/relayconvert/internal/oai_chat/to_claude_messages_req*.go`
   与宿主包装层，并按设计稿要求登记进 `relaykit/LOCAL_PATCHES.md`。
2. **`ClaudeToOpenAIRequest` 的 effort 转发**。dev 在非 OpenRouter 分支加了 `openAIRequest.ReasoningEffort = effort`
   （注释说明 `output_config.effort` 与 `reasoning_effort` 同语义、转发不丢弃）。分支的
   `relaykit/relayconvert/internal/claude_messages/to_oai_chat_req.go` 只在 `isOpenRouter` 分支写 `Verbosity`，
   非 OpenRouter 路径未见等价的 `ReasoningEffort` 赋值——需在合并后逐行确认并补齐。

已核实**不需要**移植的一项：dev 的 `buildClaudeMediaMessageFromFile`（OpenAI→Claude 的 `file` 内容转
document/image）在分支里已有等价实现 `relaykit/relayconvert/internal/oai_chat/to_claude_messages_req_media.go:78+`
的 `claudeMediaMessageFromFile`，改为 `context.Context` + `relaymedia.ResolveBase64Data` +
`sharedclaude.NormalizeClaudeMimeType`；且 `git log 241cfa377..dev -- relay/channel/claude/relay-claude.go`
只有 `63910a576`/`9d1a6a1c4` 两笔，均未触碰该函数，故不存在行为漂移。

## 4. 合并后要跑的门禁（本轮一个都没跑）

- 两个 module 分别编译：根 `go build ./...` 与 `GOWORK=off` 下的 `cd relaykit && go build ./...`。
- `relaykit/relayconvert/boundary_test.go`：dto 不得 import 宿主包/`gin`（设计稿定为阶段 2 硬门禁）。
- golden 快照：`service/convert_golden_test.go` 改指 relaykit 后的 8 个快照，加 `relaykit/relayconvert/golden_test.go`；
  重点看 `stream/openai_to_claude`（门控位置判据）与两条 `*_deepseek`。
- 三库方言：SQLite/MySQL/PostgreSQL 上的渠道保存与 Codex 透传迁移（dev 侧 `48fb04c06` 新增的真实方言用例要跟着跑）。
- CI：`repo-gates.yml` 的 relaykit-gates、shuffle-tests、race-tests、frontend-checks（origin/dev 上一次全绿是 `cf7f75b37`）。
- 真实渠道冒烟：`claude` 与 `gemini` 官方端点各一次，含 `reasoning_effort=max` 与非 max 两条。

## 5. 排期建议

**先发布 v1.3.1，再合 relaykit。** 理由：relaykit 是协议转换层的整体搬迁（88 提交），一旦进 dev 就会成为
发布候选的主体风险；而当前 `[Unreleased]` 的 8 条（块级 `<thinking>`、Codex 三档透传与选渠预检、
`reasoning_effort=max`、classic 搜索设置页、若干修复）都是小面改动，且 222 的 thinking 真实 A/B 与
Codex 阶段二所需的真实上游身份拒绝样本都卡在「生产还没拿到这些修复」。合并本身另开一轮，
需要完整的编译+测试预算（见第 4 节），不适合在发布窗口里做。

## 6. 顺带发现（待用户决定，本轮未动）

`.gitignore:29` 是一条裸 `plans` 规则，未加锚点，会忽略**任意层级**名为 `plans` 的目录；
`git ls-files | grep -c "plans/"` 实测为 0，而 `docs/superpowers/plans/` 下有 6 份实施计划
（含被多份 CR 文档按路径引用的 `2026-12-19-codex-header-passthrough-mode-phase1.md`）。
也就是说这些计划只存在于本机，克隆里没有，CR 文档里的路径对外是死链。要入库需要改该条 ignore 规则
（如改为 `/plans/` 或加 `!docs/superpowers/plans/`），属仓库口径决定。

## 7. 边界

- 本轮只做了**冲突面测绘与逐条判型**，未执行实际合并、未编译、未跑测试；第 3 节的「已覆盖/未覆盖」
  基于符号与文本比对，最终以移植后的测试为准。
- 冲突文件数与 hunk 数是试合并的实测值；后续若 dev 继续推进，需重跑。
- 原分支 `feat/relaykit-migration` 与 `/Volumes/GLOWAY/code/new-api/relaykit-migration` 工作树状态未变；
  测绘用的临时 worktree 已删除。
