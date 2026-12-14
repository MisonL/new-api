# 渠道提示词令牌上限与 classic 前端功能补齐（2026-12-09）

## 背景

用户反馈渠道 222（straitapi）的"输入超出了该模型的上下文窗口"错误会直接呈现给用户。生产数据核对（48 小时窗口）：

- 376 个请求在 222 上命中该错误，其中 248 个（66%）在同一请求内换渠道重试成功（如 211），用户无感。
- 128 个（34%）为流式请求：上游已经流式输出 82-194 秒、客户端已收到内容后才被拒绝，网关按设计不重放（重放会重复已下发内容）。
- 该错误的原始报文来自上游自身（`status_code=400, 输入超出了该模型的上下文窗口……`），不是网关的本地敏感词拦截（本地词表为空、且本地拦截发生在选路之前，日志形态不同）。

结论：重试机制本身已经覆盖"首帧之前"的全部失败；用户可见错误的根因是**请求被路由到了必然拒绝它的渠道**。修复方向是预先排除，而不是补重试。

## 变更一：渠道级 max_prompt_tokens 上限（后端）

- `dto.ChannelOtherSettings` 新增 `max_prompt_tokens`（int，0 表示关闭）。此前提示词估算完成后没有任何按渠道排除的机制。
- `controller/relay.go` 的选路环节新增三处判定（辅助函数 `channelPromptTokenLimitExceeded`）：
  - 主选路循环：候选渠道超限时 `addUsedChannel` 排除后继续选路，**不消耗重试预算、不预扣费、不产生上游请求**；
  - 初始预选渠道（非指定）：同样排除并落入主选路循环；
  - 显式指定渠道（specific_channel_id）超限：返回明确错误（`pinnedChannelPromptTokenLimitError`），不静默换渠道。
- 判定基于 `EstimateRequestToken` 在选路前算出的请求级估算值，跨重试保持（baseline 机制）。
- 每次跳过写 INFO 日志（估算值、渠道、上限）。
- 运营含义：给 222 设置 `max_prompt_tokens`（参考值 100000-120000，按其计数约 8 倍偏差折算）后，长会话会被自动路由到 211 等渠道，上述 34% 的流式中断类错误不会再发生。

## 变更二：classic 前端功能补齐

范围界定：2026-09-20 已做过一次 classic/default 全量功能复核（`CR-DEFAULT-CLASSIC-FULL-PARITY-2026-09-20.md`），之后 web/default 新增的功能即本次补齐范围。逐项核对（git 历史 + 键覆盖）后确认缺口为：

1. strip 开关（strip_codex_encrypted_context）在 classic 只对 OpenAI/Azure 生效：持久化与 UI 判定扩展到 Codex（57），文案从"转发前移除"改为"拒绝本渠道接收加密推理回放请求"。
2. classic 新增加密推理回放能力只读面板：显示解析后的能力、来源、观测（状态/证据数/模型/原因）、进程内 24h 路由跳过计数；提供"清除观测"按钮，调用 `DELETE /api/channel/:id/capability/observation`。面板仅在类型 1/3/57 的编辑场景显示。
3. classic 新增"单次请求最大提示词令牌数"输入（max_prompt_tokens），与 web/default 同步。
4. i18n：classic 七个语言文件补齐 10 条新词条；同时修复 web/default 上一提交中 fr/ja/ru/vi 的 14+3 条英文回退（i18n:complete 门禁实测报红），补齐后两前端门禁全绿。

## 优化补充（同日复审后）

复审与隔离环境实测后追加四项小改动，均在后端：

- 路由跳过计数接入统一通道：`logChannelPromptTokenLimitSkip` 现在调用 `recordResponsesRoutingChannelSkip`（reason `max_prompt_tokens_exceeded`），渠道能力面板的"最近 24 小时路由跳过次数"可以直接看到上限拦截量；同一请求内对同一渠道只记一次。
- 终态错误保留真实原因：全渠道因大小被跳过时，400 消息追加脱敏后的"上一错误"，避免大小跳过与上游失败混合时掩盖真实失败原因（`promptTokenLimitExhaustedError`）。
- 判定快路径：`channelPromptTokenLimitExceeded` 先检查原始 settings 字符串是否包含 `max_prompt_tokens`，绝大多数未配置该字段的渠道不再做 JSON 反序列化。
- 文档：`MaxPromptTokens` 字段注释写明对全局 `CountToken` 开关的依赖，以及 realtime/音频转写路径估算为 0（fail-open）的边界。

新增测试：跳过计数去重与 reason 断言、终态错误含/不含上一错误两条用例。

