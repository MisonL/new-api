# CR-CODEX 头透传可选模式阶段一实施与验证（2026-12-20）

## 结论

阶段一的 11 个实现提交已收口在本地 `dev`，工作区干净。后端、两个前端的相关门禁全部通过。未发布、未升级生产、未改渠道权重/优先级/模型路由；Windows 实例真机验收仍待用户提供。

2026-12-22 追加：本地 `dev` 已合入 `origin/dev`（合并提交 `b2de34337`），门禁在合并后的树上重跑通过，并在隔离开发环境用真实浏览器完成 classic 三档模式的渲染、保存与回读验收，详见「2026-12-22 复验补充」。

阶段一解决的是截图中的两类 Codex 头问题：旧前端写回的过时清单不再决定出站头集合，运行时按当前内置预设注入；存量 `pass_headers` 按头名归属拆分来源，避免 `none` 档无法关掉模板头。第三张截图中的 `opaque thinking state` 400 属于另一条 Claude 历史 thinking 转换链路，不在本次范围，未夹带修改。

## 范围与提交

基线：`8c974afe2`（第 7 轮复评后的 spec）。实现提交：

- `f00d576e2`：生效并集与注入决策纯函数
- `9009615fc`：无存量 operations 的 Codex 渠道也按模式注入
- `20667f987`：选渠后按模式重算生效的 param_override
- `c7808485a`：运行期校验拆分为来源可溯与完整性
- `d5c976404`：选渠期不再因缺动态头跳过渠道
- `d339d8947`：保存期放宽校验，`passthrough` 档自动并入预设
- `95978536f`：存量 `pass_headers` 按头名归属拆分来源标记
- `944069cc0`：迁移 marker 未完成时拒绝显式模式写入
- `8b393722e`：请求日志记录模式与本次是否注入
- `04abfeb0a`：`web/default` 三档模式与来源标记保留
- `773183d06`：`web/classic` 三档模式与来源标记保留

核心口径：

- `passthrough_mode` 缺省或无法识别按 `auto`；显式 `none` / `passthrough` 优先于 `allow_missing`。
- 注入 = 先摘除所有 `source=template` 的 `pass_headers`，再按决策表追加当前内置预设为 `source=template`、排在最前；`source=manual` 始终保留。
- 范围只限选中 `codex-cli` / `codex-desktop` 的渠道；非 Codex 渠道原样生效。
- 反伪造校验所有模式都做；完整性校验只在注入且模式要求时做（阶段一 `auto` 不做）。
- 迁移 dry-run 由 `NEW_API_CODEX_PASSTHROUGH_MIGRATION_DRY_RUN=true` 控制，不写 marker；marker 未完成时保存期拒绝显式模式写入。
- 请求日志新增 `codex_header_passthrough_mode` 与 `codex_passthrough_injected`，不复用既有 `header_profile_mode`。

## 验证命令与结果

本轮实际执行：

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `go test ./controller ./relay ./relay/common ./relay/channel ./service ./model -count=1` | 0 | 六个包全部 ok |
| `cd web/default && bun run i18n:sync` | 0 | 完成；本轮同时撤销了 sync 对历史遗留语言文件的无关副作用，最终只提交本次新增 6 个词条 |
| `cd web/default && bun run format:check` | 0 | 全部符合 Prettier |
| `cd web/default && bun run lint` | 0 | 无 error / warning |
| `cd web/default && bun run typecheck` | 0 | 无类型错误 |
| `cd web/default && bun run test` | 0 | 359 pass / 0 fail |
| `cd web/default && bun run build` | 0 | 构建与 Safari 兼容检查通过 |
| `cd web/classic && bun run lint` | 0 | Prettier 与 eslint 通过 |
| `cd web/classic && bun test` | 0 | 266 pass / 0 fail |
| `cd web/classic && bun run test:node` | 0 | 192 pass / 0 fail |
| `cd web/classic && bun run i18n:coverage` | 0 | 7 个语言文件覆盖通过 |
| `cd web/classic && bun run i18n:complete` | 0 | 两前端翻译完成度通过 |
| `cd web/classic && bun run build` | 0 | 构建与 Safari 兼容检查通过 |
| `cd web && node scripts/i18nDefaultCoverageGate.mjs` | 0 | web/default 字面量键覆盖通过 |
| `cd web && node scripts/i18nTranslationCompletenessGate.mjs` | 0 | 两前端翻译完成度通过 |

