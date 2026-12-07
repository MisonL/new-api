# CR-FULL-REVIEW-2026-11-29

采样时间：2026-11-29（+08）。对象：`dev` 分支 HEAD `554027262`（审查开始时），
完全隔离开发环境 `new-api-dev-isolated`（镜像 commit `554027262-dirty`，
2026-11-29T02:26Z 重建）。方法：四个 Claude 子代理并行审查（源码缺陷、运行
环境、构建测试矩阵、安全依赖）加两个 Orca Codex worker 独立交叉审查（源码、
环境与接口）。所有 P0/P1 结论由主审独立复核后才采信；未复现的断言按推翻处理。
全程只读，生产容器 `new-api`（`4527d7666-litefix2`）未被触碰，未做任何
会产生真实上游费用的中继请求，未读改 `setting/sensitive_test.go`。

## 1. 结论摘要

- 构建与测试矩阵全绿：`go build ./...`、`go vet ./...`、`go test ./... -count=1`、
  `web/default` 的 lint/build/typecheck、`web/classic` 的 lint/build 与
  `test:node`（176 过）、`go mod tidy -diff`（无 diff），10 条命令退出码 0。
- 运行环境无功能性异常：版本一致（`-dirty` 仅来自他人未跟踪测试文件）、三容器
  健康零重启、迁移成功、日志无 panic/fatal、鉴权拒绝符合 AGENTS.md 第 5 节。
- 安全面 P0 为零：govulncheck（按生产工具链 go1.27.4）符号级可达漏洞 0；
  前端生产依赖 `bun audit --production` 0；最近提交无硬编码凭据；Actions 全部
  SHA 钉版。
- 修复 4 项确认缺陷（§2），另保留 1 条回归用例钉住一条被推翻的 P1 断言（§3）。

## 2. 已修缺陷

### 2.1 Responses 能力默认表仍漏 openai adaptor 渠道类型（潜伏回归，本批修复）

`defaultSupportsResponsesCapability`（`dto/channel_settings.go`）只含
OpenAI/Azure/Codex 与 F1 补齐的六类原生实现，遗漏了经 OpenAI adaptor 中继的
13 个类型：OpenRouter(20)、Xinference(47)、Agnes(58)、OpenAIMax(6)、
OhMyGPT(7)、Custom(8)、AILS(9)、AIProxy(10)、API2GPT(12)、AIGC2D(13)、
360(19)、FastGPT(22)、LingYiWanWu(31)。这些类型复用 openai adaptor 的
Responses 转换/URL/响应处理，F1 闸门上线后会被当作协议不兼容而跳过（仅剩
503），与 2b1a8dd61 修复的六类是同一漂移。生产只有 type1/14，无现网影响。

已修：能力表补入上述 13 类；新增
`TestResponsesCapabilityDefaultCoversEveryOpenAIAdaptorChannelType`，遍历
55 个渠道常量、解析 `ChannelType2APIType`→`GetAdaptor`，凡使用 OpenAI
adaptor 的类型都必须默认 Responses-capable——以后新增渠道类型漏配能力表会
直接变红。反向验证：临时删除补表块后两个用例变红，恢复后全绿。

### 2.2 rerank 哨兵缺口 6 个 adaptor（F3 同类残留）

codex、coze、jimeng、replicate、baidu_v2、submodel 的
`ConvertRerankRequest` 返回裸错误，`relay/rerank_handler.go` 因此落到
`convert_request_failed` + SkipRetry，高优先级的不支持渠道会阻断向低优先级
兼容渠道换渠。其余 7 个"未带哨兵"的 adaptor（ali、cohere 有真实转换；
cloudflare、jina、moonshot、siliconflow、openai 透传）属误报。

已修：6 处改返回 `fmt.Errorf("%w: ...", service.ErrProtocolConversionUnsupported)`
（与 F3 写法一致）；表驱动测试由 19 个渠道扩到 25 个。反向验证：把 coze
改回"断开 errors.Is 链但保留导入"的实现后其子用例以断言失败变红（第一次
反向验证因删除导入变成编译失败，已重做），恢复后全绿。

### 2.3 工具历史审计无单条长度上限（存储放大，条件可达）

`e5bc1baf6` 的审计把请求体里的 role 与 tool_call id 原样写入
`logs.other.tool_history_audit`；`appendAuditCapped` 只限条数（50），不限
单条长度。生产 `ERROR_LOG_ENABLED=true`（`docker exec new-api printenv`
实读），已认证用户可构造带工具标记、含超长 id 的请求并让上游回 4xx，
使接近请求体上限（默认 128MB）的内容被持久化，重试成倍放大。该代码尚未
进生产二进制，部署后即生效。

已修：`relay/common/tool_history_audit.go` 新增单条 128 字节上限
（UTF-8 rune 边界截断，附 "..."），50 条上限不变，最坏约 120KB（`<`
等字符经 Go JSON 默认 HTML 转义膨胀 6 倍，单值实测 788 字节 × 150
条；此前记为"约 19KB"未计转义）。新增用例
覆盖超长 id、多字节字符截断、短值不变与整体 JSON 大小；反向验证去掉截断
后用例变红。

### 2.4 classic 登出漏清 default 写入的 `playground_parameter_enabled`

default 前端在 localStorage 写三个 playground 键（含参数开关），
`clearPlaygroundData` 全清；classic 的 `clearPlaygroundStorage` 只清
CONFIG/MESSAGES。两个前端同 origin，从 default 切到 classic 登出会留下
参数开关，下一个登录的账号继承。已修：classic `STORAGE_KEYS` 补
`PARAMETER_ENABLED` 并在清理函数中移除；新增单测，反向验证去行后变红。

## 3. 复现失败的断言（已推翻）

子代理断言：F2 的 `SetRetry(-1)` 补偿在 auto 分组 + 跨组重试 +
RetryTimes=0 时会被 `resetNextTry` 吞掉后置自增，retry 残留 -1，
优先级推进被 clamp 浪费，低优先级兼容渠道不可达（期望 200 实际 503）。

复核：按完全相同的条件构造端到端用例（auto 分组、跨组重试、RetryTimes=0、
claude P20、openai P10、首跳不经快照），当前代码返回 200 并经 openai 成功
（`use_channel=[6901,6902]`）。原因是优先级索引按"排除已用渠道后的剩余
候选"重算，-1 被 clamp 后目标仍是剩余的下一层，推进没有被浪费。该用例已
保留为正式回归用例 `TestEmbeddingFailoverSurvivesCrossGroupRetryReset`。

## 4. 确认但未修改（附理由）

- **default 的 `auth.reset` 不清 `uid`**（Codex 运行 worker 报告）：属实，
  但后端 `setupLoginWithResult` 恒返回 `data.id`，前端正常 OAuth 登录都会
  写入新 uid；只有"后端不回用户载荷"的旧式回调才走 `finalizeLogin` 兜底，
  而该兜底依赖残留 uid 恰好等于会话用户（`/api/user/self` 强制
  `New-Api-User`）。在 reset 中清 uid 会破坏唯一可用的同账号兜底场景，
  不同账号场景两种做法都失败。正确修法是让后端响应始终携带用户，或为兜底
  提供会话级身份端点，属架构变更，本轮不做。
- **i18n 动态键门禁逐行扫描**：`web/scripts/i18nDynamicKeys.mjs` 按行匹配，
  跨行 `t(\n'key'\n)` 会被漏检。属门禁盲区，改扫描器需处理注释与误报，
  单独任务处理。
- **F2 错误文案暴露渠道协议类型**（503 文案含 "the native Claude Messages
  protocol"）：无密钥/内部地址，信息价值低，保留可诊断性。
- **文本日志不转义 CR/LF**、**桌面端 CSP 偏宽**、**`pull_request_target`
  写权限**：均为既有面，非本批改动；记录为加固建议。
- **前端开发链 hono 7 条公告**（`shadcn > @modelcontextprotocol/sdk >
  @hono/node-server > hono`，override 钉在修复版以下）与 **classic 把
  katex 直接依赖 override 降到 ^0.18.11**（当前无公告）：依赖策略调整，
  单独处理。

## 5. 验证

```bash
go build ./...                                   # exit 0
go test ./controller ./relay ./relay/common ./dto ./common -count=1   # exit 0
cd web/classic && bun test src/helpers/playgroundStorage.test.js      # 3 pass
```

构建/测试矩阵（审查时 HEAD 554027262，由子代理执行）：`go build ./...`
48m56s、`go vet ./...` 9m11s、`go test ./... -count=1` 7m21s、
default lint 327s（22 warning、0 error）/build/typecheck 769s、
classic lint 48s/build 655s、`test:node` 176 pass、`go mod tidy -diff` 无
diff，全部退出码 0。

安全：govulncheck v1.9.0、`GOTOOLCHAIN=go1.27.4`，符号级 "No
vulnerabilities found"；前端 `bun audit --production` 0；cargo audit 2 条
（cookie 私有特性未启用、url `origin()` 未被调用，判定不可达）。

## 6. 未覆盖边界

- MySQL / PostgreSQL 方言门控测试未启用（无对应测试实例；默认路径只覆盖
  SQLite）。运行环境结论来自本机 Docker VM，不能外推到生产。
- 未发起任何 `/v1/*` 真实中继请求（隔离库含生产渠道密钥副本），端到端
  协议行为由 httptest 用例覆盖。
- 未做浏览器交互验证；`web/default` 页面渲染未验证（3001 加载 classic）。
- 生产部署后行为未验证：生产二进制 `4527d7666` 不含本仓库任何本轮修复。

## 7. 后续优化（同日追加）

- **i18n 门禁跨行漏检（已修，`38a00604e`）**：扫描器改为先剥离块注释、
  再对整段文本匹配，`t(\n'key'\n)` 与跨行 labelKey 均被收集。实跑
  `i18n:coverage` 覆盖键从 3806 升至 4273（6 种语言全部存在），门禁通过；
  反向验证回退旧实现后新增两用例变红。
- **依赖 override（已修，`620a57251`；classic katex 部分已回退）**：default
  的 hono 提到 4.13.16 并新增 `@hono/node-server@2.1.6`，`bun audit` 7 条
  → 0。classic 的 katex 曾同步提到 ^0.19.0（实际 0.19.1，audit 0，宿主
  lint/build/单测通过），但镜像构建的前端打包版本一致性检查失败：
  `web/classic/vite.config.js` 的 `mermaidVendorPlugin` 把 mermaid 预构建
  产物整目录拷入 `dist/vendor/mermaid`，其中内嵌 katex 为 0.18.x，与
  0.19.1 不一致（原 ^0.18.11 override 正是为对齐该产物）。已把直接依赖与
  override 都回退为 ^0.18.11（声明对齐现实，无已知公告）；宿主重跑 classic
  构建与 `scripts/frontend-bundle-versions.mjs` 检查通过，镜像重建恢复。
- **三库覆盖补跑**：用开发隔离 PG 新建临时库跑 `go test ./model`
  （`NEW_API_POSTGRES_TEST_DSN`），476s 退出码 0，25 个 PG 门控用例
  实跑 PASS（序列漂移、行锁、并发 DROP INDEX、迁移锁等）；用本地
  `mysql:8.4` 临时容器跑 MySQL 门控用例，4 个用例实跑 PASS。临时库与
  容器已清理。§6 中"MySQL/PG 未覆盖"的边界因此关闭。
- **i18n 注释剥离的字符串盲区（第二轮审查发现，已修）**：`38a00604e` 的
  `stripBlockComments` 不区分字符串与注释，`web/default` 的
  `prompt-input.tsx` 里 `accept.includes('image/*')` 会被当作块注释开头，
  其后到文件尾整段被清空，6 个 `t()` 键（`Upload files`、`Submit` 等）静默
  漏检；`i18n:coverage` 仍以退出码 0 通过。已改为字符串感知的剥离（单双
  引号遇换行退出、模板串保留，转义字符跳过），新增两个回归用例（字符串含
  `/*` 无 `*/`、撇号/转义后仍收集），`i18n:coverage` 覆盖键 4273 → 4279，
  真实文件收集结果与旧扫描器一致。
- **工具历史审计的解析内存放大（第二轮审查发现，已修）**：`1ea588865` 的
  128 字节单值上限只限制持久化体积，不限制分析成本——按消息数分配的
  7 个等长切片与逐条 role/id 字符串拷贝会随请求体线性放大（实测 5MB /
  20 万条消息约 100MB 分配）。已加解析前上限：请求体 > 4MiB 时只落
  `skipped=body_too_large`（`message_count` 为 0，未解析），消息数 > 2048
  时落 `message_count` 与 `skipped=too_many_messages`；第三轮再补单消息
  `tool_calls` > 1024 时落 `skipped=too_many_tool_calls`。日志侧跳过审计
  也会被记录。新增
  4 个用例（两处跳过、恰在条数上限、日志包含跳过审计），反向验证断开
  体积守卫后用例因断言失败变红。
- **classic katex 的跨范围 override（部分关闭）**：`rehype-katex`/
  `micromark-extension-math` 声明 `^0.16.0`、`mermaid` 声明 `^0.18.0`、
  `@lobehub/streamdown` 声明 `^0.18.1`；回退到 0.18.11 后与 mermaid/
  streamdown 相符，仍越过 rehype-katex/micromark 的 ^0.16 声明，属既有
  基线（default 同样如此），运行时探针转换正常，暂不改 scoped override。
- **第二轮审查的其余确认项**：
  - `truncateAuditValue` 非法 UTF-8 退化（已修）：gjson 不校验 UTF-8，
    请求体带 `\xff` 等非法字节时旧循环会把整个值退化为 `"..."`；改为
    丢弃非法字节、保留其后合法内容，新增用例（非法首字节后 200 个 a、
    短值清理不加省略号）。
  - 跨组重试用例补 `use_channel=[6901,6902]` 断言：原用例只断言 200 与
    调用计数，渠道选择顺序反转时仍会通过；反向验证把 6901 优先级从 20
    降到 5 后断言以 `["6902"]` 失败，恢复后绿。
  - 推翻：子代理称"`b9fea4f0e` 文档记录了尚未落地的 i18n/katex 修复"。
    复核 `git show b9fea4f0e:docs/...`：该时点文档记录的是当时已落地的
    `38a00604e` 与 `620a57251`，子代理把当前工作树内容误当 b9 时点内容。
  - 测试隔离：异步退款串场（已修）：`BillingSession.Refund` 在 `gopool`
    上异步退还预扣，测试结束还原/关闭 `model.DB` 后迟到的退款会写到下一个
    测试的库并留下错误日志行。整包 `go test ./controller` 复跑 3 次中 2 次
    失败，失败用例在 `TestRelayTerminalErrorAttemptLogsKeepOriginalUpstreamText`
    （多出两条预扣退款失败行）与 `TestRelaySuccessLogHasNoToolHistoryAudit`
    （成功路径出现错误行）之间漂移（`116004fd4` 引入的既有问题）。已加
    `service.WaitPendingRefunds`（调度前 Add、闭包结束 Done），并在
    `setupChannelControllerTestDB` 清理时先等退款排空（上限 10s）再还原
    句柄；新增等待接口用例（未完成超时 false、放行后 true）。修复后
    controller 整包连跑 3 次全绿（此前 3 次 2 败），service 包 41.6s 通过；
    异步退款的生产行为不变。
- **日志 CR/LF 注入（推翻）**：`logger/logger.go` 的 `logHelper` 已对每条
  日志调用 `common.SanitizeLogLine`（`common/log_sanitize.go:15`），把
  CR/LF 替换为字面量；子代理"写入点未转义"的结论不成立，无需改动。
- 仍保留：桌面端 CSP 收紧（需运行时验证，改动风险大于收益）、F2 错误
  文案保留协议细节（可诊断性优先）、default 的 22 条 react-hooks eslint
  warning（非错误，修复涉及组件重构，单独任务）。

## 8. 第二轮运行环境审查（2026-11-29 晚）

