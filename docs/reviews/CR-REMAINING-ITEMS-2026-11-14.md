# CR-REMAINING-ITEMS-2026-11-14

## 0. 采样与基线

- 分支 `dev`，起点 `HEAD` = `a69e3d453`（`CR-MULTIDIM-AUDIT-2026-11-13.md` 的收尾提交）。
- 采样时间：2026-11-13 深夜至 2026-11-14 凌晨。本机 macOS amd64，Go 1.27.4，PostgreSQL 15（隔离开发实例，一次性库）。
- 任务来源：`CR-MULTIDIM-AUDIT-2026-11-13.md` §2 记录的三个未处理项（classic 套餐额度精度、
  `quota_data` 唯一索引普通 `CREATE INDEX`、`-race` 门禁），用户指示全部处理。
- 工作区另有其他会话的未跟踪文件 `setting/sensitive_test.go`，未触碰。

## 1. 修复项

### 1.1 classic 套餐总额度两位小数精度损失

- 现象（上一轮按公式复现）：`quota_per_unit=500000` 时 `quota=12345` 回填为展示金额 `0.02`，
  不改动直接保存变 `10000`。根因：`AddEditSubscriptionModal.jsx` 回填走
  `quotaToDisplayAmount(...).toFixed(2)`，提交走 `displayAmountToQuota`，往返被两位小数截断。
- 修复：新增纯函数 `resolveSubscriptionPlanTotalAmount`
  （`web/classic/src/helpers/subscriptionPlanAmount.js`）：展示金额与回填值一致即视为未修改，
  提交库里的原始额度；只有金额真正变化才按展示值换算。弹窗记录 `originalTotalAmountQuota`
  与 `initialTotalAmountDisplay`，提交与"原生额度"提示均走该函数。
- 边界：输入框仍是两位小数。一个输入为 0 值的新建套餐、或管理员把额度改成
  "回填值恰好相等"的另一个值，都会按展示值换算；后者无法与"未修改"区分，属于展示精度本身
  的下限，未在表单上另加"原生额度"输入模式。
- web/default 无此问题：`subscriptions/lib/plan-form.ts` 直接以原生额度编辑表单值，不做货币往返。
- 验证：`web/classic bun test` 226 通过（新增 4 条）；反向验证——把实现改回无条件换算后
  `keeps the stored quota...` 用例失败（返回 10000），恢复后通过。

### 1.2 quota_data 唯一索引改为并发创建

- 现象：存量库上 `migrateQuotaDataUniqueIndexWithExecutor` 最后一步走 `executor.AutoMigrate`，
  gorm 对缺失索引发的是普通 `CREATE INDEX`，PostgreSQL 上整条语句持写锁；聚合表长期部署
  可达数百万行，启动迁移即一次写阻塞。
- 修复（`model/quota_data_migration.go`）：
  - 存在性改按最终状态判断（复用 `lookupIndexState`）：有效即跳过；PostgreSQL 上并发建索引
    中途失败留下的 INVALID 索引先 `DROP INDEX CONCURRENTLY` 再重建，否则
    `CREATE ... IF NOT EXISTS` 会因同名残留永远跳过，唯一约束失效。
  - `createQuotaDataBucketIndex`：PostgreSQL 用 `CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS`
    （列序取自模型声明，`Class != UNIQUE` 或表达式列直接报错）；其余方言走 migrator 普通 DDL。
  - 并发同名建索引撞车时按最终状态兜底判定，与 logs 索引路径一致。
- 验证：
  - SQLite 存量路径既有用例全过（合并、补列、唯一性）。
  - 真实 PostgreSQL 15（隔离实例一次性库 `newapi_test_pg_qdt_index`，用完即删）：
    事务内调用必须报 `CONCURRENTLY` 失败、事务外建出有效唯一索引、列序正确、重复桶被拒绝、
    二次迁移幂等。
  - 反向验证：把语句改成普通 `CREATE INDEX IF NOT EXISTS` 后，事务内不再失败，测试失败
    （`the unique index must be created with CREATE INDEX CONCURRENTLY`）；恢复后通过。

### 1.3 -race CI 门禁

- `repo-gates.yml` 新增 `race-tests` job：`go test -race -count=1 -timeout 20m ./service ./model
  ./relay ./relay/common ./relay/helper`。范围限定并发最密集的包；全仓 `-race` 一次性数十分钟，
  不进常规门禁。