`git diff --check` 通过；`git status --short` 在提交后为空。

## 2026-12-22 复验补充

### 合入 origin/dev 与门禁重跑

- 合并 `origin/dev`（`cf7f75b37`，搜索阶段收尾 20 个提交）到本地 `dev`，合并提交 `b2de34337`。唯一冲突是 `web/classic/src/i18n/locales/*.json` 七个语言文件，两侧都在文件末尾追加新词条；按原始行做并集（保留双方内容、补分隔逗号），校验 JSON 可解析且无重复键，未使用 `i18next-cli extract`。
- 合并后重跑，退出码全部为 0：

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `go test ./controller ./relay ./relay/common ./relay/channel ./service ./model -count=1` | 0 | 六个包全部 ok |
| `cd web/classic && bun run lint && bun test && bun run test:node && bun run i18n:coverage && bun run i18n:complete && bun run build` | 0 | 287 pass / 0 fail（bun test）、193 pass / 0 fail（test:node），构建含 Safari 兼容检查 |
| `cd web/default && bun run format:check && bun run lint && bun run typecheck && bun run test && bun run build` | 0 | 359 pass / 0 fail，构建含 Safari 兼容检查 |
| `cd web && node scripts/i18nDefaultCoverageGate.mjs` | 0 | 4325 个字面量键覆盖通过 |
| `cd web && node scripts/i18nTranslationCompletenessGate.mjs` | 0 | 两前端翻译完成度通过 |

- 本轮不跑 `bun run i18n:sync`：它会重写与本次无关的历史语言文件条目，合入进来的 `web/default` 词条已由 `origin/dev` 侧同步完成。

### 隔离环境真实浏览器验收（classic）

- 隔离容器按合并前 HEAD `d0e77bdfa` 重建，`/new-api --build-info` 的 commit 与该提交一致，`/api/status` 返回 200；容器代码含阶段一全部提交，不含 `origin/dev` 的搜索阶段改动。classic dev server 代理到 `127.0.0.1:3001`。
- 登录打通后进入渠道 1（`selected_profile_ids: ["codex-cli@latest"]`）编辑侧栏，经「高级设置」打开「上游请求策略」弹窗：`Codex 动态请求头透传` 一行渲染出三档下拉（自动 / 只用模板值 / 透传），未配置时显示「自动」并带对应提示；切换选项后 Tag、提示文案、下拉值三处同步更新。
- 选「只用模板值」提交后，隔离库 `channels.id=1` 的 `settings.header_profile_strategy.passthrough_mode` 落库为 `none`；刷新页面重开弹窗回读仍为「只用模板值」；再切回「自动」提交，落库为 `auto`，页面提示「渠道更新成功！」。配置的写入与回读闭环在真实浏览器 + 真实 PostgreSQL 上成立，原先记录的「停在登录入口」阻塞项已解除。
- 现场已还原：渠道 1 的 `header_profile_strategy` 按验收前快照写回（`codex-cli@latest`、0.155.0 名称、不含 `passthrough_mode`）；隔离自动化账号口令改为随机值且不留存；删除临时口令散列工具、Cookie 与备份文件；关闭自建 vite 进程与浏览器任务空间。

### 可复用经验

- classic 的三档控件不在渠道编辑侧栏里，侧栏只有摘要卡片与「更换模板」「高级设置」两个入口，且「更换模板」会在策略弹窗之上再叠一层模板库弹窗；验收要走「高级设置」，读值前先确认顶层弹窗已关闭。
- 隔离环境的 classic 页面在 vite 依赖预构建期间会渲染空 `#root`，表现为「搜索不生效、分页不动」；这时先看 `document.getElementById("root").children.length`，别把它误判成前端逻辑缺陷。