对象：`new-api-dev-isolated` compose project（new-api / postgres / redis）。
本轮审查时容器镜像为 `2fa134bd3`（2026-11-29T13:38Z 重建）；14:53Z 与
15:12Z 又各重建一次，第三轮审查时已是 `de4826e37`（15:12Z，StartedAt
15:16:53Z），见 §9。方法：Claude 子代理只读审查
（docker inspect/logs/exec 只读、curl GET、psql/redis-cli 只读），另派
Orca Codex worker 独立复核。全程未发 `/v1/*` 中继、未写接口、未触碰生产
容器；审查探针 `psql -U postgres` 在 PG 留下一条 `FATAL: role "postgres"
does not exist`，为审查副作用，非环境缺陷。

结论：P0 与 P1 均为零。已验证（采样时刻 2026-11-29T14:4xZ，容器
`2fa134bd3`）：build-info 与当时 HEAD 一致（`-dirty` 仅来自他人未跟踪
测试文件）、healthy 零重启、启动日志无 panic/fatal、迁移按序完成
（main 11.4s、main-log-cleanup 3ms）、PG 15.17 表与索引抽样正常、
Redis PING/键前缀正常、`/api/status` 无密钥泄漏、未登录/伪造 Cookie/仅带
`New-Api-User` 三种请求均 401、SPA fallback 与 `/api/*` 404 语义正确、
compose 显式目录变量与 project 标签齐全、端口仅绑 127.0.0.1、secret 均
已设置且互不相同、`theme=classic`（3001 不能用于 default 前端验证）。

P2 加固建议（未改动，记录备查）：隔离 PG 以超级用户 `root` 连接（同实例
还有临时测试库）；Redis 无 `maxmemory` 且 `noeviction`；隔离库驻留 9 张
生产数据副本备份表（`channels_backup_prodcopy_*` 等，680MB，logs 622MB）；
`/data` 挂载目录残留旧版本日志与 pprof；bind 目录属主依赖 Docker Desktop
虚拟化（迁 Linux 需 user 映射）；`TRUSTED_PROXIES=auto` 信任容器网段
（仅自有容器，风险低）；应用日志文件 644 可收紧；Redis 无持久卷（仅
rateLimit 键，可接受）；容器内监听 0.0.0.0:3000 仅容器网络可达。

边界：未停服验证 Redis 不可用降级路径；未用真实登录会话验证
`middleware.UserAuth` 的会话态分支（代码 `middleware/auth.go:215-224`
核对一致）。

Codex worker 独立复核（同对象）结论一致：P0/P1 未发现；证据为 docker
ps/inspect、docker logs、`/new-api --build-info`、`curl --path-as-is`、
psql 只读目录查询与 Redis PING；F1/F2/F4 以现有测试复核通过（
`TestChannelType2APIType*`、`TestResponsesPreflight*`、
`TestEndpointProtocolUnsupportedClassification` 等）。其 P2 提示：镜像
build-info 带 `-dirty`（来源是工作区脏状态，需发布前确认），本次已核实
`-dirty` 仅由他人未跟踪测试文件 `setting/sensitive_test.go` 造成。未覆盖
维度：真实 `/v1` 中继、Redis 故障注入降级、default 主题实际加载、生产
环境验收。

## 9. 第三轮全维度审查（2026-11-30 凌晨）

对象：源码 HEAD `de4826e37`（重点 `b9fea4f0e..de4826e37` 八个提交）与
同版本容器（15:12Z 重建，StartedAt 15:16:53Z）。五路：Claude 三路（源码
增量、运行环境、构建测试矩阵）+ Orca Codex 两 worker（源码、运行态）。
Codex 源码 worker 发现工作树有主审未提交的修复，改用 `git show` 快照审查
冻结对象，口径正确。

### 9.1 本轮修复

- **`WaitPendingRefunds` 超时后复用 `sync.WaitGroup` 会 panic（P1，`fcf9ce5d8`）**：
  超时等待会在 WaitGroup 上留下挂起的 waiter，下一轮 `Add` 使计数归零时
  唤醒它即 panic `sync: WaitGroup is reused before previous Wait has
  returned`（标准库 /tmp 最小复现 3/3）。任何"超时后再等待"的调用方都可能
  打断整个测试二进制；`pkg/perf_metrics.WaitPending` 有同一模式（既有，
  未改，记录备查）。改为计数 + 空闲通道：超时只放弃 select，不留注册状态；
  新增复用用例（200 轮 Add/Done + 超时后再次等待），反向验证退回 WaitGroup
  实现后用例变红。
- **单消息 `tool_calls` 绕过条数上限（P1，`76aa056e7`）**：一条 assistant 消息可
  携带海量 `tool_calls`，4MiB 请求体实测分配约 168MB（40 倍）。新增
  `tool_calls` 计数上限 1024，超限落 `skipped=too_many_tool_calls` 不物化；
  新增两条用例（超限跳过、恰在上限仍分析），反向验证去掉守卫后变红。
- **`truncateAuditValue` 合法 U+FFFD 被误丢、非法字节拼接两段内容（P2，
  `76aa056e7`）**：改用 `utf8.DecodeRuneInString` 判定，size 1 才视为非法字节并
  以 `?` 占位（不再拼接）；合法 U+FFFD 原样保留；用例覆盖 `a\xffb`→`a?b`
  与含 U+FFFD 的长值。
- **文档口径（P2，`fcf9ce5d8`）**：§7/§8 的镜像 commit、采样时刻与
  `body_too_large` 分支 `message_count` 为 0 的表述按实况修正。

### 9.2 结论与边界

- 运行环境（Claude + Codex）：P0/P1 为零；build-info 与 HEAD 一致、
  healthy 零重启、迁移按序、401/404/SPA 语义正确、资源平稳（RSS 随 GC
  波动、线程恒 8）。P2 新增观察：logs 表 622MB 无清理配置、PG 数据目录在
  `/Volumes` bind mount 上 I/O 偏慢（该环境不宜做性能基准）、容器 root
  运行、应用日志无大小轮转；Codex 提示生产容器绑定 `0.0.0.0:13000`
  （外部可达性未验证，属既有部署事实）。
- 构建测试矩阵：9 条命令全部退出码 0（go build/vet/test、mod tidy -diff、
  default lint 0 error/22 warning、i18n 4279 键、typecheck、classic lint、
  node 测试 180/180、playgroundStorage 3 项）。
- i18n 状态机：928 个源文件新旧扫描器对比 lost=0、gained=6（均为真实键）；
  报告的反向风险（JSX 撇号 + 同行字符串 `'image/*'`）已在既有用例覆盖判定
  为无实际损失，保留为已知边界。
- Codex 源码 worker 独立交叉复核（冻结 `de4826e37`）确认上述三项缺陷：
  WaitGroup 复用 panic（约 20 万轮探针复现）、单消息 3 万 `tool_calls`
  分配约 19.7MB、合法 U+FFFD 被丢弃；并确认 `76aa056e7`/`fcf9ce5d8`
  已覆盖。i18n 除 928 文件新旧键集对比外，另用 TypeScript AST 对
  4279 个 <=300 字面量 `t()` 调用比对，漏收/误收均为 0；katex 的
  package.json、bun.lock、node_modules 与 dist vendor 均为 0.18.11，
  打包版本脚本退出 0。
- 未覆盖：真实 `/v1` 中继、Redis 故障注入降级、default 主题实际加载、
  MySQL/PG 门控方言测试（本次未启用）、生产验收。生产仍为 `4527d7666`。

## 10. 第四轮复核（2026-11-30）

对象：最终 HEAD `80350576f` 与同版本容器（01:08Z 构建、09:12 重建）。
四路：Claude 源码/运行态复核 + Codex 源码/运行态复核；主审另跑
`relay/common`、`service`、`controller` 两轮（全绿）与 `i18n:coverage`
（4279 键通过）。

- **P1（Codex 源码复核发现，已修）：`tool_calls` 单条上限可跨消息累加**。
  4MiB 内构造 55 条 assistant 各 1024 个调用（body 3.95MB）时 `Skipped`
  为空，实测单次 `AnalyzeOpenAIToolHistory` 分配约 16MB（主审复现；
  56 条 body 超限后由体积守卫兜底）。已补总调用数上限 4096：超限落
  `skipped=too_many_tool_calls`，复测同输入 8MB（主体为 body 解析成本）。
  新增两条用例（超总量跳过、恰在总量仍分析），反向验证去掉总量守卫后
  用例断言失败变红。
- **推翻（Claude 源码复核）：gjson `Get("#")` 计数可被畸形数组绕过**。
  对 18 种畸形形态（裸 token、缺逗号、连续逗号、混合对象等）实测，
  `Get("#")` 与 `Array()` 长度全部一致——`Array()` 与计数走同一解析，
  不会物化被跳过的 token；该断言不成立。
- 运行态（Claude + Codex）：P0/P1/P2 均无新发现。版本 hash 与 HEAD
  一致、`-dirty` 仅他人未跟踪文件、healthy 零重启无 OOM、迁移 completed、
  401/404/SPA 语义正确（含 `--path-as-is` 与路径变体探针）、PG 五表与
  47 个索引抽样正常、Redis 认证后 PONG、RSS 正常回落、端口仅 127.0.0.1、
  日志轮转配置正确；与上一轮日志逐份对比无新异常。
- 其余 P2 记录：截断值实际上限为 131 字节（128 + "..."）、非法字节占用
  截断预算（均为已测试语义）；`pkg/perf_metrics.WaitPending` 的
  WaitGroup 同模式既有隐患（仅进程收尾调用，未改）。
- 边界：未覆盖真实 `/v1` 中继、写接口、Redis 故障注入、MySQL/PG 方言
  门控、长期内存趋势、生产验收。生产仍为 `4527d7666`。

## 11. 第五轮审查（2026-11-30 中午）

触发：升级开发服务（远端无新提交、本地不落后 348）后按要求做全维度全场景审查。
方法：Codex 运行态 worker、Codex 源码 worker（首次会话工具失效空转，已停并
重派；重派后完成）、Claude 构建测试矩阵；主审补跑运行态未覆盖项。对象冻结
`763b0fe3b`。

- 结论：P0/P1/P2 均未发现。源码 worker 实跑 `go test ./relay/common ./service
  ./controller`、`-race` 目标用例与 i18n 测试全部通过，核对审计各上限
  （4MiB/2048/1024/4096/非法字节/U+FFFD）与 pendingRefund 计数+idle 通道。
- 构建矩阵 9 项全绿：`go build ./...`（91 包）、`go vet ./...` 零告警、
  `go test ./...` 91 包 0 FAIL（controller 57.8s 一次通过）、`mod tidy -diff`
  无差异、default lint 0 error/22 warning、i18n 4279 键、typecheck 通过、
  classic 180/180、`-race` 退款用例 4 次 PASS。全仓测试耗时 32 分钟系机器负载
  （load 峰值 270、多会话并行），非代码问题。
- 运行态：healthy 零重启、迁移完成、`/api/status` 200、`/api/healthz` ok、
  401/404/SPA 正确；主审补跑 PG 计数（channels 22/users 10/tokens 17/
  options 48/logs 413273）与 Redis 认证 PING（PONG、dbsize 2），无数据损坏
  迹象。重建时 Docker Desktop 对旧容器报 "did not receive an exit event"，
  旧容器 SIGKILL 退出、临时容器卡在 Created，主审删除临时容器并重新 start，
  现无残留容器，属本机 Docker 运行时事件，非应用缺陷。
- 未覆盖：真实 `/v1` 中继、写接口、MySQL/PG 方言门控、真实多库、生产验收。

## 12. 第五轮补充发现（2026-11-30）

原第一轮源码 worker 在停止后补交报告，提出 P1：`ChannelTypeAIProxyLibrary
(21)` 映射到 `APITypeAIProxyLibrary (7)` 并返回 ok=true，但
`relay/relay_adaptor.go` 的 `GetAdaptor` 已无该分支（aiproxy 包早已删除），
任何 type=21 渠道的文本中继都会以 `invalid api type: 7` + SkipRetry 失败；
`controller/model.go` 本身已显式跳过该类型。

主审复核成立（映射与 adaptor 分支的代码事实 + `relay_info.go:461` 忽略 ok
直接把 7 交给 handler）。修复采用 F4 的 fail-closed 口径：从
`ChannelType2APIType` 删除该映射，type 21 与其他无中继协议的类型一样返回
(-1, false)。覆盖测试由"47 个映射"改为"46 个映射 + 9 个显式不登记"；
另加结构守卫 `TestEveryMappedAPITypeHasAdaptor`：凡映射成功的 APIType 必须
有 adaptor，防同类"映射在、adaptor 没了"的缺口再现。两处均反向验证：
恢复旧映射后两条用例分别以"has no chat relay protocol"与"maps to api type
7 without an adaptor"失败。

验证：`common`、`relay`、`controller` 全量通过。该问题为既有潜伏缺陷
（adaptor 删除时未同步清理映射），不是本轮任何提交引入。

## 13. 优化收尾（2026-11-30 晚）

按"能优化的都优化好"收拢五处可验证的小缺陷，每项均为先复现、再修复、
后反向验证：

- **`7f45096fa` perf_metrics 等待原语复用 panic（既有缺陷）**：
  `WaitPending` 在 goroutine 里调 `sync.WaitGroup.Wait`，超时返回后 waiter
  仍挂着，之后再次调度样本并等待会 panic
  `sync: WaitGroup is reused before previous Wait has returned`（旧实现
  `-count=3` 内复现）。改为与 `service/billing_session.go` 一致的计数+
  空闲通道：超时只放弃 select，不留注册状态。新增
  `TestWaitPendingIsReusableAfterTimeout`（超时后 200 轮复用），旧实现下
  该用例以 panic 变红，新实现全绿；`-count=5` 目标用例与整包通过。
- **`3b3983672` i18n 扫描器 JSX 撇号边界**：`Don't` 的撇号被当成单引号串
  开头，与同行业余真实字符串的引号错位配对后，字符串里的 `/*` 被当成
  块注释开头吞到文件尾，丢掉后续 `t()` 调用（夹具
  `Don't use {'a/*b'}` 复现为 0 键）。改为撇号前一字符是标识符字符
  （字母/数字/`_`/`$`）时按撇号处理。928 个源文件旧/新扫描器对拍：
  literalT 4279、labelKey 65、MESSAGES 表值 80 三项 0 差异；
  `i18n:coverage` 通过；`web/tests` 该文件 14/14 绿。
- **`4f75db28c` 清理失效 eslint-disable**：lint 自身报告
  `model-mapping-editor.tsx:47` 与 `checkin-calendar-card.tsx:63`（配对
  enable 一并删除）未抑制任何问题；删除后 default lint 22 → 20 warning、
  0 error。剩余 20 条均为 `react-hooks/set-state-in-effect`，修复涉及组件
  重构，维持既有"单独任务"口径。
- **`4040957e5` 隔离环境 Redis 内存上限**：redis 原先只有 512m 容器限额、
  无 maxmemory，涨到 cgroup 上限会被内核 OOM 杀掉，缓存/限流计数/
  OAuth handoff 状态瞬间全丢。改为 `--maxmemory 384mb`
  且策略显式 `noeviction`（写满返回 OOM 错误显式失败，不静默逐出状态键）。
  重建 redis 容器后 `CONFIG GET`：`402653184` / `noeviction`，
  healthy；应用 `/api/status` 200。
- **`145417890` flush_all 测试跨轮残留（既有缺陷）**：具名内存库
  `file:perf_metrics_flush_all?mode=memory&cache=shared` 共享缓存跨
  `-count` 轮存活且连接未关闭，上一轮落盘行使下一轮"定时路径不得提前落
  当前桶"断言读到残留，`-count=2` 起必失败（旧实现同样失败，非本轮引入）。
  改为每轮独立 DSN 并在清理时关闭连接；`-count=5` 目标用例与 `-count=3`
  整包通过。

收尾验证：`go build ./...` + `go vet`（perf_metrics/service/controller）
通过；最小测试集 `go test ./controller ./model ./relay/common ./relay/helper
./service` 五包全 ok（21.8s / 15.6s / 0.1s / 23.4s / 23.5s）；classic
`test:node` 181/181；隔离镜像按 HEAD 重建
（`145417890fae63...-dirty`，dirty 仅来自他人未跟踪的
`setting/sensitive_test.go`），应用容器重建后 `--build-info` 一致、
迁移 1.59s 完成、零重启、healthy、`/api/status` 200。生产容器未触碰，
dev 领先 origin/dev 355 且未推送。

