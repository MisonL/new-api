# 审计记录索引

`docs/reviews/` 存放阶段性审计、验证和收口记录。命名格式为 `CR-<主题>-<YYYY-MM-DD>.md`。

## 目录约定

- `docs/reviews/*.md`：当前仍被引用或仍有效的记录。
- `docs/reviews/archive/*.md`：已完成闭环、不再被现行文档引用的历史记录。内容保留，路径变更。

归档只改变位置，不删改内容。需要追溯早期结论时在 `archive/` 内检索。

## 阅读顺序

按任务类型选择入口，不必顺序通读。

### 接手与状态

| 记录 | 内容 |
| --- | --- |
| [CR-DEV-BRANCH-CHANGE-INVENTORY-2026-09-20.md](CR-DEV-BRANCH-CHANGE-INVENTORY-2026-09-20.md) | dev 分支已提交与未提交改动清单、提交拆分建议 |
| [CR-CODEX-HEADER-PASSTHROUGH-PHASE1-2026-12-20.md](CR-CODEX-HEADER-PASSTHROUGH-PHASE1-2026-12-20.md) | Codex 动态头三档透传阶段一：来源标记、运行时注入、存量拆分迁移、两前端与全量门禁；2026-12-22 合入 origin/dev 后重跑门禁并完成隔离环境真实浏览器验收；未发布、未升级生产 |
| [CR-DEV-BACKLOG-2026-12-31.md](CR-DEV-BACKLOG-2026-12-31.md) | 主线待开发小项收口：max_prompt_tokens 值域校验与路由层用例、影子路由指标隔离、搜索回显编码剥离、日志审计值净化、classic 能力面板三条；含对两条既有 P3 记录的推翻与改判 |
| [CR-CURRENT-WORKTREE-CLOSEOUT-2026-09-14.md](CR-CURRENT-WORKTREE-CLOSEOUT-2026-09-14.md) | 工作区收口状态 |
| [CR-DOC-CODE-CONSISTENCY-2026-09-20.md](CR-DOC-CODE-CONSISTENCY-2026-09-20.md) | 文档与代码一致性复核与修复 |
| [CR-DOCKER-CLEANUP-PERF-2026-09-21.md](CR-DOCKER-CLEANUP-PERF-2026-09-21.md) | Docker 资源清理与性能排查（日志/备份/索引/参数） |
| [CR-LOG-INDEX-CONSOLIDATION-2026-09-21.md](CR-LOG-INDEX-CONSOLIDATION-2026-09-21.md) | logs 表索引精简（41→20）与一次性迁移 |
| [CR-LOG-INDEX-PROD-VERIFY-2026-09-23.md](CR-LOG-INDEX-PROD-VERIFY-2026-09-23.md) | logs 索引精简的生产侧核实（33/41 零扫描、`DROP INDEX` 锁代价）；二期候选裁决为空集 |
| [CR-GPT56-SOL-PRICE-DIRECTION-2026-09-24.md](CR-GPT56-SOL-PRICE-DIRECTION-2026-09-24.md) | gpt-5.6-sol 价格方向纠正（`$4/$20` 为当前价）、历史修正生效边界补全、生产侧只读分类核实 |
| [CR-DEEPSEEK-PRO-STALE-ROUTING-2026-09-24.md](CR-DEEPSEEK-PRO-STALE-ROUTING-2026-09-24.md) | deepseek-v4-pro 九个别名残留旧路由表达式（2026-09-14 后切 Flash 价）修复与只读可达性核实 |
| [CR-CODEX-PRICING-REVIEW-2026-09-24.md](CR-CODEX-PRICING-REVIEW-2026-09-24.md) | codex 对本轮计费改动的独立审查与逐条核验；4 条发现复现结论，另发现并修复其无数据库访问而未见到的 LegacyMonth 快照漏识别（隔离库 flash 按 1.4667 倍计价） |
| [CR-MULTI-AGENT-AUDIT-FIXES-2026-09-26.md](CR-MULTI-AGENT-AUDIT-FIXES-2026-09-26.md) | 5 个只读子代理审查的独立复现（详见该文件）；3 条代理 P1 经复现推翻；并修复 `-shuffle` 跨测试状态泄漏的 4 个根因，model 1..100 / service 1..30 / controller 1..40 / setting 1..60 seed 全部通过 |
| [CR-PROD-LOG-RETENTION-2026-09-21.md](CR-PROD-LOG-RETENTION-2026-09-21.md) | 正式环境日志保留策略启用与历史日志清理 |
| [CR-POSTGRES-TUNING-2026-09-21.md](CR-POSTGRES-TUNING-2026-09-21.md) | 正式 PostgreSQL 参数调优评估（未执行） |
| [CR-DEV-ISOLATED-VERIFY-INDEX.md](CR-DEV-ISOLATED-VERIFY-INDEX.md) | 隔离开发环境验证记录索引（3 次，主次标注） |
| [CR-DEV-ISOLATED-UPGRADE-2026-11-14.md](CR-DEV-ISOLATED-UPGRADE-2026-11-14.md) | 隔离开发环境用 `f333aa597` 重建：基础镜像补齐、构建与重建命令、build-info 与 HEAD 比对、迁移日志与存量数据核对 |
| [CR-DEV-LATEST-SOURCE-VERIFY-2026-09-22.md](CR-DEV-LATEST-SOURCE-VERIFY-2026-09-22.md) | 最新源码全量验证；发现 model_mapping 字面量 null 使渠道被静默排除 |
| [CR-MODEL-MAPPING-NULL-2026-09-22.md](CR-MODEL-MAPPING-NULL-2026-09-22.md) | model_mapping 字面量 null 归一化修复；静默失败补诊断 |
| [CR-JSON-HELPER-MIGRATION-2026-09-22.md](CR-JSON-HELPER-MIGRATION-2026-09-22.md) | encoding/json 统一迁移至 common 包装；顺带修两处既有吞错 |
| [CR-UNTRACKED-SOURCE-DEPENDENCY-2026-09-22.md](CR-UNTRACKED-SOURCE-DEPENDENCY-2026-09-22.md) | 31 个未跟踪源文件被已跟踪文件依赖，实证移走即构建失败 |
| [CR-CLAUDE-ANTHROPIC-AUTH-HEADER-2026-09-22.md](CR-CLAUDE-ANTHROPIC-AUTH-HEADER-2026-09-22.md) | Claude 渠道两处认证头构造点补齐 Authorization；确证上游只认 Bearer 导致 401 |
| [CR-FULL-DIMENSION-AUDIT-2026-09-23.md](CR-FULL-DIMENSION-AUDIT-2026-09-23.md) | 全维度审计（8 个只读子代理，部分结论经独立复测推翻重做）；计费、三库、并发、崩溃、日志注入、前端缺陷、i18n 空串回退与 ja 复数后缀 |
| [CR-FULL-DIMENSION-AUDIT-2026-10-25.md](CR-FULL-DIMENSION-AUDIT-2026-10-25.md) | 全维度审计（2026-10-25） |
| [CR-FULL-AUDIT-2026-11-04.md](CR-FULL-AUDIT-2026-11-04.md) | 全维度审查（源码 + 隔离开发服务，2026-11-04） |
| [CR-MULTI-AGENT-AUDIT-FIXES-2026-11-04.md](CR-MULTI-AGENT-AUDIT-FIXES-2026-11-04.md) | 多代理审查发现的修复（2026-11-04） |
| [CR-ROUND4-AUDIT-AND-FIXES-2026-11-10.md](CR-ROUND4-AUDIT-AND-FIXES-2026-11-10.md) | 第 4 轮全维度审查与修复（2026-11-10 至 11-11） |
| [CR-ADMIN-RATE-LIMIT-EXEMPT-2026-09-29.md](CR-ADMIN-RATE-LIMIT-EXEMPT-2026-09-29.md) | 管理员豁免全局限流（全局 API/页面/搜索/联想）与后台开关；顺带修复 classic 设置页字段被永久过滤丢弃、补齐 compose 限流变量透传；隔离环境 10 组探针含反向不变量；正式环境镜像尚未重建，改动未部署 |
| [ORCHESTRATION-AUDIT-SUMMARY-2026-10-01.md](ORCHESTRATION-AUDIT-SUMMARY-2026-10-01.md) | 编排式复核（Orca，5 个只读 worker）：4 个完成、1 个启动即失败无产出；完成者复核的是已含修复的工作区；遗留项已在 `b0f0bfb4e`、`de563706d`、`10c6316d2` 处理 |
| [CR-FULL-SCENARIO-AUDIT-2026-09-29.md](CR-FULL-SCENARIO-AUDIT-2026-09-29.md) | 全场景全维度审查（6 个只读子代理 + 真实 codex/claude/grok/omp 客户端 + 主代理逐条独立复现）：确认 10 条 P1，推翻或更正 10 条子代理结论，计费/认证/流式/畸形输入/并发验证正常，另出生产升级风险清单；详见该文件 |
| [CR-FULL-SCENARIO-AUDIT-FIXES-2026-09-30.md](CR-FULL-SCENARIO-AUDIT-FIXES-2026-09-30.md) | 上述审查发现的修复落地（A/B/C 三组共 19 条，逐条反向验证），并连带修 `/v1/models` 分组、MySQL 保留字 `key` 未加引号导致冷启动失败等问题；未提交，详见该文件 |
| [CR-DEV-ISOLATED-VERIFY-2026-09-20.md](CR-DEV-ISOLATED-VERIFY-2026-09-20.md) | 隔离开发环境场景验证（本轮修复后重建，跨 09-20/09-21） |
| [CR-DEV-SERVICE-AUDIT-2026-10-08.md](CR-DEV-SERVICE-AUDIT-2026-10-08.md) | 最新源码与已部署隔离开发服务的全维度、全场景审查 |
| [CR-FULL-AUDIT-2026-10-05.md](CR-FULL-AUDIT-2026-10-05.md) | 用户指示下用最新源码部署隔离环境后的全维度审计 |
| [CR-FULL-AUDIT-LATEST-SOURCE-AND-DEV-SERVICE-2026-10-10.md](CR-FULL-AUDIT-LATEST-SOURCE-AND-DEV-SERVICE-2026-10-10.md) | 最新源码与隔离开发服务的全维度审查（10-10） |
| [CR-FULL-AUDIT-LATEST-SOURCE-AND-DEV-SERVICE-2026-10-14.md](CR-FULL-AUDIT-LATEST-SOURCE-AND-DEV-SERVICE-2026-10-14.md) | 全场景全维度审查（基线 52d63c24e 至 HEAD 52972c7cf，容器期只读） |
| [CR-FULL-AUDIT-LATEST-SOURCE-AND-DEV-SERVICE-2026-10-14-2.md](CR-FULL-AUDIT-LATEST-SOURCE-AND-DEV-SERVICE-2026-10-14-2.md) | 全场景全维度审查第二轮（本会话增量 + 生产升级全景） |
| [CR-MULTI-ROUND-AUDIT-2026-10-16.md](CR-MULTI-ROUND-AUDIT-2026-10-16.md) | 多轮全场景全维度审查与修复记录（第五轮至第八轮） |
| [CR-AUDIT-ROUND-2026-10-19.md](CR-AUDIT-ROUND-2026-10-19.md) | 代理层阻断、登录跳转、流式响应体与方言兼容四条线索复核 |
| [CR-AUDIT-FIXES-2026-10-11.md](CR-AUDIT-FIXES-2026-10-11.md) | 全维度审查问题的修复记录（10-11） |
| [CR-AUDIT-FIX-ROUND-2026-10-30.md](CR-AUDIT-FIX-ROUND-2026-10-30.md) | 第二轮审计 12 项修完后，回查「已修缺陷类是否还在别处复现」 |
| [CR-AUDIT-FIXES-PACK-2026-10-27.md](CR-AUDIT-FIXES-PACK-2026-10-27.md) | 20 项审计发现集中修复；每项独立提交、先写失败测试再修 |
| [CR-FULL-SCENARIO-AUDIT-FIXES-SUMMARY.md](CR-FULL-SCENARIO-AUDIT-FIXES-SUMMARY.md) | CR-FULL-SCENARIO-AUDIT-2026-09-29 的 19 项问题修复执行总结 |
| [CR-MULTI-DIM-REVIEW-2026-12-12.md](CR-MULTI-DIM-REVIEW-2026-12-12.md) | 全维独立评审（性能之外：正确性 / 计费 / 安全 / 并发资源），P1 2、P2 15、P3 16 |
| [CR-MULTI-DIM-FIX-2026-12-12.md](CR-MULTI-DIM-FIX-2026-12-12.md) | 上述全维评审问题的修复记录与逐项反向验证 |
| [CR-RELEASE-REVIEW-2026-12-10.md](CR-RELEASE-REVIEW-2026-12-10.md) | 发布差集多路评审（通配递归 P0、选路循环、计价绑定、观测归因） |
| [CR-REVIEW-AND-FIX-2026-12-13.md](CR-REVIEW-AND-FIX-2026-12-13.md) | 第八轮全量复审与修复、第九轮 CodeRabbit 区间复审 |
| [CR-GATEWAY-WHOLE-SYSTEM-PERF-2026-12-11.md](CR-GATEWAY-WHOLE-SYSTEM-PERF-2026-12-11.md) | 全系统性能审计与 Go 内热路径优化落地（选渠探测切 jsontext、EstimateToken） |
| [CR-UPSTREAM-FIXES-PACK-2026-10-24.md](CR-UPSTREAM-FIXES-PACK-2026-10-24.md) | 上游 P0/P1 修复批量移植与取舍记录 |
| [CR-DEPS-LATEST-RELEASE-2026-10-24.md](CR-DEPS-LATEST-RELEASE-2026-10-24.md) | 四端依赖升级到最新 release（Go / npm / bun / 基础镜像） |