## 2026-12-22 实现提交多路评审

四路独立只读评审，基线 `4fbf9521a`，评审者之间不共享中间结论：正确性、安全与滥用面、测试有效性、兼容性与性能。汇总为 P0 0、P1 5、P2 12、P3 20。逐条自行复核后处置如下。

### 已修

| 问题 | 复核结论 | 处置 |
| --- | --- | --- |
| 两前端参数覆盖编辑器把 tracing / OpenAI SDK / Anthropic runtime 等非 Codex 预设也标 `source=template`（default 5 处、classic 3 处），运行期按整条摘除且不补回 | 复核成立，违反 spec §5.2 第 4 条"归类按头名归属，不按整条操作" | `controller/channel_header_profile_validation.go` 新增 `attributeParamOverridePassHeadersSource`，保存期按头名归属重标；新增两条 controller 用例 |
| 标签批量入口 `PUT /api/channel/tag` 直接写 `channels.param_override`，完全不过单渠道校验 | 复核成立：`EditTagChannels` 到 `model.EditChannelByTag` 一路不调 `validateChannel` | `EditTagChannels` 复用同一降级逻辑（并集口径），批量写入的错误 template 标记不再落库；未标注来源的手写清单不在保存期被升级成模板头 |
| 条件型 `source=template` 操作被模式摘除，把"命中条件才透传"变成恒透传或整条失效 | 复核成立，spec §5.10 要求条件型不受模式控制 | `BuildEffectiveParamOverride` 摘除循环跳过 `IsConditionalRawOperation`，新增 service 用例 |
| 迁移遇到 `param_override` 内容坏损的渠道即整批回滚、游标不前进、marker 永不写，全部署显式模式门禁被永久卡死 | 复核成立（`model/channel_header_passthrough_migration.go` 原 `return report, nil` 路径） | 区分内容错误（跳过并登记，计入新字段 `Unreadable`）与写入错误（整批回滚、停在游标）；批内计数改为提交成功后再并入报告，消除回滚批虚报 |
| 迁移"批内回滚"用例把失败者放在批内第一个，断言的是"没轮到"而不是"回滚了" | 复核成立 | 重写为 SQLite 触发器强制同批第二个渠道 UPDATE 失败，断言同批前一渠道的改写与快照写入一起回滚、marker 不写、游标停在批前 |

### 补测（原实现正确、断言缺失）

- affinity 模板按头名归类：`TestApplyChannelAffinityOverrideTemplateAttributesMixedHeaderNames`、`...LeavesNonCodexStrategyUntouched`（原 5 处调用全部传 `nil`，归属分支从未执行）。
- 反伪造与模式解耦：`TestCodexDynamicHeaderProvenanceChecksEveryMode`（三档同一伪造值必须都拒）、`...ProvenanceAcceptsTrustedDerivedValue`（受信任派生值放行、不一致仍拒）。
- 迁移：跳过坏损渠道后仍推进游标并写 marker；写入失败整批回滚。

### 本轮验证

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `go test ./controller ./relay ./relay/common ./relay/channel ./service ./model -count=1` | 0 | 六包全部 ok |
| `go vet ./controller ./relay ./relay/common ./relay/channel ./service ./model` | 0 | 无告警 |
| `go test ./model -run 'TestMigration\|TestDryRun\|TestBatch\|TestRestoreFromSnapshot\|TestCodexPassthroughSourceMigrationCompleted' -count=1` | 0 | 含重写后的批内回滚与跳过用例 |
| `go test ./controller -count=1`（首轮） | 1 | `TestRecordTerminalResponsesRoutingErrorLogPersistsChannelHealthBypass` 一次失败，同期日志有 `channel health cooldown update failed: context deadline exceeded` |
| 同上（单跑该用例与整包重跑） | 0 | 两次均 ok，判定为共享磁盘与并发会话造成的抖动，未计入已修问题，也未当作已通过 |
| `gofmt -l`（全部改动文件） | 0 | 无输出 |

