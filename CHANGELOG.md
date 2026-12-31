# Changelog

本项目的变更记录维护在本文件中。

记录规则：

- 采用 `Keep a Changelog` 的分组方式整理
- 版本号遵循 `Semantic Versioning`
- `Unreleased` 记录当前 `main` 上已合入但尚未正式发布的改动
- 正式发布时，将 `Unreleased` 内容归档到对应版本

## [Unreleased]

### Changed

- 中继 HTTP Transport 的空闲连接不再永不过期：新增 `RELAY_IDLE_CONN_TIMEOUT`（默认 90 秒）与 `RELAY_MAX_CONNS_PER_HOST`（默认 0，表示不限制在途连接数）。此前直连、显式 http/https 代理与 socks5 代理三处各自复制了一份 `http.Transport` 字面量，都只设 `MaxIdleConns` / `MaxIdleConnsPerHost`，没有设 `IdleConnTimeout`——Go 的语义是空闲连接永不过期，上游 keep-alive 连接会一直占着 fd 与读写缓冲，直到进程重启或人工重置代理客户端缓存。三处现在统一走 `applyRelayTransportPoolSettings`，空闲回收、每主机在途上限、空闲连接数与等待响应头超时共用同一入口，任一处不会再单独漂走（改动前实测：代理 Transport 的 `IdleConnTimeout` 为 0，直连同样为 0）。`RELAY_MAX_CONNS_PER_HOST` 默认 0，本次不改变现网并发上限，只提供把单上游在途连接压下来的可调项。取值前注意两条实测边界：上游经 ALPN 协商到 HTTP/2 时它限制的是连接而不是流（真实渠道 16 路并发只占两条连接，cap 收到 1 既不限流也不增延迟），因此不构成流级并发保护；取值过小还会把换渠道拖慢，因为请求要先在坏渠道主机的连接队列里排队才拿到失败（cap=1 时一次 3 秒的慢失败被放大成 47 秒首字）。数据与口径见 `docs/reviews/CR-RELAY-CONN-POOL-MAX-CONNS-2026-12-29.md`。已开始的流不受影响：`IdleConnTimeout` 只回收空闲连接，`RELAY_RESPONSE_HEADER_TIMEOUT` 只限制等待响应头。
- 另外 `NewProxyHttpClient("")` 不再在共享 client 未初始化时回落 `http.DefaultClient`（该回落无连接池、无响应头超时、无 SSRF 防护），改为显式返回 `relay HTTP client is not initialized`，与同文件 `NewSearchBackendHTTPClient` 的口径一致；不做「临时建一个配好的客户端」是因为那会把连接池按调用打散，把积压从上游侧搬到网关侧。

### Fixed

- 流式请求在「只写过保活心跳」时仍然换渠道重试：`doRequestWithClient` 在发出上游请求之前就设好 SSE 头并启动心跳（默认 `ping_interval_seconds=60`），旧的重试判定把「响应已写出任何字节」等同于「响应已交给客户端」，于是任何耗时超过一个心跳周期的上游失败一次备选渠道都不试（正式网关 2026-12-29 最近 100 条错误日志里，`use_time>60` 的 80 条全部只尝试了 1 个渠道）。判定改为按字节核算：客户端只收到心跳注释帧时放行换渠道，出现过任何真实帧后立即禁止，重放不会把两条上游的输出拼进同一个响应流。代价是这类失败现在最多消耗 `RetryTimes` 轮长尝试（现网 `RetryTimes=3`，样本里单轮可达 300s）；另外若响应头块已上线（写过心跳或只 flush 过头），本轮上游的 `X-Codex-Turn-State` / `X-Reasoning-Included` 无法再送达客户端，网关会记一条警告日志而不是静默丢弃。
- 上游回答「模型不认识或已停用」不再算作客户端参数错误：这类文案原先在 400 上被一律归为 `parameter` / `request` / `ignore`（完全不冷却），在 500 上虽归为 `gateway` 但要 60s 窗口内连续 3 次才冷却——现网单条尝试就要 300s，永远凑不满（同一批样本里该形态占 28%）。现在按消息文本归入新的 `model_unavailable` 类：命中即线路级 `cooldown` + 立即生效（`Immediate`），不禁用整个渠道、也不给本请求追加线路排除。判定只看消息文本（不看错误码，因为网关自己也用 `model_not_found` 表达本地选路失败），状态码限 400/404/409/422/500/502/503（401/403/429 与超时类仍归原有分支，保留凭证归因与 `Retry-After`）；短语匹配以词边界收口（`unknown model namespace`、`no such model_name parameter` 这类同前缀单词不再命中），插名写法走「`model` 紧邻谓语、120 字节窗口内、不跨逗号/分号/句号/换行子句」的邻接匹配，因此 `prompt is too long`、`reasoning_effort` 不支持、`unknown model_name field`、`Previous response ... not found for model gpt-5`、`Tool ... not found in the model's tool list` 与网关自己的「没有可用渠道」都不再落入该类，而 `Model not found. Available models: ... (128000 tokens)`、`The model gpt-6x was not found or not supported`、`This model is disabled for your plan` 会命中。冷却效果依赖 `general_setting.channel_health_enabled`（现网为 `false`）。

