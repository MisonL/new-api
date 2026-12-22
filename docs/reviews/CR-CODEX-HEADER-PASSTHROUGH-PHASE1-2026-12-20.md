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

## 未覆盖边界

- 未做三档模式的出站头替身端到端验收：真实浏览器只验证到配置的渲染、保存与回读，出站头集合是否按 `none` / `passthrough` / `auto` 变化仍只有源码级测试覆盖（需自建 mock 上游抓取头才能闭合）。
- 未验证真实上游的生产行为；生产镜像仍是 `v1.3.0`，`build-info` 为 `26a29f38123af83f242355ee9733a1396ca04229`，运行代码不含本次提交。
- 隔离开发容器由 `71026cd56` 构建（`build-info` 与该提交一致，`/api/status` 返回 200），但容器创建于 `ec72986c3` 之前，因此不包含渠道测试 `passthrough_mode` 保留修复。真实浏览器已加载 classic dev 前端并确认首页无报错；继续进入渠道编辑弹窗需要登录，本机没有可用的隔离环境凭据，已停在登录入口等待人工接管。（该阻塞项已在上面的「2026-12-22 复验补充」中解除：容器重建到 `d0e77bdfa`，三档控件的渲染、保存与回读均在真实浏览器验证通过。）
- Windows 实例真机验收按用户要求暂缓。
- 异步任务路由快照会拒绝执行时产生 `RuntimePassedRequestHeaders` 的 param override（既有 fail-closed 行为）；本次不扩大范围。
- 第三张截图的 `opaque thinking state` 400：生产日志只读核对显示 2026-12-20 05:17 UTC 前后渠道 218、上游模型 `lingsante-3.1-flash` 连续出现该错误；源码位于 `service/convert.go` 的 Claude thinking 跨协议守门，与本次透传模式无关。未改代码、未改配置。
