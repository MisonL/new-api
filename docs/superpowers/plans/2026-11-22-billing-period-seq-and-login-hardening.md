# 订阅周期边界与登录面加固 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 收口第 24.4/25.4 节遗留的三类问题：订阅跨周期退款的秒级时间戳边界、Reserve 补充预扣的非幂等叠加增量、登录面（限流/时序/来源校验），并补真实 MySQL/PG/Redis 并发回归。

**Architecture:** 用「周期序号」取代秒级时间戳判断预扣归属；把订阅侧的 Reserve/回滚/退款统一走 `ApplySubscriptionDeltaOnce` 去重账本；登录面复用进程内计数器的既有模式，增加不存在用户的恒定耗时比较与按用户名失败节流，并对登录请求做 Origin 校验。

**Tech Stack:** Go 1.27.4 / Gin / GORM v2（SQLite/MySQL/PostgreSQL 三库）、React 18（无本轮改动）。

**Spec:** 本文件即设计文档；背景结论见 `docs/reviews/CR-MULTI-AGENT-REVIEW-2026-11-14.md` §24.4、§25.4。

## Global Constraints

- 业务代码 JSON 编解码统一走 `common.Marshal/Unmarshal`，禁止直接 `encoding/json`。
- 迁移语句必须三库兼容，不得写方言专用 DDL。
- 每个任务独立提交；提交前跑对应最小测试；每个修复都要有反向验证（去掉修复后探针必须失败）。
- 不触碰其他会话的未跟踪文件（当前为 `setting/sensitive_test.go`）。
- 全程中文；不推送。

## Review Focus

- 同一秒内「重置先于预扣」与「预扣先于重置」必须给出相反且正确的结果（周期序号区分，不靠时间戳）。
- 迁移前写入的预扣记录（reset_seq=0）必须回退到旧时间戳语义，不能把同周期退款误判成跨周期。
- Reserve 的 lost-ack 重试（首次已提交、只收到错误）不得重复扣费或重复退款。
- 登录失败路径对「用户不存在」与「密码错误」耗时一致；按用户名节流不能因上限把正常用户永久锁死。
- 跨实例：Redis 可用时键锁/限流语义不变；不可用时进程内互斥仍成立。

---

### Task 1: 订阅周期序号（reset_seq）

**Files:**
- Modify: `model/subscription.go`（struct 字段、重置自增、预扣记录冻结序号、三处跨周期判定）
- Modify: `model/main.go`（一次性回填迁移）
- Test: `model/subscription_reset_seq_test.go`（新建）

**Interfaces:**
- Produces: `UserSubscription.ResetSeq int64`（`reset_seq` 列）、`SubscriptionPreConsumeRecord.ResetSeq int64`（同名列）。
- Produces: `subscriptionResetAfterPreConsume(recordResetSeq, recordCreatedAt, subResetSeq, subLastReset int64) bool`。
- 判定规则：`recordResetSeq > 0` 时 `subResetSeq > recordResetSeq`；否则回退 `subLastReset > recordCreatedAt`。

- [ ] Step 1: 写失败测试（记录冻结序号、同秒重置先/后、重置自增、结算同秒、legacy 回退）
- [ ] Step 2: 跑测试确认失败（字段/判定缺失）
- [ ] Step 3: 实现字段、自增、冻结、三处判定与回填迁移
- [ ] Step 4: 跑 `go test ./model -run 'ResetSeq|CrossPeriod|Refund|PreConsume'` 通过
- [ ] Step 5: 反向验证（判定改回纯时间戳，同秒探针失败；恢复后通过）
- [ ] Step 6: 提交

### Task 2: Reserve 补充预扣幂等

**Files:**
- Modify: `service/billing_session.go`（Reserve/rollback/Refund 的订阅分支）
- Test: `service/billing_reserve_idempotency_test.go`（新建）

**Interfaces:**
- Consumes: `model.ApplySubscriptionDeltaOnce(scope, refId, component, requestId string, userSubscriptionId int, delta int64, allowOverage bool) (applied bool, err error)`。
- 去重键：`refId = BillingAttemptKey`；component 分别为 `reserve:<n>`、`reserve-rollback:<n>`、`extra-refund`、`pending-rollback`。
- 修复 Refund 中把 `RequestId` 当作预扣记录键的问题：预扣记录以 `BillingAttemptKey` 写入，退款必须用同一个键，否则跨周期守卫永远查不到记录。

- [ ] Step 1: 写失败测试（lost-ack 模拟：首次提交后返回错误，重试不得二次扣费/二次退款；退款使用 attempt key）
- [ ] Step 2: 跑测试确认失败
- [ ] Step 3: 实现幂等 Reserve/回滚/退款
- [ ] Step 4: 跑 `go test ./service -run 'Billing|Reserve|Refund'` 通过
- [ ] Step 5: 反向验证
- [ ] Step 6: 提交

### Task 3: 登录面加固

**Files:**
- Modify: `controller/user.go`（失败路径恒定耗时、失败节流、Origin 校验）
- Test: `controller/login_hardening_test.go`（新建）

**Interfaces:**
- Produces: `loginAttemptTracker`（进程内，按用户名计数，窗口 15 分钟，上限 5 次；成功即清零）。
- 用户不存在时执行一次固定 bcrypt 比较，耗时与密码错误路径对齐。
- Origin/Referer 存在且与请求 Host（含配置的 ServerAddress 主机）不一致时拒绝登录。

- [ ] Step 1: 写失败测试（不存在用户与错密码耗时同阶、超限后拒绝且返回同一错误文案、跨源 Origin 被拒、同源放行）
- [ ] Step 2: 跑测试确认失败
- [ ] Step 3: 实现
- [ ] Step 4: 跑 `go test ./controller -run 'Login'` 通过
- [ ] Step 5: 反向验证
- [ ] Step 6: 提交

### Task 4: 真实 MySQL/PG/Redis 并发回归

- 用 `NEW_API_TEST_MYSQL_DSN` / `NEW_API_TEST_PG_DSN` 复跑键锁与幂等探针；Redis 走隔离开发环境的真实实例。
- 记录命令、退出码与边界到 `docs/reviews/`。

### Task 5: 前端运行时探测（Playground 卸载、401 清缓存）

- 隔离后端 + `web/default` 开发服务器 + ego-browser：登录取会话 → 触发 401 → 换号登录 → 断言不读旧缓存；Playground 发流式请求后切路由 → 断言 SSE 连接关闭。

### Task 6: 文档与部署

- 更新 `docs/reviews/CR-MULTI-AGENT-REVIEW-2026-11-14.md` 追加本轮章节；基于最终 HEAD 重建隔离开发环境并核对 `--build-info`。