## [1.4.0] - 2026-12-27

### Added

- `/v1/chat/completions` 的 `reasoning_effort` 接受 `none` / `minimal` / `xhigh` / `max` / `ultra`：别名按上游官方表归一（minimal 归 low、xhigh 归 high、ultra 归 max），`max` 在支持 `output_config.effort` 的模型渠道（DeepSeek 的 Anthropic 兼容端点、`claude-opus-4-7`）直接透传，`none` 表示不思考。

### Changed

- 渠道 Header Profile 的 Codex 动态请求头透传拆成 `none` / `passthrough` / `auto` 三档；预设清单不再由前端写回 `param_override`，改为运行时按模式与当前内置预设注入，存量 `pass_headers` 按来源标记拆分。
- 行为变更：`allow_missing_codex_dynamic_request_headers` 不再短路渠道的显式档位——显式 `none` / `passthrough` 优先于该开关，只有未设置或 `auto` 且开关为 `true` 时才等价于 `none`（对已把模板头迁移为 `source=template` 的渠道，开启该开关会停止透传动态头）。
- 两个前端的语言包改为按需加载：入口只打包各自的兜底语言（classic 中文、default 英文），其余语言在首次使用时用动态 import 取回，语言包加载失败会记录日志并在下次切换重试。classic 首屏关键 JS（`index.html` 直接引用的 19 个脚本）由 6,389,750 字节降到 3,584,384 字节（gzip 后 1,851,919 → 1,010,091），入口脚本从含 7 种语言缩到只含中文；default 入口不再打包 zh / fr / ru / ja / vi 五个语言包（语言文件本身 gzip 合计 572,638 字节）。
- 仓库门禁与依赖机器人：`PR Check` 的触发方式由 `pull_request_target` 改为 `pull_request`（前者自 12-14 起 41 次运行全部 `startup_failure`、零作业零日志，门禁形同静默失效），并拆成只读权限的 `baseline`（标题、描述、改动文件数）加观察位的 `anti-slop`；两个前端的 Dependabot 生态由 `npm` 改为 `bun`（`npm` 在只有 `bun.lock` 时以 `misconfigured_tooling` 失败，12-20 起的 PR #35–#40 因此拿不到有效检查）；`.gitignore` 的裸 `plans` 规则收窄为 `/plans/`，让 `docs/superpowers/plans/` 下的实施计划能入库。
- 首页首屏不再等内容类接口：classic 首访直接渲染内置落地页，系统名称与自定义首页文案在后台补齐；default 根路由不再 `await /api/setup`，并只发一次 `/api/status` 同时供路由判定与系统配置使用，回访时品牌配置从持久化状态直接渲染、不再先出骨架；classic 首页已预取的公告直接交给公告弹窗，不再重复请求 `/api/notice`。

### Fixed

