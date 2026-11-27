# CR-SQL-STARTUP-RETRY-VS-PG-RECOVERY-2026-11-27

采样时间：2026-11-27 11:00 UTC 前后（+08 晚间），工作区 `dev`
（HEAD `f6cc45dbd`），生产容器 `new-api`（commit `4527d7666-litefix2`）与
`postgres`（postgres:15）。范围：优化清单 P3-11「compose SQL_STARTUP_RETRY
预算（10 x 2s）vs PostgreSQL 崩溃恢复窗口」。性质：纯评估，未修改代码、
未修改部署文件、未重启任何容器。方法：读码 + 生产只读查询与容器日志。

## 1. 结论

1. 预算语义（按当前工作区代码）：最多 10 次连接尝试、相邻两次间隔 2s，
   即最多 9 次休眠约 18s，加上每次连接/Ping 的耗时；只对 transient 连接类
   错误重试，认证/权限/磁盘等非 transient 错误立即退出。
2. 生产 PostgreSQL 有 3 次真实崩溃恢复记录（2026-11-23、11-24、11-26）：
   恢复开始到 `ready to accept connections` 为 0.03s–1.41s，redo 工作量
   0.00s–0.25s，回放 WAL 0.18MiB–2.61MiB。18s 预算约为观测窗口的 13–600 倍。
   当前写入速率下，检查点之间的 WAL 约 7.1MiB，恢复仍远低于 1s 量级。
3. 结构性最坏界：若检查点之间 WAL 逼近 `max_wal_size`=1GB，按实测回放速率
   （约 22MB/s）需约 46s，会超过 18s 预算；触发条件是持续约 3.4MB/s 的写入
   （当前约 24.7KB/s 的 140 倍），属批量写入/恢复场景。超预算时进程退出，
   由 `restart: always` 收敛，无数据损失，只有启动延迟。
4. 重要事实：这段重试代码**生产未部署**。生产二进制 `4527d7666` 没有该重试
   （`git show 4527d7666:model/main.go` 只有 `chooseDB`），运行中的容器环境
   也不含 `SQL_STARTUP_RETRY_*`，`.env` 同样没有。因此本文的「预算」描述的是
   **部署当前代码之后**的行为；在此之前，生产首启的实际保障是 compose
   `depends_on: postgres: service_healthy`（PG 健康检查 `SELECT 1`）与
   `restart: always`。
5. 结论：不建议调整 10 x 2s。按本机实测与当前负载，预算充足；极端 bulk 场景
   靠重启收敛即可，调大预算收益有限。

## 2. 预算语义与代码证据

- compose 默认值：`docker-compose.yml:105-106`
  （`SQL_STARTUP_RETRY_ATTEMPTS=${...:-10}`、`SQL_STARTUP_RETRY_INTERVAL_SECONDS=${...:-2}`）。
- 实现：`model/main.go:259-342`。
  - `attempts` 与 `interval` 来自环境变量，默认 10 与 2s；
    `attempts<1` 归 1，`interval<0` 归 0（`:312-322`）。
  - 循环为 `attempt=1..attempts`，失败后先判 transient，非 transient 或
    最后一次立即退出（`:325-334`），transient 才 `time.Sleep(interval)`
    （`:339`）。因此休眠最多 9 次。
  - transient 判定（`:269-299`）：PostgreSQL SQLSTATE `08000/08001/08003/
    08004/08006/57P01/57P03/53300`，或错误文本含 `connection refused`、
    `database system is starting up`、`database system is in recovery mode` 等。
    恢复期间的 `57P03 the database system is starting up` 被覆盖。
  - 预算耗尽返回错误，`InitDB` 走 `common.FatalLog`（`model/main.go:373-375`），
    `FatalLog` 为 `os.Exit(1)`（`common/sys_log.go:31-37`），容器
    `restart: always`（`docker-compose.yml:24`）随后重启。
- `chooseDB` 的失败点确实是连接/Ping：`gorm.Open` 在
  `DisableAutomaticPing=false` 时对 ConnPool 执行 `Ping()`
  （`gorm.io/gorm v1.31.2 gorm.go:242-244`），postgres 驱动在
  `Initialize` 中 `sql.Open`（`gorm.io/driver/postgres v1.6.3 postgres.go:77-95`）；
  `newGormConfig`（`model/main.go:194-199`）未禁用自动 Ping。恢复期间
  连接被拒绝或以 57P03 失败，都会在重试循环内被观察到。
- 生产二进制差异：`git show 4527d7666:model/main.go` 只有 `chooseDB`
  （`:148`，调用点 `:200`、`:239`），无 `chooseDBWithStartupRetry`、
  无任何 `SQL_STARTUP_RETRY` 引用。生产容器环境（`docker inspect`）只有
  `SQL_DSN`，没有 `SQL_STARTUP_RETRY_*`，也没有 `LOG_SQL_DSN`。
  `.env` 同样没有该键。即当前生产的启动失败是立即 `FatalLog`。

## 3. compose 层

- `new-api` 依赖 `postgres` 与 `redis` 的 `service_healthy`
  （`docker-compose.yml:175-179`）；PG 健康检查为
  `psql -c 'SELECT 1'`，间隔 10s、超时 5s、重试 6 次、start_period 30s
  （`docker-compose.yml:228-233`）。
