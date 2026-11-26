# CR-MODEL-RATE-LIMIT-ATOMIC-2026-11-26

## 0. 问题

模型限流中间件（`middleware/model-rate-limit.go`）的"仅成功请求"配额采用
"请求前预检、请求结束后按结果落账"两段式：

- Redis 版：预检 `LLen`，成功后 `LPush`；
- 内存版：预检 `Allow`，成功后 `Request`。

预检只统计已落账的成功请求，看不到正在处理中的并发请求。一批并发请求会在
任何一个成功请求落账之前同时通过预检，实际放行数可以远超阈值。

复现（`middleware/model_rate_limit_concurrency_test.go`）：
成功配额 3，16 个并发请求，各请求处理耗时 5ms：

- 修复前内存版放行 16/16，Redis 版放行 14-16/16；
- 修复后两版都严格放行 3/16。

总请求配额不受此问题影响：Redis 版用令牌桶、内存版用 `Request`，二者都是
单次加锁内的判定+写入，并发用例在修复前后均稳定通过。

## 1. 修复

### 1.1 内存版（`common/rate-limit.go`）

限流器新增占用簿 `reservationBook`：

- `AllowForRecord(key, max, duration, now)`：判定与占位在同一次加锁内完成；
  有效计数 = 窗口内落账条目 + 未结束占用。判定通过立即占位。
- `RecordReserved(key, ...)`：占用转为成功记录（写一条落账条目）。
- `ReleaseReserved(key)`：请求失败或异常时释放占用。
- 占用 10 分钟（`reservationTTL`）未被结束即视为悬挂（请求 goroutine 异常
  退出），按需回收；回收后落账返回 false，调用方不写一条没人占过的记录。

中间件在进入处理前持有一个占用，结束时：成功则落账、失败则释放；defer 兜底
释放，避免提前 return 把名额钉死。

### 1.2 Redis 版（`middleware/model-rate-limit.go`）

- 新增 `redisSuccessQuotaScript`（Lua）：一次 EVAL 内统计窗口内落账条目
  （解析时间戳判断是否滑出窗口）、统计挂起占用、判定阈值、占位并设置 TTL。
  分条 `LLen`/`LIndex`/`HSET` 之间的窗口是并发超发的来源。
- 新增 `redisSettleScript`（Lua）：一次 EVAL 内释放占用；成功时同时 `LPUSH`
  + `LTRIM` + `EXPIRE`。`HDEL` 与 `LPUSH` 分开发时，中间窗口会让其他请求
  看到"占用已减、记录未加"而多放行（`-race` 下实测放行 5/16）。
- 占用成员用 `UnixNano-计数器` 唯一 token，避免同纳秒落账互相覆盖。

失败请求只释放、不落账，仍保持原有语义：连续失败不消耗"仅成功请求"配额。

## 2. 验证

| 命令 | 结果 |
| --- | --- |
| `go test ./middleware -run 'TestMemoryModelRateLimit\|TestRedisModelRateLimit' -count=1` | ok |
| `go test -race ./middleware -run 'TestMemoryModelRateLimit.*AtomicUnderConcurrency\|TestRedisModelRateLimitSuccessQuotaIsAtomicUnderConcurrency' -count=3` | ok（修复过程中 Redis 曾因 HDEL/LPUSH 分条在 race 下放行 5 个，改为原子结算后通过） |
| `go test ./common -run 'TestAllowForRecord\|TestReleaseReserved\|TestRecordReserved\|TestExpiredReservations' -count=1` | ok |
| 反向验证：`go test -overlay` 换回 HEAD 版 `middleware/model-rate-limit.go` | 两个成功配额并发用例均红 |
| `go test ./middleware ./common -count=1` | ok |

## 3. 边界

- 内存版占用簿是进程内状态；多实例部署时每个实例独立计数（与内存限流器本身
  相同，生产使用 Redis 版）。
- 占用 TTL 固定 10 分钟：超过该时长的单请求（极少见）其成功结果不会被记入
  "仅成功"配额，只影响下一次预检的严格程度，不会导致误放行。
- 未覆盖真实 Redis 集群/网络分区：Lua 语义由 miniredis 覆盖，真实 Redis 的
  脚本执行与监控未单独压测。
- 生产实例（2026-09-08 构建）未部署本修改。