- 修复重试终态错误在协议预检跳过覆盖 `LastError` 后丢失最后一次真实上游错误与限额摘要的问题：限额摘要与终态选择改读尝试账本；compact 合成回退触发的 400 保留为终态候选；单次真实尝试后进入全协议不兼容渠道仍返回 503 哨兵。
- 修复参数覆盖编辑器与标签批量入口把 tracing / OpenAI SDK / Anthropic runtime 等非 Codex 预设也标成 `source=template` 的问题：保存期统一按头名归属重标，自定义头名回到 `manual` 始终生效，不再在任何档位下被摘除且不补回；带条件的模板操作不再被模式摘除或放宽成恒透传，保存期归属重标也原样保留它（此前会在一次保存后整条丢失）。
- 修复存量来源拆分迁移会被一个 `param_override` 内容坏损的渠道永久卡住的问题：内容问题改为跳过并登记后继续，迁移仍可完成并写标记；数据库写入失败仍整批回滚，且回滚批不再把未提交的写入计入报告。
- 修复 OpenAI 转 Anthropic Messages 时 `reasoning_effort: max` 被判 500 且标记为不重试的问题：档位有效但当前模型渠道表达不了时返回 400 并继续换渠道，档位本身无效才按客户端错误终止；此前 DeepSeek 的 Anthropic 型高优先级渠道会稳定命中该白名单，客户端只能反复重试同一个错误。
- 修复保存渠道时旧前端把过时 Codex 动态头清单写回 `param_override` 导致高优先级渠道被选渠预检跳过的问题；参数覆盖编辑器保留 `source=template`，切到 `none` 档可以真正关闭模板头。
- 修复上游把整段思考以 `<thinking>...</thinking>` 写进 `content` 时 OpenAI 协议客户端直接显示原始标签的问题：识别内容开头或连续块的 `<thinking>` 成对标记（正文中的引用保持可见），并接入 OpenAI 协议流式（含末帧 flush）与非流式路径；Claude 请求历史转换同步识别该变体，`thinking_to_content` 渠道保持原样。
- 修复 `web/default` 完成初始化向导后被旧的 `/api/status` 缓存弹回 `/setup` 的问题：向导提交成功、向导查到已初始化、`/setup` 已初始化重定向三处都会把状态缓存的 `setup` 置为 `true` 并让后台重新拉取。此前缓存里那份 `setup:false` 在 `staleTime` 内仍算新鲜，根路由按它跳 `/setup`、`/setup` 现取 `/api/setup` 又跳回 `/`，来回弹跳到缓存过期或手动刷新为止（classic 向导成功后整页 reload，不受影响）。

### Security

- 前端运行时依赖告警清理，两个前端用 `overrides` 钉住修复版：`axios` 1.20.0 → 1.23.0（GHSA-6746-99mh-37fc、GHSA-26pv-57r2-4g6r）、`es-toolkit` 1.52.0 → 1.54.0（GHSA-mc5p-3gj7-h877）、`parse5` 7.3.0 → 8.1.1（GHSA-wp8c-jm64-5g84）。`bun audit --production` 在两前端均为零漏洞。
- 工具价格索引的预分配容量夹紧（CodeQL `go/allocation-size-overflow`，告警 #60）：`buildToolPriceIndex` 原先把三个 `len()` 直接相加传给 `make`，在 32 位平台可溢出为负数导致 panic；现经 `toolPriceIndexCapacity` 逐个累加、负数按 0、超过 `1<<16` 夹到上限，`make` 的容量参数有常数上界。

- 修复部分 Anthropic 兼容上游把缓存折进 `usage.input_tokens` 又单列 `cache_read_input_tokens` 时缓存段被计两遍的问题（实测命中渠道客户端上下文约 2 倍、tiered 表达式实收约 3.4 倍）：新增渠道设置 `claude_usage_cache_scope`（留空 / `cache_read` / `cache_read_and_creation`，默认留空即完全不改现有行为），声明后在上游 usage 入库点判重，使计费基数、日志 usage、转 OpenAI 的 `prompt_tokens` 与原生 Claude 客户端读到的 `usage.input_tokens`（含 `total_tokens`）同源；不按比例自动识别（守规范上游在「新输入不少于缓存且估算偏低」时形状无法区分），只把判定证据写进日志行 `other.admin_info.claude_usage_cache` 供按渠道核对，渠道开启透传时不改对客响应体、只改计费基数；OpenRouter 的 Claude 计费分支会看「本次是否已判重」跳过它自己的第二次缓存扣减，避免从超收翻成漏收。
- 新旧前端的渠道编辑表单已提供该字段（下拉三项，默认「不判重」）：此前只能通过 `PUT /api/channel` 提交整份 `settings`，而漏写的键会被静默清掉。

