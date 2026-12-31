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
| [CR-RELAYKIT-MIGRATION-DESIGN-2026-09-30.md](CR-RELAYKIT-MIGRATION-DESIGN-2026-09-30.md) | 协议转换层收敛到上游 relaykit 的设计与十一轮对抗审查；确认上游已完成同一迁移（172 宿主文件 import `relaykit/types`、类型别名做到零调用点变更、`toolconv/` 覆盖 10 种 hosted 工具）；撤回"按客户端意图门控 reasoning 暴露"；记录 15 条主代理自身被推翻的错误断言（含存活四稿的"`dac55f0f` 非共同祖先"）；设计文档在 `docs/superpowers/specs/2026-09-30-relaykit-migration-design.md`，未改生产代码 |
| [CR-RELAYKIT-STAGE0-2026-12-17.md](CR-RELAYKIT-STAGE0-2026-12-17.md) | relaykit 迁移阶段 0 验收：upstream unshallow（合并基 `dac55f0f` 恢复）、`repo-gates.yml` 已在 `pull_request` 上跑 `go-test-all.sh -count=1` 与固定 seed shuffle、`responses_tool_names.go` 及两个测试已跟踪；本机 `go build`/`go vet`/五包基线/全量 89 包退出码 0，47 个三库用例因 DSN 未设置跳过；纠正设计文档第 9 节「无 workflow 跑 go test」「缺 make test」的过时描述 |
| [CR-RELAYKIT-STAGE1-2026-12-17.md](CR-RELAYKIT-STAGE1-2026-12-17.md) | relaykit 迁移阶段 1 验收：按钉点 `789c97019` 引入 relaykit 独立 module（根 `go.mod` require+replace）、`types` 拆分为 6 迁 4 留、4 个本地专有 `ErrorCode` 与 2 个判定函数按 12.2 迁入 `relaykit/types`、宿主 269 个文件按符号改写 import（259 纯迁出、10 拆双 import）、`constant` 两文件别名转发、kitutil 补加强版脱敏与 `UnmarshalWithNumber`、`common` 转发脱敏与 codec 接线、`main.go` 接 kitutil 日志/Debug；两 module `GOWORK=off` 构建与测试退出码 0（宿主 70 ok、relaykit 10 ok），边界门禁反向验证以断言方式变红；新建 `relaykit/VERSION` 与 `relaykit/LOCAL_PATCHES.md`（15 行清单 + A1–A6 + DeepSeek 例外） |
| [CR-RELAYKIT-STAGE2-2026-12-17.md](CR-RELAYKIT-STAGE2-2026-12-17.md) | relaykit 迁移阶段 2 验收：dto 协议面整体迁入 `relaykit/dto`（本地为钉点的符号超集：类型 156→195、函数 142→295、常量 79→185，钉点独有均为 0；148 个共有结构体缺字段 0 个）、宿主 `dto` 收缩为 6 个文件 + `dto/request.go`、宿主 438 个 dto import 改写（422 指 kit、16 只用 hostdto、28 双 import）、`Tool.InputSchema` 保序例外连带 relayconvert 两处签名、`IncludeThoughts` 采用 `*bool` 致宿主 7 处改 `GetPointer`、`client_metadata` 类型化；dto-compat 口径有意重录为「门禁口径冻结在合并前快照 + 分叉口径看本地 kit」（计数不变）；两 module build/vet/test 退出码 0（宿主 70 ok、relaykit 10 ok）、`TestGolden` 8 子快照 PASS、四个门禁脚本退出码 0、`gofmt -l` 529 个 .go 干净；新增渠道类型码一致性用例并反向验证 |
| [CR-RELAYKIT-STAGE3-2026-12-17.md](CR-RELAYKIT-STAGE3-2026-12-17.md) | relaykit 迁移阶段 3 验收：宿主 `RelayInfo` 实现 `convmeta.Meta`（钉点接口 15 个方法，减去宿主已有的 `AppendRequestConversion`/`GetEstimatePromptTokens` 后新增 13 个，含 `HasChannelMeta`；编译期断言 `var _ convmeta.Meta = (*RelayInfo)(nil)` 通过）、`ClaudeConvertInfo` 改为 `convmeta` 别名且 `LastMessageType*` 四常量改别名、新增 `ReasoningConversion` 与 `convOptions` 两字段、`InitChannelMeta` 补 `info.convOptions = nil` 使换渠道重试后快照重建、`service/convert.go` 22 处工具调用状态字段引用改写到 `convmeta.ClaudeStreamToolCall`（键仍是 Claude 块索引，编排方式不变）；与上游两处刻意差异（`PreserveEffortTail` 未接线、`InitChannelMeta` 不照抄重算推理字段）；宿主 build/vet/test 退出码 0（70 个包 ok）、`TestGolden` 8 子快照 PASS、relaykit build/test 退出码 0（10 个包 ok）；新增 4 个用例并对「换渠道后快照必须重建」做反向验证 |
| [CR-RELAYKIT-STAGE4-BATCH2-2026-12-18.md](CR-RELAYKIT-STAGE4-BATCH2-2026-12-18.md) | relaykit 迁移阶段 4 批 2 验收（第 1/2/5/10/12/13/15/16/18 项的 C1/C2/C5/C6/C7/C8、第 9/17 项宿主前置归一、填充器 A1–A6 与换装）：`service/convert.go` 5 facade 一行转发、请求包装与 MediaResolver 注册、通道级 4 facade 与流式 per-attempt 状态机、`Normalize*` 10 个生产调用点前置、`ApplyReasoningModelSuffix`/`ApplyClaudeThinkingModel` 接线；切换后逐测试收口暴露并落地 relaykit 本地补丁 P-4.6–P-4.19（nil 守卫、signature_delta、reasoning→thought、同 chunk 多 delta、text+tool_use 并存、DeepSeek 空 reasoning、think 标签拆分、flush+penalty、tool_result 媒体延后、nil tool input、role 白名单、工具解析报错、首帧 usage 不预填）与第三个 convmeta 钩子 `ExtractThinkTaggedHistory`（设计稿 2 钩子→实际 3，宿主门控 `HasDeepSeekModelName`）；宿主 `GOWORK=off go test ./... -count=1` exit 0（70 个包 ok）、relaykit 10 个包 ok、5 个门禁 exit 0；6 个 golden 快照逐事件核对仅 `billing_usage` 新增字段与 gemini 流式事件框 6→5 两类差异后重录；批 3 遗留 9.2.4/9.2.5 的 21+ 裁定点与 9.1/9.2.2 其余条目 |
| [CR-RELAYKIT-STAGE4-BATCH3-2026-12-18.md](CR-RELAYKIT-STAGE4-BATCH3-2026-12-18.md) | relaykit 阶段 4 批 3 严格语义裁定：第 6 项 34 个裁定点、第 17 项 a–e、第 18 项双向请求；Claude 响应前置校验、Gemini 历史归一与媒体映射、usage 即时下发及累积工具参数校验；relaykit 补丁 P-4.20–P-4.28，D3 例外单列，真实渠道尚未验证 |
| [CR-RELAYKIT-STAGE5-2026-12-18.md](CR-RELAYKIT-STAGE5-2026-12-18.md) | relaykit 阶段 5 核验：`matchAnyRegex` 空模式语义在代码注释与 WebUI 设计文档落定（空正则匹配全部非空模型），reasoning 暴露门控在索引分配之前（代码位置 + 两个方向快照 + 门控用例） |
| [CR-RELAYKIT-STAGE6-2026-12-18.md](CR-RELAYKIT-STAGE6-2026-12-18.md) | relaykit 阶段 6 收口：删除 `RequestOpenAI2ClaudeMessage` 与 `CovertOpenAI2Gemini` 旧主体（7 个真删名 Go 零命中、4 个 facade 一行转发），语义回迁 relaykit 补丁 P-4.29–P-4.33（n/stop/role/tool_calls 严格校验、thinking 历史回传与 DeepSeek 空 thinking、toolconv Claude 挂载的 schema 严格校验与 Chat 来源 tool_choice 报错、response_format/web_search_options 映射），29 处旧调用改指生产入口，DeepSeek 门控快照并入 relaykit golden；两 module 全量测试与 5 个门禁退出码 0，9 项故障注入均变红；同日补审 Gemini 方向语义并对齐旧基线（P-4.34–P-4.38：Chat 来源不透明 tool_choice 报错、thinking_budget 派生 include_thoughts、非正数 max tokens 不下发、system 多段换行连接、tool 结果 null 兜底），删除两处阶段 6 遗留死代码；同日 Claude 方向与测试有效性两路复评收口（P-4.39 挂载侧 search_context_size→max_uses、P-4.40 宿主媒体解析恢复 gin 上下文；补齐 P-4.29 严格分支与生产形态测试、宿主 schema 用例改生产解码形态并更正反向验证记录）；真实渠道与捕获阶段验收见 CR-RELAYKIT-STAGE6-REALCHANNEL-2026-12-19.md |
| [CR-RELAYKIT-STAGE6-REALCHANNEL-2026-12-19.md](CR-RELAYKIT-STAGE6-REALCHANNEL-2026-12-19.md) | relaykit 阶段 6 真实渠道验收：独立 `relaykit-verify` 栈（3002/5434/6381，验收后已 down 并删数据目录）跑 9aff3af52 镜像；修掉镜像构建缺口（`go mod download` 前未复制 `relaykit/go.mod`，Dockerfile/Dockerfile.dev 补齐，dockerfile-contract 19/19）；捕获阶段 17/17 断言通过（Claude C1–C7、Gemini G1–G5）；真实 type-14 上游 DeepSeek Anthropic 端点 11 例接受性通过（strict/tool_choice/none/指定函数、web_search_options、output_config.format 结构化输出、无签名 thinking 与空 thinking 历史、thinking+tool 混合、流式、failover 248→249→251→252）；P-4.40 磁盘缓存线上观测（`file-*.tmp` 请求期间出现、请求结束清零）；§八按「映射模型 id」补做两方向真实方言端点：tokenrouter anthropic 全 403 无 free 变体、magpie 的 opencode-zen 401 / devin 模型下架 / workbuddy-ai 429 均无资源，改用 `qoder/ultimate` 映射后 Chat→Claude 11 例与 Chat→Gemini 10 例全部 200（响应 `model` 回显映射值，含 type 14 与 type 24 两条 relay 路径；magpie 为第三方方言实现，官方 API 语义仍未验）；§九入站协议矩阵补全：Claude/Gemini/Responses/Chat 四种入站 × 三种上游方言共 25 例，23 例 200（跨协议转换后响应仍还原入站方言），F6 Gemini→Claude 渠道与 F7 Responses→非原生渠道按宿主能力闸门 503 拒绝；保留项：官方 Claude/Gemini 端点 200 验收、248/249/251 三个渠道 502 `unexpected EOF` |
| [CR-RELAYKIT-MERGE-READINESS-2026-12-19.md](CR-RELAYKIT-MERGE-READINESS-2026-12-19.md) | relaykit 迁移分支与最新 dev 的合并就绪核验：dev 已领先基线 39 提交（`af77e5800`），与分支重叠 7 文件、dev 未触碰 `relaykit/`、分支未触碰 `web/`；`merge-tree` 预检无冲突，实际合并 `fe5e6a27f`；**文本可合并但编译失败**——dev 期间新增的 6 个文件（`service/search_billing.go`、`relay/claude_search_sidecar.go` 及其 4 个测试）仍 import 迁移前的宿主 `types`/`dto` 布局，按迁移口径改指 `relaykit/types`、`relaykit/dto`（`e19651dd6`）；合并后 build/vet exit 0、宿主 71 包 ok、relaykit 11 包 ok、5 门禁与 Dockerfile 契约 exit 0、gofmt 干净、LOCAL_PATCHES 计数复现（采样时点新增 52／改动 34；后随 P-4.41 刷新为 56／45）；测过的树与交付树哈希一致 `a89c05f0f`；核验后 dev 被并行会话持续推进（含把 spec 提交改写导致单文档冲突，取 dev 版本以 `354b2ebaa` 解决），先后以 `a530a6da6`、`d6f6ea5a9`、`15e98c324`、`354b2ebaa` 四次纯文档合并追平，采样时 `dev` 与 `origin/dev` 是 HEAD 祖先且 `merge-tree` exit 0（提 PR 前需再预检）；§六 三库语义用例补验：一次性 MySQL 8.4 / PostgreSQL 15 / Redis 7 上 `common`+`model`+`controller` 带 DSN 全量 PASS 2044 / SKIP 0（无 DSN 对照 SKIP 53：model 47、common 4、controller 2），全仓带 DSN 71 包 ok；未 push、未合并、未发布 |
| [CR-RELAYKIT-FULL-REVIEW-2026-12-19.md](CR-RELAYKIT-FULL-REVIEW-2026-12-19.md) | relaykit 迁移全维度全场景循环评审第 1 轮：覆盖代码、文档、台账、门禁、测试环境（`relaykit-review` 栈按 HEAD 重建，容器 `--build-info` 与 `git rev-parse HEAD` 一致）；P0 0、P1 4（全修）、P2 16（11 修 / 4 裁定 / 1 阻塞）、P3 14（7 修 / 1 裁定 / 6 待办）；处置提交 `3ade99c19`、`d3078b5d1`、`fd9007f14`、`4c8c34a3e`、`662004f81`、`3f62439f2`；含 4 条裁定与 BLK-1/BLK-2 两条阻塞项。第 2 轮（§11）P0/P1 定向猎取：3 路只读评审（G1 oai_responses / G2 service 响应方向 / G3 middleware·controller），先证可达性再定严重度；可达 P0 0、P1 0，G1 的 6 条全在本分支不接线的 Responses 转换面（裁定保留、随阶段 7 重钉带入），G2 原判的 1 条 P1 降为 P2 行为变更（阶段 4 批 2 已裁定采用上游终态），本轮落地 2 处：严格层值形态 fail-closed（`service/response_converter.go`）+ Gemini 流式帧位回归测试（含反变异验证）；G3 的 4 条属 dev 既有代码、本分支不改；BLK-1 已由 `af4bccd5a` 解决 |；第 3–8 轮见同文件 §12–§16：第 3 轮补前端面/CI 面/测试环境证据（R3-1~R3-8 全修）、第 4 轮独立复评 F-1~F-5（复制渠道校验 `d2c4d93bb`、gemini 黑名单 `af8b1fe2c`）、第 5 轮 R5-1 黑名单命名空间分叉（P2，`6837e90f3` 改为完整名+裸名两形式匹配）、第 6–8 轮 12 条 P3 全清；台账见 `HANDOFF-RELAYKIT-MIGRATION-2026-12-31.md` §5
| [HANDOFF-RELAYKIT-MIGRATION-2026-12-31.md](HANDOFF-RELAYKIT-MIGRATION-2026-12-31.md) | relaykit 迁移分支的交接文档（面向主 Agent）：分支与环境坐标、开发内容净面、按轮次归属的提交链、第 1–8 轮评审台账（范围提交号与逐级计数）、关键不变量、可复跑的验证与门禁命令、测试环境复建配方与已踩坑、2026-12-31 的 dev 现实核对（`91 88`、`merge-tree` exit 1、9 个冲突文件、38 个 import 宿主 types/dto 的 dev 改动文件）、下一步与需用户拍板的决策点、查阅指引 |
| [CR-AI-TOOLS-SEARCH-PLAN-2026-10-10.md](CR-AI-TOOLS-SEARCH-PLAN-2026-10-10.md) | Claude Code / Codex / Kimi / Grok / omp / dsh 内置联网搜索支持的调研与核实；4 路并行只读调研 + 主代理逐条独立复现，对交接单与前序初稿给出 10 条修正（C1-C10），含"上游 `/v1/alpha/search` 是纯渠道透传而非自带搜索后端"与"dsh 326 个断链成立"；交付 `docs/architecture/ai-tools-search-support-plan-v2.md`，未改生产代码 |
| [CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-10-10.md](CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-10-10.md) | 对内置搜索规划 v2 的 6 路并行只读审计（代码事实/协议契约/集成/计费/安全/一致性）+ 主代理逐条独立复现；确认 Codex `/v1/alpha/search` 的 `commands` 为按命令名索引的对象（非 `[{type,query}]`）、Kimi 请求体仅 `{text_query}`、边车旁路与 relay 预扣费/BillingSession 冲突、额度不足应 403 非 402 等；推翻 3 条子代理结论（含最高严重度那条）；发现的错误已就地修入规划文档，未改生产代码 |
| [CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-12-16.md](CR-AI-TOOLS-SEARCH-PLAN-REVIEW-2026-12-16.md) | 对内置搜索规划 v2 的 2026-12-16 复核（3 Orca Codex + 4 只读子代理，主代理逐条读源码复现）：推翻并修正 3 条 P0（边车拦截点在 `addUsedChannel` 之后、结算漏消费日志与 used_quota、通道 A 无会话结算缺余额守卫与订阅源）、5 条 P1（边车 502 触发渠道重试、价格键可后删静默免费、SSRF 开关 fail-open、userinfo 与错误体回显无测试、基线与生产事实过期）、15 条 P2（42 处行号漂移、Kimi `search_mode`、NoRoute 301、客户端版本等）与 4 条 P3（dsh 316、索引、omp 归类、初稿标记等）；方案重写为 v2.1（2026-12-17 修订），随后第 2 轮 7 项、第 3 轮 R17-R23、v2.3 全量移植（M1-M16，含显式引擎白名单）、第 4 轮全量移植后循环复评与第 5/6 轮 v2.4（M17 Magpie 选择性吸收，29 个后端）已并入同一 CR；修正次数/额度混用、计价快照、部分提交对账、重定向与管理限流口径、ProviderError 传递与冷却；交接单同步；未改生产代码 |
| [CR-DSH-UNION-SEARCH-RESEARCH-2026-12-17.md](CR-DSH-UNION-SEARCH-RESEARCH-2026-12-17.md) | dsh 聚合搜索插件 dsh-union-search v0.11.0（MIT，28 引擎）与同类插件 guotree/magpie-websearch v0.7.3（MIT，21 通道，§8）调研与本机实测：Bing/DDG HTML 被反爬、Tavily/Firecrawl/AnySearch/Exa/Keenable/Parallel 免 key 端点可用；v2.2 多后端设计，随后按用户要求全量移植（§7）：全部 28 引擎、auto/multi、缓存、snippet 清洗、SearXNG 三态、平台/视频搜索、advance_fetch 全量、手册与管理端引擎测试、通道 D 原生 `/v1/search*`；方案升级 v2.3；§8 对照 Magpie 后按 v2.4 M17 选择性吸收 Perplexity 独立 Search API、Kimi 国际站、TinyFish 与搜索请求防护，后端增至 29 个 |
| [CR-AI-TOOLS-SEARCH-PHASE-2-3-2026-12-18.md](CR-AI-TOOLS-SEARCH-PHASE-2-3-2026-12-18.md) | 内置搜索阶段 2/3 交付（通道 A Kimi/Codex/CCR 端点、通道 B Claude 边车仿真、流式 `web_search_requests` 计数）与阶段 4 web/default 搜索设置页/引擎诊断/浏览器端到端实测 |
| [CR-AI-TOOLS-SEARCH-PHASE-5-2026-12-18.md](CR-AI-TOOLS-SEARCH-PHASE-5-2026-12-18.md) | 内置搜索阶段 5：付费 15 与模型内置 4 搜索后端适配器（含 Perplexity 独立 Search API、TinyFish 双档、模型内置 EXPLICIT_ONLY 只取 citations）、既有 6 适配器 `credential_env` 修复、29 个 id 全部注册、运维文档与契约测试 |
| [CR-THINK-TAG-RELAY-CONVERSION-2026-10-09.md](CR-THINK-TAG-RELAY-CONVERSION-2026-10-09.md) | think 标签在跨协议中继中的转换与外泄控制 |
| [CR-RETRY-STATUS-CODES-2026-10-30.md](CR-RETRY-STATUS-CODES-2026-10-30.md) | 402/400 纳入自动重试 |
| [CR-RETRY-RELEASE-AUDIT-2026-11-01.md](CR-RETRY-RELEASE-AUDIT-2026-11-01.md) | 重试链路改造批次的全维度审查（5 个并行只读 agent + 主代理复核）：重试端到端、启动迁移与三库兼容、变更影响面、开发服务运行态、前端双端一致性 |
| [CR-EMPTY-REPLY-218-224-2026-11-02.md](CR-EMPTY-REPLY-218-224-2026-11-02.md) | 渠道 218/224 空回复定位：首帧后立即断流被计为 200 空流；修复 `00a691d22`、`222876349`，生产二进制 `4527d7666` 未含 |
| [CR-TOOL-HISTORY-REPAIR-2026-11-26.md](CR-TOOL-HISTORY-REPAIR-2026-11-26.md) | 渠道级孤儿工具调用历史修复（`repair_tool_history`）：三处执行点覆盖 OpenAI→Chat、Claude→Chat、OpenAI/Claude→Responses；纯函数删除配对、审计入 `logs.other`、修复后重算估算；隔离环境 222/224 副本探针矩阵（S1-S10/S13，开=200/关=400），生产未部署 |
| [CR-RETRY-FINAL-ERROR-AND-TOOL-AUDIT-2026-11-26.md](CR-RETRY-FINAL-ERROR-AND-TOOL-AUDIT-2026-11-26.md) | 重试耗尽后的终态错误选择（400 body 拒绝 > 带 Retry-After 的 429 > 其余 4xx > 最后一次尝试，计费/退款/写流后/usage 已结算/违规扣费路径不变）与上游 4xx 的只读工具历史审计（`logs.other.tool_history_audit`，只记 id 与计数）；含 v2 审查两项收口、重试总时长上限评测；§7 后续项 P2-8：default/classic 登出与 401 汇聚点清空 Playground 会话键；隔离环境副本渠道 233/234 真实验收，生产未部署 |
| [CR-I18N-DYNAMIC-KEY-GATE-2026-11-27.md](CR-I18N-DYNAMIC-KEY-GATE-2026-11-27.md) | P2-9：web/default i18n 覆盖度门禁扩展——绕过 t( 正则的 labelKey 常量表与 *MESSAGES 表值纳入静态断言（只查 en.json，t 遮蔽按初始化器判定），夹具走 node --test；实测补齐 14 个全语言缺失键；含 P2-8 classic 的 test:node 回归修复（node 直接加载链需显式 .js 扩展名）；label: 形态414/131 只报数不修 |
| [CR-PROTOCOL-PATH-EVALUATION-2026-11-27.md](CR-PROTOCOL-PATH-EVALUATION-2026-11-27.md) | P3-10 纯评估：入站协议由 URL 固定、上游协议由渠道类型固定、选渠不看端点能力；生产 7 天实测 2032 次 `/v1/responses` 在 Anthropic 协议渠道转换失败（该组合 100% 失败、未计费、SkipRetry 不换渠），另列 embeddings/rerank/图像/音频/Gemini 原生入口静态缺口与 rerank `null` body 缺陷；未改码，待立项决定 |
| [CR-SQL-STARTUP-RETRY-VS-PG-RECOVERY-2026-11-27.md](CR-SQL-STARTUP-RETRY-VS-PG-RECOVERY-2026-11-27.md) | P3-11 纯评估：启动重试预算 10 x 2s（仅 transient 连接错误）vs 生产 PG 三次真实崩溃恢复（ready 0.03-1.41s、redo 0-0.25s、回放 0.18-2.61MiB）；当前 WAL 24.7KB/s 下检查点间约 7.1MiB，预算充足；1GB 极端回放需约 46s 超预算但由 restart:always 收敛；并指出生产二进制 4527d7666 尚无该重试、容器环境也未配置该变量 |
| [CR-RESPONSES-PROTOCOL-CAPABILITY-GATE-2026-11-27.md](CR-RESPONSES-PROTOCOL-CAPABILITY-GATE-2026-11-27.md) | F1 修复：Responses 候选预检增加协议能力闸门（原生支持 OR responses-to-chat 桥可用），非原生类型跳过并返回 503 哨兵（SkipRetry、reason `unsupported_responses_protocol`，已登记 isProtocolIncompatibleSkip）；覆盖首跳/重试/selector 三入口，grok-4.6/glm-5.3/全 type14/桥启用四形态测试 + handler 级全链路（type14 零调用）+ 两组反向验证；记录 specific_channel_id 与 OnlyWhenToolBridgeRequired 边界、F4 仍在；生产未部署 |
| [CR-FULL-REVIEW-2026-11-29.md](CR-FULL-REVIEW-2026-11-29.md) | 六路（4 子代理 + 2 个 Codex worker）全维度审查最新源码与隔离环境：构建/静态检查/Go 全量测试/双前端 lint-build-typecheck-node 测试全绿，govulncheck 与生产依赖审计 0 可达漏洞；修复 4 项确认缺陷（Responses 能力表补 13 类 openai adaptor 渠道 + 结构性防漂移用例、6 个 rerank 哨兵、工具审计单条截断、classic 漏清参数开关）；F2 负 retry 索引的 P1 断言经端到端复现推翻并保留回归用例；uid 清理、i18n 跨行漏检、hono/katex 覆盖等确认未改并说明理由。§24-§25 追加 2026-12-03 生产升级与热修复、看板卡片紧凑化、classic 日志保留策略接线与生产清理落地 |
| [CR-RESIDUAL-PROTOCOL-ISSUES-2026-11-28.md](CR-RESIDUAL-PROTOCOL-ISSUES-2026-11-28.md) | F1/F3 交付后的残留复查：探针实测 F1 闸门误伤 ali/perplexity/cloudflare/deepseek/volcengine/xai 六类原生 Responses 渠道（生产仅 type1/14 无现网影响），已修——能力默认表扩入六类并补三组回归用例（六类预检放行、ali/xai getChannel 选渠、Azure/ali compact 同构）；另记录 F2 type14 其它原生端点仍不可用（渠道 215/226/227 承载 embed/rerank/tts/图像模型名）、16 个 adaptor 的 rerank 转换已修（表驱动扩到 19 渠道）、F4/F5 未变 |

### 渠道与路由

| 记录 | 内容 |
| --- | --- |
| [CR-CHANNEL-HEALTH-ROUTING-2026-08-25.md](CR-CHANNEL-HEALTH-ROUTING-2026-08-25.md) | 渠道健康与路由治理 |
| [CR-DEV-ROUTING-CONCURRENCY-2026-08-27.md](CR-DEV-ROUTING-CONCURRENCY-2026-08-27.md) | 路由并发 |
| [CR-TASK-ROUTING-504-RECHECK-2026-09-02.md](CR-TASK-ROUTING-504-RECHECK-2026-09-02.md) | 任务路由 504 复核 |
| [CR-CHANNEL-224-REASONING-ECHO-2026-11-25.md](CR-CHANNEL-224-REASONING-ECHO-2026-11-25.md) | 渠道 224 的 `400 The reasoning_content in the thinking mode must be passed back`：直连上游确认触发条件是带 `tool_calls` 的 assistant 消息缺该键（空串合法、null 不合法），生产提交的 Claude→OpenAI 转换不会补；用渠道 param override 的 `set` + `keep_origin` 补齐并实测生效，含缓存命中、流式、三模型与 `/v1/responses` 验证，另记两张 401 截图不属于本机网关的核对结论 |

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

### 部署与运维

| 记录 | 内容 |
| --- | --- |
| [CR-CI-GATES-GREEN-2026-11-12.md](CR-CI-GATES-GREEN-2026-11-12.md) | Repo Gates 首次运行的三个失败与 secret scanning 告警收口：只读守卫改为逐次读取开关、Go 工具链钉到 1.27.4（GO-2026-6859）、relaykit 锚点在 CI 的取回步骤、额度覆盖用例断言对齐其不变量 |
| [CR-SHUFFLE-LEAK-AND-CI-COVERAGE-2026-11-13.md](CR-SHUFFLE-LEAK-AND-CI-COVERAGE-2026-11-13.md) | 前一晚入库的会话世代用例把共享 `model.DB` 换成私有库、阶梯计费 cleanup 覆盖整张映射，导致 `-shuffle` 下 model 119 个、setting 全失败而 CI 全绿；relay/channel 的 doRequest 用例依赖他人初始化 client；修复后 model seed 1..31、setting 1..30、全量 `-shuffle=1` 全通过；repo-gates 新增固定 seed 的 shuffle job，tauri-build 补 dev 触发并执行全部三个 Rust 测试目标 |
| [CR-MULTIDIM-AUDIT-2026-11-13.md](CR-MULTIDIM-AUDIT-2026-11-13.md) | 5 个本地只读子代理 + 6 个 Orca Codex worker 的全维度审查：主代理逐条复核后修复支付回调先确认成功、阶梯计费负数用量、存量 SQLite 迁移失败、部分更新覆盖、Gemini 流式审核拒绝误判、Baidu/Zhipu 显式 top_p:0、迁移锁跳过、NAT64 SSRF、用户缓存残缺哈希、Rust 库测试缺口等 11 个原子项；另记录复核后未修项与验证边界 |
| [CR-MULTI-AGENT-REVIEW-2026-11-14.md](CR-MULTI-AGENT-REVIEW-2026-11-14.md) | 2 个本地只读子代理 + 7 个 Orca Codex worker 的全维度审查：主代理逐条复核后修复中继正文前缀判定、Opus 4.7 adaptive、cache_control 透传、Gemini 多候选工具身份、QuotaRound 饱和、订阅补充预扣回滚退款、验证码重放与绑定并发、跨源重定向凭据、用户缓存世代缺失、price_amount 迁移失败、logs 补列建索引、冗余索引、隔离环境资源上限；记录复核推翻的 9 条与未修的 10 项边界 |
| [CR-REMAINING-ITEMS-2026-11-14.md](CR-REMAINING-ITEMS-2026-11-14.md) | 上一轮记录的三项收口：classic 套餐总额度两位小数往返丢精度（未修改时提交原始额度，含反向验证）、quota_data 唯一索引改 PostgreSQL 并发创建并对 INVALID 残留重建（真实 PG 15 一次性库验证）、repo-gates 新增受限范围的 `-race` job；另复核推翻「任务日志额度与扣费分叉」「usage 重算漏控制后缀」两条只读结论 |
| [CR-MACOS-DOCKER-TUN-HARDENING-2026-08-23.md](CR-MACOS-DOCKER-TUN-HARDENING-2026-08-23.md) | macOS Docker TUN 加固 |

### 安全与认证

| 记录 | 内容 |
| --- | --- |
| [CR-AUTH-SESSION-AND-CACHE-HARDENING-2026-11-11.md](CR-AUTH-SESSION-AND-CACHE-HARDENING-2026-11-11.md) | 会话签发端点补 `no-store`、会话世代缓存只增不减；三项已知风险裁决 |
| [CR-SSRF-OLLAMA-RECHECK-2026-09-09.md](CR-SSRF-OLLAMA-RECHECK-2026-09-09.md) | SSRF 复核 |

### 发布记录

| 记录 | 内容 |
| --- | --- |
| [CR-PROD-UPGRADE-V1.3.0-2026-12-19.md](CR-PROD-UPGRADE-V1.3.0-2026-12-19.md) | 正式环境从 v1.2.1 升级到 v1.3.0：门禁 A-F 证据、427MB 逻辑备份与逐表行数对账、Time Machine 参数化报告、升级后探针与错误分类 |
| [CR-RELEASE-REVIEW-2026-12-15.md](CR-RELEASE-REVIEW-2026-12-15.md) | v1.2.1 发布、dev 合回 main、隔离环境全维度评审与正式环境从 v1.1.0 升级到 v1.2.1 的证据与回滚口径 |
| [CR-MYGO-DESKTOP-VALIDATION-2026-12-15.md](CR-MYGO-DESKTOP-VALIDATION-2026-12-15.md) | MyGo 壳层 Task 10-14/16：服务管理、崩溃日志、更新器与看门狗；Linux/macOS 真机验证、CI 工作流与 Windows 待验证边界 |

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
