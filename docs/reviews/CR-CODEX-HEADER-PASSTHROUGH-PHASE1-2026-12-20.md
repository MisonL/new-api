# CR-CODEX 头透传可选模式阶段一实施与验证（2026-12-20）

## 结论

阶段一的 11 个实现提交已收口在本地 `dev`，工作区干净。后端、两个前端的相关门禁全部通过。未发布、未升级生产、未改渠道权重/优先级/模型路由；Windows 实例真机验收仍待用户提供。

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

## 未覆盖边界

- 未在隔离开发环境做三档真实渠道替身端到端验收；本轮只完成源码级测试、构建与静态门禁。
- 未验证真实上游的生产行为；生产镜像仍是 `v1.3.0`，`build-info` 为 `26a29f38123af83f242355ee9733a1396ca04229`，运行代码不含本次提交。
- 隔离开发容器由 `71026cd56` 构建（`build-info` 与该提交一致，`/api/status` 返回 200），但容器创建于 `ec72986c3` 之前，因此不包含渠道测试 `passthrough_mode` 保留修复。真实浏览器已加载 classic dev 前端并确认首页无报错；继续进入渠道编辑弹窗需要登录，本机没有可用的隔离环境凭据，已停在登录入口等待人工接管。
- Windows 实例真机验收按用户要求暂缓。
- 异步任务路由快照会拒绝执行时产生 `RuntimePassedRequestHeaders` 的 param override（既有 fail-closed 行为）；本次不扩大范围。
- 第三张截图的 `opaque thinking state` 400：生产日志只读核对显示 2026-12-20 05:17 UTC 前后渠道 218、上游模型 `lingsante-3.1-flash` 连续出现该错误；源码位于 `service/convert.go` 的 Claude thinking 跨协议守门，与本次透传模式无关。未改代码、未改配置。
