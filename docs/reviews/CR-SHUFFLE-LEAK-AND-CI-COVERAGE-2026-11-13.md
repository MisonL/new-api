# CR-SHUFFLE-LEAK-AND-CI-COVERAGE-2026-11-13

## 0. 采样与基线

- 分支 `dev`。采样时本地 `HEAD` = `origin/dev` = `de782da26bf0b6e3a8bb568ae1fa74ad8f19cd62`；
  `origin/main` = `51074ac3736288ee664966e0a2109e9580d86fcf`。
- 采样时间：2026-11-13。本机 macOS amd64，`GOTOOLCHAIN=go1.27.4`。
- 工作区另有其他会话的未跟踪文件 `setting/sensitive_test.go`，未被修改、未提交，也未参与任何结论。
- 起点：上一轮 `CR-CI-GATES-GREEN-2026-11-12` 刚把 Repo Gates 跑绿。本记录是随后对"项目还有哪些问题"
  的评估与收口。

## 1. 发现

### 1.1 会话世代用例把共享 DB 句柄换成私有库（`model`）

`model/user_stale_password_snapshot_test.go`（两处）、`model/user_password_epoch_atomic_test.go`
在 `t.Cleanup` 里执行 `DB = openTestDB(t, &User{})`，而不是还原调用前的句柄；
`model/user_session_epoch_test.go` 干脆没有任何还原。

`openTestDB` 每次调用都生成独立 DSN，且只迁移调用方列出的模型。`TestMain` 把 `DB`/`LOG_DB`
指向迁全 12 个模型的共享库。上述 cleanup 之后，全局 `DB` 永久变成只有 `users` 表的库，
同进程后续依赖 `logs`/`channels`/`perf_metrics` 的用例全部报 `no such table`。

引入者：`d99158a69`、`17d706fb1`、`96abbd9f9`（作者日期 2026-11-06 至 11-10，2026-11-12 入库），
即上一轮推送的内容。`CR-MULTI-AGENT-AUDIT-FIXES-2026-09-26.md` 里"`model` seed 1..100 全过"
的结论在 09-26 当时成立，被这批新测试打破了。

证据：

| 命令 | 结果 |
| --- | --- |
| `go test ./model -run '<泄漏用例>/<日志审计用例>' -shuffle=S`，S=1,2,4..8 | `TestRecordTopupLogStoresAdminOnlyAuditFields` 报 `no such table: logs` |
| 同上，S=3（泄漏者排在后面） | 通过 |
| `go test ./model -shuffle=S -count=1`，S=1..10 | 10/10 失败，119 个不同用例 |
| 同上加 `-skip` 排除 4 个泄漏用例 | 0/10 失败 |
| `go test ./model -count=1`（文件顺序，CI 形态） | ok |

### 1.2 阶梯计费用例的 cleanup 覆盖整张映射（`setting/billing_setting`）

`TestDeepSeekV4LegacyProductionExpressionUpgrades` 的 cleanup 把 `billingSetting.BillingExpr`
写成只剩两项的固定表，后续用例查不到的模型全部退化。`go test ./setting/... -shuffle=S` S=1..5
全失败。其余三处（`TestMiniMaxM3...`、`TestGrok45...`）保存并还原原映射，无此问题。

### 1.3 `relay/channel` 的 doRequest 用例依赖别的用例初始化 client

`doRequest` 走 `service.GetHttpClient()`。包里只有部分用例自己调用 `service.InitHttpClient()`，
`TestDoRequestRecordsUpstreamTimingOnBodyRead`、`TestDoRequestCapturesStandardProviderRequestId`、
`TestDoRequestRecordsUpstreamEndOnCloseWithoutRead` 三个用例单独 `-run` 或排在最前时
`client` 为 nil，`doRequestWithClient` 空指针 panic。

### 1.4 CI 覆盖缺口

- `repo-gates` 的 go-tests 只按文件顺序执行，上面三类泄漏都到不了 CI。全量 `./...` 带 `-shuffle=1`
  在本仓库会失败（`relay/channel` panic）。
- `tauri-build` 的 `push` 只监听 `main` 与 `feat/desktop-tauri2-migration`。dev 相对 main 有 18 个
  `desktop/` 提交（12 个直接改 `src-tauri` 源码或测试），在 dev 上从未构建。
- `desktop/tauri-app/package.json` 的 `test:rust` 只跑 `--test runtime_support`（31 个）。
  `acl_resolution`（3 个）与 `window_bounds`（4 个）从未在 CI 执行。

### 1.5 复核后不改的两项