## 14. 跨轮测试泄漏清扫（2026-12-01）

以 `go test ./... -count=2`（完整输出落盘，避免 tail 截断）对
`1986fc589` 做跨轮验证，依次暴露五处既有测试隔离缺陷。每处均先以
`-count=2` 隔离复现断言失败，修复后再跑目标用例 `-count=5` 与整包多轮：

- **`b05813292` service 两处**：`setupWalletGuardTestDB` 用 `t.Name()`
  派生具名共享内存库且从不关连接，第二轮 AutoMigrate 后固定用户名/
  `aff_code` 的用户行仍在，Create 撞 `users.aff_code` UNIQUE（三个
  wallet 用例必失败）；`TestMain` 的 `:memory:` 单库跨轮存活而
  `truncate` 清理清单漏了 `subscription_plans`，两个以固定 id 播种计划
  的用例第二轮撞 PRIMARY KEY (1555)。分别改为每轮纳秒唯一 DSN + 关连接、
  补 `DELETE FROM subscription_plans`。service 整包 `-count=3` 通过。
- **`c549b0f2c` model**：`list_users_filter_test` 固定 DSN 且不关连接，
  固定主键的播种用户第二轮撞 `users.id` UNIQUE。改为每轮唯一 DSN +
  关连接；model 整包 `-count=3` 通过。其余 `t.Name()` 派生 DSN 的 model
  用例只建表/查询、不插固定主键行，整包多轮实证无残留。
- **`cbbc7e3d9` middleware/router 限流单例**：内存限流器是进程级单例。
  `TestMemoryModelRateLimitCountsOnlySuccesses`（成功配额 2、窗口 1 分钟）
  第二轮起首个请求即 429；`TestChannelNpmVersionOptionRoutesUseAdminAuth
  AndCriticalRateLimit`（关键限流 1 次/1 小时、键为 `CT`+ClientIP）第二轮
  首个请求 429。middleware 用例按同包既有做法换入新的
  `InMemoryRateLimiter` 实例；router 用例无法触及 middleware 私有单例，
  改为每次调用递增的包级原子计数器生成不同 ClientIP 第三段。注意：
  macOS 上 `time.Now().UnixNano()%250` 实测恒为 1（低比特被时钟粒度
  固定），时间不能当熵源，第一版修复因此仍失败，已改为原子计数。

终局验证：`go test ./... -count=2` 退出码 0，69 个包全部 ok、零 FAIL
（`/tmp/full_count2_final2.log`）。该批改动全部为测试文件，不改变运行时
行为。

补充（同日）：`-shuffle` 又暴露两处 model 包的顺序依赖——
`CacheQuotaData` 是进程级全局缓存，`RecordConsumeLog` 等日志路径会把桶
写进去，`TestSaveQuotaDataCacheKeepsFailedEntries` 与
`...RetriesFailedBatchOnce` 的"待重试计数"断言因此随测试顺序漂移
（期望 2/1，实际 3/2）。四个相关用例在播种前显式
`resetQuotaDataFlushState()`（`b75f31919`），断言不再依赖顺序。

追加验证：受影响五包（service/model/router/middleware/pkg/perf_metrics）
`-shuffle=11` 与 `-shuffle=22` 各一轮全部 ok；model 包另以
`-shuffle=1/42/20261201/7 × -count=2` 四个种子两轮全绿。

## 15. 主流 Agent 工具在开发环境的实测（2026-12-01）

按用户要求把生产当前启用的渠道拷入完全隔离开发环境，用真实 Agent CLI
端到端实测（对开发环境发 /v1 请求得到用户明确授权）。

### 15.1 渠道拷贝

- 生产 68 个渠道中 15 个启用（10 个 OpenAI 类型 + 5 个 Anthropic 类型），
  密钥明文存储（`sk-` + 48 字符）。经开发实例的 admin API
  `POST /api/channel/` 逐条创建（V2 严格写下 priority/weight 会被拒，
  V2 route scope 由创建自动播种；直接写库需要重启且不动 abilities）。
- 15/15 创建成功。其中 4 个（prod 114/171/180/225）的完整 settings 带
  Codex Profile 头策略，被新版校验拒绝（要求 param_override 配置无条件
  pass_headers 且至少透传 x-codex-*），回落最小载荷创建；其余 11 个
  完整载荷成功。原开发库 22 个旧渠道（过期快照）已置为 status=2 并重启，
  保证路由只落在生产启用集上。
- 开发库原缺 deepseek-v4.1-flash / grok-4.6 / step-5-preview 的倍率，
  按生产值补齐；`opencode-zen/claude-fable-5` 生产也未定价，按
  claude-fable-5 的 5/5 补齐以便测 Anthropic 路径。

### 15.2 工具实测结果

- **Claude Code 2.1.333**：经 `/v1/messages`（Bearer）流式/非流式、6 轮
  Write/Read/Bash 工具闭环、`/v1/messages/count_tokens` 全部通过
  （模型 deepseek-v4.1-flash，Anthropic 格式类型 14 渠道）。
- **Codex 0.172.0**：经 `/v1/responses`（wire_api=responses）纯文本与
  工具调用均能完成；非表达式计费模型（codex-auto-review）多轮全绿。
- **opencode 1.19.6 / qwen-code 0.29.1 / aider 0.86.2**：经
  `/v1/chat/completions` 文本与编辑闭环通过（aider 用 uv + Python 3.12
  安装，系统 Python 3.14 因无 distutils 装不上）。
- **gemini-cli**：经 `/v1beta/models/{model}:generateContent` 调用，
  修复前 500，修复后单轮与工具闭环均通过（见 15.3）。
- 跨协议补充：chat 工具调用（非流式与 SSE 增量）、两轮 tool role 回传、
  Anthropic 流式事件、count_tokens、`/v1/models` 均实测通过；消费日志
  （logs type=2）对 gpt-5.6-sol 的定额与 tiered 表达式重算一致
  （18824p×4 + 22c×20 = 32126，与落库 quota 相等）。

### 15.3 gemini-cli 暴露并修复的两个网关缺陷

- **`efc39f829` systemInstruction role**：Google 官方 SDK 的
  systemInstruction 带 `role:"user"`，Gemini API 接受；转换器只放行空/
  "system"，每个请求 500 `convert_request_failed`。现在接受
  ""/`system`/`user`，仍拒 `model`。裸 curl 可复现（带 role 500、省略正常），
  用例 `TestGeminiToOpenAIRequestAcceptsSystemInstructionRoleUser`。
- **`03360749f` thoughtSignature 回传**：gemini-cli 工具轮会把上一轮
  parts 原样回传，带 `thoughtSignature`（Gemini 思考链标识，不含内容）；
  转换器直接 500。现在转换到 OpenAI 时丢弃签名、纯签名空 part 跳过，
  仍拒 mediaResolution/videoMetadata。修复前工具轮必挂（首轮写出文件、
  第二轮 500），修复后 `--yolo` 工具闭环完成。用例
  `TestGeminiToOpenAIRequestDropsThoughtSignatureOnReplay`。

### 15.4 非网关问题与设计性行为

- **Codex 多轮 + tiered_expr 计费**：带 encrypted_content 的 Responses
  replay 在 `billing_expr_request.go` 被 fail-closed 拒绝（
  `tiered expression billing is unsupported for opaque encrypted Responses
  replay`，预先派发、不落 logs 行）。这是有意设计（表达式需要可读请求体，
  opaque replay 无法安全评估）；gpt-5.6-sol 配置了 tiered_expr，所以 Codex
  首轮工具执行后再带签名回传即被 400。非表达式模型不受影响。
- **上游侧**（非网关缺陷）：magpie-local（prod 211）的 OpenCode Zen 全部
  模型 401 "Missing API key"（本地服务缺上游凭证），故真实 Claude 模型
  当前不可用；grok-4.6 上游余额仅 RMB 0.004；step-5-preview / glm-5.3-flash
  上游返回 group 无模型。

### 15.5 环境改动清单（仅开发环境）

- 新增管理员 `agent-test-admin`（id 79，root）与令牌 `agent-test-token`
  （id 146，无限额度），供后续复测；生产启用 15 渠道已入 dev；
  旧 22 渠道 status=2；补齐 4 个模型倍率。生产容器未触碰。

## 16. 优化收尾：Agent 实测暴露的剩余问题（2026-12-01）

按"全部优化好"清理第 15 节遗留的两类问题：

- **`7613acdfe` tiered_expr 对 opaque 回放的全量拒绝过宽**：原守卫对任何
  带 `encrypted_content` 的 Responses 回放都拒绝表达式计费，使所有配置
  `tiered_expr` 的模型在 Codex 等 Agent 的工具轮中不可用。实际上只有
  `param(path)` 读请求体；`p/c/cr` 等 token 变量与 `header()` 在回放下
  都可得，结算复用预扣时冻结的 `RequestInput`。新增
  `billingexpr.UsesRequestParam`（AST 检测 `param()` 调用），守卫改为仅当
  表达式调用 `param()` 时拒绝；opaque 回放不再读取请求体。错误文案同步
  为 "tiered expression billing using param() is unsupported..."。
  `UsesRequestParam` 五例、守卫四例（含"非 param 表达式放行回放"）；
  `pkg/billingexpr`/`relay/helper`/`service` 三包回归全绿。
- **4 个渠道的完整设置恢复**：第 15 节中因新版 Header Profile 校验回落
  最小载荷的 dev 渠道 235/238/239/247（对应 prod 114/171/180/225），
  已用 SQL 恢复生产完整 `settings`，并按校验规则补无条件
  `param_override.pass_headers`（9 个头，含 session/thread/x-codex-*），
  未触碰 key。
- **Codex 多轮端到端通过**：修复后 Codex 0.172.0 用 `gpt-5.6-sol`
  （tiered_expr）钉到 #238（shenwenai.com-136，仅 pass_headers、
  无 prune_objects/strip_codex_encrypted_context）跑完整工具闭环，
  写出 `FULL_OK` 并回复 DONE，零 400/503。
- **渠道级约束（配置，不是缺陷）**：并非所有生产渠道都支持 opaque
  回放——#235/#239 的 `param_override.prune_objects` 会改写请求体，
  #247 的 `strip_codex_encrypted_context=true` 会剥离加密推理；
  这些设置与生产一致，选择 #238 这类纯 pass_headers 渠道即可。
  路由侧的"动态头缺失"判定也符合设计：回放轮若不带 Codex 头必须
  报 `x-codex-*`，不能伪造客户端身份。

验证：`go build ./...`、vet、三包回归通过；镜像按 HEAD 重建
（`7613acdfe-dirty`），容器 healthy、零重启、`/api/status` 200。

## 17. Agent 实测复测（2026-12-01 晚）

按用户要求重跑"拷贝生产启用渠道到隔离开发环境 + 主流 Agent 实测"。

### 17.1 生产启用集重同步

生产当前启用 11 个渠道（上午为 15 个）：114/121/160/171/205/217/221/222/223/226/227。
开发环境按渠道名同步：

- 7 个既有副本覆盖全部配置列（key/base_url/models/model_mapping/settings/
  setting/param_override/other_info/channel_info 等），对应 114→235、121→236、
  171→238、221→244、223→245、226→248、227→249。
- 4 个新建（经 admin API 创建以播种 V2 路由，再 SQL 覆盖完整配置）：
  250 agentrouter.org、251 api.tokenrouter.com-847、252 api.tokenrouter.com-136、
  253 straitapi.com，对应 prod 160/205/217/222。
- 8 个已不在生产启用的旧副本置为 status=2：237/239/240/241/242/243/246/247。
- Codex Profile 渠道（235/238/245/248/250）按当前校验补无条件
  `param_override.pass_headers`（9 个头，含 session/thread/x-codex-*）。
- `gpt-6.2-sol` 在开发环境补价格（沿用 gpt-5.6-sol 的 2.5/20），
  另补 `anthropic/claude-sonnet-4.6`、`anthropic/claude-sonnet-5`
  价格用于 Anthropic 直通探测。

### 17.2 路由与缓存语义（实测）

- **V2 权重播种**：新渠道加入已存在的 (group, model, priority) scope 时
  `route_weight_bps` 默认 0，V2 视其为不可路由。本次 SQL 同步后逐渠道
  按生产 priority（6–16）重建 `route_priority` 并统一权重 10000，
  恢复"高优先级先选、失败降级"的分层重试；验证：grok-4.6 先试 #245
  （上游余额不足 403）后降级 #248 成功，gpt-6.2-sol 先试 #250
  （上游 404）后降级 #238 成功。
- **内存缓存**：`REDIS_CONN_STRING` 非空时启动逻辑强制
  `MemoryCacheEnabled=true`（main.go 兼容旧行为），渠道/ability 从内存
  快照选择，`SyncChannelCache` 默认每 60 秒刷新。SQL 直改渠道状态/权重在
  刷新前对中继不可见；本地调试可用 `POST /api/channel/fix` 立即重建。
- Gemini 原生端点对 Anthropic 协议渠道返回
  `endpoint protocol unsupported`（按设计，未做协议转换）。当前生产启用集
  中 gemini 模型只在 #248（prod 226，Anthropic 协议），因此不额外提供
  OpenAI 协议渠道时 gemini-cli 在现网渠道集不可用。为验证转换链路，
  临时启用包含 gemini 模型的 OpenAI 协议渠道 #243，并仅对 `gemini-*`
  开放路由权重（非 gemini 权重 0），不影响生产渠道路由。

### 17.3 工具实测

- **Claude Code 2.1.333**：`/v1/messages` 流式、Write/Read/Bash 多轮工具
  闭环、`/v1/messages/count_tokens` 全部通过（deepseek-v4.1-flash）。
- **Codex 0.172.0**：`/v1/responses` 用 gpt-5.6-sol（#238）完成工具闭环；
  gpt-6.2-sol 首选 #250 上游 404 后自动降级 #238 成功。
- **opencode 1.19.6 / qwen-code 0.29.1 / aider 0.86.2**：OpenAI chat
  编辑闭环全部通过（deepseek-v4.1-flash）。
- **gemini-cli 0.71.1**：原生 `generateContent` 流式工具闭环通过
  （gemini-3.7-flash，经 #243）；上游模型偶发工具参数不全（write_file
  缺 file_path）后自动重试成功，属上游侧模型行为。
- **Anthropic 直通**：真实 Claude 模型经 #251/#252（prod 205/217）
  上游 403 Forbidden，属上游侧限制；Claude Code 改走 OpenAI 协议转换路径。

### 17.4 复测暴露并修复的网关缺陷

- **`f58759655` Claude 消息数组内的 system 角色**：Claude Code 2.1.333
  在 `messages[]` 里夹带 `role:"system"` 的环境提醒（`/v1/messages?beta=true`），
  Claude→OpenAI 转换只接受 user/assistant，导致 OpenAI 协议渠道首个请求必
  400「Claude messages[1] role "system" is not supported」，只能依赖客户端
  重试。现在按原位置把 system 角色的文本块转换为 OpenAI system 消息，
  非文本块仍显式拒绝。抓包证据：mynav 请求体 messages[1].role=system，
  顶层 system 为 2 个 text 块。

### 17.5 上游侧问题（非网关）

- mynav.website（#236）：glm-5.3-flash / deepseek-v4-pro 上游 group
  "国模" 无该模型（503）。
- agentrouter.org（#250）：gpt-6.2-sol 上游 404。
- tokenrouter（#251/#252）：anthropic/claude-* 上游 403 Forbidden。
- nameyn.shop（#245）：grok 上游余额 RMB 0.004 不足。
- api.hcnsec.cn（#249）：deepseek-v4.1-flash 请求挂起 90 秒以上。
- napi.kid1412.qzz.io（#244）：glm-5.3-flash 可用但响应约 108 秒。

验证：`go build ./...`、vet、controller/model/relay/common/relay/helper/service
最小回归全绿；镜像按 `f58759655` 重建，容器 healthy、`/api/status` 200；
重建后 Claude Code 带 system 角色的首个请求直接 200（不再 400）。

