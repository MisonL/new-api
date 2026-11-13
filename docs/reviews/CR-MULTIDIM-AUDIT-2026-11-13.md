# CR-MULTIDIM-AUDIT-2026-11-13

## 0. 采样与基线

- 分支 `dev`，起点 `HEAD` = `0d9089886`（本记录之前的 `CR-SHUFFLE-LEAK-AND-CI-COVERAGE-2026-11-13.md` 收尾提交）。
- 采样时间：2026-11-13。本机 macOS amd64，Go 1.27.4，Rust stable，PostgreSQL 15（隔离开发实例，一次性库）。
- 审查方式：5 个本地只读子代理（并发/错误处理、计费、安全、前端、依赖/CI）+ 6 个 Orca Codex worker
  （中继协议、计费、数据库、安全、前端、运维），全部只读。主代理对每条发现独立复核后再修复；
  未复现或复核推翻的条目不予修复，记录在 §4。
- 工作区另有其他会话的未跟踪文件 `setting/sensitive_test.go`，未触碰。

## 1. 修复项

| 提交 | 问题 | 验证 |
| --- | --- | --- |
| `0d2333a31` | 易支付回调验签后立即回 `success`、Stripe webhook 无条件 200，入账事务失败时支付平台已收到成功确认 | 两条用例；回退 handler 到无条件 200 后 `TestStripeWebhookReturnsServerErrorWhenFulfillmentFails` 失败 |
| `722785a1d` | 阶梯计费用量参数未夹非负，负 prompt_tokens 让 `len` 为负并选中更便宜阶梯 | `TestBuildTieredTokenParams_ClampsNegativeUsage`；回退后 `Len=-1` |
| `58f761bad` | SQLite 存量订阅计划表补 NOT NULL 列无默认值导致启动迁移失败；预填组/供应商部分更新被零值覆盖；分页 Count 错误被吞 | 前两条各有反向验证；Count 分支无具区分力测试（见 §3） |
| `5b1dcad6a` | 计费会话补充预扣回滚失败时 `NeedsRefund` 看不到这笔额度，退款早退 | 状态判定层用例；回滚失败的端到端故障注入未构造 |
| `2a320c752` | Gemini 流式审核拒绝被归为 `upstream_transport_interrupted`/502 且可重放；百度/旧智谱丢弃显式 `top_p:0` | 两条用例，回退后均失败 |
| `6b99875fa` | 迁移锁被另一 master 持有时直接跳过迁移并继续对外服务 | 真实 PostgreSQL 15 上两个用例（含双会话等待），去掉等待循环后失败 |
| `d64e44d4a` | classic 渠道列表请求失败卡加载态；搜索无请求序号；金额最小单位夹取对负数失效 | prettier、eslint 0 error、`bun test` 222 通过 |
| `1c40c3960` | 用户缓存处于「整对象 HSET 完成、HSETNX Quota 未执行」中间态时读到 Quota=0 | 新用例；回退后得到 0 而不是 250 |
| `3861a3730` | Rust 库单元测试（6 个）从未在 CI 执行 | `bun run test:rust` 6+3+31+4 全部通过 |
| `c33283479` | `POLLING_INTERVAL` 非数字静默变 0；SSRF 未拦 NAT64 Local-Use 前缀 `64:ff9b:1::/48` | 两条用例，后者回退后失败 |
| `51857471c` | tauri-build 的 push paths 不含 Go 源码，纯后端提交不触发桌面构建 | 契约 19/19；push 事件未在 CI 实测 |

### 1.1 由 `1c40c3960` 解释的偶发失败

全量回归首次运行时 `TestManageUserOverrideInvalidatesQuotaCache` 失败（期望 250，实际 0）。
本地计数：`controller` 包 `-count=50` 出现 1 次；全量 `-count=1` 连续三次未复现；
全量 `./scripts/go-test-all.sh` 出现 1 次。在临时副本里加诊断确认失败时用户缓存哈希有 7 个字段
但没有 `Quota`，即 `updateUserCache` 两条命令之间的中间态。修复后该路径回源数据库。

## 2. 复核后不修或未覆盖

- **更新页的套餐额度和输入框**（classic `AddEditSubscriptionModal.jsx`）：以显示货币保留两位小数
  回填，`quota=12345` 保存后变 10000（USD、`quota_per_unit=500000`）。已用公式复现，未在页面交互复现。
  同一表单内的显示/回存换算，需结合表单精度设计处理，未随手改。
- **realtime + 订阅**：本地子代理报 P1（`unsupported funding source: subscription`），但干净 HEAD 的
  `reserveFunding` 已有 `*SubscriptionFunding` 分支，该根因不成立；我构造的订阅探针因订阅行缺字段
  返回 500，**未验证成功，也未下结论**。Orca 计费 worker 未单列此条。
- **quota_data 唯一索引普通 CREATE INDEX 锁表**：启动迁移在大表上有锁表风险，处理方式涉及三库 DDL
  策略，留作独立任务。
- **任务按 usage 重算漏控制后缀**、**按次计费日志额度与扣费分叉**、**任务 Polling 等**：只读报告中
  存在，本轮未逐条复核，不计入已修复也不否定。
- **`go test -race` 门禁**：全仓仍无。本机 `go test -race ./service ./relay ./relay/common ./relay/helper`
  由子代理执行，退出码 0、0 条 DATA RACE，可作为加门禁前的可行性依据，未接入 CI。

## 3. 验证记录

本地（2026-11-13）：

| 命令 | 退出码 | 摘要 |
| --- | --- | --- |
| `go vet ./...` | 0 | 无输出 |
| `./scripts/go-test-all.sh -count=1 -shuffle=1` | 0 | 68 个包 + 嵌套模块全部通过 |
| `go test ./... -count=1`（三次） | 0 | 三次均无失败 |
| `cd web/default && bun run lint` | 0 | 0 error、22 warning |
| `cd web/default && bun run test` | 0 | 313 通过、0 失败 |
| `cd web/default && bun run typecheck` | 0 | — |
| `cd web/classic && bun run lint` / `bun test` | 0 | prettier 通过；222 通过、0 失败 |
| `cd desktop/tauri-app && bun run test:rust` | 0 | 6 + 3 + 31 + 4 全部通过 |
| `node --test scripts/dockerfile-contract.test.mjs` | 0 | 19/19 |
| `NEW_API_TEST_POSTGRES_DSN=… go test ./model -run TestAcquireMigrationLockOnPostgres` | 0 | 真实 PG 15 一次性库，两个用例通过，库用完即删 |
| `govulncheck@v1.9.0 ./...` | 0 | 可达漏洞 0 |
| `web/default` 与 `web/classic` 的 `bun audit --production` | 0 | 均无漏洞 |

## 4. 边界

- 支付渠道、Gemini/百度/智谱上游、真实 MySQL 均未连接；相关结论只覆盖本地合成输入与单测。
- MySQL 迁移锁的 `GET_LOCK(name, timeout)` 分支未对真实 MySQL 验证。
- Orca worker 与原任务共用同一工作树，审查期间工作区存在本轮的未提交改动；各 worker 已在报告中声明
  其结论基于当时代码，主代理以最终代码为准复核。
- CI 侧改动（shuffle job、tauri-build、Rust 测试）尚未推送，GitHub Actions 实际运行结果未知。