- `pr-check.yml`：2026-10-16 以 `pull_request_target` + `peakoss/anti-slop` 负责 PR 反垃圾，
  `CR-MULTI-ROUND-AUDIT-2026-10-16.md` §10（`848268f7b`）补写权限是刻意决策。当前工作全部走 dev
  直推，该 workflow 近期不触发，但按上游 fork 接受 PR 时它是唯一防线，不当作死代码删除。
- `model/user_cache.go` 的 `updateUserCache` 仍是非原子的三条 Redis 命令（整对象 HSET 跳过
  `Quota`/`SessionEpoch`，再 HSETNX `Quota`、HSET-greater `SessionEpoch`）。读者在两条命令之间
  看到额度 0 的窗口仍在。修法会改动所有额度增减共用的热路径，留作独立任务（同
  `CR-CI-GATES-GREEN-2026-11-12.md` §3）。

## 2. 修复

| 提交 | 内容 |
| --- | --- |
| `ed259503e` | 四处测试改用 `previous := DB; DB = openTestDB(...); t.Cleanup(func(){ DB = previous })`；`BillingExpr` 还原进入前的完整映射 |
| `237c7b8c7` | `relay/channel` 的 `TestMain` 调用一次 `service.InitHttpClient()` |
| `91406d103` | `repo-gates` 新增 `shuffle-tests` job，执行 `./scripts/go-test-all.sh -count=1 -shuffle=1`；用固定 seed 而非 `-shuffle=on`，失败可原样复现 |
| `86159764d` | `tauri-build` 的 `push.branches` 加入 dev，paths 的 `web/**` 收窄为 `web/classic/**`（桌面产物只内嵌 classic）；`test:rust` 跑三个测试目标，CI 步骤限定 macOS 矩阵项；`dockerfile-contract` 新增 dev 触发用例 |

## 3. 验证记录

本地（2026-11-13）：

| 命令 | 退出码 | 摘要 |
| --- | --- | --- |
| `go test ./model -run '<4 个泄漏用例>' -count=1 -v` | 0 | 4 个用例全部 PASS |
| `go test ./model -shuffle=S -count=1`，S=1..31 | 0 | 全部通过（修复前 10/10 失败） |
| `go test ./setting/... -shuffle=S -count=1`，S=1..30 | 0 | 全部通过（修复前 S=1..5 全失败） |
| `go test ./setting/billing_setting -shuffle=1`（stash 回测试改动） | 1 | 10 个用例失败，反向验证成立 |
| `go test ./relay/channel -run '<3 个 doRequest 用例>' -count=1` | 0 | 单独运行均通过（修复前 panic） |
| `go test ./relay/channel -shuffle=S -count=1`，S=1..10 | 0 | 全部通过 |
| `./scripts/go-test-all.sh -count=1 -shuffle=1` | 0 | 68 个包 + 嵌套模块 `tools/relaykit-dto-compat` 全部通过 |
| `./scripts/go-test-all.sh -count=1` | 0 | 同上前置基线（修复 1.1/1.2 后） |
| `cd desktop/tauri-app && bun run test:rust` | 0 | acl_resolution 3、runtime_support 31、window_bounds 4 全部通过 |
| `node --test scripts/dockerfile-contract.test.mjs` | 0 | 19 通过、0 失败 |
| 同一命令删掉 `dev` 分支条目后 | 1 | 新增用例失败，反向验证成立 |
| `python3 -I scripts/compose-healthcheck-contract.test.py` / `compose-healthcheck-contract.py` | 0 | 分别通过；后者输出 dev-isolated 与 legacy-dev 两套均通过 |
| `node --test scripts/readonly-proxy-contract.test.mjs` | 0 | 6 通过 |
| `node --test scripts/frontend-bundle-versions.test.mjs` | 0 | 11 通过 |

反向验证之外的中途失败：`./service`、`./setting/...` 曾在与其他 `go test` 并发时出现失败，
单独串行重跑 `./service -shuffle=1..5` 全部通过；本记录中的 shuffle 结论全部来自串行运行。

## 4. 边界

- 以上全部是本地结论。`shuffle-tests` job 与 tauri-build 的 dev 触发要在推送后由 GitHub Actions
  实际运行确认；本记录不声称 CI 已绿。
- tauri-build 的 dev 触发会让三平台矩阵在 dev 的桌面相关提交上运行；`acl_resolution` 只在 macOS
  矩阵项执行，Linux/Windows 上仍只跑 `runtime_support`。`acl_resolution` 把 Target 显式钉为
  `MacOS`，跨平台一致性由代码保证，未在 Linux/Windows 实测。
- 未涉及 MySQL/PostgreSQL；本轮无三库差异相关改动。
- `updateUserCache` 的非原子窗口未修，见 1.5。
