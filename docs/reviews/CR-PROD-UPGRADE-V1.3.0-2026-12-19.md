# 正式环境升级：v1.2.1 到 v1.3.0（2026-12-19）

## 范围

- 正式环境从 v1.2.1（`bce3ba8f5`）升级到 v1.3.0（`26a29f381`），镜像为 GHCR 多架构 index digest `sha256:8f7468b1...`。
- 发布侧事实（tag、Release 资产、PR #31、CodeQL 处置）见 [CR-AI-TOOLS-SEARCH-PHASE-5-2026-12-18.md](CR-AI-TOOLS-SEARCH-PHASE-5-2026-12-18.md) 的发布记录；本轮只记录生产升级门禁 A-F 的执行证据。
- 采样时间：2026-12-18 23:11 至 2026-12-19 00:57；升级后复核与多 agent 实测在 2026-12-19 08:04 至 14:15（本地时间，下同）。

## 候选与基线

| 项目 | 值 |
| --- | --- |
| 候选镜像 | `ghcr.io/misonl/new-api:v1.3.0@sha256:8f7468b12f3b904c576aace3949ca4248839918a483261deaaad2dcbd6bad084`（index digest；amd64 `3b1afe71...`、arm64 `0538fa5d...`） |
| OCI revision / version | `26a29f38123af83f242355ee9733a1396ca04229` / `v1.3.0`，created 2026-12-18T12:16:51Z |
| 候选 build-info | `version=v1.3.0`、`commit=26a29f381`、`date=2026-12-18T12:16:39Z` |
| 上一镜像 | `ghcr.io/misonl/new-api:v1.2.1@sha256:3bc46d1b...`，容器 started 2026-12-15T01:04:15Z，restarts 0，oom false，healthy |
| 生产 compose | `docker-compose.yml` + `deploy/compose/prod-env-exact.yml`，两文件与 v1.3.0 树一致；project=new-api、working_dir=/Volumes/Work/code/new-api、service=new-api |
| 生产 checkout | HEAD `55ffb826f`（refs/heads/dev），本轮未拉取更新；发布走镜像，不依赖 checkout |
| 主题 | classic（`theme.txt` 记录 `theme=unset`，实际服务 classic） |

## 门禁 B：隔离验证

- 隔离环境（new-api-dev-isolated）用候选镜像重建容器：healthy；迁移 `main` 6.473s、`main-log-cleanup` 4ms；ready 8511ms；`/api/status` 为 `version=v1.3.0`、`theme=classic`；`/v1/search` 无 token 401；`docker compose config --quiet` 通过。
- `v1.2.1..v1.3.0` 的 schema 差异：`model/` 只有 `option.go` 新增 68 行（搜索配置校验）与测试，无新增表；`main.go` 改动为桌面端父进程看门狗（`NEW_API_DESKTOP_PARENT_PID` 未配置时返回 nil，生产不启用）；`router/main.go` 新增一行 `SetSearchRouter(router)`。代码回滚不涉及数据库数据回滚。

## 门禁 E：备份与维护窗口

逻辑备份：

- `~/.new-api-backups/20261218T151140Z/new-api.dump`：自定义格式，427,527,512 字节；TOC 420 条、50 个 TABLE DATA。
- 同目录私有审计快照（全部 chmod 600）：`container-inspect.json`、`previous-image-inspect.json`、`env.backup`、`compose-config.yaml`、`prod-checkout-dev-head.txt`、`theme.txt`、`frontend-assets-before.txt`（24 个 classic 资源指纹，入口 `index-Wt2oC3Ze.js`）。

隔离库恢复抽样（临时库 `newapi_upgrade_probe_1797607225`，验证后已 drop，容器内 dump 副本已删）：

- `pg_restore -j 2` 数据阶段全部完成，49/50 张表存在。`pricing_repair_20261003_aliasfix_options`（2026-10 手工计价修复遗留表，仓库无任何代码引用）在并行恢复中报 `could not create file ... File exists` 并连带 COPY 失败；单独串行 `pg_restore -t` 恢复成功（6 行，与生产一致），判定为 `-j 2` 并行伪影，不是备份缺陷。
- logs 表 20 个索引的 post-data 重建在共享磁盘负载 300+ 下预计仍需数小时，按窗口预算终止（pg_restore `terminated by user`）；数据 COPY 已提交，逐表精确 `count(*)` 可读。
- 逐表精确行数对账（抽样库为 23:11-23:17 dump 时刻，生产为 00:45 实时）：基线表完全一致（users 4、channels 68、tokens 10、options 60、models 378）；其余差异均为 dump 后的实时漂移：abilities 1289 到 1295、logs 3,351,464 到 3,354,707、perf_metrics 13062 到 13065、quota_data 16474 到 16476，以及 flush 队列消费导致的减少（batch_update_flush_batches 621 到 579、quota_data_flush_batches 1833 到 1826）。

探针与宿主机：