- 竞态检测器会让进程以非零退出，无需额外失败判定；`-timeout 20m` 覆盖默认的每包 10 分钟
  （本机实测 service、model 单独在竞态检测器下各约 8 分钟，默认值会把慢误报成失败）。
- 本机同一命令实测结果见 §3。

### 1.4 接入 `-race` 时暴露的测试环境问题

- 首次带 `-race` 跑整包时 `service` 失败，两类原因均与竞态无关：
  1. 默认每包 10 分钟超时被触发。超时时正在运行的 `TestRelayErrorHandlerBoundsUpstreamErrorBodyRead`
     属于整包运行到最后才起跑的慢用例，单跑 0.9 秒；不带 `-race` 时整包在默认时限内完成。
  2. `TestChannelHealthConcurrentHalfOpenSelectionHasSingleProbe` 偶发 `redis_unavailable`。
     miniredis 用单条 goroutine 串行执行 Lua，32 个并发 `EVAL` 排队共享那次
     250ms 的命令超时；本用例单独跑通过，与 `TestChannelHealth` / `TestChannelConcurrency`
     同进程并发跑时 3 次中 2 次失败。
- 处理：CI 与本地命令统一加 `-timeout 20m`（覆盖慢，不掩盖失败）；该用例对"某竞争者
  连续三次都拿到 `redis_unavailable`"单独重试，重试仍不可用则明确失败，probe/busy 的计数
  断言不变。反向验证：把生产侧预留扰动成"永远不成功"后，用例在计数断言上失败
  （probe 期望 1、实际 0），证明重试没有吞掉预留失败。

## 2. 复核后不修

- Orca 计费 worker 的「任务按次计费日志额度与扣费分叉」与「任务按 usage 重算漏控制后缀」
  均未复现（见 `CR-MULTIDIM-AUDIT-2026-11-13.md` §2 与本轮补充追踪）：
  - 日志/扣费同源：`AdjustBillingOnSubmit` 全仓仅 `taskcommon.BaseBilling`（恒 nil）实现，
    `result.Quota` 恒等于 `info.PriceData.Quota`；模糊提交路径先回写再结算。
  - usage 重算的倍率取提交时冻结快照（`taskFrozenBillingContext`）；无快照的旧行回退
    `GetModelRatio`，其候选展开（`modelNameCandidates`）含控制后缀剥离，与提交时同源。

## 3. 验证记录

| 命令 | 退出码 | 摘要 |
| --- | --- | --- |
| `go test ./model -run TestQuotaData -count=1` | 0 | SQLite 存量路径全过 |
| `NEW_API_POSTGRES_TEST_DSN=... go test ./model -run TestQuotaDataUniqueIndexCreationIsConcurrentOnPostgres -count=1 -v` | 0 | 真实 PG 15，一次性库 |
| `./model` 反向（普通 CREATE INDEX） | 1 | 如预期失败于 CONCURRENTLY 判据 |
| `cd web/classic && bun test` | 0 | 226 通过、0 失败（新增 4 条） |
| `cd web/classic && bun run lint` | 0 | prettier 全过 |
| `cd web/classic && bun run eslint` | 0 | 0 error、5 warning（5 处均为未触碰文件的既有 unused eslint-disable） |
| `gofmt -l`（改动的 Go 文件） | 0 | 无输出 |
| `go vet ./...` | 0 | 无输出 |
| `./scripts/go-test-all.sh -count=1` | 0 | 68 个包 + 嵌套模块全部通过 |
| `go test -race -count=1 -timeout 20m ./service ./model ./relay ./relay/common ./relay/helper` | 0 | 5 个包全部 ok，0 条 DATA RACE；本机总耗时 7 分 24 秒 |
| `cd web/classic && bun run build` | 0 | 构建通过（仅既有 chunk 体积提示），Safari 兼容改写 0 个文件 |

## 4. 边界

- MySQL 的 `GET_LOCK` 迁移锁分支与 MySQL 在线 DDL 未对真实 MySQL 验证；MySQL 走
  migrator 普通 `CREATE UNIQUE INDEX`（5.7+/8.0 二级索引 INPLACE，允许并发 DML）为依据文档
  的推断，未实测。
- INVALID 索引清理分支未在测试里构造真实 INVALID 残留（需要超级用户改系统目录），
  依据 `lookupIndexState` 的既有用例（logs 路径）覆盖该判定。
- CI 改动未推送，GitHub Actions 实际运行结果未知。
