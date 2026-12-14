# CR-RUNTIME-FLAG-RACES-2026-11-26

## 0. 范围与方法

- 采样时间：2026-11-26（+08），工作区 `dev`。
- 现象：管理员保存系统设置时，`model/option.go` 的 `updateOptionMap` 直接给
  包级 `bool` 全局赋值；请求 goroutine（鉴权、日志落盘、看板聚合、限流、
  敏感词检查等）同时读取同一变量，构成数据竞争。
- 复现：临时探针在一个 goroutine 循环写 `common.DataExportEnabled`、另一个
  循环读，`go test -race ./common` 输出 `WARNING: DATA RACE` 且用例失败。
  探针在修复后删除，固定用例为 `common/feature_flag_test.go`。
- 盘点依据：`model/option.go:updateOptionMap` 的 `boolValue` 分支与
  `common/constants.go` 的包级变量声明；只统计"运行时可被管理员改写"的
  开关，不包含启动期一次性初始化的常量。

## 1. 统一方案

新增 `common.AtomicFlag`（`common/feature_flag.go`）：内部 `atomic.Bool`，
`Load()/Store()` 两个方法，nil 接收者读为关闭（便于测试省去初始化）。

- 选型理由：每个开关只需把 `var X = true` 改成 `var X = NewAtomicFlag(true)`，
  读写点加 `.Load()/.Store(...)`，不新增 2N 个导出函数；`setting/ratio_setting`
  与 `setting/operation_setting` 已有 `atomic.Bool` + `Is/Set` 访问器的先例，
  本类型是同语义的集中写法。
- 迁移纪律：一次一批，每批单独回归；不改变任何开关的默认值与判定逻辑；
  迁移测试里直接赋值/读取全局的代码，与新 API 同步修改。

## 2. 盘点清单

### 2.1 第一批（已完成，提交 0893e0d81）

| 变量 | 写入点 | 读取点（抽样） |
| --- | --- | --- |
| `common.DataExportEnabled` | `model/option.go` updateOptionMap | `controller/misc.go` 状态接口、`model/log.go` 两处落盘判断、`model/usedata.go` 定时聚合、`main.go` 关停刷盘 |

### 2.2 待迁移：common 包（请求热路径风险高）

| 变量 | 说明 |
| --- | --- |
| `LogConsumeEnabled` | 每次写消费日志都读 |
| `RegisterEnabled`、`PasswordLoginEnabled`、`PasswordRegisterEnabled`、`EmailVerificationEnabled` | 登录/注册请求读取 |
| `GitHubOAuthEnabled`、`LinuxDOOAuthEnabled`、`WeChatAuthEnabled`、`TelegramOAuthEnabled`、`TurnstileCheckEnabled` | 登录入口读取 |
| `EmailDomainRestrictionEnabled`、`EmailAliasRestrictionEnabled` | 注册/邮箱验证请求读取 |
| `AutomaticDisableChannelEnabled`、`AutomaticEnableChannelEnabled`、`GroupModelRouteHelperEnabled` | 渠道自动化与路由读取 |
| `DrawingEnabled`、`TaskEnabled`、`DisplayTokenStatEnabled`、`DefaultCollapseSidebar` | 功能开关/前端配置 |
| `SMTPSSLEnabled`、`SMTPForceAuthLogin` | 邮件发送路径 |

### 2.3 待迁移：setting 系包

| 变量 | 包 |
| --- | --- |
| `MjNotifyEnabled`、`MjAccountFilterEnabled`、`MjModeClearEnabled`、`MjForwardUrlEnabled`、`MjActionCheckSuccessEnabled` | `setting` |
| `CheckSensitiveEnabled`、`CheckSensitiveOnPromptEnabled`、`StopOnSensitiveEnabled` | `setting` |
| `ModelRequestRateLimitEnabled`、`DefaultUseAutoGroup` | `setting` |
| `DemoSiteEnabled`、`SelfUseModeEnabled` | `operation_setting` |
| `WorkerAllowHttpImageRequestEnabled` | `system_setting` |

已具备原子语义、无需迁移：`ratio_setting.SetExposeRatioEnabled/IsExposeRatioEnabled`
（`atomic.Bool`）、`operation_setting.SetRateLimitAdminExempt`（`atomic.Bool`）。

### 2.4 非 bool 全局（单独设计，不与本批混做）

`EmailDomainWhitelist`（slice）、`SMTPServer/Port/Account/From/Token`、
`ServerAddress`、`WorkerUrl/WorkerValidKey`、`PayAddress`、`CallbackAddress`、
`EpayId/Key`、`Price`、`USDExchangeRate`、`MinTopUp`、`Stripe*/Creem*/Waffo*`
系列字符串与浮点。它们同样存在读写竞争，但需要整对象替换（指针/快照）而非
原子标量，迁移前先核对各处是否已经通过 `config.GlobalConfig` 快照读取。

## 3. 验证

- 修复前：`-race` 探针 `WARNING: DATA RACE`，用例 FAIL（本记录 §0）。
- 修复后：`go test -race ./common -run 'TestAtomicFlag|TestDataExportEnabledConcurrentAccess' -count=1` → ok；
  并发 Store/Load 2 万次无告警。
- 回归：`go test ./common ./controller ./model -run 'TestAtomicFlag|TestDataExport|TestUpdateOption|TestRecordTaskBilling|OptionGuard' -count=1` → 三包 ok；
  `go build ./...` → exit 0。
- 测试快照工具 `restoreBooleanOptionGlobals` 已同步：`DataExportEnabled`
  从 `*bool` 快照表移出，改为显式 `Load/Store` 恢复。

## 4. 边界

- 本批只消除了 `DataExportEnabled` 一条路径的竞争；§2.2/§2.3 列出的开关
  仍是普通 `bool`，在 `-race` 下依然可竞争。后续批次完成前，不能把"设置
  保存与请求并发"视为无竞争。
- 未覆盖真实高并发压测：验证是 `-race` 语义级复现，不是生产流量复现。
- 生产实例仍运行 2026-09-08 构建，本修复只在源码与隔离环境生效，部署与否
  由用户决定。
