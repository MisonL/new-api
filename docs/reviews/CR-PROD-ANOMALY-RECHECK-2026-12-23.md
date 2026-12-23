# CR-PROD-ANOMALY-RECHECK-2026-12-23 正式服务异常复核与处置

采样时间：2026-12-23 11:20—12:20（Asia/Shanghai）。全部为只读排查：`docker inspect`、`docker logs`、`psql` 只读查询、`git` 只读比对。本轮未改生产配置、未重启容器、未写业务数据。

## 背景

用户报告「今天卡了一会，有一些报错」。前一轮已给出异常清单，本轮做三件事：确认已做的缓解是否真的生效、量化仍未闭环的问题、给出处置与不修的理由。

正式环境：容器 `new-api`（镜像 `ghcr.io/misonl/new-api:v1.3.0`，`26a29f38` 构建）、`postgres`、`redis`，compose project `new-api`。宿主机 PostgreSQL 的 `now()` 比宿主系统时钟快约 15 分钟，本文时间以容器日志的本地时间为准并注明。

## 一、Codex 动态头 503：配置级缓解已生效

- 现状（`channels` 表只读快照）：114、189、213 三个渠道的 `param_override.operations[].mode=pass_headers` 清单已包含 `X-Codex-Exclude`、`X-Codex-Exclude-Stream-Fields`，并追加了 `X-Codex-*`。
- 生效证据（`logs` 表，`type=5`，按小时聚合）：`status_code=503, responses Codex dynamic header passthrough unsupported ...` 最后一条出现在 12-22 15 时（本地），12-22 16 时至今共约 20 小时为零；`No available channel ...` 最后一条在 12-22 13 时（本地），此后为零。
- 边界：`X-Codex-*` 通配展开是 dev 能力（`fdfbe9350`），生产 v1.3.0 不支持，因此实际起作用的是那两个显式头名。客户端再新增动态头时仍会复发，长期解是发布 dev 的三档透传与选渠预检改动。

## 二、渠道 114 的 `prune_objects`：判定保留

- 现象：`status_code=503, responses opaque replay param override unsupported: channel #114 configures a param override that cannot preserve opaque encrypted Responses request bytes`。该检查在 dev 与生产是同一份代码（`controller/relay.go:1770`、`1826`，`git merge-base` 判定 `cecc5a8a2` 已在 `26a29f38` 之前）。
- 语义：这是**跳过该渠道**（`markResponsesCompatibilityChannelSkip`）而不是直接失败，只有当链路上没有别的渠道时才变成对客户端的 503。
- 只读覆盖核对（`channels.models` 拆分聚合，`status=1` 视为可用）：114 的三个模型都有其他启用渠道承接——`gpt-6.1-sol`（114、180、189、204、213）、`gpt-6.2-sol`（114、180、189、204、213）、`gpt-6.3-astra`（114、213）。
- 结论：不改 114。该 op 的职责是在中继前剥掉 `tools[].image_generation` 对象，删掉它会把「跳过渠道」换成「上游 400」，是更差的选择；且去掉后 114 对不透明加密回放请求的字节保持契约也不再需要。代价明确记为：带 `encrypted_content` 的 Codex 请求不会落到 114。
- 复核窗口内（26 小时）没有因该跳过导致的 `No available channel`，说明承接有效。

## 三、12:00 的第二次数据库停顿与账务影响

- 时间窗：12:00:35—12:01:29（本地），约 90 秒。`docker logs new-api` 中 `error settling billing: read funding reserve ledger: failed to connect ...` 28 条，`failed to record log` 18 条，另有 12:02 前后的 `quota_refund.go:295 SLOW SQL >= 200ms` 多条；11:11、11:16、11:19 已有 SLOW SQL 前兆。
- 直连失败形态：`172.24.0.4:5432 tls error: timeout / dial error: timeout`，即**建连**超时，不是服务端拒绝。
- PostgreSQL 自身健康（只读查询）：`max_connections=100`，当前后端 29 个（idle 23 / active 1），`Timeout` 等待 0，最长事务 0 秒，未接近连接上限，无 `too many clients`。
- 宿主机压力（同一时刻）：load 平均 736 / 615 / 590，swap 已用 20145M / 20480M（余 334M），`Virtualization.framework` XPC 进程占 13.8G RSS、197% CPU，另有 Parallels VM 与 magpie 进程持续高占用。new-api 与 postgres 容器都没有 CPU/内存上限（`HostConfig.Memory=0`、`NanoCpus=0`）。
- 判定：根因是宿主机内存/交换耗尽导致的 Docker VM 网络与 I/O 停顿，不是网关代码缺陷。生产 `SQL_MAX_LIFETIME=1800`（`deploy/compose/prod-env-exact.yml`），排除「连接被 60 秒强制回收」这一放大因素。