## [1.3.0] - 2026-12-18

### Added

- 内置搜索后端：网关自建搜索，支持 29 个后端（SearXNG 三态、Bing/DDG 免费抓取、免 key 与付费 API、4 个模型内置显式专用引擎），显式回退链、失败分类与冷却、auto/multi 路由、按用户隔离的进程内缓存（默认关闭）、snippet 清洗、时间过滤映射与工具定价计费
- 四条调用通道：通道 A 显式端点（`/coding/v1/search|fetch`、`/v1/alpha/search`、`/v1/code/sessions/*/worker/web-search|web-fetch`）、通道 B Claude `web_search` 边车仿真、通道 D 原生 `/v1/search*`（搜索、平台、视频、抓取、手册）
- `advance_fetch` 抓取内核：逐跳 SSRF 校验、5 跳重定向、Cookie 环境变量映射、HTML 转 Markdown
- 管理端搜索设置页（`web/default`）与引擎诊断：引擎测试、SearXNG 实例探测、引擎手册
- 内置搜索运维文档 `docs/operations/search-backend.md`

### Changed

- 桌面客户端迁移到 MyGo 壳层：服务管理窗口、崩溃日志、签名自动更新与父进程看门狗，保留原有数据目录、sidecar 隔离与 OAuth handoff；桌面发布改用独立的 `desktop-v` tag，Tauri 工程已移除
- 首页内容改为缓存优先渲染并在后台刷新：已缓存的自定义首页立即显示，慢接口或暂时失败不再阻塞落地页
- 依赖更新：Go 模块升级到最新次要/补丁版本，Bun 1.4.5、Alpine 3.25、`docker/metadata-action` v6.2.0；Dependabot 版本更新改为指向 `dev`

### Fixed

- 修复 OpenAI 渠道转 Anthropic Messages 响应时 `input_tokens` 包含缓存 token 的问题：按 Anthropic 语义扣除 `cache_read`/`cache_creation`，流式首帧不再下发含缓存的请求估算，Claude Code、ccusage 等客户端不再重复计算缓存用量；OpenAI 侧结算口径不变
- 修复 Unix 桌面看门狗只检查 PID 存在、父进程退出后 PID 复用会误判存活的问题：增加父进程关系校验

### Security

- 邮件发送拒绝含 CR/LF 的收件人与系统名，防止邮件头注入；密码重置链接对邮箱与令牌做查询串编码，并在 HTML 中转义
- 部署创建弹窗的 Ollama 密钥改用 `crypto.getRandomValues` 生成，去掉可预测的 `Math.random()` 降级路径；取不到安全随机源时直接报错并放弃提交，不再静默下发弱密钥
- 桌面启动就绪探针校验每次启动生成的实例 token：网关在 `/api/status` 回显该 token，壳层只接受匹配的响应，避免本机其他进程抢占端口时被误判为 sidecar 已就绪

### Removed

- 移除 `desktop/tauri-app`：Rust 源码、Cargo 工程、Tauri 配置、图标与脚本全部删除；同步移除版本清单、Dependabot 的 npm/cargo 条目、Docker ignore 与 CI 中的 Tauri 引用。桌面端只保留 `desktop/mygo-app`

## [1.2.1] - 2026-12-14

### Changed

- 发布矩阵补齐 macOS Intel（darwin/amd64）与 Windows ARM64 后端二进制，校验和文件包含全部产物
- Windows 后端构建显式关闭 cgo，macOS Intel 产物使用纯 Go 构建，构建配置与 Docker 镜像保持一致

## [1.2.0] - 2026-12-14

### Added

- 增加渠道级与标签级请求头策略能力：
  - 支持多选 `User-Agent` 池
  - 支持 `轮询` / `随机` 两种运行时策略
  - 支持渠道优先、标签优先、合并和跟随系统默认的优先级模式
- 增加当前用户私有的请求头模板管理：
  - 支持保存、应用、覆盖、删除
  - 渠道编辑与标签编辑可复用同一套模板