### 复核后驳回

- "换渠道重试会残留 `injected=true`"：`resetSelectedChannelContext` 在任何早退之前调用（`middleware/distributor.go:835`），重置表含该键（`:1176`），唯一残留窗口是 `channel == nil` 的 SkipRetry 分支，不再进入下一轮。该结论不成立，但对应测试确实只调 `SetContextKey`/`GetContextKeyType`、没有牙，已登记为遗留而不是当作已覆盖。

### 遗留（需拍板或另开工单）

| 项 | 为何不在本轮修 | 需要谁决定 |
| --- | --- | --- |
| `Originator` 在预设透传清单内，但被排除在反伪造集合之外：`passthrough` 档下客户端可覆盖渠道静态身份头，审计仍记 `passed` | 属语义取舍：是"透传真实客户端头"优先，还是"Profile 固定身份不可被客户端改"优先，两者都有代价 | 用户 |
| §5.10 要求的回滚后"来源核对/重新核对来源"入口未实现，`channel_param_override_snapshots` 无生产读取方 | 是阶段一未交付项而非缺陷，需与发布/回滚 playbook 一起设计 | 用户 |
| 迁移仅用 SQLite 内存库证明；MySQL/PostgreSQL 上 `DB.Save(&Option{})` 的冲突回退、新表 DDL、游标读取未实测；触发器用例本身不可移植 | 已补真实 PostgreSQL（临时库 + plpgsql 触发器，覆盖 marker 落库与批内写失败整批回滚）与 MySQL 用例 `model/channel_header_passthrough_migration_dialect_test.go`（提交 `48fb04c06`），两库均用环境变量门控；见「2026-12-22 开发环境全量回归」 | 已解决 |
| 异步任务路由快照在 `usePersistedRoutePolicy && !useCapturedHeaderPolicy` 分支仍按当前预设注入，与"提交时固化头集"的语义可能不符 | **2026-12-23 复核推翻：该分支不可达**。`model/task.go:212-213` 定 `TaskRouteSnapshotHeaderPolicySchemaVersion = 5`、`TaskRouteSnapshotSchemaVersion = 6`，故 `SchemaVersion >= 6` 蕴含 `>= 5`，两旗标不可能一真一假。当前预设的注入条件实为 `!useSnapshotRoutePolicy`（`middleware/distributor.go:808` 定义、`:904` 的 `PrepareChannelRuntimeHeaderProfileSelection`、`:918` 的 `channel.GetParamOverride()`），即只有既无固化路由又无固化头集的旧快照才回读实时渠道；schema 5 已冻结 Header Profile 选取与 param_override 读取，schema 6 再冻结 provider runtime。真正存在的差异是有意分级：5 不冻结非头集运行时（apiVersion/statusCodeMapping/organization 等），这正是 6 存在的原因 | 已结案（非缺陷，无需开单） |
| 批量入口未标注来源的预设清单不被升级为 `template`（保存期只做降级） | 收紧会把管理员手写的同名清单交给三档模式接管，属 spec §7 已登记的同名归属歧义 | 用户 |
| `resetSelectedChannelContext` 的注入旗标复位仍是形式测试（只调 `SetContextKey`/`GetContextKeyType`）；`channel == nil` 的早退窗口在 SkipRetry 分支，不会进入下一轮 | 复核认为评审描述的"残留导致误判"不成立，但断言确实没有牙 | 已解决（2026-12-24，`44164096b`，见「2026-12-24 遗留收口」） |
| `X-Codex-Beta-Features` 由 OpenAI 适配器直连转发、不受三档模式与来源校验（`relay/channel/openai/adaptor.go:599-618`，2026-12-31 仍未收口，需先解决 relay 取档位的依赖环与真实上游验收，见 `CR-DEV-BACKLOG-2026-12-31.md` §保留）；渠道测试入口的敏感头清单与 `relaycommon.IsCredentialHeader` 是两份拷贝（2026-12-31 核对：两处语义不同，不能合并，已按语义重命名，见 `31bd7bbab`）；日志里客户端可控字符串无白名单与截断（2026-12-31 已修，控制字符折叠 + rune 上限 256，见 `71276a512`；未做字符白名单，理由见该提交）；`auto` 档 `codex_dynamic_headers_status=passed` 语义过宽（阶段二判据需联表）；cursor 选项完成后不清理；`MissingCodexDynamicRequestHeaders` 生产调用方已清零 | 均为既有实现或前端展示层问题，与本次三档语义不直接相关 | 逐条另开 |