- 恢复期间 `SELECT 1` 因 57P03 失败，容器保持 starting/unhealthy，
  `docker compose up` 会等待健康后才启动应用。若依赖被判定 unhealthy，
  compose `up` 会以依赖失败结束（该分支未在本机实测，属 compose 文档行为）。
- 守护进程级重启不重放 `depends_on`：主机重启后两个容器各自按
  `restart: always` 启动，应用可能先于 PG 就绪。此时应用侧的重试预算
  （部署当前代码后）才是保护；在此之前的生产版本靠 Docker 重启收敛。
- `deploy/compose/dev-isolated.yml:76-80` 同样使用 `service_healthy`，
  未设置 `SQL_STARTUP_RETRY_*`（走代码默认值）。

## 4. 实测 PostgreSQL 崩溃恢复窗口（生产日志）

命令：`docker logs postgres --since 720h`，过滤
`database system was|redo starts|redo done|ready to accept connections|shutting down`。
窗口内与恢复相关的真实事件：

| 时间（UTC） | 类型 | redo 区间 WAL 量 | redo 耗时 | 恢复开始到 ready |
| --- | --- | --- | --- | --- |
| 2026-11-23 04:57:47 | 崩溃恢复（未正常关闭） | 2.61MiB（28/9121CD30 -> 28/914B92F0） | 0.25s（日志 elapsed） | 1.41s |
| 2026-11-24 00:29:21 | 崩溃恢复（上次 00:23:12 中断） | 176B | 0.00s | 0.03s |
| 2026-11-26 02:47:24 | 崩溃恢复（上次 02:35:14 中断） | 202KiB（29/148B6CF0 -> 29/148E9808） | 0.05s | 0.12s |
| 2026-11-26 02:35:14 | 正常关闭后启动 | 无恢复 | - | 启动即就绪 |
| 2026-11-26 09:25:42 | 正常关闭后启动 | 无恢复 | - | 启动即就绪 |

另有一条非恢复类事件：2026-11-08 05:20 起因磁盘满（`could not write lock
file "postmaster.pid": No space left on device`）连续启动失败。该错误不在
transient 名单内，重试预算对这类故障本就不适用（快速失败 + 重启循环），
符合设计边界。

## 5. WAL 规模与最坏界

- 生产 PG 参数（`show`）：`checkpoint_timeout=5min`、
  `max_wal_size=1GB`、`min_wal_size=80MB`、`shared_buffers=128MB`、
  `full_page_writes=on`、`wal_level=replica`、`checkpoint_completion_target=0.9`、
  `wal_compression=off`、`synchronous_commit=on`。数据库大小 14GB，
  PGDATA 15GB，`pg_wal` 目录约 705MB。
- 当前检查点进度（`pg_controldata`）：最新检查点 `29/C04D2B48`，
  redo 点 `29/C0375C98`，两者相差约 1.36MiB，即上次检查点以来 WAL 很少。
- WAL 生成速率：
  - 累计：`pg_stat_wal.wal_bytes=2,873,394,182`，统计重置于
    2026-11-26 02:47:25，至采样 116,168s，约 24,735 B/s。
  - 瞬时：15s 内 LSN 从 `29/C06839E8` 到 `29/C06C3A98`，262,320B，
    约 17.5KB/s。
  - 按 5 分钟检查点计，检查点间 WAL 约 24.7KB/s x 300s = 7.1MiB，
    与 `pg_controldata` 的 1.36MiB（刚过检查点）量级一致。
- 回放速率：2026-11-23 的 2.61MiB / 0.124s（redo starts -> redo done）
  约 22MB/s（CPU 计入，未含数据页随机读）；2026-11-26 的 202KiB / 0.05s
  约 4MB/s（小 WAL 下固定开销占比高）。
- 最坏界：检查点间 WAL 达到 `max_wal_size`=1GB 需要约
  1GB / 300s = 3.4MB/s 的持续写入（当前 24.7KB/s 的约 140 倍），
  典型来源是批量迁移/数据恢复。按 22MB/s 回放，1GB 约 46s，超过 18s 预算；
  此时应用退出，`restart: always` 在 PG 就绪后重启成功，代价是启动延迟，
  不是数据损坏或长时间不可用（PG 自身恢复完成即接客）。

## 6. 覆盖与边界

- 未做崩溃注入：没有重启或杀死生产 PostgreSQL / 应用；恢复时长全部来自
  生产容器的真实历史日志事件。
- 全部查询为只读（`psql SELECT/show`、`pg_controldata`、
  `docker logs`、`docker inspect`）；未修改 compose、`.env` 或容器。
- `depends_on` 在守护进程重启时不重放、compose 遇 unhealthy 依赖时 `up`
  失败，均为机制性说明，未在本机实测这两个分支。
- 预算数字按当前工作区代码计算；生产二进制 `4527d7666` 尚无该代码，
  因此「预算是否够」只对部署当前代码后的行为有意义。
- 只覆盖 PostgreSQL 路径；MySQL/SQLite 共用同一重试函数，错误匹配按驱动
  文本/SQLSTATE，未单独实测。
- 1GB WAL 回放时间是由 2.61MiB 样本线性外推，未实测大 WAL 场景，
  未计入数据页随机读与 fsync 抖动。