- 增加邀请记录能力：
  - 支持按关键词、记录类型、来源筛选
  - 支持列表视图、卡片视图和图表视图
  - 图表按当前筛选条件聚合高价值被邀请用户
- 增加邀请充值返利能力：
  - 新增 `InviteRebateRate` 设置项
  - 被邀请用户充值成功后，按实际到账额度计算返利并进入邀请人可划转邀请额度
  - 覆盖 Epay 系列、Stripe、Creem、Waffo 与管理员手动完成订单路径
- 增加用户礼品码能力：
  - 支持用户从自身余额生成礼品码
  - 支持绑定用户名、用户 ID 或邮箱
  - 支持有效期、专用领取链接、领取留言和感谢回信通知
- 增加管理员豁免全局限流能力：
  - 新增 `GlobalRateLimitAdminExemptEnabled` 选项，首次启动由环境变量 `GLOBAL_RATE_LIMIT_ADMIN_EXEMPT` 播种，之后以后台开关为准
  - 豁免仅作用于全局 API 限流、全局页面限流、搜索限流与联想限流
  - `CriticalRateLimit` 与桌面端 OAuth 轮询限流刻意不豁免，登录、注册、找回密码、支付等入口对管理员仍保留 IP 级保护
  - 失败关闭：无会话、会话不可读、账号已停用或角色低于管理员时照常限流
- 增加 Header Profile 请求头资源库：
  - 以 profile 为主对象统一管理渠道、标签与用户的请求头策略
  - 内置 AI Coding CLI 预置快照，`param_override` 的 `pass_headers` 可透传真实客户端动态请求头
  - 渠道模型测试运行配置复用 Header Profile、参数覆盖与请求代理
  - 旧 `header_override` 保留运行时兼容，导入时显式转换，不静默写库
- 增加路由 Scope v2：
  - 渠道列表与路由 Scope 双 Tab 工作台，覆盖权重、优先级、并发与锁定
  - 支持传统/Scope 路由模式开关，以及分组级、用户级覆盖
- 增加渠道级 `max_prompt_tokens`，按提示词规模预筛选候选渠道，classic 与 default 同步支持
- 增加加密推理回放能力观测：
  - 观测字段与来源解析、自动落库、渠道能力诊断接口
  - 传输级重试白名单允许 opaque 加密回放跨渠道重试
  - `strip_codex_encrypted_context` 开关扩展到 Codex 渠道
- 增加 Responses compact 运行模式：
  - 合成 compact 与渠道级 compact 配置，两个前端均可开关
  - 上游 profile 路由与控制面加固，输出上限与截断原因写入日志
- 增加协议转换规则编辑器，支持 OpenAI Chat/Responses 与 Claude、Gemini 的转换策略可视化配置；Responses 自定义工具可桥接为 Chat 工具调用
- 增加预扣费与结算会话：
  - 令牌与资金双腿分别记录已应用增量，退款与重放可正确归零
  - 任务计费按实际收取额退款，额度增量按不可变操作去重并可跨重启恢复
- 增加日志保留与清理策略：
  - 按 scope 配置清理周期与保留期，管理端支持预览与立即清理
  - 启动时按保留天数清理轮转日志文件
- 增加新一代 `web/default` 前端：
  - Rsbuild 与 Tailwind/Radix 重写，可在 classic 与 default 之间切换
  - 移动端响应式、懒挂载弹窗、快捷页跳转与完整暗色主题
  - 看板下钻日志、模型性能徽章与排行榜、模型广场价格页、使用日志表格增强
- 增加 macOS Docker TUN 部署模式，包含采集、恢复、监控、日志保留与告警脚本
- 增加请求边界与传输安全加固：`/api` 路由组请求体上限、统一错误响应词汇与 `Retry-After`、TLS 请求上的会话 Cookie 标记 `Secure`、可信代理按容器网卡自动推导
- 增加工程门禁：relaykit 引用与 DTO 兼容性检查、i18n 覆盖度与完成度检查纳入 CI

### Changed