### 协议与中继

| 记录 | 内容 |
| --- | --- |
| [CR-RESPONSES-OFFICIAL-PROTOCOL-2026-09-15.md](CR-RESPONSES-OFFICIAL-PROTOCOL-2026-09-15.md) | Responses 官方流协议复核 |
| [CR-RESPONSES-STREAM-CODE-TYPE-2026-09-20.md](CR-RESPONSES-STREAM-CODE-TYPE-2026-09-20.md) | Responses 流事件顶层 code 类型 |
| [CR-RESPONSES-TOOL-NAME-NORMALIZATION-2026-09-17.md](CR-RESPONSES-TOOL-NAME-NORMALIZATION-2026-09-17.md) | 工具名归一化 |
| [CR-RESPONSES-TOOL-NAME-REFERENCE-2026-09-20.md](CR-RESPONSES-TOOL-NAME-REFERENCE-2026-09-20.md) | 工具名别名在引用位置被误判为冲突 |
| [CR-UPSTREAM-REQUEST-ID-EXTRACTION-2026-09-20.md](CR-UPSTREAM-REQUEST-ID-EXTRACTION-2026-09-20.md) | 上游 request id 提取的正则误捕与不确定遍历 |
| [CR-RESPONSES-CHAT-COMPAT-RECHECK-2026-09-05.md](CR-RESPONSES-CHAT-COMPAT-RECHECK-2026-09-05.md) | Responses 与 Chat 兼容路径 |
| [CR-CLAUDE-REASONING-CONVERSION-DEV-VERIFY-2026-08-31.md](CR-CLAUDE-REASONING-CONVERSION-DEV-VERIFY-2026-08-31.md) | Claude reasoning 转换 |
| [CR-CLAUDE-EFFORT-OLLAMA-CONVERSION-2026-09-20.md](CR-CLAUDE-EFFORT-OLLAMA-CONVERSION-2026-09-20.md) | effort 透传打断 Ollama 渠道 |
| [CR-PROTOCOL-CONVERSION-RECHECK-2026-09-01.md](CR-PROTOCOL-CONVERSION-RECHECK-2026-09-01.md) | 协议转换复核 |
| [CR-CODEX-SUB2API-FINGERPRINT-2026-08-18.md](CR-CODEX-SUB2API-FINGERPRINT-2026-08-18.md) | Codex 指纹比对 |
| [CR-CODEX-PARALLEL-REAL-CHANNELS-2026-09-08.md](CR-CODEX-PARALLEL-REAL-CHANNELS-2026-09-08.md) | 真实渠道并行验证 |
| [CR-RELAYKIT-MIGRATION-DESIGN-2026-09-30.md](CR-RELAYKIT-MIGRATION-DESIGN-2026-09-30.md) | 协议转换层收敛到上游 relaykit 的设计与循环对抗审查（文档正文已记到第 59/61 轮，本行原写「十一轮」为早期口径）；确认上游已完成同一迁移（172 宿主文件 import `relaykit/types`、类型别名做到零调用点变更、`toolconv/` 覆盖 10 种 hosted 工具）；撤回"按客户端意图门控 reasoning 暴露"；记录 15 条主代理自身被推翻的错误断言（含存活四稿的"`dac55f0f` 非共同祖先"）；设计文档在 `docs/superpowers/specs/2026-09-30-relaykit-migration-design.md`，未改生产代码 |
| [CR-RELAYKIT-MERGE-READINESS-2026-12-23.md](CR-RELAYKIT-MERGE-READINESS-2026-12-23.md) | relaykit 分支合并就绪测绘：分支 `6d5719210` 领先 dev 88、落后 52，阶段 7 经核对是「上游重钉、明确不在实施范围」，真正欠的是合并；临时 worktree 试合并得 7 文件 9 hunk（4 处 import 机械、`controller/channel.go` 4 处为两次并行重构相撞需重做 `addedHeaders` 穿线）；核实两项必须先移植进 relaykit（`reasoning_effort=max` 的错误二分与 effort 转发），一项不需要（`file` 内容转换 relaykit 已有等价实现）；列出合并后必跑的六道门禁与「先发 v1.3.1 再合 relaykit」的排期理由；另记录 `.gitignore` 裸 `plans` 规则导致 6 份实施计划全部未入库 |
| [CR-AI-TOOLS-SEARCH-PLAN-2026-10-10.md](CR-AI-TOOLS-SEARCH-PLAN-2026-10-10.md) | Claude Code / Codex / Kimi / Grok / omp / dsh 内置联网搜索支持的调研与核实；4 路并行只读调研 + 主代理逐条独立复现，对交接单与前序初稿给出 10 条修正（C1-C10），含"上游 `/v1/alpha/search` 是纯渠道透传而非自带搜索后端"与"dsh 326 个断链成立"；交付 `docs/architecture/ai-tools-search-support-plan-v2.md`，未改生产代码 |
| [CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-10-10.md](CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-10-10.md) | 对内置搜索规划 v2 的 6 路并行只读审计（代码事实/协议契约/集成/计费/安全/一致性）+ 主代理逐条独立复现；确认 Codex `/v1/alpha/search` 的 `commands` 为按命令名索引的对象（非 `[{type,query}]`）、Kimi 请求体仅 `{text_query}`、边车旁路与 relay 预扣费/BillingSession 冲突、额度不足应 403 非 402 等；推翻 3 条子代理结论（含最高严重度那条）；发现的错误已就地修入规划文档，未改生产代码 |
| [CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-12-16.md](CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-12-16.md) | 对内置搜索规划 v2 的 2026-12-16 复核（3 Orca Codex + 4 只读子代理，主代理逐条读源码复现）：推翻并修正 3 条 P0（边车拦截点在 `addUsedChannel` 之后、结算漏消费日志与 used_quota、通道 A 无会话结算缺余额守卫与订阅源）、5 条 P1（边车 502 触发渠道重试、价格键可后删静默免费、SSRF 开关 fail-open、userinfo 与错误体回显无测试、基线与生产事实过期）、15 条 P2（42 处行号漂移、Kimi `search_mode`、NoRoute 301、客户端版本等）与 4 条 P3（dsh 316、索引、omp 归类、初稿标记等）；方案重写为 v2.1（2026-12-17 修订），随后第 2 轮 7 项、第 3 轮 R17-R23、v2.3 全量移植（M1-M16，含显式引擎白名单）、第 4 轮全量移植后循环复评与第 5/6 轮 v2.4（M17 Magpie 选择性吸收，29 个后端）已并入同一 CR；修正次数/额度混用、计价快照、部分提交对账、重定向与管理限流口径、ProviderError 传递与冷却；交接单同步；未改生产代码 |
| [CR-DSH-UNION-SEARCH-RESEARCH-2026-12-17.md](CR-DSH-UNION-SEARCH-RESEARCH-2026-12-17.md) | dsh 聚合搜索插件 dsh-union-search v0.11.0（MIT，28 引擎）与同类插件 guotree/magpie-websearch v0.7.3（MIT，21 通道，§8）调研与本机实测：Bing/DDG HTML 被反爬、Tavily/Firecrawl/AnySearch/Exa/Keenable/Parallel 免 key 端点可用；v2.2 多后端设计，随后按用户要求全量移植（§7）：全部 28 引擎、auto/multi、缓存、snippet 清洗、SearXNG 三态、平台/视频搜索、advance_fetch 全量、手册与管理端引擎测试、通道 D 原生 `/v1/search*`；方案升级 v2.3；§8 对照 Magpie 后按 v2.4 M17 选择性吸收 Perplexity 独立 Search API、Kimi 国际站、TinyFish 与搜索请求防护，后端增至 29 个 |
| [CR-AI-TOOLS-SEARCH-PHASE-2-3-2026-12-18.md](CR-AI-TOOLS-SEARCH-PHASE-2-3-2026-12-18.md) | 内置搜索阶段 2/3 交付（通道 A Kimi/Codex/CCR 端点、通道 B Claude 边车仿真、流式 `web_search_requests` 计数）与阶段 4 web/default 搜索设置页/引擎诊断/浏览器端到端实测 |
| [CR-AI-TOOLS-SEARCH-PHASE-5-2026-12-18.md](CR-AI-TOOLS-SEARCH-PHASE-5-2026-12-18.md) | 内置搜索阶段 5：付费 15 与模型内置 4 搜索后端适配器（含 Perplexity 独立 Search API、TinyFish 双档、模型内置 EXPLICIT_ONLY 只取 citations）、既有 6 适配器 `credential_env` 修复、29 个 id 全部注册、运维文档与契约测试 |
| [CR-AI-TOOLS-SEARCH-P3-2026-12-20.md](CR-AI-TOOLS-SEARCH-P3-2026-12-20.md) | 内置搜索阶段 5 收尾与 P3 修复：视频搜索上游漂移（Bing 表单码 `FORM=QBLH`、DDG 地址回退 `content`）、平台整页响应体分档上限（HTML 整页 4MB，修复 youtube 平台恒定失败）、reddit/vimeo 上游 403 时回落 `site:` 网页搜索（回落语言固定 `en`、note 按成因分开）；另记录 MRRL 计数口径实测（原生搜索不消耗模型请求配额、MRRLS 只对 2xx 增加）与反爬挑战页无真实样本的环境边界；classic 主题无搜索设置页的缺口已在 PR #33 补齐（classic 搜索设置页与引擎诊断，只动前端） |
| [CR-SIDECAR-DSH-SHAPE-2026-12-20.md](CR-SIDECAR-DSH-SHAPE-2026-12-20.md) | Claude 边车接纳 dsh 内置 web 搜索形态：dsh 的 `dsh-web-search-deepseek` 与边车同形但不发 `tool_choice`，识别条件 2 放宽为「显式指向该工具，或缺省且消息条件也命中」，缺省而消息不匹配仍透传（不改成 `unmatched_tool_policy`）；单测先红后绿，dsh 自家 provider 打隔离网关实测 8 条来源、计费日志 0 模型 token 按工具按次计费 |
| [CR-SEARCH-REVIEW-ROUND-2026-12-21.md](CR-SEARCH-REVIEW-ROUND-2026-12-21.md) | PR #32/#33/#34/#41 合并后的补评回合：后端初评 P3 6、前端 P1 1/P2 3/P3 8，修复后复评又各发现 1 条（后端新 P1：`stripQueryEcho` 字节偏移越界 panic，改 rune 切片后通过；前端新 P2：loading+disabled 吞加载态）；最终 P0-P3 清零，含 P3-2 冷却级别、P3-5 组件测试栈、P3-7 首加载合并三处取舍 |
| [CR-THINK-TAG-RELAY-CONVERSION-2026-10-09.md](CR-THINK-TAG-RELAY-CONVERSION-2026-10-09.md) | think 标签在跨协议中继中的转换与外泄控制 |
| [CR-THINK-TAG-BLOCK-THINKING-2026-12-23.md](CR-THINK-TAG-BLOCK-THINKING-2026-12-23.md) | 渠道 222 把整段思考以块级 `<thinking>` 写进 `content` 导致 OpenAI 协议客户端显示原始标签：新增块级标记识别（开头/连续块、正文引用保持可见、未闭合回吐）并接入 OpenAI 流式（含末帧 flush）与非流式路径；单测先红后绿，另用私有网关实例 + 本地上游替身跑通非流式/流式/Claude 入站三条链路的端到端对照（直连含字面标签、经网关全部转入 reasoning 字段）；真实 222 的 A/B 待发布 |
| [CR-RETRY-STATUS-CODES-2026-10-30.md](CR-RETRY-STATUS-CODES-2026-10-30.md) | 402/400 纳入自动重试 |
| [CR-RETRY-RELEASE-AUDIT-2026-11-01.md](CR-RETRY-RELEASE-AUDIT-2026-11-01.md) | 重试链路改造批次的全维度审查（5 个并行只读 agent + 主代理复核）：重试端到端、启动迁移与三库兼容、变更影响面、开发服务运行态、前端双端一致性 |
| [CR-EMPTY-REPLY-218-224-2026-11-02.md](CR-EMPTY-REPLY-218-224-2026-11-02.md) | 渠道 218/224 空回复定位：首帧后立即断流被计为 200 空流；修复 `00a691d22`、`222876349`，生产二进制 `4527d7666` 未含 |
| [CR-TOOL-HISTORY-REPAIR-2026-11-26.md](CR-TOOL-HISTORY-REPAIR-2026-11-26.md) | 渠道级孤儿工具调用历史修复（`repair_tool_history`）：三处执行点覆盖 OpenAI→Chat、Claude→Chat、OpenAI/Claude→Responses；纯函数删除配对、审计入 `logs.other`、修复后重算估算；隔离环境 222/224 副本探针矩阵（S1-S10/S13，开=200/关=400），生产未部署 |
| [CR-RETRY-FINAL-ERROR-AND-TOOL-AUDIT-2026-11-26.md](CR-RETRY-FINAL-ERROR-AND-TOOL-AUDIT-2026-11-26.md) | 重试耗尽后的终态错误选择（400 body 拒绝 > 带 Retry-After 的 429 > 其余 4xx > 最后一次尝试，计费/退款/写流后/usage 已结算/违规扣费路径不变）与上游 4xx 的只读工具历史审计（`logs.other.tool_history_audit`，只记 id 与计数）；含 v2 审查两项收口、重试总时长上限评测；§7 后续项 P2-8：default/classic 登出与 401 汇聚点清空 Playground 会话键；隔离环境副本渠道 233/234 真实验收，生产未部署 |
| [CR-TERMINAL-ERROR-LEDGER-2026-12-24.md](CR-TERMINAL-ERROR-LEDGER-2026-12-24.md) | 关闭发布评审遗留第 5 项（终态错误合成）：协议预检跳过覆盖 `LastError` 后，限额摘要与终态选择改按尝试账本取最后一次真实上游错误；compact 回退触发 400 保留在候选列表；单次真实尝试与纯协议跳过仍返回 503 哨兵；先红后绿 + 两组 `-overlay` 反向验证，未跑全量 controller、未部署 |
| [CR-I18N-DYNAMIC-KEY-GATE-2026-11-27.md](CR-I18N-DYNAMIC-KEY-GATE-2026-11-27.md) | P2-9：web/default i18n 覆盖度门禁扩展——绕过 t( 正则的 labelKey 常量表与 *MESSAGES 表值纳入静态断言（只查 en.json，t 遮蔽按初始化器判定），夹具走 node --test；实测补齐 14 个全语言缺失键；含 P2-8 classic 的 test:node 回归修复（node 直接加载链需显式 .js 扩展名）；label: 形态414/131 只报数不修 |
| [CR-PROTOCOL-PATH-EVALUATION-2026-11-27.md](CR-PROTOCOL-PATH-EVALUATION-2026-11-27.md) | P3-10 纯评估：入站协议由 URL 固定、上游协议由渠道类型固定、选渠不看端点能力；生产 7 天实测 2032 次 `/v1/responses` 在 Anthropic 协议渠道转换失败（该组合 100% 失败、未计费、SkipRetry 不换渠），另列 embeddings/rerank/图像/音频/Gemini 原生入口静态缺口与 rerank `null` body 缺陷；未改码，待立项决定 |
| [CR-SQL-STARTUP-RETRY-VS-PG-RECOVERY-2026-11-27.md](CR-SQL-STARTUP-RETRY-VS-PG-RECOVERY-2026-11-27.md) | P3-11 纯评估：启动重试预算 10 x 2s（仅 transient 连接错误）vs 生产 PG 三次真实崩溃恢复（ready 0.03-1.41s、redo 0-0.25s、回放 0.18-2.61MiB）；当前 WAL 24.7KB/s 下检查点间约 7.1MiB，预算充足；1GB 极端回放需约 46s 超预算但由 restart:always 收敛；并指出生产二进制 4527d7666 尚无该重试、容器环境也未配置该变量 |
| [CR-RESPONSES-PROTOCOL-CAPABILITY-GATE-2026-11-27.md](CR-RESPONSES-PROTOCOL-CAPABILITY-GATE-2026-11-27.md) | F1 修复：Responses 候选预检增加协议能力闸门（原生支持 OR responses-to-chat 桥可用），非原生类型跳过并返回 503 哨兵（SkipRetry、reason `unsupported_responses_protocol`，已登记 isProtocolIncompatibleSkip）；覆盖首跳/重试/selector 三入口，grok-4.6/glm-5.3/全 type14/桥启用四形态测试 + handler 级全链路（type14 零调用）+ 两组反向验证；记录 specific_channel_id 与 OnlyWhenToolBridgeRequired 边界、F4 仍在；生产未部署 |
| [CR-FULL-REVIEW-2026-11-29.md](CR-FULL-REVIEW-2026-11-29.md) | 六路（4 子代理 + 2 个 Codex worker）全维度审查最新源码与隔离环境：构建/静态检查/Go 全量测试/双前端 lint-build-typecheck-node 测试全绿，govulncheck 与生产依赖审计 0 可达漏洞；修复 4 项确认缺陷（Responses 能力表补 13 类 openai adaptor 渠道 + 结构性防漂移用例、6 个 rerank 哨兵、工具审计单条截断、classic 漏清参数开关）；F2 负 retry 索引的 P1 断言经端到端复现推翻并保留回归用例；uid 清理、i18n 跨行漏检、hono/katex 覆盖等确认未改并说明理由。§24-§25 追加 2026-12-03 生产升级与热修复、看板卡片紧凑化、classic 日志保留策略接线与生产清理落地 |
| [CR-RESIDUAL-PROTOCOL-ISSUES-2026-11-28.md](CR-RESIDUAL-PROTOCOL-ISSUES-2026-11-28.md) | F1/F3 交付后的残留复查：探针实测 F1 闸门误伤 ali/perplexity/cloudflare/deepseek/volcengine/xai 六类原生 Responses 渠道（生产仅 type1/14 无现网影响），已修——能力默认表扩入六类并补三组回归用例（六类预检放行、ali/xai getChannel 选渠、Azure/ali compact 同构）；另记录 F2 type14 其它原生端点仍不可用（渠道 215/226/227 承载 embed/rerank/tts/图像模型名）、16 个 adaptor 的 rerank 转换已修（表驱动扩到 19 渠道）、F4/F5 未变 |
| [CR-CHANNEL-THINKING-SIGNATURE-ROUNDTRIP-2026-11-26.md](CR-CHANNEL-THINKING-SIGNATURE-ROUNDTRIP-2026-11-26.md) | thinking 签名在渠道往返中的保留与丢失复核 |
| [CR-REAL-AGENT-PROTOCOL-VERIFY-2026-12-11.md](CR-REAL-AGENT-PROTOCOL-VERIFY-2026-12-11.md) | 真实渠道 + 真实 Agent CLI 的协议转换复验（两模型 × 四协议 × type 1/14） |
| [CR-SCHEMA-ORDERED-PRESERVATION-2026-10-24.md](CR-SCHEMA-ORDERED-PRESERVATION-2026-10-24.md) | JSON Schema 键序丢失问题与修复方案（对齐上游 d0b840e75） |
| [CR-JSON-V2-DECODE-2026-11-06.md](CR-JSON-V2-DECODE-2026-11-06.md) | common 的 Unmarshal/DecodeJson 切到 go-json v2 的接入与语义核对 |
| [CR-RELAY-FAILOVER-KEEPALIVE-2026-12-29.md](CR-RELAY-FAILOVER-KEEPALIVE-2026-12-29.md) | 流式保活心跳与「模型停用」文案两道关掉跨渠道重试的门：判定改按字节核算（只写过心跳仍换渠道、出现真实帧即禁止），停用模型文案按消息文本归入新的 model_unavailable 类做线路级即时冷却；现网 100 条错误日志采样支撑，冷却依赖 channel_health_enabled（现网 false） |
| [CR-RUNTIME-FLAG-RACES-2026-11-26.md](CR-RUNTIME-FLAG-RACES-2026-11-26.md) | 运行期开关与竞态复核（采样当日 dev） |

### 渠道与路由

| 记录 | 内容 |
| --- | --- |
| [CR-CHANNEL-HEALTH-ROUTING-2026-08-25.md](CR-CHANNEL-HEALTH-ROUTING-2026-08-25.md) | 渠道健康与路由治理 |
| [CR-DEV-ROUTING-CONCURRENCY-2026-08-27.md](CR-DEV-ROUTING-CONCURRENCY-2026-08-27.md) | 路由并发 |
| [CR-TASK-ROUTING-504-RECHECK-2026-09-02.md](CR-TASK-ROUTING-504-RECHECK-2026-09-02.md) | 任务路由 504 复核 |
| [CR-CHANNEL-224-REASONING-ECHO-2026-11-25.md](CR-CHANNEL-224-REASONING-ECHO-2026-11-25.md) | 渠道 224 的 `400 The reasoning_content in the thinking mode must be passed back`：直连上游确认触发条件是带 `tool_calls` 的 assistant 消息缺该键（空串合法、null 不合法），生产提交的 Claude→OpenAI 转换不会补；用渠道 param override 的 `set` + `keep_origin` 补齐并实测生效，含缓存命中、流式、三模型与 `/v1/responses` 验证，另记两张 401 截图不属于本机网关的核对结论 |
| [CR-ENCRYPTED-REPLAY-CAPABILITY-OBSERVATION-RETRY-2026-12-08.md](CR-ENCRYPTED-REPLAY-CAPABILITY-OBSERVATION-RETRY-2026-12-08.md) | 加密推理回放能力观测、诊断接口与传输级重试白名单 |
| [CR-CHANNEL-PROMPT-TOKEN-LIMIT-AND-CLASSIC-PARITY-2026-12-09.md](CR-CHANNEL-PROMPT-TOKEN-LIMIT-AND-CLASSIC-PARITY-2026-12-09.md) | 渠道级 max_prompt_tokens 上限与 classic 前端功能补齐 |
| [CR-MIGRATION-LOCK-TIMEOUT-2026-11-26.md](CR-MIGRATION-LOCK-TIMEOUT-2026-11-26.md) | runDBMigration 启动取迁移锁的超时与并发行为 |
| [CR-AI-TOOLS-SEARCH-PHASE-1B-2026-12-18.md](CR-AI-TOOLS-SEARCH-PHASE-1B-2026-12-18.md) | 内置搜索阶段 1b 交付（通道 D、advance_fetch 全量、平台/视频/手册/引擎测试） |

### 计费与价格

| 记录 | 内容 |
| --- | --- |
| [CR-HISTORICAL-PRICING-REPAIR-INDEX.md](CR-HISTORICAL-PRICING-REPAIR-INDEX.md) | 历史价格修正记录索引（2 次） |
| [CR-DEEPSEEK-PRICING-REPAIR-2026-09-11.md](CR-DEEPSEEK-PRICING-REPAIR-2026-09-11.md) | DeepSeek 价格 |
| [CR-GPT-IMAGE-25-PRICING-2026-09-11.md](CR-GPT-IMAGE-25-PRICING-2026-09-11.md) | GPT Image 2.5 价格 |
| [CR-PRICING-UNSET-FALLBACK-GEMMA-2026-09-19.md](CR-PRICING-UNSET-FALLBACK-GEMMA-2026-09-19.md) | 未定价模型兜底与 Gemma |
| [CR-CACHE-STATS-CLOSEOUT-2026-09-07.md](CR-CACHE-STATS-CLOSEOUT-2026-09-07.md) | 缓存统计 |
| [CR-LOG-CACHE-TOKEN-STATS-2026-09-01.md](CR-LOG-CACHE-TOKEN-STATS-2026-09-01.md) | 日志缓存 token 统计 |
| [CR-AUDIT-FIXES-2026-10-21.md](CR-AUDIT-FIXES-2026-10-21.md) | 计费、方言兼容与 OAuth 回调修复：订阅预扣幂等回退在 PG 上真正生效（ON CONFLICT 分派）、tiered 保留聚合 cache creation、订阅超额结算落账、realtime 逐轮定价改用冻结快照、MySQL prefill 部分唯一索引用生成列等价实现、桌面 OAuth 登录 CSRF、前端 format/bun audit/映射丢焦点/OAuth 回调判定 |
| [CR-HISTORICAL-PRICING-REPAIR-2026-08-29.md](CR-HISTORICAL-PRICING-REPAIR-2026-08-29.md) | 正式库历史 type=2 钱包日志按已确认官方价回算 |
| [CR-HISTORICAL-PRICING-REPAIR-2026-09-12.md](CR-HISTORICAL-PRICING-REPAIR-2026-09-12.md) | 正式库历史价格金额复核与 quota_data 聚合修正 |
| [CR-OPENAI-12H-CACHE-EVALUATION-2026-10-24.md](CR-OPENAI-12H-CACHE-EVALUATION-2026-10-24.md) | OpenAI 12 小时 prompt cache 计费支持评估 |
| [CR-CLAUDE-USAGE-CACHE-DEDUPE-2026-12-25.md](CR-CLAUDE-USAGE-CACHE-DEDUPE-2026-12-25.md) | Anthropic 兼容上游把缓存折进 `input_tokens` 又单列 cache 造成缓存段重复计费（实测约 3.4 倍超收，217/205 现网 98.8%/98.5% 命中该形状）：新增渠道声明 `claude_usage_cache_scope`（默认留空不改行为），判重移到上游 usage 入库点使计费、日志、转 OpenAI 与原生 Claude 对客 payload 四条出口同源，OpenRouter 计费分支按「是否已判重」跳过二次扣减，形状检测只举证不改数并落进日志行 `admin_info.claude_usage_cache`；两前端渠道表单补齐入口，35 个新用例 + 十二处反向注入，未 push、未部署、未改生产渠道 |

价格维护的现行口径见 `docs/operations/pricing-maintenance.md`，本目录记录只作为过程证据。

### 前端

| 记录 | 内容 |
| --- | --- |
| [CR-DEFAULT-CLASSIC-PARITY-INDEX.md](CR-DEFAULT-CLASSIC-PARITY-INDEX.md) | Default 与 Classic 对齐记录索引（总览 + 3 个分项） |
| [CR-DEFAULT-LEGACY-CONSOLE-MIGRATION-2026-09-18.md](CR-DEFAULT-LEGACY-CONSOLE-MIGRATION-2026-09-18.md) | 旧控制台路由迁移 |
| [CR-DEFAULT-I18N-SOURCE-SCAN-2026-09-18.md](CR-DEFAULT-I18N-SOURCE-SCAN-2026-09-18.md) | i18n 源码扫描 |
| [CR-I18N-SCANNER-TEMPLATE-LITERALS-2026-09-20.md](CR-I18N-SCANNER-TEMPLATE-LITERALS-2026-09-20.md) | i18n 扫描漏掉模板字面量内的 t() |
| [CR-CLASSIC-RANKINGS-I18N-2026-09-20.md](CR-CLASSIC-RANKINGS-I18N-2026-09-20.md) | Classic 排行榜界面 i18n 键补齐 |
| [CR-DEFAULT-VIEW-OPTIONS-ACTIONS-COLUMN-2026-09-20.md](CR-DEFAULT-VIEW-OPTIONS-ACTIONS-COLUMN-2026-09-20.md) | Default 视图选项暴露行操作列 |
| [CR-DEFAULT-PERSISTED-VISIBILITY-REQUIRED-COLUMN-2026-09-20.md](CR-DEFAULT-PERSISTED-VISIBILITY-REQUIRED-COLUMN-2026-09-20.md) | 隐藏列持久化会永久隐藏必需列 |
| [CR-CHANNELS-BATCH-TOGGLE-DEFAULT-2026-09-20.md](CR-CHANNELS-BATCH-TOGGLE-DEFAULT-2026-09-20.md) | 渠道批量操作开关默认值 |
| [CR-HOME-LOAD-PERF-2026-12-24.md](CR-HOME-LOAD-PERF-2026-12-24.md) | 新旧前端首页加载性能优化：首屏请求路径（首页内容不阻塞首帧、根路由不 await setup、公告不重复请求、首屏 /api/status 合并为一次）与语言包按需加载（classic 首屏关键 JS gz 1,851,919→1,010,091、入口 975,995→134,167；default 入口不再打包 5 个非兜底语言包）；两前端门禁与构建、反向验证、隔离环境真实浏览器验收；复核轮修掉完成初始化后被旧 status 缓存弹回 /setup 的重定向循环与 classic 带地区后缀不预取语言包，并更正一次把 HEAD 探测当成「容器不压缩静态资源」的误判；classic 切语言回弹为既有行为 |
| [CR-DEFAULT-CLASSIC-FULL-PARITY-2026-09-20.md](CR-DEFAULT-CLASSIC-FULL-PARITY-2026-09-20.md) | Classic 与 Default 前端完整功能复核 |
| [CR-DEFAULT-CLASSIC-PARITY-COLUMN-ORDER-2026-09-19.md](CR-DEFAULT-CLASSIC-PARITY-COLUMN-ORDER-2026-09-19.md) | 前端 parity：用量日志列顺序 |
| [CR-DEFAULT-CLASSIC-PARITY-MODEL-TEST-RUNTIME-2026-09-19.md](CR-DEFAULT-CLASSIC-PARITY-MODEL-TEST-RUNTIME-2026-09-19.md) | 前端 parity：模型测试运行期配置 |
| [CR-DEFAULT-CLASSIC-PARITY-PLAYGROUND-2026-09-19.md](CR-DEFAULT-CLASSIC-PARITY-PLAYGROUND-2026-09-19.md) | 前端 parity：Playground |

### 部署与运维

| 记录 | 内容 |
| --- | --- |
| [CR-CI-GATES-GREEN-2026-11-12.md](CR-CI-GATES-GREEN-2026-11-12.md) | Repo Gates 首次运行的三个失败与 secret scanning 告警收口：只读守卫改为逐次读取开关、Go 工具链钉到 1.27.4（GO-2026-6859）、relaykit 锚点在 CI 的取回步骤、额度覆盖用例断言对齐其不变量 |
| [CR-SHUFFLE-LEAK-AND-CI-COVERAGE-2026-11-13.md](CR-SHUFFLE-LEAK-AND-CI-COVERAGE-2026-11-13.md) | 前一晚入库的会话世代用例把共享 `model.DB` 换成私有库、阶梯计费 cleanup 覆盖整张映射，导致 `-shuffle` 下 model 119 个、setting 全失败而 CI 全绿；relay/channel 的 doRequest 用例依赖他人初始化 client；修复后 model seed 1..31、setting 1..30、全量 `-shuffle=1` 全通过；repo-gates 新增固定 seed 的 shuffle job，tauri-build 补 dev 触发并执行全部三个 Rust 测试目标 |
| [CR-MULTIDIM-AUDIT-2026-11-13.md](CR-MULTIDIM-AUDIT-2026-11-13.md) | 5 个本地只读子代理 + 6 个 Orca Codex worker 的全维度审查：主代理逐条复核后修复支付回调先确认成功、阶梯计费负数用量、存量 SQLite 迁移失败、部分更新覆盖、Gemini 流式审核拒绝误判、Baidu/Zhipu 显式 top_p:0、迁移锁跳过、NAT64 SSRF、用户缓存残缺哈希、Rust 库测试缺口等 11 个原子项；另记录复核后未修项与验证边界 |
| [CR-MULTI-AGENT-REVIEW-2026-11-14.md](CR-MULTI-AGENT-REVIEW-2026-11-14.md) | 2 个本地只读子代理 + 7 个 Orca Codex worker 的全维度审查：主代理逐条复核后修复中继正文前缀判定、Opus 4.7 adaptive、cache_control 透传、Gemini 多候选工具身份、QuotaRound 饱和、订阅补充预扣回滚退款、验证码重放与绑定并发、跨源重定向凭据、用户缓存世代缺失、price_amount 迁移失败、logs 补列建索引、冗余索引、隔离环境资源上限；记录复核推翻的 9 条与未修的 10 项边界 |
| [CR-REMAINING-ITEMS-2026-11-14.md](CR-REMAINING-ITEMS-2026-11-14.md) | 上一轮记录的三项收口：classic 套餐总额度两位小数往返丢精度（未修改时提交原始额度，含反向验证）、quota_data 唯一索引改 PostgreSQL 并发创建并对 INVALID 残留重建（真实 PG 15 一次性库验证）、repo-gates 新增受限范围的 `-race` job；另复核推翻「任务日志额度与扣费分叉」「usage 重算漏控制后缀」两条只读结论 |
| [CR-MACOS-DOCKER-TUN-HARDENING-2026-08-23.md](CR-MACOS-DOCKER-TUN-HARDENING-2026-08-23.md) | macOS Docker TUN 加固 |
| [CR-PROD-ANOMALY-RECHECK-2026-12-23.md](CR-PROD-ANOMALY-RECHECK-2026-12-23.md) | 正式服务异常只读复核：114/189/213 的 Codex 动态头 `pass_headers` 缓解已生效（503 签名 20 小时归零）、渠道 114 `prune_objects` 判定保留（三个模型均有其他启用渠道承接）、12:00 第二次数据库停顿定因为宿主机 swap 耗尽（load 736、swap 余 334M，PG 仅 29/100 连接），28 笔结算失败逐笔对账为少收 ＄0.134974 且全在本人账号，裁决不写库补账；列出发布待授权、日志窗口仅 12 小时、生产弱口令与本轮一次凭据外显输出的轮换建议 |
| [CR-CI-GATE-HYGIENE-2026-12-25.md](CR-CI-GATE-HYGIENE-2026-12-25.md) | 远端仓库门禁与依赖卫生实测：PR Check 自 12-14 起 41/41 startup_failure（最后成功 07-09，无日志）且带 `close-pr: true` 与写权限，已拆成仓内 `baseline` 门禁 + anti-slop 观察位；Dependabot 两个前端误配 `npm`（仓里只有 `bun.lock`）改 `bun`；CodeQL 6 条未关告警（5 条是 testdata 里的 SERP 夹具、1 条 `make` 容量溢出已夹紧）；`.gitignore` 裸 `plans` 吞掉 6 份实施计划已修并入库；dev 领先 origin/dev 49 提交、6 个 Dependabot PR 待处理、main/dev 分叉判定为 main 落后；列 branch protection、告警关闭、PR Check 根因、推送发布、生产凭据等人工项 |

### 安全与认证

| 记录 | 内容 |
| --- | --- |
| [CR-AUTH-SESSION-AND-CACHE-HARDENING-2026-11-11.md](CR-AUTH-SESSION-AND-CACHE-HARDENING-2026-11-11.md) | 会话签发端点补 `no-store`、会话世代缓存只增不减；三项已知风险裁决 |
| [CR-SSRF-OLLAMA-RECHECK-2026-09-09.md](CR-SSRF-OLLAMA-RECHECK-2026-09-09.md) | SSRF 复核 |
| [CR-MODEL-RATE-LIMIT-ATOMIC-2026-11-26.md](CR-MODEL-RATE-LIMIT-ATOMIC-2026-11-26.md) | 模型限流「仅成功请求」配额的原子性与回退复核 |

### 发布记录

| 记录 | 内容 |
| --- | --- |
| [CR-PROD-UPGRADE-V1.3.0-2026-12-19.md](CR-PROD-UPGRADE-V1.3.0-2026-12-19.md) | 正式环境从 v1.2.1 升级到 v1.3.0：门禁 A-F 证据、427MB 逻辑备份与逐表行数对账、Time Machine 参数化报告、升级后探针与错误分类 |
| [CR-RELEASE-REVIEW-2026-12-15.md](CR-RELEASE-REVIEW-2026-12-15.md) | v1.2.1 发布、dev 合回 main、隔离环境全维度评审与正式环境从 v1.1.0 升级到 v1.2.1 的证据与回滚口径 |
| [CR-MYGO-DESKTOP-VALIDATION-2026-12-15.md](CR-MYGO-DESKTOP-VALIDATION-2026-12-15.md) | MyGo 壳层 Task 10-14/16：服务管理、崩溃日志、更新器与看门狗；Linux/macOS 真机验证、CI 工作流与 Windows 待验证边界 |
| [CR-BACKLOG-CLOSURE-2026-12-16.md](CR-BACKLOG-CLOSURE-2026-12-16.md) | 依赖更新、仓库告警面板、CodeQL 收口与桌面发布（Windows 真机除外） |

### 归档记录

2026-07 及更早的记录在 [`archive/`](archive/)。内容保留，仅路径变更。按主题查：

| 主题 | 归档记录 |
| --- | --- |
| 接手与版本 | `CR-DEPLOY-BUILD-TRACEABILITY-2026-05-01`、`CR-PROD-UPGRADE-READINESS-2026-07-08` |
| 隔离环境验证 | `CR-DEV-ISOLATED-VERIFY-2026-05-07`、`CR-DEV-ISOLATED-VERIFY-2026-05-11`、`CR-UPSTREAM-UI-INTAKE-PHASE-1-2026-05-11` |
| 协议与中继 | `CR-PROTOCOL-CONVERSION-CUSTOM-TOOLS-2026-05-13`、`CR-RESPONSES-ROUTING-OBSERVABILITY-2026-07-24` |
| 渠道与路由 | `CR-GPT56-TERRA-REAL-CHANNEL-GATE-2026-07-23` |
| 部署与运维 | `CR-MACOS-DOCKER-TUN-LAN-2026-05-22`、`CR-STORAGE-ACCELERATION-2026-06-12` |
| 安全与认证 | `CR-MAIN-PAYMENT-SECURITY-GAP-2026-04-19`、`CR-HEADER-PROFILE-STRATEGY-2026-04-21`、`CR-DESKTOP-OAUTH-HANDOFF-STORE-2026-04-17` |
| 发布记录 | `CR-GPT56-RESPONSES-PROD-UPGRADE-2026-07-12` |
| 2026-10 修复轮次（2026-11-14 移入） | `CR-LOGIN-2FA-GATE-2026-10-09`、`CR-CODE-CRASH-RESILIENCE-2026-10-17`、`CR-DEEPSEEK-THINKING-ECHO-2026-10-21`、`CR-FULL-ASSESSMENT-CLOSEOUT-2026-10-25`、`CR-AUDIT-FIX-ROUND-2026-10-27`、`CR-AUDIT-FIX-ROUND-2026-10-29`、`CR-AUDIT-FIX-ROUND-2026-10-30-2`、`CR-RETRY-HARDENING-2026-10-31` |

archive 目录共有 84 份记录。上表只列出按主题归并的入口；2026-11-14 的归档按
「不再被任何现行文档引用」判定：13 份中的 8 份移入归档，另 5 份 11 月记录补进上方索引。
完整清单直接查 `archive/` 目录。

## 新增记录

写入前确认：

- 文件名符合 `CR-<主题>-<YYYY-MM-DD>.md`，主题用大写英文与连字符。
- 正文包含采样时间、范围、验证命令与退出码、未覆盖边界。
- 只记录本轮实际运行过的命令与读到的输出；未验证的内容标注为未覆盖。
- 文档间用相对路径互链；归档目录内引用根目录文件需加一层 `../`。
