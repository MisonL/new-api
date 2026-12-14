# CR-MIGRATION-LOCK-TIMEOUT-2026-11-26

## 0. 原有行为

- `runDBMigration`（`model/main.go`）在启动时取迁移锁：
  - PostgreSQL：`pg_try_advisory_lock` 轮询，等待上限
    `MIGRATION_LOCK_TIMEOUT_SECONDS`（默认 120s）；
  - MySQL：`GET_LOCK(name, waitSecs)`；
  - SQLite：进程内 `sync.Mutex.TryLock`。
- 取锁失败（含等待超时）时只记一行 `database migration skipped`，随后
  **正常启动**。注释把超时归类为"可用性优先"的取舍。
- 锁身份由 DSN 规范化后哈希得到（`canonicalMigrationTarget`），规范化只处理了
  scheme 别名、凭据、端口默认值和 MySQL 连接目标串。

## 1. 已确认的问题

1. 超时后继续启动 = 在 migration 能否完成未被确认的 schema 上对外服务。
   若持锁方在长 DDL（大表建索引）中卡住，超时方会以缺列/缺索引状态接流量，
   运行时错误比启动失败难定位。
2. 锁身份对等价 DSN 写法不能归一：`localhost`、`127.0.0.1`、`::1`、大小写
   不同的 DNS 名分别得到不同锁键。两台 master 分别配置 `localhost` 与
   `127.0.0.1` 时会各自拿锁、并发迁移同一库。

## 2. 修改

- `runDBMigration`：未取到锁时记录日志并返回错误
  （`database migration lock %q is still held by another master after %d seconds...`），
  启动失败。持锁方崩溃时连接关闭、锁随之释放，重启即可成功；慢迁移可通过
  `MIGRATION_LOCK_TIMEOUT_SECONDS` 调大等待。
- `canonicalMigrationTarget`：PG 与 MySQL 的主机段统一经 `migrationLockHost`
  归一化——去尾点、转小写，`localhost`/`127.0.0.1`/`::1`/`[::1]`/全零 IPv6
  统一为 `loopback`。
- 同步更新 `acquireMigrationLock`、常量与日志清理测试的注释与预期：
  "取锁失败"从"跳过"改为"启动失败"。

## 3. 验证

| 命令 | 结果 |
| --- | --- |
| `go test ./model -run 'TestMigrationLock\|TestRunDBMigration\|TestAcquireMigrationLockOnPostgres\|TestLogIndexCleanup' -count=1` | ok |
| `go test ./model -count=1` | ok |
| 反向验证：`go test -overlay` 换回 HEAD 版 `model/main.go` 跑三个新用例 | 三个用例全红 |
| 真实 PG（隔离开发库 `newapi`@127.0.0.1，`NEW_API_TEST_POSTGRES_DSN`）：`TestRunDBMigrationFailsWhenPostgresLockTimesOut` | ok（持锁方 1s 超时后启动失败、未执行迁移；释放后重试成功） |
| 真实 PG：既有 `TestAcquireMigrationLockOnPostgres` | ok |

## 4. 行为变化与边界

- 行为变化：多 master 部署中，后启动的 master 在等待上限内等不到锁时现在会
  启动失败，而不是带着未确认的 schema 启动。单 master 或迁移很快时不受影响。
  编排层（如 compose `restart: unless-stopped`）会按策略重试。
- 未覆盖：MySQL 分支未在真实 MySQL 上跑本用例（`NEW_API_TEST_MYSQL_DSN` 未设置
  时相关用例跳过），MySQL 的 `GET_LOCK` 超时返回 0 走同一 `acquired=false`
  分支，语义由代码路径保证，**已覆盖语义，未覆盖真实 MySQL 环境**。
- 未覆盖：跨机器的 `localhost` 与 `127.0.0.1` 是否同一实例取决于部署；归一化
  的前提是"同一 master 主机上这两个写法指向同一服务"，多机部署时由运维保证
  DSN 指向一致的数据库身份。
- 生产实例（2026-09-08 构建）未部署本修改。