- 统一 Release 构建产物命名规范：
  - 后端二进制命名改为 `new-api_<version-no-v>_<os>_<arch>[.exe]`
  - 桌面安装包命名改为 `new-api-desktop_<version-no-v>_<os>_<arch>.<ext>`
  - 桌面端发布新增统一命名后的校验和文件 `new-api-desktop_<version-no-v>_checksums.txt`
- README 补充 Release 下载安装说明、后端二进制运行说明、Docker 新装/升级/回滚说明
- 标签编辑中的请求头配置入口已切换为标签级运行时策略接口，不再复用旧的 bulk edit 写回渠道字段
- README、渠道配置说明、桌面端 README 已按当前代码现状统一口径，明确区分静态请求头模板、UA 运行时策略和 Header Profile 资源库
- README 与渠道配置说明补充当前 AI Coding CLI 内置 Header Profile 清单、`Codex CLI` 交互式 TUI 身份、各 CLI `pass_headers` 白名单，以及 OpenCode 不作为内置 Profile 的原因
- README 和运维文档补充模型价格维护、标准倍率换算、历史日志金额修正与正式库复核口径
- 钱包/充值页邀请奖励区补充邀请记录入口、全部划转入口和礼品码入口
- 前端会话过期处理改为保留原访问路径，登录成功后返回原页面
- README、AGENTS 和审计记录补充隔离开发环境重建、`web/default` 前端代理验证和清理口径
- 失败日志补齐上游请求路径、模型名、转换链、参数覆盖与最终生效请求头审计字段
- 重试耗尽后返回信息量最高的上游错误；上游 4xx 失败保留只读工具历史审计
- 渠道与标签的请求头配置入口统一收敛到 Header Profile 与标签级运行时策略，不再维护第二套模板体系
- Docker 镜像运行时降权到非 root 用户
- 发布流程改为 `VERSION` 单一源与 `CHANGELOG` 结构校验，Release 说明由变更章节生成

### Fixed

- 修复运行时 `merge` 模式下显式禁用 UA 策略仍可能回落到另一侧策略的问题
- 修复运行时 `round_robin` 在乐观锁冲突下重试窗口过小、容易直接报错的问题
- 修复中文界面顶部语言切换按钮文案错误显示为 `common.changeLanguage` 的问题
- 为请求头模板和标签请求头策略补充管理日志，并在请求日志中补充最终生效的请求头策略审计字段
- 修复标签请求头策略中的非法正则透传 key 仅在运行期失败的问题，改为保存阶段直接拒绝
- 修复渠道保存时未校验 `header_policy_mode` / `ua_strategy` 非法配置的问题，避免脏配置延迟到运行期报错
- 修复请求头策略相关 UI 选中态、预览区和模板校验提示不清晰的问题
- 修正正式库 gpt-5.x、o4-mini、gpt-image、embedding 等模型价格配置，并完成可安全回算的历史消费日志金额修正
- 修复礼品码复制失败仍提示成功并清空表单的问题
- 修复礼品码专用链接在未登录时进入登录流程后丢失的问题
- 修复礼品码接收通知中用户输入内容未转义的问题
- 修复显式跳过全局错误处理的接口仍触发全局登录过期跳转的问题
- 修复 Claude 渠道（type=14）走 Anthropic 原生端点时只发送 `x-api-key`、导致只接受 `Authorization: Bearer` 的第三方兼容网关返回 401 的问题；中继路径与「获取模型列表」两处认证头构造点改为同时发送两个头，并共用同一实现以避免再次漂移
- 修复订阅补充预扣与批处理冲刷在 lost-ack 重试下的重复扣退，改走幂等账本
- 修复错误路径未按已观测 usage 结算导致渠道丢量的计费缺口
- 修复 OAuth 自动注册认领已被占用邮箱，以及 IdP 明确声明邮箱未验证时仍按邮箱合并账户的问题
- 修复 SSE 帧级错误被当作正常流下发、BOM 导致流式识别失败，以及 Claude 服务端工具块下标跨帧丢失的问题
- 修复视频代理重试时丢失 SSRF 校验标记的问题
- 修复 Gemini `systemInstruction` 只接受 `role=user`、`thoughtSignature` 转换丢失的问题

## [1.1.0] - 2026-04-19

### Added