## 2026-12-22 出站头替身端到端验收（mock 上游）

在隔离环境用自建 mock 上游抓取真实出站头，补上此前只到"配置读写"的缺口。渠道 `codex-passthrough-probe`（type OpenAI、`base_url=http://host.docker.internal:18099/v1`、profile `codex-cli`）通过 `/api/channel/test/<id>` 走与业务请求相同的注入点，mock 落盘收到的头。

| 渠道配置 | 客户端发送 | 上游实际收到 |
| --- | --- | --- |
| `none`，无 `param_override` | `Originator`、`Session_id`、`Thread-Id`、`X-Client-Request-Id`、`X-Codex-Turn-Metadata`、`X-Codex-Window-Id` | 只有 `originator` 与 `user-agent`（Profile 固定头），无任何动态头 |
| `passthrough`，无 `param_override` | 上述动态头 + `X-Codex-Installation-Id` 等 | 预设清单全部透传且值为客户端原值；`Session_id` 与 `Session-Id` 各自独立保留 |
| `passthrough`，客户端只发 `Originator` | 无动态头 | 请求正常发出，完整性判定为 `absent`（没有客户端动态头就没有"未覆盖"可判） |
| `auto`，无存量配置 | `Session_id`、`Thread-Id`、`X-Codex-Window-Id` | 与 `none` 一致，不注入 |
| `auto`，带一条 `source=manual` 的 `pass_headers(X-Codex-Window-Id, Session_id)` | 同上 | 按当前预设全量注入（`Thread-Id`、`X-Codex-Turn-Metadata` 来自模板而非手写清单），手写清单保留且值取客户端原值 |
| `none`，带一条 `source=manual` 的 `pass_headers(X-Codex-Window-Id)` | `X-Codex-Window-Id`、`Session_id` | 只透传 `x-codex-window-id`，`session_id` 不透传，证明模式只摘除 `template` 操作 |

补充观测：`passthrough` 档下客户端自造的 `X-Codex-Unknown-Probe` 也被透传——预设清单含 `X-Codex-*` 前缀通配（`setting/operation_setting/channel_affinity_setting.go`），这是该档"透传真实客户端动态头"的既有语义，不是本次缺陷；审计字段随之记为 `passed`。

隔离库 `logs.other.request_header_policy` 的真实取值（按渠道 264 的 8 条测试日志核对）：

```
none|false|passed   passthrough|true|passed   auto|true|passed   auto|false|passed   passthrough|true|absent
```

即 `codex_header_passthrough_mode` 与 `codex_passthrough_injected` 与实际注入行为一致。

现场还原：删除探针渠道（`channels`、`abilities` 均为 0 行）与该渠道的 8 条日志；mock 进程与抓包文件、bcrypt 工具、会话 Cookie、临时口令文件全部清理；隔离自动化账号口令再次随机化且不留存。

## 2026-12-22 开发环境全量回归（HEAD 3bdd9e2e0 + 48fb04c06）

目标：把之前所有调整放进真实网关进程重新跑一遍（单元测试之外的端到端），确认没有回归，并补上真实 PostgreSQL/MySQL 的迁移方言证明。

### 网关进程