## 18. Agent 实测第三轮（2026-12-02）

按用户要求再次重跑"拷贝生产启用渠道 + 主流 Agent 实测"。

### 18.1 渠道同步

- 生产启用集与 12-01 晚相同（11 个渠道，priority 未变）。按名称重新同步：
  11 个开发副本整列覆盖（key 长度与生产逐一一致），Codex Profile 渠道
  （235/238/245/248/250）补无条件 pass_headers。
- 同步脚本按"不在生产启用集"处理，禁用了 Gemini 验证渠道 243；随后按
  仅 `gemini-*` 模型开放路由权重的方式重新启用（非 gemini 权重 0），
  与 17.2 节的脚手架一致。
- 全部启用渠道的 ability 按自身 priority 重建
  `route_priority/route_weight_bps`，并用 `POST /api/channel/fix`
  立即刷新内存缓存。

### 18.2 工具实测（全部通过）

- Claude Code 2.1.333：`/v1/messages` 流式，Bash+Write+Read 多轮工具闭环，
  `count_tokens` 200；带 `messages[].role=system` 的首个请求直接成功，
  无任何转换错误（`f58759655` 修复持续有效）。
- Codex 0.172.0：`/v1/responses` gpt-5.6-sol（#238）完整工具闭环，零错误。
- opencode 1.19.6 / qwen-code 0.29.1 / aider 0.86.2：OpenAI chat 编辑闭环
  全部通过（deepseek-v4.1-flash，#253）。
- gemini-cli 0.71.1：原生 `generateContent` 流式工具闭环通过
  （gemini-3.7-flash，#243）。上游模型仍偶发工具参数不全
  （write_file 缺 file_path、update_topic 缺 strategic_intent）后自动重试
  成功；抓包与代码核对确认转换器完整透传 functionDeclarations.parameters，
  属上游模型行为，非网关缺陷。
- 冒烟：OpenAI/Anthropic/Gemini 三协议各 200；`/v1/models` 137 个模型；
  本轮 type=5 错误日志为 0，中继响应全部 200。

### 18.3 结论

本轮未发现新的网关缺陷，12-01 的两项修复（Claude system 角色、Gemini
两个转换缺陷）均持续有效；剩余问题均为上游侧可用性/额度（见 17.5）。

## 19. 协议间转换场景实测（2026-12-02）

按用户要求补测不同客户端协议 × 上游渠道协议之间的转换。客户端：OpenAI Chat
`/v1/chat/completions`、Anthropic `/v1/messages`、OpenAI Responses
`/v1/responses`、Gemini 原生 `/v1beta/models/{model}:generateContent`；
上游：OpenAI 协议渠道（#253 straitapi、#238 shenwenai）与 Anthropic 协议
渠道（#249 hcnsec，均使用仅存在于对应渠道的模型，确保路由确定性）。

### 19.1 已通过的转换路径

- **OpenAI Chat → Anthropic 渠道**（Qwen3.8-27B，#249）：
  文本非流式/流式；工具调用非流式（tool_calls + 参数 JSON 正确）；
  流式工具增量（delta.tool_calls 拼接出完整参数，finish_reason=tool_calls）；
  `tool_choice` 指定函数；assistant tool_calls + tool 结果回传后再得文本答案。
- **Anthropic → OpenAI 渠道**（deepseek-v4.1-flash，#253）：
  文本非流式/流式（完整 SSE 事件序列 message_start/content_block_*/message_delta/message_stop）；
  工具调用 `tool_use` 与 `tool_result` 两轮回传；`tool_choice:{type:"tool"}`
  指定函数；`thinking` 参数映射为上游 reasoning，响应同时含 thinking 与 text 块
  （流式 block_start 依次为 thinking、text）。
- **OpenAI Responses → OpenAI Chat 渠道**（#253；Codex 在 #238 已覆盖
  完整工具闭环）：非流式文本；function_call 输出与参数正确；流式 SSE 事件
  完整（response.created/in_progress、output_item、output_text.delta、
  reasoning_text.delta、response.completed）。
- **Gemini 原生 → OpenAI Chat 渠道**（gemini-3.7-flash，#243）：
  单轮、流式与工具闭环（gemini-cli 已覆盖，见 §18）。
- **stop 序列**：OpenAI `stop` → Anthropic `stop_sequences` 与反向均返回
  200 并按停止原因结束（模型输出有随机性，未做逐字符截断断言）。

### 19.2 设计内的不可转换路径（fail-closed）

- Responses → Anthropic 渠道（#249）：503
  `responses protocol unsupported by channel type ... (type 14)`，
  不静默降级。
- Gemini 原生 → Anthropic 渠道（#248）：503
  `endpoint protocol unsupported: the native Claude Messages protocol
  does not support the Gemini native endpoint`。
- Responses → 未带 x-codex-* 头的 Codex Profile 渠道：503 要求无条件
  pass_headers 透传真实客户端动态头；Codex CLI 自带这些头可正常使用。
- OpenAI Chat `n>1` → Anthropic 渠道：显式拒绝（不静默只返回一个 choice），
  但当前返回 HTTP 500 `convert_request_failed`。这是客户端参数不支持，
  语义上更接近 400；属既有行为，本轮仅记录，未改动。
- 当前启用集中没有 Gemini 协议类型的上游渠道，OpenAI/Anthropic/Responses
  客户端 → Gemini 上游的转换路径本轮无可用渠道，未覆盖。

### 19.3 结论

四类客户端协议到两类上游协议的主要转换路径（文本、流式、工具、工具结果
回传、tool_choice、thinking、stop）全部实测通过；不可转换组合均为显式
fail-closed，未发现新的网关缺陷。唯一观察点是 `n>1` 拒绝的 HTTP 状态码
（500 而非 400），属既有语义，待产品决策。

## 20. Agent 覆盖补测：本机其余 CLI（2026-12-02）

针对「所有 AI agent 都测过了吗」，盘点本机已安装的 CLI 并补测。结论：可无头
配置到自定义端点的 Agent CLI 已全部实测通过；受阻项均有明确原因。

### 20.1 新增通过的 Agent

| Agent | 版本 | 接入方式 | 结果 |
| --- | --- | --- | --- |
| Kimi Code CLI | 2.8.1 | `KIMI_BASE_URL` + `KIMI_API_KEY`，`-p` 模式 | 写文件并回读，EXIT=0 |
| Grok CLI | 1.0.92 | `GROK_CONFIG` 临时 TOML，`[endpoints] models_base_url` + `[model.*] api_backend="responses"` | 写文件并回读，EXIT=0 |
| omp (oh-my-pi) | 19.3.0 | `PI_BASE_URL`/`OPENAI_BASE_URL` + `-p --auto-approve` | 写文件并回读，EXIT=0 |
| dsh (DeepSeek Harness) | 0.2.2 | 隔离 `DSH_HOME`，`cordis.patch.yml` 声明 `llm-pi-ai` 自定义路由（`api: openai-completions`） | 写文件并回读，EXIT=0 |

四个 Agent 的请求均落在开发网关日志（消费记录，model `deepseek-v4.1-flash`，
channel 253）。测试提示词统一为「用 shell 命令创建文件后只回复文件内容」，
用于验证流式响应、工具调用与工具结果回传的完整闭环。

### 20.2 受阻项与原因

- Kode 1.0.81：`-p` 触发交互式 Onboarding，无头环境无法完成，超时退出。
- Devin 3000.15.14：未登录（凭据存于云账号），无法发起请求。
- kimi-cli 1.52：已被 Kimi Code 取代的旧入口。
- `native`：UI 框架构建工具，不是 Agent；`dst`/`dsh-tui` 是 DeepSeek Harness
  启动器，其能力已由 dsh headless 覆盖。
- Cursor/Cline/Windsurf/Continue 等 GUI/IDE 型 Agent 不在本机 CLI 范围，
  未通过无头方式测试。

### 20.3 结论

连同 §18 的六个 Agent，本轮共 10 个 Agent CLI 端到端通过：Claude Code、
Codex、opencode、qwen-code、aider、gemini-cli、Kimi Code、Grok、omp、dsh。
补测过程未发现新的网关缺陷。含临时密钥的测试配置已清理。

## 21. 协议转换覆盖复核（2026-12-02 晚）

针对「不同协议间互转，都测过了吗」复核 §19 的覆盖范围。结论：**所有在本部署中
有真实上游渠道的客户端×上游协议组合都已端到端覆盖；缺少的是 Gemini 原生与
Codex 原生两类上游，因为它们在生产与开发环境均没有渠道。**

### 21.1 覆盖矩阵

客户端协议：OpenAI Chat Completions、Anthropic Messages、OpenAI Responses、
Gemini 原生 generateContent。上游协议：OpenAI 兼容（type 1）、Anthropic
Messages（type 14）。开发库当前只有 type 1 与 type 14 渠道，生产启用集相同。

| 客户端 \ 上游 | OpenAI 兼容 | Anthropic Messages | Gemini 原生 | Codex 原生 |
| --- | --- | --- | --- | --- |
| OpenAI Chat | 已测通过（#253） | 已测通过（#249） | 无渠道，未测 | 无渠道，未测 |
| Anthropic Messages | 已测通过（#253/#244） | 已测通过（#244） | 无渠道，未测 | 无渠道，未测 |
| OpenAI Responses | 已测通过（Codex CLI #238、curl #253） | 已测通过（拒绝路径，503） | 无渠道，选路即跳过 | 原生仅支持 Responses；无 type 57 渠道 |
| Gemini 原生 | 已测通过（#243） | 已测通过（拒绝路径，503） | 无渠道，未测 | 无渠道，未测 |

### 21.2 上游缺口的验证与行为

- Gemini 原生（type 24）与 Codex 原生（type 57）在开发库和生产库都没有渠道，
  正向转换（Chat/Anthropic → Gemini）无法端到端验证，仅有代码与单元测试。
- Responses 客户端 → Gemini 原生：适配器显式返回不支持
  （`ErrProtocolConversionUnsupported`）。实际路由中，Responses 控制器会在
  **候选预检阶段**跳过不支持 Responses 协议的渠道类型
  （`shouldSkipChannelForResponsesToChatCompatibility`），因此请求不会落到
  Gemini 渠道，而是继续选择支持 Responses 的渠道。
- 验证方法：临时创建 type 24 探针渠道（gemini-3.7-flash，route_priority 9000，
  权重 10000）。Go 探针确认选择器 DB 路径会选中该渠道；但经网关发起
  `/v1/responses` 时请求仍由 #243（type 1）应答，证明预检跳发生在转换之前。
  探针渠道测试后已删除，默认路由恢复正常（Chat → gemini-3.7-flash 200）。
- Codex 原生（type 57）适配器只支持 Responses 请求；Chat/Anthropic/Gemini
  端点转换均返回显式不支持错误。无 type 57 渠道，未做端到端验证。

### 21.3 非对话端点

Embeddings、图片、音频、Rerank 属于独立端点族，不在本次对话协议矩阵内。
其中 Rerank 对其他协议渠道为显式 fail-closed；Gemini 的
embeddings/imagen 转换有代码实现，但因无 Gemini 渠道未做端到端验证。

## 22. 生产克隆升级演练（2026-12-02）

在不触碰生产服务的前提下，把生产数据克隆到隔离环境，用 HEAD 构建的二进制演练升级并复测使用场景。

### 22.1 克隆范围

- 生产库 14GB，其中 `logs` 占 14GB，其余全部功能表合计约 15MB。
- 克隆方式：`pg_dump -Fc --exclude-table-data=logs`，恢复为隔离库
  `prod_clone_rehearsal`。得到 68 个渠道、1475 条 ability、4 个用户、
  10 个令牌、53 项配置、378 个模型、15406 条 quota_data；`logs` 仅表结构。
- 运行配置：复制生产容器环境变量（含 CRYPTO_SECRET，用于解密渠道密钥），
  仅替换 `SQL_DSN`、`REDIS_CONN_STRING`（隔离 Redis 的 15 号库）和端口。
- 二进制：HEAD 本地构建，内嵌两套前端产物，`VERSION=v1.1.0`。

### 22.2 迁移结果

- 主迁移 6.9 秒，日志索引清理 339 毫秒，无错误、无 panic。
- 生成 `uk_model_name`、`uk_vendor_name`、`uk_qdt_bucket`，删除旧复合索引；
  迁移标记 `migration.channel_pin_order.20260829`、
  `migration.automatic_retry_status_codes.20261101` 等正常写入。
- 关键表行数升级前后一致（渠道 68、ability 1475、用户 4、模型 378、
  quota_data 15406）。

### 22.3 使用场景复测

- 管理接口：登录、`/api/user/self`、渠道列表、日志列表、定价、
  路由 scope 配置全部 200。
- 协议链路：Chat 非流式与流式、工具调用；Anthropic Messages 非流式、
  流式与 `tool_use`；Responses；均返回正确内容与终止事件。
- 令牌生命周期：创建、发起请求、删除全部成功。
- Embeddings 与 Gemini 原生端点返回 503：对应模型在生产只映射到
  Anthropic 协议渠道，属于渠道拓扑限制的显式 fail-closed，与旧版本
  `not implemented` 500 相比语义更准确。
- 前端：新版 `/sign-in`、`/dashboard/overview`、`/channels`（20 行数据）；
  旧版 `/console`、`/console/channel`（20 行数据）；两套主题切换由
  `theme.frontend` 控制，均能登录并加载克隆的生产数据。
- 复测产生的消费日志正常写入（type=2 8 条，type=5 2 条，均为上述
  端点不支持场景）。

### 22.4 未覆盖与收尾

- `logs` 数据未克隆，302 万行表上删除 21 个旧索引的实际耗时未实测；
  索引删除是元数据操作，仍建议在维护窗口内执行。
- 演练使用的临时管理员密码、生产密钥副本、dump 与临时环境文件已全部删除；
  克隆库已删除，隔离服务已停止，端口 3010 已释放；生产服务未做任何改动。
- 镜像构建仍应使用 `scripts/build-docker-local.sh`，本轮演练的是同源二进制，
  未重复构建 Docker 镜像。

## 23. 日志保留策略演练与删除性能修复（2026-12-02 晚）

### 23.1 采样与数据口径

- 生产快照取自 2026-12-02：`logs` 3,140,053 行，时间跨度 2026-09-03 至
  2026-12-02；`type=2` 消费 2,612,770 行，`type=5` 错误 527,274 行。
- 快照表在升级前有 41 个索引，`pg_total_relation_size` 12GB；
  其中 21 个为 `model/log_index_cleanup_migration.go` 定义的遗留索引。
- 演练分两份隔离环境：
  - A：开发隔离 PostgreSQL（数据目录在 `/Volumes` SMB 绑定挂载），完整
    生产 schema 与功能数据，日志数据全量导入耗时 3 小时 33 分。
  - B：临时 `postgres:15` 容器 + Docker 命名卷（VM 本地盘），同一份快照
    重新导入耗时 951 秒，用于可信计时。

### 23.2 升级迁移实测

- A：主迁移 10.273s，日志索引清理 2.763s，`dropped_indexes=21`。
- B：主迁移 4.486s，日志索引清理 1.540s，`dropped_indexes=0`（索引已在
  A 之外的同源库删除后复测，故为空）。
- 迁移后索引 20 个：`pg_indexes_size` 8.5GB -> 3.2GB，
  `pg_total_relation_size` 14GB -> 8.3GB；堆表仍为 5.1GB，未被重写。
- 两个前端在迁移后的实例上均可用：classic `/assets/index-*.js`、
  `/console`，新版 `/static/js/*.js`、`/sign-in`、`/dashboard/overview`
  全部 200；主题由 `theme.frontend` 控制。

### 23.3 自用保留策略演练

写入并回读的配置（`log_retention_setting.*`）：

- 调度：`enabled=true`、24 小时间隔、批大小 1000、每个日志类型各自
  最多 300 批（payload 的请求/响应又各有一份上限，不是全任务共享 300 批）。
- 数据库日志：消费 365 天、错误 30 天、系统/管理 180 天、充值/退款
  3650 天、未知 30 天；请求/响应明细各 30 天。