- 增加完全隔离开发环境编排与模板：
  - `deploy/compose/dev-isolated.yml`
  - `deploy/env/dev-isolated.env.example`
- 增加只读前端联调环境编排、代理模板与模板环境变量：
  - `deploy/compose/frontend-readonly-proxy.yml`
  - `deploy/nginx/frontend-readonly.conf.template`
  - `deploy/env/frontend-readonly.env.example`
- 增加前端只读模式运行时常量与请求拦截逻辑，阻断写请求和高风险入口
- 增加阶梯计费表达式、工具定价配置保存前的后端校验与对应回归测试
- 增加使用日志页面的 Web UI 主题风格约束并写入 `AGENTS.md`

### Changed

- 开发环境矩阵从单一 `docker-compose-port3001.yml` 样例改为“完全隔离开发环境 + 只读前端联调环境”双模式
- Vite 开发代理支持通过 `VITE_DEV_PROXY_TARGET` 显式指定目标地址，便于只读联调环境接入
- `.env.example`、`README.md`、`.gitignore` 已同步更新到新的开发环境与本地文件管理规则
- GitHub-only 发布与文档策略已继续收敛，项目说明保持中文单入口
- 桌面端发布链路从 Electron 切换为 Tauri 2，移除 Electron 代码目录和对应产物流程
- Release CI/CD 触发机制统一调整为手动 `workflow_dispatch`，不再通过推送 tag 或分支自动发布
- 正式发布流程新增稳定版本门禁（仅允许 `vMAJOR.MINOR.PATCH`）并固定 alpha 镜像来源为 `alpha` 分支头提交

### Fixed

- 修复 Docker Compose 绑定目录在 macOS `/Volumes`、Windows、Linux、WSL 场景下的跨平台兼容问题
- 修复使用日志展开详情区与系统既有主题风格不一致的问题
- 修复使用日志展开区删除按钮在未悬停时轮廓不明显的问题

## [1.0.0] - 2026-04-16

### Added

- 发布本仓库首个独立版本 `v1.0.0`
- 建立相对上游 `QuantumNous/new-api` 的独立治理与独立发布起点
- 纳入并确认以下由本仓库独立维护的增强能力：
  - 企业 SSO 三条链路：`JWT Direct`、`Trusted Header`、`CAS`
  - `OpenAI Chat` 与 `OpenAI Responses` 协议转换策略可视化配置
  - 阶梯计费表达式与工具定价能力
  - 请求/响应内容日志：用户授权开启、弹窗查看、JSON 导出、单条删除、批量删除
  - `Responses` 流式首包前恢复等待与相关稳定性增强
  - 渠道上游模型更新检测、自动同步与忽略列表
  - 用户绑定信息管理面板与用户属性入口增强
  - Dashboard 增强：时间范围切换、通道趋势排行
  - 使用日志与后台表格增强：筛选联想、横向滚动、详情显示稳定性改进
  - Web UI 体验增强：可拖拽侧边栏、表单可访问性修补、亮暗主题细节修正
  - Codex / 长连接异常判定与通道恢复策略优化

### Changed

- 重写仓库 README，明确本仓库独立路线、功能差异和与上游的关系
- 仓库治理从“默认跟随上游”切换为“按需选择性吸纳上游”
- 版本单一来源重置为根目录 `VERSION`，并以 `v1.0.0` 作为独立发布起点
- 项目文档入口收敛为中文单入口

### Fixed

- 解耦 `Responses` 首包恢复逻辑与共享渠道 DTO，降低通道适配耦合风险
- 收敛若干已在本仓库持续维护的稳定性修复，包括分发缓存反同步、负延迟保护等

[Unreleased]: https://github.com/MisonL/new-api/compare/v1.4.0...HEAD
[1.4.0]: https://github.com/MisonL/new-api/tree/v1.4.0
[1.3.0]: https://github.com/MisonL/new-api/tree/v1.3.0
[1.2.1]: https://github.com/MisonL/new-api/tree/v1.2.1
[1.2.0]: https://github.com/MisonL/new-api/tree/v1.2.0
[1.1.0]: https://github.com/MisonL/new-api/tree/v1.1.0
[1.0.0]: https://github.com/MisonL/new-api/tree/v1.0.0