- PostgreSQL 认证查询返回 1；Redis `PONG`；Docker daemon 29.10.1；`13000`、`3000`、局域网 `10.0.90.200:3000` 的 `/api/healthz` 均 200。
- Time Machine 参数化报告 `tm_report_status=pass`：code、data、logs、archive 全部 Included，`required_included archive` 满足；`latestbackup` 为 2026-12-18-015900.backup。主机未设 `NEW_API_ARCHIVE_DIR`，archive 指向逻辑备份所在目录 `~/.new-api-backups`。
- `/Volumes/Work` 剩 1.3TiB；维护窗口内宿主机 load 约 200（其他并发会话的 Xcode xctest、Go link、node 等），Docker VM 约 118%，生产栈在整个窗口内保持 healthy。
- 维护窗口：00:40-00:55，凌晨低峰。回滚负责人为本会话操作者，停止条件按门禁 F；回滚命令：恢复 `~/.new-api-env.bak-20261219-004917` 后执行同一 `compose up -d --no-deps new-api`。

## 升级执行与结果

步骤：`cp .env` 到 `~/.new-api-env.bak-20261219-004917`（chmod 600）→ `sed` 只改 `NEW_API_IMAGE` 一行（diff 确认，文件仍 23 行）→ `docker compose ... config --quiet` 退出 0 → `docker compose -f docker-compose.yml -f deploy/compose/prod-env-exact.yml --env-file .env up -d --no-deps new-api`（Recreate、Starting、Started）。

| 检查 | 结果 |
| --- | --- |
| 容器 | healthy、restarts 0、oom false；started 2026-12-18T16:52:59Z；compose 标签 project/service/working_dir/config_files 不变 |
| build-info | `version=v1.3.0`、`commit=26a29f38123af83f242355ee9733a1396ca04229`、`date=2026-12-18T12:16:39Z` |
| 进程用户 | `docker top`：`/new-api --log-dir /app/logs`，uid 1000 |
| 迁移 | `main` 981ms、`main-log-cleanup` 2ms，无错误；ready 1205ms |
| 入口探针 | 13000 200（8ms）、3000 200（37ms）、LAN 200（14ms） |
| /api/status | `version=v1.3.0`、`theme=classic` |
| classic 资源 | 入口从 `index-Wt2oC3Ze.js` 变为 `index-BmiaLaLn.js`（其余 23 个不变），新入口 200（3,324,420 B）；`/login` 200 |
| 路由 | `/v1/search` 无 token 401；`/v1/models` 无 token 401；`/api/pricing` 200 |
| 数据量 | users 4、channels 68、abilities 1295、tokens 10、options 60、models 378，与升级前一致；logs 3,354,707 到 3,355,029（切换后 3 分钟自然增长） |
| 错误日志 | 切换后 10 分钟 103 条 [ERR]，与切换前 30 分钟 157 条同类分布：`No available channel for model gpt-6-luna` 40（升级前全天同一客户端按 10 条一批持续出现）、渠道 400/502/500、`upstream transport interrupted`、`stream ended: reason=upstream_transport_interrupted`（前后窗口分别 6 条与 5 条）。无新增错误类别，未出现错误放大 |
| 内置搜索 | 生产 options 表无 `search_setting.*` 行，代码默认 `Enabled=false`（`setting/operation_setting/search.go:148`），即升级后内置搜索默认关闭；`/v1/search` 无 token 401。带 token 的关闭态响应随后在多 agent 实测中确认，见下节 |

## 升级后真实使用验证（多 agent 实测，2026-12-19 08:04-08:11）

方法：6 个并行 agent 各负责一条链路，全部走生产网关真实 API（基址 `127.0.0.1:13000` 与局域网 `10.0.90.200:3000` 两条入口）。凭据用生产测试令牌 `tokens.id=6`（`openclaw-区域支持部`，user_id=1、unlimited、无模型限制、allow_ips 为空），key 只读导出到 600 权限临时文件并在本轮结束后删除；落账以 `logs` 表逐行核对。全程无写操作：只有 SELECT 与 HTTP 请求，未改配置、未重启容器、未增删令牌。

首轮失败与定位：最初取到的 `tokens.id=1`（`lokiwang-openai-test`）虽然 status=1，但 `deleted_at=2026-03-21` 已被软删，gorm 默认作用域过滤后鉴权必然 401（`ValidateUserToken: failed to get token: record not found`）。这是取样问题而不是网关缺陷，换用 id=6 后全部通过。可复用经验：挑选测试令牌必须以 `deleted_at IS NULL` 过滤，软删行在裸 SQL 里仍可见。

