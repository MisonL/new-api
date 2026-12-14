# CR-真实渠道真实 Agent 协议转换复验（2026-12-11）

发布候选（`dev` HEAD `3c5e0840c`，代码即评审提交 `d3ed8bb18`）在完全隔离开发环境完成升级后，
按用户指定只用 `deepseek-v4.1-flash`、`gpt-6.2-sol` 两个模型，对四类客户端协议
（OpenAI Chat Completions、Anthropic Messages、OpenAI Responses、Gemini 原生）
与两类真实上游渠道（type 1 OpenAI 兼容、type 14 Anthropic Messages）做了端到端复验，
并逐一实测本机 10 个 Agent CLI。结论：全部通过项无网关缺陷；受阻项均为客户端或环境限制。

## 1. 环境升级

- 构建：`HTTPS_PROXY=http://host.docker.internal:7890 HTTP_PROXY=http://host.docker.internal:7890 scripts/build-docker-local.sh new-api-local:dev`（退出码 0）。
- 重建：`docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api`。
- 核验：容器 `/new-api --build-info` 输出
  `commit=3c5e0840ce36e835a8771e1515e318e6e16cb99d-dirty`，与 `git rev-parse HEAD` 一致；
  `-dirty` 标签来自他人未跟踪的 `setting/sensitive_test.go`（`_test.go` 不进入二进制，受跟踪树干净）。
  容器 `Up (healthy)`，`/api/status` HTTP 200，重建中断约数秒。
- 开发库路由基线（启用渠道 11 个）：type 1 = #235/#236/#238/#243/#253，type 14 = #244/#248/#249/#250/#251/#252。
  两个指定模型的 abilities 权重：`deepseek-v4.1-flash` 首选 #243（type 1，priority 20）、
  次选 #250（type 14，16）；`gpt-6.2-sol` 首选 #250（type 14，16）、次选 #238/#235（type 1）。

## 2. 协议转换矩阵（16 项断言全部通过）

测试令牌：开发库既有 `agent-test-token`（user 79，unlimited）。全部请求经
`http://127.0.0.1:3001` 网关打到真实上游；渠道归属以 `logs` 表逐条核对（日志行号 431007-431034）。

| 客户端协议 | 模型 | 用例 | 结果 | 实际服务渠道（重试后） |
| --- | --- | --- | --- | --- |
| OpenAI Chat | deepseek-v4.1-flash | 非流式 / 流式 / tool_call | 通过 | #253（type 1），每次先尝试 #250（type 14） |
| OpenAI Chat | gpt-6.2-sol | 非流式 / tool_call | 通过 | #238（type 1），先尝试 #250 |
| Anthropic Messages | deepseek-v4.1-flash | 文本 / tool_use | 通过 | #253（type 1），先尝试 #250 |
| Anthropic Messages | gpt-6.2-sol | 文本 | 通过 | #238（type 1），先尝试 #250 |
| OpenAI Responses | gpt-6.2-sol | 非流式 / 流式 / function_call | 通过 | #238（type 1），type 14 被候选预检跳过（零尝试） |
| OpenAI Responses | deepseek-v4.1-flash | 非流式 | 通过 | #253（type 1），预检跳过 type 14 |
| Gemini 原生 | deepseek-v4.1-flash | generateContent / streamGenerateContent / functionCall | 通过 | #253（type 1），每次先尝试 #250 被设计拒绝（503） |
| Gemini 原生 | gpt-6.2-sol | generateContent | 通过 | #238（type 1），先尝试 #250 被设计拒绝（503） |

断言细节：Gemini 文本响应为 `parts:[{thought:true},{text:"收到"}]`——thought 分区正确，
首轮脚本断言 parts[0] 非空属测试侧笔误，用已保存响应复核通过，未重复调用。
未知模型错误路径：`/v1/chat/completions` 与 `/v1/responses` 均返回 503
`No available channel for model ... under group default`，错误格式正确。

### 2.1 上游类型行为定性（type 14 候选 #250 不可用）