### 对账结果（只读）

- 28 笔结算失败的请求 ID、userId、channelId、tokenId、actualQuota 全部可从容器文件日志还原，并逐笔匹配到 `预扣费后补扣费` 信息行。
- 28 笔方向全为「补扣费」（实际消耗大于预扣费），即失败造成**少收**而非多收用户：合计 `＄0.134974`（67,487 quota 单位，按 `quota_per_unit=500000`），全部落在 userId 1（本人账号）、channelId 211、tokenId 5。
- 没有丢退款：本轮无「预扣费后返还扣费」方向的失败。
- 处置：**不写库补账**。理由：按 `docs/operations/pricing-maintenance.md`「历史修正必须同步的表」，一次修正要同步 `logs`、`users`、`tokens`、`channels`、`quota_data` 并重建 Redis 用户/令牌缓存；为 0.13 美元的少收承担这套生产写风险不划算，且受益方是账号本人。差额已留痕在本文与容器日志中，需要时可复算。

## 四、仍然开放的项

- dev 已修但生产未发布（`v1.3.0` = `26a29f38`，12-18 构建）：块级 `<thinking>` 提取（见 [CR-THINK-TAG-BLOCK-THINKING-2026-12-23.md](CR-THINK-TAG-BLOCK-THINKING-2026-12-23.md)）、Codex 动态头选渠预检与三档透传（`d5c976404`、`c7808485a`）、`reasoning_effort=max` 支持（`63910a576`、`9d1a6a1c4`）。发布需要用户明确授权。
- 宿主机内存与交换必须处理，否则 15:36、12:00 这类停顿还会重复出现；候选是把闲置的大 VM（Virtualization VM、Parallels VM）停掉或加内存，属于用户决策，本轮不动别人的进程。
- 容器日志保留窗口实测只回溯到 12-23 00:47（约 12 小时），12-22 15:36 那一批的原始行已滚掉；若要长期对账，需要依赖 `logs.other` 标记或外部日志归档。
- 生产 PostgreSQL/Redis 使用弱口令，建议轮换。另需说明：本轮一次 `docker inspect` 输出的 grep 过滤不当，把 `SQL_DSN`、`REDIS_CONN_STRING`、`SESSION_SECRET`、`CRYPTO_SECRET` 的明文打进了会话记录（未写入任何仓库文件、未发往外部服务）。建议轮换这四组值，并确认 PostgreSQL/Redis 只对 Docker 私网可见。

## 五、验证命令

```bash
# 渠道配置只读快照与模型覆盖
docker exec -i postgres psql -U <user> -d <db> -tA -c \
  "select id,name,coalesce(param_override,'') from channels where id in (114,189,213)"
# 503 签名按小时聚合
docker exec -i postgres psql -U <user> -d <db> -tA -c \
  "select to_char(to_timestamp(created_at),'MM-DD HH24'),count(*) from logs
   where type=5 and content ilike '%dynamic header%' group by 1 order by 1"
# PostgreSQL 连接与事务状态
docker exec -i postgres psql -U <user> -d <db> -tA -c \
  "select (select setting from pg_settings where name='max_connections'),
          (select count(*) from pg_stat_activity)"
# 结算失败与对账
docker logs new-api --since 90m 2>&1 | grep -E "error settling billing|预扣费后"
```

命令输出中的连接串、口令与密钥值均未记录进仓库文件；上面示例已用占位符代替。