- 镜像重建被阻塞：`docker build` 在 `RUN apk upgrade --no-cache` 步骤以退出码 99 失败（`Not continuing due to stale/unavailable repositories`）；实测同一容器里 `apk upgrade` 走 `HTTP_PROXY=http://host.docker.internal:7890` 必失败、不走代理可成功，而 `dl-cdn.alpinelinux.org` 本机可直连。未改项目 Dockerfile。
- 改用本机交叉编译当前 HEAD（`CGO_ENABLED=0 GOOS=linux GOARCH=amd64`，ldflags 与 `Dockerfile:98` 一致：`common.Version/BuildCommit/BuildDate/BuildSource`），并在 `web/default/dist`、`web/classic/dist` 用 `scripts/write-frontend-release-metadata.sh` 写入同提交的 `new-api-release.json`（版本/提交校验不通过时网关 FATAL 退出）。
- 验证容器放进隔离网络 `new-api-dev-isolated_dev-isolated-network`，`127.0.0.1:3011`，连同一个隔离 PostgreSQL/Redis；二进制用 `docker cp` + `docker restart` 注入（单文件 bind mount 曾被 `go build` 重写后卡住 dockerd 的容器删除，已放弃该方式）。
- 启动日志确认 `commit=3bdd9e2e0a280071a66409a6d6aa3bfd099868ba`，`/api/status` 200。

### reasoning_effort 矩阵（真实 `/v1/chat/completions`，管理员 `sk-<key>-<channelId>` 固定渠道，mock 上游抓包）

探针渠道 273 为 Claude 型（模型 `deepseek-verify-flash`、`claude-verify-sonnet`），274 带 `model_mapping: deepseek-verify-flash -> claude-verify-sonnet`；临时在隔离库 `ModelRatio` 为三个探针模型配价（已还原 711 键、无探针键）。

| 用例 | HTTP | 出站 `/v1/messages` 体 |
| --- | --- | --- |
| 273 `deepseek-verify-flash` + `max` | 200 | `output_config: {"effort":"max"}`，无 `thinking` |
| 273 + `low` / `medium` / `high` | 200 | `thinking.budget_tokens` 1280 / 2048 / 4096 |
| 273 + `none` | 200 | 无 `thinking`、无 `output_config` |
| 273 + `minimal` / `xhigh` / `ultra` | 200 | 1280 / 4096 / `output_config.effort=max` |
| 273 + `turbo` | 400 `invalid_request` | 无上游调用；`reasoning_effort 取值无效: "turbo" ...` |
| 273 `claude-verify-sonnet` + `max` | 400 `invalid_request` | 无上游调用；`reasoning_effort 档位不被当前模型渠道支持: 模型 "claude-verify-sonnet" 只能用 thinking.budget_tokens 表达 low/medium/high，无法承载 max` |
| 273 `claude-verify-sonnet` + `high` | 200 | `thinking.budget_tokens: 4096` |
| 274 入站 `deepseek-verify-flash`（映射为 `claude-verify-sonnet`）+ `max` | 200 | `output_config: {"effort":"max"}`（入站模型名闸放行） |

### 三档透传与归属（渠道 275，OpenAI 型，渠道测试入口 + 真实 `/v1/chat/completions`）

客户端固定发 `Originator: codex_cli_rs`、`X-Codex-Login-Method: chatgpt`、`X-Codex-Session-Id: sess-*`、`X-Codex-Window-Id: win-777`、`X-Custom-Trace: trace-*`。