- 运行日志文件：开启清理，保留 14 天、30 个文件、总大小上限 2048MB。
- 生效时机：`enabled` 为 false 时每 5 分钟轮询配置；已启用后每轮结束
  直接按 `run_interval_hours` 睡眠，热更新配置不会唤醒睡眠中的循环。
  修改保留天数后需手动执行一次清理接口或重启服务，不能依赖 5 分钟轮询。

预览结果（B 环境，45 秒）：错误日志 237,092 行命中；消费日志 0 行
（数据仅 90 天，未触及 365 天线）；请求与响应明细 0 行（该快照的
`other` 中没有 `request_content`/`response_content` 键）。

### 23.4 删除性能问题与修复

原实现 `DeleteLogsByFilterBatches` 每批执行
`SELECT id FROM logs WHERE type=? AND created_at<=? ORDER BY id ASC LIMIT ?`。
`ORDER BY id` 使 PostgreSQL 选择主键扫描，再逐行过滤 `type/created_at`：

- 删除初期单批约 36 秒；已删前缀扩大后，同一条查询即使已无匹配行仍需
  扫描全部 290 万行，实测 15.9 秒；在 A 环境 184,000 行耗时约 2 小时，
  随后 PostgreSQL 后端进程崩溃并进入恢复（数据目录在 SMB，checkpoint
  fsync 已出现 30-50 秒卡顿，属于该环境的 I/O 病态，但放大了问题）。
- 去掉 `ORDER BY id` 后，数据库可直接用 `idx_logs_type_created_at`
  取一批匹配行：同一查询 9ms，且不随已删前缀增长（原计划 33ms 起、
  恶化到 15.9 秒）。
- B 环境端到端复测（修复版二进制，HTTP 管理接口）：
  200,031 行 / 42 秒；同口径纯 SQL 循环 237,485 行 / 68 秒（含每次
  `docker exec` 往返开销），原实现同数据量 237,197 行 / 572 秒。
- 修复提交 `977b8ddd3`，新增测试
  `TestDeleteLogsByFilterBatchesDoesNotForcePrimaryKeyOrder` 固定批次
  查询不得带 `ORDER BY`；`go test ./controller ./model ./relay/common
  ./relay/helper ./service` 全部通过。

### 23.5 备选方案：软删除（未采用）

在同一份快照上另测 `deleted_at` 列 + 暂存表 + 按主键区间翻转：

- 237,462 行 / 194 秒（315 个 1 万行区间），慢于修复后的硬删除。
- 列表查询不受影响：默认日志列表 2.0ms、错误过滤 2.6ms（软删除前
  2.8ms / 3.9ms）；但需要新增列、迁移全部查询条件并保留清理任务，
  改动面远大于一行排序修复，故未采用。

### 23.6 空间与日常开销结论

- 升级本身释放约 5.3GB 索引空间，日志表总大小约 8.3GB。
- 每日新增日志（近 7 天 12,693-133,250 行/天）在错误 30 天策略下，
  稳态每天删除量约数千到数万行；修复后单批毫秒级，每个类型的日任务
  预计在秒到分钟级完成。该结论只覆盖没有 payload 明细的实测场景；
  payload 清理对 `other` 做前导通配 `LIKE`，在大表上会明显变慢，
  开启内容日志前需要重新评估。
- 删除产生死元组由 autovacuum 回收，堆文件不会缩小但空间可复用；
  需要立即归还磁盘时才考虑 `VACUUM FULL`（会持锁重写整表）。
- 本次演练未覆盖：真实生产磁盘 I/O、`request_content` 明细存在时的
  清理耗时、跨天调度器触发（仅手动执行与任务日志确认）。

### 23.7 收尾

- 三份演练库（SMB 克隆库、两份本地卷库）、临时容器与卷、dump、
  二进制、环境文件与临时管理员密码已全部删除；3010/3011/3012
  端口已释放；生产服务与生产库未做任何改动。

### 23.8 独立复核后的遗留风险（Codex 只读复核 + 逐条验证）

- `migrateLogIndexCleanup` 执行 `DROP INDEX CONCURRENTLY` 时，原先没有
  `lock_timeout`/`statement_timeout`，存在长事务或旧快照时可能无限等待。
  现已为并发删索引设置默认 600 秒的上下文超时（`LOG_INDEX_DROP_TIMEOUT_SECONDS`
  可调），超时后迁移失败退出而不是挂起；被取消的索引可能处于 invalid 状态，
  下次启动的 `HasIndex` 检查会再次删除。新增真实 PostgreSQL 测试
  `TestDropLogIndexConcurrentlyTimesOutWhileOldSnapshotHeld`：保持一个旧快照，
  750ms 截止内返回 `context deadline exceeded`。演练中 21 个索引分别耗时
  1.5-2.8 秒；升级前仍建议检查 `pg_stat_activity` 有无长事务。
- 已启用状态下修改保留天数不会唤醒 24 小时睡眠中的任务（见 23.3），
  需要在升级后手动执行一次清理或重启服务。
- 批次上限按日志类型计算，payload 另有独立上限；“单次上限”不是全
  任务全局值。
- 删除循环的并发边界：其他删除若恰好清空本批选中的全部 ID，会触发
  `RowsAffected==0` 并中止本轮，剩余行留到下一次；单实例下不会死循环
  或重复删除。多 master 同时运行清理任务的情况未验证。
- 三库执行计划只对 PostgreSQL 做了实测；MySQL/SQLite 依据索引定义
  静态判断可用，未连接真实实例验证优化器选择。


## 24. 生产升级与升级后热修复（2026-12-03）

### 24.1 升级执行

- 生产 `new-api` 重建为 `new-api-local:prod-04def960b`，随后热修为
  `new-api-local:prod-ade108ffd`（commit `ade108ffd`，v1.1.0）；回滚镜像
  `new-api-local:prod-codex-lite-4527d7666-litefix2` 保留。
- 编排使用 `docker-compose.yml` + `deploy/compose/prod-env-exact.yml`
  （`environment: !override`，14 个环境变量，与旧容器逐值一致），避免
  新 compose 文件 79 个变量把限流从 180/60 改成 600/300。
- 升级迁移删除 21 个遗留索引耗时 1.4 秒；`logs` 表 14GB -> 9.2GB
  （20 个索引）；容器 healthy，`/api/status` 200。

### 24.2 `/api/log/stat` 超时热修复

- 升级后日志页/看板变慢，`/api/log/stat` 约 30 秒超时。根因是缓存
  遥测聚合的 keyset 只按 `id` 游标（`ORDER BY id`），每 512 行一批都
  要重扫并排序整个 24 小时窗口（生产实测 0.56-1.14 秒/批）。
- `ade108ffd` 改为 `(created_at, id)` 行值游标，走
  `idx_logs_created_at_id`，生产 EXPLAIN 实测 3.46-3.55ms/批；新增
  SQLite `EXPLAIN QUERY PLAN` 测试
  `TestLogTokenStatsTelemetryUsesCreatedAtIDIndexOnSQLite`（要求命中
  created_at 索引且无 TEMP B-TREE），已反向验证。

### 24.3 Codex `/v1/responses` 503

- 现象：`responses Codex dynamic header passthrough unsupported`（渠道 171
  等）。根因是配置而非代码：6 个启用的 Codex Profile 渠道
  （114/171/189/204/218/225）`param_override` 缺少无条件的
  `operations[].mode=pass_headers`。补齐 Codex 动态请求头列表后，用真实
  `MissingCodexDynamicRequestHeaders` 校验 `missing=[]`；随后 18 次
  `/v1/responses` 请求全部 200，无 503。渠道 171 优先级 7 低于 189/204 的
  16，修复后 2 小时内无流量属选择器正常取舍，其配置已通过校验。

### 24.4 classic 日志页渲染崩溃（Safari/Firefox 报错页）

- 现象：升级后 `http://localhost:13000/console/log` 在 Safari 与 Firefox
  均显示 ErrorBoundary 的“页面渲染出错，请刷新页面重试”。
- 复现：用同一镜像在本地 SQLite 实例打开 `/console/log`，Chromium 同样
  失败，捕获到
  `ReferenceError: shouldIncludeChannelHealthRoutingColumn is not defined`
  ——与浏览器无关的确定性代码缺陷，非兼容性问题。
- 根因：`cac5eea9e` 在 `useUsageLogsData.jsx` 引用了
  `shouldIncludeChannelHealthRoutingColumn` 但未导入（同文件的
  `shouldIncludeResponsesRoutingColumn` 有导入）。classic 的构建
  （vite/rolldown）与 lint（仅 prettier）都不校验未定义标识符：反向
  验证时还原缺陷源码仍构建成功、无任何警告，只有运行时暴露。
- 修复 `f42391f2a` 补齐导入。验证：
  - 修复镜像 `new-api-local:prod-logfix` 的复现实例渲染 3 条种子日志，
    展开 Responses 路由与渠道健康详情均正常，控制台 0 错误；
  - 全部 15 个 `/console/*` 路由逐一巡检：无 ErrorBoundary、0 控制台错误；
  - 生产重新部署后 healthy，`--build-info` commit `f42391f2a`（`-dirty`
    仅来自他人未跟踪的 `setting/sensitive_test.go`），生产与复现实例的
    `Log-CMw3mW-s.js` 分块 sha256 完全一致
    （`a326f71142061bba1c2a8a6388ecf640183fdf3f1a1cf9cdce47e3594bb6c568`）。
- 边界：自动化未以管理员身份登录生产；端到端结论由“同一镜像 + 相同
  分块哈希 + 复现实例浏览器实测”支撑，生产侧最终确认以用户刷新页面为准。

### 24.5 遗留

- classic 构建链仍不校验未定义标识符；本次以静态扫描（反向验证过的
  启发式检查，全仓仅命中此一处）加 15 路由运行时巡检兜底，未引入
  ESLint 门禁。
- `/api/log/stat` 的页面端到端时延待用户刷新日志页后观察真实调用。
- 生产回滚镜像 `prod-ade108ffd`、`prod-codex-lite-4527d7666-litefix2`
  均保留。

## 25. 看板/保留策略界面与清理策略落地（2026-12-03 下午）

### 25.1 看板“统计Tokens”卡片

- 该卡片不是上游功能：`web/classic/src/hooks/dashboard/useDashboardStats.jsx`
  的五项 Token 明细由本仓库提交 `cac5eea9e`（2026-09-14）加入，上游只有
  账户/使用/资源/性能四组。
- 原实现每项一行（头像 + 标题 + 数值），整卡 5 行，把同排其他卡片拉高。
  `5b00eb725` 改为两列紧凑网格、去掉重复头像，命中率整行显示，卡片降为
  3 行；复现实例截图确认与其余卡片高度对齐。

### 25.2 Web 端管理保留策略

- 现状：`web/default` 已有完整保留策略界面；classic 的
  `SettingsLogRetention.jsx` 自 `8859d52c6` 起就存在（保存、预览、立即
  清理、结果汇总），但从未被 `OperationSetting.jsx` 引用，等于功能不可达。
- 处理：先按同一能力在 `SettingsLog.jsx` 内实现了一版，发现既有组件后
  回滚该提交（`2ad32c773`），改为在 `OperationSetting.jsx` 装配既有组件
  （`b652a277f`）。
- 复现实例端到端验证（同一镜像）：保存启用开关与错误日志 30 天/消费
  365 天后，`options` 表写入 3 个键；预览显示匹配 1、预计变更 1；立即
  清理后删除 40 天前的错误日志，保留当天错误日志与消费日志。

### 25.3 未定义引用门禁

- classic 的 eslint 配置此前只启用 header 与空行规则，
  `bun run lint` 只跑 prettier，因此缺 import 能通过构建与 lint。现已在
  `eslint.config.js` 启用 `no-undef`，`bun run lint` 同时执行 eslint。
- 该规则在全仓找出 3 处真实未定义引用并修复（`28efab742`）：
  `MarkdownRenderer` 使用未导入的 `t`；
  `ParamOverrideEditorModal` 三个子组件使用作用域外的 `tOptions`（改为
  模块级 `translateOptions(t, ...)`）；
  playground `useDataLoader` 使用未导入的 `showError`。
- 现状：classic eslint 0 error（仅 5 条历史 unused-disable 警告），
  构建通过。

### 25.4 i18n 门禁修复

- 尝试用 `i18next-cli extract` 补词条时，工具把语言文件从
  `{"translation": …}` 重写为扁平结构并清空大量英文值；`i18next.config.js`
  已明确禁止该用法。改动已回滚，新词条改为手工补齐。
- `b1b87d48e` 补 `web/default` 越南语 “Header (Basic Auth)”，
  `i18n:coverage` 与 `i18n:complete` 现均通过。

### 25.5 生产应用保留策略

- 按演练选定方案写入生产 `options`（17 个键）：启用、24 小时间隔、
  批大小 1000、每类最多 300 批；消费 365 天、错误 30 天、系统/管理
  180 天、充值/退款 3650 天、未知 30 天、请求/响应明细各 30 天；运行
  日志清理启用、保留 30 个文件/14 天/2048MB。
- 部署镜像 `new-api-local:prod-b652a277f` 后，启动 5 分钟的首轮任务于
  14:06:30 完成（`database=7 payloads=2 server_files=1`）。清理前后：
  - 错误日志 515,166 -> 289,839，删除 225,327 行，最早时间由
    2026-09-04 变为 2026-11-03（30 天边界）；
  - 消费日志 2,620,878 -> 2,621,069（期间新增流量），未删除，最早仍为
    2026-09-04；
  - 系统日志 8 行保留（在 180 天内）。
- 首轮删除在实时流量下耗时约 12 分钟（慢查询日志显示每批
  SELECT/DELETE 约 0.2-0.5 秒），远慢于空载演练的 42 秒/200k 行；属于
  一次性处理，日常增量预计为数千到数万行。若需更快的首轮回填，可临时
  调大批大小或选低峰执行。

### 25.6 部署与验证

- `new-api` 已运行 `prod-b652a277f`，healthy，`/api/status` 200，
  `--build-info` 与提交一致（`-dirty` 仅来自他人未跟踪的
  `setting/sensitive_test.go`）；14 个环境变量保持不变，旧镜像
  `prod-logfix`、`prod-ade108ffd` 等保留回滚。
- 生产与复现实例提供的 `assets/index-DF8RoR-T.js` 哈希一致
  （`295cd603…ec6f`）；复现实例上已逐页验证看板与设置界面。
- 重启后唯一的 500 是上游 `context canceled`（渠道 #204，客户端取消），
  与本次改动无关；Codex `/v1/responses` 无动态头报错。

### 25.7 剩余项复测（2026-12-03 晚）

- CI：`.github/workflows/repo-gates.yml` 在 web/classic 下同时执行
  `bun run lint`（现已含 eslint `no-undef`）与独立的 `bun run eslint`，
  并运行 classic 单测与 `web/tests` 契约测试；新增门禁在 CI 中真实生效。
- MySQL：用临时 mysql:8.4.13 实例（20 万行、与仓库一致的索引）EXPLAIN
  两条改动过的查询：
  - 删除批次 `type=? AND created_at<=? LIMIT 1000` 使用
    `idx_logs_type_created_at`（Using index，无 filesort）；
  - 缓存遥测 `(created_at,id) > (?,?) ORDER BY created_at,id LIMIT 512`
    同样走 `idx_logs_type_created_at`（Using index condition，无 filesort）。
  MySQL 侧无回归；多 master 并发清理仍未验证。
- 回归：classic `bun test` 229 个用例、`bun run test:node` 契约测试
  全部通过。
- web/default 的 `format:check` 在 HEAD 上原本失败（20 个 11 月改动
  文件未格式化，会让 CI 变红），已用 prettier 修正（`d98dc52ef`，仅
  排版），format/lint/typecheck 恢复通过。

## 26. 日志提示与 Responses 输出截断排查（2026-12-03 晚）

### 26.1 日志详情提示

- 现象：管理类日志的详情提示以“原因”结尾但没有内容；管理行的用户、渠道列显示 “?”。
- 复现：同一镜像起本地实例，DOM 中该单元格只有一个
  `.semi-tooltip-wrapper`；截图里的第二个提示框是鼠标跨行时上一行计费
  提示尚未消失造成的叠加，不是重复渲染。