| 链路 | 结果 | logs 行 |
| --- | --- | --- |
| Chat Completions 非流式 | 200，`PONG`，usage 36/12，quota 6 | 6499353 |
| Chat Completions 流式（include_usage） | 200，3 个 data 块加 `data: [DONE]`，末块携带 usage 209/4 | 6499374 |
| Chat Completions 工具调用 | 200，`finish_reason=tool_calls`，`get_weather {"city":"Beijing"}`，455/35 | 6499389 |
| Chat Completions 未知模型 | 503 `model_not_found`（server_error 型），无落账行 | 无 |
| Responses 非流式 | 200，reasoning 加 message，`output_text=PONG`，36/12 | 6498760 |
| Responses 流式 | 200，事件序列 `response.created → reasoning_summary_* → output_text.delta → response.completed`，无 `[DONE]` 帧（符合 Responses 规范），36/11 | 6498803 |
| Responses function 工具 | 200，`function_call` get_weather，290/38 | 6498876 |
| Anthropic Messages（Bearer 与 x-api-key） | 两种鉴权均 200，`PONG`，36/12 与 81/30 | 6498733、6498769 |
| Anthropic Messages 流式 | 200，`message_start → content_block_start(thinking) → delta → message_delta → message_stop` | 6498810、6498845 |
| Anthropic Messages 工具闭环 | 200，`stop_reason=tool_use`，原样回传 thinking 与 tool_use 并带 tool_result 后第二轮 200（未触发「缺 thinking 块」400） | 6498890、6498967 |
| Anthropic count_tokens | 200 `input_tokens=3`，不落 logs（本地计算） | 无 |
| Gemini 原生（局域网 3000） | 200，text=PONG，10/17；`streamGenerateContent?alt=sse` 2 个 SSE 事件 10/4；直连 13000 对照一致 | 6498621、6498648、6498705 |
| Codex CLI 0.177.4 真实客户端 | 退出码 0，输出 `PONG`，`tokens used 47,213` 等于落账 47195+18 | 6498879 |
| 搜索面 `/v1/search` | 无 token 401；带 token 404 `{"error":{"message":"not found","type":"search_backend_error"}}`（关闭态）；GET `/v1/search` 404 Invalid URL | 无 |
| 后台搜索诊断（无登录态） | `/api/option/search/test`、`/probe`、`/manual` 均 401 | 无 |
| 模型与定价清单 | `/v1/models` 与 `/api/pricing` 200，含 deepseek-v4.1-flash 与 gpt-6.2-sol | 无 |

计费对账：本轮 token 6 新增 20 条 type=2 消费行，quota 合计 3,840，恰等于 token 6 的 `used_quota` 增量（4,938,527 到 4,942,367）；另有 11 条 type=5 是上游 429 或协议不支持触发的重试行，quota 为 0 不计费。

观察项（记录，本轮未改动代码或配置）：

- 响应体 `model` 回显上游模型名（如 `deepseek/deepseek-v4.1-flash-1214`、`minimax-m3.1-flash`、`group/auto-dfmodel`），与请求模型名和 `logs.model_name` 不同名；严格比对 `response.model` 的客户端需留意。
- 未知模型返回 503 `model_not_found`（server_error 型，会诱导客户端重试）而不是 404；`middleware/distributor_model_not_found.go` 的 `abortNoRoutableModel` 在 v1.3.0 只有测试调用、无生产调用点。
- 渠道 216 的每日额度触发上游 429，网关按 `upstream_rate_limit_retry_limit=1` 切到 224/226 成功；Gemini 原生入口落到 Claude 协议渠道（217/211/205）时返回 503 并自动 failover 到 121。两类都是既有路由与渠道配置行为。
- `count_tokens` 不产生消费日志行。
- `TRUSTED_PROXIES` 为空，`logs.ip` 记录的是 Docker 网关 192.168.65.1，局域网与直连入口在日志中不可区分（既有决策）。
- 模型清单随上游模型同步任务持续增长：08:12 采样 495 条，14:1x 采样 520 条。
- 升级后 7 小时 `[ERR]` 752 行，升级前等长窗口 3,938 行；消费与错误比为 11,329/181 与 16,802/2,417，错误占比由 14.4% 降到 1.6%，无 panic。
## 未覆盖与保留项

- 恢复抽样未做完整索引重建（logs 20 个索引）与 post-data 最终阶段：共享磁盘负载下预期数小时，按窗口预算终止；数据阶段已逐表对账。下次可改用 `pg_restore --section` 或先跳过 logs 索引再做完整抽样。
- MySQL 方言本轮未跑。
- 多 agent 实测未覆盖：`previous_response_id` 多轮续接、`store`/`background` 参数语义、Responses 流式 function_call 增量与 `function_call_output` 回填、thinking 块缺失的反例、流式加工具调用、限流与超时路径、三库落账一致性、压测与长上下文。
- 隔离开发环境 `new-api-dev-isolated-new-api-1` 目前运行候选镜像 digest（门禁 B 后未切回 `DEV_NEW_API_IMAGE=new-api-local:dev`），待后续用本地 dev 构建重建。
- 桌面端 v1.3.0 安装包已随 Release 发布；Windows 与 Linux 真机验证边界沿用 CR-MYGO-DESKTOP-VALIDATION-2026-12-15。