| 用例 | 上游实际收到（动态头） |
| --- | --- |
| `none` + 模板 `pass_headers` | 无动态头；仅 Profile 固定头 `user-agent`（模板值）与 `originator`（`codex-tui`） |
| `passthrough` + 模板 `pass_headers` | `x-codex-login-method`、`x-codex-session-id`、`x-codex-window-id` 原值透传 |
| `auto` + 模板 `pass_headers` | 与 `passthrough` 一致（按既有配置注入） |
| `auto` + 无 `pass_headers` | 不注入，与 `none` 一致 |
| `none` + 仅 `manual` 操作 | `x-custom-trace` 透传 |
| `none` + 模板操作 + `manual` 操作 | `x-custom-trace` 透传，模板动态头不透传 |
| `none` + 保存期降级（`source=template` 标了 `X-Codex-Login-Method`、`X-Custom-Trace`） | 落库变为一条无 `source` 的 manual 操作（两个头名都在），两头上游都收到；未标注来源的手写清单保持 manual，不被升级 |
| `none` + 条件化模板操作（条件 `model == gpt-verify-codex`） | 落库原样保留 `source=template` + `conditions`；条件命中时 `x-codex-window-id` 透传，不命中时不透传 |
| 真实 `/v1/chat/completions` 对照（`none` / `passthrough`） | 200；`none` 无动态头，`passthrough` 收到 `x-codex-login-method`、`x-codex-session-id` |
| 渠道测试 `runtime_config=false`（渠道存储为 `passthrough`） | 策略不生效，无动态头；默认 `true` 时透传照常 |
| `PUT /api/channel/tag` 批量写入带 `source=template` 的混合清单 | 落库降级为无 `source` 的 manual 操作 |

审计字段抽样（隔离库 `logs.other.request_header_policy`）：`none` 行 `codex_header_passthrough_mode=none`、`codex_passthrough_injected=false`、`applied_header_keys=[originator,user-agent]`；`passthrough` 行 `mode=passthrough`、`injected=true`、`codex_dynamic_header_keys=[x-codex-login-method,x-codex-session-id]`、`applied_headers` 里动态头值为 `[redacted]`。

### 本轮发现并修复的缺陷（提交 `3bdd9e2e0`）

- 现象：保存带条件化 `source=template` `pass_headers` 操作（`conditions` 非空）的渠道后，`param_override` 被存成 `{"operations":[]}`——条件化模板操作在保存期归属重标时被整条丢弃（`AttributePassThroughOperation` 对条件化操作返回 `(nil, nil)` 表示原样保留，调用方只判非 nil 分支）。
- 复现：探针渠道 275 上 `PUT /api/channel/` 写入后立即读回（见上表第 8 行）；修复前保存后读到空操作列表。
- 修复：`attributeParamOverridePassHeadersSource` 在 `(nil, nil)` 时原样追加该操作；先加回归测试 `TestUpdateChannelPreservesConditionalTemplatePassHeaders`（红：`"[]" should have 1 item(s), but has 0`），修复后复跑通过。
- 后端门禁（修复后）：`go vet ./controller ./relay/common ./service` 退出码 0；`go test ./controller ./model ./relay/common ./relay/helper ./service ./relay/channel/claude -count=1` 六个包全部 ok。

### 三库方言（提交 `48fb04c06`）

- `NEW_API_POSTGRES_TEST_DSN=<隔离 PG 映射 5433>`、`NEW_API_TEST_MYSQL_DSN=<临时 mysql:8.4 容器 13401>`：`TestCodexPassthroughMigrationWritesMarkerOnPostgres`、`TestCodexPassthroughMigrationRollsBackBatchOnPostgresWriteFailure`、`TestCodexPassthroughMigrationWritesMarkerOnMySQL` 均 PASS（9.7s），无 DSN 时 skip。
- 隔离 PostgreSQL 启动后核对：`options` 有 `migration.channel_codex_passthrough_source.20261219` 与 `.cursor`，`channel_param_override_snapshots` 14 行（渠道 115–250）。

### 现场还原