- 修复：
  - `cf5175382`：`UpdateChannelStatusWithActor` 仅在 reason 非空时追加
    “，原因 %s”，不再输出悬空标签；新增回归用例。
  - `68373eceb`：classic 管理日志从 `other.admin_info` 读取
    `admin_username` 与 `channel_status_audit.channel_id`，用户列显示操作者
    （无用户名时显示“系统”），渠道列显示被审计渠道 ID；审计行不再作为
    可点击用户。
- 验证：复现实例创建渠道并仅带 status 更新，新审计内容为
  “渠道 repro-audit（1）状态变更：manually_disabled -> enabled，操作者
  root，来源 channel_update”；用户列 root、渠道列 1。存量旧日志内容保持
  原样，未回写。

### 26.2 Responses 输出截断（max_output_tokens）

- 现象：Codex 提示 `Incomplete response returned, reason:
  max_output_tokens`。
- 数据：近 6 小时 gpt-6.1-sol / gpt-6.2-sol 共 545 条成功消费日志中，
  5 条 `incomplete=true`，全部来自渠道 204
  （straitapi.com-136-gpt）3 条、189（straitapi.com-847-gpt）2 条；5 条
  输出 token 均精确为 8192，请求体 485-596KB。
- 根因判定：部署 `124909119` 后，所有 gpt-6.x Responses 请求的
  `responses_request_shape.has_max_output_tokens` 均为 false（0 条 true），
  说明客户端没有发送 max_output_tokens；网关也未改写该字段（只有合法性
  校验）。8192 是上游 straitapi 在该模型上的默认上限，不是客户端指定值。
- 诊断增强：`124909119` 在请求形状记录 `has_max_output_tokens` 与
  `max_output_tokens`，流观测在 `response.incomplete` 时记录
  `incomplete_reason`（兼容 legacy `reasoning` 字段），补齐此前无法从日志
  判定的缺口。
- 处理建议：提高上限需要上游/线路调整；客户端可显式传更大的
  max_output_tokens（是否被上游接受需实测），或换用支持更大输出的渠道/
  模型。

### 26.3 验证与部署

- Go：`go build ./...`、`go test ./model -run TestChannelStatusAudit`、
  `go test ./relay/common -run TestResponsesStreamObservation`、
  `go test ./service -run TestGenerateTextOtherInfo` 全部通过。
- 前端：classic `bun run lint`（0 error）、`bun run i18n:coverage`、
  `bun run i18n:complete`、`bun run build` 通过。
- 生产：`new-api` 运行 `prod-68373eceb`，healthy，`/api/status` 200；与
  复现实例的 `assets/index-ewXvCIaU.js` 哈希一致
  （`0f8cb140…ce6d8`）。复现容器与临时数据已清理，3013 端口释放。

### 26.4 遗留

- 生产仍有约 2205 条 gpt-6.2-sol 消费日志按 37.5 兜底倍率计费（上游
  实际映射为 gpt-6.1-sol，配置倍率 1.0）；是否补 `gpt-6.2-sol` 倍率并
  回算历史，属计费维护操作，待确认后按
  `docs/operations/pricing-maintenance.md` 处理。
- 上游是否接受更大的 max_output_tokens 未实测；多 master 并发清理仍未
  验证。

## 27. 模型价格审计、历史账单修正与路由 Scope 面板（2026-12-04）

### 27.1 新模型官方价审计与同步（提交 d6838673d）

- 审计范围：生产近期出现的新模型，包括 gpt-6.x 系列（6.1/6.2
  sol、terra、astra）、claude-fable-5-1、claude-opus-5-5、
  gemini-3.8-flash、step-5-preview、mimo-v2.6 系列、qwen3-embedding
  系列、grok-4.7、glm-5.3-flashx 等。
- 价格来源：只用各厂商官方定价页，不采用第三方价格或推测值。
- 提交 d6838673d 同步了四类倍率表与 272K 阶梯表达式：
  - gpt-6.1-sol / gpt-6.2-sol：输入 $2 / 输出 $10 / 缓存读 $0.1 /
    缓存写 $2.5（每 1M token）。
  - gpt-6.1-terra：$1 / $5 / $0.05 / $1.25。
  - gpt-6.2-astra：$8 / $40 / $0.4 / $10。
  - 超过 272K 上下文时整单按输入与缓存 2 倍、输出 1.5 倍计价，表达式为
    `len <= 272000 ? tier("standard", ...) : tier("long_context", ...)`。
- 同步更新修复工具白名单（bin/repair_channel_quota_logs.go），并新增
  断言测试：setting/ratio_setting/model_ratio_new_models_test.go、
  setting/billing_setting/tiered_billing_test.go（272K 边界数值断言）。

### 27.2 生产配置同步与生效验证

- 同步前备份 options 全表：pricing_repair_options_20261204（60 行）。
- 同步 6 个 option 键（整体快照合并，不做半覆盖）：ModelRatio、
  CompletionRatio、CacheRatio、CreateCacheRatio、
  billing_setting.billing_mode、billing_setting.billing_expr。
- 生效机制：SyncOptions 每 60 秒（SYNC_FREQUENCY 默认 60）从数据库全量
  重载选项，SQL 写入无需重启；这一点与 docs/operations/
  pricing-maintenance.md 记载一致。
- 实测（2026-12-04，生产 127.0.0.1:13000/api/pricing）：gpt-6.1-sol /
  gpt-6.2-sol 返回 model_ratio=1、completion_ratio=5、
  cache_ratio=0.05、create_cache_ratio=1.25；gpt-6.1-terra 为 0.5；
  gpt-6.2-astra 为 4；四个模型均返回 billing_mode=tiered_expr 及上述
  272K 阶梯表达式，线上计费已按新价生效。
- 运行镜像仍为 prod-68373eceb（不含 d6838673d 的源码默认值），但价格由
  options 表驱动，不依赖二进制；二进制更新随下次发布即可。

### 27.3 历史账单修正（应用与校验）

- 计划（dry-run）：命中 39,004 条消费日志，涉及 2 个模型：
  gpt-6.1-terra 3,325 条（旧计费合计 14,123,305,526，新 34,159,233，
  delta -14,089,146,293）、gpt-6.2-sol 35,679 条（旧 249,227,715,507，
  新 1,592,308,552，delta -247,635,406,955）。旧值均为 37.5 兜底倍率。
- 应用：单事务内完成日志更新、users/tokens/channels 余额回补与
  quota_data 重建，提交后失效 Redis 键 2 个（user:*、token:*），
  避免 60 秒内存缓存窗口内的旧余额。apply 日志：
  /tmp/repair-apply-20261204.log（repaired_logs=39004）。
- 备份：pricing_repair_logs_20261204（79,578 行，修复范围内日志的修复前
  快照）、pricing_repair_options_20261204。回滚按备份表恢复。
- 校验：重跑 dry-run（同一 DSN、-channel-id 0）输出
  repaired_logs=0（/tmp/repair-verify-20261204.log），无剩余可修复行。
- 工具用法要点：-channel-id 0 表示全渠道（默认 106 只修单渠道）；
  -apply 需要可达的 Redis 与 CRYPTO_SECRET（token 缓存键需与运行实例
  一致），否则拒绝执行。

### 27.4 渠道列表路由 Scope 面板调整

- 结论：路由 Scope 面板不是上游功能，来自本仓库提交 cac5eea9e
  （2026-09-14，渠道健康路由能力）；classic 的
  ChannelRouteScopeWorkbench 并未挂载到任何页面。
- 问题：scope 按 (分组, 生效上游模型, 优先级) 组合展开，量级很大（隔离
  开发环境实测 823 条；生产按同口径的原始 ability 组合约 893 条，SQL
  采样于 2026-12-04），原实现平铺最多 24 个标签（3 行以上），持续挤压
  下方渠道列表的操作空间。
- 改动：ChannelRouteScopeOverview 默认折叠为单行摘要（标题 + 计数 +
  展开/刷新按钮）；展开后标签放进固定高度（148px）滚动区，表格最多
  下移约 148px。
- 验证：隔离开发环境 + 真实浏览器（823 条真实 scope）：折叠态 0 个
  标签、条高 50px、表格紧邻其下；展开态 823 个标签、容器
  scrollHeight 5784px / clientHeight 148px；再次收起恢复单行；无
  console 异常。i18n 复用既有词条，未新增语言键。
- 设计口径：路由 Scope 是渠道路由 V2（`docs/architecture/
  channel-routing-priority-weight-concurrency-plan.md` §6/§7/§11.8）的
  管理视图。scope key 为 (group, effective_route_model, route_priority)，
  ID 是这三者的编码；选路先剔除不可用候选，再按优先级从高到低分层，
  `retry` 索引决定落在哪一层（重试即下沉到下一层），层内按 10000 bps
  加权随机，0 bps 不主动接流量（model/channel_route_selector.go:503-601）。
- 启用状态（2026-12-04 采样）：生产容器
  `CHANNEL_ROUTING_V2_ENABLED=false`、`CHANNEL_ROUTING_SHADOW_ENABLED=false`
  （deploy/compose/prod-env-exact.yml:29-31）；`abilities` 1457 行的
  `route_priority_configured` 与 `route_weight_bps_configured` 均为 0，
  即未做字段回填，线上选路仍是旧 priority + weight。因此生产页面上的
  Scope 面板只是按 legacy weight 归一化出来的只读推导视图
  （model/channel_route_scope.go:794 `applyDerivedRouteWeights`），V2 选路
  本身对未回填行是直接跳过、不回退旧字段
  （model/channel_route_selector.go:474-480）。隔离开发环境为 V2 +
  strict writes 开启，1107 行中 557 行已回填。
- 前端入口：可编辑的 Scope 工作台此前只在 `web/default` 挂载
  （web/default/src/features/channels/components/
  channel-route-scope-workbench.tsx）；`web/classic` 有同名
  ChannelRouteScopeWorkbench.jsx 但未被任何页面 import，classic 渠道页
  只有只读概览。
- 前端体验改造（2026-12-04 下午，classic）：
  - 概览条显示实例路由模式（V2 生效 / 影子模式 / V2 未启用），
    展开后由标签云改为可搜索列表（分组、生效模型、优先级、渠道名、
    渠道 ID 子串匹配），并汇总命中数、0 权重池与停用成员；点击行直接
    打开对应 Scope。
  - classic 工作台已挂载为侧边抽屉（桌面 960px、移动端全宽）：左侧
    可搜索 Scope 列表，右侧权重/优先级详情，保留 Equal/Proportional
    联动、逐行锁定、容量指标与 version 校验；保存遇到 409 时给出
    “配置已被其他改动更新”并自动重载。
  - 新增“均分”动作：开发库实测 166/823 个 Scope 权重合计为 200%
    （两成员各 100%，V2 选路会把它归一化成 50/50），而原联动算法要求
    合计先等于 10000 bps，这些池子在 UI 里改不动；现在一键归一后即可
    微调，保存仍要求合计 10000 bps。实测把 `anthropic/claude-fable-5`
    P11 从 200% 修正为 50/50 并保存成功（有效路由比例不变）。
  - 纯函数 `searchRouteScopes`/`summarizeRouteScopes`
    （helpers/channelRouteScopeSearch.js）与 `equalizeRouteWeights`
    （helpers/channelRouteWeight.js）均有单测；新增 14 个 i18n 词条并
    补齐 7 个语言文件（手工补录，未运行 extract）。
  - 真浏览器验证：V2 开启态（开发环境）与关闭态（临时把开发实例
    `CHANNEL_ROUTING_V2_ENABLED=false` 重建后验证，已恢复）两种状态
    的徽标、只读横幅与禁用态；深色模式与 390px 移动端布局正常；
    控制台 0 异常。

### 27.5 验证与遗留

- Go：`go test ./setting/ratio_setting ./setting/billing_setting`
  通过（0.115s / 0.068s，2026-12-04）。
- classic 前端：`bun run lint`、`bun test`、`bun run test:node`、
  `bun run build` 通过（见提交说明）。
- §26.4 遗留的 gpt-6.2-sol 兜底计费已由本节修正关闭。
- 遗留：审计中其余走 37.5 兜底的模型（如 deepseek-v4.1-flash-1017、
  deepseek/deepseek-v4.1-flash-1017-free、MiniMax-M3.1-Flash、
  LongCat-2.5）未找到官方定价页，本次不做猜测性定价；如需显式倍率，
  需提供官方价或按渠道合同价确认。

## 28. classic 路由 Scope 面板视觉/体验/UI-UX 复核与修复（2026-12-04 晚）

### 28.1 评审方式

- 两路独立只读评审（视觉与可访问性、交互与边界状态），各自出报告；
  本会话再用真实浏览器（ego 任务空间 review-scope-ux，V2 开启的隔离
  开发实例，823 个 Scope）逐项复核。
- 按全局约定执行：subagent 的每条 P0/P1 先独立对照代码与后端实现复现，
  再决定是否采信；修复按 P0-P3 分级，P0-P2 清零。

### 28.2 分级结论（评审发现，均已复现）

- P0：无（两路评审一致）。
- P1（7 项）：
  1. 加载失败被渲染成「暂无数据」空态（概览与工作台），错误无持久态、
     无重试入口，属伪成功路径。
  2. `/api/channel-route-scopes/config` 失败被写成「V2 未启用」只读
     结论并锁死编辑（ChannelRouteScopeWorkbench 旧 catch 伪造
     `v2_enabled:false`）。
  3. SideSheet 固定 960px，在 768–959px 视口（iPad 竖屏/分屏）左侧
     列表出屏；`useIsMobile` 断点为 767px，中间档位无适配。
  4. 未保存草稿在切换 Scope、刷新、关抽屉、409 冲突重载时静默丢失。
  5. 保存优先级后选中项漂移到列表第一项：scope id 是
     base64(group\0model\0priority)（model/channel_route_scope.go:181），
     改优先级后旧 id 消失，`loadScopes` 回退选中 `nextScopes[0]`。
  6. 清空优先级输入框后保存写入 0：Semi InputNumber 清空发出 `''`，
     旧校验 `Number.isInteger(Number(''))` 为真，后端把 Scope 并入 P0
     （目标已存在时还会走合并分支）。
  7. 改优先级撞上已占用优先级时，后端静默合并两个池并用
     NormalizeRouteWeights 重归一化全部成员权重
     （model/channel_route_scope.go:981-1056），前端只提示「已保存」。
  附加（本轮真实浏览器复核新发现，P1）：React 19 下 Semi 静态
  `Toast`/`Modal.confirm`/`Notification` 全部静默 no-op。react-dom@19
  不再从默认导出提供 `createRoot`，Semi 2.104 的 reactRender 回退到
  `legacyRender` 也不存在，只在首次调用时 console.error 一次
  `[Semi UI] createRoot is not available`（开发日志 2026-12-04
  15:09:57 实测捕获）。此前提交里所有保存成功/失败提示与既有 5 处
  `Modal.confirm` 均不可见。
- P2（14 项，摘要）：选中态与 hover 同形且 aria-pressed 语义不当；
  表格缺 `scroll.x` 且渠道名不截断；概览行 `aria-label` 覆盖子树文本
  丢失成员数/权重；Switch/InputNumber/Select 无可访问名称；保存按钮
  排在表格之后（键盘动线 2N 次 Tab）；移动端列表 480px 把详情推到
  折叠线下且打开时不滚到选中项；权重合计 ≠100% 时输入框可编辑但
  逐键回滚 + Toast；异常 Scope 无逐项/聚合标记；工作台加载中/错误/
  真空态混用；保存失败双 Toast 且含 axios 英文原文；抽屉保存后概览
  不刷新；折叠态看不到零权重/停用告警；右栏无当前 Scope 身份；
  停用成员计数漏 `ability_enabled === false`。

### 28.3 修复内容

- classic 入口新增 `import '@douyinfe/semi-ui/react19-adapter'`
  （web/classic/src/index.jsx），修复 React 19 下 Semi 静态 API；
  必须在所有 Semi 静态调用之前求值。