本轮 12 次 type 14 尝试全部未产生成功消费（0 token），按入站协议分三类：

- **Chat / Anthropic 入站**（8 次）：`502 upstream transport interrupted: do request failed`——
  转换请求已构建并发出，对端 agentrouter.org 传输不可达；随后重试 type 1 渠道成功。
  该错误每次都显式记录（`logs.type=5`），不静默。
- **Gemini 入站**（4 次）：`503 endpoint protocol unsupported: the native Claude Messages
  protocol does not support the Gemini native endpoint`——设计内 fail-closed，未静默降级。
- **Responses 入站**（0 次）：候选预检直接跳过 type 14 渠道，未发请求（与 2026-11-29 §21.2 一致）。

由此：Chat/Anthropic/Gemini 入站的 type-1 上游成功转换全部实测；
→type-14 上游的**成功**路径因该站点不可达、且其余 type-14 渠道优先级低于正常 type-1 渠道
而未被路由器选中，本轮未覆盖（2026-11-29 轮曾覆盖 Chat→type-14 成功路径）。未观察到缺陷迹象：
失败发生在传输层，网关的重试、错误归因与终态错误保留行为正确。

## 3. Agent 实测矩阵（10 个 CLI）

统一任务：「用 shell 命令在当前目录创建 agent-out.txt（内容 hello），读取后只回复文件内容」。
所有请求经开发网关、只使用两个指定模型；渠道归属以 `logs` 表核对（行号 431035-431062）。

| Agent | 版本 | 协议 / 模型 | 结果 |
| --- | --- | --- | --- |
| Claude Code | 2.1.335 | Anthropic / deepseek-v4.1-flash（→#253） | 通过，EXIT=0，文件创建+回读 |
| Claude Code | 2.1.335 | Anthropic / gpt-6.2-sol（→#238） | 通过，EXIT=0；客户端提示 `[claude-code:unrecognized_model]`（展示层，非错误） |
| Codex CLI | 0.173.0 | Responses / gpt-6.2-sol（→#238） | 通过，EXIT=0，agent 工具闭环，23,182 tokens |
| Codex CLI | 0.173.0 | Responses / deepseek-v4.1-flash（→#253） | 通过，EXIT=0，18,650 tokens |
| Gemini CLI | 0.71.1 | Gemini 原生 / deepseek-v4.1-flash（→#253） | 通过，EXIT=0；需 `settings.security.auth.selectedType=gemini-api-key` + `GEMINI_CLI_TRUST_WORKSPACE=true` |
| qwen-code | 0.29.8 | OpenAI Chat / deepseek-v4.1-flash（→#253/#236） | 通过，EXIT=0 |
| Kimi Code | 2.8.1 | OpenAI Chat / deepseek-v4.1-flash（→#253） | 通过，EXIT=0（注意 `-p` 不可与 `--yolo/--auto` 同用） |
| omp (oh-my-pi) | 19.4.1 | OpenAI Chat / deepseek-v4.1-flash（→#253） | 通过，EXIT=0 |
| aider | 最新 | OpenAI Chat / deepseek-v4.1-flash（→#253） | 通过，EXIT=0，edit 工具落盘，614/331 tokens |
| dsh headless | 0.2.2-rc.5 | OpenAI Chat / deepseek-v4.1-flash（→#253） | 通过，EXIT=0；`--patch` 注入 `llm-pi-ai` 路由（openai-completions） |

使用场景覆盖：流式输出、工具调用与结果回传闭环（shell 创建文件+回读）、Agent 内部多轮工具循环、
大系统提示（Claude Code 单请求 2.1 万~4.7 万 prompt tokens；Codex 约 2.2 万）、
跨渠道重试（每个 Agent 请求都先触发 #250 失败再回落 type-1）、错误路径（未知模型 503、Gemini→type14 设计拒绝）。

## 4. 受阻项（均为客户端/环境限制，非网关缺陷）