## 第二轮代码体检与修复（同日）

对 controller/dto/service/middleware 跑 staticcheck（1.27 工具链重建）与全仓 go vet、govulncheck、两前端 bun audit，结论与修复：

- 真实缺陷两处，均已修并带回归测试：
  - `GetSubscription` 的余额分支用同一次 `err` 先后承接两次查询，`GetUserQuota` 的失败被 `GetUserUsedQuota` 的成功覆盖，余额查询故障会静默展示错误数据。改为前者失败即短路；新增 `TestGetSubscriptionSurfacesUserQuotaError`（RED→GREEN，构造缺列 users 表只让第一次查询失败）。
  - `ResetPassword` 解码失败后仍继续走字段判空，错误被吞。改为解码失败即返回参数错误。
- staticcheck 其余 235 条为上游继承的风格类（ST1005 错误文案大写、S1023 冗余 return、U1000 未用函数等），不构成缺陷，未做批量风格翻修以免扩大改动面；后续可作为独立清理任务。
- 依赖安全：classic `bun audit` 13 个漏洞（1 critical：cross-spawn 经 eslint；dompurify、react-router-dom、ws 等运行期依赖）→ 修复后 0；default 6 个 → 0。修复方式：dompurify ^3.5.1、react-router-dom ^7.18.7，overrides 补 cross-spawn 7.1.2、ws ^8.23.1、minimatch 11.0.12，glob 14.0.4→14.0.9。
- govulncheck（GOTOOLCHAIN=go1.27.4，与 Dockerfile 一致）：无代码可达漏洞；3 个模块级记录不可达。全仓 `go vet ./...` 退出码 0。

## 验证

全部命令在本轮（2026-12-09）执行并读取输出：

- 后端：`go test ./controller ./dto -count=1` 退出码 0（controller 22.945s、dto 0.096s），覆盖 `max_prompt_tokens` getter/JSON 与选路判定、指定渠道拒绝；`go build ./...` 退出码 0（后台任务）。
- web/default：`bun run format:check`、`bun run lint`、`bun run typecheck`、`bun test`（351 通过）、`bun run build` 均退出码 0。
- web/classic：`bun run lint` 退出码 0（0 错误）、`bun test`（260 通过）、`bun run test:node` 退出码 0、`bun run i18n:coverage` 与 `bun run i18n:complete` 退出码 0、`bun run build` 退出码 0。
- Docker 隔离开发：`scripts/build-docker-local.sh new-api-local:dev` 退出码 0；`docker compose ... --force-recreate new-api` 后 `/new-api --build-info` 为 `7afa3bbf5eb9c7b0b0cb58e6da34afd51f992cad-dirty`，容器 healthy，`/api/status` 返回 200；能力接口未登录返回 401，说明路由已注册。
- 浏览器实测（ego-browser，classic dev server 5175 代理隔离后端 3001，2026-12-09）：
  - 类型 1 渠道 211 的编辑弹窗显示 `单次请求最大提示词令牌数`、`清理 Codex 加密上下文`（新文案）与 `加密推理回放能力` 面板，接口返回 `unknown`、`来源: default`、无跳过记录。
  - 隔离库插入的类型 57 渠道 255：编辑弹窗同样显示三项；填入 120000 并开启 strip 后提交，保存成功，数据库 settings 为 `{"max_prompt_tokens":120000,"strip_codex_encrypted_context":true,...}`；回填输入框为 120000、开关为开启。
  - 注入 rejected 观测后，面板显示 `unsupported`、`rejected`、证据数 2、模型与原因，并显示 `清除观测`；直接调用 `DELETE /api/channel/255/capability/observation` 返回 200 且观测被清空。
  - 浏览器控制台除 Sem UI 的 `ResizeObserver loop` 常见提示外无新错误。测试渠道 255 已删除，测试期临时提升的用户 84 角色已还原为 10，相关 Redis 缓存键已清理。

未覆盖：未在生产环境执行；`max_prompt_tokens` 的真实上游路由效果需配置渠道 222 后由线上流量验证；面板的 `skip_counts_24h` 为进程内存计数，单实例验证无需多实例场景。

## 边界

- max_prompt_tokens 是运营手动配置，默认 0 不改变既有行为；估算值为分词器近似值，边缘请求可能差几十个令牌。
- 已流式下发的管道中断（任意错误类型）仍然不可重试，这是内容完整性约束，不是缺口。
- classic 面板与 default 一致：跳过计数来自进程内存（单实例），多实例部署时分别查看。
- 生产未部署本次改动，需明确授权后按发布流程执行。