- 错误态：概览与工作台均新增 `loadError`/`configError` 持久
  Banner + 重试按钮；刷新失败保留旧数据并标注「数据可能已过期」；
  加载中、失败、搜索无结果、真空态四种状态分开渲染；
  `/config` 失败不再伪造任何结论。
- 草稿保护：weightInputs/priority 按 scopeId 存入 `draftsRef`，切换
  Scope 前持久化、进入时恢复；刷新与关闭抽屉（含 mask 点击）在脏
  状态下弹确认；「有未保存的修改」常驻标记；`discardDrafts` 只在
  GET 成功时生效，避免刷新失败误删草稿。
- 优先级保存：用 PUT 响应 `data.scope.id` 重新选中；改名场景把
  未保存的权重草稿迁移到新 id 并用 `forceCleanOutgoingRef` 清理旧
  id，避免残留脏标记与无意义放弃确认；目标优先级已占用时先弹
  合并确认（列出成员数与重归一化说明），取消不发请求；空优先级
  直接拒绝并禁用保存按钮。
- 可访问性与视觉：选中行改为 primary-light 底 + 左侧 2px 主色边、
  `aria-current`；权重输入/锁定开关/优先级/重分配模式补齐可访问名；
  表格 `scroll={{ x: 'max-content' }}` + 渠道名 ellipsis；保存权重
  按钮移到表格上方；打开工作台时选中行 `scrollIntoView`。
- 信息层级：折叠条直接展示「N 个 Scope 权重为 0」「N 个 Scope 权重
  合计未归一」「N 个成员已停用」；两个列表的异常行带「权重为 0」/
  「权重未归一」标签，权重数字按状态着色（非纯颜色载体）；折叠条与
  工作台左列表共用 `scopeWeightState`/`formatScopeWeightPercent`；
  工作台右栏显示 `group · model · P{priority}` 身份行与实际 version。
- 编辑语义：草稿合计 ≠100% 时允许自由编辑（保存仍强制恰好
  10000 bps），不再逐键回滚 + Toast；「均分」失败文案改为
  「锁定渠道的权重合计已超过 100%…」。
- 请求与刷新：权重/优先级 PUT 使用 `skipErrorHandler`，失败只弹
  一条并在非 409 时优先展示后端 message；保存后重载带
  `disableDuplicate` 规避 GET 去重竞态；保存成功回调概览刷新。
- i18n：新增 19 个基础词条（含合并确认、草稿确认、异常标签、来源
  映射等），并为 5 个 `{{count}}` 键在各语言补齐复数变体；全部按
  原始行插入 7 个语言文件，未运行 extract。
- P3 顺手修复：截断计数重复行删除、搜索态文案改为「命中 N 个，显示
  前 M 个」、空态 Banner 去掉无意义关闭 X（`closeIcon={null}`）、
  「打开工作台」改 light 主题、加载时计数 Tag 不再被 Spin 替换、
  容量来源映射为「Redis 实时/本地兜底」、version 空值显示 `-`、
  只读态禁用「重置草稿」、概览 `loadScopes` 增加请求序号保护。
- 明确不修（记录为已知取舍）：后端列表接口无分页、工作台打开即拉
  全量（保留是为了 version 新鲜度，配合去重与保存后单次重载）；
  渠道列表「请去工作台调整」的深链跳转；Redis 不可用时容量列未单独
  降级；后端 weights 端点允许全 0（仅前端黄条提示）；200 条截断无
  「加载更多」；切换 Scope 的一帧中间态。

### 28.4 验证（2026-12-04 晚）

- classic 门禁：`bun run lint`（0 error，5 个无关文件的既有 warning）、
  `bun test` 243 通过、`bun run test:node` 0 失败、
  `bun run i18n:coverage`（7 个语言文件）与 `bun run i18n:complete`
  通过、`bun run build` 通过（Safari 兼容检查通过）。
- 真实浏览器（开发实例 127.0.0.1:3001 + classic dev server，823 个
  Scope，V2 开启）：
  - 折叠条：`823 / V2 生效 / 165 个 Scope 权重合计未归一 / 490 个
    成员已停用`；控制台 0 错误。
  - 列表与搜索：异常行显示 `200%` + 红色「权重未归一」；查询
    `claude-fable-5.1` 显示「命中 1 个，显示前 1 个」；空结果
    Banner 无关闭 X。
  - 工作台：经概览行打开后选中行在滚动容器可视区内
    （top 604 < 容器底 656，容器 top 176），选中样式为高亮底 +
    左侧主色边；身份行 `default · MiniMax-M3.1-Flash · P11`；保存
    按钮位于表格上方（rect.top 比较）；权重/锁定/优先级的
    aria-label 实测为「…的路由权重 / 锁定 … 权重 / 路由优先级」。
  - 草稿：把 200% 池首行权重改为 60 → 出现「有未保存的修改」与
    合计横幅；切到另一个 Scope（服务端 100）再切回，输入恢复 60
    且脏标记仍在；点刷新弹出「丢弃未保存的修改？/ 刷新会丢弃所有
    未保存的权重草稿」，取消后草稿保留；点关闭 X 弹出关闭确认，
    取消后抽屉不关，确认丢弃后关闭。
  - 均分/保存：均分把 100/100 归一到 50/50，合计 100.00%，横幅
    消失；保存弹出 Toast「路由权重已保存」，行变为 100%，脏标记
    消失，概览异常计数 165→164（onScopesChanged 生效）。
  - 优先级：MiniMax-M3.1-Flash P11→P10→P11 两次保存均有
    「路由优先级已保存」Toast，选中项保持在该 Scope（身份行同步为
    P11），未漂移到第一项；改为已被占用的 P10（MiniMax-M3 P10 存在）
    时弹出「合并到已有优先级？…P10 已存在（1 个成员）…」确认，
    取消后无保存 Toast、未发请求；清空优先级后保存按钮置灰。
  - 响应式：834px 视口抽屉宽 810、左偏移 24，左列 40–340 完整
    可见；390px 视口抽屉全宽 390，左列表 maxHeight 200px，页面
    scrollWidth 390 无横向溢出。
  - Semi 静态 API：修复前点击「刷新」无任何弹窗、校验失败无 Toast，
    开发日志捕获 `[Semi UI] createRoot is not available`；注入
    react19-adapter 后 Toast 与 Modal.confirm 均正常渲染。
- 数据与环境影响（仅隔离开发环境）：修复
  `anthropic/claude-fable-5.1` P11 从 200% 为 50/50（有效比例不变，
  异常 Scope 165→164）；MiniMax-M3.1-Flash P11→P10→P11 往返后已
  恢复；验证用户 ui-verify-tmp4（id 83）连同 token 已删除。
- 未覆盖：409 冲突横幅、加载失败与 /config 失败 Banner 的实机故障
  注入未执行（仅代码审查与状态机推演）；生产未部署任何前端改动，
  生产仍是 prod-68373eceb，V2 按设计保持关闭。

### 28.5 独立复评与第二至四轮修复（2026-12-04 深夜）

- 复评第一轮（独立只读复评者）：P0 无；P1 1 项——确认「丢弃」后到
  GET 返回前的输入会被静默覆盖；P2 8 项——草稿比较用原始输入串导致
  保存后仍脏、forceClean 在过渡不匹配时泄漏、合并判定依赖过期目标
  快照（正反两向竞态）、确认合并会恢复目标旧草稿、409 提示被 reload
  立即清掉、父级 dirty 在丢弃后残留、非数组响应被当成空列表、
  概览 /config 失败静默。全部复现成立并修复：
  - discard 改为确认时立即清 Map 并重置输入，再普通刷新；刷新期间
    的新输入按旧基线成为新草稿并在重载后恢复。
  - 比较逻辑抽到 helpers/channelRouteWeight.js 的
    `routeDraftMatchesServer`（两侧解析回 bps），新增 4 个单测。
  - forceClean 每次 effect 无条件清空；setSelectedId 改函数式，不抢占
    用户在保存途中的选择。
  - 合并判定改为「响应中存在不属于源 scope 的成员即为合并」
    （resultGrew），覆盖目标整体换员的过期快照；反向竞态迁移草稿；
    未确认的合并弹警告。
  - 确认合并时删除目标旧草稿；409 提示不再被 reload 清除；新增
    draftsVersion 纳入 dirty 上报依赖；工作台 loadScopes 严格要求数组
    响应；概览 /config 失败显示可聚焦的重试按钮。
- 复评第二轮：P0/P1 清零；残留 P2 3 项——孤儿草稿不可达、合并检测仍
  用过期目标快照、概览重试不可聚焦。
- 第三轮修复：loadScopes 成功后剪除不可达草稿并声明丢弃（新增词条，
  7 个语言文件）；合并判定改用 resultGrew；概览重试改用 Button。
- 复评第三轮：P2-B/P2-C 通过；P2-A 未完全修复——当前选中 Scope 的
  未保存输入不在 Map 中，剪除逻辑遍历 Map 为空，随后 effect 仍把草稿
  写回已消失的 id。
- P2-A 第二次修复：新增 currentDraftRef（渲染期记录当前草稿）与
  renamedFromIdRef（区分自身改名）；loadScopes 在 Map 无条目时也判断
  当前 scope id 是否消失，消失则无条件挂 forceClean、清冲突提示、仅在
  确有未保存差异时告警。
- 复评第四轮（聚焦 P2-A）：通过，**确认 P0–P2 清零**；复评者同时确认
  未引入渲染循环，自身改名的重载不会误报。
- 已知残留（记录为 P3，未再修复）：后端没有写前「目标优先级已占用/
  需要合并」的预检，合并确认建立在客户端快照上，极端并发窗口靠
  resultGrew 与事后警告收窄而非根除；彻底方案需要后端在写前返回
  专用结果并由两个前端一起适配。
- 验证边界：§28.4 的浏览器实测覆盖复评修复前的版本；复评第二至四轮
  的增量（discard 立即重置、剪除与消失判定、resultGrew、改名区分、
  概览 config 重试）以代码审查、单测与门禁验证，未再执行实机故障注入。
- 最终门禁（在 P2-A 第二次修复后的代码上重跑，退出码 0）：
  `bun test` 247 个测试 / 24 个文件全部通过（0 失败、516 断言）、
  `bun run test:node` 0 skip / 0 todo、`bun run i18n:coverage`
  （7 个语言文件）与 `bun run i18n:complete` 通过、`bun run build`
  通过（Safari 兼容检查通过）。

## 29. 路由 Scope 面板视觉/UX/审美专项复核（2026-12-05 凌晨）

### 29.1 评审方式

- 用户要求「复核视觉效果」，范围明确含用户体验、UI/UX 与审美标准
  （全局规范 §11/§12）。
- 三路独立只读评审（互不共享结论）：交互/UX、视觉/设计系统一致性、
  可访问性与响应式；作者另做一轮自评并按「先复现再采信」逐条核对。
- 真实浏览器实测：ego-browser 驱动 dev 前端（5175，代理隔离后端 3001，
  admin 用户），覆盖 1440 浅色/深色、834 平板、390 手机；深色经应用
  自身「切换主题」菜单进入（html.dark），此前因误触系统公告弹窗产生的
  无效暗色截图已全部重拍。
- 数据面：dev 环境 823 个 Scope / 41 个渠道 / 163 个权重未归一；
  另实测 823 个 Scope 的 `total_weight_bps` 与成员权重求和漂移为 0，
  证明概览行与汇总使用同一口径（见 29.3）。

### 29.2 修复内容（P1 4 项，P2 14 项，P3 5 项）

P1：

1. 单成员 Scope 调整权重弹「请先解锁其他渠道」的误导归因：
   `adjustRouteWeights` 拆出 `adjustRouteWeightsWithReason`，区分
   `single_channel` / `locked_others` / `insufficient_capacity` /
   `invalid` 四种原因，文案按因输出；新增 5 个单测（红→绿）。
2. 加载失败双重 Toast 且直接暴露 axios 英文报文：
   Overview/Workbench 的 5 处 GET 全部加 `skipErrorHandler`，
   新增 `channelRouteScopeError.js` 把超时/断网映射为中文可行动文案
   （服务端 message 原样保留），组件层每次失败只报一次 + 持久 Banner；
   新增 5 个单测。
3. 合并优先级确认未告知「未保存的权重草稿将被丢弃」：
   `draftDirty` 时确认文案追加该句，`okType` 同步改 `danger`。
4. SideSheet 键盘闭环断裂（Semi 默认 `closeOnEsc:false`、无焦点圈定、
   关闭钮无名称）：补 `closeOnEsc`；关闭钮改 IconClose + sr-only
   「关闭工作台」（实测可访问名生效）；新增 Tab/Shift+Tab 在抽屉内
   首尾环绕的焦点圈定。

P2：

- 保存优先级成功后瞬时显示「暂无路由 Scope」：右栏兜底改为 loading 时
  显示 Spin，不再落入空态文案。
- 跨 Scope 草稿不可见：列表行新增橙色「有草稿」Tag（与工具栏
  「有未保存的修改」同色）；关闭/刷新确认按草稿数输出，>1 时带 count。
- 汇总异常不可达（163 个未归一只能肉眼翻 200 条）：零权重/未归一
  汇总 Tag 改为可点击过滤（aria-pressed + 主色描边选中态），
  `searchRouteScopes` 新增 `stateFilter` 参数并补 3 个单测，
  列表头显示「仅看权重未归一/仅看权重为 0」+「清除筛选」。
  实测过滤后 163/163 全部为异常行。
- 破坏性确认主按钮一律 primary：丢弃类与「丢弃草稿的合并」确认改
  `okType: 'danger'`；实测 Semi 默认焦点落在「取消」而非 OK。
- 动态计数（命中/显示前）无读屏播报：概览与工作台计数加
  `aria-live="polite"`。
- 手机表格横向滚动不可发现：表尾新增「左右滑动表格可查看全部列」。
- 手机选中 Scope 后编辑区在屏幕外：点选行后编辑列自动滚入视口。
- 手机触控目标 <44px：保存/均分/重置/优先级相关按钮手机端
  minHeight 44（实测 44×N），权重输入随行距调整。
- 概览刷新失败时计数 Tag 变红误导：仅「无数据且失败」才红，
  过期状态由「数据可能已过期」橙 Tag 承担。
- 工作台列表异常权重为灰字：百分比拆为独立文本按状态着色
  （abnormal=danger、zero=warning），与概览一致。
- 草稿标签蓝/橙两色并存：统一橙色。
- `metricsError` 与权重类警告 Banner 可被一键关闭：全部
  `closeIcon={null}`，数据完整性警示保持可见。
- 两个保存按钮同权重：保存权重改为唯一 solid primary，
  保存优先级降为 light。
- 操作行 Space 缺 wrap：补齐 `wrap`。

P3：

- 优先级前缀在窄屏渲染为「优先级11」：前缀 nowrap + padding 分隔。
- 同一合计口径三种叫法（总和/权重合计）：统一为「权重合计」，
  7 个语言文件同步。
- 非法输入时「总和：-%」：改为「--」。
- 展开/收起按钮补 `aria-expanded`；重置草稿在干净态禁用；
  保存按钮补 loading；草稿存在时注册 `beforeunload` 守卫。

### 29.3 被推翻的评审结论（复核证据）

1. 「概览行显示绿色 100% 却被计入 163 个异常」——不成立：
   行与汇总同用 `scopeWeightState(scope.total_weight_bps)`
   （channelRouteScopeSearch.js），且实测 823 个 Scope 的
   `total_weight_bps` 与成员求和漂移为 0，不存在「汇总按成员求和、
   行按存储字段」的分叉。
2. 「工作台搜索框有 showFocus、概览没有」——不成立：两处搜索框均无
   `showFocus`（grep 0 命中），不存在不一致。
3. 「选中行缺 aria-current」——不成立：Workbench 行内存在
   `aria-current`（与 a11y 评审结论一致）。
4. 行号漂移说明：并行会话与 dev server 转换模块下两路评审引用的行号
   与磁盘文件不符，本轮记录一律以逐条代码复核 + lint/单测门禁为准。

### 29.4 验证与边界