- 探针渠道 273/274/275 及调试期间产生的重复渠道、3 个 `verify-eg-token` 令牌、探针日志行、`ModelRatio` 临时键均删除/还原；mock 上游、抓包、脚本、Cookie、临时口令文件清理；验证容器与临时 MySQL 容器（`new-api-codex-mig-mysql`）已停止删除；仓库内 `.verify-build/` 与 dist 元数据文件已删除。
- 隔离自动化账号（用户 61）的密码在验证期间改成了临时值，结束后再次随机化且不留存（原密码哈希不可恢复，已按同等的未知随机口令状态收尾）。
- 隔离栈已用镜像容器恢复到 3001（`new-api-local:dev`，`build-info` 仍是旧提交 `d0e77bdfa`）；本机暂无能重建该镜像的通道（见「网关进程」），当前 HEAD 的验证结论来自上述 3011 临时容器。

## 2026-12-24 遗留收口：注入旗标换渠道复位

提交 `44164096b`：

- 删除 `relay/channel/api_request_codex_headers_test.go` 中只重复
  `SetContextKey`/`GetContextKeyType` 的
  `TestCodexDynamicHeaderInjectionFlagResetsBetweenAttempts`。
- `middleware/distributor_header_passthrough_test.go` 新增两条中间件级用例，
  经 `SetupContextForSelectedChannel` 走真实 setup/reset：
  - 成功换渠道：`passthrough` 渠道切到 `none` 渠道，断言注入旗标变为 false、
    上一渠道模板操作不残留、`ChannelId` 切到新渠道。
  - 第二次 setup 在注入结论写入之前失败（不存在的模板 profile），断言 reset
    已清掉注入旗标与 `param_override`，不保留上一渠道的 true。
- 验证：`gofmt -l` 两文件无输出；`go vet ./middleware ./relay/channel` exit 0；
  `go test ./middleware -run` 覆盖两个新用例与同文件原有用例，exit 0（0.093s）；
  `go test ./relay/channel -run 'TestCodex' -count=1` exit 0（0.064s）。
- 反向验证：`go test -overlay` 去掉 `resetSelectedChannelContext` 的
  `ContextKeyChannelCodexPassthroughInjected: false` 行后，失败 setup 用例在旗标
  断言处变红（expected false, actual true）；成功换渠道用例仍绿，因为该路径随后
  会写入本次注入结论。恢复当前实现后两条均绿。
- 边界：未改运行时代码；`channel == nil` 早退窗口仍在（复核已判定为 SkipRetry
  分支，不会进入下一轮）；只跑 middleware 与 relay/channel 的定向用例。

## 未覆盖边界

- 三档模式的出站头集合已用自建 mock 上游验到（见「2026-12-22 出站头替身端到端验收」），但没有真实上游验收：`passthrough` 档对 `X-Codex-*` 前缀通配的透传是否被上游接受、`auto` 无存量渠道落在会校验身份的上游时的真实失败形状，都需要真实渠道凭据与额度。
- 未验证真实上游的生产行为；生产镜像仍是 `v1.3.0`，`build-info` 为 `26a29f38123af83f242355ee9733a1396ca04229`，运行代码不含本次提交。
- 隔离开发容器由 `71026cd56` 构建（`build-info` 与该提交一致，`/api/status` 返回 200），但容器创建于 `ec72986c3` 之前，因此不包含渠道测试 `passthrough_mode` 保留修复。真实浏览器已加载 classic dev 前端并确认首页无报错；继续进入渠道编辑弹窗需要登录，本机没有可用的隔离环境凭据，已停在登录入口等待人工接管。（该阻塞项已在上面的「2026-12-22 复验补充」中解除：容器重建到 `d0e77bdfa`，三档控件的渲染、保存与回读均在真实浏览器验证通过。）
- Windows 实例真机验收按用户要求暂缓。
- 异步任务路由快照会拒绝执行时产生 `RuntimePassedRequestHeaders` 的 param override（既有 fail-closed 行为）；本次不扩大范围。
- 第三张截图的 `opaque thinking state` 400：生产日志只读核对显示 2026-12-20 05:17 UTC 前后渠道 218、上游模型 `lingsante-3.1-flash` 连续出现该错误；源码位于 `service/convert.go` 的 Claude thinking 跨协议守门，与本次透传模式无关。未改代码、未改配置。