- **opencode 1.19.6**：启动挂起——配置加载完成后无任何请求到达网关（`logs` 无记录，
  CPU 约 4.6s/20min），判为客户端启动问题，已停止。2026-11-29 轮曾通过。
- **Grok CLI 1.0.106**：客户端强制目录内模型 ID（`unknown model id`），
  开发库启用集中没有 grok-* 渠道；在「只测两个模型」约束下无法接入。
- kode（历史受阻：交互式 onboarding）、kimi-cli（旧入口，已被 Kimi Code 取代）、
  dsh-tui/native（启动器/构建工具，能力由 dsh headless 覆盖）。

## 5. 结论

升级后的发布候选在真实渠道上：四类客户端协议到 type-1 上游的转换（文本、流式、工具调用、
函数调用、thought 分区）全部通过；重试与终态错误行为正确；10 个 Agent CLI 中 8 个通过、
2 个受阻于客户端限制。未发现网关缺陷。边界：未覆盖 →type-14 上游的成功转换（站点不可达）、
生产环境本身与真实用户流量；这两项不因复验方式改变，发布后按既有观察流程跟进。

## 6. 开发环境配置整理（复验后追加）

复验中发现的两个开发库配置问题已处理：

- **#243（220.167.100.159:13000）**：V2 路由字段从未配置（`route_weight_bps=0`、
  `route_weight_bps_configured=false`），旧优先级 20 在 scope 路由下完全不生效，该渠道零流量。
  已按 legacy priority 回填 42 行 abilities 的 `route_priority`/`route_weight_bps`（10000，
  configured=true）；探针确认 #243 随即被正确首选，但其上游从本机不可达
  （500 `do request failed`），随即将渠道禁用（status=2），避免每个请求白付一次失败尝试。
- **#250（agentrouter.org）**：上游不可达（502 transport），禁用（status=2）。

处理后探针：`deepseek-v4.1-flash` → #253、`gpt-6.2-sol` → #238 直连成功，
日志中不再出现 243/250 尝试记录。`CHANNEL_CACHE_SYNC_ENABLED=false`，改库后重启容器生效。
生产环境 `CHANNEL_ROUTING_V2_ENABLED=false`，不受上述两类问题影响。

## 7. 生产升级执行记录（2026-12-11）

- 发布产物：`new-api-local:prod-665e2b9dd`（内嵌 commit `665e2b9dd`，与 `git rev-parse HEAD` 一致；
  `-dirty` 来自他人未跟踪的 `setting/sensitive_test.go`）。代码与评审提交 `d3ed8bb18` 一致，其后仅文档提交。
- 发布前核验：compose 解析后镜像可注入、环境变量键集合（14 个）、挂载与 healthcheck 与现网容器完全一致；
  发布差集无 gorm 变更（无需迁移）；回滚镜像 `new-api-local:prod-23558b3e2`（digest `b1d0e39f13b6`）在场；
  `.env` 发布前备份于仓库外 `~/.new-api-env.bak-20261211`（含密钥，600 权限）。
- 执行：`docker compose -f docker-compose.yml -f deploy/compose/prod-env-exact.yml --env-file .env up -d --no-deps new-api`
  （仅重建 `new-api`，`postgres`/`redis` 容器未被重建，uptime 保持 10 天）。
- 发布后核验：容器 healthy；容器内 `/new-api --build-info` commit == `665e2b9dd`；
  `http://127.0.0.1:13000/api/status` HTTP 200；`CHANNEL_ROUTING_V2_ENABLED=false` 保持。
- 90 秒观察窗口：129 个请求中 128 个 200、1 个 503；期间渠道级 502
  （#222 传输中断、#208 上游空响应，均为既有上游不稳定，记忆与历史记录中有案）
  按既有策略重试并如实记录，非本发布引入。
- 构建异常记录：生产镜像首次构建因 Alpine CDN SSL 中断失败（与当晚开发镜像同源抖动），重试后成功；
  发布门禁中的"镜像存在性 + build-info 一致性"校验可拦截此类失败。