- 浏览器实测：单成员提示文案、异常筛 163/163、Esc 触发关闭确认、
  关闭钮可访问名「关闭工作台」、确认弹窗默认焦点「取消」、
  合并确认含草稿警告且按钮为 danger、草稿 Tag 与数量文案、
  手机 390 无横向溢出、按钮高度 44、表格滑动提示。
- 门禁（退出码 0）：`bun test` 260 个测试 / 25 个文件全部通过
  （0 失败、541 断言）、`bun run test:node` 0 skip / 0 todo、
  `bun run lint` 0 error（5 条既有无关 warning）、
  `bun run build` 通过（Safari 兼容检查通过）、
  `bun run i18n:coverage` 与 `bun run i18n:complete` 通过。
- 验证边界：复核期间 dev 后端多次 30 秒级超时（环境性，非面板缺陷，
  见既有并发会话记忆）；超时文案以单测覆盖，未在真实超时下重拍 UI。
- 已知残留（P3，不修）：Semi Toast 固定在视口顶部居中，会短暂遮挡
  抽屉标题（全局行为，改为单点报错后每次仅一条、约 3 秒）；
  Semi Toast 的 `aria-label` 固定为「<type> type」，可能掩盖正文播报
  （上游库行为，未用真实读屏器验证）；焦点圈定不覆盖抽屉头部关闭钮
  （该钮自身可用，Esc/关闭钮两条关闭路径均实测）；权重列保留
  `Input type='number'` 而优先级用 InputNumber（刻意设计：允许非法
  中间值，保存时统一校验，InputNumber 的 clamp 会破坏未归一池的
  纯输入路径）。

### 29.5 三路独立复评（修复后）

- 交互/UX 复评：3 项 P1、5 项 P2 全部「清零」（代码级证据 + 对应
  单测），新增 3 条 P3（合并确认换行、PUT 超时英文文案、工作台左列
  汇总不可点）。
- 视觉一致性复评：P1 5/5、P2 3/3（正确性/一致性项）清零；
  「橙色语义过载 / 汇总栏层级 / 权重 Input vs InputNumber」三条按其
  复核意见降为 P3（分别为 Semi 语义色 + 文字标签、可扫读性偏好、
  刻意保留的非法中间值输入路径）。复评者另确认 P0（陈旧标识符）已消
  失，lint `no-undef` 0 error 为佐证。
- 可访问性复评：P1（键盘闭环）清零，P2-1/2/4/5 清零；P2-3（Semi
  Toast aria-label 为库行为）与关闭钮 24px 接受为记录性遗留；新增
  4 条 P3（刷新/选择器手机尺寸、PUT 超时文案、reduced-motion、
  焦点圈定两条窄缝）。
- 复评后的收尾修复：合并确认改为 JSX `<br/>` 分隔（实测 brCount=1）、
  PUT 保存失败改走 `scopeRequestErrorMessage`、手机端刷新/分配选择器
  补 44px、`scrollIntoView` 尊重 `prefers-reduced-motion`。
- 收尾修复后重跑门禁（退出码 0）：`bun test` 260 通过 / 0 失败 /
  541 断言、`bun run lint` 0 error、`bun run test:node` 0 skip、
  `bun run i18n:coverage`、`bun run i18n:complete`、`bun run build`
  （Safari 兼容检查通过）全部通过。

### 29.6 复评遗留的收尾（2026-12-05 凌晨）

- 焦点闭环补全：焦点圈定从抽屉 body 上移到 SideSheet 根节点（capture
  阶段监听，覆盖头部关闭钮）；打开时主动把焦点移入抽屉首个可聚焦元素。
  实测：打开后焦点落在「关闭工作台」；从关闭钮 Shift+Tab 回卷到末位
  可聚焦元素、从末位 Tab 回卷到关闭钮，均不逃逸到背景。
- 工作台左列汇总过滤：零权重/未归一 Tag 与概览同样可点击过滤
  （aria-pressed + 描边选中态 + 「清除筛选」）；实测过滤后 163/163。
- 更新后残留清单（P3，维持不修）：Semi Toast 顶部居中会短暂遮挡抽屉
  标题；Semi Toast 的 aria-label 固定为「<type> type」（上游库行为，
  未用真实读屏器验证）。
- 收尾门禁：bun test 260/0、lint 0 error、test:node、build 全部通过。

## 30. 生产缺陷：Semi 静态 API 适配器被生产打包 tree-shake（2026-12-06）

### 30.1 现象

用户在正式环境编辑渠道（修改模型清单与模型重定向）后点「提交」无任何反应：
无请求发出、无提示、无报错，弹窗保持打开。

### 30.2 根因

- `EditChannelModal.submit` 在模型重定向含未加入模型列表的键时，会
  `await confirmMissingModelMappings(...)`（`Modal.confirm` 包成的 Promise），
  等用户点「返回修改 / 直接提交 / 添加后提交」后才继续。
- React 19 下 Semi 静态 API（Toast、Modal.confirm、Notification）依赖
  `semiGlobal.config.createRoot`。仓库此前通过
  `import '@douyinfe/semi-ui/react19-adapter'` 注入，但该模块是纯副作用模块：
  **生产打包时整段被 tree-shake**，产物里查不到任何
  `semiGlobal.config.createRoot` 赋值。
- 结果是 `Modal.confirm` 不渲染任何内容，Promise 永远不 resolve，提交函数
  静默挂起——与用户看到的「点了没反应」完全一致。
- 该缺陷只影响生产构建；dev 服务器不打包，`05-12-05` 的 dev 实测因此
  误判为「已修复」。

### 30.3 修复

`web/classic/src/index.jsx` 改为显式赋值：

```js
import ReactDOM, { createRoot } from 'react-dom/client';
import semiGlobal from '@douyinfe/semi-ui/lib/es/_utils/semi-global';
semiGlobal.config.createRoot = createRoot;
```

显式赋值语句无法被 tree-shake。证据（dist 产物 grep）：
修复前 `.config.createRoot` 出现 0 次；修复后出现 1 次
（`index-Cy7LV3yM.js`）。

### 30.4 首次发版未修好（如实记录）

第一次把 `c91b493b6` 部署到生产时，镜像内前端仍是未修复的产物，
部署后 grep 生产 asset 得 0 次命中，说明「healthy + 版本号一致」不能
证明前端行为正确。已按 `23558b3e2` 重新构建部署，并以生产 asset 的
grep 结果作为验收证据。

### 30.5 验证边界

- 已覆盖：dist/生产 asset 中适配器赋值存在；容器 healthy、版本号与
  git HEAD 一致、迁移无错误、`/api/status` 200。
- 未覆盖：未用生产管理员账号实际点击一次「提交」验证端到端
  （不在本会话持有生产凭据），需用户复测确认。
- 附带结论：生产 `CHANNEL_ROUTING_V2_ENABLED=false`，新路由 Scope
  面板在生产为只读；Scope 列表由 abilities 实时推导，不依赖独立表，
  接口可正常返回。

## 31. 路由模式运行时开关与分组/用户级覆盖（2026-12-06）

### 31.1 需求

传统渠道管理（渠道级 priority/weight）与 Scope 路由（(分组,模型,优先级)
池权重）需要由功能开关二选一，并支持指定分组或用户单独走另一种模式。

### 31.2 设计

- 新增 `channel_routing_setting` 配置（options 表，走既有
  ConfigManager 快照与校验钩子）：
  - `default_mode`：`traditional` / `scope` / 空（空 = 跟随
    `CHANNEL_ROUTING_V2_ENABLED`，保持存量部署行为）；
  - `group_modes` / `user_modes`：JSON 对象，键为具体分组名/用户 ID。
- 请求解析顺序：用户覆盖 > 分组覆盖 > 默认模式 > 环境变量。分组使用
  选路时的具体分组（auto 分组已展开），用户来自请求上下文 `id`。
- 选路：`GetRandomSatisfiedChannelWithOptions` 按请求解析模式；
  `SatisfiedChannelSelectionOptions` 新增 `UserID`，服务层四处调用点
  统一注入；影子模式仍只对传统模式请求做环境级对比。
- 数据维护：V2 路由字段播种条件从「全局开关」改为「任一请求可能走
  Scope」（默认 scope 或存在 scope 覆盖），避免混合模式下新渠道缺池
  字段。
- 严格写保护：仅当默认 scope 且没有任何 traditional 覆盖时开启；显式
  环境变量仍优先。混合模式保留渠道表单 priority/weight 编辑（传统
  流量仍需要）。
- 接口：`GET /api/channel-route-scopes/config` 扩展
  `routing_mode/default_mode/scope_mode_active/group_modes/user_modes/
  migration_ready`；新增 `PUT /api/channel-route-scopes/mode-setting`，
  写前校验（模式枚举、JSON 对象、用户 ID 正整数、覆盖上限 1000），
  坏值不落库。
- 前端（classic）：渠道页顶部新增模式条（传统/Scope 单选 + 二次确认 +
  覆盖统计 + 迁移预警），覆盖管理弹窗（分组/用户两段增删）；默认 Tab
  跟随模式；工作台可编辑性改为 `scope_mode_active`，混合模式显示
  「默认走传统路由；Scope 仅对覆盖为 Scope 模式的分组/用户生效」。

### 31.3 验证

- Go 单测：设置包覆盖 用户>分组>默认 优先级与非法输入拒绝；model
  测试覆盖默认/覆盖/strict/active 联动；最小套件
  controller/model/relay/common/relay/helper/service 全绿；go vet 通过。
- 前端门禁：lint 0 error、260 单测、test:node、i18n 两门禁、build
  （Safari 检查）通过。
- dev 端到端（隔离环境）：非法用户 ID 被拒；设置
  `traditional + vip→scope + 84→traditional` 后接口返回 routing_mode
  traditional、scope_mode_active true、覆盖映射正确；恢复后回到环境
  默认 scope；UI 模式单选触发确认弹窗、覆盖弹窗增删保存成功、混合
  模式下工作台显示提示且保存按钮可用、默认 Tab 跟随模式切换。
- 验证边界：未用真实 relay 请求验证「同一模型下不同用户的选路差异」
  （需构造带 token 的流量样本），该路径由解析单测与选路分支代码覆盖，
  未做实机流量对比；生产尚未部署本提交，生产当前仍是
  `CHANNEL_ROUTING_V2_ENABLED=false`、默认传统模式。
- 迁移前提：`migration_ready=false` 时说明仍有渠道缺 V2 路由字段，
  启用 Scope 前必须执行 `/migration/apply`，否则这些渠道会被 V2
  选择器排除；模式条对未就绪状态给出红色提示。

## 32. Codex 动态请求头 503、用户徽章主题与模式开关复查（2026-12-07）

### 32.1 现象

外部 Codex 客户端经网关请求 `/v1/responses` 返回 503：
`responses Codex dynamic header passthrough unsupported: channel #171
requires unconditional pass_headers for Codex dynamic request headers:
x-codex-exclude, x-codex-exclude-stream-fields`。

### 32.2 根因

- 渠道 #171 启用了 `codex-cli` 请求头档案（固定客户端身份），其
  `param_override` 里的 `pass_headers` 是 12-03 配置的 11 个动态头清单。
- 新版 Codex 客户端在请求中增加了 `x-codex-exclude` 与
  `x-codex-exclude-stream-fields`。守卫把任何 `x-codex-*` 都视为必须
  原样透传的动态头；清单未覆盖 → 候选预检跳过该渠道，全部候选失败后
  返回 503。
- 绑定透传规则的原因：固定档案会用静态快照替换客户端身份头，而
  会话/线程/turn metadata/窗口/字段排除这些值只能来自当前请求；不透传
  会被静默丢弃，导致上游 Codex 身份校验失败、会话连续性/sticky 路由/
  字段排除静默劣化。网关选择 fail-closed 并给出可行动错误，而不是
  静默降级。早期版本没有该守卫和自动透传预设，请求在"上游不要求
  这些头"时能工作，属于加固前的宽松行为。
- 该语义有官方开关：渠道 settings 的
  `allow_missing_codex_dynamic_request_headers=true` 可对不需要这些头
  的上游关闭守卫（fail-open，仅跳过预检，运行期仍校验）。

### 32.3 修复

- 生产数据（先备份 `/tmp/codex_param_backup_20261207.json` 共 11 个
  渠道）：向所有带 Codex 动态头 pass_headers 的渠道清单追加
  `X-Codex-Exclude`、`X-Codex-Exclude-Stream-Fields`（string/array 两
  种存储形态都兼容、去重）；渠道缓存 60 秒周期同步后生效，实测日志
  11:07-11:09 连续 sync，无需重启。
- 代码预设：`CodexCliPassThroughHeaders` 增加这两个头（Desktop 继承），
  同步更新 `channel_affinity_template_test` 的钉住清单；此后新建渠道
  套用「Codex CLI Dynamic Headers Passthrough」模板会包含新头。

### 32.4 用户徽章主题

右上角用户按钮写死 `!bg-zinc-800 hover:!bg-zinc-700`（浅色主题下也是
深色药丸），改为 Semi 令牌 `var(--semi-color-fill-1/2)`，文字与箭头
改用 `--semi-color-text-0/2`；实测浅色 `rgba(46,50,56,0.05)`、深色
`rgba(255,255,255,0.16)`，两套主题均跟随。

### 32.5 路由模式复查（补充 31 节）

- 复查确认：V2 路由缓存无条件构建（混合模式安全）；分发与 relay 重试
  两个入口都携带 gin 上下文，用户覆盖可生效。
- 修复：工作台接收页面级路由配置 props，切换模式后无需刷新即更新
  可编辑性与模式标签；模式条压缩为无边框工具条（减少占位）；迁移
  未就绪时切到 Scope 的确认弹窗追加"这些渠道将不可路由"提示（JSX
  换行）；仅保存覆盖时不再把默认模式从"跟随环境变量"钉死为显式值。
- 设置跨重启验证：写入 mixed 配置 → 重启隔离后端 → 配置保留；随后
  恢复为空（跟随环境变量）。

### 32.6 放宽策略（2026-12-07 下午，按用户要求）

用户诉求：统一请求头模板照常使用，但不得限制接入方使用哪种 agent；
不是所有渠道都需要 Codex 身份校验。

- 默认放宽：路由预检不再隐式要求 `x-codex-*` 身份头。非 Codex
  agent（不携带动态头）可以正常使用启用了 Codex 档案的渠道；仅当
  客户端实际发送了动态头、而渠道 pass_headers 清单未覆盖时，才会
  跳过该渠道（避免静默丢弃会话/sticky 元数据）。
- 按渠道严格：新增渠道设置 `require_codex_dynamic_header_identity`
  （默认关闭）。需要证明 Codex 身份的上游（Sub2API 类网关）可在渠道
  编辑「请求头档案」区块打开「要求 Codex 身份校验」，开启后无
  `x-codex-*` 的请求仍按原逻辑拒绝。原
  `allow_missing_codex_dynamic_request_headers` 仍保留为整段预检跳过。
- 通配透传：`pass_headers` 清单支持结尾通配（如 `X-Codex-*`），
  运行时把请求中所有同前缀头原样透传并登记，覆盖判定同步按前缀
  匹配；客户端未来新增的任何 `x-codex-*` 不再需要改配置。安全约束：
  只允许一个结尾 `*`，拒绝裸 `*`，拒绝前缀可能匹配凭证头
  （authorization/api-key/x-api-key/x-goog-api-key/cookie）的模式，
  执行时再按凭证头清单逐名跳过。
- 预设与数据：`CodexCliPassThroughHeaders` 加入 `X-Codex-*`
  （Desktop 继承），钉住测试同步；生产 11 个已配置 Codex 透传的渠道
  清单追加 `X-Codex-*`（备份 `/tmp/codex_param_backup_20261207_wildcard.json`）。
  旧运行版本把通配项当字面名忽略，部署新版本后生效；显式头名仍保留，
  当前客户端不受影响。
- 验证：controller 单测覆盖 默认放行非 Codex 客户端 / 动态头未覆盖仍
  拒绝 / allow_missing 整段跳过 / 严格开关开启后哨兵生效 / 通配覆盖；
  relay/common 单测覆盖通配解析、凭证模式拒绝、运行时展开与登记；
  预设钉住测试更新；前端 lint/i18n/单测/构建通过。
